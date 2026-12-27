// @summary 验证脱敏日志的 JWT/token/邮箱脱敏与 2MB 滚动归档
package win

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSanitizeLog(t *testing.T) {
	fakeJWT := "eyJ" + "hbGciOiJIUzI1NiJ9." + "eyJzdWIiOiIxMjMifQ." + "sigXYZ"
	sample := `user=alice@example.com {"token":"secret123"} token=abc999 hdr=` + fakeJWT
	got := SanitizeLog(sample)
	if strings.Contains(got, "secret123") || strings.Contains(got, "abc999") || strings.Contains(got, "eyJ") || strings.Contains(got, "alice@") {
		t.Fatalf("脱敏不彻底: %s", got)
	}
	if !strings.Contains(got, "[REDACTED_JWT]") || !strings.Contains(got, "***@example.com") {
		t.Fatalf("脱敏占位符缺失: %s", got)
	}
}

func TestLoggerRotation(t *testing.T) {
	dir := t.TempDir()
	logP := filepath.Join(dir, "log.txt")
	if err := os.WriteFile(logP, make([]byte, maxLogFileSize+10), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := InitLogger(dir); err != nil {
		t.Fatalf("InitLogger 失败: %v", err)
	}
	defer CloseLogger()

	Logf("hello %s", "test@example.com")
	if _, err := os.Stat(filepath.Join(dir, "log.prev.txt")); err != nil {
		t.Fatalf("未生成滚动归档 log.prev.txt: %v", err)
	}
	raw, err := os.ReadFile(logP)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "tes***@example.com") {
		t.Fatalf("新日志内容异常: %s", string(raw))
	}
}
