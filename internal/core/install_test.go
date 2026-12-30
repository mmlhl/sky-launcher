// @summary 单元测试：验证运行方式状态机、偏好持久化、易清理目录识别与版本冲突决策矩阵
package core

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"sky-launcher/internal/platform/win"
	"sky-launcher/internal/release"
)

func TestIsVolatileLaunchDir(t *testing.T) {
	cases := []struct {
		name string
		path string
		want bool
	}{
		{name: "Downloads目录", path: `D:\Work\tester\Downloads\sky-launcher.exe`, want: true},
		{name: "AppDataLocalTemp目录", path: `D:\Work\tester\AppData\Local\Temp\sky-launcher.exe`, want: true},
		{name: "WinRAR临时解压目录", path: `D:\Cache\Rar$EXa1234.5678\sky-launcher.exe`, want: true},
		{name: "普通固定目录", path: `D:\Games\SkyLauncher\sky-launcher.exe`, want: false},
		{name: "空路径", path: "", want: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := IsVolatileLaunchDir(tc.path); got != tc.want {
				t.Fatalf("IsVolatileLaunchDir(%q) = %v, want %v", tc.path, got, tc.want)
			}
		})
	}
}

func TestInstallPrefsRoundtripAndNormalization(t *testing.T) {
	baseDir := t.TempDir()

	// 缺失文件回退为空偏好（Auto）
	empty := ReadInstallPrefs(baseDir)
	if empty != (InstallPrefs{}) {
		t.Fatalf("空目录读取应返回零值偏好, got=%+v", empty)
	}

	// 正常往返读写
	want := InstallPrefs{
		Mode:        InstallModeManaged,
		OlderAction: ConflictActionLaunchManaged,
		NewerAction: ConflictActionAutoReplace,
	}
	if err := WriteInstallPrefs(baseDir, want); err != nil {
		t.Fatalf("WriteInstallPrefs 失败: %v", err)
	}
	if got := ReadInstallPrefs(baseDir); got != want {
		t.Fatalf("偏好往返不一致: got=%+v want=%+v", got, want)
	}

	// 写入非法值应被归一化为空字符串
	if err := WriteInstallPrefs(baseDir, InstallPrefs{
		Mode:        "unknown-mode",
		OlderAction: "unknown-older",
		NewerAction: "unknown-newer",
	}); err != nil {
		t.Fatalf("WriteInstallPrefs(非法值) 失败: %v", err)
	}
	if got := ReadInstallPrefs(baseDir); got != (InstallPrefs{}) {
		t.Fatalf("非法值写入未归一化为空: got=%+v", got)
	}

	// 直接写入带空白与非法枚举的 JSON，读取时应归一化
	raw := []byte(`{"mode":" portable ","older_action":"bad","newer_action":" auto_replace "}`)
	if err := os.WriteFile(installPrefsPath(baseDir), raw, 0o600); err != nil {
		t.Fatalf("写入原始偏好文件失败: %v", err)
	}
	got := ReadInstallPrefs(baseDir)
	if got.Mode != InstallModePortable || got.OlderAction != ConflictActionAsk || got.NewerAction != ConflictActionAutoReplace {
		t.Fatalf("读取归一化结果不符合预期: got=%+v", got)
	}

	// 损坏的 JSON 应安全回退为空偏好
	if err := os.WriteFile(installPrefsPath(baseDir), []byte("{broken"), 0o600); err != nil {
		t.Fatalf("写入损坏 JSON 失败: %v", err)
	}
	if got := ReadInstallPrefs(baseDir); got != (InstallPrefs{}) {
		t.Fatalf("损坏 JSON 应回退为空偏好, got=%+v", got)
	}
}

type installTestEnv struct {
	dialogCalls int
	launchCalls int
	lastLaunch  string
	lastArgs    []string
}

