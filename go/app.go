package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"sync"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"

	"jabgrab/internal/appearance"
	"jabgrab/internal/config"
	"jabgrab/internal/locate"
	"jabgrab/internal/pipeline"
	"jabgrab/internal/player"
	"jabgrab/internal/proc"
	"jabgrab/internal/reveal"
	"jabgrab/internal/trash"
	"jabgrab/internal/updatecore"
	"jabgrab/internal/version"
)

// LogLine 是推给前端的一行日志。
type LogLine struct {
	Level string `json:"level"`
	Text  string `json:"text"`
}

// BootInfo 是前端启动时拿到的全部环境信息。
type BootInfo struct {
	AppVersion string        `json:"appVersion"`
	Config     config.Config `json:"config"`
	ConfigPath string        `json:"configPath"`
	Issues     []string      `json:"issues"`
	DlrPath    string        `json:"dlrPath"`
	DlrSource  string        `json:"dlrSource"`
	DlrVersion string        `json:"dlrVersion"`
	ScrapeCmd  []string      `json:"scrapeCmd"`
	ScrapeSrc  string        `json:"scrapeSource"`
	ScrapeErr  string        `json:"scrapeErr"`
	FFmpegPath string        `json:"ffmpegPath"`
	FFmpegSrc  string        `json:"ffmpegSource"`
	// Components 是各外部组件的状态，与 ListComponents 同源；放一份在这里是
	// 为了让首屏一次请求就能画出设置页，不必再等一次往返。
	Components []ComponentDTO `json:"components"`
	// ComponentsDir 是已安装组件的落盘目录，出问题时用户要能直接找到它。
	ComponentsDir string         `json:"componentsDir"`
	State         pipeline.State `json:"state"`
}

// App 是绑定给前端的后端对象。
type App struct {
	Updates        *updatecore.Service
	updateReserved bool
	starting       bool

	ctx context.Context

	mu        sync.Mutex
	cfg       config.Config
	runner    *pipeline.Runner
	dlrVer    string
	dlrVerFor string

	// verMu 只保护版本号探测的去重表。
	verMu      sync.Mutex
	verProbing map[string]bool

	// components 管理按需下载的外部组件（清单缓存、安装、卸载）。
	components *componentService
	// installMu 只保护下面两个 map，与 a.mu 分开：安装进度每 100ms 更新一次，
	// 混进 a.mu 会让「刷新状态」与「下载进度」互相阻塞。
	installMu       sync.Mutex
	installs        map[string]bool
	installProgress map[string][2]int64
	installCancel   map[string]context.CancelFunc
}

func NewApp() *App {
	a := &App{}
	a.initUpdates()
	return a
}

func (a *App) ServiceStartup(ctx context.Context, _ application.ServiceOptions) error {
	a.ctx = ctx

	cfg, loadErr := config.Load()
	if loadErr != nil {
		// 文件存在但读不出来（多半是手改出语法错误）：保留原文件让用户修，
		// 绝不能拿默认值覆盖掉他的保存路径、站点和下载参数。
		a.logWarningf("读取配置失败，本次使用默认值（磁盘上的原文件保持不变）: %v", loadErr)
	} else if !config.Exists() {
		// 仅首次运行才落盘默认配置，方便用户直接改文件
		saved, err := config.Save(cfg)
		if err != nil {
			a.logWarningf("写入默认配置失败: %v", err)
		}
		cfg = saved
	}

	a.components = newComponentService()

	a.mu.Lock()
	a.cfg = cfg
	a.runner = pipeline.New(cfg, pipeline.Hooks{
		OnState: func(s pipeline.State) {
			a.emit("pipeline:state", s)
		},
		OnLog: func(level, text string) {
			a.emit("pipeline:log", LogLine{Level: level, Text: text})
		},
		Resolve: a.resolveComponent,
	})
	a.mu.Unlock()
	updatecore.Start(a.Updates)
	return nil
}

