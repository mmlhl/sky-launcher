// @summary 版本更新检查、公告拉取、Sigstore 构建溯源与应用内自更新路由
package ui

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
)

func handleReleaseCheck(hooks Hooks) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if hooks.ReleaseCheck == nil {
			writeJSON(w, http.StatusNotImplemented, Response{OK: false, Code: "ERR_INTERNAL", Error: "unconfigured"})
			return
		}
		var req struct {
			SinceBuild int `json:"since_build"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		res, err := hooks.ReleaseCheck(req.SinceBuild)
		if err != nil {
			writeJSON(w, http.StatusBadGateway, Response{OK: false, Error: err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, Response{OK: true, Data: res})
	}
}

func handleReleaseAnnouncements(hooks Hooks) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if hooks.ReleaseAnnouncements == nil {
			writeJSON(w, http.StatusNotImplemented, Response{OK: false, Code: "ERR_INTERNAL", Error: "unconfigured"})
			return
		}
		since, _ := strconv.Atoi(strings.TrimSpace(r.URL.Query().Get("since")))
		res, err := hooks.ReleaseAnnouncements(since)
		if err != nil {
			writeJSON(w, http.StatusBadGateway, Response{OK: false, Error: err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, Response{OK: true, Data: res})
	}
}

func handleReleaseState(hooks Hooks) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if hooks.UpdateReleaseState == nil {
			writeJSON(w, http.StatusNotImplemented, Response{OK: false, Code: "ERR_INTERNAL", Error: "unconfigured"})
			return
		}
		var raw json.RawMessage
		if err := json.NewDecoder(r.Body).Decode(&raw); err != nil {
			writeJSON(w, http.StatusBadRequest, Response{OK: false, Error: err.Error()})
			return
		}
		res, err := hooks.UpdateReleaseState(raw)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, Response{OK: false, Error: err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, Response{OK: true, Data: res})
	}
}

func handleReleaseProvenance(hooks Hooks) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if hooks.GetProvenance == nil {
			writeJSON(w, http.StatusNotImplemented, Response{OK: false, Code: "ERR_INTERNAL", Error: "unconfigured"})
			return
		}
		refresh := r.URL.Query().Get("refresh") == "1" || r.URL.Query().Get("refresh") == "true"
		res := hooks.GetProvenance(r.Context(), refresh)
		writeJSON(w, http.StatusOK, Response{OK: true, Data: res})
	}
}

func handleReleaseDownload(hooks Hooks) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if hooks.StartReleaseDownload == nil {
			writeJSON(w, http.StatusNotImplemented, Response{OK: false, Code: "ERR_INTERNAL", Error: "unconfigured"})
			return
		}
		var raw json.RawMessage
		if err := json.NewDecoder(r.Body).Decode(&raw); err != nil {
			writeJSON(w, http.StatusBadRequest, Response{OK: false, Error: err.Error()})
			return
		}
		res, err := hooks.StartReleaseDownload(raw)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, Response{OK: false, Error: err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, Response{OK: true, Data: res})
	}
}

func handleReleaseDownloadStatus(hooks Hooks) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if hooks.ReleaseDownloadStatus == nil {
			writeJSON(w, http.StatusNotImplemented, Response{OK: false, Code: "ERR_INTERNAL", Error: "unconfigured"})
			return
		}
		writeJSON(w, http.StatusOK, Response{OK: true, Data: hooks.ReleaseDownloadStatus()})
	}
}

func handleReleaseDownloadCancel(hooks Hooks) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if hooks.CancelReleaseDownload != nil {
			hooks.CancelReleaseDownload()
		}
		writeJSON(w, http.StatusOK, Response{OK: true})
	}
}

func handleReleaseApply(hooks Hooks) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if hooks.ApplyReleaseUpdate == nil {
			writeJSON(w, http.StatusNotImplemented, Response{OK: false, Code: "ERR_INTERNAL", Error: "unconfigured"})
			return
		}
		var req struct {
			ForceUnverified bool `json:"force_unverified"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		if err := hooks.ApplyReleaseUpdate(req.ForceUnverified); err != nil {
			writeJSON(w, http.StatusBadRequest, Response{OK: false, Error: err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, Response{OK: true})
	}
}

func handleOpenExternalURL(hooks Hooks) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if hooks.OpenExternalURL == nil {
			writeJSON(w, http.StatusNotImplemented, Response{OK: false, Code: "ERR_INTERNAL", Error: "unconfigured"})
			return
		}
		var req struct {
			URL string `json:"url"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, Response{OK: false, Error: err.Error()})
			return
		}
		if err := hooks.OpenExternalURL(req.URL); err != nil {
			writeJSON(w, http.StatusBadRequest, Response{OK: false, Error: err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, Response{OK: true})
	}
}
