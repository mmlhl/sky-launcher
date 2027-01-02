// @summary 配置、多渠道绑定账号模型与按账号 ID 隔离的本地持久化
package core

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"sky-launcher/internal/auth"
	"sky-launcher/internal/i18n"
	"sky-launcher/internal/platform/win"
	"sky-launcher/internal/release"
	"sky-launcher/internal/runtime"
)

const (
	SteamModeAuto   = "auto"
	SteamModeNative = "native"
	SteamModeStub   = "stub"

	// CurrentAgreementVersion 表示当前要求确认的首次使用协议版本号。
	CurrentAgreementVersion = 1

	// defaultLaunchStagger 多开/启动组顺序拉起相邻客户端的默认错峰间隔（配合标题守卫摊平启动峰值）。
	defaultLaunchStagger = 800 * time.Millisecond

	cleanupWebViewMarker = ".cleanup_webview_on_exit"
)

// Config 描述启动器全局配置。
type Config struct {
	GameDir                  string `json:"game_dir"`
	MirrorRoot               string `json:"mirror_root"`
	SteamMode                string `json:"steam_mode"`
	SteamGameLang            string `json:"steam_game_lang,omitempty"`
	OAuthProxy               string `json:"oauth_proxy"`
	AutoFailover             bool   `json:"auto_failover"`
	LaunchStaggerMs          int    `json:"launch_stagger_ms,omitempty"`
	MaxLaunchFailures        int    `json:"max_launch_failures,omitempty"`
	AutoEnter                bool   `json:"auto_enter"`
	DefaultQualityMode       string `json:"default_quality_mode"`
	DefaultQualityFps        int    `json:"default_quality_fps"`
	DefaultDisplayMode       string `json:"default_display_mode"`
	SmallWindow              bool   `json:"small_window"`
	SmallWindowMinW          int    `json:"small_window_min_w"`
	SmallWindowMinH          int    `json:"small_window_min_h"`
	DefaultLayoutMode        string `json:"default_layout_mode"`
	MaskTitles               bool   `json:"mask_titles"`
	RailWidth                int    `json:"rail_width"`
	Locale                   string `json:"locale"`
	WinX                     int    `json:"win_x,omitempty"`
	WinY                     int    `json:"win_y,omitempty"`
	WinW                     int    `json:"win_w,omitempty"`
	WinH                     int    `json:"win_h,omitempty"`
	WinScreenW               int    `json:"win_screen_w,omitempty"`
	WinScreenH               int    `json:"win_screen_h,omitempty"`
	WinMax                   bool   `json:"win_max,omitempty"`
	MouseArbiter             bool   `json:"mouse_arbiter"`
	MouseArbiterMin          int    `json:"mouse_arbiter_min"`
	IdlePowerSave            bool   `json:"idle_power_save"`
	IdleCPUCap               int    `json:"idle_cpu_cap"`
	IdleTrimSec              int    `json:"idle_trim_sec"`
	WallX                    int    `json:"wall_x,omitempty"`
	WallY                    int    `json:"wall_y,omitempty"`
	WallW                    int    `json:"wall_w,omitempty"`
	WallH                    int    `json:"wall_h,omitempty"`
	Initialized              bool   `json:"initialized,omitempty"`
	AgreementAcceptedVersion int    `json:"agreement_accepted_version,omitempty"`
	ReleaseAnnSeen           int    `json:"release_ann_seen,omitempty"`
	UpdateDismissedBuild     int    `json:"update_dismissed_build,omitempty"`
	UpdatePendingBuild       int    `json:"update_pending_build,omitempty"`
	GameValid                bool   `json:"game_valid"`
	SteamRunning             bool   `json:"steam_running"`
	SteamLoggedIn            bool   `json:"steam_logged_in"`
	SteamActiveID            string `json:"steam_active_id,omitempty"`
	DataDir                  string `json:"data_dir"`
	SameDriveOK              bool   `json:"same_drive_ok"`
}