func setupInstallTestEnv(t *testing.T) *installTestEnv {
	t.Helper()
	origBuild := Build
	origVersion := Version
	origDialogFn := installTaskDialogFn
	origLaunchFn := installLaunchFn
	origProv := release.EnableProvenanceCheck

	t.Setenv("SKY_LAUNCHER_NO_INSTALL", "")
	t.Setenv("SKY_LAUNCHER_FORCE_INSTALL", "")
	release.EnableProvenanceCheck = false

	env := &installTestEnv{}
	installTaskDialogFn = func(opts win.TaskDialogOptions) (int32, bool, error) {
		env.dialogCalls++
		t.Fatalf("未预期的弹窗调用: %s", opts.Title)
		return 0, false, nil
	}
	installLaunchFn = func(exePath string, args ...string) error {
		env.launchCalls++
		env.lastLaunch = exePath
		env.lastArgs = append([]string(nil), args...)
		return nil
	}

	t.Cleanup(func() {
		Build = origBuild
		Version = origVersion
		installTaskDialogFn = origDialogFn
		installLaunchFn = origLaunchFn
		release.EnableProvenanceCheck = origProv
	})
	return env
}

func currentExeSHA(t *testing.T) (string, string) {
	t.Helper()
	curExe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable 失败: %v", err)
	}
	sha, err := fileSHA256(curExe)
	if err != nil {
		t.Fatalf("fileSHA256 失败: %v", err)
	}
	return curExe, sha
}

func writeDummyManagedCopy(t *testing.T, baseDir string, content []byte, build int) string {
	t.Helper()
	managed := ManagedExePath(baseDir)
	if err := os.MkdirAll(filepath.Dir(managed), 0o755); err != nil {
		t.Fatalf("创建固定目录失败: %v", err)
	}
	if err := os.WriteFile(managed, content, 0o644); err != nil {
		t.Fatalf("写入模拟固定副本失败: %v", err)
	}
	sum := sha256.Sum256(content)
	if err := writeInstallMeta(baseDir, InstallMeta{
		Version:     "1.0.0",
		Build:       build,
		SHA256:      hex.EncodeToString(sum[:]),
		InstalledAt: "2026-01-01T00:00:00Z",
	}); err != nil {
		t.Fatalf("写入模拟 install.json 失败: %v", err)
	}
	return managed
}

