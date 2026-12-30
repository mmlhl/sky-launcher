// @summary 自动更新检查、公告拉取、Sigstore 正版溯源校验与原地原子自替换重启
package core

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"time"

	"sky-launcher/internal/platform/win"
	"sky-launcher/internal/release"
)

// ReleaseCheckResponse 描述版本更新检查结果与本地当前版本标识。
type ReleaseCheckResponse struct {
	HasUpdate  bool                       `json:"has_update"`
	Latest     *release.Latest            `json:"latest"`
	Changelogs []release.VersionChangelog `json:"changelogs"`
	Build      int                        `json:"build"`
	Version    string                     `json:"version"`
	IsDevBuild bool                       `json:"is_dev_build"`
}

// ProvenanceView 描述供控制面展示的官方构建溯源校验视图。
type ProvenanceView struct {
	Provenance        release.ProvenanceResult `json:"provenance"`
	ProvenanceEnabled bool                     `json:"provenance_enabled"`
	TrustedRepo       string                   `json:"trusted_repo"`
	GitHubURL         string                   `json:"github_url"`
	CurrentExe        string                   `json:"current_exe"`
	Version           string                   `json:"version"`
	Build             int                      `json:"build"`
	BuildRaw          string                   `json:"build_raw"`
	BuildTime         string                   `json:"build_time"`
	GoVersion         string                   `json:"go_version"`
	IsDevBuild        bool                     `json:"is_dev_build"`
}

func (s *Service) getDownloader() *release.Downloader {
	if s.downloader != nil {
		return s.downloader
	}
	s.provMu.Lock()
	defer s.provMu.Unlock()
	if s.downloader == nil {
		s.downloader = release.NewDownloader()
	}
	return s.downloader
}

// ReleaseCheck 查询云端最新版本与增量更新日志。
func (s *Service) ReleaseCheck(sinceBuild int) (*ReleaseCheckResponse, error) {
	build := BuildNumber()
	res, err := release.CheckUpdateDetailed(build, Version, sinceBuild)
	if err != nil {
		return nil, err
	}
	var (
		hasUpdate  bool
		latest     *release.Latest
		changelogs []release.VersionChangelog
	)
	if res != nil {
		hasUpdate = res.HasUpdate
		latest = res.Latest
		changelogs = res.Changelogs
	}
	if changelogs == nil {
		changelogs = []release.VersionChangelog{}
	}
	return &ReleaseCheckResponse{
		HasUpdate:  hasUpdate,
		Latest:     latest,
		Changelogs: changelogs,
		Build:      build,
		Version:    Version,
		IsDevBuild: IsDevBuild(),
	}, nil
}

// ReleaseAnnouncements 增量拉取 since 之后的云端公告列表。
func (s *Service) ReleaseAnnouncements(since int) ([]release.Announcement, error) {
	list, err := release.Announcements(since)
	if err != nil {
		return nil, err
	}
	if list == nil {
		list = []release.Announcement{}
	}
	return list, nil
}

// UpdateReleaseState 原子更新公告已读游标、忽略更新构建号或待提示更新构建号并持久化到 config.json。
func (s *Service) UpdateReleaseState(annSeen, dismissedBuild, pendingBuild *int) (ConfigView, error) {
	s.store.mu.Lock()
	defer s.store.mu.Unlock()

	cfg := s.store.loadConfigLocked()
	if annSeen != nil {
		v := *annSeen
		if v < 0 {
			v = 0
		}
		cfg.ReleaseAnnSeen = v
	}
	if dismissedBuild != nil {
		v := *dismissedBuild
		if v < 0 {
			v = 0
		}
		cfg.UpdateDismissedBuild = v
	}
	if pendingBuild != nil {
		v := *pendingBuild
		if v < 0 {
			v = 0
		}
		cfg.UpdatePendingBuild = v
	}

	raw, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return ConfigView{}, err
	}
	if err := writeBytesAtomic(filepath.Join(s.store.BaseDir(), "config.json"), raw, 0o600); err != nil {
		return ConfigView{}, err
	}
	return s.store.configViewFrom(cfg), nil
}