// emit 把一个事件推给前端。上下文未就绪时静默丢弃：组件安装是异步的，
// 窗口可能在下载途中就被关掉。
func (a *App) emit(event string, payload any) {
	if a.ctx == nil {
		return
	}
	if desktop := application.Get(); desktop != nil {
		desktop.Event.Emit(event, payload)
	}
}

func (a *App) ServiceShutdown() error {
	updatecore.Close(a.Updates)
	a.mu.Lock()
	runner := a.runner
	a.mu.Unlock()
	if runner != nil {
		runner.Stop()
	}
	return nil
}

func (a *App) logWarningf(format string, args ...any) {
	if desktop := application.Get(); desktop != nil && desktop.Logger != nil {
		desktop.Logger.Warn(fmt.Sprintf(format, args...))
	}
}

// Boot 返回配置、环境自检结果与当前任务状态。
func (a *App) Boot() BootInfo {
	a.mu.Lock()
	cfg := a.cfg
	runner := a.runner
	a.mu.Unlock()

	info := BootInfo{Config: cfg, AppVersion: version.Version}
	if p, err := config.Path(); err == nil {
		info.ConfigPath = p
	}
	info.Issues = cfg.Check()

	if p, src, err := locate.Dlr(cfg, a.candidates(locate.NameDlr)...); err == nil {
		info.DlrPath, info.DlrSource = p, src
		// 版本号要起一次子进程（慢盘/杀软扫描时可达数秒），首屏不等它：
		// 先用缓存，没有就后台探测，完成后经 dlr:version 事件补画。
		info.DlrVersion = a.cachedDlrVersion(p)
		if info.DlrVersion == "" {
			go a.probeDlrVersion(p)
		}
	} else {
		info.Issues = append(info.Issues, err.Error())
	}

	if argv, _, src, err := locate.ScrapeSource(cfg, a.candidates(locate.NameScraper)...); err == nil {
		info.ScrapeCmd, info.ScrapeSrc = argv, src
	} else {
		info.ScrapeErr = err.Error()
		info.Issues = append(info.Issues, err.Error())
	}

	// ffmpeg 的「附近目录」取下载器所在目录：便携部署常把两者放在一起。
	var near []string
	if info.DlrPath != "" {
		near = append(near, filepath.Dir(info.DlrPath))
	}
	info.FFmpegPath, info.FFmpegSrc = locate.FFmpeg(cfg, near, a.candidates(locate.NameFFmpeg)...)

	if a.components.available() {
		info.ComponentsDir = a.components.rootDir()
	}
	info.Components = a.ListComponents()

	if runner != nil {
		info.State = runner.Snapshot()
	}
	return info
}

// SaveConfig 保存配置并返回最新的自检结果。
func (a *App) SaveConfig(cfg config.Config) (BootInfo, error) {
	cfg.PushRecentTxt(cfg.TxtPath)
	// Save 会补全默认值，必须用它的返回值更新运行态，否则用户清空某个字段后
	// 会出现「盘上已修正、内存里还是空」的错位，保存后当次会话反而起不来。
	cfg, err := config.Save(cfg)
	if err != nil {
		return BootInfo{}, err
	}

	a.mu.Lock()
	a.cfg = cfg
	runner := a.runner
	a.mu.Unlock()

	if runner != nil {
		runner.UpdateConfig(cfg)
	}
	return a.Boot(), nil
}

// SelectTxt 弹出文件选择框选 txt。
func (a *App) SelectTxt() (string, error) {
	a.mu.Lock()
	def := a.cfg.TxtPath
	a.mu.Unlock()

	desktop := application.Get()
	if a.ctx == nil || desktop == nil {
		return "", errors.New("应用尚未初始化")
	}
	dialog := desktop.Dialog.OpenFile().
		SetTitle("选择待下载 URL 列表（txt）").
		AddFilter("文本文件 (*.txt)", "*.txt")
	if dir := dirOf(def); dir != "" {
		dialog.SetDirectory(dir)
	}
	return dialog.PromptForSingleSelection()
}

