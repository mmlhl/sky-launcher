// @summary 国际服便携 .zip 备份导出与导入（含 DPAPI 凭证重加密、Profile 瘦身与防 Zip Slip 校验）
package core

import (
	"archive/zip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"sky-launcher/internal/auth"
	"sky-launcher/internal/platform/win"
)

const (
	backupFormatVersion = 1
	backupAppName       = "sky-launcher"

	// 限制单条目 64MB、单包总解压 512MB，防御恶意构造的 Zip Bomb。
	maxBackupEntryBytes int64 = 64 * 1024 * 1024
	maxBackupTotalBytes int64 = 512 * 1024 * 1024
)

var backupTmpSeq atomic.Uint64

// BackupSummary 描述一次便携备份导出或导入的执行统计结果。
type BackupSummary struct {
	Cancelled bool   `json:"cancelled"`
	Path      string `json:"path,omitempty"`
	Accounts  int    `json:"accounts"`
	Groups    int    `json:"groups"`
	Tokens    int    `json:"tokens"`
	Profiles  int    `json:"profiles"`
}

type backupManifest struct {
	Version    int    `json:"version"`
	App        string `json:"app"`
	ExportedAt string `json:"exported_at"`
}

// ExportBackupDialog 弹出系统保存对话框并导出跨机便携 .zip 备份；用户取消返回 Cancelled=true。
func (s *Service) ExportBackupDialog() (BackupSummary, error) {
	defaultName := fmt.Sprintf("sky-launcher-backup-%s.zip", time.Now().Format("20060102-150405"))
	zipPath, cancelled, err := win.PickSaveZipFile("导出便携备份", defaultName)
	if err != nil {
		return BackupSummary{}, err
	}
	if cancelled || strings.TrimSpace(zipPath) == "" {
		return BackupSummary{Cancelled: true}, nil
	}
	return s.ExportBackupToZip(zipPath)
}

// ImportBackupDialog 先检查无运行实例后弹出文件选择框导入 .zip 备份；用户取消返回 Cancelled=true。
func (s *Service) ImportBackupDialog() (BackupSummary, error) {
	if s.runtime != nil && len(s.runtime.List()) > 0 {
		return BackupSummary{}, errors.New("请先停止所有运行中的游戏实例后再导入备份")
	}
	zipPath, cancelled, err := win.PickOpenZipFile("导入便携备份")
	if err != nil {
		return BackupSummary{}, err
	}
	if cancelled || strings.TrimSpace(zipPath) == "" {
		return BackupSummary{Cancelled: true}, nil
	}
	return s.ImportBackupFromZip(zipPath)
}

// ExportBackupToZip 将配置、账号、启动组、解密后的 OAuth 凭证与瘦身后的 WebView2 Profile 原子打包为便携 .zip。
func (s *Service) ExportBackupToZip(zipPath string) (BackupSummary, error) {
	var summary BackupSummary
	if s == nil || s.store == nil {
		return summary, errors.New("存储服务未初始化")
	}

	zipPath = strings.TrimSpace(zipPath)
	if zipPath == "" {
		return summary, errors.New("导出路径不能为空")
	}
	if !strings.EqualFold(filepath.Ext(zipPath), ".zip") {
		zipPath += ".zip"
	}
	if err := os.MkdirAll(filepath.Dir(zipPath), 0o755); err != nil {
		return summary, fmt.Errorf("创建导出目录失败: %w", err)
	}

	tmpPath := fmt.Sprintf("%s.tmp%d", zipPath, backupTmpSeq.Add(1))
	f, err := os.OpenFile(tmpPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return summary, fmt.Errorf("创建导出临时文件失败: %w", err)
	}

	summary, buildErr := s.buildPortableBackupZip(f)
	closeErr := f.Close()
	if buildErr != nil {
		_ = os.Remove(tmpPath)
		return BackupSummary{}, buildErr
	}
	if closeErr != nil {
		_ = os.Remove(tmpPath)
		return BackupSummary{}, fmt.Errorf("关闭导出临时文件失败: %w", closeErr)
	}
	if err := os.Rename(tmpPath, zipPath); err != nil {
		_ = os.Remove(tmpPath)
		return BackupSummary{}, fmt.Errorf("保存导出文件失败: %w", err)
	}
	summary.Path = zipPath
	return summary, nil
}

