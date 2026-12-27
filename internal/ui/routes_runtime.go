// @summary 运行中游戏实例查询、单/多开启动、停止与窗口排列规划路由
package ui

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
)

func handleListInstances(hooks Hooks) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if hooks.ListInstances == nil {
			writeJSON(w, http.StatusOK, Response{OK: true, Data: []any{}})
			return
		}
		writeJSON(w, http.StatusOK, Response{OK: true, Data: hooks.ListInstances()})
	}
}

func handleLaunch(hooks Hooks) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if hooks.Launch == nil {
			writeJSON(w, http.StatusNotImplemented, Response{OK: false, Code: "ERR_INTERNAL", Error: "unconfigured"})
			return
		}
		raw, err := readRawJSONBody(r, false)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, Response{OK: false, Error: err.Error()})
			return
		}
		data, err := hooks.Launch(r.Context(), raw)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, Response{OK: false, Data: data, Error: err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, Response{OK: true, Data: data})
	}
}

func handleStopInstance(hooks Hooks) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if hooks.StopInstance == nil {
			writeJSON(w, http.StatusNotImplemented, Response{OK: false, Code: "ERR_INTERNAL", Error: "unconfigured"})
			return
		}
		if err := hooks.StopInstance(r.Context(), r.PathValue("id")); err != nil {
			writeJSON(w, http.StatusInternalServerError, Response{OK: false, Code: "ERR_INTERNAL", Error: err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, Response{OK: true})
	}
}

func handleArrange(hooks Hooks) http.HandlerFunc {
	return handleRawJSONHook(func() func(json.RawMessage) (any, error) { return hooks.Arrange })
}

func handlePlanLayout(hooks Hooks) http.HandlerFunc {
	return handleRawJSONHook(func() func(json.RawMessage) (any, error) { return hooks.PlanLayout })
}

func handleWallToggle(hooks Hooks) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if hooks.ToggleWall == nil {
			writeJSON(w, http.StatusNotImplemented, Response{OK: false, Code: "ERR_INTERNAL", Error: "unconfigured"})
			return
		}
		open, err := hooks.ToggleWall()
		if err != nil {
			writeJSON(w, http.StatusBadRequest, Response{OK: false, Error: err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, Response{OK: true, Data: map[string]bool{"open": open}})
	}
}

func handleWallStatus(hooks Hooks) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		open := false
		if hooks.WallStatus != nil {
			open = hooks.WallStatus()
		}
		writeJSON(w, http.StatusOK, Response{OK: true, Data: map[string]bool{"open": open}})
	}
}

func handleListMonitors(hooks Hooks) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if hooks.ListMonitors == nil {
			writeJSON(w, http.StatusOK, Response{OK: true, Data: []any{}})
			return
		}
		writeJSON(w, http.StatusOK, Response{OK: true, Data: hooks.ListMonitors()})
	}
}

func handleCaptureRunningRects(hooks Hooks) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if hooks.CaptureRunningRects == nil {
			writeJSON(w, http.StatusOK, Response{OK: true, Data: map[string]any{"rects": []any{}}})
			return
		}
		data, err := hooks.CaptureRunningRects()
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, Response{OK: false, Code: "ERR_INTERNAL", Error: err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, Response{OK: true, Data: data})
	}
}

func handleRawJSONHook(getHook func() func(json.RawMessage) (any, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		fn := getHook()
		if fn == nil {
			writeJSON(w, http.StatusNotImplemented, Response{OK: false, Code: "ERR_INTERNAL", Error: "unconfigured"})
			return
		}
		raw, err := readRawJSONBody(r, true)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, Response{OK: false, Error: err.Error()})
			return
		}
		data, err := fn(raw)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, Response{OK: false, Data: data, Error: err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, Response{OK: true, Data: data})
	}
}

func readRawJSONBody(r *http.Request, allowEmpty bool) (json.RawMessage, error) {
	raw, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	if allowEmpty && len(bytes.TrimSpace(raw)) == 0 {
		raw = []byte("{}")
	}
	return json.RawMessage(raw), nil
}
