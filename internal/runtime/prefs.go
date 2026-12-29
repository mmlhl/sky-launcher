// @summary TGC PREF v2 二进制设置文件解析、画质档位规范化、补丁修改与系统/镜像预写
package runtime

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"sky-launcher/internal/platform/win"
)

// 游戏设置关键字段与 PREF v2 二进制头布局常量。
const (
	KeyFullscreen  = "kUserPreference_Fullscreen" // 0 = 窗口模式，1 = 全屏
	KeyQualityFps  = "quality_fps"                // 整数帧率（如 30 / 60 / 120）
	KeyQualityMode = "quality_mode"               // 字符串画质档位（LowPower / Default / HighQuality / Presentation）

	prefMagic       = "PREF"
	prefVersion     = 2
	prefCountsBase  = 8  // bool/int/float/string 四段计数偏移（8/12/16/20）
	prefStringsBase = 24 // u32 字符串区起点偏移
	prefEntries     = 28 // 键值对区起点
	prefPairSize    = 8
)

// Kind 表示 PREF 条目的值类型，文件按 bool -> int -> float -> string 顺序分段存放。
type Kind int

const (
	KindBool   Kind = iota // 布尔：u32 0/1
	KindInt                // 整数：u32
	KindFloat              // 浮点：IEEE 754 位模式
	KindString             // 字符串：相对 stringsBase 偏移
	kindCount  = 4
)

func prefU32(b []byte, off int) uint32       { return binary.LittleEndian.Uint32(b[off:]) }
func putPrefU32(b []byte, off int, v uint32) { binary.LittleEndian.PutUint32(b[off:], v) }

func prefCString(b []byte, off int) (string, error) {
	if off < 0 || off >= len(b) {
		return "", fmt.Errorf("字符串偏移越界: %d", off)
	}
	if n := bytes.IndexByte(b[off:], 0); n >= 0 {
		return string(b[off : off+n]), nil
	}
	return "", fmt.Errorf("字符串缺少 NUL 结尾: %d", off)
}

func prefCounts(data []byte) [kindCount]uint32 {
	return [kindCount]uint32{prefU32(data, 8), prefU32(data, 12), prefU32(data, 16), prefU32(data, 20)}
}

func findPrefPair(data []byte, key string) (int, error) {
	if len(data) < prefEntries+prefPairSize || string(data[:4]) != prefMagic {
		return 0, errors.New("不是有效的 PREF 格式")
	}
	base := int(prefU32(data, prefStringsBase))
	if base <= prefEntries || base > len(data) {
		return 0, fmt.Errorf("字符串区起点异常: %d", base)
	}
	for pos := prefEntries; pos+prefPairSize <= base; pos += prefPairSize {
		if name, err := prefCString(data, base+int(prefU32(data, pos))); err == nil && name == key {
			return pos + 4, nil
		}
	}
	return 0, fmt.Errorf("键 %s 不存在", key)
}

// Validate 校验 PREF v2 文件头、版本、字符串区起点与各段槽位计数是否自洽。
func Validate(data []byte) error {
	if len(data) < prefEntries || string(data[:4]) != prefMagic {
		return errors.New("不是有效的 PREF 格式")
	}
	if ver := prefU32(data, 4); ver != prefVersion {
		return fmt.Errorf("不支持的 PREF 版本: %d", ver)
	}
	base := int(prefU32(data, prefStringsBase))
	if base < prefEntries || base > len(data) || (base-prefEntries)%prefPairSize != 0 {
		return fmt.Errorf("字符串区起点异常: %d", base)
	}
	c := prefCounts(data)
	if slots, used := (base-prefEntries)/prefPairSize, int(c[0]+c[1]+c[2]+c[3]); slots != used {
		return fmt.Errorf("头部计数合计 %d 与实际槽位 %d 不符", used, slots)
	}
	return nil
}

// ReadValue 读取数值键（bool / int / float 位）的当前值。
func ReadValue(data []byte, key string) (uint32, error) {
	off, err := findPrefPair(data, key)
	if err != nil {
		return 0, err
	}
	return prefU32(data, off), nil
}

// ReadString 读取字符串键的当前值。
func ReadString(data []byte, key string) (string, error) {
	off, err := findPrefPair(data, key)
	if err != nil {
		return "", err
	}
	return prefCString(data, int(prefU32(data, prefStringsBase))+int(prefU32(data, off)))
}