func (s *Service) buildPortableBackupZip(w io.Writer) (BackupSummary, error) {
	var summary BackupSummary
	zw := zip.NewWriter(w)
	closed := false
	defer func() {
		if !closed {
			_ = zw.Close()
		}
	}()

	manifest := backupManifest{
		Version:    backupFormatVersion,
		App:        backupAppName,
		ExportedAt: time.Now().Format(time.RFC3339),
	}
	if err := writeZipJSON(zw, "manifest.json", manifest); err != nil {
		return summary, err
	}

	baseDir := s.store.BaseDir()

	// 在短锁内读取核心 JSON，避免与并发保存操作竞争产生半截内容。
	s.store.mu.Lock()
	cfgRaw, cfgErr := readOptionalFile(filepath.Join(baseDir, "config.json"))
	accRaw, accErr := readOptionalFile(filepath.Join(baseDir, "accounts.json"))
	grpRaw, grpErr := readOptionalFile(s.store.groupsFilePath())
	s.store.mu.Unlock()

	if cfgErr != nil {
		return summary, fmt.Errorf("读取 config.json 失败: %w", cfgErr)
	}
	if cfgRaw != nil {
		if !json.Valid(cfgRaw) {
			return summary, errors.New("config.json 不是合法 JSON")
		}
		if err := writeZipBytes(zw, "config.json", cfgRaw); err != nil {
			return summary, err
		}
	}

	if accErr != nil {
		return summary, fmt.Errorf("读取 accounts.json 失败: %w", accErr)
	}
	if accRaw != nil {
		var accounts []Account
		if err := json.Unmarshal(accRaw, &accounts); err != nil {
			return summary, fmt.Errorf("解析 accounts.json 失败: %w", err)
		}
		summary.Accounts = len(accounts)
		if err := writeZipBytes(zw, "accounts.json", accRaw); err != nil {
			return summary, err
		}
	}

	if grpErr != nil {
		return summary, fmt.Errorf("读取 groups.json 失败: %w", grpErr)
	}
	if grpRaw != nil {
		var groups []LaunchGroup
		if err := json.Unmarshal(grpRaw, &groups); err != nil {
			return summary, fmt.Errorf("解析 groups.json 失败: %w", err)
		}
		summary.Groups = len(groups)
		if err := writeZipBytes(zw, "groups.json", grpRaw); err != nil {
			return summary, err
		}
	}

	// 遍历各账号的 DPAPI 凭证与 WebView2 Profile。
	accountsRoot := filepath.Join(baseDir, "accounts")
	accEntries, err := os.ReadDir(accountsRoot)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			return summary, fmt.Errorf("读取 accounts 目录失败: %w", err)
		}
	} else {
		for _, accEntry := range accEntries {
			if !accEntry.IsDir() {
				continue
			}
			accID := accEntry.Name()

			tokensDir := filepath.Join(accountsRoot, accID, "tokens")
			if tokenEntries, tErr := os.ReadDir(tokensDir); tErr == nil {
				for _, te := range tokenEntries {
					if te.IsDir() {
						continue
					}
					name := te.Name()
					if !strings.EqualFold(filepath.Ext(name), ".dat") {
						continue
					}
					chName := strings.TrimSuffix(name, filepath.Ext(name))
					if chName == "" {
						continue
					}
					cred, lErr := s.store.LoadCredential(accID, auth.Channel(chName))
					if lErr != nil || cred == nil {
						win.Logf("[backup] 跳过无法读取或解密的凭证 %s/%s: %v", accID, chName, lErr)
						continue
					}
					plain, mErr := json.MarshalIndent(cred, "", "  ")
					if mErr != nil {
						win.Logf("[backup] 跳过序列化失败的凭证 %s/%s: %v", accID, chName, mErr)
						continue
					}
					entryName := path.Join("tokens", accID, chName+".json")
					if err := writeZipBytes(zw, entryName, plain); err != nil {
						return summary, err
					}
					summary.Tokens++
				}
			}

			profilesDir := filepath.Join(accountsRoot, accID, "profiles")
			if profEntries, pErr := os.ReadDir(profilesDir); pErr == nil {
				for _, pe := range profEntries {
					if !pe.IsDir() {
						continue
					}
					chName := pe.Name()
					profDir := filepath.Join(profilesDir, chName)
					_ = win.SlimWebViewProfile(profDir)

					added, wErr := addZipProfileTree(zw, profDir, path.Join("profiles", accID, chName))
					if wErr != nil {
						return summary, wErr
					}
					if added > 0 {
						summary.Profiles++
					}
				}
			}
		}
	}

	closed = true
	if err := zw.Close(); err != nil {
		return summary, fmt.Errorf("完成压缩包写入失败: %w", err)
	}
	return summary, nil
}

