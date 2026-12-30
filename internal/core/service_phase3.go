// @summary 桌面快捷方式、单实例控制通道、用户协议、磁盘占用统计与恢复出厂设置
package core

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"sky-launcher/internal/platform/win"
)

// ShortcutResult 描述创建桌面快捷方式后的输出信息。
type ShortcutResult struct {
	Path string `json:"path"`
	Name string `json:"name"`
}

// CtlEndpoint 描述单实例控制面在本地落盘的发现端点信息（ctl.json）。
type CtlEndpoint struct {
	URL string `json:"url"`
	PID int    `json:"pid"`
}

// StorageStats 描述启动器镜像、缓存与账号浏览器配置的磁盘占用统计。
type StorageStats struct {
	MirrorBytes   int64  `json:"mirror_bytes"`
	MirrorCount   int    `json:"mirror_count"`
	CacheBytes    int64  `json:"cache_bytes"`
	ProfilesBytes int64  `json:"profiles_bytes"`
	TotalBytes    int64  `json:"total_bytes"`
	MirrorRoot    string `json:"mirror_root"`
	DataDir       string `json:"data_dir"`
}

// CreateAccountShortcut 为指定账号在桌面创建一键启动快捷方式。
func (s *Service) CreateAccountShortcut(accountID string) (ShortcutResult, error) {
	accountID = strings.TrimSpace(accountID)
	if accountID == "" {
		return ShortcutResult{}, errors.New("账号 ID 不能为空")
	}
	var label string
	if accountID == CurrentSteamAccountID {
		label = "Steam"
	} else {
		acc, err := s.findAccount(accountID)
		if err != nil {
			return ShortcutResult{}, err
		}
		label = strings.TrimSpace(acc.Label)
		if label == "" {
			label = acc.ID
		}
	}
	safeName := win.SanitizeShortcutName(label)
	if safeName == "" {
		safeName = win.SanitizeShortcutName(accountID)
	}
	if safeName == "" {
		safeName = "Account"
	}
	fileName := "Sky - " + safeName + ".lnk"
	args := fmt.Sprintf("--launch-account %q", accountID)
	return s.createDesktopShortcut(fileName, args)
}

// CreateGroupShortcut 为指定启动组在桌面创建一键多开快捷方式。
func (s *Service) CreateGroupShortcut(groupID string) (ShortcutResult, error) {
	g, err := s.store.GetGroup(groupID)
	if err != nil {
		return ShortcutResult{}, err
	}
	safeName := win.SanitizeShortcutName(g.Name)
	if safeName == "" {
		safeName = win.SanitizeShortcutName(g.ID)
	}
	if safeName == "" {
		safeName = "Group"
	}
	fileName := "Sky - " + safeName + ".lnk"
	args := fmt.Sprintf("--launch-group %q", g.ID)
	return s.createDesktopShortcut(fileName, args)
}

// CreateLauncherShortcut 在桌面创建 Sky Launcher 主程序快捷方式。
func (s *Service) CreateLauncherShortcut() (ShortcutResult, error) {
	return s.createDesktopShortcut("Sky Launcher.lnk", "")
}

func (s *Service) createDesktopShortcut(fileName, args string) (ShortcutResult, error) {
	exePath, err := s.resolveShortcutTargetExe()
	if err != nil {
		return ShortcutResult{}, err
	}
	return createDesktopShortcutForExe(fileName, args, exePath)
}

func createDesktopShortcutForExe(fileName, args, exePath string) (ShortcutResult, error) {
	desktopDir, err := win.DesktopDir()
	if err != nil || strings.TrimSpace(desktopDir) == "" {
		if err == nil {
			err = errors.New("无法获取桌面目录")
		}
		return ShortcutResult{}, err
	}
	if strings.TrimSpace(exePath) == "" {
		var exeErr error
		exePath, exeErr = os.Executable()
		if exeErr != nil {
			return ShortcutResult{}, fmt.Errorf("获取程序路径失败: %w", exeErr)
		}
	}
	lnkPath := filepath.Join(desktopDir, fileName)
	if err := win.CreateShortcut(win.ShortcutOptions{
		LinkPath:    lnkPath,
		TargetPath:  exePath,
		Arguments:   args,
		WorkingDir:  filepath.Dir(exePath),
		Description: strings.TrimSuffix(fileName, ".lnk"),
		IconPath:    exePath,
		IconIndex:   0,
	}); err != nil {
		return ShortcutResult{}, err
	}
	return ShortcutResult{
		Path: lnkPath,
		Name: fileName,
	}, nil
}

