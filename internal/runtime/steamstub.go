// @summary 纯 Go PE 补丁器：基于原版 steam_api64.dll 追加 .stub 实现无 Steam 兜底与游戏语言继承
package runtime

import (
	"bytes"
	"crypto/sha256"
	"debug/pe"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"sky-launcher/internal/platform/win"
)

var reACFSteamLang = regexp.MustCompile(`(?i)"language"\s+"([a-z]+)"`)

var supportedSteamLanguages = map[string]bool{
	"schinese":   true,
	"tchinese":   true,
	"english":    true,
	"japanese":   true,
	"koreana":    true,
	"french":     true,
	"german":     true,
	"spanish":    true,
	"latam":      true,
	"portuguese": true,
	"brazilian":  true,
	"russian":    true,
	"italian":    true,
	"indonesian": true,
	"vietnamese": true,
	"thai":       true,
}

// NormalizeSteamLanguage 规范化用户手动指定的免 Steam 游戏语言（空串表示自动探测，无效值回退为空串）。
func NormalizeSteamLanguage(lang string) string {
	v := sanitizeSteamLanguageRaw(lang)
	if v == "" || !supportedSteamLanguages[v] {
		return ""
	}
	return v
}

// ResolveSteamLanguage 按优先级解析免 Steam 桩应向游戏返回的标准 Steam 语言名：
// 0) 用户在设置中显式指定的 explicitLang；
// 1) Steam 游戏清单 appmanifest_2325290.acf 中的专属语言设置；
// 2) 本机 Steam 注册表 HKCU\Software\Valve\Steam\Language；
// 3) 启动器语言 localeHint 或 Windows 系统 UI 语言映射；
// 4) 兜底 "english"。
func ResolveSteamLanguage(gameDir, explicitLang, localeHint string) string {
	if lang := NormalizeSteamLanguage(explicitLang); lang != "" {
		return lang
	}
	if lang := detectACFSteamLanguage(gameDir); lang != "" {
		return lang
	}
	if lang := sanitizeSteamLanguageRaw(win.DetectSteamLanguage()); lang != "" {
		return lang
	}
	if lang := mapLocaleToSteamLanguage(localeHint); lang != "" {
		return lang
	}
	if lang := mapLocaleToSteamLanguage(win.SystemUILocale()); lang != "" {
		return lang
	}
	return "english"
}

func detectACFSteamLanguage(gameDir string) string {
	if strings.TrimSpace(gameDir) == "" {
		return ""
	}
	acfPath := filepath.Join(filepath.Clean(gameDir), "..", "..", "appmanifest_2325290.acf")
	raw, err := os.ReadFile(acfPath)
	if err != nil {
		return ""
	}
	m := reACFSteamLang.FindStringSubmatch(string(raw))
	if len(m) < 2 {
		return ""
	}
	return sanitizeSteamLanguageRaw(m[1])
}

func mapLocaleToSteamLanguage(locale string) string {
	tag := strings.ToLower(strings.TrimSpace(strings.ReplaceAll(locale, "_", "-")))
	if tag == "" {
		return ""
	}
	switch {
	case strings.HasPrefix(tag, "zh-tw"), strings.HasPrefix(tag, "zh-hk"), strings.HasPrefix(tag, "zh-mo"), strings.HasPrefix(tag, "zh-hant"):
		return "tchinese"
	case strings.HasPrefix(tag, "zh"):
		return "schinese"
	case strings.HasPrefix(tag, "ja"):
		return "japanese"
	case strings.HasPrefix(tag, "ko"):
		return "koreana"
	case strings.HasPrefix(tag, "fr"):
		return "french"
	case strings.HasPrefix(tag, "de"):
		return "german"
	case strings.HasPrefix(tag, "it"):
		return "italian"
	case strings.HasPrefix(tag, "id"):
		return "indonesian"
	case strings.HasPrefix(tag, "ru"):
		return "russian"
	case strings.HasPrefix(tag, "vi"):
		return "vietnamese"
	case strings.HasPrefix(tag, "th"):
		return "thai"
	case strings.HasPrefix(tag, "pt-br"):
		return "brazilian"
	case strings.HasPrefix(tag, "pt"):
		return "portuguese"
	case strings.HasPrefix(tag, "es-419"), strings.HasPrefix(tag, "es-mx"), strings.HasPrefix(tag, "es-ar"), strings.HasPrefix(tag, "es-co"):
		return "latam"
	case strings.HasPrefix(tag, "es"):
		return "spanish"
	case strings.HasPrefix(tag, "en"):
		return "english"
	default:
		return ""
	}
}

