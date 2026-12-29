// @summary Steam 纯协议扫码登录（IAuthenticationService QR）与 refresh_token 静默续期实现
package auth

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	qrcode "github.com/skip2/go-qrcode"

	"sky-launcher/internal/netdns"
	"sky-launcher/internal/platform/win"
)

const (
	steamWebAPIUserAgent       = "Valve/Steam HTTP Client 1.0"
	steamBeginAuthQRURL        = "https://api.steampowered.com/IAuthenticationService/BeginAuthSessionViaQR/v1/"
	steamPollAuthStatusURL     = "https://api.steampowered.com/IAuthenticationService/PollAuthSessionStatus/v1/"
	steamCookieOrigin          = "https://steamcommunity.com/"
	steamCookieRefreshToken    = "steam_refresh_token"
	steamCookieAccountName     = "steam_account_name"
	steamCookieSteamID         = "steam_id64"
	steamCookiePersonaName     = "steam_persona_name"
	steamQRSessionMaxLifetime  = 5 * time.Minute
)

// SteamQRProtocolProvider 实现 Steam 渠道纯协议扫码登录与长效 refresh_token 静默续期。
type SteamQRProtocolProvider struct{}

// NewSteamQRProtocolProvider 创建 Steam 纯协议扫码登录提供器。
func NewSteamQRProtocolProvider() *SteamQRProtocolProvider {
	return &SteamQRProtocolProvider{}
}

func (p *SteamQRProtocolProvider) Channel() Channel   { return ChannelSteam }
func (p *SteamQRProtocolProvider) Kind() ProtocolKind { return ProtocolQR }

// Start 发起一次新的 Steam Guard 手机扫码登录会话。
func (p *SteamQRProtocolProvider) Start(ctx context.Context, opts AcquireOptions) (ProtocolSession, error) {
	client, err := newSteamHTTPClient(opts.ProxyURL, 20*time.Second)
	if err != nil {
		return nil, err
	}
	begin, err := beginSteamQRAuth(ctx, client)
	if err != nil {
		return nil, fmt.Errorf("获取 Steam 登录二维码失败: %w", err)
	}
	qrDataURL, err := encodeQRDataURL(begin.ChallengeURL)
	if err != nil {
		return nil, fmt.Errorf("生成 Steam 二维码图片失败: %w", err)
	}

	sessionID := "stqr-" + randomProtocolHex(8)
	bgCtx, cancel := context.WithCancel(context.Background())
	expiresAt := time.Now().Add(steamQRSessionMaxLifetime).Unix()

	sess := &steamQRSession{
		id:           sessionID,
		client:       client,
		proxyURL:     opts.ProxyURL,
		clientID:     begin.ClientID,
		requestID:    begin.RequestID,
		pollInterval: begin.Interval,
		cancel:       cancel,
		state: ProtocolState{
			SessionID: sessionID,
			Channel:   ChannelSteam,
			Kind:      ProtocolQR,
			Status:    ProtocolStatusWaiting,
			Step:      1,
			QRDataURL: qrDataURL,
			QRContent: begin.ChallengeURL,
			ExpiresAt: expiresAt,
		},
	}
	go sess.runPollLoop(bgCtx)
	return sess, nil
}

// SilentRefresh 使用 DPAPI 持久化的 Steam refresh_token 直连 CM 静默签发新的光遇 WebApi 票据。
func (p *SteamQRProtocolProvider) SilentRefresh(ctx context.Context, cookies []SavedCookie, opts AcquireOptions) (*Credential, []SavedCookie, error) {
	sess, ok := decodeSteamSessionCookies(cookies)
	if !ok {
		return nil, nil, errors.New("缺少可复用的 Steam 协议登录态")
	}
	cred, updated, err := FetchSteamWebApiTicket(ctx, sess, opts.ProxyURL)
	if err != nil {
		return nil, nil, err
	}
	return cred, encodeSteamSessionCookies(updated), nil
}

type steamQRBeginResp struct {
	ClientID     string
	ChallengeURL string
	RequestID    string
	Interval     time.Duration
}

type steamQRSession struct {
	id           string
	client       *http.Client
	proxyURL     string
	clientID     string
	requestID    string
	pollInterval time.Duration
	cancel       context.CancelFunc

	mu    sync.RWMutex
	state ProtocolState
}

func (s *steamQRSession) ID() string         { return s.id }
func (s *steamQRSession) Channel() Channel   { return ChannelSteam }
func (s *steamQRSession) Kind() ProtocolKind { return ProtocolQR }

func (s *steamQRSession) State() ProtocolState {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.state
}

func (s *steamQRSession) Cancel() {
	s.mu.Lock()
	if s.state.Status == ProtocolStatusWaiting || s.state.Status == ProtocolStatusScanned || s.state.Status == ProtocolStatusExchanging {
		s.state.Status = ProtocolStatusCanceled
	}
	s.mu.Unlock()
	if s.cancel != nil {
		s.cancel()
	}
}

func (s *steamQRSession) updateState(fn func(*ProtocolState)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	fn(&s.state)
}