// ImportBackupFromZip 从便携 .zip 备份恢复配置、账号、启动组、重加密凭证与 WebView2 Profile。
func (s *Service) ImportBackupFromZip(zipPath string) (BackupSummary, error) {
	var summary BackupSummary
	if s == nil || s.store == nil {
		return summary, errors.New("存储服务未初始化")
	}
	if s.runtime != nil && len(s.runtime.List()) > 0 {
		return summary, errors.New("请先停止所有运行中的游戏实例后再导入备份")
	}

	zipPath = strings.TrimSpace(zipPath)
	if zipPath == "" {
		return summary, errors.New("导入路径不能为空")
	}

	f, err := os.Open(zipPath)
	if err != nil {
		return summary, fmt.Errorf("打开备份压缩包失败: %w", err)
	}
	defer f.Close()

	st, err := f.Stat()
	if err != nil {
		return summary, fmt.Errorf("读取备份文件信息失败: %w", err)
	}

	zr, err := zip.NewReader(f, st.Size())
	if err != nil {
		return summary, fmt.Errorf("解析备份压缩包失败: %w", err)
	}

	type zipItem struct {
		file *zip.File
		path string
	}

	// 第一遍：全量预检所有条目的路径安全性、解压体积上限与包内元信息。
	var items []zipItem
	var totalDeclared uint64
	hasManifest := false
	hasAccounts := false

	for _, zf := range zr.File {
		isDir, cleaned, verr := cleanZipRelPath(zf.Name)
		if verr != nil {
			return summary, verr
		}
		if zf.Mode()&os.ModeSymlink != 0 {
			return summary, fmt.Errorf("备份包含非法符号链接条目: %s", zf.Name)
		}
		if isDir || zf.FileInfo().IsDir() {
			continue
		}
		if zf.UncompressedSize64 > uint64(maxBackupEntryBytes) {
			return summary, fmt.Errorf("备份条目 %s 体积超过 %dMB 上限", cleaned, maxBackupEntryBytes/(1024*1024))
		}
		if zf.UncompressedSize64 > uint64(maxBackupTotalBytes)-totalDeclared {
			return summary, fmt.Errorf("备份总解压体积超过 %dMB 上限", maxBackupTotalBytes/(1024*1024))
		}
		totalDeclared += zf.UncompressedSize64

		if cleaned == "manifest.json" {
			hasManifest = true
			budget := maxBackupEntryBytes
			raw, rerr := readZipEntryBytesLimited(zf, maxBackupEntryBytes, &budget)
			if rerr != nil {
				return summary, fmt.Errorf("读取 manifest.json 失败: %w", rerr)
			}
			var mf backupManifest
			if jerr := json.Unmarshal(raw, &mf); jerr != nil {
				return summary, fmt.Errorf("解析 manifest.json 失败: %w", jerr)
			}
			if mf.Version != backupFormatVersion {
				return summary, fmt.Errorf("不支持的备份版本: %d", mf.Version)
			}
			if mf.App != "" && mf.App != backupAppName {
				return summary, fmt.Errorf("备份来源应用不匹配: %s", mf.App)
			}
		}
		if cleaned == "accounts.json" {
			hasAccounts = true
		}

		items = append(items, zipItem{file: zf, path: cleaned})
	}

	if !hasManifest && !hasAccounts {
		return summary, errors.New("备份压缩包缺少 manifest.json 或 accounts.json")
	}

	baseDir := s.store.BaseDir()
	if err := os.MkdirAll(baseDir, 0o755); err != nil {
		return summary, fmt.Errorf("创建数据目录失败: %w", err)
	}

	remainingTotal := maxBackupTotalBytes
	profileSeen := make(map[string]bool)

	// 第二遍：加锁写盘并在落盘前再次验证目标绝对路径严格位于 baseDir 内。
	s.store.mu.Lock()
	var importErr error
	func() {
		defer s.store.mu.Unlock()

		for _, it := range items {
			raw, rerr := readZipEntryBytesLimited(it.file, maxBackupEntryBytes, &remainingTotal)
			if rerr != nil {
				importErr = fmt.Errorf("读取备份条目 %s 失败: %w", it.path, rerr)
				return
			}

			switch {
			case it.path == "manifest.json":
				continue

			case it.path == "config.json":
				var importedCfg Config
				if err := json.Unmarshal(raw, &importedCfg); err != nil {
					importErr = fmt.Errorf("解析 config.json 失败: %w", err)
					return
				}
				curCfg := s.store.loadConfigLocked()
				if hasSkyExecutable(curCfg.GameDir) && !hasSkyExecutable(importedCfg.GameDir) {
					importedCfg.GameDir = curCfg.GameDir
					if curCfg.MirrorRoot != "" && !win.SameDrive(importedCfg.GameDir, importedCfg.MirrorRoot) {
						importedCfg.MirrorRoot = curCfg.MirrorRoot
					}
				}
				if curCfg.AgreementAcceptedVersion > importedCfg.AgreementAcceptedVersion {
					importedCfg.AgreementAcceptedVersion = curCfg.AgreementAcceptedVersion
				}
				importedCfg.Initialized = true
				importedCfg.OAuthProxy = strings.TrimSpace(importedCfg.OAuthProxy)
				if importedCfg.GameDir != "" {
					importedCfg.GameDir = filepath.Clean(importedCfg.GameDir)
					if importedCfg.GameDir == "." {
						importedCfg.GameDir = ""
					}
				}
				s.store.normalizeAndEnrichConfig(&importedCfg)

				cfgBytes, merr := json.MarshalIndent(importedCfg, "", "  ")
				if merr != nil {
					importErr = fmt.Errorf("序列化 config.json 失败: %w", merr)
					return
				}
				dst := filepath.Join(baseDir, "config.json")
				if !isWithinDir(baseDir, dst) {
					importErr = fmt.Errorf("目标路径越界: %s", it.path)
					return
				}
				if werr := writePlainFileAtomic(dst, cfgBytes); werr != nil {
					importErr = fmt.Errorf("写入 config.json 失败: %w", werr)
					return
				}

			case it.path == "accounts.json":
				var accounts []Account
				if err := json.Unmarshal(raw, &accounts); err != nil {
					importErr = fmt.Errorf("解析 accounts.json 失败: %w", err)
					return
				}
				if accounts == nil {
					accounts = []Account{}
				}
				accBytes, merr := json.MarshalIndent(accounts, "", "  ")
				if merr != nil {
					importErr = fmt.Errorf("序列化 accounts.json 失败: %w", merr)
					return
				}
				dst := filepath.Join(baseDir, "accounts.json")
				if !isWithinDir(baseDir, dst) {
					importErr = fmt.Errorf("目标路径越界: %s", it.path)
					return
				}
				if werr := writePlainFileAtomic(dst, accBytes); werr != nil {
					importErr = fmt.Errorf("写入 accounts.json 失败: %w", werr)
					return
				}
				summary.Accounts = len(accounts)

			case it.path == "groups.json":
				var groups []LaunchGroup
				if err := json.Unmarshal(raw, &groups); err != nil {
					importErr = fmt.Errorf("解析 groups.json 失败: %w", err)
					return
				}
				if groups == nil {
					groups = []LaunchGroup{}
				}
				grpBytes, merr := json.MarshalIndent(groups, "", "  ")
				if merr != nil {
					importErr = fmt.Errorf("序列化 groups.json 失败: %w", merr)
					return
				}
				dst := s.store.groupsFilePath()
				if !isWithinDir(baseDir, dst) {
					importErr = fmt.Errorf("目标路径越界: %s", it.path)
					return
				}
				if werr := writePlainFileAtomic(dst, grpBytes); werr != nil {
					importErr = fmt.Errorf("写入 groups.json 失败: %w", werr)
					return
				}
				summary.Groups = len(groups)

			case strings.HasPrefix(it.path, "tokens/"):
				rel := strings.TrimPrefix(it.path, "tokens/")
				parts := strings.Split(rel, "/")
				if len(parts) != 2 || parts[0] == "" || !strings.EqualFold(path.Ext(parts[1]), ".json") {
					continue
				}
				accID := parts[0]
				chName := strings.TrimSuffix(parts[1], path.Ext(parts[1]))
				if chName == "" {
					continue
				}
				dst := s.store.TokenPath(accID, auth.Channel(chName))
				if !isWithinDir(baseDir, dst) {
					importErr = fmt.Errorf("凭证目标路径越界: %s", it.path)
					return
				}
				var cred auth.Credential
				if err := json.Unmarshal(raw, &cred); err != nil {
					importErr = fmt.Errorf("解析凭证 %s 失败: %w", it.path, err)
					return
				}
				if err := s.store.SaveCredential(accID, auth.Channel(chName), &cred); err != nil {
					importErr = fmt.Errorf("重加密写入凭证 %s 失败: %w", it.path, err)
					return
				}
				summary.Tokens++

			case strings.HasPrefix(it.path, "profiles/"):
				rel := strings.TrimPrefix(it.path, "profiles/")
				parts := strings.SplitN(rel, "/", 3)
				if len(parts) < 3 || parts[0] == "" || parts[1] == "" || parts[2] == "" {
					continue
				}
				accID, chName, subRel := parts[0], parts[1], parts[2]
				profRoot := s.store.ProfileDir(accID, auth.Channel(chName))
				dst := filepath.Join(profRoot, filepath.FromSlash(subRel))
				if !isWithinDir(baseDir, dst) || !isWithinDir(profRoot, dst) {
					importErr = fmt.Errorf("Profile 目标路径越界: %s", it.path)
					return
				}
				if werr := writePlainFileAtomic(dst, raw); werr != nil {
					win.Logf("[backup] 跳过无法覆写的 Profile 文件 %s: %v", dst, werr)
					continue
				}
				profileSeen[accID+"/"+chName] = true
			}
		}
	}()
	if importErr != nil {
		return BackupSummary{}, importErr
	}

	summary.Profiles = len(profileSeen)
	summary.Path = zipPath
	s.RefreshWall()
	return summary, nil
}

