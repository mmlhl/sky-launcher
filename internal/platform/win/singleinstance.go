// @summary 基于命名互斥锁的单实例控制与已有窗口置前激活
package win

import (
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	procCreateMutexW          = kernel32.NewProc("CreateMutexW")
	procFindWindowW           = user32.NewProc("FindWindowW")
	procIsIconic              = user32.NewProc("IsIconic")
	procAllowSetForegroundWin = user32.NewProc("AllowSetForegroundWindow")
)

const (
	errorAlreadyExists = 183
	swRestore          = 9
)

var (
	mutexMu     sync.Mutex
	mutexHandle uintptr
)

// TryAcquireSingleInstance 尝试获取命名单实例互斥锁；若已存在则返回 false。
func TryAcquireSingleInstance(name string) bool {
	namePtr, _ := syscall.UTF16PtrFromString(name)
	h, _, callErr := procCreateMutexW.Call(0, 0, uintptr(unsafe.Pointer(namePtr)))
	if h == 0 {
		return true
	}
	if errno, ok := callErr.(syscall.Errno); ok && errno == errorAlreadyExists {
		_ = windows.CloseHandle(windows.Handle(h))
		return false
	}
	mutexMu.Lock()
	if mutexHandle != 0 {
		_ = windows.CloseHandle(windows.Handle(mutexHandle))
	}
	mutexHandle = h
	mutexMu.Unlock()
	return true
}

// ReleaseSingleInstance 释放当前持有的单实例互斥锁。
func ReleaseSingleInstance() {
	mutexMu.Lock()
	h := mutexHandle
	mutexHandle = 0
	mutexMu.Unlock()
	if h != 0 {
		_ = windows.CloseHandle(windows.Handle(h))
	}
}

// AllowSetForegroundWindow 显式允许指定 PID 的运行中实例将自身窗口带到前台。
func AllowSetForegroundWindow(pid uint32) {
	if pid == 0 {
		return
	}
	_, _, _ = procAllowSetForegroundWin.Call(uintptr(pid))
}

// FocusWindowHandle 将指定窗口句柄显示并置前；若已隐藏到托盘则先 SW_SHOW，若最小化则再 SW_RESTORE。
func FocusWindowHandle(hwnd uintptr) bool {
	if hwnd == 0 {
		return false
	}
	if ok, _, _ := procIsWindow.Call(hwnd); ok == 0 {
		return false
	}
	_, _, _ = procShowWindow.Call(hwnd, swShow)
	if iconic, _, _ := procIsIconic.Call(hwnd); iconic != 0 {
		_, _, _ = procShowWindow.Call(hwnd, swRestore)
	}
	_, _, _ = procSetForeground.Call(hwnd)
	return true
}

// FocusWindowByTitle 查找指定标题窗口并置前；若隐藏则先显示，若最小化则先恢复。
func FocusWindowByTitle(title string) bool {
	t, _ := syscall.UTF16PtrFromString(title)
	h, _, _ := procFindWindowW.Call(0, uintptr(unsafe.Pointer(t)))
	return FocusWindowHandle(h)
}
