// @summary 编译期版本/构建号注入、开发版自动识别与 --version-json 输出
package core

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	goruntime "runtime"
	"runtime/debug"
	"strconv"
	"strings"

	"sky-launcher/internal/release"
)

// Version、Build 与 BuildTime 供 CI 发布构建通过 -ldflags 注入；
// 未注入时由 init() 从编译嵌入的 VCS 信息补全开发版标识。
var (
	Version   = "0.1.0"
	Build     = "0"
	BuildTime = ""
)

func init() {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return
	}
	Version, Build, BuildTime = applyBuildInfo(Version, Build, BuildTime, info)
}

// applyBuildInfo 用 Go 构建元信息补齐版本、开发构建号与构建时间，绝不覆盖 CI 注入的正整数构建号。
func applyBuildInfo(version, build, buildTime string, info *debug.BuildInfo) (string, string, string) {
	if info == nil {
		return version, build, buildTime
	}
	if version == "0.1.0" && info.Main.Version != "" && info.Main.Version != "(devel)" {
		version = normalizeVersion(info.Main.Version)
	}
	for _, s := range info.Settings {
		switch s.Key {
		case "vcs.revision":
			if build == "0" && len(s.Value) >= 7 {
				build = "dev-" + s.Value[:7]
			}
		case "vcs.time":
			if buildTime == "" && s.Value != "" {
				buildTime = s.Value
			}
		}
	}
	return version, build, buildTime
}

var (
	pseudoWithPre = regexp.MustCompile(`^(.+?)-0\.\d{14}-[0-9a-f]{12}$`)
	pseudoNoPre   = regexp.MustCompile(`^(.+?)-\d{14}-[0-9a-f]{12}$`)
)

func normalizeVersion(v string) string {
	v = strings.TrimPrefix(v, "v")
	dirty := strings.Contains(v, "+dirty")
	if i := strings.Index(v, "+"); i >= 0 {
		v = v[:i]
	}
	base := ""
	switch {
	case pseudoWithPre.MatchString(v):
		base = pseudoWithPre.FindStringSubmatch(v)[1]
	case pseudoNoPre.MatchString(v):
		base = pseudoNoPre.FindStringSubmatch(v)[1]
	default:
		if dirty {
			return v + "+dirty"
		}
		return v
	}
	if base == "0.0.0" {
		if dirty {
			return "dev.dirty"
		}
		return "dev"
	}
	if dirty {
		return base + "+dev.dirty"
	}
	return base + "+dev"
}

// BuildNumber 解析正整数构建号；开发版或非正整数返回 0。
func BuildNumber() int {
	n, err := strconv.Atoi(strings.TrimSpace(Build))
	if err != nil || n <= 0 {
		return 0
	}
	return n
}

// IsDevBuild 判断当前程序是否为未注入正式构建号的本地开发版。
func IsDevBuild() bool {
	return BuildNumber() <= 0
}

// AppVersionInfo 描述当前启动器编译与仓库元信息。
type AppVersionInfo struct {
	Version     string `json:"version"`
	Build       string `json:"build"`
	BuildNum    int    `json:"build_num"`
	BuildTime   string `json:"build_time"`
	GoVersion   string `json:"go_version"`
	IsDevBuild  bool   `json:"is_dev_build"`
	TrustedRepo string `json:"trusted_repo"`
	GitHubURL   string `json:"github_url"`
}

// CurrentVersionInfo 返回当前运行的启动器版本与构建元信息快照。
func CurrentVersionInfo() AppVersionInfo {
	return AppVersionInfo{
		Version:     Version,
		Build:       Build,
		BuildNum:    BuildNumber(),
		BuildTime:   BuildTime,
		GoVersion:   goruntime.Version(),
		IsDevBuild:  IsDevBuild(),
		TrustedRepo: release.TrustedRepo,
		GitHubURL:   release.GitHubURL,
	}
}

// PrintVersionJSON 向 stdout 输出包含版本、构建号、SHA-256 与离线 Sigstore 溯源校验结果的 JSON（对应 --version-json）。
func PrintVersionJSON() {
	info := CurrentVersionInfo()
	var exeSHA256 string
	var prov release.ProvenanceResult

	curExe, exeErr := os.Executable()
	if exeErr == nil && strings.TrimSpace(curExe) != "" {
		exeSHA256, _ = fileSHA256(curExe)
		bundlePath := resolveOfflineBundlePath(curExe, DefaultDataDir())
		prov, _ = release.VerifyFileWithCache(context.Background(), curExe, bundlePath, info.BuildNum, false)
		if prov.Version == "" {
			prov.Version = info.Version
		}
		if prov.Build == 0 {
			prov.Build = info.BuildNum
		}
		if prov.SHA256 == "" {
			prov.SHA256 = exeSHA256
		}
	} else {
		errMsg := "unknown"
		if exeErr != nil {
			errMsg = exeErr.Error()
		}
		prov = release.ProvenanceResult{
			Status:  "unverified",
			Summary: "无法定位当前可执行文件：" + errMsg,
			Version: info.Version,
			Build:   info.BuildNum,
		}
	}

	payload := struct {
		Version           string                   `json:"version"`
		Build             string                   `json:"build"`
		BuildNum          int                      `json:"build_num"`
		BuildTime         string                   `json:"build_time"`
		GoVersion         string                   `json:"go_version"`
		IsDevBuild        bool                     `json:"is_dev_build"`
		TrustedRepo       string                   `json:"trusted_repo"`
		GitHubURL         string                   `json:"github_url"`
		ProvenanceEnabled bool                     `json:"provenance_enabled"`
		ExeSHA256         string                   `json:"exe_sha256"`
		Provenance        release.ProvenanceResult `json:"provenance"`
	}{
		Version:           info.Version,
		Build:             info.Build,
		BuildNum:          info.BuildNum,
		BuildTime:         info.BuildTime,
		GoVersion:         info.GoVersion,
		IsDevBuild:        info.IsDevBuild,
		TrustedRepo:       info.TrustedRepo,
		GitHubURL:         info.GitHubURL,
		ProvenanceEnabled: release.ProvenanceEnabled(),
		ExeSHA256:         exeSHA256,
		Provenance:        prov,
	}

	b, err := json.Marshal(payload)
	if err != nil {
		fmt.Println(`{}`)
		return
	}
	fmt.Println(string(b))
}

func resolveOfflineBundlePath(curExe, baseDir string) string {
	sidecar := curExe + ".sigstore.json"
	if isRegularFile(sidecar) {
		return sidecar
	}
	if strings.TrimSpace(baseDir) != "" {
		fallback := filepath.Join(baseDir, "bin", "current.sigstore.json")
		if isRegularFile(fallback) {
			return fallback
		}
	}
	return sidecar
}

func isRegularFile(p string) bool {
	if strings.TrimSpace(p) == "" {
		return false
	}
	st, err := os.Stat(p)
	return err == nil && !st.IsDir()
}

func fileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()

	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