func readOptionalFile(p string) ([]byte, error) {
	raw, err := os.ReadFile(p)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	return raw, nil
}

func hasSkyExecutable(dir string) bool {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return false
	}
	info, err := os.Stat(filepath.Join(dir, "Sky.exe"))
	return err == nil && !info.IsDir()
}

func writeZipBytes(zw *zip.Writer, name string, data []byte) error {
	hdr := &zip.FileHeader{
		Name:     name,
		Method:   zip.Deflate,
		Modified: time.Now(),
	}
	fw, err := zw.CreateHeader(hdr)
	if err != nil {
		return fmt.Errorf("创建压缩条目 %s 失败: %w", name, err)
	}
	if _, err := fw.Write(data); err != nil {
		return fmt.Errorf("写入压缩条目 %s 失败: %w", name, err)
	}
	return nil
}

func writeZipJSON(zw *zip.Writer, name string, v any) error {
	raw, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return fmt.Errorf("序列化 %s 失败: %w", name, err)
	}
	return writeZipBytes(zw, name, raw)
}

func addZipProfileTree(zw *zip.Writer, srcDir, zipPrefix string) (int, error) {
	st, err := os.Stat(srcDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return 0, nil
		}
		win.Logf("[backup] 跳过不可访问的 Profile 目录 %s: %v", srcDir, err)
		return 0, nil
	}
	if !st.IsDir() {
		return 0, nil
	}

	count := 0
	err = filepath.WalkDir(srcDir, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			win.Logf("[backup] 跳过无法遍历的 Profile 项 %s: %v", p, walkErr)
			if d != nil && d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		if d.IsDir() {
			return nil
		}
		rel, rErr := filepath.Rel(srcDir, p)
		if rErr != nil {
			return nil
		}
		data, fErr := os.ReadFile(p)
		if fErr != nil {
			win.Logf("[backup] 跳过被占用或不可读的 Profile 文件 %s: %v", p, fErr)
			return nil
		}
		entryName := path.Join(zipPrefix, filepath.ToSlash(rel))
		if wErr := writeZipBytes(zw, entryName, data); wErr != nil {
			return wErr
		}
		count++
		return nil
	})
	return count, err
}

