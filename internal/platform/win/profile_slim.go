// @summary WebView2 轻量级 Profile 裁剪、Cookie 校验与安全原子替换
package win

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// ebWebViewSlimDirs 定义 EBWebView 根目录下可安全删除的非认证缓存与组件目录。
var ebWebViewSlimDirs = []string{
	"GraphiteDawnCache",
	"GrShaderCache",
	"ShaderCache",
	"Crashpad",
	"BrowserMetrics",
	"component_crx_cache",
	"extensions_crx_cache",
	"SmartScreen",
	"OptimizationHints",
	"Subresource Filter",
	"Safe Browsing",
	"PKIMetadata",
	"CertificateRevocation",
	"MEIPreload",
	"OriginTrials",
	"ZxcvbnData",
	"hyphen-data",
	"Speech Recognition",
	"WidevineCdm",
	"WasmTtsEngine",
	"AutofillStates",
	"TrustTokenKeyCommitments",
	"OnDeviceHeadSuggestModel",
	"FirstPartySetsPreloaded",
	"PrivacySandboxAttestationsPreloaded",
	"ThirdPartyModuleList64",
	"TpcdMetadata",
	"AmountExtractionHeuristicRegexes",
	"AutoLaunchProtocolsComponent",
	"ClientSidePhishing",
	"Crowd Deny",
	"DesktopSharingHub",
	"FileTypePolicies",
	"Floc",
	"InterventionPolicyDatabase",
	"MediaFoundationWidevineCdm",
	"MobileIdentity",
	"NotificationResources",
	"RecoveryImproved",
	"SafetyTips",
	"SSLErrorAssistant",
	"Webstore Downloads",
}

// ebWebViewDefaultSlimEntries 定义 EBWebView\Default 下可安全删除的缓存、存储与历史条目。
var ebWebViewDefaultSlimEntries = []string{
	"Cache",
	"Code Cache",
	"GPUCache",
	"DawnGraphiteCache",
	"DawnWebGPUCache",
	"Service Worker",
	"WebStorage",
	"Blob Storage",
	"blob_storage",
	"Shared Dictionary",
	"File System",
	"VideoDecodeStats",
	"Site Characteristics Database",
	"OptimizationGuidePredictionModels",
	"BudgetDatabase",
	"GCM Store",
	"Sync Data",
	"History",
	"History-journal",
	"Visited Links",
	"Top Sites",
	"Favicons",
	"Favicons-journal",
	"Web Data",
	"Web Data-journal",
	filepath.Join("Network", "Network Persistent State"),
}

// HasSavedCookies 检查指定 WebView2 Profile 目录是否已保存非空 Cookies 文件。
func HasSavedCookies(profileDir string) bool {
	if strings.TrimSpace(profileDir) == "" {
		return false
	}
	candidates := []string{
		filepath.Join(profileDir, "EBWebView", "Default", "Network", "Cookies"),
		filepath.Join(profileDir, "EBWebView", "Default", "Cookies"),
	}
	for _, p := range candidates {
		info, err := os.Stat(p)
		if err == nil && info.Mode().IsRegular() && info.Size() > 0 {
			return true
		}
	}
	return false
}

// SlimWebViewProfile 清理 WebView2 非认证缓存与组件目录，严格保留登录态文件并返回释放字节数。
func SlimWebViewProfile(profileDir string) int64 {
	if strings.TrimSpace(profileDir) == "" {
		return 0
	}
	ebDir := filepath.Join(profileDir, "EBWebView")
	if _, err := os.Stat(ebDir); err != nil {
		return 0
	}

	var freed int64
	for _, name := range ebWebViewSlimDirs {
		freed += removeBestEffort(filepath.Join(ebDir, name))
	}

	defDir := filepath.Join(ebDir, "Default")
	if _, err := os.Stat(defDir); err == nil {
		for _, name := range ebWebViewDefaultSlimEntries {
			freed += removeBestEffort(filepath.Join(defDir, name))
		}
	}
	return freed
}

// MoveOrReplaceProfileDir 原子迁移或替换 WebView2 Profile 目录，并在文件占用时自动重试或降级复制核心认证数据。
func MoveOrReplaceProfileDir(srcDir, dstDir string) error {
	if strings.TrimSpace(srcDir) == "" || strings.TrimSpace(dstDir) == "" {
		return errors.New("srcDir 与 dstDir 不能为空")
	}

	srcClean := filepath.Clean(srcDir)
	dstClean := filepath.Clean(dstDir)
	if isSameProfilePath(srcClean, dstClean) {
		return nil
	}

	srcInfo, err := os.Stat(srcClean)
	if err != nil {
		return fmt.Errorf("读取源 Profile 目录失败: %w", err)
	}
	if !srcInfo.IsDir() {
		return fmt.Errorf("源路径不是目录: %s", srcClean)
	}

	// 迁移前先裁剪体积，降低 msedgewebview2 残留文件锁冲突概率。
	_ = SlimWebViewProfile(srcClean)

	if err := os.MkdirAll(filepath.Dir(dstClean), 0o755); err != nil {
		return fmt.Errorf("创建目标父目录失败: %w", err)
	}

	const maxAttempts = 15
	const retryInterval = 200 * time.Millisecond

	bakDir := dstClean + ".bak"
	var lastErr error

	for attempt := 0; attempt < maxAttempts; attempt++ {
		if attempt > 0 {
			time.Sleep(retryInterval)
		}

		movedToBak := false
		if _, err := os.Stat(dstClean); err == nil {
			_ = os.RemoveAll(bakDir)
			if err := os.Rename(dstClean, bakDir); err != nil {
				lastErr = err
				continue
			}
			movedToBak = true
		}

		if err := os.Rename(srcClean, dstClean); err == nil {
			if movedToBak {
				_ = os.RemoveAll(bakDir)
			}
			return nil
		} else {
			lastErr = err
			if movedToBak {
				// 重命名失败时恢复原目录，避免目标状态丢失。
				_ = os.Rename(bakDir, dstClean)
			}
		}
	}

	// 所有重命名均失败（如非关键文件仍被锁或跨盘符），降级仅复制核心认证文件与目录。
	srcHadCookies := HasSavedCookies(srcClean)
	copiedCount, copyErr := copyEssentialAuthData(srcClean, dstClean)
	if HasSavedCookies(dstClean) || (!srcHadCookies && copyErr == nil && copiedCount > 0) {
		_ = os.RemoveAll(srcClean)
		return nil
	}
	if copyErr != nil {
		return fmt.Errorf("重命名与降级复制 Profile 均失败 (rename=%v): %w", lastErr, copyErr)
	}
	return fmt.Errorf("重命名 Profile 失败且降级复制未保留有效登录态 (rename=%v)", lastErr)
}

