// @summary 核心业务编排：OAuth 先登建号、多渠道绑定管理、合并与系统工具入口
package core

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"sky-launcher/internal/auth"
	"sky-launcher/internal/platform/win"
	"sky-launcher/internal/release"
	"sky-launcher/internal/runtime"
	"sky-launcher/internal/tunnel"
)

// CurrentSteamAccountID 为内置“当前 Steam 账号”虚拟账号 ID（0 Hook 原版启动）。
const CurrentSteamAccountID = "steam-current"

// Service 将 Store、Auth、Tunnel 与 Runtime 串联为控制面可直接调用的业务用例。
type Service struct {
	store      *Store
	auth       *auth.Registry
	protoAuth  *auth.ProtocolRegistry
	tunnel     tunnel.Provider
	runtime    runtime.Launcher
	guard      *RuntimeGuard
	dockHub    *DockStateHub
	downloader *release.Downloader

	protoMu       sync.Mutex
	protoSessions map[string]*managedProtocolSession

	provMu            sync.Mutex
	cachedProv        *release.ProvenanceResult
	cachedProvChecked bool

	wallMu             sync.Mutex
	wallStop           chan struct{}
	wallHooksOnce      sync.Once
	activeWallLayout   string
	lastSentWallLayout string

	activeGroupMu   sync.RWMutex
	activeGroupID   string
	activeGroupName string
}

// NewService 创建业务编排服务。
func NewService(store *Store, authReg *auth.Registry, tun tunnel.Provider, rt runtime.Launcher) *Service {
	if mgr, ok := rt.(*runtime.Manager); ok && store != nil {
		mgr.SetOnTgcUUID(store.SetAccountTgcUUID)
	}
	protoReg := auth.NewProtocolRegistry()
	auth.RegisterDefaultProtocols(protoReg)
	svc := &Service{
		store:         store,
		auth:          authReg,
		protoAuth:     protoReg,
		tunnel:        tun,
		runtime:       rt,
		downloader:    release.NewDownloader(),
		protoSessions: make(map[string]*managedProtocolSession),
	}
	var listFn func() []runtime.Instance
	if rt != nil {
		listFn = rt.List
	}
	svc.guard = NewRuntimeGuard(listFn, svc.runtimeGuardConfig)
	svc.dockHub = NewDockStateHub(svc)
	return svc
}

func (s *Service) GetConfig() (Config, error)         { return s.store.LoadConfig() }
func (s *Service) GetConfigView() (ConfigView, error) { return s.store.LoadConfigView() }
func (s *Service) SaveConfig(c Config) (Config, error) {
	saved, err := s.store.SaveConfig(c)
	if err != nil {
		return saved, err
	}
	if s.guard != nil {
		s.guard.SyncMouseGuardConfig(saved.MouseArbiter, saved.MouseArbiterMin)
	}
	s.runtime.UpdateWindowTitles(saved.MaskTitles)
	s.resetWallLayoutCache(saved.DefaultLayoutMode)
	s.RefreshWall()
	return saved, nil
}
func (s *Service) SaveConfigView(c Config) (ConfigView, error) {
	saved, err := s.SaveConfig(c)
	if err != nil {
		return ConfigView{}, err
	}
	return s.store.configViewFrom(saved), nil
}
func (s *Service) ListAccounts() ([]Account, error) { return s.store.ListAccounts() }
func (s *Service) DeleteAccount(id string) error    { return s.store.DeleteAccount(id) }
func (s *Service) UpdateAccount(id string, p AccountPatch) (Account, error) {
	acc, err := s.store.UpdateAccount(id, p)
	if err != nil {
		return acc, err
	}
	if p.Label != nil {
		mask := false
		if cfg, cErr := s.store.LoadConfig(); cErr == nil {
			mask = cfg.MaskTitles
		}
		s.runtime.UpdateInstanceLabel(id, acc.Label, mask)
		s.RefreshWall()
	}
	return acc, nil
}
func (s *Service) ReorderAccounts(ids []string) ([]Account, error) {
	return s.store.ReorderAccounts(ids)
}
func (s *Service) SetPrimaryChannel(id, ch string) (Account, error) {
	return s.store.SetPrimaryChannel(id, auth.Channel(ch))
}
func (s *Service) RemoveBinding(id, ch string) (Account, error) {
	return s.store.RemoveBinding(id, auth.Channel(ch))
}
func (s *Service) MergeAccounts(targetID, sourceID string) (Account, error) {
	return s.store.MergeAccounts(targetID, sourceID)
}
func (s *Service) ListInstances() []runtime.Instance { return s.runtime.List() }
func (s *Service) StopInstance(ctx context.Context, id string) error {
	var pid uint32
	for _, inst := range s.runtime.List() {
		if inst.InstanceID == id {
			pid = inst.PID
			break
		}
	}
	err := s.runtime.Stop(ctx, id)
	if pid != 0 && s.guard != nil {
		s.guard.ForgetPID(pid)
	}
	s.RefreshWall()
	return err
}

