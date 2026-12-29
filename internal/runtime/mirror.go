// @summary 同卷硬链接游戏镜像制备与脱 Steam DLL 替换
package runtime

import (
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"sky-launcher/internal/platform/win"
)

// PrepareMirror 创建或复用隔离镜像目录，清理旧 Sky.log，并写入脱 Steam 或原版 steam_api64.dll。
func PrepareMirror(gameDir, mirrorDir, stubCacheDir string, steamFree bool, steamLang string) (string, error) {
	if !win.ValidateGameDir(gameDir) {
		return "", fmt.Errorf("无效的光遇国际服目录: %s", gameDir)
	}
	appDataDir := filepath.Join(mirrorDir, "appdata", "ThatGameCompany", "com.tgc.sky.win")
	if err := os.MkdirAll(appDataDir, 0o755); err != nil {
		return "", err
	}
	logPath := filepath.Join(mirrorDir, "Sky.log")
	_ = os.Remove(logPath)

	if _, err := os.Stat(filepath.Join(mirrorDir, "Sky.exe")); err != nil {
		if err := linkTree(gameDir, mirrorDir, false); err != nil {
			return "", fmt.Errorf("创建硬链接镜像失败（请确保镜像目录与游戏同盘符）: %w", err)
		}
	} else {
		// 复用未清理的镜像时，补充同步游戏根目录新增的 DLL 与外置插件目录（跳过庞大的 data/）
		if err := linkTree(gameDir, mirrorDir, true); err != nil {
			return "", fmt.Errorf("同步镜像附加文件失败: %w", err)
		}
	}

	origSteam := filepath.Join(gameDir, "steam_api64.dll")
	dstSteam := filepath.Join(mirrorDir, "steam_api64.dll")
	_ = os.Remove(dstSteam)
	if steamFree {
		stubPath, err := EnsureCachedStub(origSteam, stubCacheDir, steamLang)
		if err != nil {
			return "", fmt.Errorf("生成脱 Steam 补丁失败: %w", err)
		}
		if err := copyFile(stubPath, dstSteam); err != nil {
			return "", err
		}
	} else {
		if err := copyFile(origSteam, dstSteam); err != nil {
			return "", err
		}
	}
	return logPath, nil
}

// CleanMirrorBinaries 清理镜像目录中的游戏硬链接与日志，保留 appdata/ 账号独立配置。
func CleanMirrorBinaries(mirrorDir string) error {
	entries, err := os.ReadDir(mirrorDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	for _, entry := range entries {
		if strings.EqualFold(entry.Name(), "appdata") {
			continue
		}
		if err := os.RemoveAll(filepath.Join(mirrorDir, entry.Name())); err != nil {
			return err
		}
	}
	return nil
}

func linkTree(srcRoot, dstRoot string, skipDataDir bool) error {
	if err := os.MkdirAll(dstRoot, 0o755); err != nil {
		return err
	}
	entries, err := os.ReadDir(srcRoot)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		name := entry.Name()
		if strings.EqualFold(name, "steam_api64.dll") || strings.EqualFold(name, "Sky.log") {
			continue
		}
		if skipDataDir && entry.IsDir() && strings.EqualFold(name, "data") {
			continue
		}
		src := filepath.Join(srcRoot, name)
		dst := filepath.Join(dstRoot, name)
		if entry.IsDir() {
			err := filepath.WalkDir(src, func(p string, d fs.DirEntry, walkErr error) error {
				if walkErr != nil {
					return walkErr
				}
				rel, _ := filepath.Rel(srcRoot, p)
				target := filepath.Join(dstRoot, rel)
				if d.IsDir() {
					return os.MkdirAll(target, 0o755)
				}
				if _, stErr := os.Stat(target); stErr == nil {
					return nil
				}
				return win.CreateHardLink(target, p)
			})
			if err != nil {
				return err
			}
			continue
		}
		if _, stErr := os.Stat(dst); stErr == nil {
			continue
		}
		if err := win.CreateHardLink(dst, src); err != nil {
			if copyErr := copyFile(src, dst); copyErr != nil {
				return err
			}
		}
	}
	return nil
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	defer out.Close()
	_, err = io.Copy(out, in)
	return err
}
