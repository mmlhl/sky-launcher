package win

import "runtime"

// IsWindows 返回当前运行环境是否为 Windows 平台。
func IsWindows() bool {
	return runtime.GOOS == "windows"
}
