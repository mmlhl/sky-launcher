// @summary 单元测试：验证 Windows 快捷方式创建与目标路径读回（ReadShortcutTarget）
package win

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestShortcutCreateAndReadTarget(t *testing.T) {
	dir := t.TempDir()
	targetPath := filepath.Join(dir, "sky-launcher.exe")
	if err := os.WriteFile(targetPath, []byte("dummy-exe"), 0o644); err != nil {
		t.Fatalf("创建临时目标文件失败: %v", err)
	}

	linkPath := filepath.Join(dir, "Sky Launcher.lnk")
	err := CreateShortcut(ShortcutOptions{
		LinkPath:    linkPath,
		TargetPath:  targetPath,
		WorkingDir:  dir,
		Description: "测试快捷方式",
	})
	if err != nil {
		t.Fatalf("CreateShortcut 失败: %v", err)
	}

	got, err := ReadShortcutTarget(linkPath)
	if err != nil {
		t.Fatalf("ReadShortcutTarget 失败: %v", err)
	}
	normGot := filepath.Clean(got)
	if resolved, rErr := filepath.EvalSymlinks(normGot); rErr == nil {
		normGot = filepath.Clean(resolved)
	}
	normWant := filepath.Clean(targetPath)
	if resolved, rErr := filepath.EvalSymlinks(normWant); rErr == nil {
		normWant = filepath.Clean(resolved)
	}
	if !strings.EqualFold(normGot, normWant) {
		t.Fatalf("读回的目标路径不一致: got=%q (norm=%q) want=%q (norm=%q)", got, normGot, targetPath, normWant)
	}

	missingLink := filepath.Join(dir, "not-exists.lnk")
	if _, err := ReadShortcutTarget(missingLink); err == nil {
		t.Fatal("读取不存在的 .lnk 应返回 error")
	}

	if _, err := ReadShortcutTarget("   "); err == nil {
		t.Fatal("读取空路径 .lnk 应返回 error")
	}
}