// cleanZipRelPath 校验并规范化 zip 条目路径，拦截空路径、空字符、绝对路径、盘符与 "."/".." 片段。
func cleanZipRelPath(raw string) (isDir bool, cleaned string, err error) {
	if raw == "" || strings.ContainsRune(raw, 0) {
		return false, "", errors.New("备份包含非法空路径")
	}
	norm := strings.ReplaceAll(raw, "\\", "/")
	if strings.HasPrefix(norm, "/") {
		return false, "", fmt.Errorf("备份包含非法绝对路径: %s", raw)
	}
	isDir = strings.HasSuffix(norm, "/")
	trimmed := strings.TrimSuffix(norm, "/")
	if trimmed == "" {
		return false, "", errors.New("备份包含非法路径")
	}
	if strings.ContainsRune(trimmed, ':') {
		return false, "", fmt.Errorf("备份包含非法盘符路径: %s", raw)
	}
	for _, seg := range strings.Split(trimmed, "/") {
		if seg == ".." || seg == "." || seg == "" {
			return false, "", fmt.Errorf("备份包含不安全路径: %s", raw)
		}
	}
	cleaned = path.Clean(trimmed)
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") || strings.HasPrefix(cleaned, "/") {
		return false, "", fmt.Errorf("备份包含不安全路径: %s", raw)
	}
	return isDir, cleaned, nil
}

