package main

import (
	"embed"
	"fmt"
	"io/fs"
	"log"
	"log/slog"
	"os"

	"github.com/wailsapp/wails/v3/pkg/application"

	"jabgrab/internal/updatecore"
	"jabgrab/internal/version"
)

//go:embed all:frontend/dist
var assets embed.FS

func main() {
	if updatecore.RunHelper() {
		return
	}
	if len(os.Args) > 1 && os.Args[1] == "--version" {
		fmt.Println(version.Version)
		return
	}
	// 不开窗口，只报告运行时定位结果（用于验证发行目录）
	if len(os.Args) > 1 && (os.Args[1] == "--selftest" || os.Args[1] == "-selftest") {
		os.Exit(selfTest())
	}

	app := NewApp()

	assetsFS, err := fs.Sub(assets, "frontend/dist")
	if err != nil {
		log.Fatalf("加载前端资源失败: %v", err)
	}

	desktop := application.New(application.Options{
		Name:        "JabGrab",
		Description: "m3u8 抓取与下载",
		Services: []application.Service{
			application.NewService(app),
			application.NewService(app.Updates),
		},
		Assets: application.AssetOptions{
			Handler: application.AssetFileServerFS(assetsFS),
		},
		Mac: application.MacOptions{
			ApplicationShouldTerminateAfterLastWindowClosed: true,
		},
		// v3 默认丢弃生产日志；保留降级路径的 warning，便于排查配置读取等问题。
		Logger: slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn})),
	})

	// BackgroundColour 是 WebView 加载前的占位底色（亮色背景 token）；
	// 亮/暗切换本身由前端 CSS 负责，切主题时会同步原生窗口底色。
	desktop.Window.NewWithOptions(application.WebviewWindowOptions{
		Title:            "JabGrab",
		Width:            1000,
		Height:           720,
		MinWidth:         900,
		MinHeight:        600,
		URL:              "/",
		BackgroundColour: application.NewRGB(247, 248, 250),
	})

	if err := desktop.Run(); err != nil {
		log.Printf("启动失败: %v", err)
	}
}
