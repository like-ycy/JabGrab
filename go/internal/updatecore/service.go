package updatecore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"
)

type Service struct {
	mu          sync.Mutex
	confirmMu   sync.Mutex
	life        context.Context
	stop        context.CancelFunc
	opts        Options
	source      Source
	index       Index
	checked     time.Time
	lastAttempt time.Time
	lastError   string
	items       map[string]Item
	plans       map[string]prepared
	busy        bool
	applying    bool
	cancel      context.CancelFunc
	records     map[string]receipt
	result      string
	userInstall map[string]bool
}

func New(o Options) *Service {
	s := &Service{opts: o, source: Source{Mode: "direct"}, items: map[string]Item{}, plans: map[string]prepared{}, records: map[string]receipt{}, userInstall: map[string]bool{}}
	s.life, s.stop = context.WithCancel(context.Background())
	if b, err := os.ReadFile(filepath.Join(o.DataDir, "installed.json")); err == nil {
		if json.Unmarshal(b, &s.records) != nil {
			s.lastError = "组件安装记录损坏"
		}
	}
	if b, err := os.ReadFile(filepath.Join(o.DataDir, "index.json")); err == nil {
		if index, err := decodeIndex(b, o.PublicKey, o.Project); err == nil {
			s.index = index
			if info, e := os.Stat(filepath.Join(o.DataDir, "index.json")); e == nil {
				s.checked = info.ModTime()
			}
		}
	}
	if b, err := os.ReadFile(filepath.Join(o.DataDir, "result.json")); err == nil {
		_ = json.Unmarshal(b, &s.result)
	}
	if b, err := os.ReadFile(filepath.Join(o.DataDir, "last-check.json")); err == nil {
		var v struct {
			Time time.Time `json:"time"`
		}
		if json.Unmarshal(b, &v) == nil {
			s.lastAttempt = v.Time
		}
	}
	if b, e := os.ReadFile(filepath.Join(o.DataDir, "install-location.json")); e == nil {
		_ = json.Unmarshal(b, &s.userInstall)
	}
	for _, c := range s.defs() {
		s.items[c.ID] = Item{ID: c.ID, Label: c.Label, State: "unknown"}
	}
	return s
}
func (s *Service) defs() []Component {
	return append([]Component{{ID: "app", Label: "主程序", Binary: s.opts.ExeName}}, s.opts.Components...)
}
func (s *Service) def(id string) (Component, bool) {
	for _, c := range s.defs() {
		if c.ID == id {
			return c, true
		}
	}
	return Component{}, false
}
func (s *Service) locate(d Component) Local {
	if d.ID == "app" {
		p, _ := os.Executable()
		return Local{Path: p, Source: "当前程序", Version: s.opts.Version, Managed: true}
	}
	// Application resolver owns explicit overrides and legacy discovery.
	if s.opts.Locate != nil {
		return s.opts.Locate(d.ID)
	}
	return s.Managed(d.ID)
}
func (s *Service) local(d Component) Local {
	v := s.locate(d)
	if d.ID != "app" && v.Path != "" && !v.Indirect && (v.Version == "" || v.Managed) {
		version, _ := probeVersion(v.Path, d.VersionArgs)
		if Compare(version, v.Version) != 0 {
			v.Revision = 0
		}
		v.Version = version
	}
	return v
}

