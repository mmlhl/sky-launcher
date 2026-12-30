// @summary 控制面 HTTP 路由注册与统一 JSON 响应封装
package ui

import (
	"context"
	"encoding/json"
	"io/fs"
	"net/http"
)

// Hooks 定义控制面路由所需注入的业务回调（零反向依赖 core）。
type Hooks struct {
	Health                 func() string
	TunnelStatus           func(ctx context.Context) (any, error)
	Locales                func() []string
	GetConfig              func() (any, error)
	SaveConfig             func(raw json.RawMessage) (any, error)
	DetectGame             func() (any, error)
	ListAccounts           func() (any, error)
	AddAccount             func(ctx context.Context, channel string) (any, error)
	BindChannel            func(ctx context.Context, id, channel string) (any, error)
	SyncAccountLinks       func(ctx context.Context, id string) (any, error)
	SetPrimaryChannel      func(id, channel string) (any, error)
	RemoveBinding          func(id, channel string) (any, error)
	MergeAccounts          func(targetID, sourceID string) (any, error)
	UpdateAccount          func(id string, raw json.RawMessage) (any, error)
	ReorderAccounts        func(ids []string) (any, error)
	DeleteAccount          func(id string) error
	LoginAccount           func(ctx context.Context, id, channel string, silent bool) error
	AuthCapabilities       func() any
	StartProtocolAuth      func(ctx context.Context, raw json.RawMessage) (any, error)
	PollProtocolAuth       func(ctx context.Context, sessionID string) (any, error)
	SubmitProtocolGuard    func(ctx context.Context, raw json.RawMessage) (any, error)
	CancelProtocolAuth     func(sessionID string)
	ListInstances          func() any
	Launch                 func(ctx context.Context, raw json.RawMessage) (any, error)
	StopInstance           func(ctx context.Context, id string) error
	Arrange                func(raw json.RawMessage) (any, error)
	PlanLayout             func(raw json.RawMessage) (any, error)
	ToggleWall             func() (bool, error)
	WallStatus             func() bool
	ListMonitors           func() any
	CaptureRunningRects    func() (any, error)
	ListGroups             func() (any, error)
	SaveGroup              func(raw json.RawMessage) (any, error)
	DeleteGroup            func(id string) error
	LaunchGroup            func(ctx context.Context, id string, skipFailed bool) (any, error)
	UpdateDockLayout       func(groupID, dockID string, raw json.RawMessage) (any, error)
	GetDockState           func(dockID string) (any, error)
	SaveDockState          func(raw json.RawMessage) (any, error)
	DetachDockSlot         func(raw json.RawMessage) (any, error)
	MergeDock              func(raw json.RawMessage) (any, error)
	CloseDockGame          func(ctx context.Context, raw json.RawMessage) (any, error)
	CloseDockState         func(ctx context.Context, raw json.RawMessage) error
	PickFolder             func(title string) (string, error)
	OpenLogs               func() error
	ClearCache             func() error
	GetStorageStats        func() any
	FactoryReset           func() ([]string, error)
	ExportBackup           func() (any, error)
	ImportBackup           func() (any, error)
	CreateAccountShortcut  func(accountID string) (any, error)
	CreateGroupShortcut    func(groupID string) (any, error)
	CreateLauncherShortcut func() (any, error)
	GetInstallStatus       func() any
	UpdateInstallMode      func(raw json.RawMessage) (any, error)
	AcceptAgreement        func() (any, error)
	QuitApp                func()
	FocusWindow            func()
	WindowDrag             func()
	WindowResize           func(edge string)
	WindowControl          func(action string) error
	WindowIsZoomed         func() bool
	CtlPing                func() int
	ReleaseCheck           func(sinceBuild int) (any, error)
	ReleaseAnnouncements   func(since int) (any, error)
	UpdateReleaseState     func(raw json.RawMessage) (any, error)
	GetProvenance          func(ctx context.Context, refresh bool) any
	StartReleaseDownload   func(raw json.RawMessage) (any, error)
	ReleaseDownloadStatus  func() any
	CancelReleaseDownload  func()
	ApplyReleaseUpdate     func(forceUnverified bool) error
	OpenExternalURL        func(rawURL string) error
}

