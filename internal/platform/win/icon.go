// @summary 从当前可执行文件内嵌资源加载应用图标并设置到 Win32 窗口标题栏与任务栏
package win

import (
	"sync"
	"unsafe"
)

const (
	wmSetIcon = 0x0080
	iconSmall = 0
	iconBig   = 1
)

var (
	appIconOnce  sync.Once
	appIconBig   uintptr
	appIconSmall uintptr
)

func loadEmbeddedAppIcons() (big, small uintptr) {
	appIconOnce.Do(func() {
		buf := make([]uint16, 1024)
		if n, _, _ := procGetModuleFileNameW.Call(0, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf))); n > 0 && n < uintptr(len(buf)) {
			var hBig, hSmall uintptr
			c, _, _ := procExtractIconExW.Call(
				uintptr(unsafe.Pointer(&buf[0])),
				0,
				uintptr(unsafe.Pointer(&hBig)),
				uintptr(unsafe.Pointer(&hSmall)),
				1,
			)
			if c > 0 {
				appIconBig = hBig
				appIconSmall = hSmall
			}
		}
	})
	return appIconBig, appIconSmall
}

// ApplyAppIcon 将当前 exe 内嵌图标同时应用到窗口的小图标（标题栏）与大图标（任务栏/Alt+Tab）。
func ApplyAppIcon(hwnd uintptr) {
	if hwnd == 0 {
		return
	}
	big, small := loadEmbeddedAppIcons()
	if small != 0 {
		_, _, _ = procSendMessageW.Call(hwnd, wmSetIcon, iconSmall, small)
	}
	if big != 0 {
		_, _, _ = procSendMessageW.Call(hwnd, wmSetIcon, iconBig, big)
	}
}
