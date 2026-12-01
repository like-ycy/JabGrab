//go:build !darwin && !windows

package trash

import "errors"

// move 只在 macOS / Windows 上有意义；其它系统没有统一的回收站入口。
func move(path string) error {
	return errors.New("当前系统不支持移动到回收站")
}
