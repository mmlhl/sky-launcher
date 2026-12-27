// @summary 后端嵌入式多语言字典、语言规范化与回退翻译器
package i18n

import (
	"embed"
	"encoding/json"
	"fmt"
	"path"
	"sort"
	"strings"
)

// DefaultLocale 定义默认回退语言。
const DefaultLocale = "zh-CN"

//go:embed locales/*.json
var localeFS embed.FS

var catalogs = loadCatalogs()

func loadCatalogs() map[string]map[string]string {
	out := make(map[string]map[string]string)
	entries, err := localeFS.ReadDir("locales")
	if err != nil {
		return out
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		raw, err := localeFS.ReadFile(path.Join("locales", e.Name()))
		if err != nil {
			continue
		}
		var m map[string]string
		if err := json.Unmarshal(raw, &m); err != nil {
			continue
		}
		lang := strings.TrimSuffix(e.Name(), ".json")
		out[lang] = m
	}
	return out
}

// SupportedLocales 返回已排序的支持语言列表。
func SupportedLocales() []string {
	out := make([]string, 0, len(catalogs))
	for k := range catalogs {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// NormalizeLocale 将传入语言标签（如 Accept-Language 或 BCP 47）规范化为受支持的语言标识。
// 优先精确匹配，其次按主语种前缀（如 zh-TW/en-GB/ja）匹配已加载词典，均未命中时回退 DefaultLocale。
func NormalizeLocale(tag string) string {
	clean := strings.TrimSpace(strings.Split(tag, ",")[0])
	clean = strings.Split(clean, ";")[0]
	low := strings.ToLower(strings.TrimSpace(strings.ReplaceAll(clean, "_", "-")))
	if low == "" {
		return DefaultLocale
	}
	supported := SupportedLocales()
	for _, k := range supported {
		if strings.ToLower(k) == low {
			return k
		}
	}
	primary := strings.Split(low, "-")[0]
	for _, k := range supported {
		if strings.Split(strings.ToLower(k), "-")[0] == primary {
			return k
		}
	}
	return DefaultLocale
}

// T 按指定语言翻译 key；缺失时回退至 DefaultLocale，再缺失则返回 key 本身。
func T(locale, key string, args ...any) string {
	norm := NormalizeLocale(locale)
	msg, ok := catalogs[norm][key]
	if !ok {
		msg, ok = catalogs[DefaultLocale][key]
	}
	if !ok {
		return key
	}
	if len(args) > 0 {
		return fmt.Sprintf(msg, args...)
	}
	return msg
}
