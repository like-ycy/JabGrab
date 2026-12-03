//go:build !windows

package updatecore

import (
	"os"
	"os/exec"
	"syscall"
)

const crossDeviceErr = syscall.EXDEV

func hide(cmd *exec.Cmd)                { cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true} }
func configureAppLaunch(cmd *exec.Cmd)  { hide(cmd) }
func executable(info os.FileInfo) bool  { return info.Mode()&0111 != 0 }
func replaceFile(from, to string) error { return os.Rename(from, to) }
func lockFile(path string) (*os.File, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}
func alive(pid int) bool { return syscall.Kill(pid, 0) == nil }
