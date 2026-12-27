// @summary 服务健康检查接口路由
package ui

import "net/http"

func handleHealth(hooks Hooks) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		status := "ok"
		if hooks.Health != nil {
			status = hooks.Health()
		}
		writeJSON(w, http.StatusOK, Response{
			OK:   true,
			Data: map[string]string{"status": status},
		})
	}
}
