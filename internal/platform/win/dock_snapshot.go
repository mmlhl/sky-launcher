// @summary 停靠容器窗口缩略图抓取：PrintWindow 桌面回退、等比缩放与并发限时快照
package win

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/jpeg"
	"runtime"
	"sync"
	"time"
	"unsafe"
)

const (
	dockSnapPwRenderFullContent = 2
	dockSnapMaxWidth            = 800
	dockSnapJPEGQuality         = 82
	dockSnapSrcCopy             = 0x00CC0020
)

var (
	dockProcPrintWindow      = user32.NewProc("PrintWindow")
	dockProcGetWindowDC      = user32.NewProc("GetWindowDC")
	dockProcGetDC            = user32.NewProc("GetDC")
	dockProcReleaseDC        = user32.NewProc("ReleaseDC")
	dockProcCreateCompatDC   = gdi32.NewProc("CreateCompatibleDC")
	dockProcDeleteDC         = gdi32.NewProc("DeleteDC")
	dockProcCreateDIBSection = gdi32.NewProc("CreateDIBSection")
	dockProcBitBlt           = gdi32.NewProc("BitBlt")
)

type dockSnapBitmapInfoHeader struct {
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

type dockSnapBitmapInfo struct {
	header dockSnapBitmapInfoHeader
	colors [3]uint32
}

// dockSnapScaleSize 按最大宽度等比缩放源尺寸，源宽不超过上限时保持原尺寸。
func dockSnapScaleSize(srcW, srcH, maxW int) (int, int) {
	if srcW <= 0 || srcH <= 0 {
		return 0, 0
	}
	if maxW <= 0 {
		maxW = dockSnapMaxWidth
	}
	if srcW <= maxW {
		return srcW, srcH
	}
	dstH := srcH * maxW / srcW
	if dstH < 1 {
		dstH = 1
	}
	return maxW, dstH
}

// dockSnapAllZero 抽样判断自上而下的 BGRA 缓冲是否全黑（PrintWindow 失败时的兜底依据）。
func dockSnapAllZero(bgra []byte) bool {
	n := len(bgra) / 4
	if n == 0 {
		return true
	}
	step := n / 64
	if step < 1 {
		step = 1
	}
	for i := 0; i < n; i += step {
		p := i * 4
		if bgra[p] != 0 || bgra[p+1] != 0 || bgra[p+2] != 0 {
			return false
		}
	}
	return true
}

// dockEncodeBGRADownscaleJPEG 将自上而下 BGRA 像素等比缩小并编码为 JPEG Data URL。
func dockEncodeBGRADownscaleJPEG(bgra []byte, srcW, srcH, maxW int) string {
	if srcW <= 0 || srcH <= 0 || len(bgra) < srcW*srcH*4 {
		return ""
	}
	dstW, dstH := dockSnapScaleSize(srcW, srcH, maxW)
	if dstW <= 0 || dstH <= 0 {
		return ""
	}
	img := image.NewRGBA(image.Rect(0, 0, dstW, dstH))
	pix := img.Pix
	for y := 0; y < dstH; y++ {
		sy := y * srcH / dstH
		srcRow := sy * srcW * 4
		dstRow := y * dstW * 4
		for x := 0; x < dstW; x++ {
			sx := x * srcW / dstW
			si := srcRow + sx*4
			di := dstRow + x*4
			pix[di] = bgra[si+2]   // R
			pix[di+1] = bgra[si+1] // G
			pix[di+2] = bgra[si]   // B
			pix[di+3] = 255        // A
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: dockSnapJPEGQuality}); err != nil {
		return ""
	}
	return "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(buf.Bytes())
}

// CaptureWindowThumbDataURL 抓取单个窗口当前画面并返回宽度不超过 maxW 的 JPEG Data URL。
// 优先使用 PrintWindow(PW_RENDERFULLCONTENT) 读取离屏合成画面，全黑或失败时回退桌面 BitBlt。
func CaptureWindowThumbDataURL(hwnd uintptr, maxW int) string {
	if hwnd == 0 {
		return ""
	}
	if ok, _, _ := procIsWindow.Call(hwnd); ok == 0 {
		return ""
	}
	if maxW <= 0 {
		maxW = dockSnapMaxWidth
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	px := enterPhysicalPixels()
	defer px.restore()

	wr, ok := getWindowRect(hwnd)
	if !ok {
		return ""
	}
	w := int(wr.Right - wr.Left)
	h := int(wr.Bottom - wr.Top)
	if w <= 20 || h <= 20 || w > 8192 || h > 8192 {
		return ""
	}

	hdc, _, _ := dockProcGetWindowDC.Call(hwnd)
	if hdc == 0 {
		return ""
	}
	defer dockProcReleaseDC.Call(hwnd, hdc)

	memDC, _, _ := dockProcCreateCompatDC.Call(hdc)
	if memDC == 0 {
		return ""
	}
	defer dockProcDeleteDC.Call(memDC)

	var bi dockSnapBitmapInfo
	bi.header.size = uint32(unsafe.Sizeof(bi.header))
	bi.header.width = int32(w)
	bi.header.height = -int32(h) // 自上而下
	bi.header.planes = 1
	bi.header.bitCount = 32

	var bits unsafe.Pointer
	dib, _, _ := dockProcCreateDIBSection.Call(hdc, uintptr(unsafe.Pointer(&bi)), 0, uintptr(unsafe.Pointer(&bits)), 0, 0)
	if dib == 0 || bits == nil {
		return ""
	}
	defer procDeleteObject.Call(dib)

	old, _, _ := procSelectObject.Call(memDC, dib)
	defer procSelectObject.Call(memDC, old)

	ret, _, _ := dockProcPrintWindow.Call(hwnd, memDC, dockSnapPwRenderFullContent)
	raw := unsafe.Slice((*byte)(bits), w*h*4)
	if ret == 0 || dockSnapAllZero(raw) {
		screenDC, _, _ := dockProcGetDC.Call(0)
		if screenDC == 0 {
			return ""
		}
		dockProcBitBlt.Call(
			memDC, 0, 0, uintptr(w), uintptr(h),
			screenDC, uintptr(uint32(wr.Left)), uintptr(uint32(wr.Top)),
			dockSnapSrcCopy,
		)
		dockProcReleaseDC.Call(0, screenDC)
	}

	copied := make([]byte, len(raw))
	copy(copied, raw)
	return dockEncodeBGRADownscaleJPEG(copied, w, h, maxW)
}

// CaptureWindowThumbs 并发抓取多个窗口的缩略图，并在 timeout 截止前返回已完成的映射。
func CaptureWindowThumbs(hwnds []uintptr, maxW int, timeout time.Duration) map[uintptr]string {
	result := make(map[uintptr]string)
	if len(hwnds) == 0 {
		return result
	}
	unique := make([]uintptr, 0, len(hwnds))
	seen := make(map[uintptr]bool, len(hwnds))
	for _, h := range hwnds {
		if h == 0 || seen[h] {
			continue
		}
		seen[h] = true
		unique = append(unique, h)
	}
	if len(unique) == 0 {
		return result
	}
	if maxW <= 0 {
		maxW = dockSnapMaxWidth
	}

	out := make(map[uintptr]string, len(unique))
	var mu sync.Mutex
	var wg sync.WaitGroup
	done := make(chan struct{})
	for _, h := range unique {
		wg.Add(1)
		go func(hwnd uintptr) {
			defer wg.Done()
			url := CaptureWindowThumbDataURL(hwnd, maxW)
			if url != "" {
				mu.Lock()
				out[hwnd] = url
				mu.Unlock()
			}
		}(h)
	}
	go func() {
		wg.Wait()
		close(done)
	}()

	if timeout > 0 {
		timer := time.NewTimer(timeout)
		defer timer.Stop()
		select {
		case <-done:
		case <-timer.C:
		}
	} else {
		<-done
	}

	mu.Lock()
	for h, url := range out {
		result[h] = url
	}
	mu.Unlock()
	return result
}