// LaunchStagger 返回多开顺序拉起相邻客户端的平滑错峰间隔：
// 0 = 默认 800ms；负数 = 0（关闭错峰）；正数钳制在 100ms~5000ms。
func (c Config) LaunchStagger() time.Duration {
	if c.LaunchStaggerMs < 0 {
		return 0
	}
	if c.LaunchStaggerMs == 0 {
		return defaultLaunchStagger
	}
	ms := c.LaunchStaggerMs
	if ms < 100 {
		ms = 100
	}
	if ms > 5000 {
		ms = 5000
	}
	return time.Duration(ms) * time.Millisecond
}

// MaxConsecutiveLaunchFailures 返回多开连续启动失败熔断阈值：
// 0 = 默认 3 次；负数 = 0（关闭）；正数钳制在 1~10 次。
func (c Config) MaxConsecutiveLaunchFailures() int {
	return runtime.NormalizeMaxLaunchFailures(c.MaxLaunchFailures)
}

// ConfigView 描述供控制面前端展示的全局配置视图（包含协议确认状态等派生字段）。
type ConfigView struct {
	Config
	AgreementAccepted bool   `json:"agreement_accepted"`
	AgreementVersion  int    `json:"agreement_version"`
	AppVersion        string `json:"app_version"`
	AppBuild          int    `json:"app_build"`
	AppBuildRaw       string `json:"app_build_raw"`
	AppBuildTime      string `json:"app_build_time"`
	IsDevBuild        bool   `json:"is_dev_build"`
	GitHubURL         string `json:"github_url"`
	TrustedRepo       string `json:"trusted_repo"`
}

// ChannelBinding 描述绑定在同一个游戏账号下的某个登录渠道。
type ChannelBinding struct {
	Channel         auth.Channel   `json:"channel"`
	PlayerID        string         `json:"player_id"`
	Alias           string         `json:"alias,omitempty"`
	AuthRoute       auth.RouteKind `json:"auth_route,omitempty"`
	Authorized      bool           `json:"authorized"`
	SessionSaved    bool           `json:"session_saved"`
	LastLoginAt     string         `json:"last_login_at,omitempty"`
	LastError       string         `json:"last_error,omitempty"`
	TokenValid      bool           `json:"token_valid"`
	TokenValidUntil string         `json:"token_valid_until,omitempty"`
}

// DuplicateRef 表示检测到相同 TgcUUID 的另一条账号记录。
type DuplicateRef struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

// Account 描述单个游戏账号及其绑定的全部登录渠道（不含明文 token）。
type Account struct {
	ID                  string           `json:"id"`
	Label               string           `json:"label"`
	Channel             auth.Channel     `json:"channel"`
	TgcUUID             string           `json:"tgc_uuid,omitempty"`
	Bindings            []ChannelBinding `json:"bindings"`
	Duplicates          []DuplicateRef   `json:"duplicates,omitempty"`
	CreatedAt           string           `json:"created_at,omitempty"`
	LastLoginAt         string           `json:"last_login_at,omitempty"`
	Tags                []string         `json:"tags,omitempty"`
	QualityMode         string           `json:"quality_mode,omitempty"`
	QualityFps          int              `json:"quality_fps,omitempty"`
	DisplayMode         string           `json:"display_mode,omitempty"`
	AutoEnterMode       string           `json:"auto_enter_mode,omitempty"`
	LastError           string           `json:"last_error,omitempty"`
	TokenValid          bool             `json:"token_valid"`
	TokenValidUntil     string           `json:"token_valid_until,omitempty"`
	SessionSaved        bool             `json:"session_saved"`
	MatchesCurrentSteam bool             `json:"matches_current_steam,omitempty"`
}

// Store 管理 %APPDATA%\SkyLauncher 下按账号 ID 隔离的数据目录。
type Store struct {
	baseDir string
	mu      sync.Mutex
}

// DefaultDataDir 返回默认运行期数据目录 %APPDATA%\SkyLauncher。
func DefaultDataDir() string {
	appData := os.Getenv("APPDATA")
	if appData == "" {
		appData, _ = os.UserConfigDir()
	}
	return filepath.Join(appData, AppName)
}

