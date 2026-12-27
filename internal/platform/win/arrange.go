// @summary 主屏工作区查询、窗口排列执行与窗口矩形读取
package win

import (
	"fmt"
	"runtime"
	"unsafe"
)

var (
	procMoveWindow            = user32.NewProc("MoveWindow")
	procGetClientRect         = user32.NewProc("GetClientRect")
	procSystemParametersInfoW = user32.NewProc("SystemParametersInfoW")
	procDwmGetWinAttr         = dwmapi.NewProc("DwmGetWindowAttribute")
)

const (
	spiGetWorkArea           = 0x0048
	dwmwaExtendedFrameBounds = 9
)

type frameShadowInsets struct {
	left, top, right, bottom int
}

// queryShadowInsets 查询 Win10/11 不可见阴影边框厚度（通常左右底各 7~9px），以便窗口在视觉上严丝合缝贴齐边缘。
func queryShadowInsets(h uintptr) frameShadowInsets {
	var wr, er rect
	if ret, _, _ := procGetWindowRect.Call(h, uintptr(unsafe.Pointer(&wr))); ret == 0 {
		return frameShadowInsets{}
	}
	hr, _, _ := procDwmGetWinAttr.Call(h, dwmwaExtendedFrameBounds, uintptr(unsafe.Pointer(&er)), uintptr(unsafe.Sizeof(er)))
	if hr != 0 || er.Right <= er.Left || er.Bottom <= er.Top {
		return frameShadowInsets{}
	}
	insets := frameShadowInsets{
		left:   int(er.Left - wr.Left),
		top:    int(er.Top - wr.Top),
		right:  int(wr.Right - er.Right),
		bottom: int(wr.Bottom - er.Bottom),
	}
	// 仅接受合理的阴影范围 [0..24]px，防止最小化/离屏异常值干扰坐标。
	if insets.left < 0 || insets.left > 24 {
		insets.left = 0
	}
	if insets.top < 0 || insets.top > 24 {
		insets.top = 0
	}
	if insets.right < 0 || insets.right > 24 {
		insets.right = 0
	}
	if insets.bottom < 0 || insets.bottom > 24 {
		insets.bottom = 0
	}
	return insets
}

// physicalPixels 在当前线程临时切换到物理像素感知上下文，结束后恢复原状态。
type physicalPixels struct{ old uintptr }

func enterPhysicalPixels() physicalPixels {
	old, _, _ := procSetThreadDpiAwarenessContext.Call(dpiAwarenessContextPerMonitorAwareV2)
	return physicalPixels{old: old}
}

func (p physicalPixels) restore() {
	if p.old != 0 {
		_, _, _ = procSetThreadDpiAwarenessContext.Call(p.old)
	}
}

// currentMonitorWorkArea 读取主屏工作区（物理像素，不含任务栏）。
func currentMonitorWorkArea() WorkArea {
	hmon, _, _ := procMonitorFromWindow.Call(0, 1) // MONITOR_DEFAULTTOPRIMARY
	if hmon != 0 {
		var mi monitorInfo
		mi.cbSize = uint32(unsafe.Sizeof(mi))
		if ret, _, _ := procGetMonitorInfoW.Call(hmon, uintptr(unsafe.Pointer(&mi))); ret != 0 &&
			mi.rcWork.Right > mi.rcWork.Left && mi.rcWork.Bottom > mi.rcWork.Top {
			return WorkArea{
				X: int(mi.rcWork.Left),
				Y: int(mi.rcWork.Top),
				W: int(mi.rcWork.Right - mi.rcWork.Left),
				H: int(mi.rcWork.Bottom - mi.rcWork.Top),
			}
		}
	}
	var r rect
	if ret, _, _ := procSystemParametersInfoW.Call(spiGetWorkArea, 0, uintptr(unsafe.Pointer(&r)), 0); ret != 0 &&
		r.Right > r.Left && r.Bottom > r.Top {
		return WorkArea{
			X: int(r.Left),
			Y: int(r.Top),
			W: int(r.Right - r.Left),
			H: int(r.Bottom - r.Top),
		}
	}
	sw, _, _ := procGetSystemMetrics.Call(smCxScreen)
	sh, _, _ := procGetSystemMetrics.Call(smCyScreen)
	if sw == 0 || sh == 0 {
		return WorkArea{X: 0, Y: 0, W: 1920, H: 1080}
	}
	return WorkArea{X: 0, Y: 0, W: int(sw), H: int(sh)}
}

// MonitorWorkArea 返回主屏工作区（物理像素，不含任务栏）。
func MonitorWorkArea() WorkArea {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	px := enterPhysicalPixels()
	defer px.restore()
	return currentMonitorWorkArea()
}

// getWindowRect 读取窗口外框矩形，窗口无效或矩形退化时返回 false。
func getWindowRect(h uintptr) (rect, bool) {
	var r rect
	if h == 0 {
		return rect{}, false
	}
	if ret, _, _ := procGetWindowRect.Call(h, uintptr(unsafe.Pointer(&r))); ret == 0 {
		return rect{}, false
	}
	if r.Right <= r.Left || r.Bottom <= r.Top {
		return rect{}, false
	}
	return r, true
}