// isWithinDir 确认目标路径在解析为绝对路径后严格落在 root 目录之内。
func isWithinDir(root, target string) bool {
	absRoot, err1 := filepath.Abs(root)
	absTarget, err2 := filepath.Abs(target)
	if err1 != nil || err2 != nil {
		return false
	}
	rel, err := filepath.Rel(absRoot, absTarget)
	if err != nil {
		return false
	}
	return rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func readZipEntryBytesLimited(zf *zip.File, maxEntry int64, remainingTotal *int64) ([]byte, error) {
	limit := maxEntry
	if *remainingTotal < limit {
		limit = *remainingTotal
	}
	if limit < 0 {
		return nil, errors.New("备份总解压体积超出上限")
	}

	rc, err := zf.Open()
	if err != nil {
		return nil, err
	}
	defer rc.Close()

	data, err := io.ReadAll(io.LimitReader(rc, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > maxEntry {
		return nil, fmt.Errorf("单文件解压体积超过 %dMB 上限", maxEntry/(1024*1024))
	}
	if int64(len(data)) > *remainingTotal {
		return nil, errors.New("备份总解压体积超过上限")
	}
	*remainingTotal -= int64(len(data))
	return data, nil
}

func writePlainFileAtomic(dst string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	tmp := fmt.Sprintf("%s.tmp%d", dst, backupTmpSeq.Add(1))
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, dst); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}
