// @summary 检测本机 Steam 客户端运行与登录状态
package win

import "golang.org/x/sys/windows/registry"

// SteamStatus 描述当前本机 Steam 客户端运行与登录状态。
type SteamStatus struct {
	Running  bool   `json:"running"`
	LoggedIn bool   `json:"logged_in"`
	PID      uint32 `json:"pid,omitempty"`
}

// DetectSteamStatus 读取注册表 HKCU\Software\Valve\Steam\ActiveProcess 判断 Steam 是否运行与登录。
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
	return SteamStatus{
		Running:  true,
		LoggedIn: activeUser != 0,
		PID:      pid,
	}
}
