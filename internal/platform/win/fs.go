// @summary 文件系统硬链接、Steam 国际服安装目录探测与镜像根目录计算
package win

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"golang.org/x/sys/windows/registry"
)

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
