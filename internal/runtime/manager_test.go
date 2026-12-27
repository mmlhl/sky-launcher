// @summary 验证运行期干净窗口标题、隐私脱敏、镜像路径接管解析与镜像二进制清理逻辑
package runtime

import (
	"os"
	"path/filepath"
	"testing"
)

func TestFormatWindowTitle(t *testing.T) {
	cases := []struct {
		name  string
		label string
		mask  bool
		want  string
	}{
		{name: "空标签未脱敏", label: "", mask: false, want: "Sky"},
		{name: "空白标签已脱敏", label: "   ", mask: true, want: "Sky"},
		{name: "普通标签不含ID", label: "Google Main", mask: false, want: "Sky · Google Main"},
		{name: "普通标签脱敏", label: "Google Main", mask: true, want: "Sky · G***"},
		{name: "中文标签脱敏", label: "主号", mask: true, want: "Sky · 主***"},
		{name: "单字标签脱敏", label: "A", mask: true, want: "Sky · ***"},
		{name: "邮箱脱敏", label: "abc@gmail.com", mask: true, want: "Sky · a***@gmail.com"},
		{name: "单字符邮箱前缀脱敏", label: "a@gmail.com", mask: true, want: "Sky · ***@gmail.com"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := FormatWindowTitle(tc.label, tc.mask); got != tc.want {
				t.Fatalf("FormatWindowTitle(%q, %v) = %q, want %q", tc.label, tc.mask, got, tc.want)
			}
		})
	}
}

func TestParseMirrorSlotID(t *testing.T) {
	known := map[string]string{
		"steam-current": "Steam",
		"acc-123":       "Google Main",
	}

	cases := []struct {
		name       string
		exePath    string
		mirrorRoot string
		wantID     string
		wantOK     bool
	}{
		{
			name:       "当前Steam虚拟账号槽位",
			exePath:    `C:\SkyLauncherMirrors\steam-current\Sky.exe`,
			mirrorRoot: `C:\SkyLauncherMirrors`,
			wantID:     "steam-current",
			wantOK:     true,
		},
		{
			name:       "带steam前缀的隔离槽位",
			exePath:    `C:\SkyLauncherMirrors\steam-acc-123\Sky.exe`,
			mirrorRoot: `C:\SkyLauncherMirrors`,
			wantID:     "acc-123",
			wantOK:     true,
		},
		{
			name:       "自定义含steam镜像根目录无前缀槽位",
			exePath:    `D:\SteamMirrors\acc-123\Sky.exe`,
			mirrorRoot: `D:\SteamMirrors`,
			wantID:     "acc-123",
			wantOK:     true,
		},
		{
			name:       "镜像根目录大小写与尾斜杠归一化",
			exePath:    `D:\SteamMirrors\acc-999\Sky.exe`,
			mirrorRoot: `d:\steammirrors\`,
			wantID:     "acc-999",
			wantOK:     true,
		},
		{
			name:       "拒绝Steam原生目录非托管实例",
			exePath:    `D:\Games\steamapps\common\Sky Children of the Light\Sky.exe`,
			mirrorRoot: `D:\SkyLauncherMirrors`,
			wantID:     "",
			wantOK:     false,
		},
		{
			name:       "拒绝过深子目录",
			exePath:    `D:\SteamMirrors\acc-123\sub\Sky.exe`,
			mirrorRoot: `D:\SteamMirrors`,
			wantID:     "",
			wantOK:     false,
		},
		{
			name:       "拒绝空镜像根目录",
			exePath:    `D:\SteamMirrors\acc-123\Sky.exe`,
			mirrorRoot: "",
			wantID:     "",
			wantOK:     false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotID, gotOK := ParseMirrorSlotID(tc.exePath, tc.mirrorRoot, known)
			if gotOK != tc.wantOK || gotID != tc.wantID {
				t.Fatalf("ParseMirrorSlotID(%q, %q) = (%q, %v), want (%q, %v)",
					tc.exePath, tc.mirrorRoot, gotID, gotOK, tc.wantID, tc.wantOK)
			}
		})
	}
}

func TestCleanMirrorBinariesPreservesAppData(t *testing.T) {
	dir := t.TempDir()
	appData := filepath.Join(dir, "appdata", "ThatGameCompany", "com.tgc.sky.win")
	if err := os.MkdirAll(appData, 0o755); err != nil {
		t.Fatal(err)
	}
	pref := filepath.Join(appData, "preferences.sav")
	if err := os.WriteFile(pref, []byte("PREF"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "Sky.exe"), []byte("exe"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "Sky.log"), []byte("log"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := CleanMirrorBinaries(dir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "Sky.exe")); !os.IsNotExist(err) {
		t.Fatal("Sky.exe 应被清理")
	}
	if _, err := os.Stat(pref); err != nil {
		t.Fatal("appdata/preferences.sav 必须保留")
	}
}

func TestExtractTgcUUID(t *testing.T) {
	sample := "Received a list of 47 account resources\nLink type: Huawei\nuuid: 1234abcd-5678-90ef-1234-567890abcdef\nAccount is ready"
	if got := ExtractTgcUUID(sample); got != "1234abcd-5678-90ef-1234-567890abcdef" {
		t.Fatalf("ExtractTgcUUID 异常: %q", got)
	}
	if got := ExtractTgcUUID("no uuid here"); got != "" {
		t.Fatalf("无 uuid 应返回空串: %q", got)
	}
}
