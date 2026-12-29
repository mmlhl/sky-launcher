// @summary 主控台无边框自绘标题栏所需的去系统边框、拖拽移动、八向缩放与最大化控制
package win

import (
	"errors"
	"fmt"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"
)

var (
	comctl32              = syscall.NewLazyDLL("comctl32.dll")
	procSetWindowSubclass = comctl32.NewProc("SetWindowSubclass")
	procDefSubclassProc   = comctl32.NewProc("DefSubclassProc")
	procGetClientRectWin  = user32.NewProc("GetClientRect")
)

const (
	mainBorderlessSubclassID = 0x424F5244
	mainResizeBorderPx       = 6
	mainWinMinW              = 720
	mainWinMinH              = 500

	wsCaptionStyle     = 0x00C00000
	wsMinimizeBoxStyle = 0x00020000
	wsMaximizeBoxStyle = 0x00010000
	wmNcCalcSizeMsg    = 0x0083
	wmNcHitTestMsg     = 0x0084
	wmGetMinMaxInfoMsg = 0x0024
	wmSizeMsg          = 0x0005
	vkLeftButton       = 0x01

	htLeftCode        = 10
	htRightCode       = 11
	htTopCode         = 12
	htTopLeftCode     = 13
	htTopRightCode    = 14
	htBottomCode      = 15
	htBottomLeftCode  = 16
	htBottomRightCode = 17
)

type mainMinMaxInfo struct {
	ptReserved     point
	ptMaxSize      point
	ptMaxPosition  point
	ptMinTrackSize point
	ptMaxTrackSize point
}

var mainDragBusy atomic.Bool

// disableNonClientFrame 关闭 DWM 非客户区边框渲染，避免无边框深色窗口顶部出现浅色 1px 杂线。
func disableNonClientFrame(hwnd uintptr) {
	if hwnd == 0 {
		return
	}
	noNc := int32(1) // DWMNCRP_DISABLED
	_, _, _ = procDwmSetWinAttr.Call(hwnd, 2, uintptr(unsafe.Pointer(&noNc)), 4)
}

// MakeBorderless 去除主控台窗口的系统标题栏，改由前端 TitleBar 自绘（对齐国服无边框方案，彻底杜绝浅色主题标题栏反白）。
func MakeBorderless(hwnd uintptr) {
	if hwnd == 0 {
		return
	}
	style, _, _ := procGetWindowLongW.Call(hwnd, gwlStyle)
	next := (style &^ wsCaptionStyle) | wsMinimizeBoxStyle | wsMaximizeBoxStyle
	_, _, _ = procSetWindowLongPtrW.Call(hwnd, gwlStyle, next)
	_, _, _ = procSetWindowPos.Call(hwnd, 0, 0, 0, 0, 0,
		swpNoMove|swpNoSize|swpNoZOrder|swpNoActivate|swpFrameChanged)
	disableNonClientFrame(hwnd)
	_, _, _ = procSetWindowSubclass.Call(hwnd, mainBorderlessCb, mainBorderlessSubclassID, 0)

	// 通知 WebView2 重新按去标题栏后的完整客户区尺寸排版，避免边缘留白。
	var cr rect
	if ret, _, _ := procGetClientRectWin.Call(hwnd, uintptr(unsafe.Pointer(&cr))); ret != 0 {
		lp := uintptr(uint32(cr.Right)&0xFFFF | uint32(cr.Bottom)<<16)
		_, _, _ = procPostMessageW.Call(hwnd, wmSizeMsg, 0, lp)
	}
}

var mainBorderlessCb = syscall.NewCallback(func(hwnd, msg, wparam, lparam, idSubclass, refData uintptr) uintptr {
	switch msg {
	case wmNcCalcSizeMsg:
		if wparam != 0 {
			return 0
		}
	case wmGetMinMaxInfoMsg:
		mmi := (*mainMinMaxInfo)(unsafe.Pointer(lparam))
		wa := workAreaForWindow(hwnd)
		mmi.ptMaxPosition = point{X: int32(wa.X), Y: int32(wa.Y)}
		mmi.ptMaxSize = point{X: int32(wa.W), Y: int32(wa.H)}
		mmi.ptMinTrackSize = point{X: mainWinMinW, Y: mainWinMinH}
		return 0
	case wmNcHitTestMsg:
		if ht := mainBorderHitTest(hwnd, lparam); ht != 0 {
			return ht
		}
	}
	r, _, _ := procDefSubclassProc.Call(hwnd, msg, wparam, lparam)
	return r
})