// LayoutPlanResult 描述窗口布局规划结果（含主屏工作区、生效模式、可行性原因与目标矩形序列）。
type LayoutPlanResult = win.LayoutPlanDetail

// ArrangeResult 描述窗口排列执行结果（含实际生效模式与回退原因）。
type ArrangeResult struct {
	Arranged int    `json:"arranged"`
	Mode     string `json:"mode"`
	Feasible bool   `json:"feasible"`
	Reason   string `json:"reason,omitempty"`
}

// ArrangeInstances 按指定布局模式（默认回退全局配置）重新排列所有存活游戏窗口。
func (s *Service) ArrangeInstances(mode string, cols, rows int, smallWindow *bool) (ArrangeResult, error) {
	cfg, err := s.store.LoadConfig()
	if err != nil {
		return ArrangeResult{}, err
	}
	if mode == "" {
		mode = cfg.DefaultLayoutMode
	}
	smallWin := cfg.SmallWindow
	if smallWindow != nil {
		smallWin = *smallWindow
	}
	minW, minH := win.EngineMinW, win.EngineMinH
	if smallWin {
		minW, minH = cfg.SmallWindowMinW, cfg.SmallWindowMinH
	}
	count, err := s.runtime.Arrange(mode, cols, rows, smallWin, minW, minH)
	if err != nil {
		return ArrangeResult{}, err
	}
	plan := win.PlanLayoutWithDetail(mode, count, win.MonitorWorkArea(), cols, rows, smallWin, minW, minH)
	activeMode := plan.Mode
	if plan.Feasible && mode != "" {
		activeMode = mode
	}
	s.setActiveWallLayout(activeMode)
	return ArrangeResult{
		Arranged: count,
		Mode:     plan.Mode,
		Feasible: plan.Feasible,
		Reason:   plan.Reason,
	}, nil
}

// PlanLayout 根据主屏工作区与配置预览指定窗口数量的纯几何布局方案。
func (s *Service) PlanLayout(mode string, count, cols, rows int, smallWindow *bool) LayoutPlanResult {
	cfg, _ := s.store.LoadConfig()
	if mode == "" {
		mode = cfg.DefaultLayoutMode
	}
	smallWin := cfg.SmallWindow
	if smallWindow != nil {
		smallWin = *smallWindow
	}
	minW, minH := win.EngineMinW, win.EngineMinH
	if smallWin {
		minW, minH = cfg.SmallWindowMinW, cfg.SmallWindowMinH
	}
	wa := win.MonitorWorkArea()
	return win.PlanLayoutWithDetail(mode, count, wa, cols, rows, smallWin, minW, minH)
}

// SaveWindowGeometry 将主控台窗口几何快照写入 config.json，不触发游戏窗口标题刷新。
func (s *Service) SaveWindowGeometry(g win.WindowGeometry) {
	if err := s.store.SaveWindowGeometry(g); err != nil {
		win.Logf("[config] 保存主窗口几何失败: %v", err)
	}
}

// AddAccountResult 描述 OAuth 建号结果（若检测到同 TgcUUID 已有账号则附带合并提醒）。
type AddAccountResult struct {
	Account     Account       `json:"account"`
	DuplicateOf *DuplicateRef `json:"duplicate_of,omitempty"`
}