// NewStore 创建本地存储实例。
func NewStore(baseDir string) (*Store, error) {
	if baseDir == "" {
		baseDir = DefaultDataDir()
	}
	if err := os.MkdirAll(baseDir, 0o755); err != nil {
		return nil, err
	}
	return &Store{baseDir: baseDir}, nil
}

func (s *Store) BaseDir() string        { return s.baseDir }
func (s *Store) StubCacheDir() string   { return filepath.Join(s.baseDir, "stubs") }
func (s *Store) WebViewDataDir() string { return filepath.Join(s.baseDir, "webview-main") }

// AccountDir 返回单个账号的专属数据目录 accounts/<accountID>/。
func (s *Store) AccountDir(accountID string) string {
	return filepath.Join(s.baseDir, "accounts", accountID)
}

// TokenPath 返回指定账号指定渠道的 DPAPI 凭证路径。
func (s *Store) TokenPath(accountID string, ch auth.Channel) string {
	return filepath.Join(s.AccountDir(accountID), "tokens", string(ch)+".dat")
}

// ProtocolCookiesPath 返回指定账号指定渠道的 DPAPI 协议会话 Cookie 路径（用于纯 HTTP 静默续期）。
func (s *Store) ProtocolCookiesPath(accountID string, ch auth.Channel) string {
	return filepath.Join(s.AccountDir(accountID), "tokens", string(ch)+".proto.dat")
}

// ProfileDir 返回指定账号指定渠道的 WebView2 Cookie 目录。
func (s *Store) ProfileDir(accountID string, ch auth.Channel) string {
	return filepath.Join(s.AccountDir(accountID), "profiles", string(ch))
}

// StagingProfileDir 返回新增账号首次登录时的临时 WebView2 Cookie 目录。
func (s *Store) StagingProfileDir(ch auth.Channel, nonce string) string {
	return filepath.Join(s.baseDir, "tmp-oauth", string(ch)+"-"+nonce)
}

// LoadConfig 读取配置；首次启动时自动探测国际服目录、Steam 状态并填充默认值。
func (s *Store) LoadConfig() (Config, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.loadConfigLocked(), nil
}

func (s *Store) loadConfigLocked() Config {
	p := filepath.Join(s.baseDir, "config.json")
	var cfg Config
	if raw, err := os.ReadFile(p); err == nil {
		_ = json.Unmarshal(raw, &cfg)
	} else {
		cfg.SteamMode = SteamModeAuto
		cfg.GameDir = win.DetectGlobalSkyDir()
	}
	if !cfg.Initialized {
		cfg.AutoEnter = true
		cfg.AutoFailover = true
		cfg.MouseArbiter = true
		cfg.MouseArbiterMin = 3
		cfg.Initialized = true
	}
	s.normalizeAndEnrichConfig(&cfg)
	return cfg
}

// LoadConfigView 读取全局配置并构造包含派生字段的配置视图。
func (s *Store) LoadConfigView() (ConfigView, error) {
	cfg, err := s.LoadConfig()
	if err != nil {
		return ConfigView{}, err
	}
	return s.configViewFrom(cfg), nil
}

func (s *Store) configViewFrom(cfg Config) ConfigView {
	return ConfigView{
		Config:            cfg,
		AgreementAccepted: cfg.AgreementAcceptedVersion >= CurrentAgreementVersion,
		AgreementVersion:  cfg.AgreementAcceptedVersion,
		AppVersion:        Version,
		AppBuild:          BuildNumber(),
		AppBuildRaw:       Build,
		AppBuildTime:      BuildTime,
		IsDevBuild:        IsDevBuild(),
		GitHubURL:         release.GitHubURL,
		TrustedRepo:       release.TrustedRepo,
	}
}

