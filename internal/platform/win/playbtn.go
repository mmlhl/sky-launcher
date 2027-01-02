// @summary 登录界面播放按钮视觉定位与防抢占自动点击（PrintWindow 抓图、全连通块筛选、防误判切屏与监控墙瞬时穿透）
package win

import (
	"runtime"
	"sort"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

const (
	playBtnFirstClickGap          = 220 * time.Millisecond
	playBtnSecondClickGap         = 90 * time.Millisecond
	playBtnPollInterval           = 200 * time.Millisecond
	playBtnLeftPanelChangeRatio   = 0.08
	playBtnWholeScreenChangeRatio = 0.28
	playBtnChangeDiffThreshold    = 25

	// 预览区在整窗中的比例范围：覆盖国际服居中(50%)及国服偏右(52%~94%)的播放按钮位置。
	playBtnRegionX0Ratio = 38
	playBtnRegionX1Ratio = 94
	playBtnRegionY0Ratio = 32
	playBtnRegionY1Ratio = 76

	// 国际服纯白与暖白播放三角 RGB 阈值及 r-b 暖色调区间。
	playBtnWhiteR   = 200
	playBtnWhiteG   = 185
	playBtnWhiteB   = 140
	playBtnWarmLow  = 15
	playBtnWarmHigh = 60
	playBtnPureMin  = 205
	playBtnPureDiff = 24

	// 外扩四周必须是深色按钮底（60 分位感知亮度上限；日落/霞光场景下按钮底约 95~125，太阳/亮云 >= 205）。
	playBtnSurroundP60Max = 145

	playBtnMinWinW   = 160
	playBtnMinWinH   = 90
	playBtnMaxWinDim = 8192

	playBtnPwRenderFullContent = 2
	playBtnSwpNoSize           = 0x0001
	playBtnSwpNoMove           = 0x0002
	playBtnSwpShowWindow       = 0x0040
	playBtnMouseEventLeftDown  = 0x0002
	playBtnMouseEventLeftUp    = 0x0004
	playBtnVkLButton           = 0x01
	playBtnVkRButton           = 0x02
)

// playBtnMu 保证多开并发时任意时刻仅一个窗口占用鼠标与前台点击。
var playBtnMu sync.Mutex

var (
	playBtnProcGetWindowDC        = user32.NewProc("GetWindowDC")
	playBtnProcReleaseDC          = user32.NewProc("ReleaseDC")
	playBtnProcPrintWindow        = user32.NewProc("PrintWindow")
	playBtnProcGetWindowTextLenW  = user32.NewProc("GetWindowTextLengthW")
	playBtnProcGetForegroundWin   = user32.NewProc("GetForegroundWindow")
	playBtnProcBringWindowToTop   = user32.NewProc("BringWindowToTop")
	playBtnProcSetCursorPos       = user32.NewProc("SetCursorPos")
	playBtnProcMouseEvent         = user32.NewProc("mouse_event")
	playBtnProcWindowFromPoint    = user32.NewProc("WindowFromPoint")
	playBtnProcGetShellWindow     = user32.NewProc("GetShellWindow")
	playBtnProcGetDesktopWindow   = user32.NewProc("GetDesktopWindow")
	playBtnProcCreateCompatibleDC = gdi32.NewProc("CreateCompatibleDC")
	playBtnProcCreateDIBSection   = gdi32.NewProc("CreateDIBSection")
	playBtnProcDeleteDC           = gdi32.NewProc("DeleteDC")
)

type playBtnBitmapInfoHeader struct {
	size          uint32
	width         int32
	height        int32
	planes        uint16
	bitCount      uint16
	compression   uint32
	sizeImage     uint32
	xPelsPerMeter int32
	yPelsPerMeter int32
	clrUsed       uint32
	clrImportant  uint32
}

type playBtnBitmapInfo struct {
	header playBtnBitmapInfoHeader
	colors [3]uint32
}

// playBtnImage 是自上而下的 32 位 BGRA 位图缓冲。
type playBtnImage struct {
	w, h int
	pix  []byte
}

// PlayButtonResult 描述单次尝试识别并点击登录界面的结果。
type PlayButtonResult struct {
	Found   bool
	Clicked bool
	Gone    bool
	Yielded bool
}

// TryClickPlayButton 抓取目标窗口画面并尝试点击登录界面播放按钮（线程安全，多开自动互斥排队）。
func TryClickPlayButton(hwnd uintptr, pid uint32, bounceFocus bool, goneWindow time.Duration) PlayButtonResult {
	playBtnMu.Lock()
	defer playBtnMu.Unlock()
	return playBtnClickLocked(hwnd, pid, bounceFocus, goneWindow)
}

func playBtnClickLocked(hwnd uintptr, pid uint32, bounceFocus bool, goneWindow time.Duration) PlayButtonResult {
	if hwnd == 0 {
		return PlayButtonResult{}
	}
	if ok, _, _ := procIsWindow.Call(hwnd); ok == 0 {
		return PlayButtonResult{}
	}
	if iconic, _, _ := procIsIconic.Call(hwnd); iconic != 0 {
		return PlayButtonResult{}
	}
	actualPID := wallWindowPID(hwnd)
	if actualPID == 0 {
		return PlayButtonResult{}
	}
	if pid == 0 {
		pid = actualPID
	} else if actualPID != pid {
		return PlayButtonResult{}
	}

	img, ok := playBtnCapture(hwnd)
	if !ok || img == nil {
		return PlayButtonResult{}
	}
	x, y, found := playBtnLocate(img)
	if !found {
		return PlayButtonResult{}
	}

	// 点击前解除可能残留的全局 ClipCursor 禁锢，并将窗口送到前台（需要时走焦点弹跳）。
	ReleaseCursorClipIfRestricted()
	playBtnActivateWindowFocus(hwnd, bounceFocus)

	// 第 1 下：激活窗口并触发进入。
	hit, yielded := playBtnGuardedClick(hwnd, pid, x, y)
	if yielded {
		return PlayButtonResult{Found: true, Yielded: true}
	}
	if !hit {
		return PlayButtonResult{Found: true}
	}
	time.Sleep(playBtnFirstClickGap)
	cur, ok := playBtnCapture(hwnd)
	if !ok || cur == nil {
		Logf("自动进入：%s 第 1 下后抓图失败，为安全不再盲点", playBtnWindowLabel(hwnd))
		return PlayButtonResult{Found: true, Clicked: true}
	}
	if playBtnHasTransitioned(img, cur, x, y) {
		Logf("自动进入：%s 第 1 下点击后画面已切换，进入游戏", playBtnWindowLabel(hwnd))
		return PlayButtonResult{Found: true, Clicked: true, Gone: true}
	}

	// 第 2 下：先补发一次 Space（国际服标题页原生支持 SPACE 确认进入），再二次点击兜底。
	SendSpaceKey(hwnd)
	time.Sleep(playBtnFirstClickGap)
	cur, ok = playBtnCapture(hwnd)
	if ok && cur != nil && playBtnHasTransitioned(img, cur, x, y) {
		Logf("自动进入：%s 发送 Space 后画面已切换，进入游戏", playBtnWindowLabel(hwnd))
		return PlayButtonResult{Found: true, Clicked: true, Gone: true}
	}

	playBtnMoveCursor(hwnd, x, y)
	time.Sleep(playBtnSecondClickGap)
	hit2, yielded2 := playBtnGuardedClick(hwnd, pid, x, y)
	if yielded2 {
		return PlayButtonResult{Found: true, Clicked: true, Yielded: true}
	}
	if !hit2 {
		return PlayButtonResult{Found: true, Clicked: true}
	}
	time.Sleep(playBtnFirstClickGap)
	cur, ok = playBtnCapture(hwnd)
	if !ok || cur == nil {
		Logf("自动进入：%s 第 2 下后抓图失败，为安全不再盲点", playBtnWindowLabel(hwnd))
		return PlayButtonResult{Found: true, Clicked: true}
	}
	if playBtnHasTransitioned(img, cur, x, y) {
		Logf("自动进入：%s 第 2 下点击后画面已切换，进入游戏", playBtnWindowLabel(hwnd))
		return PlayButtonResult{Found: true, Clicked: true, Gone: true}
	}

	// 第 3 下前若连点 2 下都无效且本轮尚未做过焦点弹跳，主动做一次焦点弹跳再点；
	// 点完后立刻将光标移到窗口左上角 (12, 12)，避免悬停光晕污染后续截图比对。
	if !bounceFocus {
		playBtnActivateWindowFocus(hwnd, true)
	}
	playBtnMoveCursor(hwnd, x, y)
	time.Sleep(playBtnSecondClickGap)
	hit3, yielded3 := playBtnGuardedClick(hwnd, pid, x, y)
	if yielded3 {
		return PlayButtonResult{Found: true, Clicked: true, Yielded: true}
	}
	if !hit3 {
		return PlayButtonResult{Found: true, Clicked: true}
	}
	playBtnMoveCursorOff(hwnd)

	deadline := time.Now().Add(goneWindow)
	for time.Now().Before(deadline) {
		time.Sleep(playBtnPollInterval)
		cur, ok := playBtnCapture(hwnd)
		if !ok || cur == nil {
			continue
		}
		if playBtnHasTransitioned(img, cur, x, y) {
			Logf("自动进入：%s 第 3 下点击后画面已切换，进入游戏", playBtnWindowLabel(hwnd))
			return PlayButtonResult{Found: true, Clicked: true, Gone: true}
		}
	}
	Logf("自动进入：%s 连点 3 下画面仍未切换（仍在准备界面），下一轮重试", playBtnWindowLabel(hwnd))
	return PlayButtonResult{Found: true, Clicked: true}
}

// playBtnGuardedClick 在每次物理点击前执行用户鼠标避让、监控墙瞬时穿透与 WindowFromPoint 归属校验。
func playBtnGuardedClick(hwnd uintptr, pid uint32, x, y int) (hit, yielded bool) {
	if playBtnUserMouseButtonsDown() {
		return false, true
	}
	sx, sy, ok := playBtnScreenPointOf(hwnd, x, y)
	if !ok {
		return false, false
	}
	if WallContainsPoint(sx, sy) {
		SetWallClickThrough(true)
		defer SetWallClickThrough(false)
	}
	if !playBtnPointHitsProcess(pid, sx, sy) {
		Logf("自动进入：%s 的按钮被其它窗口挡住（可能是监控墙），本轮跳过", playBtnWindowLabel(hwnd))
		return false, false
	}
	playBtnClick(hwnd, x, y)
	return true, false
}

// playBtnCapture 在物理像素上下文中使用 PrintWindow(PW_RENDERFULLCONTENT) 抓取整窗画面。
func playBtnCapture(hwnd uintptr) (*playBtnImage, bool) {
	var img *playBtnImage
	var ok bool
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	px := enterPhysicalPixels()
	defer px.restore()

	img, ok = playBtnCaptureLocked(hwnd)
	return img, ok
}

func playBtnCaptureLocked(hwnd uintptr) (*playBtnImage, bool) {
	if iconic, _, _ := procIsIconic.Call(hwnd); iconic != 0 {
		return nil, false
	}
	wr, ok := getWindowRect(hwnd)
	if !ok {
		return nil, false
	}
	w, h := int(wr.Right-wr.Left), int(wr.Bottom-wr.Top)
	if w < playBtnMinWinW || h < playBtnMinWinH || w > playBtnMaxWinDim || h > playBtnMaxWinDim {
		return nil, false
	}

	hdc, _, _ := playBtnProcGetWindowDC.Call(hwnd)
	if hdc == 0 {
		return nil, false
	}
	defer playBtnProcReleaseDC.Call(hwnd, hdc)

	memDC, _, _ := playBtnProcCreateCompatibleDC.Call(hdc)
	if memDC == 0 {
		return nil, false
	}
	defer playBtnProcDeleteDC.Call(memDC)

	var bi playBtnBitmapInfo
	bi.header.size = uint32(unsafe.Sizeof(bi.header))
	bi.header.width = int32(w)
	bi.header.height = -int32(h) // 负高度表示自上而下
	bi.header.planes = 1
	bi.header.bitCount = 32

	var bits unsafe.Pointer
	dib, _, _ := playBtnProcCreateDIBSection.Call(hdc, uintptr(unsafe.Pointer(&bi)), 0,
		uintptr(unsafe.Pointer(&bits)), 0, 0)
	if dib == 0 || bits == nil {
		return nil, false
	}
	defer procDeleteObject.Call(dib)

	old, _, _ := procSelectObject.Call(memDC, dib)
	defer procSelectObject.Call(memDC, old)

	if ret, _, _ := playBtnProcPrintWindow.Call(hwnd, memDC, playBtnPwRenderFullContent); ret == 0 {
		return nil, false
	}

	pix := unsafe.Slice((*byte)(bits), w*h*4)
	out := make([]byte, len(pix))
	copy(out, pix)
	return &playBtnImage{w: w, h: h, pix: out}, true
}

type playBtnComponent struct {
	area       int
	cx, cy     float64
	minX, minY int
	maxX, maxY int
}

// playBtnLocate 在整窗画面中定位暖白/纯白播放三角并返回其质心（窗口坐标）。
// 遍历全部连通块（而非只看最大块），避免日落太阳/亮云比播放三角更大时误丢候选；
// 尺寸判据换算为真实像素区间，避免小窗口（如 398×252、592×354）下 step=1 导致格数超上限漏检。
func playBtnLocate(img *playBtnImage) (int, int, bool) {
	if img == nil || img.w < playBtnMinWinW || img.h < playBtnMinWinH {
		return 0, 0, false
	}

	refH := img.h
	if rw := img.w * 3 / 4; rw < refH {
		refH = rw
	}
	step := refH / 180
	if refH <= 900 && step > 4 {
		step = 4
	}
	if step < 1 {
		step = 1
	}

	x0 := img.w * playBtnRegionX0Ratio / 100
	x1 := img.w * playBtnRegionX1Ratio / 100
	y0 := img.h * playBtnRegionY0Ratio / 100
	y1 := img.h * playBtnRegionY1Ratio / 100

	sw := (x1 - x0 + step - 1) / step
	sh := (y1 - y0 + step - 1) / step
	if sw <= 0 || sh <= 0 {
		return 0, 0, false
	}

	mask := make([]bool, sw*sh)
	total := 0
	for sy := 0; sy < sh; sy++ {
		py := y0 + sy*step
		for sx := 0; sx < sw; sx++ {
			px := x0 + sx*step
			i := (py*img.w + px) * 4
			b, g, r := int(img.pix[i]), int(img.pix[i+1]), int(img.pix[i+2])
			warm := r - b
			isWarmWhite := r > playBtnWhiteR && g > playBtnWhiteG && b > playBtnWhiteB &&
				warm > playBtnWarmLow && warm < playBtnWarmHigh
			isPureWhite := r > playBtnPureMin && g > playBtnPureMin && b > playBtnPureMin &&
				warm >= -playBtnPureDiff && warm <= playBtnPureDiff
			if isWarmWhite || isPureWhite {
				mask[sy*sw+sx] = true
				total++
			}
		}
	}
	if total < 4 {
		return 0, 0, false
	}

	comps := playBtnCollectComponents(mask, sw, sh)
	if len(comps) == 0 {
		return 0, 0, false
	}

	// 真实像素尺寸阈值：兼容极小副窗（游戏 UI 不再继续缩小，约 12~22px）与大主窗（约 refH 的 2.2%~6.5%）
	minPx := refH * 18 / 1000
	if minPx < 8 {
		minPx = 8
	}
	maxPxW := refH * 75 / 1000
	if maxPxW < 28 {
		maxPxW = 28
	}
	maxPxH := refH * 85 / 1000
	if maxPxH < 32 {
		maxPxH = 32
	}

	pad := step * 3 / 2
	if pad < 5 {
		pad = 5
	}

	// 按面积从大到小筛第一个同时满足尺寸、长宽比、填充率与深色按钮底的连通块
	sort.Slice(comps, func(i, j int) bool { return comps[i].area > comps[j].area })
	for _, c := range comps {
		bw := c.maxX - c.minX + 1
		bh := c.maxY - c.minY + 1
		if bw < 3 || bh < 3 {
			continue
		}
		pw := bw * step
		ph := bh * step
		if pw < minPx || ph < minPx || pw > maxPxW || ph > maxPxH {
			continue
		}
		if pw*2 < ph || ph*2 < pw {
			continue
		}
		fill := float64(c.area) / float64(bw*bh)
		if fill < 0.38 || fill > 0.85 {
			continue
		}
		if !playBtnDarkSurround(img, x0+c.minX*step, y0+c.minY*step,
			x0+c.maxX*step, y0+c.maxY*step, pad) {
			continue
		}
		return x0 + int(c.cx*float64(step)), y0 + int(c.cy*float64(step)), true
	}
	return 0, 0, false
}

// playBtnCollectComponents 在二值掩膜上收集全部面积 >= 4 的 4 连通块（用栈避免递归爆栈）。
func playBtnCollectComponents(mask []bool, w, h int) []playBtnComponent {
	seen := make([]bool, len(mask))
	stack := make([]int, 0, 64)
	var out []playBtnComponent
	for start := 0; start < len(mask); start++ {
		if !mask[start] || seen[start] {
			continue
		}
		seen[start] = true
		stack = append(stack[:0], start)
		a := 0
		sumX, sumY := 0, 0
		lx, ly, hx, hy := w, h, -1, -1
		for len(stack) > 0 {
			cur := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			y, x := cur/w, cur%w
			a++
			sumX += x
			sumY += y
			if x < lx {
				lx = x
			}
			if y < ly {
				ly = y
			}
			if x > hx {
				hx = x
			}
			if y > hy {
				hy = y
			}
			if x > 0 && mask[cur-1] && !seen[cur-1] {
				seen[cur-1] = true
				stack = append(stack, cur-1)
			}
			if x < w-1 && mask[cur+1] && !seen[cur+1] {
				seen[cur+1] = true
				stack = append(stack, cur+1)
			}
			if y > 0 && mask[cur-w] && !seen[cur-w] {
				seen[cur-w] = true
				stack = append(stack, cur-w)
			}
			if y < h-1 && mask[cur+w] && !seen[cur+w] {
				seen[cur+w] = true
				stack = append(stack, cur+w)
			}
		}
		if a >= 4 {
			out = append(out, playBtnComponent{
				area: a,
				cx:   float64(sumX) / float64(a),
				cy:   float64(sumY) / float64(a),
				minX: lx, minY: ly, maxX: hx, maxY: hy,
			})
		}
	}
	return out
}

// playBtnDarkSurround 检查外接框外扩一圈（不含三角内部亮像素）的感知亮度是否为深色按钮底，
// 用来排除太阳、亮云、角色浅色块；用感知亮度替代 max(R,G,B) 以兼容暖红日落背景。
func playBtnDarkSurround(img *playBtnImage, x0, y0, x1, y1, pad int) bool {
	vx0, vy0 := playBtnClampInt(x0-pad, 0, img.w-1), playBtnClampInt(y0-pad, 0, img.h-1)
	vx1, vy1 := playBtnClampInt(x1+pad, 0, img.w-1), playBtnClampInt(y1+pad, 0, img.h-1)
	vals := make([]uint8, 0, (vx1-vx0+1)*(vy1-vy0+1))
	for py := vy0; py <= vy1; py++ {
		for px := vx0; px <= vx1; px++ {
			// 跳过内框中心，重点衡量外圈按钮半透明暗底
			if px >= x0 && px <= x1 && py >= y0 && py <= y1 {
				continue
			}
			i := (py*img.w + px) * 4
			b, g, r := int(img.pix[i]), int(img.pix[i+1]), int(img.pix[i+2])
			lum := (299*r + 587*g + 114*b) / 1000
			vals = append(vals, uint8(lum))
		}
	}
	if len(vals) == 0 {
		return false
	}
	sort.Slice(vals, func(i, j int) bool { return vals[i] < vals[j] })
	return int(vals[len(vals)*60/100]) <= playBtnSurroundP60Max
}

func playBtnClampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func playBtnActivate(hwnd uintptr) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	px := enterPhysicalPixels()
	defer px.restore()

	me, _, _ := procGetCurrentThreadId.Call()
	fg, _, _ := playBtnProcGetForegroundWin.Call()
	var tidFG uintptr
	if fg != 0 {
		tidFG, _, _ = procGetWindowThread.Call(fg, 0)
	}
	tidTarget, _, _ := procGetWindowThread.Call(hwnd, 0)

	var a1, a2 uintptr
	if tidFG != 0 && tidFG != me {
		a1, _, _ = procAttachThreadInput.Call(me, tidFG, 1)
	}
	if tidTarget != 0 && tidTarget != me && tidTarget != tidFG {
		a2, _, _ = procAttachThreadInput.Call(me, tidTarget, 1)
	}
	defer func() {
		if a1 != 0 {
			procAttachThreadInput.Call(me, tidFG, 0)
		}
		if a2 != 0 {
			procAttachThreadInput.Call(me, tidTarget, 0)
		}
	}()

	procSetWindowPos.Call(hwnd, 0, 0, 0, 0, 0, playBtnSwpNoMove|playBtnSwpNoSize|playBtnSwpShowWindow)
	playBtnProcBringWindowToTop.Call(hwnd)
	procSetForeground.Call(hwnd)
	procSetFocus.Call(hwnd)
	time.Sleep(120 * time.Millisecond)
}