// ensurePrefSlot 获取键的值字段偏移；缺失时在指定类型段末插入新记录并递增计数。
func ensurePrefSlot(data []byte, key string, kind Kind) ([]byte, int, error) {
	if off, err := findPrefPair(data, key); err == nil {
		return append([]byte(nil), data...), off, nil
	}
	if err := Validate(data); err != nil {
		return nil, 0, err
	}
	if kind < KindBool || kind > KindString {
		return nil, 0, fmt.Errorf("无效字段类型: %d", kind)
	}
	c := prefCounts(data)
	at := prefEntries
	for i := 0; i <= int(kind); i++ {
		at += prefPairSize * int(c[i])
	}
	newBase := int(prefU32(data, prefStringsBase)) + prefPairSize
	out := make([]byte, 0, len(data)+prefPairSize+len(key)+1)
	out = append(out, data[:at]...)
	out = append(out, make([]byte, prefPairSize)...)
	out = append(out, data[at:]...)
	putPrefU32(out, prefStringsBase, uint32(newBase))
	putPrefU32(out, prefCountsBase+4*int(kind), c[kind]+1)
	keyRel := len(out) - newBase
	out = append(out, append([]byte(key), 0)...)
	putPrefU32(out, at, uint32(keyRel))
	return out, at + 4, nil
}

// EnsureValue 确保数值键存在：已有则就地改值，缺失则插入对应类型段末。
func EnsureValue(data []byte, key string, kind Kind, value uint32) ([]byte, error) {
	out, valOff, err := ensurePrefSlot(data, key, kind)
	if err != nil {
		return nil, err
	}
	putPrefU32(out, valOff, value)
	return out, nil
}

// EnsureString 确保字符串键存在：优先复用字符串区同值串，不存在则尾部追加。
func EnsureString(data []byte, key, value string) ([]byte, error) {
	out, valOff, err := ensurePrefSlot(data, key, KindString)
	if err != nil {
		return nil, err
	}
	base := int(prefU32(out, prefStringsBase))
	for rel := 0; rel < len(out)-base; {
		s, err := prefCString(out, base+rel)
		if err != nil {
			break
		}
		if s == value {
			putPrefU32(out, valOff, uint32(rel))
			return out, nil
		}
		rel += len(s) + 1
	}
	valRel := len(out) - base
	out = append(out, append([]byte(value), 0)...)
	putPrefU32(out, valOff, uint32(valRel))
	return out, nil
}

// NormalizeQualityMode 将历史或前端别名规范化为 Sky.exe 实际识别的画质字符串。
func NormalizeQualityMode(mode string) string {
	s := strings.TrimSpace(mode)
	if s == "" {
		return ""
	}
	switch strings.ToLower(s) {
	case "lowpower", "low", "performance":
		return "LowPower"
	case "default", "balanced":
		return "Default"
	case "highquality", "high":
		return "HighQuality"
	case "presentation", "ultra":
		return "Presentation"
	default:
		return s
	}
}

// EmptyPrefBlob 构造合法的空 PREF v2 二进制模板，供首次安装无旧设置文件时初始化。
func EmptyPrefBlob() []byte {
	b := append([]byte(nil), prefMagic...)
	for _, v := range []uint32{prefVersion, 0, 0, 0, 0, prefEntries} {
		b = binary.LittleEndian.AppendUint32(b, v)
	}
	return b
}

// ApplyGameSettings 将显示模式、画质档位与帧率写入 PREF 数据，未请求任何项时原样返回。
func ApplyGameSettings(data []byte, displayMode, qualityMode string, qualityFps int) ([]byte, error) {
	qualityMode = NormalizeQualityMode(qualityMode)
	if displayMode == "" && qualityMode == "" && qualityFps <= 0 {
		return data, nil
	}
	out, err := data, error(nil)
	switch displayMode {
	case "window":
		out, err = EnsureValue(out, KeyFullscreen, KindBool, 0)
	case "fullscreen":
		out, err = EnsureValue(out, KeyFullscreen, KindBool, 1)
	case "":
	default:
		return nil, fmt.Errorf("未知显示模式: %s", displayMode)
	}
	if err != nil {
		return nil, err
	}
	if qualityFps > 0 {
		if out, err = EnsureValue(out, KeyQualityFps, KindInt, uint32(qualityFps)); err != nil {
			return nil, err
		}
	}
	if qualityMode != "" {
		if out, err = EnsureString(out, KeyQualityMode, qualityMode); err != nil {
			return nil, err
		}
	}
	if err := Validate(out); err != nil {
		return nil, fmt.Errorf("写入后结构校验失败: %w", err)
	}
	return out, nil
}