func (s *steamQRSession) runPollLoop(ctx context.Context) {
	interval := s.pollInterval
	if interval < 2*time.Second || interval > 10*time.Second {
		interval = 3 * time.Second
	}
	deadline := time.Now().Add(steamQRSessionMaxLifetime)
	consecutiveErr := 0

	for {
		if ctx.Err() != nil {
			return
		}
		if time.Now().After(deadline) {
			s.updateState(func(st *ProtocolState) {
				if st.Status == ProtocolStatusWaiting || st.Status == ProtocolStatusScanned {
					st.Status = ProtocolStatusExpired
					st.ErrorCode = "QR_EXPIRED"
					st.ErrorMsg = "二维码已过期，请点击刷新重新获取"
				}
			})
			return
		}

		select {
		case <-ctx.Done():
			return
		case <-time.After(interval):
		}

		poll, err := pollSteamQRAuth(ctx, s.client, s.clientID, s.requestID)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			consecutiveErr++
			if consecutiveErr >= 5 {
				s.updateState(func(st *ProtocolState) {
					st.Status = ProtocolStatusFailed
					st.ErrorCode = "POLL_FAILED"
					st.ErrorMsg = err.Error()
				})
				return
			}
			continue
		}
		consecutiveErr = 0

		// Steam 每隔约 30 秒会轮换一次 challenge_url，静默刷新二维码图片避免过期中断。
		if poll.NewClientID != "" && poll.NewChallengeURL != "" && poll.NewClientID != s.clientID {
			s.clientID = poll.NewClientID
			if newQR, qErr := encodeQRDataURL(poll.NewChallengeURL); qErr == nil {
				s.updateState(func(st *ProtocolState) {
					st.QRDataURL = newQR
					st.QRContent = poll.NewChallengeURL
				})
			}
		}

		if poll.RefreshToken != "" {
			s.updateState(func(st *ProtocolState) {
				st.Status = ProtocolStatusExchanging
				st.Step = 2
			})
			steamID := parseSteamIDFromJWT(poll.RefreshToken)
			sessTok := SteamSessionToken{
				AccountName:  poll.AccountName,
				RefreshToken: poll.RefreshToken,
				SteamID64:    steamID,
			}
			cred, updated, err := FetchSteamWebApiTicket(ctx, sessTok, s.proxyURL)
			if err != nil {
				win.Logf("[auth-steam-qr] 扫码换票失败: %v", err)
				s.updateState(func(st *ProtocolState) {
					st.Status = ProtocolStatusFailed
					st.ErrorCode = "EXCHANGE_FAILED"
					st.ErrorMsg = err.Error()
				})
				return
			}
			cookies := encodeSteamSessionCookies(updated)
			s.updateState(func(st *ProtocolState) {
				st.Status = ProtocolStatusConfirmed
				st.Step = 3
				st.Cred = cred
				st.Cookies = cookies
			})
			return
		}

		if poll.HadRemoteInteraction {
			s.updateState(func(st *ProtocolState) {
				if st.Status == ProtocolStatusWaiting {
					st.Status = ProtocolStatusScanned
					st.Step = 2
				}
			})
		}
	}
}

func beginSteamQRAuth(ctx context.Context, client *http.Client) (*steamQRBeginResp, error) {
	payload := map[string]any{
		"device_friendly_name": "Sky Launcher",
		"platform_type":        1, // EAuthTokenPlatformType_SteamClient
		"device_details": map[string]any{
			"device_friendly_name": "Sky Launcher",
			"platform_type":        1,
			"os_type":              16,
			"gaming_device_type":   1,
		},
		"website_id": "Client",
	}
	rawJSON, _ := json.Marshal(payload)
	form := url.Values{}
	form.Set("input_json", string(rawJSON))

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, steamBeginAuthQRURL, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("User-Agent", steamWebAPIUserAgent)

	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 128*1024))
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("BeginAuthSessionViaQR HTTP %d: %s", resp.StatusCode, trimBody(body))
	}
	if xres := strings.TrimSpace(resp.Header.Get("X-eresult")); xres != "" && xres != "1" {
		return nil, fmt.Errorf("BeginAuthSessionViaQR EResult=%s", xres)
	}
	var parsed struct {
		Response struct {
			ClientID     string  `json:"client_id"`
			ChallengeURL string  `json:"challenge_url"`
			RequestID    string  `json:"request_id"`
			Interval     float64 `json:"interval"`
		} `json:"response"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, fmt.Errorf("解析 Steam QR 响应失败: %w", err)
	}
	if parsed.Response.ClientID == "" || parsed.Response.ChallengeURL == "" || parsed.Response.RequestID == "" {
		return nil, fmt.Errorf("Steam QR 响应缺少必要字段: %s", trimBody(body))
	}
	iv := time.Duration(parsed.Response.Interval * float64(time.Second))
	if iv < 2*time.Second {
		iv = 3 * time.Second
	}
	return &steamQRBeginResp{
		ClientID:     parsed.Response.ClientID,
		ChallengeURL: parsed.Response.ChallengeURL,
		RequestID:    parsed.Response.RequestID,
		Interval:     iv,
	}, nil
}

type steamQRPollResp struct {
	NewClientID          string
	NewChallengeURL      string
	RefreshToken         string
	AccessToken          string
	AccountName          string
	HadRemoteInteraction bool
}

func pollSteamQRAuth(ctx context.Context, client *http.Client, clientID, requestID string) (*steamQRPollResp, error) {
	payload := map[string]any{
		"client_id":  clientID,
		"request_id": requestID,
	}
	rawJSON, _ := json.Marshal(payload)
	form := url.Values{}
	form.Set("input_json", string(rawJSON))

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, steamPollAuthStatusURL, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("User-Agent", steamWebAPIUserAgent)

	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 128*1024))
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("PollAuthSessionStatus HTTP %d: %s", resp.StatusCode, trimBody(body))
	}
	if xres := strings.TrimSpace(resp.Header.Get("X-eresult")); xres != "" && xres != "1" {
		return nil, fmt.Errorf("Steam 扫码状态异常 (EResult=%s)", xres)
	}
	var parsed struct {
		Response struct {
			NewClientID          string `json:"new_client_id"`
			NewChallengeURL      string `json:"new_challenge_url"`
			RefreshToken         string `json:"refresh_token"`
			AccessToken          string `json:"access_token"`
			AccountName          string `json:"account_name"`
			HadRemoteInteraction bool   `json:"had_remote_interaction"`
		} `json:"response"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, err
	}
	return &steamQRPollResp{
		NewClientID:          parsed.Response.NewClientID,
		NewChallengeURL:      parsed.Response.NewChallengeURL,
		RefreshToken:         parsed.Response.RefreshToken,
		AccessToken:          parsed.Response.AccessToken,
		AccountName:          parsed.Response.AccountName,
		HadRemoteInteraction: parsed.Response.HadRemoteInteraction,
	}, nil
}