func playBtnIsForeground(hwnd uintptr) bool {
	fg, _, _ := playBtnProcGetForegroundWin.Call()
	return fg == hwnd
}

func playBtnActivateWindowFocus(hwnd uintptr, bounce bool) {
	if bounce {
		neutral, _, _ := playBtnProcGetShellWindow.Call()
		if neutral == 0 || neutral == hwnd {
			neutral, _, _ = playBtnProcGetDesktopWindow.Call()
		}
		if neutral != 0 && neutral != hwnd {
			playBtnActivate(neutral)
			time.Sleep(60 * time.Millisecond)
		}
		playBtnActivate(hwnd)
		return
	}
	if !playBtnIsForeground(hwnd) {
		playBtnActivate(hwnd)
	}
}

func playBtnMoveCursorOff(hwnd uintptr) {
	playBtnMoveCursor(hwnd, 12, 12)
}

// playBtnClick 在窗口内 (x,y) 处点击左键：先悬停 40ms 让按钮响应悬停态，落下前再贴回一次坐标，防止后台窗口抢偏光标。
func playBtnClick(hwnd uintptr, x, y int) {
	playBtnMoveCursor(hwnd, x, y)
	time.Sleep(40 * time.Millisecond)
	playBtnMoveCursor(hwnd, x, y)
	playBtnProcMouseEvent.Call(playBtnMouseEventLeftDown, 0, 0, 0, 0)
	time.Sleep(40 * time.Millisecond)
	playBtnProcMouseEvent.Call(playBtnMouseEventLeftUp, 0, 0, 0, 0)
}

