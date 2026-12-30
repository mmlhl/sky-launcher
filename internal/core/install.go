// @summary 启动器运行方式状态机：固定目录托管、纯绿色原地运行、版本冲突确认与快捷方式一致性管理
package core

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"sky-launcher/internal/platform/win"
	"sky-launcher/internal/release"
)

// 运行方式与版本冲突处理策略常量。
const (
	InstallModeAuto     = ""         // 尚未选定（首次正式版从外部目录启动时询问一次）
	InstallModeManaged  = "managed"  // 固定目录托管运行：<DataDir>\bin\sky-launcher.exe
	InstallModePortable = "portable" // 纯绿色原地运行：在哪双击就在哪运行，不复制、不触发固定目录版本冲突

	ConflictActionAsk           = ""               // 每次弹窗询问
	ConflictActionLaunchManaged = "launch_managed" // 误点旧版时直接启动固定目录最新版
	ConflictActionAutoReplace   = "auto_replace"   // 打开正版新版时自动替换固定目录版本

	managedExeFileName = "sky-launcher.exe"
)

// InstallPrefs 记录用户选择的运行方式及固定目录版本冲突策略（持久化于 <DataDir>/install_prefs.json）。
type InstallPrefs struct {
	Mode        string `json:"mode,omitempty"`
	OlderAction string `json:"older_action,omitempty"`
	NewerAction string `json:"newer_action,omitempty"`
}

// InstallMeta 记录固定目录托管副本的版本与正版溯源元数据（持久化于 <DataDir>/bin/install.json）。
type InstallMeta struct {
	Version           string `json:"version"`
	Build             int    `json:"build"`
	BuildTime         string `json:"build_time"`
	SHA256            string `json:"sha256"`
	TrustedRepo       string `json:"trusted_repo,omitempty"`
	ProvenanceStatus  string `json:"provenance_status,omitempty"`
	ProvenanceSummary string `json:"provenance_summary,omitempty"`
	CommitSHA         string `json:"commit_sha,omitempty"`
	RunURL            string `json:"run_url,omitempty"`
	InstalledAt       string `json:"installed_at"`
	WasOfficialOrigin bool   `json:"was_official_origin"`
}

// InstallStatusView 返回给前端设置页与提示条的完整运行位置与快捷方式状态快照。
type InstallStatusView struct {
	InstallMode            string `json:"install_mode"`
	OlderAction            string `json:"older_action"`
	NewerAction            string `json:"newer_action"`
	CurrentExe             string `json:"current_exe"`
	ManagedPath            string `json:"managed_path"`
	IsManaged              bool   `json:"is_managed"`
	ManagedExists          bool   `json:"managed_exists"`
	ManagedVersion         string `json:"managed_version,omitempty"`
	ManagedBuild           int    `json:"managed_build,omitempty"`
	IsDevBuild             bool   `json:"is_dev_build"`
	InVolatileDir          bool   `json:"in_volatile_dir"`
	LauncherShortcutExists bool   `json:"launcher_shortcut_exists"`
	LauncherShortcutPath   string `json:"launcher_shortcut_path,omitempty"`
	LauncherShortcutTarget string `json:"launcher_shortcut_target,omitempty"`
	LauncherShortcutStale  bool   `json:"launcher_shortcut_stale"`
	ExpectedShortcutTarget string `json:"expected_shortcut_target"`
}

// InstallModeUpdateRequest 描述设置页修改运行方式、冲突策略、立即迁移或清理旧固定副本的请求。
type InstallModeUpdateRequest struct {
	Mode            *string `json:"mode,omitempty"`
	OlderAction     *string `json:"older_action,omitempty"`
	NewerAction     *string `json:"newer_action,omitempty"`
	ResetRemembered bool    `json:"reset_remembered,omitempty"`
	MigrateNow      bool    `json:"migrate_now,omitempty"`
	LaunchMigrated  bool    `json:"launch_migrated,omitempty"`
	UpdateShortcut  bool    `json:"update_shortcut,omitempty"`
	CleanManaged    bool    `json:"clean_managed,omitempty"`
}

var (
	installTaskDialogFn = win.ShowTaskDialogWithCheck
	installLaunchFn     = win.LaunchDetached
)

func managedBinDir(baseDir string) string {
	return filepath.Join(resolveInstallBaseDir(baseDir), "bin")
}

// ManagedExePath 返回固定目录托管可执行文件完整路径（<DataDir>\bin\sky-launcher.exe）。
func ManagedExePath(baseDir string) string {
	return filepath.Join(managedBinDir(baseDir), managedExeFileName)
}

func managedMetaPath(baseDir string) string {
	return filepath.Join(managedBinDir(baseDir), "install.json")
}

func managedBundlePath(baseDir string) string {
	return filepath.Join(managedBinDir(baseDir), managedExeFileName+".sigstore.json")
}

func installPrefsPath(baseDir string) string {
	return filepath.Join(resolveInstallBaseDir(baseDir), "install_prefs.json")
}

