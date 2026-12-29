// @summary OAuth 登录窗口的无边框深色自绘标题栏（纯 GDI 绘制图标、标题、最小化与关闭按钮，彻底消除浅色系统标题栏反白与文字黑底块）
package win

import (
	"sync"
	"syscall"
	"unsafe"
)

var (
	procDrawIconEx   = user32.NewProc("DrawIconEx")
	procMoveWindowW  = user32.NewProc("MoveWindow")
	oauthHostClsOnce sync.Once
)

const (
	wmPaintMsg       = 0x000F
	wmEraseBkgndMsg  = 0x0014
	wmMouseMoveMsg   = 0x0200
	wmLButtonUpMsg   = 0x0202
	wmMouseLeaveMsg  = 0x02A3
	wsChildStyle     = 0x40000000
	htClientCode     = 1
	htCaptionCode    = 2
	diNormalFlag     = 0x0003
	tmeLeaveFlag     = 0x00000002
	dtSingleLineFlag = 0x0020
	dtVCenterFlag    = 0x0004
	dtEndEllipsisFlg = 0x8000
	dtNoPrefixFlag   = 0x0800
	oauthBtnNone     = 0
	oauthBtnMin      = 1
	oauthBtnClose    = 2
)

type oauthPaintStruct struct {
	hdc        uintptr
	fErase     int32
	rcPaint    rect
	fRestore   int32
	fIncUpdate int32
	rgbResv    [32]byte
}

type oauthTrackMouseEvent struct {
	cbSize      uint32
	dwFlags     uint32
	hwndTrack   uintptr
	dwHoverTime uint32
}

func oauthWindowDPI(hwnd uintptr) int32 {
	if hwnd != 0 {
		if d, _, _ := procGetDpiForWin.Call(hwnd); d >= 96 {
			return int32(d)
		}
	}
	return 96
}

func oauthScalePx(px, dpi int32) int32 {
	v := (px*dpi + 48) / 96
	if v < 1 {
		return 1
	}
	return v
}

func oauthTitleBarHeight(hwnd uintptr) int32 {
	return oauthScalePx(36, oauthWindowDPI(hwnd))
}

func oauthButtonWidth(hwnd uintptr) int32 {
	return oauthScalePx(46, oauthWindowDPI(hwnd))
}

func registerOAuthHostClass() (*uint16, uintptr) {
	className, _ := syscall.UTF16PtrFromString("SkyLauncherOAuthWebHost")
	hInst, _, _ := procGetModuleHandleW.Call(0)
	oauthHostClsOnce.Do(func() {
		cursor, _, _ := procLoadCursorW.Call(0, idcArrow)
		bgBrush, _, _ := procCreateSolidBr.Call(0x00121010) // #101012
		wc := wndClassExW{
			cbSize:        uint32(unsafe.Sizeof(wndClassExW{})),
			lpfnWndProc:   syscall.NewCallback(oauthHostWndProc),
			hInstance:     hInst,
			hCursor:       cursor,
			hbrBackground: bgBrush,
			lpszClassName: className,
		}
		_, _, _ = procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))
	})
	return className, hInst
}

func oauthHostWndProc(hwnd, msg, wParam, lParam uintptr) uintptr {
	r, _, _ := procDefWindowProcW.Call(hwnd, msg, wParam, lParam)
	return r
}

func createOAuthWebHost(parent uintptr) uintptr {
	cls, hInst := registerOAuthHostClass()
	var cr rect
	_, _, _ = procGetClientRectWin.Call(parent, uintptr(unsafe.Pointer(&cr)))
	th := oauthTitleBarHeight(parent)
	w := cr.Right - 2
	h := cr.Bottom - th - 1
	if w < 1 {
		w = 1
	}
	if h < 1 {
		h = 1
	}
	child, _, _ := procCreateWindowExW.Call(
		0,
		uintptr(unsafe.Pointer(cls)),
		0,
		wsChildStyle|wsVisible|wsClipChildren,
		1, uintptr(th), uintptr(w), uintptr(h),
		parent, 0, hInst, 0,
	)
	return child
}

func layoutOAuthWebHost(st *oauthWinState) {
	if st == nil || st.hwnd == 0 || st.webHost == 0 {
		return
	}
	var cr rect
	if ret, _, _ := procGetClientRectWin.Call(st.hwnd, uintptr(unsafe.Pointer(&cr))); ret == 0 {
		return
	}
	th := oauthTitleBarHeight(st.hwnd)
	w := cr.Right - 2
	h := cr.Bottom - th - 1
	if w < 1 {
		w = 1
	}
	if h < 1 {
		h = 1
	}
	_, _, _ = procMoveWindowW.Call(st.webHost, 1, uintptr(th), uintptr(w), uintptr(h), 1)
	if st.chromium != nil {
		st.chromium.Resize()
	}
}