func sanitizeSteamLanguageRaw(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	if s == "" || len(s) > 32 {
		return ""
	}
	for i := 0; i < len(s); i++ {
		if s[i] < 'a' || s[i] > 'z' {
			return ""
		}
	}
	return s
}

func sanitizeSteamLanguage(s string) string {
	if v := sanitizeSteamLanguageRaw(s); v != "" {
		return v
	}
	return "english"
}

// EnsureCachedStub 按原版 steam_api64.dll SHA-256 与目标 Steam 语言缓存或生成 .stub 补丁 DLL。
func EnsureCachedStub(origDLL, cacheDir, steamLang string) (string, error) {
	raw, err := os.ReadFile(origDLL)
	if err != nil {
		return "", err
	}
	lang := sanitizeSteamLanguage(steamLang)
	sum := sha256.Sum256(raw)
	tag := hex.EncodeToString(sum[:8])
	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		return "", err
	}
	outPath := filepath.Join(cacheDir, "steam_stub_"+tag+"_"+lang+".dll")
	if info, err := os.Stat(outPath); err == nil && info.Size() > 0 {
		return outPath, nil
	}
	if err := BuildSteamStubDLL(origDLL, outPath, lang); err != nil {
		return "", err
	}
	return outPath, nil
}

// BuildSteamStubDLL 读取原版 steam_api64.dll 并在尾部追加 .stub 节区与 0xA8 回调触发器。
func BuildSteamStubDLL(origPath, outPath, steamLang string) error {
	orig, err := os.ReadFile(origPath)
	if err != nil {
		return err
	}
	pf, err := pe.NewFile(bytes.NewReader(orig))
	if err != nil {
		return fmt.Errorf("解析 PE 失败: %w", err)
	}
	defer pf.Close()
	if len(pf.Sections) == 0 {
		return errors.New("PE 节区为空")
	}

	lastSec := pf.Sections[len(pf.Sections)-1]
	stubRVA := alignUp(lastSec.VirtualAddress+lastSec.VirtualSize, 0x1000)
	stubRawOff := alignUp(lastSec.Offset+lastSec.Size, 0x200)

	eLfanew := binary.LittleEndian.Uint32(orig[0x3C:])
	numSec := binary.LittleEndian.Uint16(orig[eLfanew+6:])
	optSz := binary.LittleEndian.Uint16(orig[eLfanew+20:])
	secTblEnd := eLfanew + 24 + uint32(optSz) + uint32(numSec)*40
	sizeOfHdrs := binary.LittleEndian.Uint32(orig[eLfanew+24+60:])
	if secTblEnd+40 > sizeOfHdrs {
		return errors.New("PE 节表空间不足以追加 .stub")
	}

	expRVA, err := parseExportRVAs(pf, orig)
	if err != nil {
		return err
	}
	off875E, ok := rvaToOffset(pf, 0x875E)
	if !ok || !bytes.Equal(orig[off875E:off875E+3], []byte{0x48, 0x8B, 0x05}) {
		return errors.New("steam_api64.dll 0x875E 特征不匹配")
	}
	dispCnt := int32(binary.LittleEndian.Uint32(orig[off875E+3:]))
	rvaInitCounter := uint32(int32(0x875E+7) + dispCnt)
	if rvaInitCounter != 0x457F0 {
		return fmt.Errorf("g_steamInitCounter RVA 异常: 0x%X", rvaInitCounter)
	}
	off884B, ok := rvaToOffset(pf, 0x884B)
	if !ok || (!bytes.Equal(orig[off884B:off884B+3], []byte{0x4C, 0x8B, 0xC2}) && !bytes.Equal(orig[off884B:off884B+3], []byte{0x49, 0x89, 0xD0})) {
		return errors.New("steam_api64.dll 0x884B 特征不匹配")
	}

	out := make([]byte, stubRawOff)
	copy(out, orig)
	stub := buildStubSection(stubRVA, rvaInitCounter, steamLang)

	patchBytes := func(rva uint32, b []byte) error {
		off, ok := rvaToOffset(pf, rva)
		if !ok || int(off)+len(b) > len(out) {
			return fmt.Errorf("补丁 RVA 0x%X 越界", rva)
		}
		copy(out[off:], b)
		return nil
	}
	patchJmp := func(src, dst uint32) error {
		buf := make([]byte, 5)
		buf[0] = 0xE9
		binary.LittleEndian.PutUint32(buf[1:], uint32(int32(dst)-int32(src+5)))
		return patchBytes(src, buf)
	}

	if err := patchJmp(0x6B90, stub.rvaInit); err != nil {
		return err
	}
	if err := patchJmp(0x884B, stub.rvaFindUser); err != nil {
		return err
	}
	for _, item := range []struct {
		name string
		code []byte
	}{
		{"SteamAPI_GetHSteamPipe", []byte{0xB8, 0x01, 0x00, 0x00, 0x00, 0xC3}},
		{"SteamAPI_GetHSteamUser", []byte{0xB8, 0x01, 0x00, 0x00, 0x00, 0xC3}},
		{"SteamAPI_RestartAppIfNecessary", []byte{0x31, 0xC0, 0xC3}},
		{"SteamAPI_Shutdown", []byte{0xC3}},
	} {
		rva, ok := expRVA[item.name]
		if !ok {
			return fmt.Errorf("缺少导出 %s", item.name)
		}
		if err := patchBytes(rva, item.code); err != nil {
			return err
		}
	}
	for _, jmpExp := range []struct {
		name string
		dst  uint32
	}{
		{"SteamAPI_RegisterCallback", stub.rvaRegCB},
		{"SteamAPI_UnregisterCallback", stub.rvaUnregCB},
		{"SteamAPI_RunCallbacks", stub.rvaRunCB},
	} {
		rva, ok := expRVA[jmpExp.name]
		if !ok {
			return fmt.Errorf("缺少导出 %s", jmpExp.name)
		}
		if err := patchJmp(rva, jmpExp.dst); err != nil {
			return err
		}
	}

	binary.LittleEndian.PutUint16(out[eLfanew+6:], numSec+1)
	binary.LittleEndian.PutUint32(out[eLfanew+24+56:], stubRVA+stubSectionSize)
	binary.LittleEndian.PutUint32(out[eLfanew+24+64:], 0)
	binary.LittleEndian.PutUint64(out[eLfanew+24+144:], 0)

	copy(out[secTblEnd:], ".stub\x00\x00\x00")
	binary.LittleEndian.PutUint32(out[secTblEnd+8:], stubSectionSize)
	binary.LittleEndian.PutUint32(out[secTblEnd+12:], stubRVA)
	binary.LittleEndian.PutUint32(out[secTblEnd+16:], stubSectionSize)
	binary.LittleEndian.PutUint32(out[secTblEnd+20:], stubRawOff)
	binary.LittleEndian.PutUint32(out[secTblEnd+36:], 0xE0000060)

	out = append(out, stub.data...)
	return os.WriteFile(outPath, out, 0o644)
}

