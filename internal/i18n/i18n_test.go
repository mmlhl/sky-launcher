package i18n

import "testing"

func TestLocaleParityAndTranslation(t *testing.T) {
	locales := SupportedLocales()
	if len(locales) < 2 {
		t.Fatalf("至少需要 2 种语言，当前: %v", locales)
	}
	base, ok := catalogs[DefaultLocale]
	if !ok || len(base) == 0 {
		t.Fatalf("默认语言 %s 缺失或为空", DefaultLocale)
	}
	for _, loc := range locales {
		cat := catalogs[loc]
		for k := range base {
			if _, exists := cat[k]; !exists {
				t.Errorf("语言 %s 缺少键 %q", loc, k)
			}
		}
		for k := range cat {
			if _, exists := base[k]; !exists {
				t.Errorf("语言 %s 存在多余键 %q", loc, k)
			}
		}
	}

	if got := NormalizeLocale("en-GB,en;q=0.9"); got != "en-US" {
		t.Fatalf("NormalizeLocale en-GB 异常: got=%s", got)
	}
	if got := T("en-US", "app.ready"); got != "Service ready" {
		t.Fatalf("翻译结果异常: got=%q", got)
	}
	if got := T("fr-FR", "missing.key"); got != "missing.key" {
		t.Fatalf("未知键回退异常: got=%q", got)
	}
}
