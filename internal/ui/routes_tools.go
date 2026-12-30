// @summary 文件夹选择、日志定位、缓存/出厂重置、便携备份、快捷方式与单实例控制路由
package ui

import (
	"encoding/json"
	"net/http"
)

func handlePickFolder(hooks Hooks) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if hooks.PickFolder == nil {
			writeJSON(w, http.StatusNotImplemented, Response{OK: false, Code: "ERR_INTERNAL", Error: "unconfigured"})
			return
		}
		var req struct {
			Title string `json:"title"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		path, err := hooks.PickFolder(req.Title)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, Response{OK: false, Code: "ERR_INTERNAL", Error: err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, Response{OK: true, Data: map[string]string{"path": path}})
	}
}

func handleOpenLogs(hooks Hooks) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if hooks.OpenLogs == nil {
			writeJSON(w, http.StatusNotImplemented, Response{OK: false, Code: "ERR_INTERNAL", Error: "unconfigured"})
			return
		}
		if err := hooks.OpenLogs(); err != nil {
			writeJSON(w, http.StatusInternalServerError, Response{OK: false, Code: "ERR_INTERNAL", Error: err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, Response{OK: true})
	}
}

func handleClearCache(hooks Hooks) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if hooks.ClearCache == nil {
			writeJSON(w, http.StatusNotImplemented, Response{OK: false, Code: "ERR_INTERNAL", Error: "unconfigured"})
			return
		}
		if err := hooks.ClearCache(); err != nil {
			writeJSON(w, http.StatusBadRequest, Response{OK: false, Error: err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, Response{OK: true})
	}
}

func handleGetStorageStats(hooks Hooks) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if hooks.GetStorageStats == nil {
			writeJSON(w, http.StatusNotImplemented, Response{OK: false, Code: "ERR_INTERNAL", Error: "unconfigured"})
			return
		}
		writeJSON(w, http.StatusOK, Response{OK: true, Data: hooks.GetStorageStats()})
	}
}

func handleFactoryReset(hooks Hooks) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if hooks.FactoryReset == nil {
			writeJSON(w, http.StatusNotImplemented, Response{OK: false, Code: "ERR_INTERNAL", Error: "unconfigured"})
			return
		}
		done, err := hooks.FactoryReset()
		if err != nil {
			writeJSON(w, http.StatusBadRequest, Response{OK: false, Error: err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, Response{OK: true, Data: map[string]any{"done": done}})
	}
}

func handleExportBackup(hooks Hooks) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if hooks.ExportBackup == nil {
			writeJSON(w, http.StatusNotImplemented, Response{OK: false, Code: "ERR_INTERNAL", Error: "unconfigured"})
			return
		}
		res, err := hooks.ExportBackup()
		if err != nil {
			writeJSON(w, http.StatusBadRequest, Response{OK: false, Error: err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, Response{OK: true, Data: res})
	}
}

func handleImportBackup(hooks Hooks) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if hooks.ImportBackup == nil {
			writeJSON(w, http.StatusNotImplemented, Response{OK: false, Code: "ERR_INTERNAL", Error: "unconfigured"})
			return
		}
		res, err := hooks.ImportBackup()
		if err != nil {
			writeJSON(w, http.StatusBadRequest, Response{OK: false, Error: err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, Response{OK: true, Data: res})
	}
}

func handleCreateAccountShortcut(hooks Hooks) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if hooks.CreateAccountShortcut == nil {
			writeJSON(w, http.StatusNotImplemented, Response{OK: false, Code: "ERR_INTERNAL", Error: "unconfigured"})
			return
		}
		var req struct {
			AccountID string `json:"account_id"`
			ID        string `json:"id"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, Response{OK: false, Error: err.Error()})
			return
		}
		id := req.AccountID
		if id == "" {
			id = req.ID
		}
		res, err := hooks.CreateAccountShortcut(id)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, Response{OK: false, Error: err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, Response{OK: true, Data: res})
	}
}

func handleCreateGroupShortcut(hooks Hooks) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if hooks.CreateGroupShortcut == nil {
			writeJSON(w, http.StatusNotImplemented, Response{OK: false, Code: "ERR_INTERNAL", Error: "unconfigured"})
			return
		}
		var req struct {
			GroupID string `json:"group_id"`
			ID      string `json:"id"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, Response{OK: false, Error: err.Error()})
			return
		}
		id := req.GroupID
		if id == "" {
			id = req.ID
		}
		res, err := hooks.CreateGroupShortcut(id)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, Response{OK: false, Error: err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, Response{OK: true, Data: res})
	}
}

func handleCreateLauncherShortcut(hooks Hooks) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if hooks.CreateLauncherShortcut == nil {
			writeJSON(w, http.StatusNotImplemented, Response{OK: false, Code: "ERR_INTERNAL", Error: "unconfigured"})
			return
		}
		res, err := hooks.CreateLauncherShortcut()
		if err != nil {
			writeJSON(w, http.StatusBadRequest, Response{OK: false, Error: err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, Response{OK: true, Data: res})
	}
}

func handleGetInstallStatus(hooks Hooks) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if hooks.GetInstallStatus == nil {
			writeJSON(w, http.StatusNotImplemented, Response{OK: false, Code: "ERR_INTERNAL", Error: "unconfigured"})
			return
		}
		writeJSON(w, http.StatusOK, Response{OK: true, Data: hooks.GetInstallStatus()})
	}
}

func handleUpdateInstallMode(hooks Hooks) http.HandlerFunc {
	return handleRawJSONHook(func() func(json.RawMessage) (any, error) { return hooks.UpdateInstallMode })
}

func handleAcceptAgreement(hooks Hooks) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if hooks.AcceptAgreement == nil {
			writeJSON(w, http.StatusNotImplemented, Response{OK: false, Code: "ERR_INTERNAL", Error: "unconfigured"})
			return
		}
		res, err := hooks.AcceptAgreement()
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, Response{OK: false, Error: err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, Response{OK: true, Data: res})
	}
}

func handleQuitApp(hooks Hooks) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, Response{OK: true})
		if hooks.QuitApp != nil {
			go hooks.QuitApp()
		}
	}
}

func handleFocusWindow(hooks Hooks) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if hooks.FocusWindow != nil {
			hooks.FocusWindow()
		}
		writeJSON(w, http.StatusOK, Response{OK: true})
	}
}

func handleCtlPing(hooks Hooks) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		pid := 0
		if hooks.CtlPing != nil {
			pid = hooks.CtlPing()
		}
		writeJSON(w, http.StatusOK, Response{OK: true, Data: map[string]int{"pid": pid}})
	}
}