func setOAuthFrameTitle(st *oauthWinState, title string) {
	if st == nil || st.hwnd == 0 {
		return
	}
	st.titleMu.Lock()
	st.title = title
	st.titleMu.Unlock()
	// 仅重绘自绘顶栏区域，不调 SetWindowTextW 触发系统非客户区反白绘制
	var cr rect
	if ret, _, _ := procGetClientRectWin.Call(st.hwnd, uintptr(unsafe.Pointer(&cr))); ret != 0 {
		bar := rect{Left: 0, Top: 0, Right: cr.Right, Bottom: oauthTitleBarHeight(st.hwnd)}
		_, _, _ = procInvalidate.Call(st.hwnd, uintptr(unsafe.Pointer(&bar)), 0)
	}
}

func oauthHitButton(hwnd uintptr, x, y int32) int {
	var cr rect
	if ret, _, _ := procGetClientRectWin.Call(hwnd, uintptr(unsafe.Pointer(&cr))); ret == 0 {
		return oauthBtnNone
	}
	th := oauthTitleBarHeight(hwnd)
	if y < 0 || y >= th {
		return oauthBtnNone
	}
	bw := oauthButtonWidth(hwnd)
	if x >= cr.Right-bw && x < cr.Right {
		return oauthBtnClose
	}
	if x >= cr.Right-2*bw && x < cr.Right-bw {
		return oauthBtnMin
	}
	return oauthBtnNone
}

func oauthNcHitTest(hwnd, lParam uintptr) uintptr {
	pt := point{X: int32(int16(lParam & 0xFFFF)), Y: int32(int16((lParam >> 16) & 0xFFFF))}
	_, _, _ = procScreenToClient.Call(hwnd, uintptr(unsafe.Pointer(&pt)))
	var cr rect
	if ret, _, _ := procGetClientRectWin.Call(hwnd, uintptr(unsafe.Pointer(&cr))); ret == 0 {
		return htClientCode
	}
	b := oauthScalePx(6, oauthWindowDPI(hwnd))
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
	th := oauthTitleBarHeight(hwnd)
	if pt.Y >= 0 && pt.Y < th {
		if oauthHitButton(hwnd, pt.X, pt.Y) != oauthBtnNone {
			return htClientCode
		}
		return htCaptionCode
	}
	return htClientCode
}