// FlushPendingWebViewCleanup 若存在待清理标记文件，则尽力删除 WebView2 缓存目录并移除标记。
func (s *Store) FlushPendingWebViewCleanup() {
	s.mu.Lock()
	defer s.mu.Unlock()

	marker := filepath.Join(s.baseDir, cleanupWebViewMarker)
	if _, err := os.Stat(marker); err != nil {
		return
	}
	_ = os.RemoveAll(s.WebViewDataDir())
	if entries, err := os.ReadDir(s.baseDir); err == nil {
		for _, ent := range entries {
			if strings.HasPrefix(ent.Name(), "webview-dock-") {
				_ = os.RemoveAll(filepath.Join(s.baseDir, ent.Name()))
			}
		}
	}
	_ = os.Remove(marker)
}

// SaveConfig 保存配置到本地 JSON。
func (s *Store) SaveConfig(cfg Config) (Config, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	cfg.Initialized = true
	cfg.OAuthProxy = strings.TrimSpace(cfg.OAuthProxy)
	if cfg.GameDir != "" {
		cfg.GameDir = filepath.Clean(cfg.GameDir)
		if cfg.GameDir == "." {
			cfg.GameDir = ""
		}
	}
	// 前端保存设置时若未携带主窗口或监控墙几何字段，分别保留磁盘中已记录的窗口位置与尺寸；
	// 同时保留已签署的最高用户协议版本号，避免普通设置保存将其意外清零。
	needWinPrev := cfg.WinW == 0 && cfg.WinH == 0 && cfg.WinScreenW == 0
	needWallPrev := cfg.WallW == 0 && cfg.WallH == 0
	if raw, err := os.ReadFile(filepath.Join(s.baseDir, "config.json")); err == nil {
		var prev Config
		if json.Unmarshal(raw, &prev) == nil {
			if needWinPrev {
				cfg.WinX = prev.WinX
				cfg.WinY = prev.WinY
				cfg.WinW = prev.WinW
				cfg.WinH = prev.WinH
				cfg.WinScreenW = prev.WinScreenW
				cfg.WinScreenH = prev.WinScreenH
				cfg.WinMax = prev.WinMax
			}
			if needWallPrev {
				cfg.WallX = prev.WallX
				cfg.WallY = prev.WallY
				cfg.WallW = prev.WallW
				cfg.WallH = prev.WallH
			}
			if prev.AgreementAcceptedVersion > cfg.AgreementAcceptedVersion {
				cfg.AgreementAcceptedVersion = prev.AgreementAcceptedVersion
			}
			if cfg.ReleaseAnnSeen == 0 && cfg.UpdateDismissedBuild == 0 && cfg.UpdatePendingBuild == 0 {
				cfg.ReleaseAnnSeen = prev.ReleaseAnnSeen
				cfg.UpdateDismissedBuild = prev.UpdateDismissedBuild
				cfg.UpdatePendingBuild = prev.UpdatePendingBuild
			}
		}
	}
	s.normalizeAndEnrichConfig(&cfg)

	raw, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return cfg, err
	}
	if err := os.WriteFile(filepath.Join(s.baseDir, "config.json"), raw, 0o600); err != nil {
		return cfg, err
	}
	return cfg, nil
}

// SaveWindowGeometry 仅更新持久化中的主窗口几何快照，不触发游戏窗口标题刷新。
func (s *Store) SaveWindowGeometry(g win.WindowGeometry) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	cfg := s.loadConfigLocked()
	cfg.WinX = g.X
	cfg.WinY = g.Y
	cfg.WinW = g.W
	cfg.WinH = g.H
	cfg.WinScreenW = g.ScreenW
	cfg.WinScreenH = g.ScreenH
	cfg.WinMax = g.Maximized

	raw, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(s.baseDir, "config.json"), raw, 0o600)
}

// SaveWallGeometry 仅更新持久化中的监控墙窗口位置与尺寸快照。
func (s *Store) SaveWallGeometry(x, y, w, h int) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	cfg := s.loadConfigLocked()
	cfg.WallX = x
	cfg.WallY = y
	cfg.WallW = w
	cfg.WallH = h

	raw, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(s.baseDir, "config.json"), raw, 0o600)
}

