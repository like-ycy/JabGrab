// Package updatecore is shared verbatim by the four desktop applications.
package updatecore

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"
)

const DefaultMirror = "https://ghfast.top/"
const MaxIndexSize = 4 << 20

type Asset struct {
	URL    string `json:"url"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
	Root   string `json:"root"`
	Binary string `json:"binary"`
}
type Requirement struct {
	Min      string `json:"min,omitempty"`
	Max      string `json:"max,omitempty"`
	Protocol int    `json:"protocol"`
	Optional bool   `json:"optional"`
}
type Release struct {
	Requires map[string]Requirement `json:"requires,omitempty"`
	Version  string                 `json:"version"`
	Revision int                    `json:"revision"`
	Protocol int                    `json:"protocol"`
	MinApp   string                 `json:"minApp,omitempty"`
	MaxApp   string                 `json:"maxApp,omitempty"`
	Notes    string                 `json:"notes"`
	Page     string                 `json:"page"`
	Assets   map[string]Asset       `json:"assets"`
}
type Index struct {
	Schema     int                  `json:"schema"`
	Project    string               `json:"project"`
	Sequence   int64                `json:"sequence"`
	Generated  string               `json:"generated"`
	Components map[string][]Release `json:"components"`
}
type Envelope struct {
	Payload   string `json:"payload"`
	Signature string `json:"signature"`
}
type Source struct {
	Mode   string `json:"mode"`
	Mirror string `json:"mirror"`
}

func (s Source) prefix() (string, error) {
	switch s.Mode {
	case "", "direct":
		return "", nil
	case "mirror":
		return DefaultMirror, nil
	case "custom":
		if err := secureURL(s.Mirror); err != nil {
			return "", err
		}
		u, _ := url.Parse(s.Mirror)
		if u.RawQuery != "" || u.Fragment != "" {
			return "", errors.New("镜像前缀不能含查询参数或片段")
		}
		return strings.TrimRight(s.Mirror, "/") + "/", nil
	}
	return "", errors.New("未知下载源")
}
func (s Source) URL(raw string) (string, error) {
	if err := secureURL(raw); err != nil {
		return "", err
	}
	p, err := s.prefix()
	return p + raw, err
}
func secureURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil {
		return errors.New("下载地址无效")
	}
	if u.Scheme != "https" && !(u.Scheme == "http" && (u.Hostname() == "127.0.0.1" || u.Hostname() == "localhost" || u.Hostname() == "::1")) {
		return errors.New("下载地址必须使用 HTTPS")
	}
	return nil
}

type Local struct {
	Path     string
	Source   string
	Version  string
	Revision int
	Managed  bool
	// A launcher such as "uv run" reports its own version when probed directly.
	Indirect bool `json:"-"`
}
type Component struct {
	ID, Label, Binary string
	Protocol          int
	VersionArgs       []string
}
type Options struct {
	Project, Repo, Version, PublicKey, DataDir, AppName, ExeName string
	IndexURL                                                     string
	Components                                                   []Component
	Locate                                                       func(string) Local
	// Reserve atomically blocks new work and checks existing business jobs.
	Reserve      func([]string) (func(), error)
	Changed      func(string, string) error
	Refreshed    func()
	Quit         func()
	PickFile     func() (string, error)
	ToolNames    []string
	ReadTools    func() map[string]string
	SaveTools    func(map[string]string) error
	LegacyMirror string
	// Log 可选：记录更新检查的直连/镜像回退等诊断信息。
	Log func(format string, args ...any)
	// Notify 可选：自动检查时直连和镜像都失败，用原生小对话框提醒用户手动处理。
	Notify func(title, message string)
}
type Item struct {
	ID         string `json:"id"`
	Label      string `json:"label"`
	Current    string `json:"current"`
	Latest     string `json:"latest"`
	Path       string `json:"path"`
	Source     string `json:"source"`
	ManualOnly bool   `json:"manualOnly"`
	State      string `json:"state"`
	Message    string `json:"message"`
	Notes      string `json:"notes"`
	Page       string `json:"page"`
	Size       int64  `json:"size"`
	Downloaded int64  `json:"downloaded"`
}
type Snapshot struct {
	Items   []Item `json:"items"`
	Source  Source `json:"source"`
	Checked string `json:"checked"`
	Error   string `json:"error"`
	Busy    bool   `json:"busy"`
	Result  string `json:"result"`
}
type Tool struct {
	Name       string `json:"name"`
	Configured string `json:"configured"`
	Path       string `json:"path"`
	Error      string `json:"error"`
}
type receipt struct {
	ID       string `json:"id"`
	Project  string `json:"project"`
	Version  string `json:"version"`
	Revision int    `json:"revision"`
	SHA256   string `json:"sha256"`
	Path     string `json:"path"`
}
type prepared struct {
	ID                    string
	Release               Release
	Asset                 Asset
	Target, Stage, Binary string
	Original              Local
}

var versionPattern = regexp.MustCompile(`^v?(\d+)\.(\d+)\.(\d+)(?:-([0-9A-Za-z.-]+))?(?:\+[0-9A-Za-z.-]+)?$`)

func Compare(a, b string) int {
	x, y := versionPattern.FindStringSubmatch(a), versionPattern.FindStringSubmatch(b)
	if x == nil || y == nil {
		if a == b {
			return 0
		}
		if x == nil {
			return -1
		}
		return 1
	}
	for i := 1; i <= 3; i++ {
		n, _ := strconv.Atoi(x[i])
		m, _ := strconv.Atoi(y[i])
		if n < m {
			return -1
		}
		if n > m {
			return 1
		}
	}
	if x[4] == y[4] {
		return 0
	}
	if x[4] == "" {
		return 1
	}
	if y[4] == "" {
		return -1
	}
	ax, bx := strings.Split(x[4], "."), strings.Split(y[4], ".")
	for i := 0; i < len(ax) && i < len(bx); i++ {
		if ax[i] == bx[i] {
			continue
		}
		n, ne := strconv.Atoi(ax[i])
		m, me := strconv.Atoi(bx[i])
		if ne == nil && me == nil {
			if n < m {
				return -1
			}
			return 1
		}
		if ne == nil {
			return -1
		}
		if me == nil {
			return 1
		}
		return strings.Compare(ax[i], bx[i])
	}
	if len(ax) < len(bx) {
		return -1
	}
	return 1
}
func decodeIndex(data []byte, key, project string) (Index, error) {
	var e Envelope
	var index Index
	if err := json.Unmarshal(data, &e); err != nil {
		return index, err
	}
	public, err := base64.StdEncoding.DecodeString(key)
	if err != nil || len(public) != ed25519.PublicKeySize {
		return index, errors.New("更新公钥无效")
	}
	body, err := base64.StdEncoding.DecodeString(e.Payload)
	if err != nil {
		return index, err
	}
	sig, err := base64.StdEncoding.DecodeString(e.Signature)
	if err != nil || !ed25519.Verify(public, body, sig) {
		return index, errors.New("更新清单签名验证失败")
	}
	if err := json.Unmarshal(body, &index); err != nil {
		return index, err
	}
	if index.Schema != 1 || index.Project != project || index.Sequence <= 0 {
		return index, errors.New("更新清单项目或版本无效")
	}
	for id, list := range index.Components {
		if !safeName(id) {
			return index, errors.New("组件 ID 无效")
		}
		for _, r := range list {
			if versionPattern.FindStringSubmatch(r.Version) == nil || r.Revision < 0 {
				return index, fmt.Errorf("%s 版本无效", id)
			}
			for _, a := range r.Assets {
				if a.Size <= 0 || a.Size > 4<<30 || !regexp.MustCompile(`^[a-fA-F0-9]{64}$`).MatchString(a.SHA256) {
					return index, errors.New("资产校验信息无效")
				}
				if err := secureURL(a.URL); err != nil {
					return index, err
				}
				if !safeRelative(a.Root) || !safeRelative(a.Binary) {
					return index, errors.New("资产入口无效")
				}
			}
		}
	}
	return index, nil
}
func safeName(s string) bool {
	return regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]*$`).MatchString(s) && s != ".."
}
func safeRelative(s string) bool {
	if s == "" || strings.ContainsAny(s, "\\:\x00") || strings.HasPrefix(s, "/") {
		return false
	}
	for _, p := range strings.Split(s, "/") {
		if p == "" || p == "." || p == ".." {
			return false
		}
	}
	return true
}
func compatible(r Release, app string, p int) bool {
	return r.Protocol == p && (r.MinApp == "" || Compare(app, r.MinApp) >= 0) && (r.MaxApp == "" || Compare(app, r.MaxApp) < 0)
}
func atomicJSON(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return atomicWrite(path, append(b, '\n'))
}
func atomicWrite(path string, b []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".write-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(b); err == nil {
		err = f.Sync()
	}
	ce := f.Close()
	if err != nil {
		return err
	}
	if ce != nil {
		return ce
	}
	return replaceFile(f.Name(), path)
}
func executableName(s string) string {
	if runtime.GOOS == "windows" {
		return s + ".exe"
	}
	return s
}
func timeoutContext() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), 30*time.Minute)
}