func resolveInstallBaseDir(baseDir string) string {
	if s := strings.TrimSpace(baseDir); s != "" {
		return s
	}
	return DefaultDataDir()
}

// ReadInstallPrefs 读取运行方式偏好；文件缺失或损坏时回退为空偏好（Auto）。
func ReadInstallPrefs(baseDir string) InstallPrefs {
	raw, err := os.ReadFile(installPrefsPath(baseDir))
	if err != nil {
		return InstallPrefs{}
	}
	var p InstallPrefs
	if err := json.Unmarshal(raw, &p); err != nil {
		return InstallPrefs{}
	}
	p.Mode = normalizeInstallMode(p.Mode)
	p.OlderAction = normalizeOlderAction(p.OlderAction)
	p.NewerAction = normalizeNewerAction(p.NewerAction)
	return p
}

// WriteInstallPrefs 原子写入运行方式偏好。
func WriteInstallPrefs(baseDir string, p InstallPrefs) error {
	dir := resolveInstallBaseDir(baseDir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	p.Mode = normalizeInstallMode(p.Mode)
	p.OlderAction = normalizeOlderAction(p.OlderAction)
	p.NewerAction = normalizeNewerAction(p.NewerAction)
	raw, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return err
	}
	return writeBytesAtomic(installPrefsPath(dir), raw, 0o600)
}

func normalizeInstallMode(mode string) string {
	switch strings.TrimSpace(mode) {
	case InstallModeManaged, InstallModePortable:
		return strings.TrimSpace(mode)
	default:
		return InstallModeAuto
	}
}

func normalizeOlderAction(act string) string {
	if strings.TrimSpace(act) == ConflictActionLaunchManaged {
		return ConflictActionLaunchManaged
	}
	return ConflictActionAsk
}

func normalizeNewerAction(act string) string {
	if strings.TrimSpace(act) == ConflictActionAutoReplace {
		return ConflictActionAutoReplace
	}
	return ConflictActionAsk
}

func readInstallMeta(baseDir string) (*InstallMeta, error) {
	raw, err := os.ReadFile(managedMetaPath(baseDir))
	if err != nil {
		return nil, err
	}
	var meta InstallMeta
	if err := json.Unmarshal(raw, &meta); err != nil {
		return nil, err
	}
	return &meta, nil
}

func writeInstallMeta(baseDir string, meta InstallMeta) error {
	if err := os.MkdirAll(managedBinDir(baseDir), 0o755); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		return err
	}
	return writeBytesAtomic(managedMetaPath(baseDir), raw, 0o644)
}

// SameFilePath 规范化并忽略大小写比较两个 Windows 文件路径是否指向同一文件。
func SameFilePath(a, b string) bool {
	na := normalizeFilePath(a)
	nb := normalizeFilePath(b)
	if na == "" || nb == "" {
		return false
	}
	return strings.EqualFold(na, nb)
}

func normalizeFilePath(p string) string {
	p = strings.TrimSpace(p)
	if p == "" {
		return ""
	}
	if resolved, err := filepath.EvalSymlinks(p); err == nil {
		p = resolved
	} else if abs, err := filepath.Abs(p); err == nil {
		p = abs
	}
	if abs, err := filepath.Abs(p); err == nil {
		p = abs
	}
	return filepath.Clean(p)
}

