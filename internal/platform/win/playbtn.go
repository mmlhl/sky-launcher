// @summary 登录界面播放按钮视觉定位与防抢占自动点击（PrintWindow 抓图、5% 切屏判据与监控墙瞬时穿透）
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
	playBtnFirstClickGap       = 220 * time.Millisecond
	playBtnSecondClickGap      = 90 * time.Millisecond
	playBtnPollInterval        = 200 * time.Millisecond
	playBtnChangeRatio         = 0.05
	playBtnChangeDiffThreshold = 25

	// 预览区在整窗中的比例范围：覆盖国际服居中(50%)及国服偏右(52%~90%)的播放按钮位置。
	playBtnRegionX0Ratio = 38
	playBtnRegionX1Ratio = 90
	playBtnRegionY0Ratio = 32
	playBtnRegionY1Ratio = 76

	// 播放三角在自适应采样网格下的连通块尺寸与填充率约束。
	playBtnBlobMinCells = 3
	playBtnBlobMaxCells = 16

	// 国际服纯白与暖白播放三角 RGB 阈值及 r-b 暖色调区间。
	playBtnWhiteR   = 200
	playBtnWhiteG   = 185
	playBtnWhiteB   = 140
	playBtnWarmLow  = 15
	playBtnWarmHigh = 60
	playBtnPureMin  = 205
	playBtnPureDiff = 24

	// 外扩四周必须是深色按钮底（60 分位亮度上限）。
	playBtnSurroundP60Max = 110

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

	// 点击前将窗口送到前台；若需要焦点弹跳则先切 Shell/桌面窗再切回目标窗口。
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
	if playBtnChanged(img, cur) {
		Logf("自动进入：%s 第 1 下点击后画面已切换，进入游戏", playBtnWindowLabel(hwnd))
		return PlayButtonResult{Found: true, Clicked: true, Gone: true}
	}

	// 第 2 下：先补发一次 Space（国际服标题页原生支持 SPACE 确认进入），再二次点击兜底。
	SendSpaceKey(hwnd)
	time.Sleep(playBtnFirstClickGap)
	cur, ok = playBtnCapture(hwnd)
	if ok && cur != nil && playBtnChanged(img, cur) {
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
	if playBtnChanged(img, cur) {
		Logf("自动进入：%s 第 2 下点击后画面已切换，进入游戏", playBtnWindowLabel(hwnd))
		return PlayButtonResult{Found: true, Clicked: true, Gone: true}
	}

	// 第 3 下：点完后立刻将光标移到窗口左上角 (12, 12)，避免悬停光晕污染后续截图比对。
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
		if playBtnChanged(img, cur) {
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

// playBtnLocate 在整窗画面中定位暖白播放三角并返回其质心（窗口坐标）。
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
	if total < playBtnBlobMinCells {
		return 0, 0, false
	}

	area, cx, cy, minX, minY, maxX, maxY, ok := playBtnLargestComponent(mask, sw, sh)
	if !ok {
		return 0, 0, false
	}

	bw := maxX - minX + 1
	bh := maxY - minY + 1
	if bw < playBtnBlobMinCells || bh < playBtnBlobMinCells ||
		bw > playBtnBlobMaxCells || bh > playBtnBlobMaxCells {
		return 0, 0, false
	}
	fill := float64(area) / float64(bw*bh)
	if fill < 0.4 || fill > 0.85 {
		return 0, 0, false
	}

	pad := step * 3 / 2
	if pad < 3 {
		pad = 3
	}
	if !playBtnDarkSurround(img, x0+minX*step, y0+minY*step,
		x0+maxX*step, y0+maxY*step, pad) {
		return 0, 0, false
	}
	return x0 + int(cx*float64(step)), y0 + int(cy*float64(step)), true
}

func playBtnLargestComponent(mask []bool, w, h int) (area int, cx, cy float64, minX, minY, maxX, maxY int, ok bool) {
	seen := make([]bool, len(mask))
	stack := make([]int, 0, 64)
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
		if a > area {
			area = a
			cx, cy = float64(sumX)/float64(a), float64(sumY)/float64(a)
			minX, minY, maxX, maxY = lx, ly, hx, hy
			ok = true
		}
	}
	return
}

func playBtnDarkSurround(img *playBtnImage, x0, y0, x1, y1, pad int) bool {
	vx0, vy0 := playBtnClampInt(x0-pad, 0, img.w-1), playBtnClampInt(y0-pad, 0, img.h-1)
	vx1, vy1 := playBtnClampInt(x1+pad, 0, img.w-1), playBtnClampInt(y1+pad, 0, img.h-1)
	vals := make([]uint8, 0, (vx1-vx0+1)*(vy1-vy0+1))
	for py := vy0; py <= vy1; py++ {
		for px := vx0; px <= vx1; px++ {
			i := (py*img.w + px) * 4
			m := img.pix[i]
			if v := img.pix[i+1]; v > m {
				m = v
			}
			if v := img.pix[i+2]; v > m {
				m = v
			}
			vals = append(vals, m)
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

func playBtnClick(hwnd uintptr, x, y int) {
	playBtnMoveCursor(hwnd, x, y)
	time.Sleep(40 * time.Millisecond)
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

func playBtnChanged(a, b *playBtnImage) bool {
	if a == nil || b == nil || a.w != b.w || a.h != b.h {
		return false
	}
	diff, total := 0, a.w*a.h
	if total <= 0 {
		return false
	}
	for i := 0; i < len(a.pix); i += 4 {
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
			if float64(diff)/float64(total) >= playBtnChangeRatio {
				return true
			}
		}
	}
	return false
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
