// @summary 文件系统硬链接、Steam 国际服安装目录探测、系统 AppData 获取与镜像根目录计算
package win

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const csidlAppData = 0x001A

var (
	modShell32FS          = windows.NewLazySystemDLL("shell32.dll")
	procSHGetFolderPathFS = modShell32FS.NewProc("SHGetFolderPathW")
)

// RoamingAppDataDir 通过 SHGetFolderPathW(CSIDL_APPDATA) 获取与 Sky.exe 一致的真实 Roaming AppData 路径。
func RoamingAppDataDir() string {
	var buf [syscall.MAX_PATH]uint16
	if r1, _, _ := procSHGetFolderPathFS.Call(0, csidlAppData, 0, 0, uintptr(unsafe.Pointer(&buf[0]))); r1 == 0 {
		if dir := strings.TrimSpace(syscall.UTF16ToString(buf[:])); dir != "" {
			return dir
		}
	}
	if dir, err := os.UserConfigDir(); err == nil && dir != "" {
		return dir
	}
	return strings.TrimSpace(os.Getenv("APPDATA"))
}

// CreateHardLink 在同卷内创建 NTFS 硬链接。
func CreateHardLink(dst, src string) error {
	return os.Link(src, dst)
}

// ValidateGameDir 检查指定目录是否为有效的光遇国际服目录。
func ValidateGameDir(dir string) bool {
	if dir == "" {
		return false
	}
	if _, err := os.Stat(filepath.Join(dir, "Sky.exe")); err != nil {
		return false
	}
	if _, err := os.Stat(filepath.Join(dir, "steam_api64.dll")); err != nil {
		return false
	}
	return true
}

// DetectGlobalSkyDir 通过 Steam 注册表与 libraryfolders.vdf 动态探测国际服安装目录。
func DetectGlobalSkyDir() string {
	k, err := registry.OpenKey(registry.CURRENT_USER, `Software\Valve\Steam`, registry.QUERY_VALUE)
	if err != nil {
		return ""
	}
	defer k.Close()

	steamPath, _, err := k.GetStringValue("SteamPath")
	if err != nil || steamPath == "" {
		return ""
	}
	steamPath = filepath.Clean(strings.ReplaceAll(steamPath, "/", `\`))

	libs := []string{steamPath}
	vdfPath := filepath.Join(steamPath, "steamapps", "libraryfolders.vdf")
	if raw, err := os.ReadFile(vdfPath); err == nil {
		re := regexp.MustCompile(`"path"\s+"([^"]+)"`)
		for _, m := range re.FindAllStringSubmatch(string(raw), -1) {
			p := strings.ReplaceAll(m[1], `\\`, `\`)
			libs = append(libs, filepath.Clean(p))
		}
	}

	for _, lib := range libs {
		cand := filepath.Join(lib, "steamapps", "common", "Sky Children of the Light")
		if ValidateGameDir(cand) {
			return cand
		}
	}
	return ""
}

// DefaultMirrorRoot 在游戏同盘符根目录生成默认镜像根路径，确保 NTFS 硬链接同卷可用。
func DefaultMirrorRoot(gameDir string) string {
	vol := filepath.VolumeName(gameDir)
	if vol == "" {
		if wd, err := os.Getwd(); err == nil {
			vol = filepath.VolumeName(wd)
		}
	}
	if vol == "" {
		vol = "C:"
	}
	return filepath.Join(vol+`\`, "SkyLauncherMirrors")
}