func playBtnMoveCursor(hwnd uintptr, x, y int) {
	sx, sy, ok := playBtnScreenPointOf(hwnd, x, y)
	if !ok {
		return
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	px := enterPhysicalPixels()
	defer px.restore()
	playBtnProcSetCursorPos.Call(uintptr(int32(sx)), uintptr(int32(sy)))
}

func playBtnScreenPointOf(hwnd uintptr, x, y int) (int, int, bool) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	px := enterPhysicalPixels()
	defer px.restore()
	wr, ok := getWindowRect(hwnd)
	if !ok {
		return 0, 0, false
	}
	return int(wr.Left) + x, int(wr.Top) + y, true
}

func playBtnUserMouseButtonsDown() bool {
	if k, _, _ := procGetAsyncKeyState.Call(playBtnVkLButton); k&0x8000 != 0 {
		return true
	}
	if k, _, _ := procGetAsyncKeyState.Call(playBtnVkRButton); k&0x8000 != 0 {
		return true
	}
	return false
}

func playBtnPointHitsProcess(pid uint32, x, y int) bool {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	px := enterPhysicalPixels()
	defer px.restore()
	h := playBtnWindowFromPoint(x, y)
	if h == 0 {
		return false
	}
	return wallWindowPID(h) == pid
}

// playBtnWindowFromPoint 按值传递 POINT 结构体（x64 打包为低 32 位 X、高 32 位 Y）。
func playBtnWindowFromPoint(x, y int) uintptr {
	raw := uintptr(uint64(uint32(int32(x))) | uint64(uint32(int32(y)))<<32)
	h, _, _ := playBtnProcWindowFromPoint.Call(raw)
	return h
}

