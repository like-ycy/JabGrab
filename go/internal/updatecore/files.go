package updatecore

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

func ResolveTool(name, configured string) (string, error) {
	p := os.ExpandEnv(strings.TrimSpace(configured))
	if strings.HasPrefix(p, "~/") {
		if home, e := os.UserHomeDir(); e == nil {
			p = filepath.Join(home, p[2:])
		}
	}
	if p == "" {
		var err error
		p, err = exec.LookPath(name)
		if err != nil {
			return "", fmt.Errorf("未检测到 %s，请安装 FFmpeg 并将 bin 目录加入系统 PATH，或在设置中指定可执行文件；修改 PATH 后请重启应用", name)
		}
	}
	p, err := filepath.Abs(p)
	if err != nil {
		return "", err
	}
	if err = validateBinary(p); err != nil {
		return "", fmt.Errorf("%s 路径不可用：%w", name, err)
	}
	return p, nil
}
func validateBinary(path string) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return errors.New("必须选择可执行文件")
	}
	if !executable(info) {
		return errors.New("文件没有执行权限")
	}
	return nil
}
func probeVersion(path string, args []string) (string, error) {
	if len(args) == 0 {
		args = []string{"--version"}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, args...)
	hide(cmd)
	var output, stderr limitedBuffer
	cmd.Stdout = &output
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("程序自检失败：%w（%s）", err, stderr.String())
	}
	var v struct {
		Version  string `json:"version"`
		Scraper  string `json:"scraper"`
		Protocol int    `json:"v"`
	}
	if json.Unmarshal(output.data, &v) == nil && (v.Version != "" || v.Scraper != "") {
		if v.Scraper != "" && v.Protocol != 1 {
			return "", errors.New("刮削器协议不兼容")
		}
		if v.Version == "" {
			v.Version = v.Scraper
		}
		return strings.TrimPrefix(v.Version, "v"), nil
	}
	for _, word := range strings.Fields(output.String()) {
		word = strings.Trim(word, "\"',")
		if versionPattern.MatchString(word) {
			return strings.TrimPrefix(word, "v"), nil
		}
	}
	return "", errors.New("程序没有返回可识别的版本")
}

type limitedBuffer struct{ data []byte }

