package main

import (
	"errors"
	"path/filepath"

	wr "github.com/wailsapp/wails/v2/pkg/runtime"

	"jabgrab/internal/config"
	"jabgrab/internal/locate"
	"jabgrab/internal/updatecore"
	"jabgrab/internal/version"
)

func (a *App) initUpdates() {
	base, _ := config.Dir()
	legacyConfig, _ := config.Load()
	dir := filepath.Join(base, "updates")
	recoveryErr := updatecore.Recover(dir)
	a.Updates = updatecore.New(updatecore.Options{Project: "grabber", Repo: "like-ycy/JabGrab", Version: version.Version, PublicKey: "mMnm315hZpVg5hV0GbEJrpo0uqsyutG23AYTA8YL+d8=", DataDir: dir, AppName: "JabGrab", ExeName: "jabgrab",
		Reserve: func(ids []string) (func(), error) {
			a.mu.Lock()
			defer a.mu.Unlock()
			if a.starting || a.runner != nil && a.runner.Running() {
				return nil, errors.New("任务正在运行，请等待任务结束")
			}
			if a.updateReserved {
				return nil, errors.New("正在更新")
			}
			a.updateReserved = true
			return func() { a.mu.Lock(); a.updateReserved = false; a.mu.Unlock() }, nil
		},
		Quit: func() { wr.Quit(a.ctx) }, PickFile: func() (string, error) {
			return wr.OpenFileDialog(a.ctx, wr.OpenDialogOptions{Title: "选择可执行文件"})
		}, ToolNames: []string{"ffmpeg"}, ReadTools: func() map[string]string {
			a.mu.Lock()
			defer a.mu.Unlock()
			return map[string]string{"ffmpeg": a.cfg.FFmpegPath}
		}, SaveTools: func(values map[string]string) error {
			a.mu.Lock()
			cfg := a.cfg
			a.mu.Unlock()
			cfg.FFmpegPath = values["ffmpeg"]
			_, err := a.SaveConfig(cfg)
			return err
		},
		Components: []updatecore.Component{{ID: "scraper", Label: "Python 爬取程序", Binary: "jab-scrape", Protocol: 1}, {ID: "dlre", Label: "N_m3u8DL-RE", Binary: "N_m3u8DL-RE", Protocol: 1}}, Locate: func(id string) updatecore.Local {
			a.mu.Lock()
			cfg := a.cfg
			a.mu.Unlock()
			v := a.Updates.Managed(id)
			if id == "dlre" {
				p, src, _ := locate.Dlr(cfg, a.candidates(id)...)
				if v.Path == p && p != "" {
					return v
				}
				return updatecore.Local{Path: p, Source: src, Managed: src == locate.SourceBundled || src == locate.SourceComponent}
			}
			argv, _, src, _ := locate.ScrapeSource(cfg, a.candidates(id)...)
			if len(argv) == 0 {
				return updatecore.Local{}
			}
			if v.Path == argv[0] && v.Path != "" {
				return v
			}
			return updatecore.Local{Path: argv[0], Source: src, Managed: src == locate.SourceBundled || src == locate.SourceComponent}
		}, Changed: func(id, p string) error {
			a.mu.Lock()
			a.dlrVer = ""
			a.dlrVerFor = ""
			a.mu.Unlock()
			a.emit("component:done", map[string]string{"name": id, "version": a.Updates.Managed(id).Version, "path": p})
			return nil
		}, LegacyMirror: legacyConfig.ComponentMirror,
	})
	if recoveryErr != nil {
		a.Updates.ReportRecoveryError(recoveryErr.Error())
	}
}
