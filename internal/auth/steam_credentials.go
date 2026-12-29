// @summary Steam 纯协议账密登录（RSA 公钥本地加密 + 邮箱/手机令牌二次验证）实现
package auth

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"sky-launcher/internal/platform/win"
)

const (
	steamGetRSAKeyURL         = "https://api.steampowered.com/IAuthenticationService/GetPasswordRSAPublicKey/v1/"
	steamBeginAuthCredsURL    = "https://api.steampowered.com/IAuthenticationService/BeginAuthSessionViaCredentials/v1/"
	steamUpdateGuardCodeURL   = "https://api.steampowered.com/IAuthenticationService/UpdateAuthSessionWithSteamGuardCode/v1/"
	steamGuardTypeEmailCode   = 2
	steamGuardTypeDeviceCode  = 3
	steamGuardTypeDeviceConf  = 4
	steamGuardTypeEmailConf   = 5
	steamCredSessionMaxLife   = 5 * time.Minute
)

// StartCredentials 通过 Steam 官方 WebAPI 使用 RSA 公钥加密账密登录（全程纯 HTTP，无需本地 Steam 客户端或文件）。
func (p *SteamQRProtocolProvider) StartCredentials(ctx context.Context, req ProtocolCredentialsRequest, opts AcquireOptions) (ProtocolSession, error) {
	accountName := strings.TrimSpace(req.AccountName)
	password := req.Password
	if accountName == "" || password == "" {
		return nil, errors.New("请输入 Steam 账号名和密码")
	}

	client, err := newSteamHTTPClient(opts.ProxyURL, 20*time.Second)
	if err != nil {
		return nil, err
	}

	rsaKey, err := fetchSteamRSAPublicKey(ctx, client, accountName)
	if err != nil {
		return nil, err
	}
	encryptedPwd, err := encryptSteamPasswordRSA(password, rsaKey.ModHex, rsaKey.ExpHex)
	if err != nil {
		return nil, fmt.Errorf("本地加密密码失败: %w", err)
	}

	begin, err := beginSteamCredentialsAuth(ctx, client, accountName, encryptedPwd, rsaKey.Timestamp)
	if err != nil {
		return nil, err
	}

	sessionID := "stpw-" + randomProtocolHex(8)
	bgCtx, cancel := context.WithCancel(context.Background())

	needGuard := false
	guardTypes := make([]int, 0, len(begin.AllowedConfirmations))
	guardHint := ""
	for _, c := range begin.AllowedConfirmations {
		if c.ConfirmationType == steamGuardTypeEmailCode ||
			c.ConfirmationType == steamGuardTypeDeviceCode ||
			c.ConfirmationType == steamGuardTypeDeviceConf ||
			c.ConfirmationType == steamGuardTypeEmailConf {
			needGuard = true
			guardTypes = append(guardTypes, c.ConfirmationType)
			if guardHint == "" && strings.TrimSpace(c.AssociatedMessage) != "" {
				guardHint = strings.TrimSpace(c.AssociatedMessage)
			}
		}
	}

	initStatus := ProtocolStatusExchanging
	if needGuard {
		initStatus = ProtocolStatusNeedGuard
	}

	sess := &steamCredSession{
		id:           sessionID,
		client:       client,
		proxyURL:     opts.ProxyURL,
		accountName:  accountName,
		clientID:     begin.ClientID,
		requestID:    begin.RequestID,
		steamID:      begin.SteamID,
		pollInterval: begin.Interval,
		guardTypes:   guardTypes,
		cancel:       cancel,
		state: ProtocolState{
			SessionID:     sessionID,
			Channel:       ChannelSteam,
			Kind:          ProtocolCredentials,
			Status:        initStatus,
			Step:          2,
			ExpiresAt:     time.Now().Add(steamCredSessionMaxLife).Unix(),
			NeedGuardCode: needGuard,
			GuardTypes:    guardTypes,
			GuardHint:     guardHint,
		},
	}
	go sess.runPollLoop(bgCtx)
	return sess, nil
}