func (b *limitedBuffer) Write(p []byte) (int, error) {
	n := len(p)
	if len(b.data) < 65536 {
		keep := 65536 - len(b.data)
		if keep > len(p) {
			keep = len(p)
		}
		b.data = append(b.data, p[:keep]...)
	}
	return n, nil
}
func (b *limitedBuffer) String() string { return string(b.data) }
func under(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

const stagePrefix = "media-update-"

func downloadExtract(ctx context.Context, a Asset, target string, source Source, progress func(int64)) (stage string, err error) {
	parent := filepath.Dir(target)
	if err = os.MkdirAll(parent, 0755); err != nil {
		return "", fmt.Errorf("安装目录不可写，请调整安装位置：%w", err)
	}
	if info, e := os.Lstat(target); e == nil && info.Mode()&os.ModeSymlink != 0 {
		return "", errors.New("拒绝替换符号链接目标")
	}
	stage, err = os.MkdirTemp("", stagePrefix)
	if err != nil {
		return "", err
	}
	defer func() {
		if err != nil {
			os.RemoveAll(stage)
		}
	}()
	raw, err := source.URL(a.URL)
	if err != nil {
		return stage, err
	}
	req, err := http.NewRequestWithContext(ctx, "GET", raw, nil)
	if err != nil {
		return stage, err
	}
	resp, err := client().Do(req)
	if err != nil {
		return stage, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return stage, fmt.Errorf("下载 HTTP %d", resp.StatusCode)
	}
	file, err := os.Create(filepath.Join(stage, "package.zip"))
	if err != nil {
		return stage, err
	}
	hash := sha256.New()
	buf := make([]byte, 64<<10)
	var count int64
	last := time.Now()
	for {
		n, re := resp.Body.Read(buf)
		if n > 0 {
			count += int64(n)
			if count > a.Size {
				err = errors.New("下载包超过声明大小")
				break
			}
			if _, err = file.Write(buf[:n]); err != nil {
				break
			}
			hash.Write(buf[:n])
			if time.Since(last) > 200*time.Millisecond {
				progress(count)
				last = time.Now()
			}
		}
		if re == io.EOF {
			break
		}
		if re != nil {
			err = re
			break
		}
	}
	ce := file.Close()
	if err != nil {
		return stage, err
	}
	if ce != nil {
		return stage, ce
	}
	if count != a.Size || !strings.EqualFold(hex.EncodeToString(hash.Sum(nil)), a.SHA256) {
		return stage, errors.New("下载包大小或 SHA-256 不一致")
	}
	progress(count)
	if err = Extract(file.Name(), stage); err != nil {
		return stage, err
	}
	if err = os.Remove(file.Name()); err != nil {
		return stage, err
	}
	return stage, nil
}

// Extract validates every path before writing and creates symlinks last.
func Extract(archive, dest string) error {
	r, err := zip.OpenReader(archive)
	if err != nil {
		return err
	}
	defer r.Close()
	seen := map[string]bool{}
	links := map[string]bool{}
	var total uint64
	for _, f := range r.File {
		n := strings.TrimSuffix(f.Name, "/")
		if !safeRelative(n) {
			return fmt.Errorf("归档路径非法：%s", f.Name)
		}
		key := strings.ToLower(n)
		if seen[key] {
			return fmt.Errorf("归档路径重复：%s", n)
		}
		seen[key] = true
		total += f.UncompressedSize64
		if total > 8<<30 || len(r.File) > 100000 {
			return errors.New("解压大小超过限制")
		}
		if f.Mode()&os.ModeSymlink != 0 {
			links[key] = true
		}
	}
	for _, f := range r.File {
		for p := filepath.ToSlash(filepath.Dir(f.Name)); p != "."; p = filepath.ToSlash(filepath.Dir(p)) {
			if links[strings.ToLower(p)] {
				return errors.New("归档不能通过符号链接写入")
			}
		}
	}
	for _, f := range r.File {
		target := filepath.Join(dest, filepath.FromSlash(f.Name))
		if f.Mode()&os.ModeSymlink != 0 {
			continue
		}
		if f.FileInfo().IsDir() {
			if err := os.MkdirAll(target, 0755); err != nil {
				return err
			}
			continue
		}
		if !f.Mode().IsRegular() {
			return errors.New("归档含特殊文件")
		}
		if err := os.MkdirAll(filepath.Dir(target), 0755); err != nil {
			return err
		}
		in, err := f.Open()
		if err != nil {
			return err
		}
		mode := os.FileMode(0644)
		if f.Mode()&0111 != 0 {
			mode = 0755
		}
		out, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
		if err != nil {
			in.Close()
			return err
		}
		_, err = io.Copy(out, io.LimitReader(in, int64(f.UncompressedSize64)+1))
		in.Close()
		ce := out.Close()
		if err != nil {
			return err
		}
		if ce != nil {
			return ce
		}
	}
	for _, f := range r.File {
		if f.Mode()&os.ModeSymlink == 0 {
			continue
		}
		in, err := f.Open()
		if err != nil {
			return err
		}
		b, err := io.ReadAll(io.LimitReader(in, 4097))
		in.Close()
		if err != nil {
			return err
		}
		link := string(b)
		target := filepath.Join(dest, filepath.FromSlash(f.Name))
		if len(b) > 4096 || filepath.IsAbs(link) || strings.ContainsAny(link, "\\:\x00") || !under(dest, filepath.Join(filepath.Dir(target), link)) {
			return errors.New("归档符号链接逃逸")
		}
		if err := os.MkdirAll(filepath.Dir(target), 0755); err != nil {
			return err
		}
		if err := os.Symlink(link, target); err != nil {
			return err
		}
	}
	return nil
}
