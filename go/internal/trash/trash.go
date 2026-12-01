// Package trash 把文件移入系统回收站（macOS 的废纸篓 / Windows 的回收站）。
//
// 与 os.Remove 的根本区别：进回收站的文件用户还能从系统界面还原，
// 删错了不至于直接损失一部片子。各平台的实现分别走系统自己的回收站机制，
// 跨卷、外接盘也按系统的习惯处理，而不是自己拼一个“假的回收站目录”。
package trash

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Move 把 path 移入回收站。
func Move(path string) error {
	p := strings.TrimSpace(path)
	if p == "" {
		return errors.New("没有可删除的文件")
	}
	// 相对路径会按 JabGrab 进程的工作目录解析，转成绝对路径再交给系统。
	if abs, err := filepath.Abs(p); err == nil {
		p = abs
	}
	if _, err := os.Lstat(p); err != nil {
		return fmt.Errorf("文件不可用: %w", err)
	}
	return move(p)
}