// GetProvenance 查询（或带内存/磁盘缓存返回）当前可执行文件的 Sigstore 正版构建溯源校验状态。
func (s *Service) GetProvenance(ctx context.Context, refresh bool) ProvenanceView {
	curExe, exeErr := os.Executable()

	if !refresh {
		s.provMu.Lock()
		if s.cachedProvChecked && s.cachedProv != nil {
			prov := *s.cachedProv
			s.provMu.Unlock()
			return buildProvenanceView(prov, curExe)
		}
		s.provMu.Unlock()
	}

	if ctx == nil {
		ctx = context.Background()
	}
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
	}

	var prov release.ProvenanceResult
	if exeErr == nil && strings.TrimSpace(curExe) != "" {
		baseDir := ""
		if s.store != nil {
			baseDir = s.store.BaseDir()
		}
		readBundlePath := resolveOfflineBundlePath(curExe, baseDir)
		var bundleBytes []byte
		prov, bundleBytes = release.VerifyFileWithCache(ctx, curExe, readBundlePath, BuildNumber(), true)

		if prov.Version == "" {
			prov.Version = Version
		}
		if prov.Build == 0 {
			prov.Build = BuildNumber()
		}
		if prov.Status == release.ProvenanceVerified && len(bundleBytes) > 0 && !prov.FromCache {
			s.persistProvenanceBundle(curExe, bundleBytes)
		}
	} else {
		errMsg := "unknown"
		if exeErr != nil {
			errMsg = exeErr.Error()
		}
		prov = release.ProvenanceResult{
			Status:  "unverified",
			Summary: "无法定位当前可执行文件：" + errMsg,
			Version: Version,
			Build:   BuildNumber(),
		}
	}

	s.provMu.Lock()
	provCopy := prov
	s.cachedProv = &provCopy
	s.cachedProvChecked = true
	s.provMu.Unlock()

	return buildProvenanceView(prov, curExe)
}

func (s *Service) persistProvenanceBundle(curExe string, bundleBytes []byte) {
	if len(bundleBytes) == 0 {
		return
	}
	primary := curExe + ".sigstore.json"
	if err := writeBytesAtomic(primary, bundleBytes, 0o644); err == nil {
		return
	}
	if s.store == nil {
		return
	}
	fallback := filepath.Join(s.store.BaseDir(), "bin", "current.sigstore.json")
	_ = writeBytesAtomic(fallback, bundleBytes, 0o644)
}

func buildProvenanceView(prov release.ProvenanceResult, curExe string) ProvenanceView {
	return ProvenanceView{
		Provenance:        prov,
		ProvenanceEnabled: release.ProvenanceEnabled(),
		TrustedRepo:       release.TrustedRepo,
		GitHubURL:         release.GitHubURL,
		CurrentExe:        curExe,
		Version:           Version,
		Build:             BuildNumber(),
		BuildRaw:          Build,
		BuildTime:         BuildTime,
		GoVersion:         goruntime.Version(),
		IsDevBuild:        IsDevBuild(),
	}
}

// StartReleaseDownload 启动应用内更新包的后台下载与 Sigstore 溯源校验。
func (s *Service) StartReleaseDownload(latest release.Latest) (release.DownloadState, error) {
	dl := s.getDownloader()
	if strings.TrimSpace(latest.DirectURL) == "" {
		res, err := release.CheckUpdateDetailed(BuildNumber(), Version, 0)
		if err != nil {
			return dl.Status(), err
		}
		if res == nil || res.Latest == nil {
			return dl.Status(), errors.New("云端暂未登记可用版本")
		}
		latest = *res.Latest
	}

	stageDir := filepath.Join(s.store.BaseDir(), "updates")
	pv := s.GetProvenance(context.Background(), false)
	currentIsOfficial := pv.Provenance.Status == release.ProvenanceVerified
	err := dl.Start(latest, stageDir, currentIsOfficial)
	return dl.Status(), err
}

// ReleaseDownloadStatus 返回当前应用内更新下载与校验进度。
func (s *Service) ReleaseDownloadStatus() release.DownloadState {
	return s.getDownloader().Status()
}

// CancelReleaseDownload 取消正在进行中的应用内更新下载并清理临时文件。
func (s *Service) CancelReleaseDownload() {
	s.getDownloader().Cancel()
}