func ctlFilePath(baseDir string) string {
	dir := strings.TrimSpace(baseDir)
	if dir == "" {
		dir = DefaultDataDir()
	}
	return filepath.Join(dir, "ctl.json")
}

// WriteCtlFile 将当前实例控制面地址与 PID 原子写入 <baseDir>/ctl.json。
func WriteCtlFile(baseDir, baseURL string) error {
	dst := ctlFilePath(baseDir)
	dir := filepath.Dir(dst)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	ep := CtlEndpoint{
		URL: strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		PID: os.Getpid(),
	}
	raw, err := json.MarshalIndent(ep, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "ctl-*.json.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	if _, err := tmp.Write(raw); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	if err := os.Rename(tmpPath, dst); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return nil
}

// RemoveCtlFile 仅当 ctl.json 记录的 PID 与当前进程一致时删除文件，避免误删新实例端点。
func RemoveCtlFile(baseDir string) {
	p := ctlFilePath(baseDir)
	raw, err := os.ReadFile(p)
	if err != nil {
		return
	}
	var ep CtlEndpoint
	if json.Unmarshal(raw, &ep) != nil {
		return
	}
	if ep.PID == os.Getpid() {
		_ = os.Remove(p)
	}
}

// TryForwardToRunningInstance 探测已运行实例并转发启动账号、启动组或置前唤醒指令。
func TryForwardToRunningInstance(baseDir, launchAccount, launchGroup string) bool {
	raw, err := os.ReadFile(ctlFilePath(baseDir))
	if err != nil {
		return false
	}
	var ep CtlEndpoint
	if json.Unmarshal(raw, &ep) != nil || strings.TrimSpace(ep.URL) == "" || ep.PID <= 0 {
		return false
	}
	baseURL := strings.TrimRight(strings.TrimSpace(ep.URL), "/")

	pingClient := &http.Client{Timeout: 500 * time.Millisecond}
	resp, err := pingClient.Get(baseURL + "/api/ctl/ping")
	if err != nil {
		return false
	}
	var ping struct {
		OK   bool `json:"ok"`
		Data struct {
			PID int `json:"pid"`
		} `json:"data"`
	}
	decErr := json.NewDecoder(resp.Body).Decode(&ping)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || decErr != nil || !ping.OK || ping.Data.PID != ep.PID {
		return false
	}

	win.AllowSetForegroundWindow(uint32(ep.PID))

	launchGroup = strings.TrimSpace(launchGroup)
	launchAccount = strings.TrimSpace(launchAccount)

	var postURL string
	var body []byte
	switch {
	case launchGroup != "":
		postURL = baseURL + "/api/groups/" + url.PathEscape(launchGroup) + "/launch"
		body = []byte("{}")
	case launchAccount != "":
		postURL = baseURL + "/api/launch"
		body, _ = json.Marshal(struct {
			IDs []string `json:"ids"`
		}{IDs: []string{launchAccount}})
	default:
		postURL = baseURL + "/api/window/focus"
		body = []byte("{}")
	}

	fwdClient := &http.Client{Timeout: 5 * time.Second}
	fwdResp, fwdErr := fwdClient.Post(postURL, "application/json", bytes.NewReader(body))
	if fwdErr == nil && fwdResp != nil {
		_ = fwdResp.Body.Close()
	}
	return true
}

// AcceptAgreement 记录用户已确认当前版本的首次使用协议并返回最新配置视图。
func (s *Service) AcceptAgreement() (ConfigView, error) {
	cfg, err := s.store.LoadConfig()
	if err != nil {
		return ConfigView{}, err
	}
	cfg.AgreementAcceptedVersion = CurrentAgreementVersion
	saved, err := s.store.SaveConfig(cfg)
	if err != nil {
		return ConfigView{}, err
	}
	return s.store.configViewFrom(saved), nil
}

// GetStorageStats 统计镜像目录、账号浏览器配置目录与可清理缓存的磁盘空间占用。
func (s *Service) GetStorageStats() StorageStats {
	cfg, _ := s.store.LoadConfig()
	dataDir := s.store.BaseDir()
	mirrorRoot := strings.TrimSpace(cfg.MirrorRoot)
	if mirrorRoot == "" && cfg.GameDir != "" {
		mirrorRoot = win.DefaultMirrorRoot(cfg.GameDir)
	}

	stats := StorageStats{
		MirrorRoot: mirrorRoot,
		DataDir:    dataDir,
	}

	if mirrorRoot != "" {
		if entries, err := os.ReadDir(mirrorRoot); err == nil {
			for _, ent := range entries {
				if ent.IsDir() {
					stats.MirrorCount++
					stats.MirrorBytes += dirSize(filepath.Join(mirrorRoot, ent.Name()))
				}
			}
		}
	}

	accountsDir := filepath.Join(dataDir, "accounts")
	if entries, err := os.ReadDir(accountsDir); err == nil {
		for _, ent := range entries {
			if ent.IsDir() {
				stats.ProfilesBytes += dirSize(filepath.Join(accountsDir, ent.Name(), "profiles"))
			}
		}
	}

	stats.CacheBytes += dirSize(s.store.StubCacheDir())
	stats.CacheBytes += dirSize(filepath.Join(dataDir, "tmp-oauth"))
	stats.CacheBytes += dirSize(s.store.WebViewDataDir())
	if entries, err := os.ReadDir(dataDir); err == nil {
		for _, ent := range entries {
			name := ent.Name()
			if ent.IsDir() {
				if strings.HasPrefix(name, "webview-dock-") {
					stats.CacheBytes += dirSize(filepath.Join(dataDir, name))
				}
				continue
			}
			if strings.HasPrefix(name, "log") && strings.HasSuffix(name, ".txt") {
				if info, iErr := ent.Info(); iErr == nil {
					stats.CacheBytes += info.Size()
				}
			}
		}
	}

	stats.TotalBytes = stats.MirrorBytes + stats.ProfilesBytes + stats.CacheBytes
	return stats
}

// FactoryReset 清理全部账号、启动组、配置、镜像与缓存数据；被占用的 WebView2 目录写入退出清理标记。
func (s *Service) FactoryReset() ([]string, error) {
	if s.runtime != nil && len(s.runtime.List()) > 0 {
		return nil, errors.New("请先停止所有运行中的游戏实例后再恢复出厂设置")
	}

	cfg, _ := s.store.LoadConfig()
	mirrorRoot := strings.TrimSpace(cfg.MirrorRoot)
	if mirrorRoot == "" && cfg.GameDir != "" {
		mirrorRoot = win.DefaultMirrorRoot(cfg.GameDir)
	}

	if hub := s.DockHub(); hub != nil {
		hub.CloseAll()
	}
	s.stopWallLoop()
	win.CloseWall()
	win.CleanupWallBackgroundPreview()
	win.CloseLogger()
	s.setActiveGroup("", "")

	s.store.mu.Lock()
	defer s.store.mu.Unlock()

	baseDir := s.store.BaseDir()
	var done []string

	removeFile := func(name string) {
		p := filepath.Join(baseDir, name)
		if _, err := os.Stat(p); err != nil {
			return
		}
		if err := os.Remove(p); err == nil {
			done = append(done, name)
		}
	}
	removeDir := func(name, fullPath string) {
		if _, err := os.Stat(fullPath); err != nil {
			return
		}
		if err := os.RemoveAll(fullPath); err == nil {
			done = append(done, name)
		}
	}

	for _, f := range []string{"accounts.json", "groups.json", "config.json", "log.txt", "log.prev.txt"} {
		removeFile(f)
	}
	removeDir("accounts/", filepath.Join(baseDir, "accounts"))
	removeDir("stubs/", s.store.StubCacheDir())
	removeDir("tmp-oauth/", filepath.Join(baseDir, "tmp-oauth"))
	if mirrorRoot != "" {
		removeDir(mirrorRoot, mirrorRoot)
	}

	needDeferredCleanup := false
	wvMain := s.store.WebViewDataDir()
	if _, err := os.Stat(wvMain); err == nil {
		if rErr := os.RemoveAll(wvMain); rErr == nil {
			done = append(done, "webview-main/")
		} else {
			needDeferredCleanup = true
		}
	}
	if entries, err := os.ReadDir(baseDir); err == nil {
		for _, ent := range entries {
			if !strings.HasPrefix(ent.Name(), "webview-dock-") {
				continue
			}
			p := filepath.Join(baseDir, ent.Name())
			if rErr := os.RemoveAll(p); rErr == nil {
				done = append(done, ent.Name()+"/")
			} else {
				needDeferredCleanup = true
			}
		}
	}
	if needDeferredCleanup {
		_ = os.WriteFile(filepath.Join(baseDir, cleanupWebViewMarker), []byte("1\n"), 0o600)
	}

	return done, nil
}

func dirSize(root string) int64 {
	var total int64
	_ = filepath.WalkDir(root, func(_ string, d fs.DirEntry, err error) error {
		if err != nil || d == nil || d.IsDir() {
			return nil
		}
		if info, iErr := d.Info(); iErr == nil {
			total += info.Size()
		}
		return nil
	})
	return total
}