// SelectDir 弹出目录选择框。
func (a *App) SelectDir() (string, error) {
	a.mu.Lock()
	def := a.cfg.SaveDir
	a.mu.Unlock()

	desktop := application.Get()
	if a.ctx == nil || desktop == nil {
		return "", errors.New("应用尚未初始化")
	}
	dialog := desktop.Dialog.OpenFile().
		SetTitle("选择视频保存目录").
		CanCreateDirectories(true).
		CanChooseDirectories(true).
		CanChooseFiles(false)
	if def != "" {
		dialog.SetDirectory(def)
	}
	return dialog.PromptForSingleSelection()
}

// SelectDlr 选择 N_m3u8DL-RE 可执行文件。
func (a *App) SelectDlr() (string, error) {
	desktop := application.Get()
	if a.ctx == nil || desktop == nil {
		return "", errors.New("应用尚未初始化")
	}
	return desktop.Dialog.OpenFile().
		SetTitle("选择 N_m3u8DL-RE 可执行文件").
		PromptForSingleSelection()
}

// SelectPlayer 选择自定义播放器（如 Windows 上的 PotPlayer.exe）。
func (a *App) SelectPlayer() (string, error) {
	desktop := application.Get()
	if a.ctx == nil || desktop == nil {
		return "", errors.New("应用尚未初始化")
	}
	dialog := desktop.Dialog.OpenFile().
		SetTitle("选择播放器可执行文件（留空则用系统默认）")
	// 只对 Windows 限扩展名：macOS 上用户往往要选 .app 包，限死了反而选不到。
	if goruntime.GOOS == "windows" {
		dialog.AddFilter("可执行文件 (*.exe)", "*.exe")
	}
	return dialog.PromptForSingleSelection()
}

// PlayFile 用配置好的播放器打开成品视频（列表里每行的「播放」按钮）。
//
// 用的是当前配置而不是启动时的那份：设置页改完播放器路径立刻生效。
func (a *App) PlayFile(path string) error {
	a.mu.Lock()
	playerPath := a.cfg.PlayerPath
	a.mu.Unlock()

	return player.Open(playerPath, path)
}

// RevealFile 在系统文件管理器里打开成品视频所在的目录（列表里每行的「打开文件夹」）。
//
// macOS 打开访达并选中这一条，Windows 打开资源管理器；成品被手动删掉时退化成
// 只打开目录，不报「找不到」——那时用户正想去看那个目录里还剩什么。
func (a *App) RevealFile(path string) error {
	return reveal.Dir(path)
}

// OpenSaveDir 在文件管理器里打开保存目录（工具栏的「文件夹」按钮）。
//
// 用当前配置而不是启动时那份：设置页改完保存目录立刻生效。目录还没建出来时
// 顺手建一个 —— 用户点这个按钮就是想看下载落到哪儿，报「目录不存在」帮不上忙。
func (a *App) OpenSaveDir() error {
	a.mu.Lock()
	dir := a.cfg.SaveDir
	a.mu.Unlock()

	if strings.TrimSpace(dir) == "" {
		return errors.New("还没有设置视频保存目录")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("保存目录不存在且无法创建: %w", err)
	}
	return reveal.OpenDir(dir)
}

