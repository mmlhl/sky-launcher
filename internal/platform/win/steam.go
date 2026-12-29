// @summary 检测本机 Steam 客户端运行/登录状态、当前 SteamID64、Steam 语言与系统 UI 语言
package win

import (
	"strconv"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows/registry"
)

const steamID64Base uint64 = 0x0110000100000000

var procGetUserDefaultLocaleName = kernel32.NewProc("GetUserDefaultLocaleName")

// SteamStatus 描述当前本机 Steam 客户端运行与登录状态。
type SteamStatus struct {
	Running   bool   `json:"running"`
	LoggedIn  bool   `json:"logged_in"`
	PID       uint32 `json:"pid,omitempty"`
	SteamID64 string `json:"steam_id,omitempty"`
}

// DetectSteamStatus 读取注册表 HKCU\Software\Valve\Steam\ActiveProcess 判断 Steam 是否运行、登录及当前账号 SteamID64。
func DetectSteamStatus() SteamStatus {
	k, err := registry.OpenKey(registry.CURRENT_USER, `Software\Valve\Steam\ActiveProcess`, registry.QUERY_VALUE)
	if err != nil {
		return SteamStatus{}
	}
	defer k.Close()

	pid64, _, err := k.GetIntegerValue("pid")
	if err != nil || pid64 == 0 {
		return SteamStatus{}
	}
	pid := uint32(pid64)
	if !IsProcessAlive(pid) {
		return SteamStatus{}
	}
	activeUser, _, _ := k.GetIntegerValue("ActiveUser")
	steamID64 := ""
	if activeUser > 0 {
		steamID64 = strconv.FormatUint(steamID64Base+activeUser, 10)
	}
	return SteamStatus{
		Running:   true,
		LoggedIn:  activeUser != 0,
		PID:       pid,
		SteamID64: steamID64,
	}
}

// DetectSteamLanguage 读取注册表 HKCU\Software\Valve\Steam\Language 获取 Steam 客户端语言（如 "schinese"）。
func DetectSteamLanguage() string {
	k, err := registry.OpenKey(registry.CURRENT_USER, `Software\Valve\Steam`, registry.QUERY_VALUE)
	if err != nil {
		return ""
	}
	defer k.Close()
	lang, _, err := k.GetStringValue("Language")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(lang)
}

// SystemUILocale 返回当前 Windows 用户的默认区域语言标签（如 "zh-CN"、"en-US"）。
func SystemUILocale() string {
	var buf [85]uint16 // LOCALE_NAME_MAX_LENGTH = 85
	r1, _, _ := procGetUserDefaultLocaleName.Call(uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	if r1 == 0 {
		return ""
	}
	return strings.TrimSpace(syscall.UTF16ToString(buf[:]))
}