type steamCredSession struct {
	id           string
	client       *http.Client
	proxyURL     string
	accountName  string
	clientID     string
	requestID    string
	steamID      string
	pollInterval time.Duration
	guardTypes   []int
	cancel       context.CancelFunc

	mu    sync.RWMutex
	state ProtocolState
}

func (s *steamCredSession) ID() string         { return s.id }
func (s *steamCredSession) Channel() Channel   { return ChannelSteam }
func (s *steamCredSession) Kind() ProtocolKind { return ProtocolCredentials }

func (s *steamCredSession) State() ProtocolState {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.state
}

func (s *steamCredSession) Cancel() {
	s.mu.Lock()
	if s.state.Status == ProtocolStatusWaiting || s.state.Status == ProtocolStatusNeedGuard || s.state.Status == ProtocolStatusExchanging {
		s.state.Status = ProtocolStatusCanceled
	}
	s.mu.Unlock()
	if s.cancel != nil {
		s.cancel()
	}
}

func (s *steamCredSession) updateState(fn func(*ProtocolState)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	fn(&s.state)
}

// SubmitGuardCode 提交 Steam 邮箱验证码或手机令牌 5 位码。
func (s *steamCredSession) SubmitGuardCode(ctx context.Context, req ProtocolGuardCodeRequest) error {
	code := strings.TrimSpace(req.Code)
	if code == "" {
		return errors.New("请输入验证码")
	}
	codeType := req.CodeType
	if codeType == 0 {
		codeType = s.pickDefaultCodeType()
	}
	if err := updateSteamGuardCode(ctx, s.client, s.clientID, s.steamID, code, codeType); err != nil {
		return err
	}
	s.updateState(func(st *ProtocolState) {
		if st.Status == ProtocolStatusNeedGuard {
			st.Status = ProtocolStatusExchanging
			st.NeedGuardCode = false
			st.Step = 2
		}
	})
	return nil
}

func (s *steamCredSession) pickDefaultCodeType() int {
	for _, t := range s.guardTypes {
		if t == steamGuardTypeDeviceCode {
			return steamGuardTypeDeviceCode
		}
	}
	for _, t := range s.guardTypes {
		if t == steamGuardTypeEmailCode {
			return steamGuardTypeEmailCode
		}
	}
	return steamGuardTypeDeviceCode
}

func (s *steamCredSession) runPollLoop(ctx context.Context) {
	interval := s.pollInterval
	if interval < 2*time.Second || interval > 8*time.Second {
		interval = 2500 * time.Millisecond
	}
	deadline := time.Now().Add(steamCredSessionMaxLife)
	consecutiveErr := 0

	// 无二次验证的账号先短等 400ms 立即拉一次，加快登录响应。
	firstWait := interval
	if !s.State().NeedGuardCode {
		firstWait = 400 * time.Millisecond
	}

	for first := true; ; first = false {
		if ctx.Err() != nil {
			return
		}
		if time.Now().After(deadline) {
			s.updateState(func(st *ProtocolState) {
				if st.Status == ProtocolStatusNeedGuard || st.Status == ProtocolStatusWaiting || st.Status == ProtocolStatusExchanging {
					st.Status = ProtocolStatusExpired
					st.ErrorCode = "AUTH_EXPIRED"
					st.ErrorMsg = "验证超时，请重新登录"
				}
			})
			return
		}

		waitDur := interval
		if first {
			waitDur = firstWait
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(waitDur):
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

		if poll.RefreshToken != "" {
			s.updateState(func(st *ProtocolState) {
				st.Status = ProtocolStatusExchanging
				st.NeedGuardCode = false
				st.Step = 2
			})
			steamID := parseSteamIDFromJWT(poll.RefreshToken)
			if steamID == 0 {
				steamID, _ = strconv.ParseUint(strings.TrimSpace(s.steamID), 10, 64)
			}
			accName := strings.TrimSpace(poll.AccountName)
			if accName == "" {
				accName = s.accountName
			}
			sessTok := SteamSessionToken{
				AccountName:  accName,
				RefreshToken: poll.RefreshToken,
				SteamID64:    steamID,
			}
			cred, updated, err := FetchSteamWebApiTicket(ctx, sessTok, s.proxyURL)
			if err != nil {
				win.Logf("[auth-steam-pwd] 账密登录后 CM 签票失败: %v", err)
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
				st.NeedGuardCode = false
				st.Step = 3
				st.Cred = cred
				st.Cookies = cookies
			})
			return
		}
	}
}

