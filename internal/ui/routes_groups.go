// @summary 启动组管理、多容器布局与容器运行时状态 HTTP 路由
package ui

import (
	"encoding/json"
	"net/http"
)

func handleListGroups(hooks Hooks) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if hooks.ListGroups == nil {
			writeJSON(w, http.StatusOK, Response{OK: true, Data: []any{}})
			return
		}
		data, err := hooks.ListGroups()
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, Response{OK: false, Code: "ERR_INTERNAL", Error: err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, Response{OK: true, Data: data})
	}
}

func handleSaveGroup(hooks Hooks) http.HandlerFunc {
	return handleRawJSONHook(func() func(json.RawMessage) (any, error) { return hooks.SaveGroup })
}

func handleDeleteGroup(hooks Hooks) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if hooks.DeleteGroup == nil {
			writeJSON(w, http.StatusNotImplemented, Response{OK: false, Code: "ERR_INTERNAL", Error: "unconfigured"})
			return
		}
		if err := hooks.DeleteGroup(r.PathValue("id")); err != nil {
			writeJSON(w, http.StatusBadRequest, Response{OK: false, Error: err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, Response{OK: true})
	}
}

func handleLaunchGroup(hooks Hooks) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if hooks.LaunchGroup == nil {
			writeJSON(w, http.StatusNotImplemented, Response{OK: false, Code: "ERR_INTERNAL", Error: "unconfigured"})
			return
		}
		raw, err := readRawJSONBody(r, true)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, Response{OK: false, Error: err.Error()})
			return
		}
		var req struct {
			SkipFailed bool `json:"skip_failed"`
		}
		if err := json.Unmarshal(raw, &req); err != nil {
			writeJSON(w, http.StatusBadRequest, Response{OK: false, Error: err.Error()})
			return
		}
		data, err := hooks.LaunchGroup(r.Context(), r.PathValue("id"), req.SkipFailed)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, Response{OK: false, Data: data, Error: err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, Response{OK: true, Data: data})
	}
}

func handleUpdateDockLayout(hooks Hooks) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if hooks.UpdateDockLayout == nil {
			writeJSON(w, http.StatusNotImplemented, Response{OK: false, Code: "ERR_INTERNAL", Error: "unconfigured"})
			return
		}
		raw, err := readRawJSONBody(r, false)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, Response{OK: false, Error: err.Error()})
			return
		}
		data, err := hooks.UpdateDockLayout(r.PathValue("id"), r.PathValue("dockId"), raw)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, Response{OK: false, Data: data, Error: err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, Response{OK: true, Data: data})
	}
}

func handleGetDockState(hooks Hooks) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if hooks.GetDockState == nil {
			writeJSON(w, http.StatusNotImplemented, Response{OK: false, Code: "ERR_INTERNAL", Error: "unconfigured"})
			return
		}
		dockID := r.URL.Query().Get("dock_id")
		if dockID == "" {
			dockID = r.URL.Query().Get("id")
		}
		data, err := hooks.GetDockState(dockID)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, Response{OK: false, Error: err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, Response{OK: true, Data: data})
	}
}

func handleSaveDockState(hooks Hooks) http.HandlerFunc {
	return handleRawJSONHook(func() func(json.RawMessage) (any, error) { return hooks.SaveDockState })
}

func handleDetachDockSlot(hooks Hooks) http.HandlerFunc {
	return handleRawJSONHook(func() func(json.RawMessage) (any, error) { return hooks.DetachDockSlot })
}

func handleMergeDock(hooks Hooks) http.HandlerFunc {
	return handleRawJSONHook(func() func(json.RawMessage) (any, error) { return hooks.MergeDock })
}

func handleCloseDockGame(hooks Hooks) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if hooks.CloseDockGame == nil {
			writeJSON(w, http.StatusNotImplemented, Response{OK: false, Code: "ERR_INTERNAL", Error: "unconfigured"})
			return
		}
		raw, err := readRawJSONBody(r, true)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, Response{OK: false, Error: err.Error()})
			return
		}
		data, err := hooks.CloseDockGame(r.Context(), raw)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, Response{OK: false, Data: data, Error: err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, Response{OK: true, Data: data})
	}
}

func handleCloseDockState(hooks Hooks) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if hooks.CloseDockState == nil {
			writeJSON(w, http.StatusNotImplemented, Response{OK: false, Code: "ERR_INTERNAL", Error: "unconfigured"})
			return
		}
		raw, err := readRawJSONBody(r, true)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, Response{OK: false, Error: err.Error()})
			return
		}
		if err := hooks.CloseDockState(r.Context(), raw); err != nil {
			writeJSON(w, http.StatusBadRequest, Response{OK: false, Error: err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, Response{OK: true})
	}
}