// AddAccountByOAuth 先弹出手机版 OAuth 窗口完成登录，直连解析 TGC 唯一 UUID 与云端关联渠道后再落盘建号。
func (s *Service) AddAccountByOAuth(ctx context.Context, chName string) (AddAccountResult, error) {
	ch := auth.Channel(chName)
	prov, ok := s.auth.Get(ch)
	if !ok {
		if s.protoAuth.Has(ch) {
			return AddAccountResult{}, fmt.Errorf("%s 仅支持协议扫码登录，请使用扫码路线", chName)
		}
		return AddAccountResult{}, fmt.Errorf("不支持的渠道: %s", chName)
	}
	nonce := randomHex4()
	stagingDir := s.store.StagingProfileDir(ch, nonce)
	proxyURL := s.resolveOAuthProxy(ctx, "oauth-add-"+nonce)
	cred, err := prov.Acquire(ctx, auth.AcquireOptions{
		ProfileDir: stagingDir,
		Silent:     false,
		ProxyURL:   proxyURL,
	})
	if err != nil {
		_ = os.RemoveAll(stagingDir)
		return AddAccountResult{}, err
	}

	profile := s.resolveTgcProfileBestEffort(ctx, cred, proxyURL)
	acc, dup, err := s.store.UpsertFromOAuth("", cred, profile)
	if err != nil {
		_ = os.RemoveAll(stagingDir)
		return AddAccountResult{}, err
	}

	targetProf := s.store.ProfileDir(acc.ID, cred.Channel)
	if mvErr := win.MoveOrReplaceProfileDir(stagingDir, targetProf); mvErr != nil {
		win.Logf("[auth] 迁移 OAuth Cookie 目录失败 (%s -> %s): %v", stagingDir, targetProf, mvErr)
	}
	if refreshed, fErr := s.findAccount(acc.ID); fErr == nil {
		acc = refreshed
	}
	return AddAccountResult{Account: acc, DuplicateOf: dup}, nil
}

// BindChannelByOAuth 为已有账号授权/绑定一个登录渠道，并同步最新云端关联信息。
func (s *Service) BindChannelByOAuth(ctx context.Context, accountID, chName string) (Account, error) {
	ch := auth.Channel(chName)
	prov, ok := s.auth.Get(ch)
	if !ok {
		if s.protoAuth.Has(ch) {
			return Account{}, fmt.Errorf("%s 仅支持协议扫码登录，请使用扫码路线", chName)
		}
		return Account{}, fmt.Errorf("不支持的渠道: %s", chName)
	}
	accBefore, err := s.findAccount(accountID)
	if err != nil {
		return Account{}, err
	}
	profDir := s.store.ProfileDir(accountID, ch)
	// 若目标渠道尚未在本机授权成功，先清理上次失败可能残留的半成品 Cookie（如失效 sessionid / 风控标记），避免干扰本次登录。
	alreadyAuthorized := false
	for _, b := range accBefore.Bindings {
		if b.Channel == ch && (b.Authorized || b.LastLoginAt != "") {
			alreadyAuthorized = true
			break
		}
	}
	if !alreadyAuthorized {
		_ = os.RemoveAll(profDir)
	}
	proxyURL := s.resolveOAuthProxy(ctx, "oauth-bind-"+accountID)
	cred, err := prov.Acquire(ctx, auth.AcquireOptions{
		ProfileDir: profDir,
		Silent:     false,
		ProxyURL:   proxyURL,
	})
	if err != nil {
		return Account{}, err
	}
	win.SlimWebViewProfile(profDir)

	var profile *auth.TgcProfile
	if !s.isAccountRunning(accountID) {
		profile = s.resolveTgcProfileBestEffort(ctx, cred, proxyURL)
	}
	acc, _, err := s.store.UpsertFromOAuth(accountID, cred, profile)
	if err != nil {
		return Account{}, err
	}
	if refreshed, fErr := s.findAccount(acc.ID); fErr == nil {
		return refreshed, nil
	}
	return acc, nil
}

