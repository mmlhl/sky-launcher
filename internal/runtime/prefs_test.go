// @summary TGC PREF v2 设置补丁与镜像隔离目录预写单元测试
package runtime

import (
	"bytes"
	"encoding/binary"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func buildTestPrefBlob(t *testing.T) []byte {
	t.Helper()
	names := []string{KeyFullscreen, KeyQualityFps, KeyQualityMode}
	values := map[string]uint32{
		KeyFullscreen: 1,
		KeyQualityFps: 30,
	}

	var blob []byte
	rel := map[string]int{}
	for _, s := range append([]string{"LowPower"}, names...) {
		rel[s] = len(blob)
		blob = append(blob, append([]byte(s), 0)...)
	}

	strBase := prefEntries + len(names)*prefPairSize
	b := append([]byte(nil), prefMagic...)
	w := func(v uint32) { b = binary.LittleEndian.AppendUint32(b, v) }
	w(prefVersion)
	w(1) // bool
	w(1) // int
	w(0) // float
	w(1) // string
	w(uint32(strBase))
	for _, name := range names {
		w(uint32(rel[name]))
		if name == KeyQualityMode {
			w(uint32(rel["LowPower"]))
			continue
		}
		w(values[name])
	}
	return append(b, blob...)
}

func buildEmptyPrefBlob(t *testing.T) []byte {
	t.Helper()
	b := append([]byte(nil), prefMagic...)
	for _, v := range []uint32{prefVersion, 0, 0, 0, 0, prefEntries} {
		b = binary.LittleEndian.AppendUint32(b, v)
	}
	return b
}

func TestPrefValidate(t *testing.T) {
	valid := buildTestPrefBlob(t)
	if err := Validate(valid); err != nil {
		t.Fatalf("合法 PREF 不应报错: %v", err)
	}
	if err := Validate(buildEmptyPrefBlob(t)); err != nil {
		t.Fatalf("零条目 PREF 应当合法: %v", err)
	}

	badMagic := append([]byte(nil), valid...)
	copy(badMagic[:4], "XXXX")
	if err := Validate(badMagic); err == nil {
		t.Fatal("错误魔数应当校验失败")
	}

	badVer := append([]byte(nil), valid...)
	putPrefU32(badVer, 4, 1)
	if err := Validate(badVer); err == nil {
		t.Fatal("错误版本应当校验失败")
	}

	badCount := append([]byte(nil), valid...)
	putPrefU32(badCount, prefCountsBase, 5)
	if err := Validate(badCount); err == nil {
		t.Fatal("槽位计数不匹配应当校验失败")
	}

	if err := Validate([]byte("PREF")); err == nil {
		t.Fatal("截断文件应当校验失败")
	}
}

func TestEnsureValueAndStringSectionOrder(t *testing.T) {
	out := buildTestPrefBlob(t)
	var err error
	if out, err = EnsureValue(out, "extra_bool", KindBool, 1); err != nil {
		t.Fatalf("追加 bool 失败: %v", err)
	}
	if out, err = EnsureValue(out, "extra_int", KindInt, 120); err != nil {
		t.Fatalf("追加 int 失败: %v", err)
	}
	if out, err = EnsureValue(out, "extra_float", KindFloat, math.Float32bits(0.75)); err != nil {
		t.Fatalf("追加 float 失败: %v", err)
	}
	if out, err = EnsureString(out, "extra_str", "Ultra"); err != nil {
		t.Fatalf("追加 string 失败: %v", err)
	}
	if err := Validate(out); err != nil {
		t.Fatalf("追加后校验失败: %v", err)
	}
	if c, want := prefCounts(out), [kindCount]uint32{2, 2, 1, 2}; c != want {
		t.Fatalf("段计数异常: got=%v want=%v", c, want)
	}

	base := int(prefU32(out, prefStringsBase))
	var keys []string
	for pos := prefEntries; pos+prefPairSize <= base; pos += prefPairSize {
		name, err := prefCString(out, base+int(prefU32(out, pos)))
		if err != nil {
			t.Fatalf("读取键名失败: %v", err)
		}
		keys = append(keys, name)
	}
	wantOrder := []string{
		KeyFullscreen, "extra_bool",
		KeyQualityFps, "extra_int",
		"extra_float",
		KeyQualityMode, "extra_str",
	}
	if strings.Join(keys, ",") != strings.Join(wantOrder, ",") {
		t.Fatalf("段内顺序错误: got=%v want=%v", keys, wantOrder)
	}
}

func TestApplyGameSettings(t *testing.T) {
	orig := buildTestPrefBlob(t)

	// 无设置请求：直接原样返回
	same, err := ApplyGameSettings(orig, "", "", 0)
	if err != nil {
		t.Fatalf("空设置不应报错: %v", err)
	}
	if !bytes.Equal(same, orig) {
		t.Fatal("空设置不应修改数据")
	}

	// 窗口模式 + 修改帧率 + 新画质字符串
	winOut, err := ApplyGameSettings(orig, "window", "Presentation", 60)
	if err != nil {
		t.Fatalf("应用窗口设置失败: %v", err)
	}
	if v, _ := ReadValue(winOut, KeyFullscreen); v != 0 {
		t.Fatalf("window 应写入 0, got=%d", v)
	}
	if v, _ := ReadValue(winOut, KeyQualityFps); v != 60 {
		t.Fatalf("fps 应写入 60, got=%d", v)
	}
	if s, _ := ReadString(winOut, KeyQualityMode); s != "Presentation" {
		t.Fatalf("quality_mode 异常: got=%q", s)
	}

	// 全屏模式 + 不触碰其它键 + 复用已有字符串
	fullOut, err := ApplyGameSettings(winOut, "fullscreen", "LowPower", 0)
	if err != nil {
		t.Fatalf("应用全屏设置失败: %v", err)
	}
	if v, _ := ReadValue(fullOut, KeyFullscreen); v != 1 {
		t.Fatalf("fullscreen 应写入 1, got=%d", v)
	}
	if v, _ := ReadValue(fullOut, KeyQualityFps); v != 60 {
		t.Fatalf("fps<=0 不应修改原值, got=%d", v)
	}
	if s, _ := ReadString(fullOut, KeyQualityMode); s != "LowPower" {
		t.Fatalf("quality_mode 应复用为 LowPower, got=%q", s)
	}

	// 空字符串 displayMode 不应写入缺失的 fullscreen 键，同时 "High" 自动规范化为 "HighQuality"
	empty := buildEmptyPrefBlob(t)
	partial, err := ApplyGameSettings(empty, "", "High", 90)
	if err != nil {
		t.Fatalf("缺键补插失败: %v", err)
	}
	if _, err := ReadValue(partial, KeyFullscreen); err == nil {
		t.Fatal("displayMode 为空时不应新增 fullscreen 键")
	}
	if v, err := ReadValue(partial, KeyQualityFps); err != nil || v != 90 {
		t.Fatalf("缺失 fps 键应被插入为 90: v=%d err=%v", v, err)
	}
	if s, err := ReadString(partial, KeyQualityMode); err != nil || s != "HighQuality" {
		t.Fatalf("缺失 quality_mode 键应规范化并插入为 HighQuality: s=%q err=%v", s, err)
	}

	// 零条目补全所有键
	inserted, err := ApplyGameSettings(empty, "window", "LowPower", 45)
	if err != nil {
		t.Fatalf("零条目补插全部键失败: %v", err)
	}
	if v, _ := ReadValue(inserted, KeyFullscreen); v != 0 {
		t.Fatalf("插入后 fullscreen 应为 0, got=%d", v)
	}
	if v, _ := ReadValue(inserted, KeyQualityFps); v != 45 {
		t.Fatalf("插入后 fps 应为 45, got=%d", v)
	}
	if s, _ := ReadString(inserted, KeyQualityMode); s != "LowPower" {
		t.Fatalf("插入后 quality_mode 应为 LowPower, got=%q", s)
	}
}

func TestPrepareMirrorPrefs(t *testing.T) {
	tmp := t.TempDir()
	appDataDir := filepath.Join(tmp, "appdata_home")
	mirrorDir := filepath.Join(tmp, "mirror")
	t.Setenv("APPDATA", appDataDir)

	target := filepath.Join(mirrorDir, "appdata", "ThatGameCompany", "com.tgc.sky.win", "preferences.sav")

	// 1. 镜像与 APPDATA 均不存在时静默返回
	PrepareMirrorPrefs(mirrorDir, "window", "Presentation", 60)
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Fatalf("双方均不存在时不应创建目标文件, err=%v", err)
	}

	// 2. 无设置请求时为 no-op，即使 APPDATA 存在也不拷贝
	sysSav := filepath.Join(appDataDir, "ThatGameCompany", "com.tgc.sky.win", "preferences.sav")
	if err := os.MkdirAll(filepath.Dir(sysSav), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(sysSav, buildTestPrefBlob(t), 0o644); err != nil {
		t.Fatal(err)
	}
	PrepareMirrorPrefs(mirrorDir, "", "", 0)
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Fatalf("空设置请求不应拷贝目标文件, err=%v", err)
	}

	// 3. 目标缺失但 APPDATA 存在：拷贝并应用设置
	PrepareMirrorPrefs(mirrorDir, "window", "Presentation", 60)
	gotBytes, err := os.ReadFile(target)
	if err != nil {
		t.Fatalf("读取预写后的目标文件失败: %v", err)
	}
	if v, _ := ReadValue(gotBytes, KeyFullscreen); v != 0 {
		t.Fatalf("拷贝预写后 fullscreen 应为 0, got=%d", v)
	}
	if v, _ := ReadValue(gotBytes, KeyQualityFps); v != 60 {
		t.Fatalf("拷贝预写后 fps 应为 60, got=%d", v)
	}
	if s, _ := ReadString(gotBytes, KeyQualityMode); s != "Presentation" {
		t.Fatalf("拷贝预写后 quality_mode 应为 Presentation, got=%q", s)
	}
	if _, err := os.Stat(target + ".tmp"); !os.IsNotExist(err) {
		t.Fatalf("原子写回后不应残留 .tmp 文件, err=%v", err)
	}

	// 4. 目标已存在且设置未变更：不应被 APPDATA 覆盖或无谓重写
	if err := os.WriteFile(sysSav, []byte("broken"), 0o644); err != nil {
		t.Fatal(err)
	}
	PrepareMirrorPrefs(mirrorDir, "window", "Presentation", 60)
	afterBytes, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(afterBytes, gotBytes) {
		t.Fatal("目标已存在时不应被 APPDATA 覆盖")
	}

	// 5. 目标已存在且修改为 fullscreen
	PrepareMirrorPrefs(mirrorDir, "fullscreen", "", 0)
	updated, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	if v, _ := ReadValue(updated, KeyFullscreen); v != 1 {
		t.Fatalf("再次预写后 fullscreen 应改为 1, got=%d", v)
	}
}

