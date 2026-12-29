// @summary 验证免 Steam 补丁语言探测、区域映射与 .stub 虚表语言字符串注入
package runtime

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestMapLocaleToSteamLanguage(t *testing.T) {
	cases := []struct {
		locale string
		want   string
	}{
		{"zh-CN", "schinese"},
		{"zh_Hans_CN", "schinese"},
		{"zh-TW", "tchinese"},
		{"zh-HK", "tchinese"},
		{"ja-JP", "japanese"},
		{"ko-KR", "koreana"},
		{"en-US", "english"},
		{"pt-BR", "brazilian"},
		{"pt-PT", "portuguese"},
		{"es-MX", "latam"},
		{"es-ES", "spanish"},
		{"fr-FR", "french"},
		{"", ""},
		{"unknown-XX", ""},
	}
	for _, tc := range cases {
		if got := mapLocaleToSteamLanguage(tc.locale); got != tc.want {
			t.Fatalf("mapLocaleToSteamLanguage(%q) = %q, want %q", tc.locale, got, tc.want)
		}
	}
}

func TestDetectACFSteamLanguage(t *testing.T) {
	root := t.TempDir()
	gameDir := filepath.Join(root, "steamapps", "common", "Sky Children of the Light")
	if err := os.MkdirAll(gameDir, 0o755); err != nil {
		t.Fatal(err)
	}
	acfPath := filepath.Join(root, "steamapps", "appmanifest_2325290.acf")
	acfContent := `"AppState"
{
	"appid"		"2325290"
	"UserConfig"
	{
		"language"		"japanese"
	}
}`
	if err := os.WriteFile(acfPath, []byte(acfContent), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := detectACFSteamLanguage(gameDir); got != "japanese" {
		t.Fatalf("detectACFSteamLanguage() = %q, want japanese", got)
	}
	if got := ResolveSteamLanguage(gameDir, "", "en-US"); got != "japanese" {
		t.Fatalf("ResolveSteamLanguage 自动模式应优先读取 appmanifest 语言: got=%q", got)
	}
	if got := ResolveSteamLanguage(gameDir, "schinese", "en-US"); got != "schinese" {
		t.Fatalf("ResolveSteamLanguage 显式语言应覆盖 appmanifest: got=%q", got)
	}
}

func TestNormalizeSteamLanguage(t *testing.T) {
	if got := NormalizeSteamLanguage(" SCHINESE "); got != "schinese" {
		t.Fatalf("合法语言应被规范化: got=%q", got)
	}
	if got := NormalizeSteamLanguage(""); got != "" {
		t.Fatalf("空串应保持自动: got=%q", got)
	}
	if got := NormalizeSteamLanguage("invalid-lang"); got != "" {
		t.Fatalf("不支持的语言应回退为空串: got=%q", got)
	}
}

func TestBuildStubSectionInjectsLanguage(t *testing.T) {
	stub := buildStubSection(0x50000, 0x457F0, "schinese")
	if !bytes.Contains(stub.data[stubStrings:stubCode], []byte("schinese\x00")) {
		t.Fatal(".stub 字符串区未包含 schinese")
	}
	if bytes.Contains(stub.data[stubStrings:stubCode], []byte("english\x00")) {
		t.Fatal("指定 schinese 时 .stub 不应硬编码 english")
	}

	// 非法字符应回退为 english
	fallback := buildStubSection(0x50000, 0x457F0, "zh-CN;bad")
	if !bytes.Contains(fallback.data[stubStrings:stubCode], []byte("english\x00")) {
		t.Fatal("非法语言参数应回退为 english")
	}
}