func workAreaForWindow(hwnd uintptr) WorkArea {
	monitors := ListMonitors()
	if len(monitors) == 0 {
		return MonitorWorkArea()
	}
	var wr rect
	if ret, _, _ := procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&wr))); ret != 0 {
		cx := int(wr.Left+wr.Right) / 2
		cy := int(wr.Top+wr.Bottom) / 2
		for _, m := range monitors {
			if cx >= m.Bounds.X && cx < m.Bounds.X+m.Bounds.W && cy >= m.Bounds.Y && cy < m.Bounds.Y+m.Bounds.H {
				return m.WorkArea
			}
		}
	}
	return MonitorWorkArea()
}

func mainBorderHitTest(hwnd, lparam uintptr) uintptr {
	if z, _, _ := procIsZoomed.Call(hwnd); z != 0 {
		return 0
	}
	pt := point{X: int32(int16(lparam & 0xFFFF)), Y: int32(int16((lparam >> 16) & 0xFFFF))}
	_, _, _ = procScreenToClient.Call(hwnd, uintptr(unsafe.Pointer(&pt)))
	var cr rect
	if ret, _, _ := procGetClientRectWin.Call(hwnd, uintptr(unsafe.Pointer(&cr))); ret == 0 {
		return 0
	}
	b := int32(mainResizeBorderPx)
	left, right := pt.X < b, pt.X >= cr.Right-b
	top, bottom := pt.Y < b, pt.Y >= cr.Bottom-b
	switch {
	case top && left:
		return htTopLeftCode
	case top && right:
		return htTopRightCode
	case bottom && left:
		return htBottomLeftCode
	case bottom && right:
		return htBottomRightCode
	case left:
		return htLeftCode
	case right:
		return htRightCode
	case top:
		return htTopCode
	case bottom:
		return htBottomCode
	}
	return 0
}

func currentMainHWND() uintptr {
	mainWinMu.Lock()
	h := mainWinHwnd
	mainWinMu.Unlock()
	return h
}

// StartMainWindowDrag 响应前端自绘标题栏 mousedown，按光标位移平滑拖动主控台窗口。
func StartMainWindowDrag() {
	h := currentMainHWND()
	if h == 0 || !mainDragBusy.CompareAndSwap(false, true) {
		return
	}
	go func() {
		defer mainDragBusy.Store(false)

		if z, _, _ := procIsZoomed.Call(h); z != 0 {
			_, _, _ = procShowWindow.Call(h, swRestore)
			time.Sleep(60 * time.Millisecond)
		}

		var pt point
		if r, _, _ := procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt))); r == 0 {
			return
		}
		var wr rect
		if r, _, _ := procGetWindowRect.Call(h, uintptr(unsafe.Pointer(&wr))); r == 0 {
			return
		}
		dx, dy := pt.X-wr.Left, pt.Y-wr.Top

		for {
			time.Sleep(8 * time.Millisecond)
			if k, _, _ := procGetAsyncKeyState.Call(vkLeftButton); k&0x8000 == 0 {
				return
			}
			if r, _, _ := procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt))); r == 0 {
				return
			}
			_, _, _ = procSetWindowPos.Call(h, 0,
				uintptr(pt.X-dx), uintptr(pt.Y-dy), 0, 0,
				swpNoSize|swpNoZOrder|swpNoActivate)
		}
	}()
}