func paintOAuthFrame(st *oauthWinState) {
	if st == nil || st.hwnd == 0 {
		return
	}
	var ps oauthPaintStruct
	hdc, _, _ := procBeginPaint.Call(st.hwnd, uintptr(unsafe.Pointer(&ps)))
	if hdc == 0 {
		return
	}
	defer procEndPaint.Call(st.hwnd, uintptr(unsafe.Pointer(&ps)))

	var cr rect
	_, _, _ = procGetClientRectWin.Call(st.hwnd, uintptr(unsafe.Pointer(&cr)))
	dpi := oauthWindowDPI(st.hwnd)
	th := oauthTitleBarHeight(st.hwnd)
	bw := oauthButtonWidth(st.hwnd)

	// 整体深色底与外框描边
	bgBr, _, _ := procCreateSolidBr.Call(0x000D0B0B) // #0b0b0d
	borderBr, _, _ := procCreateSolidBr.Call(0x002C2626)
	lineBr, _, _ := procCreateSolidBr.Call(0x00221F1F)
	hoverBr, _, _ := procCreateSolidBr.Call(0x00221F1F)
	closeHotBr, _, _ := procCreateSolidBr.Call(0x002B39C0) // #c0392b
	defer procDeleteObject.Call(bgBr)
	defer procDeleteObject.Call(borderBr)
	defer procDeleteObject.Call(lineBr)
	defer procDeleteObject.Call(hoverBr)
	defer procDeleteObject.Call(closeHotBr)

	_, _, _ = procFillRect.Call(hdc, uintptr(unsafe.Pointer(&cr)), bgBr)
	_, _, _ = procFrameRect.Call(hdc, uintptr(unsafe.Pointer(&cr)), borderBr)

	// 顶栏底部分隔线
	sepRect := rect{Left: 1, Top: th - 1, Right: cr.Right - 1, Bottom: th}
	_, _, _ = procFillRect.Call(hdc, uintptr(unsafe.Pointer(&sepRect)), lineBr)

	// 左侧应用图标
	iconSz := oauthScalePx(16, dpi)
	textLeft := oauthScalePx(12, dpi)
	_, smallIcon := loadEmbeddedAppIcons()
	if smallIcon != 0 {
		iy := (th - iconSz) / 2
		_, _, _ = procDrawIconEx.Call(hdc, uintptr(textLeft), uintptr(iy), smallIcon, uintptr(iconSz), uintptr(iconSz), 0, 0, diNormalFlag)
		textLeft += iconSz + oauthScalePx(8, dpi)
	}

	// 标题文字（柔和灰白，与主控台 TitleBar 一致）
	st.titleMu.Lock()
	title := st.title
	st.titleMu.Unlock()
	if title != "" {
		fontH := -oauthScalePx(13, dpi)
		face, _ := syscall.UTF16PtrFromString("Segoe UI")
		hFont, _, _ := procCreateFontW.Call(
			uintptr(fontH), 0, 0, 0, 400, 0, 0, 0,
			1, 0, 0, 5, 0, uintptr(unsafe.Pointer(face)),
		)
		oldFont, _, _ := procSelectObject.Call(hdc, hFont)
		_, _, _ = procSetBkMode.Call(hdc, 1) // TRANSPARENT
		_, _, _ = procSetTextColor.Call(hdc, 0x009CA2A5) // #a5a29c
		tr := rect{
			Left:   textLeft,
			Top:    0,
			Right:  cr.Right - 2*bw - oauthScalePx(8, dpi),
			Bottom: th - 1,
		}
		if tr.Right > tr.Left {
			u16 := syscall.StringToUTF16(title)
			_, _, _ = procDrawTextW.Call(
				hdc,
				uintptr(unsafe.Pointer(&u16[0])),
				uintptr(len(u16)-1),
				uintptr(unsafe.Pointer(&tr)),
				dtSingleLineFlag|dtVCenterFlag|dtEndEllipsisFlg|dtNoPrefixFlag,
			)
		}
		_, _, _ = procSelectObject.Call(hdc, oldFont)
		_, _, _ = procDeleteObject.Call(hFont)
	}

	// 最小化按钮（-）
	minRect := rect{Left: cr.Right - 2*bw, Top: 1, Right: cr.Right - bw, Bottom: th - 1}
	if st.hoverBtn == oauthBtnMin {
		_, _, _ = procFillRect.Call(hdc, uintptr(unsafe.Pointer(&minRect)), hoverBr)
	}
	minColor := uintptr(0x009CA2A5)
	if st.hoverBtn == oauthBtnMin {
		minColor = 0x00EFF2F4
	}
	minPen, _, _ := procCreatePen.Call(0, uintptr(oauthScalePx(1, dpi)), minColor)
	oldPen, _, _ := procSelectObject.Call(hdc, minPen)
	mcx := (minRect.Left + minRect.Right) / 2
	mcy := (minRect.Top + minRect.Bottom) / 2
	half := oauthScalePx(5, dpi)
	_, _, _ = procMoveToEx.Call(hdc, uintptr(mcx-half), uintptr(mcy), 0)
	_, _, _ = procLineTo.Call(hdc, uintptr(mcx+half+1), uintptr(mcy))
	_, _, _ = procSelectObject.Call(hdc, oldPen)
	_, _, _ = procDeleteObject.Call(minPen)

	// 关闭按钮（×）
	closeRect := rect{Left: cr.Right - bw, Top: 1, Right: cr.Right - 1, Bottom: th - 1}
	if st.hoverBtn == oauthBtnClose {
		_, _, _ = procFillRect.Call(hdc, uintptr(unsafe.Pointer(&closeRect)), closeHotBr)
	}
	closeColor := uintptr(0x009CA2A5)
	if st.hoverBtn == oauthBtnClose {
		closeColor = 0x00FFFFFF
	}
	closePen, _, _ := procCreatePen.Call(0, uintptr(oauthScalePx(1, dpi)), closeColor)
	oldPen2, _, _ := procSelectObject.Call(hdc, closePen)
	ccx := (closeRect.Left + closeRect.Right) / 2
	ccy := (closeRect.Top + closeRect.Bottom) / 2
	chalf := oauthScalePx(5, dpi)
	_, _, _ = procMoveToEx.Call(hdc, uintptr(ccx-chalf), uintptr(ccy-chalf), 0)
	_, _, _ = procLineTo.Call(hdc, uintptr(ccx+chalf+1), uintptr(ccy+chalf+1))
	_, _, _ = procMoveToEx.Call(hdc, uintptr(ccx+chalf), uintptr(ccy-chalf), 0)
	_, _, _ = procLineTo.Call(hdc, uintptr(ccx-chalf-1), uintptr(ccy+chalf+1))
	_, _, _ = procSelectObject.Call(hdc, oldPen2)
	_, _, _ = procDeleteObject.Call(closePen)
}
