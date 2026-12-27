// @summary 启用 Per-Monitor-V2 DPI 感知与高分屏工作区物理尺寸计算
package win

import (
	"unsafe"
)

var (
	procSetProcessDpiAwarenessContext = user32.NewProc("SetProcessDpiAwarenessContext")
	procSetThreadDpiAwarenessContext  = user32.NewProc("SetThreadDpiAwarenessContext")
	procSetProcessDPIAware            = user32.NewProc("SetProcessDPIAware")
	procGetDpiForSystem               = user32.NewProc("GetDpiForSystem")
	procMonitorFromWindow             = user32.NewProc("MonitorFromWindow")
	procGetMonitorInfoW               = user32.NewProc("GetMonitorInfoW")
)

const dpiAwarenessContextPerMonitorAwareV2 = ^uintptr(3) // -4

type monitorInfo struct {
	cbSize    uint32
	rcMonitor rect
	rcWork    rect
	dwFlags   uint32
}

// EnableProcessDPIAwareness 为当前进程启用 Per-Monitor-V2 DPI 感知，防止高分屏 WebView2 被系统模糊拉伸。
func EnableProcessDPIAwareness() {
	if r, _, _ := procSetProcessDpiAwarenessContext.Call(dpiAwarenessContextPerMonitorAwareV2); r != 0 {
		return
	}
	_, _, _ = procSetProcessDPIAware.Call()
}

// EnterThreadDPIAwareness 将当前 OS 线程切换至 Per-Monitor-V2 物理像素坐标系。
func EnterThreadDPIAwareness() {
	_, _, _ = procSetThreadDpiAwarenessContext.Call(dpiAwarenessContextPerMonitorAwareV2)
}

// ScaleWindowToWorkArea 将 96-DPI 逻辑设计尺寸按系统 DPI 缩放并居中夹进主屏工作区。
func ScaleWindowToWorkArea(logicalW, logicalH int) (x, y, w, h int) {
	dpi := 96
	if d, _, _ := procGetDpiForSystem.Call(); d > 0 {
		dpi = int(d)
	}
	w = logicalW * dpi / 96
	h = logicalH * dpi / 96

	workX, workY, workW, workH := primaryWorkArea()
	const margin = 24
	maxW, maxH := workW-margin*2, workH-margin*2
	if maxW > 320 && w > maxW {
		w = maxW
	}
	if maxH > 240 && h > maxH {
		h = maxH
	}
	x = workX + (workW-w)/2
	y = workY + (workH-h)/2
	if x < workX {
		x = workX
	}
	if y < workY {
		y = workY
	}
	return x, y, w, h
}

func primaryWorkArea() (x, y, w, h int) {
	hmon, _, _ := procMonitorFromWindow.Call(0, 1) // MONITOR_DEFAULTTOPRIMARY
	if hmon != 0 {
		var mi monitorInfo
		mi.cbSize = uint32(unsafe.Sizeof(mi))
		if ret, _, _ := procGetMonitorInfoW.Call(hmon, uintptr(unsafe.Pointer(&mi))); ret != 0 &&
			mi.rcWork.Right > mi.rcWork.Left && mi.rcWork.Bottom > mi.rcWork.Top {
			return int(mi.rcWork.Left), int(mi.rcWork.Top),
				int(mi.rcWork.Right - mi.rcWork.Left), int(mi.rcWork.Bottom - mi.rcWork.Top)
		}
	}
	sw, _, _ := procGetSystemMetrics.Call(smCxScreen)
	sh, _, _ := procGetSystemMetrics.Call(smCyScreen)
	return 0, 0, int(sw), int(sh)
}
