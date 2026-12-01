//go:build darwin

package trash

import (
	"fmt"
	"os/exec"
	"strings"
)

// script 经 argv 接收路径再交给访达：路径里带引号、反斜杠或 AppleScript
// 关键字时也只是普通字符串，不会被当成脚本代码重新解析。
const script = `on run argv
	tell application "Finder" to delete (POSIX file (item 1 of argv) as alias)
end run`

func move(path string) error {
	out, err := exec.Command("osascript", "-e", script, "--", path).CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if msg != "" {
			return fmt.Errorf(
				"访达没能把它移入废纸篓（首次使用可能需要在「系统设置 → 隐私与安全性 → 自动化」里允许 JabGrab 控制访达）: %s",
				msg)
		}
		return fmt.Errorf(
			"访达没能把它移入废纸篓（首次使用可能需要在「系统设置 → 隐私与安全性 → 自动化」里允许 JabGrab 控制访达）: %w",
			err)
	}
	return nil
}
