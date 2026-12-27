// @summary 主窗口物理像素几何快照与跨分辨率安全恢复
package win

import (
	"runtime"
	"unsafe"
)

// WindowGeometry 描述主窗口的物理像素矩形、记录时主屏分辨率与最大化状态。
type WindowGeometry struct {
	X, Y, W, H, ScreenW, ScreenH int
	Maximized                    bool
}

var (
	procIsZoomed           = user32.NewProc("IsZoomed")
	procGetWindowPlacement = user32.NewProc("GetWindowPlacement")
)

const (
	smXVirtualScreen  = 76
	smYVirtualScreen  = 77
	smCXVirtualScreen = 78
	smCYVirtualScreen = 79
	swMaximize        = 3
)

// windowRect / point 是 Win32 RECT / POINT 的最小映射。
type windowRect struct {
	left   int32
	top    int32
	right  int32
	bottom int32
}

type point struct {
	X int32
	Y int32
}

// windowPlacement 是 WINDOWPLACEMENT 的最小映射（只关心还原矩形）。
type windowPlacement struct {
	length   uint32
	flags    uint32
	showCmd  uint32
	ptMin    point
	ptMax    point
	rcNormal windowRect
}

// CaptureWindowGeometry 在物理像素空间抓取窗口几何与主屏分辨率。
// 最小化时返回 false；最大化时返回还原矩形并带上 Maximized 标记。
func CaptureWindowGeometry(hwnd uintptr) (WindowGeometry, bool) {
	if hwnd == 0 {
		return WindowGeometry{}, false
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	px := enterPhysicalPixels()
	defer px.restore()

	if iconic, _, _ := procIsIconic.Call(hwnd); iconic != 0 {
		return WindowGeometry{}, false
	}
	zoomed, _, _ := procIsZoomed.Call(hwnd)
	maximized := zoomed != 0

	var r windowRect
	if maximized {
		if nr, ok := normalPlacementRect(hwnd); ok {
			r = nr
		}
	}
	if r.right <= r.left || r.bottom <= r.top {
		if ret, _, _ := procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&r))); ret == 0 ||
			r.right <= r.left || r.bottom <= r.top {
			return WindowGeometry{}, false
		}
	}

	screenW, screenH := primaryScreenSize()
	return WindowGeometry{
		X:         int(r.left),
		Y:         int(r.top),
		W:         int(r.right - r.left),
		H:         int(r.bottom - r.top),
		ScreenW:   screenW,
		ScreenH:   screenH,
		Maximized: maximized,
	}, true
}

// ApplyWindowGeometry 恢复窗口几何：仅当记录分辨率与当前主屏一致且矩形仍在屏内时恢复，
// 否则按默认逻辑尺寸缩放并居中回退到主屏工作区。
func ApplyWindowGeometry(hwnd uintptr, g WindowGeometry, defaultW, defaultH int) {
	if hwnd == 0 {
		return
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	px := enterPhysicalPixels()
	defer px.restore()

	curW, curH := primaryScreenSize()
	if curW > 0 && curH > 0 && g.ScreenW == curW && g.ScreenH == curH &&
		saneWinRect(g.X, g.Y, g.W, g.H) {
		setWinRect(hwnd, g.X, g.Y, g.W, g.H)
		if g.Maximized {
			_, _, _ = procShowWindow.Call(hwnd, swMaximize)
		}
		return
	}

	if defaultW <= 0 {
		defaultW = 980
	}
	if defaultH <= 0 {
		defaultH = 720
	}
	x, y, w, h := ScaleWindowToWorkArea(defaultW, defaultH)
	setWinRect(hwnd, x, y, w, h)
}

// normalPlacementRect 取最大化窗口记住的还原矩形（GetWindowPlacement）。
func normalPlacementRect(hwnd uintptr) (windowRect, bool) {
	var wp windowPlacement
	wp.length = uint32(unsafe.Sizeof(wp))
	if ret, _, _ := procGetWindowPlacement.Call(hwnd, uintptr(unsafe.Pointer(&wp))); ret != 0 &&
		wp.rcNormal.right > wp.rcNormal.left && wp.rcNormal.bottom > wp.rcNormal.top {
		return wp.rcNormal, true
	}
	return windowRect{}, false
}

// primaryScreenSize 返回主屏的物理分辨率（须在物理像素上下文里调用）。
func primaryScreenSize() (int, int) {
	hmon, _, _ := procMonitorFromWindow.Call(0, 1) // MONITOR_DEFAULTTOPRIMARY
	if hmon != 0 {
		var mi monitorInfo
		mi.cbSize = uint32(unsafe.Sizeof(mi))
		if ret, _, _ := procGetMonitorInfoW.Call(hmon, uintptr(unsafe.Pointer(&mi))); ret != 0 &&
			mi.rcMonitor.Right > mi.rcMonitor.Left && mi.rcMonitor.Bottom > mi.rcMonitor.Top {
			return int(mi.rcMonitor.Right - mi.rcMonitor.Left), int(mi.rcMonitor.Bottom - mi.rcMonitor.Top)
		}
	}
	w, _, _ := procGetSystemMetrics.Call(smCxScreen)
	h, _, _ := procGetSystemMetrics.Call(smCyScreen)
	return int(w), int(h)
}

// saneWinRect 判断上次记录的窗口矩形是否仍可用：尺寸够用且与虚拟屏幕相交。
func saneWinRect(x, y, w, h int) bool {
	if w < 500 || h < 400 {
		return false
	}
	vx, _, _ := procGetSystemMetrics.Call(smXVirtualScreen)
	vy, _, _ := procGetSystemMetrics.Call(smYVirtualScreen)
	vw, _, _ := procGetSystemMetrics.Call(smCXVirtualScreen)
	vh, _, _ := procGetSystemMetrics.Call(smCYVirtualScreen)
	return x < int(vx)+int(vw) && y < int(vy)+int(vh) && x+w > int(vx) && y+h > int(vy)
}

// setWinRect 在物理像素空间摆位（须在已切物理像素的线程上调用）。
func setWinRect(hwnd uintptr, x, y, w, h int) {
	_, _, _ = procSetWindowPos.Call(hwnd, 0,
		uintptr(int32(x)), uintptr(int32(y)),
		uintptr(int32(w)), uintptr(int32(h)),
		swpNoZOrder|swpNoActivate)
}