// playBtnRegionChangedRatio 计算两帧在指定子矩形内（像素绝对差 > 25）的变化比例。
func playBtnRegionChangedRatio(a, b *playBtnImage, x0, y0, x1, y1 int) float64 {
	if a == nil || b == nil || a.w != b.w || a.h != b.h {
		return 0
	}
	x0 = playBtnClampInt(x0, 0, a.w)
	x1 = playBtnClampInt(x1, x0, a.w)
	y0 = playBtnClampInt(y0, 0, a.h)
	y1 = playBtnClampInt(y1, y0, a.h)
	total := (x1 - x0) * (y1 - y0)
	if total <= 0 {
		return 0
	}
	diff := 0
	for y := y0; y < y1; y++ {
		row := y * a.w
		for x := x0; x < x1; x++ {
			i := (row + x) * 4
			d := int(a.pix[i]) - int(b.pix[i])
			if d < 0 {
				d = -d
			}
			dn := int(a.pix[i+1]) - int(b.pix[i+1])
			if dn < 0 {
				dn = -dn
			}
			if dn > d {
				d = dn
			}
			dr := int(a.pix[i+2]) - int(b.pix[i+2])
			if dr < 0 {
				dr = -dr
			}
			if dr > d {
				d = dr
			}
			if d > playBtnChangeDiffThreshold {
				diff++
			}
		}
	}
	return float64(diff) / float64(total)
}