func TestEnsureManagedInstallMatrix(t *testing.T) {
	t.Run("开发版直接返回false不弹窗", func(t *testing.T) {
		env := setupInstallTestEnv(t)
		Build = ""
		baseDir := t.TempDir()

		if exited := EnsureManagedInstall(baseDir, nil, false); exited {
			t.Fatal("开发版应返回 false")
		}
		if env.dialogCalls != 0 || env.launchCalls != 0 {
			t.Fatalf("开发版不应弹窗或拉起进程: dialog=%d launch=%d", env.dialogCalls, env.launchCalls)
		}
	})

	t.Run("portable模式即使固定目录存在旧副本也直接返回false不弹窗", func(t *testing.T) {
		env := setupInstallTestEnv(t)
		Build = "100"
		baseDir := t.TempDir()
		if err := WriteInstallPrefs(baseDir, InstallPrefs{Mode: InstallModePortable}); err != nil {
			t.Fatal(err)
		}
		writeDummyManagedCopy(t, baseDir, []byte("legacy-managed-copy"), 90)

		if exited := EnsureManagedInstall(baseDir, nil, false); exited {
			t.Fatal("portable 模式应返回 false")
		}
		if env.dialogCalls != 0 || env.launchCalls != 0 {
			t.Fatalf("portable 模式不应弹窗或拉起进程: dialog=%d launch=%d", env.dialogCalls, env.launchCalls)
		}
	})

	t.Run("首次正式版选201写入managed并复制拉起", func(t *testing.T) {
		env := setupInstallTestEnv(t)
		Build = "100"
		Version = "1.0.0"
		baseDir := t.TempDir()
		_, curSHA := currentExeSHA(t)

		installTaskDialogFn = func(opts win.TaskDialogOptions) (int32, bool, error) {
			env.dialogCalls++
			return 201, false, nil
		}

		if exited := EnsureManagedInstall(baseDir, []string{"--flag"}, false); !exited {
			t.Fatal("选 201 拉起固定副本后应返回 true")
		}
		if env.dialogCalls != 1 || env.launchCalls != 1 {
			t.Fatalf("弹窗与拉起次数应各为 1: dialog=%d launch=%d", env.dialogCalls, env.launchCalls)
		}
		managed := ManagedExePath(baseDir)
		if !SameFilePath(env.lastLaunch, managed) {
			t.Fatalf("拉起目标应为固定目录副本: got=%q want=%q", env.lastLaunch, managed)
		}
		if prefs := ReadInstallPrefs(baseDir); prefs.Mode != InstallModeManaged {
			t.Fatalf("偏好应写入 managed: got=%q", prefs.Mode)
		}
		managedSHA, err := fileSHA256(managed)
		if err != nil || !strings.EqualFold(managedSHA, curSHA) {
			t.Fatalf("固定目录副本应与当前程序哈希一致: err=%v got=%q want=%q", err, managedSHA, curSHA)
		}
	})

	t.Run("首次正式版选202写入portable返回false", func(t *testing.T) {
		env := setupInstallTestEnv(t)
		Build = "100"
		baseDir := t.TempDir()

		installTaskDialogFn = func(opts win.TaskDialogOptions) (int32, bool, error) {
			env.dialogCalls++
			return 202, false, nil
		}

		if exited := EnsureManagedInstall(baseDir, nil, false); exited {
			t.Fatal("选 202 原地运行应返回 false")
		}
		if env.dialogCalls != 1 || env.launchCalls != 0 {
			t.Fatalf("调用次数不符合预期: dialog=%d launch=%d", env.dialogCalls, env.launchCalls)
		}
		if prefs := ReadInstallPrefs(baseDir); prefs.Mode != InstallModePortable {
			t.Fatalf("偏好应写入 portable: got=%q", prefs.Mode)
		}
		if isRegularFile(ManagedExePath(baseDir)) {
			t.Fatal("选 202 不应创建固定目录副本")
		}
	})

	t.Run("首次正式版取消返回true且不写偏好", func(t *testing.T) {
		env := setupInstallTestEnv(t)
		Build = "100"
		baseDir := t.TempDir()

		installTaskDialogFn = func(opts win.TaskDialogOptions) (int32, bool, error) {
			env.dialogCalls++
			return 2, false, nil
		}

		if exited := EnsureManagedInstall(baseDir, nil, false); !exited {
			t.Fatal("用户取消应返回 true")
		}
		if env.dialogCalls != 1 || env.launchCalls != 0 {
			t.Fatalf("调用次数不符合预期: dialog=%d launch=%d", env.dialogCalls, env.launchCalls)
		}
		if _, err := os.Stat(installPrefsPath(baseDir)); !os.IsNotExist(err) {
			t.Fatalf("取消不应写入偏好文件: stat err=%v", err)
		}
	})

	t.Run("固定目录同哈希副本直接拉起返回true", func(t *testing.T) {
		env := setupInstallTestEnv(t)
		Build = "100"
		baseDir := t.TempDir()
		curExe, _ := currentExeSHA(t)
		managed := ManagedExePath(baseDir)
		if err := copyReleaseFileAtomic(curExe, managed); err != nil {
			t.Fatalf("准备同哈希固定副本失败: %v", err)
		}

		if exited := EnsureManagedInstall(baseDir, []string{"--open"}, false); !exited {
			t.Fatal("同哈希固定副本应直接拉起并返回 true")
		}
		if env.dialogCalls != 0 || env.launchCalls != 1 {
			t.Fatalf("不应弹窗且应拉起 1 次: dialog=%d launch=%d", env.dialogCalls, env.launchCalls)
		}
		if !SameFilePath(env.lastLaunch, managed) {
			t.Fatalf("拉起目标应为固定副本: got=%q want=%q", env.lastLaunch, managed)
		}
	})

	t.Run("不同哈希且older_action为launch_managed时直接拉起不弹窗", func(t *testing.T) {
		env := setupInstallTestEnv(t)
		Build = "100"
		baseDir := t.TempDir()
		if err := WriteInstallPrefs(baseDir, InstallPrefs{
			Mode:        InstallModeManaged,
			OlderAction: ConflictActionLaunchManaged,
		}); err != nil {
			t.Fatal(err)
		}
		managed := writeDummyManagedCopy(t, baseDir, []byte("newer-managed-binary"), 200)

		if exited := EnsureManagedInstall(baseDir, nil, false); !exited {
			t.Fatal("已记住 launch_managed 应返回 true")
		}
		if env.dialogCalls != 0 || env.launchCalls != 1 {
			t.Fatalf("不应弹窗且应直接拉起: dialog=%d launch=%d", env.dialogCalls, env.launchCalls)
		}
		if !SameFilePath(env.lastLaunch, managed) {
			t.Fatalf("拉起目标应为固定副本: got=%q want=%q", env.lastLaunch, managed)
		}
	})

	t.Run("不同哈希弹窗选101替换固定副本并拉起", func(t *testing.T) {
		env := setupInstallTestEnv(t)
		Build = "250"
		Version = "1.2.5"
		baseDir := t.TempDir()
		_, curSHA := currentExeSHA(t)
		if err := WriteInstallPrefs(baseDir, InstallPrefs{Mode: InstallModeManaged}); err != nil {
			t.Fatal(err)
		}
		managed := writeDummyManagedCopy(t, baseDir, []byte("old-managed-binary"), 200)

		installTaskDialogFn = func(opts win.TaskDialogOptions) (int32, bool, error) {
			env.dialogCalls++
			return 101, false, nil
		}

		if exited := EnsureManagedInstall(baseDir, nil, false); !exited {
			t.Fatal("选 101 替换后应拉起并返回 true")
		}
		if env.dialogCalls != 1 || env.launchCalls != 1 {
			t.Fatalf("应弹窗 1 次并拉起 1 次: dialog=%d launch=%d", env.dialogCalls, env.launchCalls)
		}
		gotSHA, err := fileSHA256(managed)
		if err != nil || !strings.EqualFold(gotSHA, curSHA) {
			t.Fatalf("固定副本应已被替换为当前程序: err=%v got=%q want=%q", err, gotSHA, curSHA)
		}
	})

	t.Run("不同哈希弹窗选103勾选记住切回portable", func(t *testing.T) {
		env := setupInstallTestEnv(t)
		Build = "250"
		baseDir := t.TempDir()
		if err := WriteInstallPrefs(baseDir, InstallPrefs{
			Mode:        InstallModeManaged,
			OlderAction: ConflictActionLaunchManaged,
			NewerAction: ConflictActionAsk,
		}); err != nil {
			t.Fatal(err)
		}
		oldContent := []byte("keep-managed-untouched")
		managed := writeDummyManagedCopy(t, baseDir, oldContent, 200)

		installTaskDialogFn = func(opts win.TaskDialogOptions) (int32, bool, error) {
			env.dialogCalls++
			return 103, true, nil
		}

		if exited := EnsureManagedInstall(baseDir, nil, false); exited {
			t.Fatal("选 103 原地运行应返回 false")
		}
		if env.dialogCalls != 1 || env.launchCalls != 0 {
			t.Fatalf("应弹窗 1 次且不拉起固定副本: dialog=%d launch=%d", env.dialogCalls, env.launchCalls)
		}
		prefs := ReadInstallPrefs(baseDir)
		if prefs.Mode != InstallModePortable || prefs.OlderAction != ConflictActionAsk || prefs.NewerAction != ConflictActionAsk {
			t.Fatalf("勾选记住选 103 应切回 portable 并清空冲突记忆: got=%+v", prefs)
		}
		raw, err := os.ReadFile(managed)
		if err != nil || string(raw) != string(oldContent) {
			t.Fatalf("固定目录原副本不应被改动: err=%v got=%q", err, string(raw))
		}
	})
}

