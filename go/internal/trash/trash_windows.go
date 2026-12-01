//go:build windows

package trash

import (
	"errors"
	"fmt"
	"runtime"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	modShell32          = windows.NewLazySystemDLL("shell32.dll")
	procSHFileOperation = modShell32.NewProc("SHFileOperationW")
)

// SHFileOperationW 的操作码与标志位。
const (
	foDelete          = 0x0003 // FO_DELETE
	fofSilent         = 0x0004 // 不弹进度框
	fofNoConfirmation = 0x0010 // 不弹“确定删除？”确认框
	fofAllowUndo      = 0x0040 // 送进回收站而不是直接抹掉
	fofNoErrorUI      = 0x0400 // 出错也不弹系统对话框，错误由调用方展示
)

// shFileOpStruct 对应 Windows 的 SHFILEOPSTRUCTW。
// 字段顺序与 Win64 对齐后的内存布局一致：Go 会按字段类型自动补齐填充。
type shFileOpStruct struct {
	hwnd                  windows.Handle
	wFunc                 uint32
	pFrom                 *uint16
	pTo                   *uint16
	fFlags                uint16
	fAnyOperationsAborted int32
	hNameMappings         uintptr
	lpszProgressTitle     *uint16
}

// move 调用 Shell 的 SHFileOperationW（FO_DELETE + FOF_ALLOWUNDO），
// 文件进入 Windows 资源管理器的回收站，右键「还原」即可找回。
func move(path string) error {
	// COM 必须初始化，Shell 的删除引擎依赖它；而 CoInitialize 与线程绑定，
	// 所以先锁住当前 OS 线程，避免 goroutine 调度到别的线程。
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	// S_FALSE 表示该线程之前已初始化过 COM，但按约定本次调用同样要配一次
	// CoUninitialize，否则线程（Go 会复用）上的 COM 引用计数只增不减。
	if err := windows.CoInitializeEx(0, windows.COINIT_APARTMENTTHREADED|windows.COINIT_DISABLE_OLE1DDE); err == nil ||
		errors.Is(err, syscall.Errno(windows.S_FALSE)) {
		defer windows.CoUninitialize()
	}

	// pFrom 要求以「两个 \0」结尾表示列表结束；UTF16FromString 已带一个。
	from, err := windows.UTF16FromString(path)
	if err != nil {
		return fmt.Errorf("路径无法转换为 UTF-16: %w", err)
	}
	from = append(from, 0)

	op := shFileOpStruct{
		wFunc:  foDelete,
		pFrom:  &from[0],
		fFlags: fofAllowUndo | fofNoConfirmation | fofSilent | fofNoErrorUI,
	}
	ret, _, _ := procSHFileOperation.Call(uintptr(unsafe.Pointer(&op)))
	if ret != 0 {
		return fmt.Errorf("回收站接口返回错误码 %#x", ret)
	}
	if op.fAnyOperationsAborted != 0 {
		return errors.New("回收站操作被取消")
	}
	return nil
}