// StartMainWindowResize 响应前端八向边缘热区 pointerdown，按光标实时调整主控台窗口尺寸。
func StartMainWindowResize(edge string) {
	h := currentMainHWND()
	if h == 0 || edge == "" {
		return
	}
	if z, _, _ := procIsZoomed.Call(h); z != 0 {
		return
	}
	if !mainDragBusy.CompareAndSwap(false, true) {
		return
	}
	go func() {
		defer mainDragBusy.Store(false)

		var startPt point
		if r, _, _ := procGetCursorPos.Call(uintptr(unsafe.Pointer(&startPt))); r == 0 {
			return
		}
		var startRect rect
		if r, _, _ := procGetWindowRect.Call(h, uintptr(unsafe.Pointer(&startRect))); r == 0 {
			return
		}
		if _, _, _, _, ok := calcMainResizeRect(startRect, startPt, startPt, edge); !ok {
			return
		}
		lastX, lastY := startRect.Left, startRect.Top
		lastW, lastH := startRect.Right-startRect.Left, startRect.Bottom-startRect.Top

		for {
			time.Sleep(7 * time.Millisecond)
			if k, _, _ := procGetAsyncKeyState.Call(vkLeftButton); k&0x8000 == 0 {
				return
			}
			var curPt point
			if r, _, _ := procGetCursorPos.Call(uintptr(unsafe.Pointer(&curPt))); r == 0 {
				return
			}
			nx, ny, nw, nh, ok := calcMainResizeRect(startRect, startPt, curPt, edge)
			if !ok || (nx == lastX && ny == lastY && nw == lastW && nh == lastH) {
				continue
			}
			_, _, _ = procSetWindowPos.Call(h, 0,
				uintptr(uint32(nx)), uintptr(uint32(ny)),
				uintptr(uint32(nw)), uintptr(uint32(nh)),
				swpNoZOrder|swpNoActivate)
			lastX, lastY, lastW, lastH = nx, ny, nw, nh
		}
	}()
}

func calcMainResizeRect(start rect, startPt, curPt point, edge string) (x, y, w, h int32, ok bool) {
	var top, bottom, left, right bool
	for _, c := range edge {
		switch c {
		case 'n':
			top = true
		case 's':
			bottom = true
		case 'e':
			right = true
		case 'w':
			left = true
		default:
			return 0, 0, 0, 0, false
		}
	}
	if !top && !bottom && !left && !right {
		return 0, 0, 0, 0, false
	}
	startW := start.Right - start.Left
	startH := start.Bottom - start.Top
	nx, ny, nw, nh := start.Left, start.Top, startW, startH
	if right {
		nw = max(mainWinMinW, startW+(curPt.X-startPt.X))
	}
	if bottom {
		nh = max(mainWinMinH, startH+(curPt.Y-startPt.Y))
	}
	if left {
		nw = max(mainWinMinW, startW-(curPt.X-startPt.X))
		nx = start.Left + (startW - nw)
	}
	if top {
		nh = max(mainWinMinH, startH-(curPt.Y-startPt.Y))
		ny = start.Top + (startH - nh)
	}
	return nx, ny, nw, nh, true
}

// ControlMainWindow 执行自绘标题栏窗口动作：min / max（切换还原）/ close。
func ControlMainWindow(action string) error {
	h := currentMainHWND()
	if h == 0 {
		return errors.New("主窗口尚未初始化")
	}
	switch action {
	case "min":
		_, _, _ = procShowWindow.Call(h, swMinimize)
	case "max":
		if z, _, _ := procIsZoomed.Call(h); z != 0 {
			_, _, _ = procShowWindow.Call(h, swRestore)
		} else {
			_, _, _ = procShowWindow.Call(h, swMaximize)
		}
	case "close":
		_, _, _ = procPostMessageW.Call(h, wmClose, 0, 0)
	default:
		return fmt.Errorf("未知的窗口动作: %s", action)
	}
	return nil
}

// MainWindowIsZoomed 报告主控台窗口当前是否处于最大化状态。
func MainWindowIsZoomed() bool {
	h := currentMainHWND()
	if h == 0 {
		return false
	}
	z, _, _ := procIsZoomed.Call(h)
	return z != 0
}
