// @summary 小窗口模式下限、强制窗口化样式与绕过引擎最小尺寸限制的缩放
package win

// 小窗口模式通过 SetWindowPos 携带 SWP_NOSENDCHANGING 绕过窗口消息阶段的尺寸拦截，
// 使目标尺寸可以低于引擎默认的 1024×720 下限；硬下限仅用于防止配置异常导致窗口不可见。

const (
	swpNoMove         = 0x0002
	swpNoSendChanging = 0x0400 // SWP_NOSENDCHANGING
	swpNoOwnerZOrder  = 0x0200
	gwlStyle          = ^uintptr(15) // -16
	wsPopup           = 0x80000000
	wsCaption         = 0x00C00000
	wsThickFrame      = 0x00040000
	wsSysMenu         = 0x00080000
)

// 引擎最小窗口尺寸与小窗口模式下限（物理像素）。
const (
	EngineMinW         = 1024
	EngineMinH         = 720
	DefaultSmallFloorW = 320
	DefaultSmallFloorH = 180
	HardSmallFloorW    = 120
	HardSmallFloorH    = 68
)

// ForceWindowedStyle 将窗口强制恢复为带标题栏、可调整边框和系统菜单的普通窗口样式。
func ForceWindowedStyle(hwnd uintptr) {
	if hwnd == 0 {
		return
	}
	style, _, _ := procGetWindowLongPtr.Call(hwnd, gwlStyle)
	next := (style &^ wsPopup) | wsCaption | wsThickFrame | wsSysMenu
	_, _, _ = procSetWindowLongPtr.Call(hwnd, gwlStyle, next)
	_, _, _ = procSetWindowPos.Call(hwnd, 0, 0, 0, 0, 0,
		swpNoMove|swpNoSize|swpNoZOrder|swpNoActivate|swpFrameChanged)
}

// ForceFullscreenStyle 去掉标题栏与边框，切换为无边框弹窗样式（全屏叠放用）。
func ForceFullscreenStyle(hwnd uintptr) {
	if hwnd == 0 {
		return
	}
	style, _, _ := procGetWindowLongPtr.Call(hwnd, gwlStyle)
	next := (style &^ (wsCaption | wsThickFrame | wsSysMenu)) | wsPopup
	_, _, _ = procSetWindowLongPtr.Call(hwnd, gwlStyle, next)
	_, _, _ = procSetWindowPos.Call(hwnd, 0, 0, 0, 0, 0,
		swpNoMove|swpNoSize|swpNoZOrder|swpNoActivate|swpNoSendChanging|swpFrameChanged)
}

// ResizeSmallWindow 使用 SWP_NOSENDCHANGING 将窗口移动到目标位置并缩放到目标尺寸。
// 仅当目标尺寸小于引擎默认 1024×720 下限时启用 SWP_NOSENDCHANGING；正常尺寸走标准定位。
func ResizeSmallWindow(hwnd uintptr, x, y, w, h, minW, minH int) bool {
	if hwnd == 0 || w <= 0 || h <= 0 {
		return false
	}
	if minW > 0 && w < minW {
		w = minW
	}
	if minH > 0 && h < minH {
		h = minH
	}
	flags := uintptr(swpNoZOrder | swpNoActivate)
	if w < EngineMinW || h < EngineMinH {
		flags |= swpNoSendChanging
	}
	ret, _, _ := procSetWindowPos.Call(hwnd, 0,
		uintptr(int32(x)), uintptr(int32(y)), uintptr(int32(w)), uintptr(int32(h)),
		flags)
	return ret != 0
}
