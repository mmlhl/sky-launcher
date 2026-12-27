// @summary 账号 OAuth 建号、多渠道绑定/设主/合并、改名排序与续期路由
package ui

import (
	"encoding/json"
	"io"
	"net/http"
)

func handleListAccounts(hooks Hooks) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if hooks.ListAccounts == nil {
			writeJSON(w, http.StatusOK, Response{OK: true, Data: []any{}})
			return
		}
		data, err := hooks.ListAccounts()
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, Response{OK: false, Code: "ERR_INTERNAL", Error: err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, Response{OK: true, Data: data})
	}
}

func handleAddAccount(hooks Hooks) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if hooks.AddAccount == nil {
			writeJSON(w, http.StatusNotImplemented, Response{OK: false, Code: "ERR_INTERNAL", Error: "unconfigured"})
			return
		}
		var req struct {
			Channel string `json:"channel"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, Response{OK: false, Error: err.Error()})
			return
		}
		data, err := hooks.AddAccount(r.Context(), req.Channel)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, Response{OK: false, Error: err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, Response{OK: true, Data: data})
	}
}

func handleBindChannel(hooks Hooks) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if hooks.BindChannel == nil {
			writeJSON(w, http.StatusNotImplemented, Response{OK: false, Code: "ERR_INTERNAL", Error: "unconfigured"})
			return
		}
		var req struct {
			Channel string `json:"channel"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, Response{OK: false, Error: err.Error()})
			return
		}
		data, err := hooks.BindChannel(r.Context(), r.PathValue("id"), req.Channel)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, Response{OK: false, Error: err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, Response{OK: true, Data: data})
	}
}

func handleSyncAccountLinks(hooks Hooks) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if hooks.SyncAccountLinks == nil {
			writeJSON(w, http.StatusNotImplemented, Response{OK: false, Code: "ERR_INTERNAL", Error: "unconfigured"})
			return
		}
		data, err := hooks.SyncAccountLinks(r.Context(), r.PathValue("id"))
		if err != nil {
			writeJSON(w, http.StatusBadRequest, Response{OK: false, Error: err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, Response{OK: true, Data: data})
	}
}

func handleSetPrimaryChannel(hooks Hooks) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if hooks.SetPrimaryChannel == nil {
			writeJSON(w, http.StatusNotImplemented, Response{OK: false, Code: "ERR_INTERNAL", Error: "unconfigured"})
			return
		}
		var req struct {
			Channel string `json:"channel"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, Response{OK: false, Error: err.Error()})
			return
		}
		data, err := hooks.SetPrimaryChannel(r.PathValue("id"), req.Channel)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, Response{OK: false, Error: err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, Response{OK: true, Data: data})
	}
}

func handleRemoveBinding(hooks Hooks) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if hooks.RemoveBinding == nil {
			writeJSON(w, http.StatusNotImplemented, Response{OK: false, Code: "ERR_INTERNAL", Error: "unconfigured"})
			return
		}
		data, err := hooks.RemoveBinding(r.PathValue("id"), r.PathValue("channel"))
		if err != nil {
			writeJSON(w, http.StatusBadRequest, Response{OK: false, Error: err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, Response{OK: true, Data: data})
	}
}

func handleMergeAccounts(hooks Hooks) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if hooks.MergeAccounts == nil {
			writeJSON(w, http.StatusNotImplemented, Response{OK: false, Code: "ERR_INTERNAL", Error: "unconfigured"})
			return
		}
		var req struct {
			TargetID string `json:"target_id"`
			SourceID string `json:"source_id"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, Response{OK: false, Error: err.Error()})
			return
		}
		data, err := hooks.MergeAccounts(req.TargetID, req.SourceID)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, Response{OK: false, Error: err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, Response{OK: true, Data: data})
	}
}

func handleUpdateAccount(hooks Hooks) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if hooks.UpdateAccount == nil {
			writeJSON(w, http.StatusNotImplemented, Response{OK: false, Code: "ERR_INTERNAL", Error: "unconfigured"})
			return
		}
		raw, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
		if err != nil {
			writeJSON(w, http.StatusBadRequest, Response{OK: false, Error: err.Error()})
			return
		}
		data, err := hooks.UpdateAccount(r.PathValue("id"), json.RawMessage(raw))
		if err != nil {
			writeJSON(w, http.StatusBadRequest, Response{OK: false, Error: err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, Response{OK: true, Data: data})
	}
}

func handleReorderAccounts(hooks Hooks) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if hooks.ReorderAccounts == nil {
			writeJSON(w, http.StatusNotImplemented, Response{OK: false, Code: "ERR_INTERNAL", Error: "unconfigured"})
			return
		}
		var req struct {
			IDs []string `json:"ids"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, Response{OK: false, Error: err.Error()})
			return
		}
		data, err := hooks.ReorderAccounts(req.IDs)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, Response{OK: false, Error: err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, Response{OK: true, Data: data})
	}
}

func handleDeleteAccount(hooks Hooks) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if hooks.DeleteAccount == nil {
			writeJSON(w, http.StatusNotImplemented, Response{OK: false, Code: "ERR_INTERNAL", Error: "unconfigured"})
			return
		}
		if err := hooks.DeleteAccount(r.PathValue("id")); err != nil {
			writeJSON(w, http.StatusBadRequest, Response{OK: false, Error: err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, Response{OK: true})
	}
}

func handleLoginAccount(hooks Hooks) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if hooks.LoginAccount == nil {
			writeJSON(w, http.StatusNotImplemented, Response{OK: false, Code: "ERR_INTERNAL", Error: "unconfigured"})
			return
		}
		var req struct {
			Channel string `json:"channel"`
			Silent  bool   `json:"silent"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		if err := hooks.LoginAccount(r.Context(), r.PathValue("id"), req.Channel, req.Silent); err != nil {
			writeJSON(w, http.StatusBadRequest, Response{OK: false, Error: err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, Response{OK: true})
	}
}
