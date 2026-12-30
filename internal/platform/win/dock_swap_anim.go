// @summary 停靠容器原生 DWM 实时缩略图平滑换位动画（零画面冻结、120Hz GPU 合成轨迹与可中断接续）
package win

import (
	"math"
	"runtime"
	"sort"
	"time"
	"unsafe"
)

const (
	dockSwapAnimDuration = 240 * time.Millisecond
	dockSwapAnimTick     = 8 * time.Millisecond

	dockSwapRoleStatic   = 0
	dockSwapRoleOutgoing = 1
	dockSwapRoleShifted  = 2
	dockSwapRoleIncoming = 3
)

type dockSwapTrack struct {
	hwnd   uintptr
	pid    uint32
	thumb  uintptr
	fromRc windowRect
	curRc  windowRect
	toRc   windowRect
	role   int
}

// dockCubicBezier 计算标准三次贝塞尔缓动曲线（如 cubic-bezier(0.22, 1, 0.36, 1)）。
func dockCubicBezier(t, x1, y1, x2, y2 float64) float64 {
	if t <= 0 {
		return 0
	}
	if t >= 1 {
		return 1
	}
	u := t
	for i := 0; i < 6; i++ {
		inv := 1 - u
		x := 3*inv*inv*u*x1 + 3*inv*u*u*x2 + u*u*u
		dx := 3*inv*inv*x1 + 6*inv*u*(x2-x1) + 3*u*u*(1-x2)
		if math.Abs(dx) < 1e-6 {
			break
		}
		u -= (x - t) / dx
		if u < 0 {
			u = 0
		} else if u > 1 {
			u = 1
		}
	}
	inv := 1 - u
	return 3*inv*inv*u*y1 + 3*inv*u*u*y2 + u*u*u
}

func dockLerpRect(a, b windowRect, k float64) windowRect {
	lerp := func(x0, x1 int32) int32 {
		return int32(math.Round(float64(x0) + (float64(x1)-float64(x0))*k))
	}
	r := windowRect{
		left:   lerp(a.left, b.left),
		top:    lerp(a.top, b.top),
		right:  lerp(a.right, b.right),
		bottom: lerp(a.bottom, b.bottom),
	}
	if r.right <= r.left {
		r.right = r.left + 1
	}
	if r.bottom <= r.top {
		r.bottom = r.top + 1
	}
	return r
}

func dockRectMoved(a, b windowRect, tol int32) bool {
	return dockAbs32(a.left-b.left) > tol ||
		dockAbs32(a.top-b.top) > tol ||
		dockAbs32(a.right-b.right) > tol ||
		dockAbs32(a.bottom-b.bottom) > tol
}

func dockUpdateSwapThumb(thumb uintptr, rc windowRect, opacity byte) bool {
	if thumb == 0 {
		return false
	}
	props := dwmThumbProps{
		dwFlags:     dwmTnpRectDest | dwmTnpOpacity | dwmTnpVisible | dwmTnpClientOnly,
		rcDest:      rc,
		opacity:     opacity,
		fVisible:    1,
		fClientOnly: 1,
	}
	hr, _, _ := procDwmUpdateProps.Call(thumb, uintptr(unsafe.Pointer(&props)))
	return hr == 0
}

func dockUnregisterSwapThumbs(tracks []dockSwapTrack) {
	for _, tr := range tracks {
		if tr.thumb != 0 {
			procDwmUnregister.Call(tr.thumb)
		}
	}
}

// cancelSwapAnim 立即中断正在进行的 DWM 换位动画并释放全部缩略图句柄，避免与拖拽/缩放/最小化冲突。
func (rt *dockHostRuntime) cancelSwapAnim() {
	rt.mu.Lock()
	rt.swapAnimSeq++
	tracks := rt.swapTracks
	rt.swapTracks = nil
	wasSwapping := rt.swapAnimating
	rt.swapAnimating = false
	if wasSwapping {
		rt.coverMode = false
	}
	rt.mu.Unlock()
	dockUnregisterSwapThumbs(tracks)
}