// SyncAccountLinks 直连 TGC 服务端刷新指定账号的唯一 UUID 与全部云端关联渠道（运行中账号禁止调用以防顶号）。
func (s *Service) SyncAccountLinks(ctx context.Context, accountID string) (Account, error) {
	if s.isAccountRunning(accountID) {
		return Account{}, errors.New("账号正在运行中，请先停止游戏后再刷新云端关联（避免顶号下线）")
	}
	acc, err := s.findAccount(accountID)
	if err != nil {
		return Account{}, err
	}
	cfg, err := s.store.LoadConfig()
	if err != nil || !cfg.GameValid {
		return Account{}, errors.New("游戏路径无效，无法直连解析云端关联")
	}
	cands := candidateChannels(acc, true)
	proxyURL := s.resolveOAuthProxy(ctx, "sync-"+accountID)

	var cred *auth.Credential
	for _, ch := range cands {
		if c, cErr := s.store.LoadCredential(acc.ID, ch); cErr == nil && c != nil && time.Until(c.ExpiresAt) > 2*time.Minute {
			cred = c
			break
		}
	}
	if cred == nil {
		for _, ch := range cands {
			c, aErr := s.acquireChannel(ctx, acc.ID, ch, true, true, 12)
			if aErr == nil && c != nil {
				cred = c
				break
			}
		}
	}
	if cred == nil {
		return Account{}, errors.New("当前无有效凭证且静默续期失败，请先重新登录任意已授权渠道")
	}
	profile, err := auth.ResolveTgcProfile(ctx, cfg.GameDir, cred, proxyURL)
	if err != nil {
		return Account{}, fmt.Errorf("刷新云端关联失败: %w", err)
	}
	updated, _, err := s.store.ApplyTgcProfile(acc.ID, profile)
	if err != nil {
		return Account{}, err
	}
	if refreshed, fErr := s.findAccount(updated.ID); fErr == nil {
		return refreshed, nil
	}
	return updated, nil
}

// LoginAccount 为指定账号（及指定或首选渠道）执行 OAuth 登录或静默续期。
func (s *Service) LoginAccount(ctx context.Context, id, chName string, silent bool) error {
	acc, err := s.findAccount(id)
	if err != nil {
		return err
	}
	ch := acc.Channel
	if chName != "" {
		ch = auth.Channel(chName)
	}
	if _, err := s.acquireChannel(ctx, acc.ID, ch, silent, false, 0); err != nil {
		s.store.SetBindingError(acc.ID, ch, err.Error())
		return err
	}
	return nil
}

// DetectGameDir 重新探测本机 Steam 光遇国际服安装路径并保存。
func (s *Service) DetectGameDir() (Config, error) {
	cfg, err := s.store.LoadConfig()
	if err != nil {
		return cfg, err
	}
	if dir := win.DetectGlobalSkyDir(); dir != "" {
		cfg.GameDir = dir
		if cfg.MirrorRoot == "" {
			cfg.MirrorRoot = win.DefaultMirrorRoot(dir)
		}
	}
	return s.store.SaveConfig(cfg)
}

// DetectGameDirView 自动扫描游戏目录并返回含用户协议确认状态的 ConfigView。
func (s *Service) DetectGameDirView() (ConfigView, error) {
	saved, err := s.DetectGameDir()
	if err != nil {
		return ConfigView{}, err
	}
	return s.store.configViewFrom(saved), nil
}

// RecoverRunningInstances 启动时接管遗留运行中的 Sky.exe 实例，并清理孤立的临时 OAuth 目录。
func (s *Service) RecoverRunningInstances() {
	_ = os.RemoveAll(filepath.Join(s.store.BaseDir(), "tmp-oauth"))
	cfg, _ := s.store.LoadConfig()
	mirrorRoot := cfg.MirrorRoot
	if mirrorRoot == "" {
		mirrorRoot = win.DefaultMirrorRoot(cfg.GameDir)
	}
	labels := map[string]string{CurrentSteamAccountID: "Steam"}
	if list, err := s.store.ListAccounts(); err == nil {
		for _, a := range list {
			labels[a.ID] = a.Label
		}
	}
	s.runtime.Recover(mirrorRoot, labels, cfg.MaskTitles)
}

func (s *Service) PickFolder(title string) (string, error) { return win.PickFolder(title) }

func (s *Service) OpenLogs() error {
	if p := win.LogFilePath(); p != "" {
		return win.SelectFileInExplorer(p)
	}
	return win.OpenFolder(s.store.BaseDir())
}