func alignUp(v, a uint32) uint32 { return (v + a - 1) &^ (a - 1) }

func rvaToOffset(pf *pe.File, rva uint32) (uint32, bool) {
	for _, s := range pf.Sections {
		sz := max(s.VirtualSize, s.Size)
		if rva >= s.VirtualAddress && rva < s.VirtualAddress+sz {
			return s.Offset + (rva - s.VirtualAddress), true
		}
	}
	return 0, false
}

func parseExportRVAs(pf *pe.File, raw []byte) (map[string]uint32, error) {
	oh, ok := pf.OptionalHeader.(*pe.OptionalHeader64)
	if !ok || len(oh.DataDirectory) == 0 || oh.DataDirectory[0].VirtualAddress == 0 {
		return nil, errors.New("未找到 PE 导出表")
	}
	dirOff, ok := rvaToOffset(pf, oh.DataDirectory[0].VirtualAddress)
	if !ok {
		return nil, errors.New("导出表 RVA 无法映射")
	}
	numNames := binary.LittleEndian.Uint32(raw[dirOff+24:])
	addrFuncsOff, ok1 := rvaToOffset(pf, binary.LittleEndian.Uint32(raw[dirOff+28:]))
	addrNamesOff, ok2 := rvaToOffset(pf, binary.LittleEndian.Uint32(raw[dirOff+32:]))
	addrOrdsOff, ok3 := rvaToOffset(pf, binary.LittleEndian.Uint32(raw[dirOff+36:]))
	if !ok1 || !ok2 || !ok3 {
		return nil, errors.New("导出子表 RVA 无法映射")
	}
	out := make(map[string]uint32, numNames)
	for i := uint32(0); i < numNames; i++ {
		nameRVA := binary.LittleEndian.Uint32(raw[addrNamesOff+i*4:])
		nameOff, ok := rvaToOffset(pf, nameRVA)
		if !ok {
			continue
		}
		end := bytes.IndexByte(raw[nameOff:], 0)
		if end <= 0 {
			continue
		}
		ord := binary.LittleEndian.Uint16(raw[addrOrdsOff+i*2:])
		fnRVA := binary.LittleEndian.Uint32(raw[addrFuncsOff+uint32(ord)*4:])
		out[string(raw[nameOff:nameOff+uint32(end)])] = fnRVA
	}
	return out, nil
}
