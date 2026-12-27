// @summary 加速隧道状态查询路由
package ui

import "net/http"

func handleTunnelStatus(hooks Hooks) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if hooks.TunnelStatus == nil {
			writeJSON(w, http.StatusOK, Response{
				OK:   true,
				Data: map[string]any{"provider": "unconfigured", "ready": false},
			})
			return
		}
		data, err := hooks.TunnelStatus(r.Context())
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, Response{
				OK:    false,
				Code:  "ERR_INTERNAL",
				Error: err.Error(),
			})
			return
		}
		writeJSON(w, http.StatusOK, Response{OK: true, Data: data})
	}
}
