// @summary 通过独立 WebView2 子进程执行 TGC Web OAuth 取票与静默续期
package auth

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"sky-launcher/internal/platform/win"
)

// WebOAuthProvider 通过拉起当前可执行文件的 --oauth-window 子进程获取指定渠道票据。
type WebOAuthProvider struct {
	ch Channel
}

// NewWebOAuthProvider 创建指定渠道的 Web OAuth 提供者。
func NewWebOAuthProvider(ch Channel) *WebOAuthProvider {
	return &WebOAuthProvider{ch: ch}
}

func (p *WebOAuthProvider) Channel() Channel { return p.ch }

func (p *WebOAuthProvider) Acquire(ctx context.Context, opts AcquireOptions) (*Credential, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, fmt.Errorf("定位当前程序路径失败: %w", err)
	}
	args := []string{"--oauth-window", "--channel", string(p.ch)}
	if opts.ProfileDir != "" {
		args = append(args, "--profile", opts.ProfileDir)
	}
	if opts.Silent {
		args = append(args, "--silent")
	}
	if opts.SilentFailOnly {
		args = append(args, "--silent-fail-only")
	}
	if opts.SilentTimeoutSec > 0 {
		args = append(args, "--silent-timeout", strconv.Itoa(opts.SilentTimeoutSec))
	}
	if opts.ProxyURL != "" {
		args = append(args, "--proxy", opts.ProxyURL)
	}
	win.Logf("[auth] 启动 OAuth 取票 ch=%s silent=%v failOnly=%v hasProxy=%v", p.ch, opts.Silent, opts.SilentFailOnly, opts.ProxyURL != "")

	cmd := exec.CommandContext(ctx, exe, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return nil, fmt.Errorf("OAuth 取票失败 (%s): %s", p.ch, msg)
	}

	lines := strings.Split(strings.TrimSpace(stdout.String()), "\n")
	if len(lines) == 0 || strings.TrimSpace(lines[len(lines)-1]) == "" {
		return nil, fmt.Errorf("OAuth 未返回有效凭证 (%s)", p.ch)
	}
	var raw struct {
		ID    string `json:"id"`
		Alias string `json:"alias"`
		Token string `json:"token"`
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(lines[len(lines)-1])), &raw); err != nil {
		return nil, fmt.Errorf("解析 OAuth 输出失败: %w", err)
	}
	if raw.ID == "" || raw.Token == "" {
		return nil, fmt.Errorf("OAuth 返回凭证字段不完整 (%s)", p.ch)
	}
	exp := time.Now().Add(50 * time.Minute)
	if parsedExp, ok := ParseJWTExpiry(raw.Token); ok && parsedExp.After(time.Now().Add(time.Minute)) {
		exp = parsedExp
	}
	return &Credential{
		Channel:   p.ch,
		PlayerID:  raw.ID,
		Alias:     raw.Alias,
		Token:     raw.Token,
		ExpiresAt: exp,
		AuthRoute: RouteWeb,
	}, nil
}

// RegisterAllWebOAuth 将 TGC 网页中转可用的 7 个渠道注册到 Registry。
// 注：Steam 的 TGC OpenID 网页回调（oauth_redirect）目前在服务端固定返回 invalid_code，
// 因此 Steam 统一走纯 Go 协议扫码 + CM WebApi 票据（SteamQRProtocolProvider），不再暴露失效的网页入口。
func RegisterAllWebOAuth(reg *Registry) {
	for _, ch := range []Channel{
		ChannelHuawei, ChannelGoogle, ChannelApple, ChannelFacebook,
		ChannelNintendo, ChannelSony, ChannelTwitch,
	} {
		reg.Register(NewWebOAuthProvider(ch))
	}
}