// syncSlotsAnimated 使用 Windows DWM 实时缩略图执行 120Hz 零冻结平滑换位动画：
// 所有游戏在 240ms 滑行期间持续以 60fps 实时渲染（绝不截静态图冻结），
// 升主位窗口在上层自然滑入主区，退副位窗口在下层柔和退让，后台同步完成单次缩放后无缝交还真实窗口。
func (rt *dockHostRuntime) syncSlotsAnimated(cssW, cssH float64, slots []WebDockSlot, focusPid uint32) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	px := enterPhysicalPixels()
	defer px.restore()

	rt.mu.Lock()
	hwnd := rt.hwnd
	minimized := rt.minimized
	dragging := rt.dragBusy
	wasSwapping := rt.swapAnimating
	oldSlots := append([]dockAttachedSlot(nil), rt.slots...)
	oldTracks := append([]dockSwapTrack(nil), rt.swapTracks...)
	rt.mu.Unlock()

	if hwnd == 0 || minimized || dragging || cssW < 100 || cssH < 100 || len(slots) < 2 {
		rt.syncSlots(cssW, cssH, slots)
		if focusPid != 0 {
			rt.focusGame(focusPid)
		}
		return
	}

	container, ok := dockClientRect(hwnd)
	if !ok {
		rt.syncSlots(cssW, cssH, slots)
		return
	}
	winW := container.right - container.left
	winH := container.bottom - container.top
	if winW <= 0 || winH <= 0 {
		rt.syncSlots(cssW, cssH, slots)
		return
	}

	// 汇总每个可见窗口的起始位置（若正在上一次动画中，则从当前实时飞行坐标无缝接续）与已有缩略图句柄。
	prevLocal := make(map[uintptr]windowRect, len(oldSlots))
	oldByHwnd := make(map[uintptr]dockAttachedSlot, len(oldSlots))
	var prevLargestHwnd uintptr
	var prevLargestArea int64
	for _, sl := range oldSlots {
		oldByHwnd[sl.hwnd] = sl
		if sl.visible && sl.hwnd != 0 {
			prevLocal[sl.hwnd] = sl.localRc
			area := int64(sl.localRc.right-sl.localRc.left) * int64(sl.localRc.bottom-sl.localRc.top)
			if area > prevLargestArea {
				prevLargestArea = area
				prevLargestHwnd = sl.hwnd
			}
		}
	}
	for _, tr := range oldTracks {
		if tr.hwnd != 0 {
			prevLocal[tr.hwnd] = tr.curRc
		}
	}

	scaleX := float64(winW) / cssW
	scaleY := float64(winH) / cssH

	newSlots := make([]dockAttachedSlot, 0, len(slots))
	newByHwnd := make(map[uintptr]int, len(slots))
	tracks := make([]dockSwapTrack, 0, len(slots))
	movedCount := 0
	var incomingHwnd uintptr

	for _, in := range slots {
		gh := in.HWND
		if gh == 0 || !dockWindowUsable(gh, in.PID) {
			gh = dockFindGameWindow(in.PID)
		}
		if gh == 0 || !dockAlive(gh) {
			continue
		}
		prev, hasPrev := oldByHwnd[gh]
		stripped := hasPrev && prev.stripped
		if !stripped {
			if hasNonClientFrame(gh) {
				ForceFullscreenStyle(gh)
			}
			stripped = true
		}
		taskbarHidden := hasPrev && prev.taskbarHidden
		if !taskbarHidden {
			dockTaskbarSet(gh, true)
			taskbarHidden = true
		}

		if in.Visible && in.W > 20 && in.H > 20 {
			l := int32(math.Round(in.X * scaleX))
			t := int32(math.Round(in.Y * scaleY))
			r := int32(math.Round((in.X + in.W) * scaleX))
			b := int32(math.Round((in.Y + in.H) * scaleY))
			if l < 0 {
				l = 0
			}
			if t < 0 {
				t = 0
			}
			if r > int32(winW) {
				r = int32(winW)
			}
			if b > int32(winH) {
				b = int32(winH)
			}
			if r-l > 20 && b-t > 20 {
				localRc := windowRect{left: l, top: t, right: r, bottom: b}
				screenRc := windowRect{
					left:   container.left + l,
					top:    container.top + t,
					right:  container.left + r,
					bottom: container.top + b,
				}
				newByHwnd[gh] = len(newSlots)
				newSlots = append(newSlots, dockAttachedSlot{
					pid:           in.PID,
					hwnd:          gh,
					localRc:       localRc,
					screenRc:      screenRc,
					visible:       true,
					stripped:      stripped,
					taskbarHidden: taskbarHidden,
				})
				fromRc, hadFrom := prevLocal[gh]
				if !hadFrom {
					fromRc = localRc
				}
				moved := dockRectMoved(fromRc, localRc, 4)
				role := dockSwapRoleStatic
				if moved {
					movedCount++
					if (focusPid != 0 && in.PID == focusPid) || (focusPid == 0 && in.Primary && gh != prevLargestHwnd) {
						role = dockSwapRoleIncoming
						incomingHwnd = gh
					} else if gh == prevLargestHwnd {
						role = dockSwapRoleOutgoing
					} else {
						role = dockSwapRoleShifted
					}
				} else if focusPid != 0 && in.PID == focusPid {
					incomingHwnd = gh
				}
				tracks = append(tracks, dockSwapTrack{
					hwnd:   gh,
					pid:    in.PID,
					fromRc: fromRc,
					curRc:  fromRc,
					toRc:   localRc,
					role:   role,
				})
				continue
			}
		}

		// 折叠或隐藏槽位
		curRect := prev.screenRc
		if gRect, okG := getWindowRect(gh); okG {
			curRect = windowRect{left: gRect.Left, top: gRect.Top, right: gRect.Right, bottom: gRect.Bottom}
		}
		target := dockCollapsedRect(container, curRect)
		localRc := windowRect{
			left:   target.left - container.left,
			top:    target.top - container.top,
			right:  target.right - container.left,
			bottom: target.bottom - container.top,
		}
		newByHwnd[gh] = len(newSlots)
		newSlots = append(newSlots, dockAttachedSlot{
			pid:           in.PID,
			hwnd:          gh,
			localRc:       localRc,
			screenRc:      target,
			visible:       false,
			stripped:      stripped,
			taskbarHidden: taskbarHidden,
		})
	}

	if movedCount == 0 || len(tracks) < 2 {
		if wasSwapping {
			rt.cancelSwapAnim()
		}
		rt.syncSlots(cssW, cssH, slots)
		if focusPid != 0 {
			rt.focusGame(focusPid)
		}
		return
	}

	// 按角色排序：静态槽位最底，退副位次之，普通位移再次，升主位最后注册以便 DWM 合成在最上层。
	sort.SliceStable(tracks, func(i, j int) bool {
		return tracks[i].role < tracks[j].role
	})

	// 为新顺序注册 DWM 实时缩略图（若连点中断，为了保证 incoming 始终在最上层，统一重注册新顺序并释放旧句柄）。
	freshTracks := make([]dockSwapTrack, 0, len(tracks))
	regOK := true
	for _, tr := range tracks {
		var th uintptr
		if hr, _, _ := procDwmRegister.Call(hwnd, tr.hwnd, uintptr(unsafe.Pointer(&th))); hr != 0 || th == 0 {
			regOK = false
			break
		}
		if !dockUpdateSwapThumb(th, tr.fromRc, 255) {
			procDwmUnregister.Call(th)
			regOK = false
			break
		}
		tr.thumb = th
		freshTracks = append(freshTracks, tr)
	}
	if !regOK {
		dockUnregisterSwapThumbs(freshTracks)
		if wasSwapping {
			rt.cancelSwapAnim()
		}
		rt.syncSlots(cssW, cssH, slots)
		if focusPid != 0 {
			rt.focusGame(focusPid)
		}
		return
	}

	// 恢复不再属于本容器的旧窗口任务栏入口
	for oldH, prev := range oldByHwnd {
		if _, kept := newByHwnd[oldH]; !kept && prev.taskbarHidden && dockAlive(oldH) {
			dockTaskbarSet(oldH, false)
		}
	}

	payloadCopy := append([]WebDockSlot(nil), slots...)
	rt.mu.Lock()
	rt.swapAnimSeq++
	seq := rt.swapAnimSeq
	staleTracks := rt.swapTracks
	rt.swapTracks = freshTracks
	rt.coverMode = true
	rt.swapAnimating = true
	rt.inInternalZSync = true
	rt.slots = newSlots
	rt.byHwnd = newByHwnd
	rt.lastWinX = container.left
	rt.lastWinY = container.top
	rt.lastWinW = int32(winW)
	rt.lastWinH = int32(winH)
	rt.lastCSSW = cssW
	rt.lastCSSH = cssH
	rt.lastSlots = payloadCopy
	if incomingHwnd != 0 {
		rt.activeGame = incomingHwnd
		if focusPid != 0 {
			rt.lastFocusedPID = focusPid
		}
	}
	rt.mu.Unlock()

	// 先将容器抬到全部游戏上方（此时所有可见游戏均已通过 DWM 实时缩略图显示在起始坐标，0ms 冻结、0 闪屏）。
	if !wasSwapping {
		procSetWindowPos.Call(hwnd, dockHwndTopmost, 0, 0, 0, 0, swpNoMove|swpNoSize|swpNoActivate)
		procSetWindowPos.Call(hwnd, dockHwndNoTopmost, 0, 0, 0, 0, swpNoMove|swpNoSize|swpNoActivate)
	}
	// 释放旧轮次的缩略图（新轮次已就位，切换瞬间无缝衔接）。
	dockUnregisterSwapThumbs(staleTracks)

	rt.mu.Lock()
	rt.inInternalZSync = false
	rt.mu.Unlock()

	// 后台静默把真实游戏窗口一次性缩放到目标位置（绝不压出屏外，保持 60fps 持续渲染）。
	for _, sl := range newSlots {
		if sl.hwnd == 0 || !dockAlive(sl.hwnd) {
			continue
		}
		if sl.visible {
			if iconic, _, _ := procIsIconic.Call(sl.hwnd); iconic != 0 {
				wallShowWindowAsync.Call(sl.hwnd, swRestore)
			}
		}
		prev, hasPrev := oldByHwnd[sl.hwnd]
		gw := sl.screenRc.right - sl.screenRc.left
		ghgt := sl.screenRc.bottom - sl.screenRc.top
		if !hasPrev || prev.visible != sl.visible || prev.screenRc != sl.screenRc {
			sameSize := hasPrev && prev.visible == sl.visible &&
				(prev.screenRc.right-prev.screenRc.left) == gw &&
				(prev.screenRc.bottom-prev.screenRc.top) == ghgt
			dockApplyWindowRect(sl.hwnd, sl.screenRc, sameSize)
		}
	}

	// 启动 120Hz 原生 DWM 实时滑行协程。
	leadHwnd := incomingHwnd
	go rt.runSwapAnimLoop(seq, leadHwnd)
}

