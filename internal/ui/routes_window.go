// @summary 主控台无边框自绘标题栏拖动、八向缩放与最小化/最大化/关闭 HTTP 路由
package ui

import (
	"encoding/json"
	"net/http"
)

func handleWindowDrag(hooks Hooks) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if hooks.WindowDrag != nil {
			hooks.WindowDrag()
		}
		writeJSON(w, http.StatusOK, Response{OK: true})
	}
}

func handleWindowResize(hooks Hooks) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Edge string `json:"edge"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		if hooks.WindowResize != nil && req.Edge != "" {
			hooks.WindowResize(req.Edge)
		}
		writeJSON(w, http.StatusOK, Response{OK: true})
	}
}

func handleWindowControl(hooks Hooks) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Action string `json:"action"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, Response{OK: false, Error: err.Error()})
			return
		}
		if hooks.WindowControl != nil {
			if err := hooks.WindowControl(req.Action); err != nil {
				writeJSON(w, http.StatusBadRequest, Response{OK: false, Error: err.Error()})
				return
			}
		}
		zoomed := false
		if hooks.WindowIsZoomed != nil {
			zoomed = hooks.WindowIsZoomed()
		}
		writeJSON(w, http.StatusOK, Response{OK: true, Data: map[string]any{"zoomed": zoomed}})
	}
}

func handleWindowState(hooks Hooks) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		zoomed := false
		if hooks.WindowIsZoomed != nil {
			zoomed = hooks.WindowIsZoomed()
		}
		writeJSON(w, http.StatusOK, Response{OK: true, Data: map[string]any{"zoomed": zoomed}})
	}
}
