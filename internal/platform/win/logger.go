// @summary 线程安全的脱敏滚动文件日志（落盘至 dataDir/log.txt，单文件 2MB 滚动）
package win

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

const maxLogFileSize = 2 * 1024 * 1024

var (
	logMu      sync.Mutex
	logFile    *os.File
	logPath    string
	reJWT      = regexp.MustCompile(`eyJ[A-Za-z0-9_-]{6,}\.[A-Za-z0-9_-]{6,}\.[A-Za-z0-9_-]*`)
	reJSONTok  = regexp.MustCompile(`("token"\s*:\s*")[^"]+(")`)
	reQueryTok = regexp.MustCompile(`(?i)(token|signature|secret)=[^&\s]+`)
	reEmail    = regexp.MustCompile(`([A-Za-z0-9._%+-]{1,3})[A-Za-z0-9._%+-]*@([A-Za-z0-9.-]+\.[A-Za-z]{2,})`)
)

// InitLogger 初始化本地脱敏滚动日志文件。
func InitLogger(dataDir string) error {
	logMu.Lock()
	defer logMu.Unlock()

	if logFile != nil {
		_ = logFile.Close()
		logFile = nil
	}
	if strings.TrimSpace(dataDir) == "" {
		return nil
	}
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return err
	}
	p := filepath.Join(dataDir, "log.txt")
	rotateIfNeededLocked(p)
	f, err := os.OpenFile(p, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	logPath = p
	logFile = f
	return nil
}

// LogFilePath 返回当前日志文件路径；未初始化时返回空串。
func LogFilePath() string {
	logMu.Lock()
	defer logMu.Unlock()
	return logPath
}

// CloseLogger 关闭当前日志文件句柄。
func CloseLogger() {
	logMu.Lock()
	defer logMu.Unlock()
	if logFile != nil {
		_ = logFile.Close()
		logFile = nil
	}
}

// Logf 写入一行脱敏日志；未初始化日志文件时静默跳过。
func Logf(format string, args ...any) {
	msg := SanitizeLog(fmt.Sprintf(format, args...))
	line := fmt.Sprintf("%s %s\n", time.Now().Format("2006-01-02 15:04:05.000"), strings.TrimRight(msg, "\r\n"))

	logMu.Lock()
	defer logMu.Unlock()
	if logFile == nil {
		return
	}
	if info, err := logFile.Stat(); err == nil && info.Size() >= maxLogFileSize {
		_ = logFile.Close()
		logFile = nil
		rotateIfNeededLocked(logPath)
		if f, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600); err == nil {
			logFile = f
		}
	}
	if logFile != nil {
		_, _ = logFile.WriteString(line)
	}
}

// SanitizeLog 对日志文本中的 JWT、token 与邮箱执行脱敏。
func SanitizeLog(s string) string {
	s = reJWT.ReplaceAllString(s, "[REDACTED_JWT]")
	s = reJSONTok.ReplaceAllString(s, `${1}[REDACTED]${2}`)
	s = reQueryTok.ReplaceAllString(s, `${1}=[REDACTED]`)
	s = reEmail.ReplaceAllString(s, `${1}***@${2}`)
	return s
}

func rotateIfNeededLocked(p string) {
	info, err := os.Stat(p)
	if err != nil || info.Size() < maxLogFileSize {
		return
	}
	prev := filepath.Join(filepath.Dir(p), "log.prev.txt")
	_ = os.Remove(prev)
	_ = os.Rename(p, prev)
}