// Start 启动流水线，立即返回，进度通过事件推送。
func (a *App) Start() error {
	a.mu.Lock()
	if a.updateReserved || a.starting {
		a.mu.Unlock()
		return errors.New("更新或启动正在进行，请稍候")
	}
	a.starting = true
	started := false
	defer func() {
		if !started {
			a.mu.Lock()
			a.starting = false
			a.mu.Unlock()
		}
	}()
	runner := a.runner
	cfg := a.cfg
	a.mu.Unlock()

	if runner == nil {
		return errors.New("应用尚未初始化")
	}
	if runner.Running() {
		return errors.New("任务已在运行中")
	}
	if strings.TrimSpace(cfg.TxtPath) == "" {
		return errors.New("请先在设置里选择待下载 txt 文件")
	}
	if issues := cfg.Check(); len(issues) > 0 {
		return fmt.Errorf("配置有问题: %s", strings.Join(issues, "；"))
	}
	// 提前拦住：ffmpeg 缺失时 dl-re 启动即崩，等用户点开始后再逐条失败体验很差。
	// 定位链会查组件、随包、PATH 与「下载器同目录」（便携部署的常见摆法）。
	if dlr, _, err := locate.Dlr(cfg, a.candidates(locate.NameDlr)...); err == nil {
		if _, _, ferr := locate.RequireFFmpeg(cfg, []string{filepath.Dir(dlr)}, a.candidates(locate.NameFFmpeg)...); ferr != nil {
			return ferr
		}
	}

	started = true
	go func() {
		defer func() { a.mu.Lock(); a.starting = false; a.mu.Unlock() }()
		if err := runner.Run(context.Background()); err != nil {
			a.emit("pipeline:log", LogLine{
				Level: "error",
				Text:  err.Error(),
			})
		}
	}()
	return nil
}

// ClearDownloaded 把本轮已下好（完成 / 已存在）的 URL 从 txt 里删掉，并清空界面上的队列。
//
// 一次几十条里总掺着几条失败或没跑到，所以只删成功的那些：剩下的恰好就是
// 下一轮要重试的清单，再点「开始」只跑这几条。失败的、未处理的、注释与空行
// 全部原样留在文件里。
//
// 删完之后列表也一起清空：txt 里成功的行已经没了，界面上再挂着上一轮的完成
// 状态只会让人以为还有活没干完；下一次「开始」本来就从剩下的几行重新建队列。
func (a *App) ClearDownloaded() (pipeline.PruneResult, error) {
	a.mu.Lock()
	runner := a.runner
	cfg := a.cfg
	a.mu.Unlock()

	if runner == nil {
		return pipeline.PruneResult{}, errors.New("应用尚未初始化")
	}
	// 运行中不动文件：状态还在往外推，删完列表与文件必然对不上，
	// 而且此时被删的行里可能正有一条马上要重试。
	if runner.Running() {
		return pipeline.PruneResult{}, errors.New("任务正在运行，请先停止再清理")
	}
	if strings.TrimSpace(cfg.TxtPath) == "" {
		return pipeline.PruneResult{}, errors.New("请先在设置里选择待下载 txt 文件")
	}

	var done []string
	for _, it := range runner.Snapshot().Items {
		// 除了状态，还要有成品的实际路径才算「已下好」：状态是流水线自己标的，
		// 路径是它当时找到的文件。两者对不上时宁可把这行留在 txt 里，
		// 也别把一个其实没落地的 URL 从清单上抹掉（清掉就再也想不起来要下它了）。
		if pipeline.Downloaded(it.Status) && it.Path != "" {
			done = append(done, it.URL)
		}
	}

	// 改写用户文件前先留一份备份（配置目录 txt.bak），误清理还能找回来。
	// 备份失败不拦清理：它只是保险，不是前置条件。
	if backup, berr := backupTxt(cfg.TxtPath); berr != nil {
		a.emit("pipeline:log", LogLine{Level: "warn", Text: "清理前备份 txt 失败（继续清理）: " + berr.Error()})
	} else if backup != "" {
		a.emit("pipeline:log", LogLine{Level: "debug", Text: "清理前已备份清单到 " + backup})
	}

	res, err := pipeline.PruneURLs(cfg.TxtPath, done)
	if err != nil {
		// txt 没改成，队列保持原样：让用户看得见哪几条还没处理。
		return res, err
	}
	if rerr := runner.Reset(); rerr != nil {
		// 清队列只是收尾，txt 已经处理过了；真失败也只提示，不回滚。
		a.emit("pipeline:log", LogLine{Level: "warn", Text: "清单已清理，但队列未能清空: " + rerr.Error()})
	}
	return res, nil
}

// Stop 停止当前任务（杀掉 dl-re / 爬取进程组）。
func (a *App) Stop() {
	a.mu.Lock()
	runner := a.runner
	a.mu.Unlock()
	if runner != nil {
		runner.Stop()
	}
}