// Managed returns only a verified record; discovery remains in the application.
func (s *Service) Managed(id string) Local {
	s.mu.Lock()
	r, ok := s.records[id]
	s.mu.Unlock()
	if !ok || r.Project != s.opts.Project {
		return Local{}
	}
	if _, err := os.Stat(r.Path); err != nil {
		return Local{}
	}
	return Local{Path: r.Path, Source: "应用管理", Version: r.Version, Revision: r.Revision, Managed: true}
}
func (s *Service) GetState() Snapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := Snapshot{Items: []Item{}, Source: s.source, Error: s.lastError, Busy: s.busy, Result: s.result}
	if !s.checked.IsZero() {
		out.Checked = s.checked.Format(time.RFC3339)
	}
	for _, d := range s.defs() {
		out.Items = append(out.Items, s.items[d.ID])
	}
	return out
}
func (s *Service) SetSource(source Source) error {
	if _, err := source.prefix(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.busy {
		return errors.New("更新进行中，暂不能更改下载源")
	}
	s.source = source
	return nil
}

// checkAttemptTimeout 是单次检查（直连或镜像）的超时；两次回退合计最坏 30 秒。
const checkAttemptTimeout = 15 * time.Second

func (s *Service) Check() error {
	now := time.Now()
	s.mu.Lock()
	if s.busy {
		s.mu.Unlock()
		return errors.New("已有更新操作正在进行")
	}
	s.busy = true
	s.lastError = ""
	s.lastAttempt = now
	s.mu.Unlock()
	// 检测时间无论成败都落盘：这样断网重试也会遵守 6 小时内不重复检测。
	_ = atomicJSON(filepath.Join(s.opts.DataDir, "last-check.json"), map[string]string{"time": now.Format(time.RFC3339)})
	defer s.endOperation()
	raw := "https://github.com/" + s.opts.Repo + "/releases/download/updates-stable/update-index.json"
	if s.opts.IndexURL != "" {
		raw = s.opts.IndexURL
	}
	// 直连与镜像各自独立计时：网络被阻断时直连会一直挂到超时，若共用一个
	// context，镜像请求会带着已取消的 context 立即失败，回退形同虚设。
	attempts := []Source{{Mode: "direct"}}
	if s.opts.IndexURL == "" {
		attempts = append(attempts, Source{Mode: "mirror"})
	}
	var (
		data  []byte
		index Index
		errs  []error
	)
	for _, source := range attempts {
		ctx, cancel := context.WithTimeout(s.life, checkAttemptTimeout)
		body, err := get(ctx, raw, source, MaxIndexSize)
		cancel()
		if err == nil {
			index, err = decodeIndex(body, s.opts.PublicKey, s.opts.Project)
		}
		if err == nil {
			s.mu.Lock()
			if index.Sequence < s.index.Sequence {
				err = errors.New("服务器返回了旧的更新清单")
			}
			s.mu.Unlock()
		}
		if err == nil {
			data, errs = body, nil
			break
		}
		name := "直连"
		if source.Mode == "mirror" {
			name = "镜像"
		}
		s.logf("更新检查（%s）失败：%v", name, err)
		errs = append(errs, fmt.Errorf("%s：%w", name, err))
	}
	err := errors.Join(errs...)
	if err == nil {
		err = atomicWrite(filepath.Join(s.opts.DataDir, "index.json"), data)
	}
	if err != nil {
		s.mu.Lock()
		s.lastError = err.Error()
		s.mu.Unlock()
		return err
	}
	s.mu.Lock()
	s.index = index
	s.checked = time.Now()
	s.lastError = ""
	s.mu.Unlock()
	s.refreshItems()
	return nil
}
func (s *Service) logf(format string, args ...any) {
	if s.opts.Log != nil {
		s.opts.Log(format, args...)
	}
}
func (s *Service) refreshItems() {
	for _, d := range s.defs() {
		local := s.local(d)
		item := Item{ID: d.ID, Label: d.Label, Current: local.Version, Path: local.Path, Source: local.Source, State: "current"}
		r, a, ok := s.choose(d, s.opts.Version)
		if local.Indirect {
			item.State = "unavailable"
			item.Message = "当前通过启动命令运行组件，无法从启动器读取组件版本。"
		} else if !ok {
			item.State = "unavailable"
			item.Message = "没有兼容当前主程序的平台版本"
		} else {
			item.Latest = r.Version
			item.Notes = r.Notes
			item.Page = r.Page
			item.Size = a.Size
			if local.Path == "" {
				item.State = "available"
				item.Message = "尚未安装"
			} else if Compare(r.Version, local.Version) > 0 || (Compare(r.Version, local.Version) == 0 && r.Revision > local.Revision) {
				item.State = "available"
			}
			if requiresManualUpdate(local) {
				item.ManualOnly = true
				item.Message = "当前使用手动指定的路径。请从发布页下载新版，或在设置中清空路径以使用应用管理的版本。"
			} else if local.Path != "" && !local.Managed {
				item.Message = "更新将安装应用专用版本，原来的外部程序会保留。"
			}
		}
		s.mu.Lock()
		if _, ok := s.plans[d.ID]; ok {
			item.State = "ready"
		}
		s.items[d.ID] = item
		s.mu.Unlock()
	}
	if s.opts.Refreshed != nil {
		s.opts.Refreshed()
	}
}
func (s *Service) choose(d Component, app string) (Release, Asset, bool) {
	s.mu.Lock()
	list := append([]Release(nil), s.index.Components[d.ID]...)
	s.mu.Unlock()
	sort.Slice(list, func(i, j int) bool {
		c := Compare(list[i].Version, list[j].Version)
		return c > 0 || (c == 0 && list[i].Revision > list[j].Revision)
	})
	for _, r := range list {
		a, ok := r.Assets[runtime.GOOS+"/"+runtime.GOARCH]
		if ok && compatible(r, app, d.Protocol) {
			return r, a, true
		}
	}
	return Release{}, Asset{}, false
}
func (s *Service) Download(ids []string) error {
	if len(ids) == 0 {
		return errors.New("请选择更新项")
	}
	s.mu.Lock()
	if s.busy {
		s.mu.Unlock()
		return errors.New("已有更新操作正在进行")
	}
	if s.index.Sequence == 0 {
		s.mu.Unlock()
		return errors.New("请先成功检查更新")
	}
	s.busy = true
	source := s.source
	ctx, cancel := context.WithTimeout(s.life, 30*time.Minute)
	s.cancel = cancel
	s.mu.Unlock()
	go func() {
		defer cancel()
		defer s.endOperation()
		targetApp := s.opts.Version
		for _, id := range ids {
			if id == "app" {
				d, _ := s.def(id)
				if r, _, ok := s.choose(d, targetApp); ok {
					targetApp = r.Version
				}
			}
		}
		for _, id := range ids {
			d, ok := s.def(id)
			if !ok {
				s.fail(id, errors.New("未知更新项"))
				return
			}
			r, a, ok := s.choose(d, targetApp)
			if !ok {
				s.fail(id, errors.New("没有兼容版本，请更新主程序或保留当前组件"))
				return
			}
			local := s.local(d)
			if filepath.Base(a.Binary) != executableName(d.Binary) {
				s.fail(id, errors.New("清单中的可执行入口与项目不符"))
				return
			}
			if local.Version != "" && Compare(r.Version, local.Version) < 0 {
				s.fail(id, errors.New("更新不能降级当前版本"))
				return
			}
			if requiresManualUpdate(local) {
				s.fail(id, errors.New("当前为自定义/外部程序，请先在设置中清空对应路径后再安装应用组件"))
				return
			}
			target, err := s.target(d, local)
			if err != nil {
				s.fail(id, err)
				return
			}
			s.set(id, "downloading", "")
			stage, err := downloadExtract(ctx, a, target, source, func(n int64) {
				s.mu.Lock()
				it := s.items[id]
				it.Downloaded = n
				it.Size = a.Size
				s.items[id] = it
				s.mu.Unlock()
			})
			if err != nil {
				s.fail(id, err)
				return
			}
			root := filepath.Join(stage, filepath.FromSlash(a.Root))
			binary := filepath.Join(stage, filepath.FromSlash(a.Binary))
			if !under(root, binary) && root != binary {
				os.RemoveAll(stage)
				s.fail(id, errors.New("包入口不在替换目标内"))
				return
			}
			if err = validateBinary(binary); err == nil {
				var v string
				v, err = probeVersion(binary, d.VersionArgs)
				if err == nil && Compare(v, r.Version) != 0 {
					err = fmt.Errorf("产物版本 %s 与清单 %s 不一致", v, r.Version)
				}
			}
			if err != nil {
				os.RemoveAll(stage)
				s.fail(id, err)
				return
			}
			s.mu.Lock()
			if old, ok := s.plans[id]; ok {
				os.RemoveAll(old.Stage)
			}
			s.plans[id] = prepared{ID: id, Release: r, Asset: a, Target: target, Stage: stage, Binary: binary, Original: local}
			s.mu.Unlock()
			s.set(id, "ready", "已下载并校验，等待应用")
		}
	}()
	return nil
}
func (s *Service) target(d Component, local Local) (string, error) {
	if d.ID == "app" {
		p := local.Path
		if resolved, err := filepath.EvalSymlinks(p); err == nil {
			p = resolved
		}
		if runtime.GOOS == "darwin" {
			for q := filepath.Dir(p); q != filepath.Dir(q); q = filepath.Dir(q) {
				if strings.HasSuffix(q, ".app") {
					return q, nil
				}
			}
			return "", errors.New("请从打包的 .app 中执行更新")
		}
		return p, nil
	}
	if local.Managed && local.Path != "" {
		old := filepath.Dir(local.Path)
		if strings.HasPrefix(filepath.Base(old), d.ID+"-") {
			return filepath.Join(filepath.Dir(old), d.ID), nil
		}
		return old, nil
	}
	s.mu.Lock()
	user := s.userInstall[d.ID]
	s.mu.Unlock()
	if user {
		return filepath.Join(s.opts.DataDir, "components", d.ID), nil
	}
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	dir := filepath.Dir(exe)
	if runtime.GOOS == "darwin" {
		for q := dir; q != filepath.Dir(q); q = filepath.Dir(q) {
			if strings.HasSuffix(q, ".app") {
				dir = filepath.Dir(q)
				break
			}
		}
	}
	return filepath.Join(dir, "tools", d.ID), nil
}
func (s *Service) Cancel() {
	s.mu.Lock()
	cancel := s.cancel
	if s.applying {
		cancel = nil
	}
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}
func (s *Service) set(id, state, msg string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v := s.items[id]
	v.State = state
	v.Message = msg
	s.items[id] = v
}
func (s *Service) fail(id string, err error) {
	s.set(id, "failed", err.Error())
	s.mu.Lock()
	s.lastError = err.Error()
	s.mu.Unlock()
}

// checkInterval 是后台自动检查的间隔，也是启动后重复检查的冷却窗口。
const checkInterval = 6 * time.Hour

// BackgroundCheck 在后台检查更新；发现新版本后由界面弹窗询问用户是否更新。
// 距上次尝试不足 checkInterval 时直接跳过，不发起网络请求。
func (s *Service) BackgroundCheck() {
	if !s.due() {
		return
	}
	if err := s.Check(); err != nil {
		s.notifyCheckFailure(err)
	}
}

// Install 供用户手动安装缺失组件：先取最新清单，再下载并应用。
func (s *Service) Install(ids []string) error {
	if len(ids) == 0 {
		return errors.New("请选择更新项")
	}
	if err := s.Check(); err != nil {
		return err
	}
	return s.install(ids)
}

// Discard 丢弃已下载但用户决定暂不应用（暂不重启）的更新包。
func (s *Service) Discard(ids []string) error {
	s.mu.Lock()
	if s.busy {
		s.mu.Unlock()
		return errors.New("更新进行中")
	}
	stages := []string{}
	for _, id := range ids {
		if p, ok := s.plans[id]; ok {
			stages = append(stages, p.Stage)
			delete(s.plans, id)
			if it, ok := s.items[id]; ok {
				it.State = "available"
				s.items[id] = it
			}
		}
	}
	s.mu.Unlock()
	for _, st := range stages {
		os.RemoveAll(st)
	}
	return nil
}

func (s *Service) install(ids []string) error {
	if err := s.downloadPhase(ids, Source{Mode: "direct"}); err != nil {
		s.logf("直连下载失败，改用镜像：%v", err)
		if err := s.downloadPhase(ids, Source{Mode: "mirror"}); err != nil {
			return err
		}
	}
	return s.applyPhase(ids)
}

func (s *Service) downloadPhase(ids []string, src Source) error {
	s.mu.Lock()
	if s.busy {
		s.mu.Unlock()
		return errors.New("已有更新操作正在进行")
	}
	old := s.source
	s.source = src
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.source = old
		s.mu.Unlock()
	}()
	if err := s.Download(ids); err != nil {
		return err
	}
	if err := s.waitIdle(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, id := range ids {
		if _, ok := s.plans[id]; !ok {
			msg := s.items[id].Message
			if msg == "" {
				msg = s.lastError
			}
			if msg == "" {
				msg = "更新下载未完成"
			}
			return errors.New(msg)
		}
	}
	return nil
}

func (s *Service) applyPhase(ids []string) error {
	if err := s.Apply(ids); err != nil {
		return err
	}
	if err := s.waitIdle(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, id := range ids {
		if it := s.items[id]; it.State == "failed" {
			return errors.New(it.Message)
		}
	}
	return nil
}

func (s *Service) waitIdle() error {
	for {
		s.mu.Lock()
		busy := s.busy
		s.mu.Unlock()
		if !busy {
			return nil
		}
		select {
		case <-s.life.Done():
			return errors.New("更新已取消")
		case <-time.After(200 * time.Millisecond):
		}
	}
}

func (s *Service) due() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	last := s.lastAttempt
	if s.checked.After(last) {
		last = s.checked
	}
	return last.IsZero() || time.Since(last) >= checkInterval
}

func (s *Service) notifyCheckFailure(err error) {
	msg := fmt.Sprintf("GitHub 直连与备用镜像均无法获取更新信息。\n\n%v\n\n请检查网络后重启应用重试，或手动下载：\nhttps://github.com/%s/releases", err, s.opts.Repo)
	s.logf("%s", msg)
	if s.opts.Notify != nil {
		s.opts.Notify("更新检查失败", msg)
	}
}

// Start 启动后台检查：启动后稍等界面就绪再检查，之后每 6 小时一次。
func Start(s *Service) {
	go func() {
		s.refreshItems()
		timer := time.NewTimer(2 * time.Second)
		defer timer.Stop()
		select {
		case <-s.life.Done():
			return
		case <-timer.C:
		}
		cleanDownloads := func() {
			if s.cleanLegacyDownloads() {
				timer.Reset(legacyDownloadTimeout)
			}
		}
		s.BackgroundCheck()
		cleanDownloads()
		ticker := time.NewTicker(checkInterval)
		defer ticker.Stop()
		for {
			select {
			case <-s.life.Done():
				return
			case <-timer.C:
				cleanDownloads()
			case <-ticker.C:
				s.BackgroundCheck()
				cleanDownloads()
			}
		}
	}()
}
func Close(s *Service) {
	if s != nil {
		s.stop()
		s.Cancel()
		s.discardOnClose()
	}
}
func (s *Service) endOperation() {
	s.mu.Lock()
	s.busy = false
	s.applying = false
	s.cancel = nil
	s.mu.Unlock()
	s.discardOnClose()
}
func (s *Service) discardOnClose() {
	if s.life.Err() == nil {
		return
	}
	s.mu.Lock()
	if s.busy {
		s.mu.Unlock()
		return
	}
	plans := s.plans
	s.plans = make(map[string]prepared)
	s.mu.Unlock()
	for _, p := range plans {
		_ = os.RemoveAll(p.Stage)
	}
}
func requiresManualUpdate(local Local) bool {
	return local.Path != "" && !local.Managed && (local.Source == "config" || local.Source == "配置指定")
}

func (s *Service) GetTools() []Tool {
	out := []Tool{}
	values := map[string]string{}
	if s.opts.ReadTools != nil {
		values = s.opts.ReadTools()
	}
	for _, name := range s.opts.ToolNames {
		p, err := ResolveTool(name, values[name])
		v := Tool{Name: name, Configured: values[name], Path: p}
		if err != nil {
			v.Error = err.Error()
		}
		out = append(out, v)
	}
	return out
}
func (s *Service) ConfigureTools(values map[string]string) error {
	if s.opts.SaveTools == nil {
		return errors.New("不支持工具配置")
	}
	for name, value := range values {
		valid := false
		for _, n := range s.opts.ToolNames {
			if name == n {
				valid = true
			}
		}
		if !valid {
			return errors.New("未知工具")
		}
		if value != "" {
			if _, err := ResolveTool(name, value); err != nil {
				return err
			}
		}
	}
	return s.opts.SaveTools(values)
}
func (s *Service) PickExecutable() (string, error) {
	if s.opts.PickFile == nil {
		return "", errors.New("文件选择不可用")
	}
	return s.opts.PickFile()
}
func client() *http.Client {
	return &http.Client{Timeout: 30 * time.Minute, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 10 {
			return errors.New("重定向过多")
		}
		return secureURL(req.URL.String())
	}}
}
func get(ctx context.Context, raw string, source Source, limit int64) ([]byte, error) {
	u, err := source.URL(raw)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, "GET", u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := client().Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("更新服务器 HTTP %d", resp.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err == nil && int64(len(b)) > limit {
		err = errors.New("响应超过大小限制")
	}
	return b, err
}

func (s *Service) UseUserDirectory(id string) error {
	if id == "app" {
		return errors.New("主程序必须更新原位置")
	}
	if _, ok := s.def(id); !ok {
		return errors.New("未知组件")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.busy {
		return errors.New("更新进行中")
	}
	s.userInstall[id] = true
	return atomicJSON(filepath.Join(s.opts.DataDir, "install-location.json"), s.userInstall)
}
func (s *Service) refreshLocal() {
	for _, d := range s.defs() {
		v := s.local(d)
		s.mu.Lock()
		item := s.items[d.ID]
		item.Current = v.Version
		item.Path = v.Path
		item.Source = v.Source
		s.items[d.ID] = item
		s.mu.Unlock()
	}
}

func (s *Service) ReportRecoveryError(message string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lastError = "恢复上次更新失败：" + message
}

// ConfirmReady reports whether this window has just completed an update restart.
func (s *Service) ConfirmReady() (bool, error) {
	s.confirmMu.Lock()
	defer s.confirmMu.Unlock()
	if s.opts.DataDir == "" || os.Getenv("MEDIA_UPDATE_CONFIRM") != s.opts.DataDir {
		return false, nil
	}
	journal, err := os.ReadFile(filepath.Join(s.opts.DataDir, "transaction.json"))
	if err != nil {
		return false, err
	}
	var t transaction
	if err = json.Unmarshal(journal, &t); err != nil {
		return false, err
	}
	if t.Dir != s.opts.DataDir {
		return false, errors.New("更新日志路径不匹配")
	}
	for id, r := range t.Records {
		// Old receipts may refer to a manually replaced or removed component.
		if !t.updatedComponent(r.Path) {
			continue
		}
		d, ok := s.def(id)
		if !ok {
			continue
		}
		v, err := probeVersion(r.Path, d.VersionArgs)
		if err != nil {
			return false, err
		}
		if Compare(v, r.Version) != 0 {
			return false, errors.New("更新后组件版本验证失败")
		}
	}
	if err := ConfirmStartup(s.opts.DataDir); err != nil {
		return false, err
	}
	// When upgrading directly from an old release, its helper still owns the
	// transaction and will discard the journal without cleaning its downloads.
	for _, op := range t.Ops {
		if err := cleanLegacyOperation(op); err != nil {
			s.logf("清理旧更新包失败：%v", err)
		}
	}
	return true, nil
}
