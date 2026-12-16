package main

import (
	"errors"
	"path/filepath"

	"github.com/wailsapp/wails/v3/pkg/application"

	"jabgrab/internal/config"
	"jabgrab/internal/locate"
	"jabgrab/internal/updatecore"
	"jabgrab/internal/version"
)

func (a *App) initUpdates() {
	base, _ := config.Dir()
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
		Quit: func() {
			if desktop := application.Get(); desktop != nil {
				desktop.Quit()
			}
		},
		Notify: func(title, message string) {
			if a.ctx == nil {
				return
			}
			if desktop := application.Get(); desktop != nil {
				desktop.Dialog.Warning().SetTitle(title).SetMessage(message).Show()
			}
		},
		Log: func(format string, args ...any) {
			if a.ctx != nil {
				a.logWarningf(format, args...)
			}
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
			if len(argv) > 1 {
				return updatecore.Local{Path: argv[0], Source: src, Indirect: true}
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
		},
	})
	if recoveryErr != nil {
		a.Updates.ReportRecoveryError(recoveryErr.Error())
	}
}