// Response 定义前后端统一的 JSON 响应信封（错误时附带结构化 Code 便于前端多语言映射）。
type Response struct {
	OK    bool   `json:"ok"`
	Code  string `json:"code,omitempty"`
	Data  any    `json:"data,omitempty"`
	Error string `json:"error,omitempty"`
}

// NewHandler 构建控制面 HTTP 路由处理器（含内嵌前端静态资源兜底）。
func NewHandler(hooks Hooks) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/health", handleHealth(hooks))
	mux.HandleFunc("GET /api/tunnel/status", handleTunnelStatus(hooks))
	mux.HandleFunc("GET /api/i18n/locales", handleLocales(hooks))

	mux.HandleFunc("GET /api/config", handleGetConfig(hooks))
	mux.HandleFunc("PUT /api/config", handleSaveConfig(hooks))
	mux.HandleFunc("POST /api/config/detect-game", handleDetectGame(hooks))

	mux.HandleFunc("GET /api/accounts", handleListAccounts(hooks))
	mux.HandleFunc("POST /api/accounts", handleAddAccount(hooks))
	mux.HandleFunc("POST /api/accounts/{id}/bind", handleBindChannel(hooks))
	mux.HandleFunc("POST /api/accounts/{id}/sync-links", handleSyncAccountLinks(hooks))
	mux.HandleFunc("PUT /api/accounts/{id}/primary", handleSetPrimaryChannel(hooks))
	mux.HandleFunc("DELETE /api/accounts/{id}/bindings/{channel}", handleRemoveBinding(hooks))
	mux.HandleFunc("POST /api/accounts/merge", handleMergeAccounts(hooks))
	mux.HandleFunc("PATCH /api/accounts/{id}", handleUpdateAccount(hooks))
	mux.HandleFunc("POST /api/accounts/reorder", handleReorderAccounts(hooks))
	mux.HandleFunc("DELETE /api/accounts/{id}", handleDeleteAccount(hooks))
	mux.HandleFunc("POST /api/accounts/{id}/login", handleLoginAccount(hooks))

	mux.HandleFunc("GET /api/auth/capabilities", handleAuthCapabilities(hooks))
	mux.HandleFunc("POST /api/auth/protocol/start", handleProtocolAuthStart(hooks))
	mux.HandleFunc("GET /api/auth/protocol/poll", handleProtocolAuthPoll(hooks))
	mux.HandleFunc("POST /api/auth/protocol/guard", handleProtocolAuthGuard(hooks))
	mux.HandleFunc("POST /api/auth/protocol/cancel", handleProtocolAuthCancel(hooks))

	mux.HandleFunc("GET /api/instances", handleListInstances(hooks))
	mux.HandleFunc("POST /api/launch", handleLaunch(hooks))
	mux.HandleFunc("POST /api/instances/{id}/stop", handleStopInstance(hooks))
	mux.HandleFunc("POST /api/arrange", handleArrange(hooks))
	mux.HandleFunc("POST /api/layout/plan", handlePlanLayout(hooks))
	mux.HandleFunc("POST /api/wall/toggle", handleWallToggle(hooks))
	mux.HandleFunc("GET /api/wall/status", handleWallStatus(hooks))
	mux.HandleFunc("GET /api/monitors", handleListMonitors(hooks))
	mux.HandleFunc("GET /api/instances/rects", handleCaptureRunningRects(hooks))

	mux.HandleFunc("GET /api/groups", handleListGroups(hooks))
	mux.HandleFunc("POST /api/groups", handleSaveGroup(hooks))
	mux.HandleFunc("DELETE /api/groups/{id}", handleDeleteGroup(hooks))
	mux.HandleFunc("POST /api/groups/{id}/launch", handleLaunchGroup(hooks))
	mux.HandleFunc("POST /api/groups/{id}/docks/{dockId}/layout", handleUpdateDockLayout(hooks))
	mux.HandleFunc("GET /api/dock/state", handleGetDockState(hooks))
	mux.HandleFunc("POST /api/dock/save", handleSaveDockState(hooks))
	mux.HandleFunc("POST /api/dock/detach", handleDetachDockSlot(hooks))
	mux.HandleFunc("POST /api/dock/merge", handleMergeDock(hooks))
	mux.HandleFunc("POST /api/dock/close-game", handleCloseDockGame(hooks))
	mux.HandleFunc("POST /api/dock/close", handleCloseDockState(hooks))

	mux.HandleFunc("POST /api/tools/pick-folder", handlePickFolder(hooks))
	mux.HandleFunc("POST /api/tools/open-logs", handleOpenLogs(hooks))
	mux.HandleFunc("POST /api/tools/clear-cache", handleClearCache(hooks))
	mux.HandleFunc("GET /api/tools/storage", handleGetStorageStats(hooks))
	mux.HandleFunc("POST /api/tools/factory-reset", handleFactoryReset(hooks))

	mux.HandleFunc("POST /api/data/export", handleExportBackup(hooks))
	mux.HandleFunc("POST /api/data/import", handleImportBackup(hooks))

	mux.HandleFunc("POST /api/shortcuts/account", handleCreateAccountShortcut(hooks))
	mux.HandleFunc("POST /api/shortcuts/group", handleCreateGroupShortcut(hooks))
	mux.HandleFunc("POST /api/shortcuts/launcher", handleCreateLauncherShortcut(hooks))
	mux.HandleFunc("GET /api/install/status", handleGetInstallStatus(hooks))
	mux.HandleFunc("POST /api/install/mode", handleUpdateInstallMode(hooks))

	mux.HandleFunc("POST /api/window/drag", handleWindowDrag(hooks))
	mux.HandleFunc("POST /api/window/resize", handleWindowResize(hooks))
	mux.HandleFunc("POST /api/window/control", handleWindowControl(hooks))
	mux.HandleFunc("GET /api/window/state", handleWindowState(hooks))

	mux.HandleFunc("POST /api/agreement/accept", handleAcceptAgreement(hooks))
	mux.HandleFunc("POST /api/app/quit", handleQuitApp(hooks))
	mux.HandleFunc("POST /api/window/focus", handleFocusWindow(hooks))
	mux.HandleFunc("GET /api/ctl/ping", handleCtlPing(hooks))

	mux.HandleFunc("POST /api/release/check", handleReleaseCheck(hooks))
	mux.HandleFunc("GET /api/release/announcements", handleReleaseAnnouncements(hooks))
	mux.HandleFunc("POST /api/release/state", handleReleaseState(hooks))
	mux.HandleFunc("GET /api/release/provenance", handleReleaseProvenance(hooks))
	mux.HandleFunc("POST /api/release/download", handleReleaseDownload(hooks))
	mux.HandleFunc("GET /api/release/download/status", handleReleaseDownloadStatus(hooks))
	mux.HandleFunc("POST /api/release/download/cancel", handleReleaseDownloadCancel(hooks))
	mux.HandleFunc("POST /api/release/apply", handleReleaseApply(hooks))
	mux.HandleFunc("POST /api/tools/open-url", handleOpenExternalURL(hooks))

	staticFS := DistFS()
	if _, err := fs.Stat(staticFS, "index.html"); err == nil {
		fileSrv := http.FileServer(http.FS(staticFS))
		mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "no-store")
			fileSrv.ServeHTTP(w, r)
		})
	}
	return mux
}

func writeJSON(w http.ResponseWriter, status int, payload Response) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}
