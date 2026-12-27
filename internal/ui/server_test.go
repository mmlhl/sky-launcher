// @summary 验证控制面 HTTP 路由与新增多渠道绑定/合并/工具接口
package ui

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestHealthAndTunnelRoutes(t *testing.T) {
	h := NewHandler(Hooks{
		Health: func() string { return "healthy" },
		TunnelStatus: func(context.Context) (any, error) {
			return map[string]any{"provider": "noop", "ready": true}, nil
		},
		Locales:       func() []string { return []string{"en-US", "zh-CN"} },
		GetConfig:     func() (any, error) { return map[string]any{"steam_free": true}, nil },
		ListAccounts:  func() (any, error) { return []any{}, nil },
		ListInstances: func() any { return []any{} },
		AddAccount: func(_ context.Context, ch string) (any, error) {
			return map[string]any{"id": "1", "channel": ch}, nil
		},
		BindChannel: func(_ context.Context, id, ch string) (any, error) {
			return map[string]any{"id": id, "channel": ch}, nil
		},
		SetPrimaryChannel: func(id, ch string) (any, error) {
			return map[string]any{"id": id, "channel": ch}, nil
		},
		RemoveBinding: func(id, ch string) (any, error) {
			return map[string]any{"id": id}, nil
		},
		MergeAccounts: func(target, source string) (any, error) {
			return map[string]any{"id": target}, nil
		},
		UpdateAccount: func(id string, raw json.RawMessage) (any, error) {
			return map[string]any{"id": id}, nil
		},
		ReorderAccounts: func(ids []string) (any, error) {
			return ids, nil
		},
		PickFolder: func(title string) (string, error) { return "", nil },
		OpenLogs:   func() error { return nil },
		ClearCache: func() error { return nil },
		Launch: func(_ context.Context, raw json.RawMessage) (any, error) {
			var req map[string]any
			if err := json.Unmarshal(raw, &req); err != nil {
				return nil, err
			}
			return req, nil
		},
		Arrange: func(raw json.RawMessage) (any, error) {
			var req map[string]any
			if err := json.Unmarshal(raw, &req); err != nil {
				return nil, err
			}
			return map[string]int{"arranged": 2}, nil
		},
		PlanLayout: func(raw json.RawMessage) (any, error) {
			var req map[string]any
			if err := json.Unmarshal(raw, &req); err != nil {
				return nil, err
			}
			return map[string]any{"rects": []any{}}, nil
		},
		ToggleWall: func() (bool, error) { return true, nil },
		WallStatus: func() bool { return true },
		ListMonitors: func() any {
			return []map[string]any{{"index": 0, "primary": true}}
		},
		CaptureRunningRects: func() (any, error) {
			return map[string]any{"screen_w": 1920, "screen_h": 1080, "rects": []any{}}, nil
		},
		ListGroups: func() (any, error) {
			return []any{map[string]any{"id": "grp-1", "name": "Test"}}, nil
		},
		SaveGroup: func(raw json.RawMessage) (any, error) {
			var req map[string]any
			if err := json.Unmarshal(raw, &req); err != nil {
				return nil, err
			}
			return req, nil
		},
		DeleteGroup: func(id string) error { return nil },
		LaunchGroup: func(_ context.Context, id string, skipFailed bool) (any, error) {
			return map[string]any{"group_id": id, "skip_failed": skipFailed}, nil
		},
		UpdateDockLayout: func(groupID, dockID string, raw json.RawMessage) (any, error) {
			return map[string]any{"group_id": groupID, "dock_id": dockID}, nil
		},
		GetDockState: func(dockID string) (any, error) {
			return map[string]any{"dock_id": dockID, "active": true}, nil
		},
		SaveDockState: func(raw json.RawMessage) (any, error) {
			var req map[string]any
			if err := json.Unmarshal(raw, &req); err != nil {
				return nil, err
			}
			return req, nil
		},
		DetachDockSlot: func(raw json.RawMessage) (any, error) {
			var req map[string]any
			if err := json.Unmarshal(raw, &req); err != nil {
				return nil, err
			}
			return req, nil
		},
		MergeDock: func(raw json.RawMessage) (any, error) {
			var req map[string]any
			if err := json.Unmarshal(raw, &req); err != nil {
				return nil, err
			}
			return req, nil
		},
		CloseDockGame: func(_ context.Context, raw json.RawMessage) (any, error) {
			var req map[string]any
			if err := json.Unmarshal(raw, &req); err != nil {
				return nil, err
			}
			return req, nil
		},
		CloseDockState: func(_ context.Context, raw json.RawMessage) error { return nil },
	})

	for _, path := range []string{
		"/api/health",
		"/api/tunnel/status",
		"/api/i18n/locales",
		"/api/config",
		"/api/accounts",
		"/api/instances",
		"/api/wall/status",
		"/api/monitors",
		"/api/instances/rects",
		"/api/groups",
		"/api/dock/state?dock_id=dock-1",
	} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s 状态码异常: %d", path, rec.Code)
		}
		var resp Response
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil || !resp.OK {
			t.Fatalf("%s 响应异常: %s, err=%v", path, rec.Body.String(), err)
		}
	}

	cases := []struct {
		method string
		path   string
		body   string
	}{
		{http.MethodPost, "/api/accounts", `{"channel":"Huawei"}`},
		{http.MethodPost, "/api/accounts/1/bind", `{"channel":"Google"}`},
		{http.MethodPut, "/api/accounts/1/primary", `{"channel":"Google"}`},
		{http.MethodDelete, "/api/accounts/1/bindings/Google", ``},
		{http.MethodPost, "/api/accounts/merge", `{"target_id":"1","source_id":"2"}`},
		{http.MethodPatch, "/api/accounts/1", `{"label":"renamed"}`},
		{http.MethodPost, "/api/accounts/reorder", `{"ids":["1"]}`},
		{http.MethodPost, "/api/launch", `{"ids":["1"],"skip_failed":true}`},
		{http.MethodPost, "/api/arrange", `{"mode":"tile"}`},
		{http.MethodPost, "/api/layout/plan", `{"mode":"tile","count":4}`},
		{http.MethodPost, "/api/tools/pick-folder", `{"title":"pick"}`},
		{http.MethodPost, "/api/tools/open-logs", ``},
		{http.MethodPost, "/api/tools/clear-cache", ``},
		{http.MethodPost, "/api/wall/toggle", ``},
		{http.MethodPost, "/api/groups", `{"name":"Squad","mode":"free","slots":[]}`},
		{http.MethodDelete, "/api/groups/grp-1", ``},
		{http.MethodPost, "/api/groups/grp-1/launch", `{"skip_failed":true}`},
		{http.MethodPost, "/api/groups/grp-1/docks/dock-1/layout", `{"preset":"dual","layout_json":"{}"}`},
		{http.MethodPost, "/api/dock/save", `{"dock_id":"dock-1","preset":"grid","auto_swap_focus":true,"primary_keys":["acc-1"]}`},
		{http.MethodPost, "/api/dock/detach", `{"dock_id":"dock-1","account_id":"acc-2","x":100,"y":100,"w":800,"h":500}`},
		{http.MethodPost, "/api/dock/merge", `{"source_dock_id":"dock-2","target_dock_id":"dock-1","target_zone":"right"}`},
		{http.MethodPost, "/api/dock/close-game", `{"dock_id":"dock-1","account_id":"acc-2"}`},
		{http.MethodPost, "/api/dock/close", `{"dock_id":"dock-1","stop_games":false}`},
	}
	for _, tc := range cases {
		req := httptest.NewRequest(tc.method, tc.path, bytes.NewBufferString(tc.body))
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s %s 状态码异常: %d (%s)", tc.method, tc.path, rec.Code, rec.Body.String())
		}
	}
}
