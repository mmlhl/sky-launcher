// @summary 多语言支持列表查询路由
package ui

import "net/http"

func handleLocales(hooks Hooks) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		locales := []string{"zh-CN"}
		if hooks.Locales != nil {
			locales = hooks.Locales()
		}
		writeJSON(w, http.StatusOK, Response{
			OK:   true,
			Data: map[string]any{"locales": locales},
		})
	}
}
