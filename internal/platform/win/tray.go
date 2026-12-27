// @summary 纯 Win32 系统托盘图标、隐藏消息窗口与右键菜单封装
package win

import (
	"fmt"
	"runtime"
	"sync"
	"syscall"
	"unsafe"
)

// 托盘相关 Win32 过程。
var (
	procCreatePopupMenu    = user32.NewProc("CreatePopupMenu")
	procAppendMenuW        = user32.NewProc("AppendMenuW")
	procTrackPopupMenu     = user32.NewProc("TrackPopupMenu")
	procDestroyMenu        = user32.NewProc("DestroyMenu")
	procGetCursorPos       = user32.NewProc("GetCursorPos")
	procLoadIconW          = user32.NewProc("LoadIconW")
	procSendMessageW       = user32.NewProc("SendMessageW")
	procGetModuleFileNameW = kernel32.NewProc("GetModuleFileNameW")
	procGetCurrentThreadId = kernel32.NewProc("GetCurrentThreadId")
	procShellNotifyIconW   = shell32.NewProc("Shell_NotifyIconW")
	procExtractIconExW     = shell32.NewProc("ExtractIconExW")
)

const (
	trayClassName   = "SkyLauncherTrayWnd"
	defaultTooltip  = "Sky Launcher"
	defaultShowText = "显示 Sky Launcher"
	defaultQuitText = "退出 Sky Launcher"

	wmCommand      = 0x0111
	wmRButtonUp    = 0x0205
	wmLButtonUp    = 0x0202
	wmTrayMsg      = 0x0400 + 1 // WM_APP + 1
	nimAdd         = 0
	nimDelete      = 2
	nifMessage     = 0x00000001
	nifIcon        = 0x00000002
	nifTip         = 0x00000004
	mfString       = 0x00000000
	mfSeparator    = 0x00000800
	tpmReturnCmd   = 0x0100
	tpmRightButton = 0x0002
	menuShow       = 1001
	menuQuit       = 1002
)

type guid struct {
	Data1 uint32
	Data2 uint16
	Data3 uint16
	Data4 [8]byte
}

type notifyIconData struct {
	CbSize           uint32
	HWnd             uintptr
	UID              uint32
	UFlags           uint32
	UCallbackMessage uint32
	HIcon            uintptr
	SzTip            [128]uint16
	DwState          uint32
	DwStateMask      uint32
	SzInfo           [256]uint16
	UVersion         uint32
	SzInfoTitle      [64]uint16
	DwInfoFlags      uint32
	GuidItem         guid
	HBalloonIcon     uintptr
}

// TrayCallbacks 是托盘交互回调与菜单文案。
type TrayCallbacks struct {
	OnShow    func()
	OnQuit    func()
	ShowLabel string
	QuitLabel string
}

// Tray 表示一个已启动的托盘实例。
type Tray struct {
	hwnd      uintptr
	threadID  uint32
	done      chan struct{}
	closeOnce sync.Once
}

type trayState struct {
	cb        TrayCallbacks
	showLabel string
	quitLabel string
	nid       notifyIconData
}

var (
	trayStatesMu  sync.Mutex
	trayStates    = make(map[uintptr]*trayState)
	trayClassOnce sync.Once
	trayClassErr  error
)

// StartTray 在后台线程创建托盘图标与隐藏消息窗口，成功后立即返回。
func StartTray(tooltip string, cb TrayCallbacks) (*Tray, error) {
	t := &Tray{done: make(chan struct{})}
	ready := make(chan error, 1)
	go runTray(t, tooltip, cb, ready)
	if err := <-ready; err != nil {
		return nil, err
	}
	return t, nil
}

// Close 销毁托盘窗口、移除托盘图标并等待托盘消息循环退出；可重复调用。
func (t *Tray) Close() {
	if t == nil {
		return
	}
	t.closeOnce.Do(func() {
		if t.hwnd != 0 {
			_, _, _ = procPostMessageW.Call(t.hwnd, wmClose, 0, 0)
		}
	})
	if t.hwnd == 0 || currentThreadID() == t.threadID {
		return
	}
	<-t.done
}

func registerTrayClass(hInst uintptr) error {
	trayClassOnce.Do(func() {
		className, err := syscall.UTF16PtrFromString(trayClassName)
		if err != nil {
			trayClassErr = err
			return
		}
		wc := wndClassExW{
			cbSize:        uint32(unsafe.Sizeof(wndClassExW{})),
			lpfnWndProc:   syscall.NewCallback(trayWndProc),
			hInstance:     hInst,
			lpszClassName: className,
		}
		if r, _, callErr := procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc))); r == 0 {
			// ERROR_CLASS_ALREADY_EXISTS：重复启动托盘时直接复用已注册窗口类。
			if errno, ok := callErr.(syscall.Errno); !ok || errno != 1410 {
				trayClassErr = fmt.Errorf("注册托盘窗口类失败: %v", callErr)
			}
		}
	})
	return trayClassErr
}

