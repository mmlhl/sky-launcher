// @summary Win32 窗口枚举、空格按键投递与 OAuth 窗口显示/隐藏控制
package win

import (
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	user32               = windows.NewLazySystemDLL("user32.dll")
	dwmapi               = windows.NewLazySystemDLL("dwmapi.dll")
	procEnumWindows      = user32.NewProc("EnumWindows")
	procGetWindowThread  = user32.NewProc("GetWindowThreadProcessId")
	procIsWindowVisible  = user32.NewProc("IsWindowVisible")
	procGetWindowTextW   = user32.NewProc("GetWindowTextW")
	procSetWindowTextW   = user32.NewProc("SetWindowTextW")
	procGetWindowRect    = user32.NewProc("GetWindowRect")
	procPostMessageW     = user32.NewProc("PostMessageW")
	procGetWindowLongPtr = user32.NewProc("GetWindowLongPtrW")
	procSetWindowLongPtr = user32.NewProc("SetWindowLongPtrW")
	procSetWindowPos     = user32.NewProc("SetWindowPos")
	procShowWindow       = user32.NewProc("ShowWindow")
	procSetForeground    = user32.NewProc("SetForegroundWindow")
	procGetSystemMetrics = user32.NewProc("GetSystemMetrics")
	procDwmSetWinAttr    = dwmapi.NewProc("DwmSetWindowAttribute")
)

// WindowInfo 描述枚举到的可见顶层窗口信息。
type WindowInfo struct {
	PID     uint32
	HWND    uintptr
	Title   string
	ExePath string
}

type rect struct {
	Left, Top, Right, Bottom int32
}

// FindLargestVisibleWindow 查找指定进程面积最大的可见主窗口句柄。
func FindLargestVisibleWindow(pid uint32) uintptr {
	var bestHWND uintptr
	var bestArea int64

	cb := syscall.NewCallback(func(hwnd uintptr, _ uintptr) uintptr {
		var wpid uint32
		_, _, _ = procGetWindowThread.Call(hwnd, uintptr(unsafe.Pointer(&wpid)))
		if wpid != pid {
			return 1
		}
		vis, _, _ := procIsWindowVisible.Call(hwnd)
		if vis == 0 {
			return 1
		}
		var buf [128]uint16
		n, _, _ := procGetWindowTextW.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
		if n == 0 {
			return 1
		}
		var rc rect
		ok, _, _ := procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&rc)))
		if ok == 0 {
			return 1
		}
		w := int64(rc.Right - rc.Left)
		h := int64(rc.Bottom - rc.Top)
		if w <= 200 || h <= 150 {
			return 1
		}
		if area := w * h; area > bestArea {
			bestArea = area
			bestHWND = hwnd
		}
		return 1
	})
	_, _, _ = procEnumWindows.Call(cb, 0)
	return bestHWND
}

// SendSpaceKey 向目标窗口投递一次空格键按下与抬起消息。
func SendSpaceKey(hwnd uintptr) {
	if hwnd == 0 {
		return
	}
	_, _, _ = procPostMessageW.Call(hwnd, 0x0100, 0x20, 0x00390001)
	_, _, _ = procPostMessageW.Call(hwnd, 0x0101, 0x20, 0xC0390001)
}

const (
	gwlExStyle      = ^uintptr(19) // -20
	wsExToolWindow  = uintptr(0x00000080)
	wsExNoActivate  = uintptr(0x08000000)
	swHide          = 0
	swShow          = 5
	swpNoSize       = 0x0001
	swpNoZOrder     = 0x0004
	swpNoActivate   = 0x0010
	swpFrameChanged = 0x0020
	smCxScreen      = 0
	smCyScreen      = 1
)

// HideWindow 将窗口移至屏外并隐藏（用于静默 OAuth Cookie 刷新）。
func HideWindow(hwnd uintptr) {
	style, _, _ := procGetWindowLongPtr.Call(hwnd, gwlExStyle)
	_, _, _ = procSetWindowLongPtr.Call(hwnd, gwlExStyle, style|wsExToolWindow|wsExNoActivate)
	off := int32(-32000)
	_, _, _ = procSetWindowPos.Call(hwnd, 0, uintptr(off), uintptr(off), 0, 0, swpNoSize|swpNoZOrder|swpNoActivate)
	_, _, _ = procShowWindow.Call(hwnd, swHide)
}