// hasNonClientFrame 判断窗口是否存在可见的非客户区（标题栏或边框）。
func hasNonClientFrame(h uintptr) bool {
	if h == 0 {
		return false
	}
	var wr, cr rect
	if ret, _, _ := procGetWindowRect.Call(h, uintptr(unsafe.Pointer(&wr))); ret == 0 {
		return false
	}
	if ret, _, _ := procGetClientRect.Call(h, uintptr(unsafe.Pointer(&cr))); ret == 0 {
		return false
	}
	return wr.Right-wr.Left > cr.Right-cr.Left || wr.Bottom-wr.Top > cr.Bottom-cr.Top
}

// moveWindowTo 按可见外框矩形移动窗口，自动补偿 Win10/11 隐形阴影边框并在引擎撑大时回夹进工作区。
func moveWindowTo(h uintptr, r WindowRect, wa WorkArea, smallWin bool, minW, minH int) bool {
	insets := queryShadowInsets(h)
	tx := r.X - insets.left
	ty := r.Y - insets.top
	tw := r.W + insets.left + insets.right
	th := r.H + insets.top + insets.bottom

	var ok bool
	if smallWin && (tw < EngineMinW || th < EngineMinH) {
		ok = ResizeSmallWindow(h, tx, ty, tw, th, minW, minH)
	} else {
		ret, _, _ := procMoveWindow.Call(h,
			uintptr(int32(tx)), uintptr(int32(ty)), uintptr(int32(tw)), uintptr(int32(th)), 1)
		ok = ret != 0
	}
	if !ok {
		return false
	}
	// 引擎可能把非小窗尺寸撑回 1024×720，按可见外框检查并回夹进工作区，避免任何窗口越界。
	if cur, got := getWindowRect(h); got {
		visL := int(cur.Left) + insets.left
		visT := int(cur.Top) + insets.top
		visR := int(cur.Right) - insets.right
		visB := int(cur.Bottom) - insets.bottom
		visW := visR - visL
		visH := visB - visT
		nx, ny := visL, visT
		if nx+visW > wa.X+wa.W {
			nx = wa.X + wa.W - visW
		}
		if ny+visH > wa.Y+wa.H {
			ny = wa.Y + wa.H - visH
		}
		if nx < wa.X {
			nx = wa.X
		}
		if ny < wa.Y {
			ny = wa.Y
		}
		if nx != visL || ny != visT {
			cw := int(cur.Right - cur.Left)
			ch := int(cur.Bottom - cur.Top)
			ox := nx - insets.left
			oy := ny - insets.top
			if smallWin && (cw < EngineMinW || ch < EngineMinH) {
				ResizeSmallWindow(h, ox, oy, cw, ch, minW, minH)
			} else {
				_, _, _ = procMoveWindow.Call(h, uintptr(int32(ox)), uintptr(int32(oy)), uintptr(int32(cw)), uintptr(int32(ch)), 1)
			}
		}
	}
	return true
}

// ArrangeWindows 按指定模式把窗口摆进主屏工作区。
// 平铺模式优先使用 16:9 网格布局，容量不足时自动回退为级联；全屏模式将窗口设为无边框铺满主屏。
func ArrangeWindows(hwnds []uintptr, mode string, cols, rows int, smallWin bool, minW, minH int) error {
	if len(hwnds) == 0 {
		return nil
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	px := enterPhysicalPixels()
	defer px.restore()

	handles := make([]uintptr, 0, len(hwnds))
	for _, h := range hwnds {
		if h != 0 {
			handles = append(handles, h)
		}
	}
	if len(handles) == 0 {
		return fmt.Errorf("窗口排列失败：没有有效的窗口句柄")
	}

	if canonicalLayoutMode(mode) == "fullscreen" {
		sw, _, _ := procGetSystemMetrics.Call(smCxScreen)
		sh, _, _ := procGetSystemMetrics.Call(smCyScreen)
		if sw == 0 || sh == 0 {
			wa := currentMonitorWorkArea()
			sw, sh = uintptr(wa.W), uintptr(wa.H)
		}
		for _, h := range handles {
			_, _, _ = procShowWindow.Call(h, swRestore)
			ForceFullscreenStyle(h)
			_, _, _ = procSetWindowPos.Call(h, 0, 0, 0, sw, sh, swpNoZOrder|swpNoActivate|swpFrameChanged)
		}
		SetWindowZOrder(handles)
		return nil
	}

	minW, minH = normalizeLayoutFloor(smallWin, minW, minH)
	wa := currentMonitorWorkArea()
	plan := PlanLayout(mode, len(handles), wa, cols, rows, smallWin, minW, minH)
	if len(plan) != len(handles) {
		return fmt.Errorf("窗口排列失败：无法为 %d 个窗口生成布局", len(handles))
	}
	failed := 0
	for i, h := range handles {
		_, _, _ = procShowWindow.Call(h, swRestore)
		if !hasNonClientFrame(h) {
			ForceWindowedStyle(h)
		}
		if !moveWindowTo(h, plan[i], wa, smallWin, minW, minH) {
			failed++
		}
	}
	SetWindowZOrder(handles)
	if failed > 0 {
		return fmt.Errorf("窗口排列失败：%d 个窗口未能移动", failed)
	}
	return nil
}