func runTray(t *Tray, tooltip string, cb TrayCallbacks, ready chan<- error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	defer close(t.done)

	if tooltip == "" {
		tooltip = defaultTooltip
	}
	showLabel := cb.ShowLabel
	if showLabel == "" {
		showLabel = defaultShowText
	}
	quitLabel := cb.QuitLabel
	if quitLabel == "" {
		quitLabel = defaultQuitText
	}

	hInst, _, _ := procGetModuleHandleW.Call(0)
	if err := registerTrayClass(hInst); err != nil {
		ready <- err
		return
	}
	className, _ := syscall.UTF16PtrFromString(trayClassName)
	hwnd, _, createErr := procCreateWindowExW.Call(
		0, uintptr(unsafe.Pointer(className)), 0, 0,
		0, 0, 0, 0, 0, 0, hInst, 0,
	)
	if hwnd == 0 {
		ready <- fmt.Errorf("创建托盘窗口失败: %v", createErr)
		return
	}
	t.hwnd = hwnd
	t.threadID = currentThreadID()

	st := &trayState{
		cb:        cb,
		showLabel: showLabel,
		quitLabel: quitLabel,
	}
	st.nid = notifyIconData{
		HWnd:             hwnd,
		UID:              1,
		UFlags:           nifMessage | nifIcon | nifTip,
		UCallbackMessage: wmTrayMsg,
		HIcon:            trayIcon(hInst),
	}
	st.nid.CbSize = uint32(unsafe.Sizeof(st.nid))
	tip := syscall.StringToUTF16(tooltip)
	copy(st.nid.SzTip[:], tip[:min(len(tip), len(st.nid.SzTip)-1)])

	trayStatesMu.Lock()
	trayStates[hwnd] = st
	trayStatesMu.Unlock()
	defer func() {
		trayStatesMu.Lock()
		delete(trayStates, hwnd)
		trayStatesMu.Unlock()
	}()

	if r, _, addErr := procShellNotifyIconW.Call(nimAdd, uintptr(unsafe.Pointer(&st.nid))); r == 0 {
		_, _, _ = procDestroyWindow.Call(hwnd)
		ready <- fmt.Errorf("添加托盘图标失败: %v", addErr)
		return
	}

	ready <- nil

	var msg winMsg
	for {
		r, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
		if int32(r) <= 0 {
			break
		}
		_, _, _ = procTranslateMessage.Call(uintptr(unsafe.Pointer(&msg)))
		_, _, _ = procDispatchMessageW.Call(uintptr(unsafe.Pointer(&msg)))
	}
	_, _, _ = procShellNotifyIconW.Call(nimDelete, uintptr(unsafe.Pointer(&st.nid)))
}

func currentThreadID() uint32 {
	id, _, _ := procGetCurrentThreadId.Call()
	return uint32(id)
}

func trayStateByHWND(hwnd uintptr) *trayState {
	trayStatesMu.Lock()
	defer trayStatesMu.Unlock()
	return trayStates[hwnd]
}

// trayIcon 优先使用 exe 内嵌图标，取不到则回退系统默认图标。
func trayIcon(hInst uintptr) uintptr {
	buf := make([]uint16, 1024)
	if n, _, _ := procGetModuleFileNameW.Call(0, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf))); n > 0 && n < uintptr(len(buf)) {
		var big, small uintptr
		c, _, _ := procExtractIconExW.Call(uintptr(unsafe.Pointer(&buf[0])), 0,
			uintptr(unsafe.Pointer(&big)), uintptr(unsafe.Pointer(&small)), 1)
		if c > 0 && small != 0 {
			return small
		}
	}
	icon, _, _ := procLoadIconW.Call(hInst, 32512) // IDI_APPLICATION
	return icon
}

func trayWndProc(hwnd, msg, wparam, lparam uintptr) uintptr {
	switch msg {
	case wmTrayMsg:
		switch lparam & 0xFFFF {
		case wmRButtonUp:
			if st := trayStateByHWND(hwnd); st != nil {
				showTrayMenu(hwnd, st)
			}
		case wmLButtonUp:
			if st := trayStateByHWND(hwnd); st != nil && st.cb.OnShow != nil {
				st.cb.OnShow()
			}
		}
		return 0
	case wmCommand:
		st := trayStateByHWND(hwnd)
		if st == nil {
			return 0
		}
		switch wparam & 0xFFFF {
		case menuShow:
			if st.cb.OnShow != nil {
				st.cb.OnShow()
			}
		case menuQuit:
			if st.cb.OnQuit != nil {
				st.cb.OnQuit()
			}
		}
		return 0
	case wmClose:
		_, _, _ = procDestroyWindow.Call(hwnd)
		return 0
	case wmDestroy:
		_, _, _ = procPostQuitMessage.Call(0)
		return 0
	}
	r, _, _ := procDefWindowProcW.Call(hwnd, msg, wparam, lparam)
	return r
}

func showTrayMenu(hwnd uintptr, st *trayState) {
	menu, _, _ := procCreatePopupMenu.Call()
	if menu == 0 {
		return
	}
	defer procDestroyMenu.Call(menu)

	show, _ := syscall.UTF16PtrFromString(st.showLabel)
	quit, _ := syscall.UTF16PtrFromString(st.quitLabel)
	_, _, _ = procAppendMenuW.Call(menu, mfString, menuShow, uintptr(unsafe.Pointer(show)))
	_, _, _ = procAppendMenuW.Call(menu, mfSeparator, 0, 0)
	_, _, _ = procAppendMenuW.Call(menu, mfString, menuQuit, uintptr(unsafe.Pointer(quit)))

	var pt point
	_, _, _ = procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	_, _, _ = procSetForeground.Call(hwnd)
	_, _, _ = procTrackPopupMenu.Call(menu, tpmReturnCmd|tpmRightButton, uintptr(pt.X), uintptr(pt.Y), 0, hwnd, 0)
	_, _, _ = procSendMessageW.Call(hwnd, 0, 0, 0) // WM_NULL，让菜单正常收起
}
