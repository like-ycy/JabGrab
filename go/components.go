package main

import (
	"errors"
	"fmt"

	"jabgrab/internal/component"
	"jabgrab/internal/locate"
	"jabgrab/internal/updatecore"
)

type componentDef struct {
	Name, Label, Binary string
	Protocol            int
	Optional            bool
}

func componentDefs() []componentDef {
	return []componentDef{
		{Name: locate.NameScraper, Label: "爬取程序", Binary: "jab-scrape", Protocol: 1},
		{Name: locate.NameDlr, Label: "下载器", Binary: "N_m3u8DL-RE", Protocol: 1},
	}
}
func findComponentDef(name string) (componentDef, bool) {
	for _, def := range componentDefs() {
		if def.Name == name {
			return def, true
		}
	}
	return componentDef{}, false
}

type ComponentDTO struct {
	Name  string `json:"name"`
	Label string `json:"label"`
	// State：missing/outdated/ready/corrupt/incompatible，见 component.State。
	State            string `json:"state"`
	InstalledVersion string `json:"installedVersion"`
	AvailableVersion string `json:"availableVersion"`
	Protocol         int    `json:"protocol"`
	// Size 是待下载包的字节数；0 表示清单里没有（还没拿到可用清单）。
	Size int64 `json:"size"`
	// Source 是当前实际生效的来源（配置指定/组件/随包/程序同级目录/开发目录/PATH），
	// 空表示没有可用的可执行文件。
	Source string `json:"source"`
	Path   string `json:"path"`
	// CanInstall 表示「现在点下载能成功」，依赖清单里是否有本平台的包。
	CanInstall bool `json:"canInstall"`
	// OnDemand 是用户的开关状态；关掉时界面只展示状态、不提供下载入口。
	OnDemand bool `json:"onDemand"`
	Optional bool `json:"optional"`
	// Installing 表示此刻有安装任务在跑。前端切走页面再回来时要靠它恢复
	// 「正在下载」的按钮状态 —— 只靠后续事件的话，重挂载后的界面看起来像什么
	// 都没发生，用户会再点一次下载。
	Installing    bool  `json:"installing"`
	ProgressDone  int64 `json:"progressDone"`
	ProgressTotal int64 `json:"progressTotal"`
	// Message 是给人看的一句话，说明为什么不能装 / 为什么不可用。
	Message string `json:"message"`
}

// Legacy manager reads existing installations and handles explicit legacy removal.
type componentService struct{ manager *component.Manager }

func newComponentService() *componentService {
	dir, err := component.DefaultDir()
	if err != nil {
		return &componentService{}
	}
	return newComponentServiceAt(dir)
}
func newComponentServiceAt(dir string) *componentService {
	return &componentService{manager: component.New(dir)}
}
func (s *componentService) available() bool { return s != nil && s.manager != nil }
func (s *componentService) path(name string) string {
	if !s.available() {
		return ""
	}
	return s.manager.Path(name)
}
func (s *componentService) rootDir() string {
	if !s.available() {
		return ""
	}
	return s.manager.Root()
}
func (a *App) ListComponents() []ComponentDTO {
	out := []ComponentDTO{}
	var states []updatecore.Item
	if a.Updates != nil {
		states = a.Updates.GetState().Items
	}
	a.mu.Lock()
	enabled := a.cfg.ComponentsOnDemandEnabled()
	a.mu.Unlock()
	for _, d := range componentDefs() {
		p, src := a.componentInUse(d.Name)
		v := ComponentDTO{Name: d.Name, Label: d.Label, Protocol: d.Protocol, Path: p, Source: src, OnDemand: enabled, State: "missing"}
		if p != "" {
			v.State = "ready"
		}
		for _, s := range states {
			if s.ID != d.Name {
				continue
			}
			v.InstalledVersion = s.Current
			v.AvailableVersion = s.Latest
			v.Size = s.Size
			v.Message = s.Message
			v.CanInstall = true
			v.Installing = s.State == "downloading"
			v.ProgressDone = s.Downloaded
			v.ProgressTotal = s.Size
			if s.State == "available" && p != "" {
				v.State = "outdated"
			}
			if s.State == "unavailable" {
				v.CanInstall = false
			}
		}
		out = append(out, v)
	}
	return out
}
func (a *App) InstallComponent(name string) error {
	if _, ok := findComponentDef(name); !ok {
		return fmt.Errorf("未知组件：%s", name)
	}
	if err := a.Updates.Check(); err != nil {
		return err
	}
	return a.Updates.Download([]string{name})
}
func (a *App) RemoveComponent(name string) error {
	if a.Updates != nil && a.Updates.Managed(name).Path != "" {
		return errors.New("当前组件由更新中心管理，请使用更新或外部路径配置")
	}
	if _, ok := findComponentDef(name); !ok {
		return fmt.Errorf("未知组件：%s", name)
	}
	if !a.components.available() {
		return nil
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.starting || a.updateReserved || a.runner != nil && a.runner.Running() {
		return errors.New("任务或更新正在进行")
	}
	return a.components.manager.Remove(a.ctx, name)
}
func (a *App) componentInUse(name string) (string, string) {
	a.mu.Lock()
	cfg := a.cfg
	a.mu.Unlock()

	switch name {
	case locate.NameScraper:
		if argv, _, src, err := locate.ScrapeSource(cfg, a.candidates(name)...); err == nil && len(argv) > 0 {
			return argv[0], src
		}
	case locate.NameDlr:
		if p, src, err := locate.Dlr(cfg, a.candidates(name)...); err == nil {
			return p, src
		}
	}
	return "", ""
}
func (a *App) candidates(name string) []locate.Candidate {
	if a.Updates != nil {
		if v := a.Updates.Managed(name); v.Path != "" {
			return []locate.Candidate{{Path: v.Path, Source: locate.SourceComponent}}
		}
	}
	if !a.components.available() {
		return nil
	}
	if p := a.components.path(name); p != "" {
		return []locate.Candidate{{Path: p, Source: locate.SourceComponent}}
	}
	return nil
}
func (a *App) resolveComponent(name string) []locate.Candidate { return a.candidates(name) }
func (a *App) CancelInstall(name string) error                 { a.Updates.Cancel(); return nil }