func TestNormalizeQualityMode(t *testing.T) {
	cases := map[string]string{
		"":             "",
		"LowPower":     "LowPower",
		"low":          "LowPower",
		"Performance":  "LowPower",
		"Default":      "Default",
		"Balanced":     "Default",
		"High":         "HighQuality",
		"HighQuality":  "HighQuality",
		"Presentation": "Presentation",
		"ultra":        "Presentation",
	}
	for in, want := range cases {
		if got := NormalizeQualityMode(in); got != want {
			t.Fatalf("NormalizeQualityMode(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestPrepareSystemPrefsAndMergeBatch(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "ThatGameCompany", "com.tgc.sky.win", "preferences.sav")

	// 1. 系统文件尚不存在时应基于空 PREF v2 模板创建并写入
	PrepareSystemPrefs(root, "window", "High", 60)
	raw, err := os.ReadFile(target)
	if err != nil {
		t.Fatalf("首次预写系统设置应创建文件: %v", err)
	}
	if v, _ := ReadValue(raw, KeyFullscreen); v != 0 {
		t.Fatalf("fullscreen 应为 0, got=%d", v)
	}
	if s, _ := ReadString(raw, KeyQualityMode); s != "HighQuality" {
		t.Fatalf("quality_mode 应为 HighQuality, got=%q", s)
	}
	if v, _ := ReadValue(raw, KeyQualityFps); v != 60 {
		t.Fatalf("quality_fps 应为 60, got=%d", v)
	}

	// 2. 已有文件时应保留原有其他键值并覆盖目标字段
	withExtra, err := EnsureString(raw, "user_id_preference", "test-uuid")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, withExtra, 0o644); err != nil {
		t.Fatal(err)
	}
	PrepareSystemPrefs(root, "", "LowPower", 30)
	raw2, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	if uid, _ := ReadString(raw2, "user_id_preference"); uid != "test-uuid" {
		t.Fatalf("原有键 user_id_preference 被破坏: %q", uid)
	}
	if v, _ := ReadValue(raw2, KeyFullscreen); v != 0 {
		t.Fatalf("未传 displayMode 时应保留 fullscreen=0, got=%d", v)
	}
	if s, _ := ReadString(raw2, KeyQualityMode); s != "LowPower" {
		t.Fatalf("quality_mode 应更新为 LowPower, got=%q", s)
	}
	if v, _ := ReadValue(raw2, KeyQualityFps); v != 30 {
		t.Fatalf("quality_fps 应更新为 30, got=%d", v)
	}

	// 3. 批量合并冲突检测
	d, q, fps, conflict := mergeBatchPrefs([]LaunchSpec{
		{DisplayMode: "window", QualityMode: "High", QualityFps: 60},
		{DisplayMode: "window", QualityMode: "LowPower", QualityFps: 30},
	})
	if d != "window" || q != "HighQuality" || fps != 60 || !conflict {
		t.Fatalf("mergeBatchPrefs 结果异常: d=%q q=%q fps=%d conflict=%v", d, q, fps, conflict)
	}
}