func (s *Store) normalizeAndEnrichConfig(cfg *Config) {
	cfg.SteamMode = normalizeSteamMode(cfg.SteamMode)
	cfg.SteamGameLang = runtime.NormalizeSteamLanguage(cfg.SteamGameLang)
	if cfg.MirrorRoot == "" && cfg.GameDir != "" {
		cfg.MirrorRoot = win.DefaultMirrorRoot(cfg.GameDir)
	}
	if cfg.SmallWindowMinW <= 0 {
		cfg.SmallWindowMinW = win.DefaultSmallFloorW
	} else if cfg.SmallWindowMinW < win.HardSmallFloorW {
		cfg.SmallWindowMinW = win.HardSmallFloorW
	}
	if cfg.SmallWindowMinH <= 0 {
		cfg.SmallWindowMinH = win.DefaultSmallFloorH
	} else if cfg.SmallWindowMinH < win.HardSmallFloorH {
		cfg.SmallWindowMinH = win.HardSmallFloorH
	}
	if cfg.DefaultLayoutMode == "" {
		cfg.DefaultLayoutMode = "tile"
	}
	if cfg.RailWidth < 220 || cfg.RailWidth > 520 {
		cfg.RailWidth = 264
	}
	if cfg.MouseArbiterMin < 0 {
		cfg.MouseArbiterMin = -1
	} else if cfg.MouseArbiterMin == 0 {
		cfg.MouseArbiterMin = 3
	} else if cfg.MouseArbiterMin > 60 {
		cfg.MouseArbiterMin = 60
	}
	if cfg.IdleCPUCap <= 0 {
		cfg.IdleCPUCap = 0
	} else if cfg.IdleCPUCap < 15 {
		cfg.IdleCPUCap = 15
	} else if cfg.IdleCPUCap > 100 {
		cfg.IdleCPUCap = 100
	}
	if cfg.IdleTrimSec <= 0 {
		cfg.IdleTrimSec = 0
	} else if cfg.IdleTrimSec < 15 {
		cfg.IdleTrimSec = 15
	} else if cfg.IdleTrimSec > 600 {
		cfg.IdleTrimSec = 600
	}
	if strings.TrimSpace(cfg.Locale) != "" {
		cfg.Locale = i18n.NormalizeLocale(cfg.Locale)
	}
	cfg.DefaultQualityMode = runtime.NormalizeQualityMode(cfg.DefaultQualityMode)
	cfg.GameValid = win.ValidateGameDir(cfg.GameDir)
	st := win.DetectSteamStatus()
	cfg.SteamRunning = st.Running
	cfg.SteamLoggedIn = st.LoggedIn
	cfg.SteamActiveID = st.SteamID64
	cfg.DataDir = s.baseDir
	cfg.SameDriveOK = win.SameDrive(cfg.GameDir, cfg.MirrorRoot)
}

func normalizeSteamMode(m string) string {
	switch m {
	case SteamModeNative, SteamModeStub:
		return m
	default:
		return SteamModeAuto
	}
}

// SaveCredential 使用 Windows DPAPI 按账号 ID + 渠道加密缓存 OAuth 凭证。
func (s *Store) SaveCredential(accountID string, ch auth.Channel, cred *auth.Credential) error {
	if cred == nil {
		return nil
	}
	plain, err := json.Marshal(cred)
	if err != nil {
		return err
	}
	cipher, err := win.ProtectData(plain)
	if err != nil {
		return err
	}
	p := s.TokenPath(accountID, ch)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	return os.WriteFile(p, cipher, 0o600)
}

// LoadCredential 读取并解密指定账号指定渠道的缓存凭证。
func (s *Store) LoadCredential(accountID string, ch auth.Channel) (*auth.Credential, error) {
	cipher, err := os.ReadFile(s.TokenPath(accountID, ch))
	if err != nil {
		return nil, err
	}
	plain, err := win.UnprotectData(cipher)
	if err != nil {
		return nil, err
	}
	var cred auth.Credential
	if err := json.Unmarshal(plain, &cred); err != nil {
		return nil, err
	}
	return &cred, nil
}

