// @summary 全局配置读取、保存与自动探测游戏路径路由
package ui

import (
	"encoding/json"
	"io"
	"net/http"
)

func handleGetConfig(hooks Hooks) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if hooks.GetConfig == nil {
			writeJSON(w, http.StatusOK, Response{OK: true, Data: map[string]any{}})
			return
		}
		data, err := hooks.GetConfig()
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, Response{OK: false, Code: "ERR_INTERNAL", Error: err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, Response{OK: true, Data: data})
	}
}

func handleSaveConfig(hooks Hooks) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if hooks.SaveConfig == nil {
			writeJSON(w, http.StatusNotImplemented, Response{OK: false, Code: "ERR_INTERNAL", Error: "unconfigured"})
			return
		}
		raw, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
		if err != nil {
			writeJSON(w, http.StatusBadRequest, Response{OK: false, Error: err.Error()})
			return
		}
		data, err := hooks.SaveConfig(json.RawMessage(raw))
		if err != nil {
			writeJSON(w, http.StatusBadRequest, Response{OK: false, Error: err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, Response{OK: true, Data: data})
	}
}

func handleDetectGame(hooks Hooks) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if hooks.DetectGame == nil {
			writeJSON(w, http.StatusNotImplemented, Response{OK: false, Code: "ERR_INTERNAL", Error: "unconfigured"})
			return
		}
		data, err := hooks.DetectGame()
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, Response{OK: false, Code: "ERR_INTERNAL", Error: err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, Response{OK: true, Data: data})
	}
}