func (rt *dockHostRuntime) runSwapAnimLoop(seq uint64, leadHwnd uintptr) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	px := enterPhysicalPixels()
	defer px.restore()

	start := time.Now()
	ticker := time.NewTicker(dockSwapAnimTick)
	defer ticker.Stop()

	for {
		elapsed := time.Since(start)
		progress := float64(elapsed) / float64(dockSwapAnimDuration)
		if progress > 1 {
			progress = 1
		}
		k := dockCubicBezier(progress, 0.4, 0.0, 0.2, 1.0)

		rt.mu.Lock()
		if rt.swapAnimSeq != seq || !rt.swapAnimating {
			rt.mu.Unlock()
			return
		}
		for i := range rt.swapTracks {
			tr := &rt.swapTracks[i]
			if tr.role == dockSwapRoleStatic {
				tr.curRc = tr.toRc
				continue
			}
			cur := dockLerpRect(tr.fromRc, tr.toRc, k)
			tr.curRc = cur
			var alpha byte = 255
			if tr.role == dockSwapRoleOutgoing {
				// 退副位在中段柔和降 12% 透明度以建立前后景层次，落地恢复 100%，毫无突兀变色感。
				dip := math.Sin(math.Pi * progress)
				alpha = byte(math.Round(255 - 32*dip))
			}
			dockUpdateSwapThumb(tr.thumb, cur, alpha)
		}
		rt.mu.Unlock()

		if progress >= 1 {
			break
		}
		<-ticker.C
	}

	// 留一帧供 DWM 呈现精准落位帧，再无缝交还已缩放完毕的真实游戏窗口。
	time.Sleep(12 * time.Millisecond)

	rt.mu.Lock()
	if rt.swapAnimSeq != seq {
		rt.mu.Unlock()
		return
	}
	tracks := rt.swapTracks
	rt.swapTracks = nil
	rt.coverMode = false
	rt.swapAnimating = false
	hwnd := rt.hwnd
	if leadHwnd == 0 {
		leadHwnd = rt.activeGame
	}
	ownSet := make(map[uintptr]bool, len(rt.slots)+1)
	if hwnd != 0 {
		ownSet[hwnd] = true
	}
	for _, sl := range rt.slots {
		if sl.hwnd != 0 {
			ownSet[sl.hwnd] = true
		}
	}
	rt.mu.Unlock()

	rt.syncZOrderLead(leadHwnd, false)
	if leadHwnd != 0 && dockAlive(leadHwnd) {
		fg, _, _ := procGetForegroundW.Call()
		if fg == 0 || ownSet[fg] {
			if fg != leadHwnd {
				procSetForeground.Call(leadHwnd)
			}
		}
	}
	// 先让真实游戏回到容器上方呈现一帧，再销毁 DWM 缩略图，避免出现 1 帧露底黑闪。
	time.Sleep(16 * time.Millisecond)
	dockUnregisterSwapThumbs(tracks)
	rt.invalidateTaskbarPreview()
	rt.scheduleRectVerify()
}