// PrepareSystemPrefs 在游戏启动前预写 Sky.exe 实际读写的系统 Roaming AppData preferences.sav。
// Sky.exe 通过 SHGetFolderPathA(CSIDL_APPDATA) 读取该文件（忽略 APPDATA 环境变量），
// 因此无论是否开启免 Steam，都必须直接更新该文件以使画质、帧率与显示模式生效。
func PrepareSystemPrefs(appDataRoot, displayMode, qualityMode string, qualityFps int) {
	qualityMode = NormalizeQualityMode(qualityMode)
	if displayMode == "" && qualityMode == "" && qualityFps <= 0 {
		return
	}
	if strings.TrimSpace(appDataRoot) == "" {
		appDataRoot = win.RoamingAppDataDir()
	}
	if appDataRoot == "" {
		return
	}
	target := filepath.Join(appDataRoot, "ThatGameCompany", "com.tgc.sky.win", "preferences.sav")
	raw, err := os.ReadFile(target)
	created := false
	if errors.Is(err, os.ErrNotExist) {
		raw = EmptyPrefBlob()
		created = true
	} else if err != nil {
		win.Logf("[prefs] 读取系统游戏设置失败 %s: %v", target, err)
		return
	}
	patched, err := ApplyGameSettings(raw, displayMode, qualityMode, qualityFps)
	if err != nil {
		win.Logf("[prefs] 应用系统游戏设置失败 %s: %v", target, err)
		return
	}
	if created || !bytes.Equal(raw, patched) {
		if err := writeFileAtomic(target, patched); err != nil {
			win.Logf("[prefs] 写回系统游戏设置失败 %s: %v", target, err)
			return
		}
		win.Logf("[prefs] 已应用游戏设置 display=%q quality=%q fps=%d", displayMode, qualityMode, qualityFps)
	}
}

// mergeBatchPrefs 合并同一批次并发冷启动实例的画面偏好；存在多槽差异时以首个非空值为准并标记冲突。
func mergeBatchPrefs(specs []LaunchSpec) (displayMode, qualityMode string, qualityFps int, conflict bool) {
	for _, sp := range specs {
		if d := strings.TrimSpace(sp.DisplayMode); d != "" {
			if displayMode == "" {
				displayMode = d
			} else if displayMode != d {
				conflict = true
			}
		}
		if q := NormalizeQualityMode(sp.QualityMode); q != "" {
			if qualityMode == "" {
				qualityMode = q
			} else if qualityMode != q {
				conflict = true
			}
		}
		if sp.QualityFps > 0 {
			if qualityFps == 0 {
				qualityFps = sp.QualityFps
			} else if qualityFps != sp.QualityFps {
				conflict = true
			}
		}
	}
	return displayMode, qualityMode, qualityFps, conflict
}

// PrepareMirrorPrefs 在游戏启动前预写镜像隔离目录中的 preferences.sav；出错仅记日志不阻断启动。
func PrepareMirrorPrefs(mirrorDir, displayMode, qualityMode string, qualityFps int) {
	qualityMode = NormalizeQualityMode(qualityMode)
	if displayMode == "" && qualityMode == "" && qualityFps <= 0 {
		return
	}
	target := filepath.Join(mirrorDir, "appdata", "ThatGameCompany", "com.tgc.sky.win", "preferences.sav")
	raw, err := os.ReadFile(target)
	fromSystem := false
	if errors.Is(err, os.ErrNotExist) {
		appData := os.Getenv("APPDATA")
		if appData == "" {
			appData = win.RoamingAppDataDir()
		}
		if appData == "" {
			return
		}
		src := filepath.Join(appData, "ThatGameCompany", "com.tgc.sky.win", "preferences.sav")
		if raw, err = os.ReadFile(src); err != nil {
			if !errors.Is(err, os.ErrNotExist) {
				win.Logf("[prefs] 读取系统默认设置失败 %s: %v", src, err)
			}
			return
		}
		fromSystem = true
	} else if err != nil {
		win.Logf("[prefs] 读取镜像设置失败 %s: %v", target, err)
		return
	}
	patched, err := ApplyGameSettings(raw, displayMode, qualityMode, qualityFps)
	if err != nil {
		win.Logf("[prefs] 应用游戏设置失败 %s: %v", target, err)
		return
	}
	if fromSystem || !bytes.Equal(raw, patched) {
		if err := writeFileAtomic(target, patched); err != nil {
			win.Logf("[prefs] 写回镜像设置失败 %s: %v", target, err)
		}
	}
}

func writeFileAtomic(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}