// ApplyReleaseUpdate 将已就绪更新包原地原子替换到当前可执行文件，并在响应返回后无缝重启新版本（不关闭运行中的游戏进程）。
func (s *Service) ApplyReleaseUpdate(forceUnverified bool) error {
	dl := s.getDownloader()
	st := dl.Status()
	if st.Status != "ready" {
		return fmt.Errorf("更新包尚未准备就绪（当前状态：%s）", st.Status)
	}
	if st.RequiresConfirm && !forceUnverified {
		return errors.New("新版未通过官方构建溯源校验，请确认风险后再继续")
	}

	var err error
	st, err = dl.MarkApplying()
	if err != nil {
		return err
	}

	targetExe, err := s.resolveUpdateTargetExe()
	if err != nil {
		dl.Reset()
		return err
	}
	targetExe = filepath.Clean(targetExe)
	if err := os.MkdirAll(filepath.Dir(targetExe), 0o755); err != nil {
		dl.Reset()
		return fmt.Errorf("创建目标安装目录失败：%w", err)
	}
	oldPath := targetExe + ".old"
	_ = os.Remove(oldPath)

	hadCur := isRegularFile(targetExe)
	if hadCur {
		if err := os.Rename(targetExe, oldPath); err != nil {
			dl.Reset()
			return fmt.Errorf("备份当前程序失败：%w", err)
		}
	}

	rollback := func() {
		if hadCur {
			_ = os.Remove(targetExe)
			_ = os.Rename(oldPath, targetExe)
		}
		dl.Reset()
	}

	if err := moveReleaseFileAtomic(st.StagedPath, targetExe); err != nil {
		rollback()
		return fmt.Errorf("替换新版本程序失败：%w", err)
	}

	bundleTarget := targetExe + ".sigstore.json"
	if strings.TrimSpace(st.StagedBundlePath) != "" {
		if err := copyReleaseFileAtomic(st.StagedBundlePath, bundleTarget); err != nil {
			rollback()
			return fmt.Errorf("写入新版本构建证明失败：%w", err)
		}
		_ = os.Remove(st.StagedBundlePath)
	} else {
		_ = os.Remove(bundleTarget)
	}

	baseDir := s.store.BaseDir()
	if SameFilePath(targetExe, ManagedExePath(baseDir)) {
		meta := InstallMeta{
			Version:           st.Version,
			Build:             st.Build,
			SHA256:            st.SHA256,
			TrustedRepo:       release.TrustedRepo,
			InstalledAt:       time.Now().UTC().Format(time.RFC3339),
			WasOfficialOrigin: st.Provenance != nil && st.Provenance.Status == release.ProvenanceVerified,
		}
		if st.Provenance != nil {
			meta.ProvenanceStatus = string(st.Provenance.Status)
			meta.ProvenanceSummary = st.Provenance.Summary
			meta.CommitSHA = st.Provenance.CommitSHA
			meta.RunURL = st.Provenance.RunURL
		}
		_ = writeInstallMeta(baseDir, meta)
	}

	pending := st.Build
	if _, cfgErr := s.UpdateReleaseState(nil, nil, &pending); cfgErr != nil {
		win.Logf("[release] 记录待展示更新构建号失败: %v", cfgErr)
	}

	go func() {
		// 延迟 180ms 确保 HTTP 200 响应顺利刷回前端，再执行无损退出与新版拉起（绝不关闭游戏进程）。
		time.Sleep(180 * time.Millisecond)
		RemoveCtlFile(baseDir)
		s.CloseRuntimeTools()
		win.ReleaseSingleInstance()
		if err := win.LaunchDetached(targetExe); err != nil {
			win.Logf("[release] 更新后启动新版本失败: %v", err)
		}
		os.Exit(0)
	}()
	return nil
}

// CleanupStaleUpdateFiles 在启动阶段静默清理上次应用内自替换更新遗留的 .old 与暂存文件。
func (s *Service) CleanupStaleUpdateFiles() {
	if curExe, err := os.Executable(); err == nil && strings.TrimSpace(curExe) != "" {
		for _, p := range []string{curExe + ".old", curExe + ".tmp"} {
			removeFileWithRetry(p, 5, 200*time.Millisecond)
		}
	}
	if s == nil || s.store == nil {
		return
	}
	managed := ManagedExePath(s.store.BaseDir())
	for _, p := range []string{managed + ".old", managed + ".tmp"} {
		removeFileWithRetry(p, 5, 200*time.Millisecond)
	}
	updatesDir := filepath.Join(s.store.BaseDir(), "updates")
	entries, err := os.ReadDir(updatesDir)
	if err != nil {
		return
	}
	for _, ent := range entries {
		if ent.IsDir() {
			continue
		}
		name := ent.Name()
		if strings.HasSuffix(name, ".download") ||
			strings.HasSuffix(name, ".new") ||
			strings.HasSuffix(name, ".new.sigstore.json") ||
			strings.HasSuffix(name, ".tmp") {
			_ = os.Remove(filepath.Join(updatesDir, name))
		}
	}
}

// OpenExternalURL 经 release.AllowExternal 白名单校验后，使用系统默认浏览器打开外部链接。
func (s *Service) OpenExternalURL(rawURL string) error {
	trimmed := strings.TrimSpace(rawURL)
	if !release.AllowExternal(trimmed) {
		return errors.New("该链接不在允许的外部链接白名单内")
	}
	return win.OpenExternalURL(trimmed)
}

func moveReleaseFileAtomic(src, dst string) error {
	if err := os.Rename(src, dst); err == nil {
		return nil
	}
	if err := copyReleaseFileAtomic(src, dst); err != nil {
		return err
	}
	_ = os.Remove(src)
	return nil
}

func copyReleaseFileAtomic(src, dst string) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	tmp := dst + ".tmp"
	_ = os.Remove(tmp)
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := out.Sync(); err != nil {
		_ = out.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := out.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, dst); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func writeBytesAtomic(dst string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(dst)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	_ = os.Chmod(tmpPath, perm)
	if err := os.Rename(tmpPath, dst); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return nil
}

func removeFileWithRetry(p string, attempts int, interval time.Duration) {
	if strings.TrimSpace(p) == "" {
		return
	}
	for i := 0; i < attempts; i++ {
		if !isRegularFile(p) {
			return
		}
		if err := os.Remove(p); err == nil {
			return
		}
		if i+1 < attempts {
			time.Sleep(interval)
		}
	}
}