// DeleteCredential 清理指定账号指定渠道的加密凭证缓存与协议会话 Cookie。
func (s *Store) DeleteCredential(accountID string, ch auth.Channel) {
	_ = os.Remove(s.TokenPath(accountID, ch))
	_ = os.Remove(s.ProtocolCookiesPath(accountID, ch))
}

// SaveProtocolCookies 使用 Windows DPAPI 加密保存协议登录产生的会话 Cookie（供后续纯 HTTP 静默续期）。
func (s *Store) SaveProtocolCookies(accountID string, ch auth.Channel, cookies []auth.SavedCookie) error {
	if len(cookies) == 0 {
		return nil
	}
	plain, err := json.Marshal(cookies)
	if err != nil {
		return err
	}
	cipher, err := win.ProtectData(plain)
	if err != nil {
		return err
	}
	p := s.ProtocolCookiesPath(accountID, ch)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	return os.WriteFile(p, cipher, 0o600)
}

// LoadProtocolCookies 读取并解密指定账号指定渠道的协议会话 Cookie。
func (s *Store) LoadProtocolCookies(accountID string, ch auth.Channel) ([]auth.SavedCookie, error) {
	cipher, err := os.ReadFile(s.ProtocolCookiesPath(accountID, ch))
	if err != nil {
		return nil, err
	}
	plain, err := win.UnprotectData(cipher)
	if err != nil {
		return nil, err
	}
	var cookies []auth.SavedCookie
	if err := json.Unmarshal(plain, &cookies); err != nil {
		return nil, err
	}
	return cookies, nil
}

// HasProtocolCookies 判断指定账号指定渠道是否保存了协议会话 Cookie。
func (s *Store) HasProtocolCookies(accountID string, ch auth.Channel) bool {
	fi, err := os.Stat(s.ProtocolCookiesPath(accountID, ch))
	return err == nil && fi.Size() > 0
}

func (s *Store) readAccountsLocked() ([]Account, error) {
	p := filepath.Join(s.baseDir, "accounts.json")
	raw, err := os.ReadFile(p)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return []Account{}, nil
		}
		return nil, err
	}
	var list []Account
	if err := json.Unmarshal(raw, &list); err != nil {
		return nil, err
	}
	if list == nil {
		list = []Account{}
	}
	return list, nil
}

func (s *Store) writeAccountsLocked(list []Account) error {
	raw, err := json.MarshalIndent(list, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(s.baseDir, "accounts.json"), raw, 0o600)
}

func (s *Store) refreshAccountTokenState(acc *Account) {
	acc.TokenValid = false
	acc.TokenValidUntil = ""
	acc.SessionSaved = false
	for i := range acc.Bindings {
		b := &acc.Bindings[i]
		// 兼容早期未写 authorized 字段的已登录条目：若已有登录时间则视为已授权
		if !b.Authorized && b.LastLoginAt != "" {
			b.Authorized = true
		}
		b.SessionSaved = b.Authorized && (win.HasSavedCookies(s.ProfileDir(acc.ID, b.Channel)) || s.HasProtocolCookies(acc.ID, b.Channel))
		if b.SessionSaved {
			acc.SessionSaved = true
		}
		if b.Authorized {
			if cred, err := s.LoadCredential(acc.ID, b.Channel); err == nil && cred != nil && time.Until(cred.ExpiresAt) > 5*time.Minute {
				b.TokenValid = true
				b.TokenValidUntil = cred.ExpiresAt.Local().Format("15:04:05")
				if b.Channel == acc.Channel || !acc.TokenValid {
					acc.TokenValid = true
					acc.TokenValidUntil = b.TokenValidUntil
				}
				continue
			}
		}
		b.TokenValid = false
		b.TokenValidUntil = ""
	}
}