// ShowWindowCentered 将窗口恢复为正常样式并居中显示。
func ShowWindowCentered(hwnd uintptr, w, h int) {
	style, _, _ := procGetWindowLongPtr.Call(hwnd, gwlExStyle)
	_, _, _ = procSetWindowLongPtr.Call(hwnd, gwlExStyle, style & ^(wsExToolWindow|wsExNoActivate))
	sw, _, _ := procGetSystemMetrics.Call(smCxScreen)
	sh, _, _ := procGetSystemMetrics.Call(smCyScreen)
	x := max((int(sw)-w)/2, 0)
	y := max((int(sh)-h)/2, 0)
	_, _, _ = procSetWindowPos.Call(hwnd, 0, uintptr(x), uintptr(y), uintptr(w), uintptr(h), swpNoZOrder|swpFrameChanged)
	_, _, _ = procShowWindow.Call(hwnd, swShow)
	_, _, _ = procSetForeground.Call(hwnd)
}

// SetWindowTitle 修改目标窗口标题（用于多开窗口区分与重启接管）。
func SetWindowTitle(hwnd uintptr, title string) {
	if hwnd == 0 || title == "" {
		return
	}
	if ptr, err := syscall.UTF16PtrFromString(title); err == nil {
		_, _, _ = procSetWindowTextW.Call(hwnd, uintptr(unsafe.Pointer(ptr)))
	}
}

// ListVisibleWindowsByExe 枚举指定可执行文件名（如 Sky.exe）的可见顶层窗口。
func ListVisibleWindowsByExe(exeName string) []WindowInfo {
	target := strings.ToLower(strings.TrimSpace(exeName))
	if target == "" {
		return nil
	}
	var out []WindowInfo
	cb := syscall.NewCallback(func(hwnd uintptr, _ uintptr) uintptr {
		vis, _, _ := procIsWindowVisible.Call(hwnd)
		if vis == 0 {
			return 1
		}
		var wpid uint32
		_, _, _ = procGetWindowThread.Call(hwnd, uintptr(unsafe.Pointer(&wpid)))
		if wpid == 0 {
			return 1
		}
		exePath := queryProcessImagePath(wpid)
		if !strings.EqualFold(filepath.Base(exePath), target) {
			return 1
		}
		var buf [256]uint16
		n, _, _ := procGetWindowTextW.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
		if n == 0 {
			return 1
		}
		out = append(out, WindowInfo{
			PID:     wpid,
			HWND:    hwnd,
			Title:   syscall.UTF16ToString(buf[:n]),
			ExePath: exePath,
		})
		return 1
	})
	_, _, _ = procEnumWindows.Call(cb, 0)
	return out
}

func queryProcessImagePath(pid uint32) string {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return ""
	}
	defer windows.CloseHandle(h)
	buf := make([]uint16, 512)
	size := uint32(len(buf))
	if err := windows.QueryFullProcessImageName(h, 0, &buf[0], &size); err != nil {
		return ""
	}
	return syscall.UTF16ToString(buf[:size])
}

// ApplyDarkTitleBar 为保留系统标题栏的辅助窗口启用 Win10/11 深色标题栏、圆角与玄夜标题栏底色。
func ApplyDarkTitleBar(hwnd uintptr) {
	if hwnd == 0 {
		return
	}
	round := uint32(2)
	_, _, _ = procDwmSetWinAttr.Call(hwnd, 33, uintptr(unsafe.Pointer(&round)), 4)
	dark := uint32(1)
	if hr, _, _ := procDwmSetWinAttr.Call(hwnd, 20, uintptr(unsafe.Pointer(&dark)), 4); hr != 0 {
		_, _, _ = procDwmSetWinAttr.Call(hwnd, 19, uintptr(unsafe.Pointer(&dark)), 4)
	}
	// Win11 显式锁定标题栏底色(#0b0b0d)、文字色(#f4f2ef)与边框色(#222226)，防止浅色系统主题反白
	captionColor := uint32(0x000D0B0B) // COLORREF BGR
	textColor := uint32(0x00EFF2F4)
	borderColor := uint32(0x00262222)
	_, _, _ = procDwmSetWinAttr.Call(hwnd, 35, uintptr(unsafe.Pointer(&captionColor)), 4)
	_, _, _ = procDwmSetWinAttr.Call(hwnd, 36, uintptr(unsafe.Pointer(&textColor)), 4)
	_, _, _ = procDwmSetWinAttr.Call(hwnd, 34, uintptr(unsafe.Pointer(&borderColor)), 4)
}
