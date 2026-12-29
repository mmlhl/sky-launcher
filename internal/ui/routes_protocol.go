// @summary 多渠道登录路线能力查询与纯 HTTP 协议登录（扫码启停/轮询）HTTP 路由
package ui

import (
	"encoding/json"
	"io"
	"net/http"
)

func handleAuthCapabilities(hooks Hooks) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if hooks.AuthCapabilities == nil {
			writeJSON(w, http.StatusOK, Response{OK: true, Data: map[string]any{"channels": []any{}}})
			return
		}
		writeJSON(w, http.StatusOK, Response{OK: true, Data: map[string]any{"channels": hooks.AuthCapabilities()}})
	}
}

func handleProtocolAuthStart(hooks Hooks) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if hooks.StartProtocolAuth == nil {
			writeJSON(w, http.StatusNotImplemented, Response{OK: false, Code: "ERR_INTERNAL", Error: "unconfigured"})
			return
		}
		raw, err := io.ReadAll(io.LimitReader(r.Body, 1<<16))
		if err != nil {
			writeJSON(w, http.StatusBadRequest, Response{OK: false, Error: err.Error()})
			return
		}
		data, err := hooks.StartProtocolAuth(r.Context(), json.RawMessage(raw))
		if err != nil {
			writeJSON(w, http.StatusBadRequest, Response{OK: false, Error: err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, Response{OK: true, Data: data})
	}
}

func handleProtocolAuthPoll(hooks Hooks) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if hooks.PollProtocolAuth == nil {
			writeJSON(w, http.StatusNotImplemented, Response{OK: false, Code: "ERR_INTERNAL", Error: "unconfigured"})
			return
		}
		sessionID := r.URL.Query().Get("session_id")
		data, err := hooks.PollProtocolAuth(r.Context(), sessionID)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, Response{OK: false, Error: err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, Response{OK: true, Data: data})
	}
}

func handleProtocolAuthCancel(hooks Hooks) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if hooks.CancelProtocolAuth == nil {
			writeJSON(w, http.StatusOK, Response{OK: true})
			return
		}
		var req struct {
			SessionID string `json:"session_id"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		hooks.CancelProtocolAuth(req.SessionID)
		writeJSON(w, http.StatusOK, Response{OK: true})
	}
}

func handleProtocolAuthGuard(hooks Hooks) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if hooks.SubmitProtocolGuard == nil {
			writeJSON(w, http.StatusNotImplemented, Response{OK: false, Code: "ERR_INTERNAL", Error: "unconfigured"})
			return
		}
		raw, err := io.ReadAll(io.LimitReader(r.Body, 1<<16))
		if err != nil {
			writeJSON(w, http.StatusBadRequest, Response{OK: false, Error: err.Error()})
			return
		}
		data, err := hooks.SubmitProtocolGuard(r.Context(), json.RawMessage(raw))
		if err != nil {
			writeJSON(w, http.StatusBadRequest, Response{OK: false, Error: err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, Response{OK: true, Data: data})
	}
}