type steamRSAKeyResp struct {
	ModHex    string
	ExpHex    string
	Timestamp uint64
}

func fetchSteamRSAPublicKey(ctx context.Context, client *http.Client, accountName string) (*steamRSAKeyResp, error) {
	u := steamGetRSAKeyURL + "?account_name=" + url.QueryEscape(accountName)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", steamWebAPIUserAgent)

	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("获取 Steam 公钥失败: %w", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("获取 Steam 公钥 HTTP %d: %s", resp.StatusCode, trimBody(body))
	}
	if xres := strings.TrimSpace(resp.Header.Get("X-eresult")); xres != "" && xres != "1" {
		return nil, fmt.Errorf("%s (EResult=%s)", mapSteamEResultMessage(xres, "获取 Steam 公钥失败"), xres)
	}
	var parsed struct {
		Response struct {
			ModHex    string `json:"publickey_mod"`
			ExpHex    string `json:"publickey_exp"`
			Timestamp string `json:"timestamp"`
		} `json:"response"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return nil, fmt.Errorf("解析 Steam 公钥响应失败: %w", err)
	}
	ts, err := strconv.ParseUint(strings.TrimSpace(parsed.Response.Timestamp), 10, 64)
	if err != nil || parsed.Response.ModHex == "" || parsed.Response.ExpHex == "" {
		return nil, errors.New("Steam 公钥响应缺少必要字段")
	}
	return &steamRSAKeyResp{
		ModHex:    strings.TrimSpace(parsed.Response.ModHex),
		ExpHex:    strings.TrimSpace(parsed.Response.ExpHex),
		Timestamp: ts,
	}, nil
}

// encryptSteamPasswordRSA 使用 Valve 返回的十六进制 RSA 公钥对密码执行标准 PKCS#1 v1.5 加密并转 Base64。
func encryptSteamPasswordRSA(password, modHex, expHex string) (string, error) {
	mod := new(big.Int)
	if _, ok := mod.SetString(strings.TrimSpace(modHex), 16); !ok || mod.Sign() <= 0 {
		return "", errors.New("无效的 RSA 模数")
	}
	expVal, err := strconv.ParseInt(strings.TrimSpace(expHex), 16, 32)
	if err != nil || expVal <= 1 {
		return "", errors.New("无效的 RSA 指数")
	}
	pub := &rsa.PublicKey{N: mod, E: int(expVal)}
	cipherBytes, err := rsa.EncryptPKCS1v15(rand.Reader, pub, []byte(password))
	if err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(cipherBytes), nil
}

type steamAllowedConfirmation struct {
	ConfirmationType  int    `json:"confirmation_type"`
	AssociatedMessage string `json:"associated_message"`
}

type steamCredBeginResp struct {
	ClientID             string
	RequestID            string
	SteamID              string
	Interval             time.Duration
	AllowedConfirmations []steamAllowedConfirmation
}

func beginSteamCredentialsAuth(ctx context.Context, client *http.Client, accountName, encryptedPwd string, timestamp uint64) (*steamCredBeginResp, error) {
	payload := map[string]any{
		"device_friendly_name": "Sky Launcher",
		"account_name":         accountName,
		"encrypted_password":   encryptedPwd,
		"encryption_timestamp": timestamp,
		"remember_login":       true,
		"platform_type":        1, // EAuthTokenPlatformType_SteamClient
		"persistence":          1, // k_ESessionPersistence_Persistent
		"website_id":           "Client",
		"device_details": map[string]any{
			"device_friendly_name": "Sky Launcher",
			"platform_type":        1,
			"os_type":              16,
			"gaming_device_type":   1,
		},
		"qos_level": 2,
	}
	rawJSON, _ := json.Marshal(payload)
	form := url.Values{}
	form.Set("input_json", string(rawJSON))

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, steamBeginAuthCredsURL, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("User-Agent", steamWebAPIUserAgent)

	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("连接 Steam 登录接口失败: %w", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 128*1024))
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("Steam 账密登录 HTTP %d: %s", resp.StatusCode, trimBody(body))
	}

	var parsed struct {
		Response struct {
			ClientID             string                     `json:"client_id"`
			RequestID            string                     `json:"request_id"`
			SteamID              string                     `json:"steamid"`
			Interval             float64                    `json:"interval"`
			AllowedConfirmations []steamAllowedConfirmation `json:"allowed_confirmations"`
			ExtendedErrorMessage string                     `json:"extended_error_message"`
		} `json:"response"`
	}
	_ = json.Unmarshal(body, &parsed)

	if xres := strings.TrimSpace(resp.Header.Get("X-eresult")); xres != "" && xres != "1" {
		msg := mapSteamEResultMessage(xres, "Steam 账号登录失败")
		if ext := strings.TrimSpace(parsed.Response.ExtendedErrorMessage); ext != "" {
			msg = msg + "（" + ext + "）"
		}
		return nil, fmt.Errorf("%s", msg)
	}
	if parsed.Response.ClientID == "" || parsed.Response.RequestID == "" {
		return nil, fmt.Errorf("Steam 账密登录响应缺少会话字段: %s", trimBody(body))
	}
	iv := time.Duration(parsed.Response.Interval * float64(time.Second))
	if iv < 2*time.Second {
		iv = 2500 * time.Millisecond
	}
	return &steamCredBeginResp{
		ClientID:             parsed.Response.ClientID,
		RequestID:            parsed.Response.RequestID,
		SteamID:              parsed.Response.SteamID,
		Interval:             iv,
		AllowedConfirmations: parsed.Response.AllowedConfirmations,
	}, nil
}

func updateSteamGuardCode(ctx context.Context, client *http.Client, clientID, steamID, code string, codeType int) error {
	payload := map[string]any{
		"client_id": clientID,
		"steamid":   steamID,
		"code":      code,
		"code_type": codeType,
	}
	rawJSON, _ := json.Marshal(payload)
	form := url.Values{}
	form.Set("input_json", string(rawJSON))

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, steamUpdateGuardCodeURL, strings.NewReader(form.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("User-Agent", steamWebAPIUserAgent)

	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("提交 Steam 验证码失败: %w", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("提交 Steam 验证码 HTTP %d: %s", resp.StatusCode, trimBody(body))
	}
	if xres := strings.TrimSpace(resp.Header.Get("X-eresult")); xres != "" && xres != "1" {
		return errors.New(mapSteamEResultMessage(xres, "验证码校验失败，请重试"))
	}
	return nil
}

func mapSteamEResultMessage(code, fallback string) string {
	switch strings.TrimSpace(code) {
	case "5":
		return "Steam 账号名或密码错误"
	case "20":
		return "Steam 认证服务暂时不可用，请检查网络或登录代理后重试"
	case "63", "65":
		return "邮箱或令牌验证码不正确，请核对后重试"
	case "84":
		return "尝试次数过多已被 Steam 临时限流，请稍后再试"
	case "88":
		return "手机令牌码不匹配，请等待下一组 5 位码后重试"
	default:
		return fallback
	}
}