func encodeQRDataURL(content string) (string, error) {
	pngBytes, err := qrcode.Encode(content, qrcode.Medium, 256)
	if err != nil {
		return "", err
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(pngBytes), nil
}

func parseSteamIDFromJWT(token string) uint64 {
	parts := strings.Split(token, ".")
	if len(parts) < 2 {
		return 0
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return 0
	}
	var claims struct {
		Sub string `json:"sub"`
	}
	if err := json.Unmarshal(raw, &claims); err != nil {
		return 0
	}
	v, _ := strconv.ParseUint(strings.TrimSpace(claims.Sub), 10, 64)
	return v
}

func encodeSteamSessionCookies(sess SteamSessionToken) []SavedCookie {
	exp := time.Now().Add(180 * 24 * time.Hour)
	out := []SavedCookie{
		{URL: steamCookieOrigin, Name: steamCookieRefreshToken, Value: sess.RefreshToken, Expires: exp, Secure: true, HttpOnly: true},
		{URL: steamCookieOrigin, Name: steamCookieAccountName, Value: sess.AccountName, Expires: exp, Secure: true, HttpOnly: true},
	}
	if sess.SteamID64 != 0 {
		out = append(out, SavedCookie{URL: steamCookieOrigin, Name: steamCookieSteamID, Value: strconv.FormatUint(sess.SteamID64, 10), Expires: exp, Secure: true})
	}
	if sess.PersonaName != "" {
		out = append(out, SavedCookie{URL: steamCookieOrigin, Name: steamCookiePersonaName, Value: sess.PersonaName, Expires: exp, Secure: true})
	}
	return out
}

func decodeSteamSessionCookies(cookies []SavedCookie) (SteamSessionToken, bool) {
	var sess SteamSessionToken
	for _, ck := range cookies {
		switch ck.Name {
		case steamCookieRefreshToken:
			sess.RefreshToken = strings.TrimSpace(ck.Value)
		case steamCookieAccountName:
			sess.AccountName = strings.TrimSpace(ck.Value)
		case steamCookieSteamID:
			sess.SteamID64, _ = strconv.ParseUint(strings.TrimSpace(ck.Value), 10, 64)
		case steamCookiePersonaName:
			sess.PersonaName = strings.TrimSpace(ck.Value)
		}
	}
	if sess.RefreshToken == "" || sess.AccountName == "" {
		return sess, false
	}
	if sess.SteamID64 == 0 {
		sess.SteamID64 = parseSteamIDFromJWT(sess.RefreshToken)
	}
	return sess, true
}

func newSteamHTTPClient(proxyURL string, timeout time.Duration) (*http.Client, error) {
	tr := netdns.NewTransport()
	if strings.TrimSpace(proxyURL) != "" {
		raw := strings.TrimSpace(proxyURL)
		if !strings.Contains(raw, "://") {
			raw = "http://" + raw
		}
		u, err := url.Parse(raw)
		if err != nil {
			return nil, fmt.Errorf("解析代理地址失败: %w", err)
		}
		tr.Proxy = http.ProxyURL(u)
	}
	return &http.Client{
		Transport: tr,
		Timeout:   timeout,
	}, nil
}