// RetryTask 只重跑队列里的一条（失败 / 已取消行的「重试」按钮）。
func (a *App) RetryTask(idx int) error {
	a.mu.Lock()
	runner := a.runner
	a.mu.Unlock()
	if runner == nil {
		return errors.New("应用尚未初始化")
	}
	if runner.Running() {
		return errors.New("任务正在运行，请先停止")
	}
	go func() {
		if err := runner.RunOne(context.Background(), idx); err != nil {
			a.emit("pipeline:log", LogLine{Level: "error", Text: err.Error()})
		}
	}()
	return nil
}

// RemoveTask 把一条任务从本轮队列里移除（不动 txt）。
// 运行中只允许移除已经跑完的行，队列在收尾时统一剔除。
func (a *App) RemoveTask(idx int) error {
	a.mu.Lock()
	runner := a.runner
	a.mu.Unlock()
	if runner == nil {
		return errors.New("应用尚未初始化")
	}
	return runner.RemoveItem(idx)
}

// DeleteResult 是删除单条任务的结果，回给前端写日志。
type DeleteResult struct {
	// Trashed 表示成品确实进了回收站；文件早已不在时为 false（其余步骤照做）。
	Trashed bool `json:"trashed"`
	// Removed / Kept 是 txt 里删掉的 URL 行数与剩余行数；没配置 txt 时都是 0。
	Removed int `json:"removed"`
	Kept    int `json:"kept"`
	// Path 是被改写的 txt 路径，未配置时为空。
	Path string `json:"path"`
}

// DeleteTask 彻底删除一条已下好的任务：成品与完成记录移入系统回收站，URL 从 txt 与队列里移除。
//
// 顺序有讲究：先动回收站——它最可能失败（权限、文件被占用、自动化授权），
// 失败时 txt 与队列原样保留，用户重试一次即可。txt 清理失败时文件已经进回收站，
// 没法回滚，只能如实报错，并把队列行照常移掉，免得列表里留一行打不开的幽灵。
func (a *App) DeleteTask(idx int) (DeleteResult, error) {
	a.mu.Lock()
	runner := a.runner
	cfg := a.cfg
	a.mu.Unlock()

	if runner == nil {
		return DeleteResult{}, errors.New("应用尚未初始化")
	}
	// 运行中队列还在按顺序推进，抽掉一行会让进度与下标对不上。
	if runner.Running() {
		return DeleteResult{}, errors.New("任务正在运行，请先停止再删除")
	}

	st := runner.Snapshot()
	if idx < 0 || idx >= len(st.Items) {
		return DeleteResult{}, errors.New("任务不存在")
	}
	it := st.Items[idx]
	if strings.TrimSpace(it.Path) == "" {
		return DeleteResult{}, errors.New("这一行还没有下载好的成品，无法删除")
	}

	res := DeleteResult{}
	// 文件可能已被用户手动删掉：那就不必再进回收站，后面照常清理清单与队列。
	if _, err := os.Stat(it.Path); err == nil {
		if terr := trash.Move(it.Path); terr != nil {
			return res, terr
		}
		res.Trashed = true
	} else if !errors.Is(err, fs.ErrNotExist) {
		return res, fmt.Errorf("检查成品文件失败: %w", err)
	}
	// 成品旁的完成记录跟着清掉；它删不掉不影响视频已进回收站的事实，warn 后继续。
	if derr := pipeline.RemoveDoneRecord(it.Path); derr != nil {
		a.emit("pipeline:log", LogLine{Level: "warn", Text: "清理完成记录失败（不影响删除）: " + derr.Error()})
	}

	if strings.TrimSpace(cfg.TxtPath) != "" && strings.TrimSpace(it.URL) != "" {
		if backup, berr := backupTxt(cfg.TxtPath); berr != nil {
			a.emit("pipeline:log", LogLine{Level: "warn", Text: "删除前备份 txt 失败（继续删除）: " + berr.Error()})
		} else if backup != "" {
			a.emit("pipeline:log", LogLine{Level: "debug", Text: "删除前已备份清单到 " + backup})
		}
		pr, perr := pipeline.PruneURLs(cfg.TxtPath, []string{it.URL})
		res.Removed, res.Kept, res.Path = pr.Removed, pr.Kept, pr.Path
		if perr != nil {
			if rerr := runner.RemoveItem(idx); rerr != nil {
				perr = errors.Join(perr, rerr)
			}
			if res.Trashed {
				return res, fmt.Errorf("视频已移入回收站，但从 txt 清理 URL 失败: %w", perr)
			}
			return res, perr
		}
	}

	if err := runner.RemoveItem(idx); err != nil {
		// 走到这里时成品与 txt 都已处理，只剩队列行没摘掉（多半是刚好有单条重试开始了）。
		switch {
		case res.Trashed:
			return res, fmt.Errorf("成品已移入回收站，但从队列移除这一行失败: %w", err)
		case res.Removed > 0:
			return res, fmt.Errorf("已从 txt 删除该 URL，但从队列移除这一行失败: %w", err)
		}
		return res, err
	}
	return res, nil
}