func TestUpdateInstallModeAndResolveTargets(t *testing.T) {
	_ = setupInstallTestEnv(t)
	Build = "120"
	Version = "1.2.0"
	baseDir := t.TempDir()
	store, err := NewStore(baseDir)
	if err != nil {
		t.Fatalf("NewStore 失败: %v", err)
	}
	svc := &Service{store: store}

	curExe, curSHA := currentExeSHA(t)
	managed := ManagedExePath(baseDir)

	// 初始状态（无偏好、无固定副本）
	status := svc.GetInstallStatus()
	if status.InstallMode != InstallModeAuto || status.ManagedExists || status.IsManaged || status.IsDevBuild {
		t.Fatalf("初始安装状态不符合预期: %+v", status)
	}
	if !SameFilePath(status.ExpectedShortcutTarget, curExe) {
		t.Fatalf("初始期望快捷方式目标应为当前程序: got=%q want=%q", status.ExpectedShortcutTarget, curExe)
	}
	if got, err := svc.resolveUpdateTargetExe(); err != nil || !SameFilePath(got, curExe) {
		t.Fatalf("初始自更新目标应为当前程序: err=%v got=%q want=%q", err, got, curExe)
	}

	// 立即迁移到固定目录（不触发后台 os.Exit 重启）
	view, err := svc.UpdateInstallMode(InstallModeUpdateRequest{
		MigrateNow:     true,
		LaunchMigrated: false,
	})
	if err != nil {
		t.Fatalf("MigrateNow 失败: %v", err)
	}
	if view.InstallMode != InstallModeManaged || !view.ManagedExists || view.ManagedBuild != 120 {
		t.Fatalf("迁移后状态不符合预期: %+v", view)
	}
	if gotSHA, err := fileSHA256(managed); err != nil || !strings.EqualFold(gotSHA, curSHA) {
		t.Fatalf("迁移后固定副本哈希不匹配: err=%v got=%q want=%q", err, gotSHA, curSHA)
	}
	if got, err := svc.resolveShortcutTargetExe(); err != nil || !SameFilePath(got, managed) {
		t.Fatalf("managed 模式快捷方式目标应指向固定副本: err=%v got=%q want=%q", err, got, managed)
	}
	if got, err := svc.resolveUpdateTargetExe(); err != nil || !SameFilePath(got, managed) {
		t.Fatalf("managed 模式自更新目标应指向固定副本: err=%v got=%q want=%q", err, got, managed)
	}

	// 设置冲突策略并测试重置记忆
	older := ConflictActionLaunchManaged
	newer := ConflictActionAutoReplace
	view, err = svc.UpdateInstallMode(InstallModeUpdateRequest{
		OlderAction: &older,
		NewerAction: &newer,
	})
	if err != nil || view.OlderAction != ConflictActionLaunchManaged || view.NewerAction != ConflictActionAutoReplace {
		t.Fatalf("设置冲突策略失败: err=%v view=%+v", err, view)
	}
	view, err = svc.UpdateInstallMode(InstallModeUpdateRequest{ResetRemembered: true})
	if err != nil || view.OlderAction != ConflictActionAsk || view.NewerAction != ConflictActionAsk {
		t.Fatalf("重置记忆失败: err=%v view=%+v", err, view)
	}

	// 切回 portable 模式并清理旧固定副本
	portable := InstallModePortable
	view, err = svc.UpdateInstallMode(InstallModeUpdateRequest{
		Mode:         &portable,
		CleanManaged: true,
	})
	if err != nil {
		t.Fatalf("切换 portable 并清理失败: %v", err)
	}
	if view.InstallMode != InstallModePortable || view.ManagedExists {
		t.Fatalf("切换并清理后状态不符合预期: %+v", view)
	}
	if isRegularFile(managed) || isRegularFile(managedMetaPath(baseDir)) {
		t.Fatal("CleanManaged 应删除固定副本与 install.json")
	}
	if got, err := svc.resolveShortcutTargetExe(); err != nil || !SameFilePath(got, curExe) {
		t.Fatalf("portable 模式快捷方式目标应回退到当前程序: err=%v got=%q want=%q", err, got, curExe)
	}
	if got, err := svc.resolveUpdateTargetExe(); err != nil || !SameFilePath(got, curExe) {
		t.Fatalf("portable 模式自更新目标应回退到当前程序: err=%v got=%q want=%q", err, got, curExe)
	}

	// 非法参数校验
	badMode := "invalid"
	if _, err := svc.UpdateInstallMode(InstallModeUpdateRequest{Mode: &badMode}); err == nil {
		t.Fatal("非法 Mode 应返回 error")
	}
}