// playBtnLeftPanelChangedRatio 计算登录准备界面左侧静态公告栏区域（X: 2%~40%, Y: 0%~90%）的变化比例。
func playBtnLeftPanelChangedRatio(a, b *playBtnImage) float64 {
	if a == nil || b == nil {
		return 0
	}
	return playBtnRegionChangedRatio(a, b, a.w*2/100, 0, a.w*40/100, a.h*90/100)
}

// playBtnHasTransitioned 判断点击前后画面是否真正离开了登录准备界面：
//  1. 若 after 中同一位置附近依然能识别到播放三角，直接判 false（防止悬停白框或云层动画误判为已进入）；
//  2. 否则要求左侧静态公告栏变化 >= 8%，或整屏变化 >= 28%，杜绝小窗口右侧 3D 云层飘动导致的 5% 误报。
func playBtnHasTransitioned(before, after *playBtnImage, btnX, btnY int) bool {
	if before == nil || after == nil || before.w != after.w || before.h != after.h {
		return false
	}
	if ax, ay, ok := playBtnLocate(after); ok {
		dx := ax - btnX
		if dx < 0 {
			dx = -dx
		}
		dy := ay - btnY
		if dy < 0 {
			dy = -dy
		}
		tolX := after.w / 10
		if tolX < 24 {
			tolX = 24
		}
		tolY := after.h / 10
		if tolY < 24 {
			tolY = 24
		}
		if dx <= tolX && dy <= tolY {
			return false
		}
	}
	if playBtnLeftPanelChangedRatio(before, after) >= playBtnLeftPanelChangeRatio {
		return true
	}
	return playBtnRegionChangedRatio(before, after, 0, 0, before.w, before.h) >= playBtnWholeScreenChangeRatio
}

func playBtnWindowLabel(hwnd uintptr) string {
	n, _, _ := playBtnProcGetWindowTextLenW.Call(hwnd)
	if n == 0 {
		return "游戏窗口"
	}
	buf := make([]uint16, n+1)
	m, _, _ := procGetWindowTextW.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), n+1)
	if m == 0 {
		return "游戏窗口"
	}
	return syscall.UTF16ToString(buf[:m])
}