// backupTxt 把 txt 原样复制到配置目录的 txt.bak。
func backupTxt(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	dir, err := config.Dir()
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	p := filepath.Join(dir, "txt.bak")
	if err := os.WriteFile(p, data, 0o644); err != nil {
		return "", err
	}
	return p, nil
}

// State 返回当前任务快照，供前端轮询兜底。
func (a *App) State() pipeline.State {
	a.mu.Lock()
	runner := a.runner
	a.mu.Unlock()
	if runner == nil {
		return pipeline.State{}
	}
	return runner.Snapshot()
}

// GetSystemAppearance 返回操作系统当前外观："dark"、"light"。
// macOS 上 WKWebView 的 prefers-color-scheme 会误报，前端「跟随系统」以这里为准；
// 其它平台返回空串，表示让前端回退 media query。
func (a *App) GetSystemAppearance() string {
	return appearance.Get()
}

// dlrVersionDTO 是异步探测完成后补发给前端的版本号。
type dlrVersionDTO struct {
	Path    string `json:"path"`
	Version string `json:"version"`
}

// cachedDlrVersion 只读缓存，不起进程。
func (a *App) cachedDlrVersion(bin string) string {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.dlrVerFor == bin {
		return a.dlrVer
	}
	return ""
}

// probeDlrVersion 后台探测下载器版本（带缓存与去重），完成后推事件给前端。
func (a *App) probeDlrVersion(bin string) {
	a.verMu.Lock()
	if a.verProbing == nil {
		a.verProbing = map[string]bool{}
	}
	if a.verProbing[bin] {
		a.verMu.Unlock()
		return
	}
	a.verProbing[bin] = true
	a.verMu.Unlock()
	defer func() {
		a.verMu.Lock()
		delete(a.verProbing, bin)
		a.verMu.Unlock()
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, bin, "--version")
	proc.Prepare(cmd)
	cmd.Cancel = func() error { return proc.Kill(cmd) }
	out, err := cmd.Output()
	if err != nil {
		return
	}
	v := strings.TrimSpace(strings.SplitN(string(out), "\n", 2)[0])
	// N_m3u8DL-RE 输出形如 "0.6.0+<commit hash>"，界面上只留版本号。
	if i := strings.IndexByte(v, '+'); i >= 0 {
		v = v[:i]
	}
	if len(v) > 120 {
		v = v[:120]
	}

	a.mu.Lock()
	a.dlrVer, a.dlrVerFor = v, bin
	a.mu.Unlock()
	a.emit("dlr:version", dlrVersionDTO{Path: bin, Version: v})
}

func dirOf(p string) string {
	if p == "" {
		return ""
	}
	i := strings.LastIndexAny(p, "/\\")
	if i <= 0 {
		return ""
	}
	return p[:i]
}
