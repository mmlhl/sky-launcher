// @summary sky-launcher 唯一程序入口（支持主控台 WebView2 窗口、--oauth-window 与 --headless）
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"sky-launcher/internal/auth"
	"sky-launcher/internal/core"
	"sky-launcher/internal/i18n"
	"sky-launcher/internal/netdns"
	"sky-launcher/internal/platform/win"
	"sky-launcher/internal/release"
	"sky-launcher/internal/runtime"
	"sky-launcher/internal/tunnel"
	"sky-launcher/internal/ui"
)

const windowTitle = "Sky Launcher"

func main() {
	win.EnableProcessDPIAwareness()
	oauthWindow := flag.Bool("oauth-window", false, "以独立 OAuth 取票子进程模式运行")
	oauthChannel := flag.String("channel", "Huawei", "OAuth 渠道名")
	oauthProfile := flag.String("profile", "", "OAuth WebView2 Cookie 目录")
	oauthSilent := flag.Bool("silent", false, "静默尝试刷新 OAuth Cookie")
	oauthSilentFailOnly := flag.Bool("silent-fail-only", false, "静默续期超时时直接失败退出而不弹窗")
	oauthSilentTimeout := flag.Int("silent-timeout", 8, "静默续期超时秒数")
	oauthProxy := flag.String("proxy", "", "OAuth 窗口代理地址")
	dockWindow := flag.Bool("dock-window", false, "以独立多开停靠容器子进程模式运行")
	dockID := flag.String("dock-id", "", "停靠容器 ID")
	dockTitle := flag.String("dock-title", "Sky Container", "停靠容器标题")
	dockURL := flag.String("dock-url", "", "停靠容器前端 URL")
	dockData := flag.String("dock-data", "", "停靠容器 WebView2 数据目录")
	dockRect := flag.String("dock-rect", "", "停靠容器物理矩形 x,y,w,h")
	launchAccount := flag.String("launch-account", "", "快捷启动指定账号 ID")
	launchAlias := flag.String("launch", "", "快捷启动指定账号 ID（别名）")
	launchGroup := flag.String("launch-group", "", "快捷启动指定启动组 ID")
	noInstall := flag.Bool("no-install", false, "本次跳过固定目录安装与版本冲突检查，直接原地运行")
	versionJSON := flag.Bool("version-json", false, "以 JSON 输出当前版本与离线溯源信息后退出")
	headless := flag.Bool("headless", false, "仅启动本地 HTTP 服务而不打开桌面窗口")
	listenAddr := flag.String("listen", "127.0.0.1:0", "本地控制面 HTTP 监听地址")
	flag.Parse()

	if *versionJSON {
		core.PrintVersionJSON()
		return
	}

	targetLaunchAccount := strings.TrimSpace(*launchAccount)
	if targetLaunchAccount == "" {
		targetLaunchAccount = strings.TrimSpace(*launchAlias)
	}
	targetLaunchGroup := strings.TrimSpace(*launchGroup)

	if *dockWindow {
		_ = win.InitLogger(core.DefaultDataDir())
		defer win.CloseLogger()
		dataDir := *dockData
		if dataDir == "" {
			id := *dockID
			if id == "" {
				id = "default"
			}
			dataDir = filepath.Join(core.DefaultDataDir(), "webview-dock-"+id)
		}
		x, y, w, h := parseDockRectFlag(*dockRect)
		if err := win.RunDockWebView(win.WebDockOptions{
			DockID:    *dockID,
			Title:     *dockTitle,
			TargetURL: *dockURL,
			DataDir:   dataDir,
			X:         x,
			Y:         y,
			W:         w,
			H:         h,
		}); err != nil {
			win.Logf("[dock] 运行停靠容器失败 id=%s err=%v", *dockID, err)
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}

	if *oauthWindow {
		_ = win.InitLogger(core.DefaultDataDir())
		defer win.CloseLogger()
		prof := *oauthProfile
		if prof == "" {
			prof = filepath.Join(core.DefaultDataDir(), "tmp-oauth", *oauthChannel)
		}
		out, err := win.RunOAuthWindow(win.OAuthWindowConfig{
			Channel:          *oauthChannel,
			ProfileDir:       prof,
			ProxyURL:         *oauthProxy,
			Silent:           *oauthSilent,
			SilentFailOnly:   *oauthSilentFailOnly,
			SilentTimeoutSec: *oauthSilentTimeout,
		})
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fmt.Println(out)
		return
	}

	if !*headless {
		dataDir := core.DefaultDataDir()
		isShortcutLaunch := targetLaunchAccount != "" || targetLaunchGroup != ""
		// 仅当快捷方式启动、显式跳过安装，或未检测到外部与固定目录不同版本时，优先转发/唤醒已有运行实例；
		// 否则先进入 EnsureManagedInstall 弹出版本差异确认，避免双击新版被旧托盘实例静默吞掉。
		if isShortcutLaunch || *noInstall || !core.HasDifferentManagedVersion(dataDir, os.Args[1:]) {
			if core.TryForwardToRunningInstance(dataDir, targetLaunchAccount, targetLaunchGroup) {
				return
			}
		}
		if !*noInstall && core.EnsureManagedInstall(dataDir, os.Args[1:], isShortcutLaunch) {
			return
		}
		if !win.TryAcquireSingleInstance(`Local\SkyLauncher_SingleInstance`) {
			if !core.TryForwardToRunningInstance(dataDir, targetLaunchAccount, targetLaunchGroup) {
				_ = win.FocusWindowByTitle(windowTitle)
			}
			return
		}
		defer win.ReleaseSingleInstance()
	}

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()

	store, err := core.NewStore("")
	if err != nil {
		fmt.Fprintf(os.Stderr, "初始化本地存储失败: %v\n", err)
		os.Exit(1)
	}
	store.FlushPendingWebViewCleanup()
	_ = win.InitLogger(store.BaseDir())
	defer win.CloseLogger()
	netdns.SetLogf(win.Logf)
	win.Logf("[app] Sky Launcher 启动 headless=%v version=%s build=%s", *headless, core.Version, core.Build)

	reg := auth.NewRegistry()
	auth.RegisterAllWebOAuth(reg)
	tun := tunnel.NewNoopProvider()
	rt := runtime.NewManager(store.StubCacheDir())
	svc := core.NewService(store, reg, tun, rt)
	svc.CleanupStaleUpdateFiles()
	svc.RecoverRunningInstances()
	svc.StartRuntimeTools()
	defer svc.CloseRuntimeTools()
	defer win.StopTitleGuard()

	application := core.New(core.Options{Auth: reg, Runtime: rt, Tunnel: tun})
	if err := application.Start(ctx); err != nil {
		fmt.Fprintf(os.Stderr, "启动核心失败: %v\n", err)
		os.Exit(1)
	}
	defer func() { _ = application.Close() }()

	var pendingShortcutMu sync.Mutex
	pendingAccount := targetLaunchAccount
	pendingGroup := targetLaunchGroup
	triggerPendingShortcut := func() {
		pendingShortcutMu.Lock()
		accID, grpID := pendingAccount, pendingGroup
		pendingAccount, pendingGroup = "", ""
		pendingShortcutMu.Unlock()
		if grpID == "" && accID == "" {
			return
		}
		go func() {
			time.Sleep(400 * time.Millisecond)
			if grpID != "" {
				if _, lerr := svc.LaunchGroup(context.Background(), grpID, false); lerr != nil {
					win.Logf("[shortcut] 冷启动启动组失败 id=%s err=%v", grpID, lerr)
				}
				return
			}
			if _, lerr := svc.LaunchAccountsWithOptions(context.Background(), core.LaunchOptions{IDs: []string{accID}}); lerr != nil {
				win.Logf("[shortcut] 冷启动账号失败 id=%s err=%v", accID, lerr)
			}
		}()
	}

	handler := buildUIHandler(svc, tun, triggerPendingShortcut)
	ln, err := net.Listen("tcp", *listenAddr)
	if err != nil {
		fmt.Fprintf(os.Stderr, "监听失败: %v\n", err)
		os.Exit(1)
	}
	srv := &http.Server{Handler: handler}
	go func() {
		if err := srv.Serve(ln); err != nil && err != http.ErrServerClosed {
			win.Logf("[http] 服务异常退出: %v", err)
		}
	}()
	defer func() {
		shutCtx, shutCancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer shutCancel()
		_ = srv.Shutdown(shutCtx)
	}()

	baseURL := "http://" + ln.Addr().String()
	svc.SetLocalBaseURL(baseURL)
	if !*headless {
		_ = core.WriteCtlFile(store.BaseDir(), baseURL)
		defer core.RemoveCtlFile(store.BaseDir())
	}
	if cfgView, cerr := svc.GetConfigView(); cerr == nil && cfgView.AgreementAccepted {
		triggerPendingShortcut()
	}
	if *headless {
		fmt.Printf("sky-launcher headless 就绪: %s\n", baseURL)
		<-ctx.Done()
		return
	}

	cfg, _ := svc.GetConfig()
	trayShow, trayQuit := "显示 Sky Launcher", "退出 Sky Launcher"
	if cfg.Locale != "" && !strings.HasPrefix(strings.ToLower(cfg.Locale), "zh") {
		trayShow, trayQuit = "Show Sky Launcher", "Quit Sky Launcher"
	}
	err = win.RunDesktopWindowWithOptions(win.DesktopWindowOptions{
		Title:         windowTitle,
		TargetURL:     baseURL,
		DataDir:       store.WebViewDataDir(),
		DefaultWidth:  1040,
		DefaultHeight: 720,
		Geometry: win.WindowGeometry{
			X:         cfg.WinX,
			Y:         cfg.WinY,
			W:         cfg.WinW,
			H:         cfg.WinH,
			ScreenW:   cfg.WinScreenW,
			ScreenH:   cfg.WinScreenH,
			Maximized: cfg.WinMax,
		},
		OnGeometryChange: svc.SaveWindowGeometry,
		TrayShowLabel:    trayShow,
		TrayQuitLabel:    trayQuit,
	})
	if err != nil {
		win.Logf("[ui] 打开桌面窗口失败: %v", err)
		fmt.Fprintf(os.Stderr, "打开桌面窗口失败: %v\n", err)
		os.Exit(1)
	}
}

func buildUIHandler(svc *core.Service, tun tunnel.Provider, onAgreementAccepted func()) http.Handler {
	return ui.NewHandler(ui.Hooks{
		Health:            func() string { return "ok" },
		TunnelStatus:      func(c context.Context) (any, error) { return tun.Health(c), nil },
		Locales:           i18n.SupportedLocales,
		GetConfig:         func() (any, error) { return svc.GetConfigView() },
		DetectGame:        func() (any, error) { return svc.DetectGameDirView() },
		ListAccounts:      func() (any, error) { return svc.ListAccounts() },
		AddAccount:        func(c context.Context, ch string) (any, error) { return svc.AddAccountByOAuth(c, ch) },
		BindChannel:       func(c context.Context, id, ch string) (any, error) { return svc.BindChannelByOAuth(c, id, ch) },
		SyncAccountLinks:  func(c context.Context, id string) (any, error) { return svc.SyncAccountLinks(c, id) },
		SetPrimaryChannel: func(id, ch string) (any, error) { return svc.SetPrimaryChannel(id, ch) },
		RemoveBinding:     func(id, ch string) (any, error) { return svc.RemoveBinding(id, ch) },
		MergeAccounts:     func(target, source string) (any, error) { return svc.MergeAccounts(target, source) },
		DeleteAccount:     svc.DeleteAccount,
		LoginAccount:      svc.LoginAccount,
		AuthCapabilities:  func() any { return svc.AuthCapabilities() },
		StartProtocolAuth: func(c context.Context, raw json.RawMessage) (any, error) {
			var req core.ProtocolAuthStartRequest
			if err := json.Unmarshal(raw, &req); err != nil {
				return nil, err
			}
			return svc.StartProtocolAuth(c, req)
		},
		PollProtocolAuth: func(c context.Context, sessionID string) (any, error) {
			return svc.PollProtocolAuth(c, sessionID)
		},
		SubmitProtocolGuard: func(c context.Context, raw json.RawMessage) (any, error) {
			var req core.ProtocolGuardCodeSubmitRequest
			if err := json.Unmarshal(raw, &req); err != nil {
				return nil, err
			}
			return svc.SubmitProtocolGuardCode(c, req)
		},
		CancelProtocolAuth: svc.CancelProtocolAuth,
		ListInstances:      func() any { return svc.ListInstances() },
		StopInstance:       svc.StopInstance,
		PickFolder:         svc.PickFolder,
		OpenLogs:           svc.OpenLogs,
		ClearCache:         svc.ClearCache,
		ReorderAccounts: func(ids []string) (any, error) {
			return svc.ReorderAccounts(ids)
		},
		UpdateAccount: func(id string, raw json.RawMessage) (any, error) {
			var patch core.AccountPatch
			if err := json.Unmarshal(raw, &patch); err != nil {
				return nil, err
			}
			return svc.UpdateAccount(id, patch)
		},
		Launch: func(c context.Context, raw json.RawMessage) (any, error) {
			var opts core.LaunchOptions
			if err := json.Unmarshal(raw, &opts); err != nil {
				return nil, err
			}
			return svc.LaunchAccountsWithOptions(c, opts)
		},
		Arrange: func(raw json.RawMessage) (any, error) {
			var req struct {
				Mode        string `json:"mode"`
				LayoutMode  string `json:"layout_mode"`
				Cols        int    `json:"cols"`
				Rows        int    `json:"rows"`
				SmallWindow *bool  `json:"small_window"`
			}
			if err := json.Unmarshal(raw, &req); err != nil {
				return nil, err
			}
			mode := req.Mode
			if mode == "" {
				mode = req.LayoutMode
			}
			res, err := svc.ArrangeInstances(mode, req.Cols, req.Rows, req.SmallWindow)
			if err != nil {
				return nil, err
			}
			return res, nil
		},
		PlanLayout: func(raw json.RawMessage) (any, error) {
			var req struct {
				Mode        string `json:"mode"`
				LayoutMode  string `json:"layout_mode"`
				Count       int    `json:"count"`
				Cols        int    `json:"cols"`
				Rows        int    `json:"rows"`
				SmallWindow *bool  `json:"small_window"`
			}
			if err := json.Unmarshal(raw, &req); err != nil {
				return nil, err
			}
			mode := req.Mode
			if mode == "" {
				mode = req.LayoutMode
			}
			return svc.PlanLayout(mode, req.Count, req.Cols, req.Rows, req.SmallWindow), nil
		},
		SaveConfig: func(raw json.RawMessage) (any, error) {
			var cfg core.Config
			if err := json.Unmarshal(raw, &cfg); err != nil {
				return nil, err
			}
			return svc.SaveConfigView(cfg)
		},
		GetStorageStats:        func() any { return svc.GetStorageStats() },
		FactoryReset:           svc.FactoryReset,
		ExportBackup:           func() (any, error) { return svc.ExportBackupDialog() },
		ImportBackup:           func() (any, error) { return svc.ImportBackupDialog() },
		CreateAccountShortcut:  func(id string) (any, error) { return svc.CreateAccountShortcut(id) },
		CreateGroupShortcut:    func(id string) (any, error) { return svc.CreateGroupShortcut(id) },
		CreateLauncherShortcut: func() (any, error) { return svc.CreateLauncherShortcut() },
		GetInstallStatus:       func() any { return svc.GetInstallStatus() },
		UpdateInstallMode: func(raw json.RawMessage) (any, error) {
			var req core.InstallModeUpdateRequest
			if err := json.Unmarshal(raw, &req); err != nil {
				return nil, err
			}
			return svc.UpdateInstallMode(req)
		},
		AcceptAgreement: func() (any, error) {
			view, err := svc.AcceptAgreement()
			if err == nil && onAgreementAccepted != nil {
				onAgreementAccepted()
			}
			return view, err
		},
		QuitApp: func() {
			time.Sleep(120 * time.Millisecond)
			win.QuitMainWindow()
		},
		FocusWindow: func() {
			if !win.FocusMainWindow() {
				_ = win.FocusWindowByTitle(windowTitle)
			}
		},
		WindowDrag:     win.StartMainWindowDrag,
		WindowResize:   win.StartMainWindowResize,
		WindowControl:  win.ControlMainWindow,
		WindowIsZoomed: win.MainWindowIsZoomed,
		CtlPing:        os.Getpid,
		ReleaseCheck: func(sinceBuild int) (any, error) {
			return svc.ReleaseCheck(sinceBuild)
		},
		ReleaseAnnouncements: func(since int) (any, error) {
			return svc.ReleaseAnnouncements(since)
		},
		UpdateReleaseState: func(raw json.RawMessage) (any, error) {
			var req struct {
				AnnSeen        *int `json:"ann_seen"`
				DismissedBuild *int `json:"dismissed_build"`
				PendingBuild   *int `json:"pending_build"`
			}
			if err := json.Unmarshal(raw, &req); err != nil {
				return nil, err
			}
			return svc.UpdateReleaseState(req.AnnSeen, req.DismissedBuild, req.PendingBuild)
		},
		GetProvenance: func(c context.Context, refresh bool) any {
			return svc.GetProvenance(c, refresh)
		},
		StartReleaseDownload: func(raw json.RawMessage) (any, error) {
			var latest release.Latest
			if err := json.Unmarshal(raw, &latest); err != nil {
				return nil, err
			}
			return svc.StartReleaseDownload(latest)
		},
		ReleaseDownloadStatus: func() any {
			return svc.ReleaseDownloadStatus()
		},
		CancelReleaseDownload: svc.CancelReleaseDownload,
		ApplyReleaseUpdate:    svc.ApplyReleaseUpdate,
		OpenExternalURL:       svc.OpenExternalURL,
		ToggleWall:            svc.ToggleWall,
		WallStatus:            svc.WallOpen,
		ListMonitors:          func() any { return svc.ListMonitors() },
		CaptureRunningRects:   func() (any, error) { return svc.CaptureRunningRects() },
		ListGroups:            func() (any, error) { return svc.ListGroups() },
		SaveGroup: func(raw json.RawMessage) (any, error) {
			var g core.LaunchGroup
			if err := json.Unmarshal(raw, &g); err != nil {
				return nil, err
			}
			return svc.SaveGroup(g)
		},
		DeleteGroup: svc.DeleteGroup,
		LaunchGroup: func(c context.Context, id string, skipFailed bool) (any, error) {
			return svc.LaunchGroup(c, id, skipFailed)
		},
		UpdateDockLayout: func(groupID, dockID string, raw json.RawMessage) (any, error) {
			var req struct {
				Preset     string `json:"preset"`
				LayoutJSON string `json:"layout_json"`
			}
			if err := json.Unmarshal(raw, &req); err != nil {
				return nil, err
			}
			return svc.UpdateDockLayout(groupID, dockID, req.Preset, req.LayoutJSON)
		},
		GetDockState: func(dockID string) (any, error) {
			return svc.DockHub().GetDockRuntimeState(dockID)
		},
		SaveDockState: func(raw json.RawMessage) (any, error) {
			var req struct {
				DockID        string    `json:"dock_id"`
				GroupID       string    `json:"group_id"`
				Preset        string    `json:"preset"`
				LayoutJSON    *string   `json:"layout_json"`
				AutoSwapFocus *bool     `json:"auto_swap_focus"`
				PrimaryKeys   *[]string `json:"primary_keys"`
				Persist       *bool     `json:"persist"`
				Action        string    `json:"action"`
				AccountID     string    `json:"account_id"`
				TargetDockID  string    `json:"target_dock_id"`
				TargetZone    string    `json:"target_zone"`
				HasRect       bool      `json:"has_rect"`
				X             int       `json:"x"`
				Y             int       `json:"y"`
				W             int       `json:"w"`
				H             int       `json:"h"`
			}
			if err := json.Unmarshal(raw, &req); err != nil {
				return nil, err
			}
			switch req.Action {
			case "detach":
				return svc.DockHub().DetachDockSlot(req.DockID, req.AccountID, req.X, req.Y, req.W, req.H)
			case "merge":
				return svc.DockHub().MergeDockInto(req.DockID, req.TargetDockID, req.TargetZone)
			default:
				hasRect := req.HasRect || (req.W >= 320 && req.H >= 240)
				return svc.DockHub().SaveDockRuntimeConfig(core.DockSaveOptions{
					DockID:        req.DockID,
					GroupID:       req.GroupID,
					Preset:        req.Preset,
					LayoutJSON:    req.LayoutJSON,
					AutoSwapFocus: req.AutoSwapFocus,
					PrimaryKeys:   req.PrimaryKeys,
					Persist:       req.Persist,
					HasRect:       hasRect,
					X:             req.X,
					Y:             req.Y,
					W:             req.W,
					H:             req.H,
				})
			}
		},
		DetachDockSlot: func(raw json.RawMessage) (any, error) {
			var req struct {
				DockID    string `json:"dock_id"`
				AccountID string `json:"account_id"`
				X         int    `json:"x"`
				Y         int    `json:"y"`
				W         int    `json:"w"`
				H         int    `json:"h"`
			}
			if err := json.Unmarshal(raw, &req); err != nil {
				return nil, err
			}
			return svc.DockHub().DetachDockSlot(req.DockID, req.AccountID, req.X, req.Y, req.W, req.H)
		},
		MergeDock: func(raw json.RawMessage) (any, error) {
			var req struct {
				SourceDockID string `json:"source_dock_id"`
				TargetDockID string `json:"target_dock_id"`
				DockID       string `json:"dock_id"`
				TargetZone   string `json:"target_zone"`
				Zone         string `json:"zone"`
			}
			if err := json.Unmarshal(raw, &req); err != nil {
				return nil, err
			}
			src := req.SourceDockID
			if src == "" {
				src = req.DockID
			}
			zone := req.TargetZone
			if zone == "" {
				zone = req.Zone
			}
			return svc.DockHub().MergeDockInto(src, req.TargetDockID, zone)
		},
		CloseDockGame: func(c context.Context, raw json.RawMessage) (any, error) {
			var req struct {
				DockID    string `json:"dock_id"`
				AccountID string `json:"account_id"`
				PID       uint32 `json:"pid"`
			}
			if err := json.Unmarshal(raw, &req); err != nil {
				return nil, err
			}
			return svc.DockHub().CloseDockGame(c, req.DockID, req.AccountID, req.PID)
		},
		CloseDockState: func(c context.Context, raw json.RawMessage) error {
			var req struct {
				DockID     string   `json:"dock_id"`
				StopGames  *bool    `json:"stop_games"`
				AccountIDs []string `json:"account_ids"`
				PIDs       []uint32 `json:"pids"`
			}
			if err := json.Unmarshal(raw, &req); err != nil {
				return err
			}
			stopGames := true
			if req.StopGames != nil {
				stopGames = *req.StopGames
			}
			return svc.DockHub().CloseDockRuntimeWithFallback(c, req.DockID, stopGames, req.AccountIDs, req.PIDs)
		},
	})
}

func parseDockRectFlag(raw string) (x, y, w, h int) {
	parts := strings.Split(strings.TrimSpace(raw), ",")
	if len(parts) != 4 {
		return 0, 0, 0, 0
	}
	v0, e0 := strconv.Atoi(strings.TrimSpace(parts[0]))
	v1, e1 := strconv.Atoi(strings.TrimSpace(parts[1]))
	v2, e2 := strconv.Atoi(strings.TrimSpace(parts[2]))
	v3, e3 := strconv.Atoi(strings.TrimSpace(parts[3]))
	if e0 != nil || e1 != nil || e2 != nil || e3 != nil {
		return 0, 0, 0, 0
	}
	return v0, v1, v2, v3
}