func isSameProfilePath(a, b string) bool {
	absA, errA := filepath.Abs(a)
	absB, errB := filepath.Abs(b)
	if errA == nil && errB == nil {
		return strings.EqualFold(absA, absB)
	}
	return strings.EqualFold(filepath.Clean(a), filepath.Clean(b))
}

func removeBestEffort(target string) int64 {
	info, err := os.Lstat(target)
	if err != nil {
		return 0
	}
	// 不跟随符号链接或目录联接点，防止误删外部路径。
	if info.Mode()&os.ModeSymlink != 0 {
		_ = os.Remove(target)
		return 0
	}
	if !info.IsDir() {
		size := info.Size()
		if err := os.Remove(target); err == nil {
			return size
		}
		return 0
	}

	entries, err := os.ReadDir(target)
	if err != nil {
		return 0
	}
	var freed int64
	for _, entry := range entries {
		freed += removeBestEffort(filepath.Join(target, entry.Name()))
	}
	_ = os.Remove(target)
	return freed
}

func copyEssentialAuthData(srcDir, dstDir string) (int, error) {
	if err := os.MkdirAll(dstDir, 0o755); err != nil {
		return 0, err
	}

	type essentialItem struct {
		rel   string
		isDir bool
	}
	items := []essentialItem{
		{rel: filepath.Join("EBWebView", "Local State"), isDir: false},
		{rel: filepath.Join("EBWebView", "Default", "Preferences"), isDir: false},
		{rel: filepath.Join("EBWebView", "Default", "Network"), isDir: true},
		{rel: filepath.Join("EBWebView", "Default", "Local Storage"), isDir: true},
		{rel: filepath.Join("EBWebView", "Default", "IndexedDB"), isDir: true},
	}

	copied := 0
	var firstErr error
	for _, item := range items {
		srcPath := filepath.Join(srcDir, item.rel)
		dstPath := filepath.Join(dstDir, item.rel)

		info, err := os.Stat(srcPath)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			if firstErr == nil {
				firstErr = err
			}
			continue
		}

		if item.isDir {
			if !info.IsDir() {
				continue
			}
			// 先尽量清理旧目录残留，确保新的认证数据完整覆盖旧状态。
			_ = os.RemoveAll(dstPath)
			if err := copyDirContents(srcPath, dstPath); err != nil {
				if firstErr == nil {
					firstErr = err
				}
				continue
			}
			copied++
		} else {
			if !info.Mode().IsRegular() {
				continue
			}
			if err := copyFileOverwrite(srcPath, dstPath, info.Mode().Perm()); err != nil {
				if firstErr == nil {
					firstErr = err
				}
				continue
			}
			copied++
		}
	}
	return copied, firstErr
}

func copyDirContents(srcDir, dstDir string) error {
	if err := os.MkdirAll(dstDir, 0o755); err != nil {
		return err
	}
	entries, err := os.ReadDir(srcDir)
	if err != nil {
		return err
	}
	var firstErr error
	for _, entry := range entries {
		srcChild := filepath.Join(srcDir, entry.Name())
		dstChild := filepath.Join(dstDir, entry.Name())
		info, err := os.Lstat(srcChild)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		if info.Mode()&os.ModeSymlink != 0 {
			continue
		}
		if info.IsDir() {
			if err := copyDirContents(srcChild, dstChild); err != nil && firstErr == nil {
				firstErr = err
			}
			continue
		}
		if info.Mode().IsRegular() {
			if err := copyFileOverwrite(srcChild, dstChild, info.Mode().Perm()); err != nil && firstErr == nil {
				firstErr = err
			}
		}
	}
	return firstErr
}

func copyFileOverwrite(srcPath, dstPath string, perm os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(dstPath), 0o755); err != nil {
		return err
	}
	if perm == 0 {
		perm = 0o644
	}

	in, err := os.Open(srcPath)
	if err != nil {
		return err
	}
	defer in.Close()

	out, err := os.OpenFile(dstPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, perm)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(out, in)
	closeErr := out.Close()
	if copyErr != nil {
		return copyErr
	}
	return closeErr
}