// IsVolatileLaunchDir 判断程序当前是否运行在易被清理或临时解压目录（如 Downloads、Temp、压缩包缓存目录）。
func IsVolatileLaunchDir(exePath string) bool {
	dir := strings.ToLower(filepath.Clean(filepath.Dir(strings.TrimSpace(exePath))))
	if dir == "" || dir == "." {
		return false
	}
	norm := strings.ReplaceAll(dir, "/", `\`)
	// 匹配系统临时目录、压缩包临时解压目录（WinRAR/7-Zip/Bandizip）及浏览器默认下载目录。
	if tmp := strings.ToLower(filepath.Clean(os.TempDir())); tmp != "" && strings.HasPrefix(norm, strings.ReplaceAll(tmp, "/", `\`)) {
		return true
	}
	volatileTokens := []string{
		`\appdata\local\temp`,
		`\windows\temp`,
		`\downloads`,
		`\rar$`,
		`\7zo`,
		`\bz_temp`,
		`\inetcache`,
	}
	for _, tok := range volatileTokens {
		if strings.Contains(norm, tok) {
			return true
		}
	}
	return false
}

func hasNoInstallArg(rawArgs []string) bool {
	for _, arg := range rawArgs {
		if arg == "--no-install" || arg == "-no-install" || strings.HasPrefix(arg, "--no-install=") {
			return true
		}
	}
	return false
}

func installGuardDisabled(rawArgs []string) bool {
	if os.Getenv("SKY_LAUNCHER_NO_INSTALL") == "1" || hasNoInstallArg(rawArgs) {
		return true
	}
	return IsDevBuild() && os.Getenv("SKY_LAUNCHER_FORCE_INSTALL") != "1"
}

// HasDifferentManagedVersion 检测外部启动的可执行文件是否与固定目录已有托管版本内容不同。
// 若返回 true，启动入口应先走 EnsureManagedInstall 的版本差异确认，而非被旧版单实例静默吞掉。
func HasDifferentManagedVersion(baseDir string, rawArgs []string) bool {
	if installGuardDisabled(rawArgs) {
		return false
	}
	if ReadInstallPrefs(baseDir).Mode == InstallModePortable {
		return false
	}
	curExe, err := os.Executable()
	if err != nil {
		return false
	}
	managed := ManagedExePath(baseDir)
	if SameFilePath(curExe, managed) || !isRegularFile(managed) {
		return false
	}
	curSHA, err1 := fileSHA256(curExe)
	managedSHA, err2 := fileSHA256(managed)
	if err1 != nil || err2 != nil {
		return false
	}
	return !strings.EqualFold(curSHA, managedSHA)
}

// EnsureManagedInstall 在主进程获取单实例锁之前执行：按用户偏好协调固定目录运行与原地运行。
// 返回 true 表示当前进程应立即退出（已拉起固定目录副本或用户主动取消）；返回 false 表示继续原地启动。
func EnsureManagedInstall(baseDir string, rawArgs []string, isShortcutLaunch bool) bool {
	if installGuardDisabled(rawArgs) {
		return false
	}
	curExe, err := os.Executable()
	if err != nil || strings.TrimSpace(curExe) == "" {
		return false
	}
	managed := ManagedExePath(baseDir)
	if SameFilePath(curExe, managed) {
		syncManagedInstallMeta(baseDir, curExe)
		return false
	}

	prefs := ReadInstallPrefs(baseDir)
	// 纯绿色原地运行模式：完全不触碰固定目录，也不因历史固定目录旧副本弹出版本冲突。
	if prefs.Mode == InstallModePortable {
		return false
	}

	curSHA, err := fileSHA256(curExe)
	if err != nil {
		return false
	}

	zh := preferInstallDialogZH(baseDir)

	// 场景 1：固定目录尚未安装副本。
	if !isRegularFile(managed) {
		if prefs.Mode == InstallModeAuto {
			// 快捷方式带参数启动时不打断直启流程。
			if isShortcutLaunch {
				return false
			}
			return promptFirstInstallChoice(baseDir, curExe, curSHA, managed, rawArgs, zh)
		}
		// 用户偏好已设为 managed 但固定目录副本被手工删除：静默恢复并拉起固定目录版。
		if err := copyFirstManagedExe(baseDir, curExe, curSHA, managed); err != nil {
			win.Logf("[install] 恢复固定目录副本失败: %v", err)
			return false
		}
		return launchManagedCopy(baseDir, managed, rawArgs, false)
	}

	// 场景 2：固定目录副本已存在且内容完全一致 → 直接唤醒或拉起固定目录版。
	managedSHA, err := fileSHA256(managed)
	if err == nil && strings.EqualFold(managedSHA, curSHA) {
		return launchManagedCopy(baseDir, managed, rawArgs, true)
	}

	// 场景 3：固定目录副本与当前外部 exe 不同 → 先按已记住策略处理，否则弹清晰版本对比确认窗。
	return handleManagedVersionConflict(baseDir, curExe, curSHA, managed, managedSHA, prefs, rawArgs, zh)
}

func promptFirstInstallChoice(baseDir, curExe, curSHA, managed string, rawArgs []string, zh bool) bool {
	_, shortcutExists, _ := launcherDesktopShortcutInfo()
	var opts win.TaskDialogOptions
	if zh {
		verifyText := "同时在桌面创建「Sky Launcher」快捷方式"
		if shortcutExists {
			verifyText = "同时更新桌面「Sky Launcher」快捷方式（当前已存在）"
		}
		opts = win.TaskDialogOptions{
			Title:               "Sky Launcher - 选择运行方式",
			MainIcon:            win.TaskIconInformation,
			Instruction:         "首次启动：希望将启动器放在固定目录运行，还是原地绿色运行？",
			Content:             "• 固定目录运行（推荐）：将程序复制到固定位置运行（账号与配置始终保存在数据目录），应用内更新后桌面快捷方式永不失效，可随时删除下载目录里的安装包。\n• 原地绿色运行：不复制程序，直接从当前位置启动；应用内更新时原地替换当前程序。\n\n此选择将被记住，后续可随时在「设置 -> 数据与诊断」中更改。",
			Footer:              "固定目录路径：" + managed,
			VerificationText:    verifyText,
			VerificationChecked: true,
			DefaultID:           201,
			UseCmdLinks:         true,
			AllowCancel:         true,
			Buttons: []win.TaskDialogButton{
				{ID: 201, Text: "放到固定目录运行并启动（推荐）\n复制程序到固定位置，升级与快捷方式长期稳定"},
				{ID: 202, Text: "保持当前位置原地绿色运行\n不复制文件，直接从当前文件夹启动"},
			},
		}
	} else {
		verifyText := "Also create a desktop shortcut for Sky Launcher"
		if shortcutExists {
			verifyText = "Also update the existing Sky Launcher desktop shortcut"
		}
		opts = win.TaskDialogOptions{
			Title:               "Sky Launcher - Choose Run Mode",
			MainIcon:            win.TaskIconInformation,
			Instruction:         "First launch: run from a fixed folder or stay portable in place?",
			Content:             "• Fixed Folder (Recommended): Copies the launcher executable to a fixed path so in-app updates never break desktop shortcuts and you can safely delete the downloaded file.\n• Portable In-Place: Runs directly from the current folder without copying; in-app updates replace this executable in place.\n\nYou can change this anytime in Settings -> Data & Diagnostics.",
			Footer:              "Fixed path: " + managed,
			VerificationText:    verifyText,
			VerificationChecked: true,
			DefaultID:           201,
			UseCmdLinks:         true,
			AllowCancel:         true,
			Buttons: []win.TaskDialogButton{
				{ID: 201, Text: "Install to Fixed Folder & Launch (Recommended)\nCopy executable to fixed path so shortcuts stay valid after updates"},
				{ID: 202, Text: "Stay Portable & Run In-Place\nDo not copy; run directly from the current folder"},
			},
		}
	}

	btnID, createShortcut, dlgErr := installTaskDialogFn(opts)
	if dlgErr != nil {
		win.Logf("[install] 首次运行方式弹窗失败: %v", dlgErr)
		return false
	}
	switch btnID {
	case 201:
		prefs := ReadInstallPrefs(baseDir)
		prefs.Mode = InstallModeManaged
		_ = WriteInstallPrefs(baseDir, prefs)
		if err := copyFirstManagedExe(baseDir, curExe, curSHA, managed); err != nil {
			win.Logf("[install] 复制到固定目录失败: %v", err)
			return false
		}
		if createShortcut {
			_, _ = createDesktopShortcutForExe("Sky Launcher.lnk", "", managed)
		}
		return launchManagedCopy(baseDir, managed, rawArgs, false)
	case 202:
		prefs := ReadInstallPrefs(baseDir)
		prefs.Mode = InstallModePortable
		_ = WriteInstallPrefs(baseDir, prefs)
		if createShortcut {
			_, _ = createDesktopShortcutForExe("Sky Launcher.lnk", "", curExe)
		}
		return false
	default:
		return true
	}
}

func handleManagedVersionConflict(baseDir, curExe, curSHA, managed, managedSHA string, prefs InstallPrefs, rawArgs []string, zh bool) bool {
	meta, metaErr := readInstallMeta(baseDir)
	instVer := ""
	instBuild := 0
	metaMatches := metaErr == nil && managedSHA != "" && strings.EqualFold(meta.SHA256, managedSHA)
	if metaMatches {
		instVer = meta.Version
		instBuild = meta.Build
	} else {
		instVer, instBuild, _ = probeExeVersion(managed)
	}

	curBuild := BuildNumber()
	installedProv, incomingProv, incomingBundle := verifyPairQuick(baseDir, managed, instBuild, curExe, curSHA, curBuild)
	installedOfficial := (metaMatches && meta.WasOfficialOrigin) || installedProv.Status == release.ProvenanceVerified
	warnUnverified := installedOfficial && release.ProvenanceEnabled() && incomingProv.Status != release.ProvenanceVerified
	isOlder := instBuild > 0 && curBuild > 0 && curBuild < instBuild
	isNewer := instBuild > 0 && curBuild > instBuild

	// 已记住策略快路径
	if isOlder && prefs.OlderAction == ConflictActionLaunchManaged {
		return launchManagedCopy(baseDir, managed, rawArgs, true)
	}
	if isNewer && prefs.NewerAction == ConflictActionAutoReplace && !warnUnverified {
		if err := replaceManagedExe(baseDir, curExe, curSHA, managed, incomingProv, incomingBundle); err != nil {
			win.Logf("[install] 自动替换固定目录新版失败: %v", err)
			return false
		}
		return launchManagedCopy(baseDir, managed, rawArgs, false)
	}

	curVerText := formatInstallVer(Version)
	instVerText := formatInstallVer(instVer)
	instBuildText := "?"
	if instBuild > 0 {
		instBuildText = fmt.Sprintf("%d", instBuild)
	}
	installedStatus := installedProv.Summary
	if installedStatus == "" {
		if installedOfficial {
			installedStatus = "Official build"
			if zh {
				installedStatus = "官方构建"
			}
		} else {
			installedStatus = "Unverified"
			if zh {
				installedStatus = "未校验"
			}
		}
	}

	defaultID := int32(102)
	if isNewer && !warnUnverified {
		defaultID = 101
	}
	mainIcon := win.TaskIconInformation
	if warnUnverified {
		mainIcon = win.TaskIconWarning
	}

	var opts win.TaskDialogOptions
	if zh {
		content := fmt.Sprintf("本次打开的程序：%s（构建 %d）｜%s\n固定目录已安装：%s（构建 %s）｜%s",
			curVerText, curBuild, incomingProv.Summary, instVerText, instBuildText, installedStatus)
		if warnUnverified {
			content += "\n\n⚠ 安全提示：固定目录当前为官方构建，而本次打开的程序未通过官方构建校验（可能为第三方修改版或离线状态）。确认信任后仍可选择替换。"
		}
		opts = win.TaskDialogOptions{
			Title:            "Sky Launcher - 检测到不同版本",
			MainIcon:         mainIcon,
			Instruction:      "当前打开的启动器与固定目录已安装版本不同",
			Content:          content,
			Footer:           "固定目录位置：" + managed,
			VerificationText: "记住此次选择，后续同类情况不再询问（可在设置中修改）",
			UseCmdLinks:      true,
			AllowCancel:      true,
			DefaultID:        defaultID,
			Buttons: []win.TaskDialogButton{
				{ID: 101, Text: "替换为本次打开的版本并启动\n覆盖固定目录程序，桌面快捷方式自动指向新版本"},
				{ID: 102, Text: "保留并启动固定目录已有版本\n不覆盖，直接启动固定目录中的程序"},
				{ID: 103, Text: "仅原地绿色运行本次程序（不改动固定目录）\n勾选下方「记住」将切换为纯绿色原地运行模式"},
			},
		}
	} else {
		content := fmt.Sprintf("Opened executable: %s (build %d) | %s\nInstalled in fixed folder: %s (build %s) | %s",
			curVerText, curBuild, incomingProv.Summary, instVerText, instBuildText, installedStatus)
		if warnUnverified {
			content += "\n\nWarning: The fixed-folder copy is an official build, while the opened file failed official provenance verification."
		}
		opts = win.TaskDialogOptions{
			Title:            "Sky Launcher - Different Version Detected",
			MainIcon:         mainIcon,
			Instruction:      "The opened executable differs from the fixed-folder installation",
			Content:          content,
			Footer:           "Fixed path: " + managed,
			VerificationText: "Remember this choice for similar launches (changeable in Settings)",
			UseCmdLinks:      true,
			AllowCancel:      true,
			DefaultID:        defaultID,
			Buttons: []win.TaskDialogButton{
				{ID: 101, Text: "Replace Fixed-Folder Copy & Launch\nOverwrite the fixed-folder executable so shortcuts point to the new version"},
				{ID: 102, Text: "Keep & Launch Fixed-Folder Version\nDo not overwrite; launch the existing fixed-folder installation"},
				{ID: 103, Text: "Run Opened File In-Place (Keep Fixed Folder Untouched)\nCheck 'Remember' below to switch permanently to Portable In-Place mode"},
			},
		}
	}

	btnID, checked, dlgErr := installTaskDialogFn(opts)
	if dlgErr != nil {
		win.Logf("[install] 版本冲突确认弹窗失败: %v", dlgErr)
		return false
	}

	switch btnID {
	case 101:
		if checked {
			prefs.Mode = InstallModeManaged
			if isNewer && !warnUnverified {
				prefs.NewerAction = ConflictActionAutoReplace
			}
			_ = WriteInstallPrefs(baseDir, prefs)
		}
		if err := replaceManagedExe(baseDir, curExe, curSHA, managed, incomingProv, incomingBundle); err != nil {
			win.Logf("[install] 替换固定目录失败: %v", err)
			return false
		}
		return launchManagedCopy(baseDir, managed, rawArgs, false)
	case 102:
		if checked {
			prefs.Mode = InstallModeManaged
			if isOlder {
				prefs.OlderAction = ConflictActionLaunchManaged
			}
			_ = WriteInstallPrefs(baseDir, prefs)
		}
		return launchManagedCopy(baseDir, managed, rawArgs, true)
	case 103:
		if checked {
			prefs.Mode = InstallModePortable
			prefs.OlderAction = ConflictActionAsk
			prefs.NewerAction = ConflictActionAsk
			_ = WriteInstallPrefs(baseDir, prefs)
		}
		return false
	default:
		return true
	}
}

func preferInstallDialogZH(baseDir string) bool {
	if raw, err := os.ReadFile(filepath.Join(resolveInstallBaseDir(baseDir), "config.json")); err == nil {
		var cfg struct {
			Locale string `json:"locale"`
		}
		if json.Unmarshal(raw, &cfg) == nil && strings.TrimSpace(cfg.Locale) != "" {
			return strings.HasPrefix(strings.ToLower(cfg.Locale), "zh")
		}
	}
	return strings.HasPrefix(strings.ToLower(win.SystemUILocale()), "zh")
}

func formatInstallVer(v string) string {
	v = strings.TrimSpace(v)
	if v == "" {
		return "?"
	}
	return "v" + strings.TrimPrefix(v, "v")
}

func probeExeVersion(exePath string) (version string, buildNum int, buildTime string) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exePath, "--version-json")
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	out, err := cmd.Output()
	if err != nil {
		return "", 0, ""
	}
	var parsed struct {
		Version   string `json:"version"`
		BuildNum  int    `json:"build_num"`
		BuildTime string `json:"build_time"`
	}
	if err := json.Unmarshal(out, &parsed); err != nil {
		return "", 0, ""
	}
	return strings.TrimSpace(parsed.Version), parsed.BuildNum, strings.TrimSpace(parsed.BuildTime)
}

func verifyPairQuick(baseDir, managedPath string, instBuild int, curExe, curSHA string, curBuild int) (release.ProvenanceResult, release.ProvenanceResult, []byte) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	installedProv, _ := release.VerifyFileWithCache(ctx, managedPath, managedBundlePath(baseDir), instBuild, false)
	type res struct {
		prov   release.ProvenanceResult
		bundle []byte
	}
	ch := make(chan res, 1)
	go func() {
		p, b := release.VerifyFileWithCache(ctx, curExe, curExe+".sigstore.json", curBuild, true)
		ch <- res{prov: p, bundle: b}
	}()

	select {
	case r := <-ch:
		return installedProv, r.prov, r.bundle
	case <-ctx.Done():
		status := release.ProvenanceUnverified
		summary := "校验超时，暂未验证官方构建证明"
		if !release.ProvenanceEnabled() {
			status = release.ProvenanceDisabled
			summary = "已关闭官方正版校验"
		} else if curBuild <= 0 {
			status = release.ProvenanceDev
			summary = "本地开发构建"
		}
		return installedProv, release.ProvenanceResult{
			Status:  status,
			Summary: summary,
			SHA256:  curSHA,
			Build:   curBuild,
		}, nil
	}
}

func requestRunningInstanceQuit(baseDir string) {
	raw, err := os.ReadFile(ctlFilePath(baseDir))
	if err != nil {
		return
	}
	var ep CtlEndpoint
	if err := json.Unmarshal(raw, &ep); err != nil || strings.TrimSpace(ep.URL) == "" {
		return
	}
	baseURL := strings.TrimRight(strings.TrimSpace(ep.URL), "/")
	client := &http.Client{Timeout: 2 * time.Second}
	if resp, err := client.Post(baseURL+"/api/app/quit", "application/json", strings.NewReader(`{}`)); err == nil {
		_ = resp.Body.Close()
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if ep.PID <= 0 || !win.IsProcessAlive(uint32(ep.PID)) {
			return
		}
		time.Sleep(150 * time.Millisecond)
	}
}

func copyFirstManagedExe(baseDir, curExe, curSHA, managed string) error {
	if err := copyReleaseFileAtomic(curExe, managed); err != nil {
		return err
	}
	wasOfficial := false
	if sidecar := curExe + ".sigstore.json"; isRegularFile(sidecar) {
		if b, err := os.ReadFile(sidecar); err == nil && len(b) > 0 {
			if prov := release.VerifyBundleBytes(b, curSHA); prov.Status == release.ProvenanceVerified {
				_ = writeBytesAtomic(managedBundlePath(baseDir), b, 0o644)
				wasOfficial = true
			}
		}
	}
	_ = writeInstallMeta(baseDir, InstallMeta{
		Version:           Version,
		Build:             BuildNumber(),
		BuildTime:         BuildTime,
		SHA256:            curSHA,
		TrustedRepo:       release.TrustedRepo,
		InstalledAt:       time.Now().UTC().Format(time.RFC3339),
		WasOfficialOrigin: wasOfficial,
	})
	return nil
}

func replaceManagedExe(baseDir, curExe, curSHA, managed string, prov release.ProvenanceResult, bundle []byte) error {
	requestRunningInstanceQuit(baseDir)
	oldPath := managed + ".old"
	_ = os.Remove(oldPath)
	hadManaged := isRegularFile(managed)
	if hadManaged {
		if err := os.Rename(managed, oldPath); err != nil {
			return fmt.Errorf("备份固定目录旧版本失败: %w", err)
		}
	}
	if err := copyReleaseFileAtomic(curExe, managed); err != nil {
		if hadManaged {
			_ = os.Rename(oldPath, managed)
		}
		return fmt.Errorf("替换固定目录版本失败: %w", err)
	}
	if prov.Status == release.ProvenanceVerified && len(bundle) > 0 {
		_ = writeBytesAtomic(managedBundlePath(baseDir), bundle, 0o644)
	} else {
		_ = os.Remove(managedBundlePath(baseDir))
	}
	_ = writeInstallMeta(baseDir, InstallMeta{
		Version:           Version,
		Build:             BuildNumber(),
		BuildTime:         BuildTime,
		SHA256:            curSHA,
		TrustedRepo:       release.TrustedRepo,
		ProvenanceStatus:  string(prov.Status),
		ProvenanceSummary: prov.Summary,
		CommitSHA:         prov.CommitSHA,
		RunURL:            prov.RunURL,
		InstalledAt:       time.Now().UTC().Format(time.RFC3339),
		WasOfficialOrigin: prov.Status == release.ProvenanceVerified,
	})
	return nil
}

func syncManagedInstallMeta(baseDir, curExe string) {
	curSHA, err := fileSHA256(curExe)
	if err != nil {
		return
	}
	meta, metaErr := readInstallMeta(baseDir)
	if metaErr == nil && strings.EqualFold(meta.SHA256, curSHA) {
		if meta.Version == Version && meta.Build == BuildNumber() && meta.BuildTime == BuildTime && meta.TrustedRepo == release.TrustedRepo {
			return
		}
		meta.Version = Version
		meta.Build = BuildNumber()
		meta.BuildTime = BuildTime
		meta.TrustedRepo = release.TrustedRepo
		if meta.InstalledAt == "" {
			meta.InstalledAt = time.Now().UTC().Format(time.RFC3339)
		}
		_ = writeInstallMeta(baseDir, *meta)
		return
	}
	_ = writeInstallMeta(baseDir, InstallMeta{
		Version:           Version,
		Build:             BuildNumber(),
		BuildTime:         BuildTime,
		SHA256:            curSHA,
		TrustedRepo:       release.TrustedRepo,
		InstalledAt:       time.Now().UTC().Format(time.RFC3339),
		WasOfficialOrigin: false,
	})
}

func launchManagedCopy(baseDir, managed string, rawArgs []string, allowWakeRunning bool) bool {
	if allowWakeRunning && TryForwardToRunningInstance(baseDir, "", "") {
		return true
	}
	if err := installLaunchFn(managed, rawArgs...); err != nil {
		win.Logf("[install] 拉起固定目录程序失败: %v", err)
		return false
	}
	return true
}

// resolveShortcutTargetExe 根据当前运行模式返回快捷方式应指向的可执行文件路径。
// 开发版或原地绿色模式指向当前 exe；固定目录模式优先指向固定目录托管副本。
func (s *Service) resolveShortcutTargetExe() (string, error) {
	curExe, err := os.Executable()
	if err != nil {
		return "", fmt.Errorf("获取程序路径失败: %w", err)
	}
	curExe = filepath.Clean(curExe)
	if IsDevBuild() {
		return curExe, nil
	}
	baseDir := DefaultDataDir()
	if s != nil && s.store != nil {
		baseDir = s.store.BaseDir()
	}
	prefs := ReadInstallPrefs(baseDir)
	if prefs.Mode == InstallModePortable {
		return curExe, nil
	}
	managed := ManagedExePath(baseDir)
	if SameFilePath(curExe, managed) || isRegularFile(managed) {
		return managed, nil
	}
	return curExe, nil
}

// resolveUpdateTargetExe 根据运行模式确定应用内自更新写入的目标 exe 路径。
func (s *Service) resolveUpdateTargetExe() (string, error) {
	curExe, err := os.Executable()
	if err != nil {
		return "", fmt.Errorf("定位当前可执行文件失败：%w", err)
	}
	curExe = filepath.Clean(curExe)
	baseDir := DefaultDataDir()
	if s != nil && s.store != nil {
		baseDir = s.store.BaseDir()
	}
	managed := ManagedExePath(baseDir)
	switch {
	case SameFilePath(curExe, managed):
		return managed, nil
	case IsDevBuild() || ReadInstallPrefs(baseDir).Mode == InstallModePortable:
		return curExe, nil
	case isRegularFile(managed):
		return managed, nil
	default:
		return curExe, nil
	}
}

func launcherDesktopShortcutInfo() (lnkPath string, exists bool, target string) {
	desktopDir, err := win.DesktopDir()
	if err != nil || strings.TrimSpace(desktopDir) == "" {
		return "", false, ""
	}
	lnkPath = filepath.Join(desktopDir, "Sky Launcher.lnk")
	if !isRegularFile(lnkPath) {
		return lnkPath, false, ""
	}
	t, _ := win.ReadShortcutTarget(lnkPath)
	return lnkPath, true, strings.TrimSpace(t)
}

// GetInstallStatus 返回当前运行方式、固定目录状态及桌面快捷方式一致性快照。
func (s *Service) GetInstallStatus() InstallStatusView {
	baseDir := DefaultDataDir()
	if s != nil && s.store != nil {
		baseDir = s.store.BaseDir()
	}
	prefs := ReadInstallPrefs(baseDir)
	curExe, _ := os.Executable()
	curExe = filepath.Clean(curExe)
	managed := ManagedExePath(baseDir)
	isManaged := SameFilePath(curExe, managed)
	managedExists := isRegularFile(managed)

	managedVer := ""
	managedBuild := 0
	if managedExists {
		if isManaged {
			managedVer = Version
			managedBuild = BuildNumber()
		} else if meta, err := readInstallMeta(baseDir); err == nil {
			managedVer = meta.Version
			managedBuild = meta.Build
		}
	}

	expectedTarget, err := s.resolveShortcutTargetExe()
	if err != nil {
		expectedTarget = curExe
	}
	lnkPath, lnkExists, lnkTarget := launcherDesktopShortcutInfo()
	lnkStale := false
	if lnkExists && expectedTarget != "" {
		if lnkTarget == "" || !SameFilePath(lnkTarget, expectedTarget) || !isRegularFile(lnkTarget) {
			lnkStale = true
		}
	}

	return InstallStatusView{
		InstallMode:            prefs.Mode,
		OlderAction:            prefs.OlderAction,
		NewerAction:            prefs.NewerAction,
		CurrentExe:             curExe,
		ManagedPath:            managed,
		IsManaged:              isManaged,
		ManagedExists:          managedExists,
		ManagedVersion:         managedVer,
		ManagedBuild:           managedBuild,
		IsDevBuild:             IsDevBuild(),
		InVolatileDir:          !isManaged && IsVolatileLaunchDir(curExe),
		LauncherShortcutExists: lnkExists,
		LauncherShortcutPath:   lnkPath,
		LauncherShortcutTarget: lnkTarget,
		LauncherShortcutStale:  lnkStale,
		ExpectedShortcutTarget: expectedTarget,
	}
}

// UpdateInstallMode 更新运行方式与冲突策略，支持立即迁移到固定目录（含更新快捷方式与无缝重启）或清理旧固定副本。
func (s *Service) UpdateInstallMode(req InstallModeUpdateRequest) (InstallStatusView, error) {
	baseDir := DefaultDataDir()
	if s != nil && s.store != nil {
		baseDir = s.store.BaseDir()
	}
	prefs := ReadInstallPrefs(baseDir)

	if req.Mode != nil {
		m := strings.TrimSpace(*req.Mode)
		if m != InstallModeAuto && m != InstallModeManaged && m != InstallModePortable {
			return InstallStatusView{}, fmt.Errorf("不支持的运行模式: %s", m)
		}
		prefs.Mode = m
		if m == InstallModePortable {
			prefs.OlderAction = ConflictActionAsk
			prefs.NewerAction = ConflictActionAsk
		}
	}
	if req.OlderAction != nil {
		a := strings.TrimSpace(*req.OlderAction)
		if a != ConflictActionAsk && a != ConflictActionLaunchManaged {
			return InstallStatusView{}, fmt.Errorf("不支持的旧版本策略: %s", a)
		}
		prefs.OlderAction = a
	}
	if req.NewerAction != nil {
		a := strings.TrimSpace(*req.NewerAction)
		if a != ConflictActionAsk && a != ConflictActionAutoReplace {
			return InstallStatusView{}, fmt.Errorf("不支持的新版本策略: %s", a)
		}
		prefs.NewerAction = a
	}
	if req.ResetRemembered {
		prefs.OlderAction = ConflictActionAsk
		prefs.NewerAction = ConflictActionAsk
	}

	curExe, exeErr := os.Executable()
	managed := ManagedExePath(baseDir)

	if req.CleanManaged {
		if exeErr == nil && SameFilePath(curExe, managed) {
			return InstallStatusView{}, errors.New("当前正在固定目录内运行，无法直接删除正在运行的文件；请将程序复制到其他目录运行后再清理")
		}
		for _, p := range []string{managed, managed + ".old", managedBundlePath(baseDir), managedMetaPath(baseDir)} {
			_ = os.Remove(p)
		}
	}

	needLaunchManaged := false
	if req.MigrateNow {
		if exeErr != nil {
			return InstallStatusView{}, fmt.Errorf("定位当前程序失败: %w", exeErr)
		}
		if SameFilePath(curExe, managed) {
			syncManagedInstallMeta(baseDir, curExe)
		} else {
			curSHA, err := fileSHA256(curExe)
			if err != nil {
				return InstallStatusView{}, fmt.Errorf("读取当前程序哈希失败: %w", err)
			}
			if err := copyFirstManagedExe(baseDir, curExe, curSHA, managed); err != nil {
				return InstallStatusView{}, fmt.Errorf("复制到固定目录失败: %w", err)
			}
			if req.LaunchMigrated {
				needLaunchManaged = true
			}
		}
		prefs.Mode = InstallModeManaged
	}

	if err := WriteInstallPrefs(baseDir, prefs); err != nil {
		return InstallStatusView{}, fmt.Errorf("保存运行模式偏好失败: %w", err)
	}

	if req.UpdateShortcut {
		if target, err := s.resolveShortcutTargetExe(); err == nil && target != "" {
			_, _ = createDesktopShortcutForExe("Sky Launcher.lnk", "", target)
		}
	}

	view := s.GetInstallStatus()
	if needLaunchManaged {
		go func() {
			time.Sleep(180 * time.Millisecond)
			RemoveCtlFile(baseDir)
			s.CloseRuntimeTools()
			win.ReleaseSingleInstance()
			if err := installLaunchFn(managed); err != nil {
				win.Logf("[install] 迁移后拉起固定目录程序失败: %v", err)
			}
			os.Exit(0)
		}()
	}
	return view, nil
}