func (s *Service) ClearCache() error {
	if len(s.runtime.List()) > 0 {
		return fmt.Errorf("仍有运行中的游戏实例，请先关闭后再清理缓存")
	}
	cfg, _ := s.store.LoadConfig()
	return s.store.ClearCache(cfg.MirrorRoot)
}

func (s *Service) resolveOAuthProxy(ctx context.Context, key string) string {
	if cfg, err := s.store.LoadConfig(); err == nil && cfg.OAuthProxy != "" {
		return cfg.OAuthProxy
	}
	if netProf, err := s.tunnel.Prepare(ctx, key); err == nil && netProf.HTTPProxy != "" {
		return netProf.HTTPProxy
	}
	return win.SystemHTTPProxy()
}

func (s *Service) findAccount(id string) (Account, error) {
	list, err := s.store.ListAccounts()
	if err != nil {
		return Account{}, err
	}
	for _, a := range list {
		if a.ID == id {
			return a, nil
		}
	}
	return Account{}, fmt.Errorf("未找到账号: %s", id)
}

func (s *Service) isAccountRunning(accountID string) bool {
	for _, inst := range s.runtime.List() {
		if inst.InstanceID == accountID {
			return true
		}
	}
	return false
}

func (s *Service) resolveTgcProfileBestEffort(ctx context.Context, cred *auth.Credential, proxyURL string) *auth.TgcProfile {
	cfg, err := s.store.LoadConfig()
	if err != nil || !cfg.GameValid {
		return nil
	}
	profile, err := auth.ResolveTgcProfile(ctx, cfg.GameDir, cred, proxyURL)
	if err != nil {
		win.Logf("[auth] 解析 TGC 账号关联失败（已降级本地建号）: %v", err)
		return nil
	}
	win.Logf("[auth] 解析 TGC 账号成功 links=%d", len(profile.Links))
	return profile
}

func (s *Service) acquireChannel(ctx context.Context, accountID string, ch auth.Channel, silent, failOnly bool, silentSec int) (*auth.Credential, error) {
	profDir := s.store.ProfileDir(accountID, ch)
	proxyURL := s.resolveOAuthProxy(ctx, "oauth-"+accountID)
	if silent {
		if cred, ok := s.tryProtocolSilentRefresh(ctx, accountID, ch, proxyURL); ok {
			return cred, nil
		}
		if failOnly && !win.HasSavedCookies(profDir) && s.protoAuth.Has(ch) {
			return nil, fmt.Errorf("%s 协议会话已失效，请重新扫码登录", ch)
		}
	}
	prov, ok := s.auth.Get(ch)
	if !ok {
		if s.protoAuth.Has(ch) {
			return nil, fmt.Errorf("%s 仅支持协议扫码登录，请重新扫码授权", ch)
		}
		return nil, fmt.Errorf("渠道未注册: %s", ch)
	}
	// 若该渠道尚未成功授权过，清理上次失败可能残留的脏 Cookie（如 Akamai 风控标记），避免污染本次登录。
	if !silent {
		if acc, fErr := s.findAccount(accountID); fErr == nil {
			for _, b := range acc.Bindings {
				if b.Channel == ch && !b.Authorized && b.LastLoginAt == "" {
					_ = os.RemoveAll(profDir)
					break
				}
			}
		}
	}
	cred, err := prov.Acquire(ctx, auth.AcquireOptions{
		ProfileDir:       profDir,
		Silent:           silent,
		SilentFailOnly:   failOnly,
		SilentTimeoutSec: silentSec,
		ProxyURL:         proxyURL,
	})
	if err != nil {
		return nil, err
	}
	win.SlimWebViewProfile(profDir)

	var profile *auth.TgcProfile
	if !silent && !s.isAccountRunning(accountID) {
		if acc, fErr := s.findAccount(accountID); fErr == nil && (acc.TgcUUID == "" || len(acc.Bindings) <= 1) {
			profile = s.resolveTgcProfileBestEffort(ctx, cred, proxyURL)
		}
	}
	_, _, _ = s.store.UpsertFromOAuth(accountID, cred, profile)
	return cred, nil
}

func randomHex4() string {
	var b [4]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}
