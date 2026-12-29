// @summary 华为国际服纯 HTTP 协议扫码登录与 CAS Cookie 静默续期实现
package auth

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	qrcode "github.com/skip2/go-qrcode"

	"sky-launcher/internal/netdns"
	"sky-launcher/internal/platform/win"
)

const (
	defaultHuaweiOAuthSignInURL = "https://live.radiance.thatgamecompany.com/account/auth/oauth_signin?type=Huawei&token="
	huaweiDesktopUA             = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"
	huaweiQRCodeTimeout         = "103000201"
	huaweiQRCodeScanned         = "103000202"
	huaweiQRCodeConfirmed       = "0"
)

var metaRefreshURLRe = regexp.MustCompile(`(?i)URL=([^"'\s>]+)`)

// HuaweiQRProtocolProvider 实现华为渠道纯 HTTP 协议扫码与 Cookie 静默续期。
type HuaweiQRProtocolProvider struct {
	signInURL string
}

// NewHuaweiQRProtocolProvider 创建华为国际服纯 HTTP 扫码协议提供器。
func NewHuaweiQRProtocolProvider() *HuaweiQRProtocolProvider {
	return &HuaweiQRProtocolProvider{signInURL: defaultHuaweiOAuthSignInURL}
}

func (p *HuaweiQRProtocolProvider) Channel() Channel   { return ChannelHuawei }
func (p *HuaweiQRProtocolProvider) Kind() ProtocolKind { return ProtocolQR }

// Start 启动一次新的华为纯 HTTP 扫码登录会话：向华为 CAS 申请二维码并在后台轮询扫码与确认状态。
func (p *HuaweiQRProtocolProvider) Start(ctx context.Context, opts AcquireOptions) (ProtocolSession, error) {
	client, jar, err := newHuaweiProtocolClient(opts.ProxyURL, 35*time.Second)
	if err != nil {
		return nil, err
	}
	hctx, err := p.bootstrapCAS(ctx, client)
	if err != nil {
		return nil, fmt.Errorf("初始化华为扫码会话失败: %w", err)
	}
	qrInfo, err := fetchHuaweiQRInfo(ctx, client, hctx)
	if err != nil {
		return nil, fmt.Errorf("获取华为登录二维码失败: %w", err)
	}
	pngBytes, err := qrcode.Encode(qrInfo.Content, qrcode.Medium, 256)
	if err != nil {
		return nil, fmt.Errorf("生成二维码图片失败: %w", err)
	}
	qrDataURL := "data:image/png;base64," + base64.StdEncoding.EncodeToString(pngBytes)

	expUnix := parseHuaweiExpiry(qrInfo.ExpiredTime)
	sessionID := "hwqr-" + randomProtocolHex(8)
	bgCtx, cancel := context.WithCancel(context.Background())

	sess := &huaweiQRSession{
		id:     sessionID,
		client: client,
		jar:    jar,
		hctx:   hctx,
		qrInfo: qrInfo,
		cancel: cancel,
		state: ProtocolState{
			SessionID: sessionID,
			Channel:   ChannelHuawei,
			Kind:      ProtocolQR,
			Status:    ProtocolStatusWaiting,
			Step:      1,
			QRDataURL: qrDataURL,
			QRContent: qrInfo.Content,
			ExpiresAt: expUnix,
		},
	}
	go sess.runPollLoop(bgCtx)
	return sess, nil
}

// SilentRefresh 使用已保存的华为 CAS 会话 Cookie 通过纯 HTTP jsRemoteLogin 静默换取新 OIDC 凭证。
func (p *HuaweiQRProtocolProvider) SilentRefresh(ctx context.Context, cookies []SavedCookie, opts AcquireOptions) (*Credential, []SavedCookie, error) {
	if len(cookies) == 0 {
		return nil, nil, errors.New("缺少可复用的华为协议会话")
	}
	client, jar, err := newHuaweiProtocolClient(opts.ProxyURL, 20*time.Second)
	if err != nil {
		return nil, nil, err
	}
	importSavedCookies(jar, cookies)

	hctx, err := p.bootstrapCAS(ctx, client)
	if err != nil {
		return nil, nil, fmt.Errorf("静默初始化华为会话失败: %w", err)
	}
	callbackURL, err := callHuaweiJSRemoteLogin(ctx, client, hctx)
	if err != nil {
		return nil, nil, fmt.Errorf("华为协议静默续期失效: %w", err)
	}
	cred, err := exchangeHuaweiCallback(ctx, client, hctx, callbackURL)
	if err != nil {
		return nil, nil, err
	}
	cred.AuthRoute = RouteProtocol
	updated := exportHuaweiCookies(jar, hctx)
	return cred, updated, nil
}

type huaweiCASContext struct {
	oauthOrigin        string
	authLoginDomain    string
	localHttps         string
	cVersion           string
	pageToken          string
	pageTokenKey       string
	localStorageID     string
	cookieVersion      string
	localHttpsAjaxPath string
	loginURL           string
	service            string
	reqClientType      string
	loginChannel       string
	lang               string
	clientID           string
	state              string
	scope              string
	accessType         string
	getqrContent       string
	asyncURL           string
}

type huaweiQRInfo struct {
	Content          string `json:"content"`
	QrCode           string `json:"qrCode"`
	QrToken          string `json:"qrToken"`
	QrCodeCreateTime string `json:"qrCodeCreateTime"`
	ExpiredTime      string `json:"expiredTime"`
	SessionID        string `json:"sessionID"`
	Version          string `json:"version"`
}

type huaweiAsyncResp struct {
	ResultCode  string
	UserID      string
	UserAccount string
	SiteID      string
	AccountType string
	Code        string
	OpType      string
	QrCode      string
}

type huaweiQRSession struct {
	id     string
	client *http.Client
	jar    *cookiejar.Jar
	hctx   *huaweiCASContext
	qrInfo *huaweiQRInfo
	cancel context.CancelFunc

	mu    sync.RWMutex
	state ProtocolState
}

func (s *huaweiQRSession) ID() string         { return s.id }
func (s *huaweiQRSession) Channel() Channel   { return ChannelHuawei }
func (s *huaweiQRSession) Kind() ProtocolKind { return ProtocolQR }

func (s *huaweiQRSession) State() ProtocolState {
	s.mu.RLock()
	defer s.mu.RUnlock()
	cp := s.state
	if s.state.Cred != nil {
		c := *s.state.Cred
		cp.Cred = &c
	}
	if len(s.state.Cookies) > 0 {
		cp.Cookies = append([]SavedCookie(nil), s.state.Cookies...)
	}
	return cp
}

func (s *huaweiQRSession) Cancel() {
	s.mu.Lock()
	if s.state.Status == ProtocolStatusWaiting || s.state.Status == ProtocolStatusScanned || s.state.Status == ProtocolStatusExchanging {
		s.state.Status = ProtocolStatusCanceled
	}
	s.mu.Unlock()
	if s.cancel != nil {
		s.cancel()
	}
}

func (s *huaweiQRSession) setState(fn func(*ProtocolState)) {
	s.mu.Lock()
	fn(&s.state)
	s.mu.Unlock()
}

func (s *huaweiQRSession) runPollLoop(ctx context.Context) {
	deadline := time.Unix(s.state.ExpiresAt, 0).Add(-5 * time.Second)
	if deadline.Before(time.Now().Add(15 * time.Second)) {
		deadline = time.Now().Add(170 * time.Second)
	}

	for {
		if ctx.Err() != nil {
			return
		}
		if time.Now().After(deadline) {
			s.setState(func(st *ProtocolState) {
				if st.Status == ProtocolStatusWaiting || st.Status == ProtocolStatusScanned {
					st.Status = ProtocolStatusExpired
					st.ErrorCode = "QR_EXPIRED"
					st.ErrorMsg = "二维码已过期，请重新获取"
				}
			})
			return
		}

		pollCtx, cancelPoll := context.WithTimeout(ctx, 25*time.Second)
		resp, err := pollHuaweiQRAsync(pollCtx, s.client, s.hctx, s.qrInfo)
		cancelPoll()
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			if netdns.RecoverOnError(err) {
				win.Logf("[auth-huawei-qr] 轮询遇到网络异常，触发 DNS 恢复并重试: %v", err)
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(1500 * time.Millisecond):
				continue
			}
		}

		switch resp.ResultCode {
		case huaweiQRCodeConfirmed:
			s.setState(func(st *ProtocolState) {
				st.Status = ProtocolStatusExchanging
				st.Step = 2
			})
			exCtx, cancelEx := context.WithTimeout(ctx, 25*time.Second)
			cred, cookies, exErr := s.exchangeAfterScan(exCtx, resp)
			cancelEx()
			if exErr != nil {
				if ctx.Err() != nil {
					return
				}
				win.Logf("[auth-huawei-qr] 扫码换票失败: %v", exErr)
				s.setState(func(st *ProtocolState) {
					st.Status = ProtocolStatusFailed
					st.ErrorCode = "EXCHANGE_FAILED"
					st.ErrorMsg = exErr.Error()
				})
				return
			}
			s.setState(func(st *ProtocolState) {
				st.Status = ProtocolStatusConfirmed
				st.Step = 3
				st.Cred = cred
				st.Cookies = cookies
				st.ErrorCode = ""
				st.ErrorMsg = ""
			})
			return

		case huaweiQRCodeScanned:
			s.setState(func(st *ProtocolState) {
				if st.Status == ProtocolStatusWaiting {
					st.Status = ProtocolStatusScanned
					st.Step = 2
				}
			})
			select {
			case <-ctx.Done():
				return
			case <-time.After(700 * time.Millisecond):
			}

		case huaweiQRCodeTimeout, "":
			select {
			case <-ctx.Done():
				return
			case <-time.After(700 * time.Millisecond):
			}

		default:
			if resp.ResultCode == "103000203" || resp.ResultCode == "103000204" {
				s.setState(func(st *ProtocolState) {
					st.Status = ProtocolStatusExpired
					st.ErrorCode = resp.ResultCode
					st.ErrorMsg = "二维码已失效或已在手机取消，请重新获取"
				})
				return
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(1200 * time.Millisecond):
			}
		}
	}
}

func (s *huaweiQRSession) exchangeAfterScan(ctx context.Context, scan *huaweiAsyncResp) (*Credential, []SavedCookie, error) {
	callbackURL, err := callHuaweiCodeRemoteLogin(ctx, s.client, s.hctx, s.qrInfo, scan)
	if err != nil {
		return nil, nil, err
	}
	cred, err := exchangeHuaweiCallback(ctx, s.client, s.hctx, callbackURL)
	if err != nil {
		return nil, nil, err
	}
	cred.AuthRoute = RouteProtocol
	cookies := exportHuaweiCookies(s.jar, s.hctx)
	return cred, cookies, nil
}

func newHuaweiProtocolClient(proxyURL string, timeout time.Duration) (*http.Client, *cookiejar.Jar, error) {
	jar, err := cookiejar.New(nil)
	if err != nil {
		return nil, nil, err
	}
	tr := netdns.NewTransport()
	if strings.TrimSpace(proxyURL) != "" {
		if pu, pErr := url.Parse(strings.TrimSpace(proxyURL)); pErr == nil {
			tr.Proxy = http.ProxyURL(pu)
		}
	}
	return &http.Client{
		Transport: tr,
		Jar:       jar,
		Timeout:   timeout,
	}, jar, nil
}

func (p *HuaweiQRProtocolProvider) bootstrapCAS(ctx context.Context, client *http.Client) (*huaweiCASContext, error) {
	signIn := p.signInURL
	if signIn == "" {
		signIn = defaultHuaweiOAuthSignInURL
	}
	// 1. 拉取 TGC oauth_signin 跳转页，解析华为 oauth2/v3/authorize 入口 URL
	req1, err := http.NewRequestWithContext(ctx, http.MethodGet, signIn, nil)
	if err != nil {
		return nil, err
	}
	req1.Header.Set("User-Agent", huaweiDesktopUA)
	resp1, err := client.Do(req1)
	if err != nil {
		netdns.RecoverOnError(err)
		return nil, err
	}
	raw1, _ := io.ReadAll(io.LimitReader(resp1.Body, 256*1024))
	resp1.Body.Close()
	if resp1.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("oauth_signin http %d", resp1.StatusCode)
	}
	m := metaRefreshURLRe.FindSubmatch(raw1)
	if len(m) < 2 {
		return nil, errors.New("oauth_signin 未返回华为授权跳转地址")
	}
	authURL := html.UnescapeString(strings.TrimSpace(string(m[1])))
	parsedAuth, err := url.Parse(authURL)
	if err != nil {
		return nil, fmt.Errorf("解析授权地址失败: %w", err)
	}
	oauthOrigin := parsedAuth.Scheme + "://" + parsedAuth.Host

	// 2. 预热 authorize 页面获取初始 Cookie
	req2, err := http.NewRequestWithContext(ctx, http.MethodGet, authURL, nil)
	if err != nil {
		return nil, err
	}
	req2.Header.Set("User-Agent", huaweiDesktopUA)
	resp2, err := client.Do(req2)
	if err != nil {
		netdns.RecoverOnError(err)
		return nil, err
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp2.Body, 512*1024))
	resp2.Body.Close()

	// 3. 调用 /oauth2/ajax/getLoginWay 获取华为 CAS 参数（pageToken、hwidConfig、getqrContent、asyncURL 等）
	req3, err := http.NewRequestWithContext(ctx, http.MethodPost, oauthOrigin+"/oauth2/ajax/getLoginWay", strings.NewReader(parsedAuth.RawQuery))
	if err != nil {
		return nil, err
	}
	req3.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req3.Header.Set("User-Agent", huaweiDesktopUA)
	req3.Header.Set("Referer", authURL)
	req3.Header.Set("Origin", oauthOrigin)
	req3.Header.Set("interfaceVersion", "v3")
	req3.Header.Set("fromLoginAuth", "false")
	resp3, err := client.Do(req3)
	if err != nil {
		netdns.RecoverOnError(err)
		return nil, err
	}
	raw3, _ := io.ReadAll(io.LimitReader(resp3.Body, 2*1024*1024))
	resp3.Body.Close()
	if resp3.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("getLoginWay http %d: %s", resp3.StatusCode, trimBody(raw3))
	}

	var gw struct {
		IsSuccess         string `json:"isSuccess"`
		CVersion          string `json:"cVersion"`
		LoginInteractInfo struct {
			CAS struct {
				CasJsSdkInfo struct {
					PageToken    string `json:"pageToken"`
					PageTokenKey string `json:"pageTokenKey"`
					HwidConfig   string `json:"hwidConfig"`
				} `json:"casJsSdkInfo"`
				CasJsSdkAdditionInfo struct {
					AuthLoginDomain string `json:"authLoginDomain"`
					LocalHttps      string `json:"localHttps"`
				} `json:"casJsSdkAdditionInfo"`
			} `json:"cas"`
		} `json:"loginInteractInfo"`
	}
	if err := json.Unmarshal(raw3, &gw); err != nil {
		return nil, fmt.Errorf("解析 getLoginWay 失败: %w", err)
	}
	sdk := gw.LoginInteractInfo.CAS.CasJsSdkInfo
	if sdk.HwidConfig == "" {
		return nil, errors.New("getLoginWay 未返回 hwidConfig")
	}
	cfgJSON, err := url.QueryUnescape(sdk.HwidConfig)
	if err != nil {
		cfgJSON = sdk.HwidConfig
	}
	var cfgMap map[string]any
	if err := json.Unmarshal([]byte(cfgJSON), &cfgMap); err != nil {
		return nil, fmt.Errorf("解析 hwidConfig 失败: %w", err)
	}

	strField := func(key string) string {
		v := anyToString(cfgMap[key])
		return html.UnescapeString(v)
	}
	authLoginDomain := strings.TrimRight(html.UnescapeString(gw.LoginInteractInfo.CAS.CasJsSdkAdditionInfo.AuthLoginDomain), "/")
	if authLoginDomain == "" {
		authLoginDomain = oauthOrigin
	}
	localHttps := strings.TrimRight(strField("localHttps"), "/")
	if localHttps == "" {
		localHttps = strings.TrimRight(html.UnescapeString(gw.LoginInteractInfo.CAS.CasJsSdkAdditionInfo.LocalHttps), "/")
	}
	hctx := &huaweiCASContext{
		oauthOrigin:        oauthOrigin,
		authLoginDomain:    authLoginDomain,
		localHttps:         localHttps,
		cVersion:           gw.CVersion,
		pageToken:          sdk.PageToken,
		pageTokenKey:       sdk.PageTokenKey,
		localStorageID:     strField("localStorageID"),
		cookieVersion:      strField("cookieVersion"),
		localHttpsAjaxPath: strings.TrimRight(strField("localHttpsAjaxPath"), "/"),
		loginURL:           strField("loginUrl"),
		service:            strField("service"),
		reqClientType:      strField("reqClientType"),
		loginChannel:       strField("loginChannel"),
		lang:               strField("lang"),
		clientID:           strField("clientID"),
		state:              strField("state"),
		scope:              strField("scope"),
		accessType:         strField("access_type"),
		getqrContent:       strField("getqrContent"),
		asyncURL:           strField("asyncURL"),
	}
	if hctx.localHttpsAjaxPath == "" {
		hctx.localHttpsAjaxPath = "https://id1.cloud.huawei.com/CAS/IDM_W"
	}
	if hctx.lang == "" {
		hctx.lang = "zh-cn"
	}
	if hctx.getqrContent == "" || hctx.asyncURL == "" {
		return nil, errors.New("华为返回配置缺少扫码入口地址")
	}
	return hctx, nil
}

func fetchHuaweiQRInfo(ctx context.Context, client *http.Client, hctx *huaweiCASContext) (*huaweiQRInfo, error) {
	u, err := url.Parse(hctx.getqrContent)
	if err != nil {
		return nil, err
	}
	q := u.Query()
	version := q.Get("version")
	if version == "" {
		version = "40200"
	}
	endpoint := fmt.Sprintf("%s://%s%s?version=%s", u.Scheme, u.Host, u.Path, url.QueryEscape(version))
	form := url.Values{}
	for _, k := range []string{"appID", "confirmFlag", "version", "reqClientType", "loginChannel", "appBrand"} {
		if v := q.Get(k); v != "" {
			form.Set(k, v)
		}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("User-Agent", huaweiDesktopUA)
	req.Header.Set("Origin", u.Scheme+"://"+u.Host)
	req.Header.Set("Referer", hctx.loginURL)

	resp, err := client.Do(req)
	if err != nil {
		netdns.RecoverOnError(err)
		return nil, err
	}
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 256*1024))
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("getqrInfo http %d: %s", resp.StatusCode, trimBody(raw))
	}
	var info huaweiQRInfo
	if err := json.Unmarshal(raw, &info); err != nil {
		return nil, fmt.Errorf("解析 getqrInfo 失败: %w", err)
	}
	if info.Content == "" || info.QrToken == "" {
		return nil, errors.New("getqrInfo 返回二维码内容为空")
	}
	if info.Version == "" {
		info.Version = version
	}
	return &info, nil
}

func pollHuaweiQRAsync(ctx context.Context, client *http.Client, hctx *huaweiCASContext, qr *huaweiQRInfo) (*huaweiAsyncResp, error) {
	sep := "&"
	if !strings.Contains(hctx.asyncURL, "?") {
		sep = "?"
	}
	endpoint := fmt.Sprintf("%s%st=0.%s", hctx.asyncURL, sep, randomProtocolDigits(12))
	form := url.Values{}
	form.Set("version", qr.Version)
	form.Set("expiredTime", qr.ExpiredTime)
	form.Set("qrCode", qr.QrCode)
	form.Set("qrCodeCreateTime", qr.QrCodeCreateTime)
	form.Set("qrToken", qr.QrToken)
	form.Set("sessionID", qr.SessionID)

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("User-Agent", huaweiDesktopUA)

	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 256*1024))
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("async poll http %d", resp.StatusCode)
	}
	var fields map[string]any
	if err := json.Unmarshal(raw, &fields); err != nil {
		return &huaweiAsyncResp{ResultCode: huaweiQRCodeTimeout}, nil
	}
	return &huaweiAsyncResp{
		ResultCode:  lookupCaseInsensitive(fields, "resultCode", "result_code"),
		UserID:      lookupCaseInsensitive(fields, "userID", "user_id"),
		UserAccount: lookupCaseInsensitive(fields, "userAccount", "user_account", "account"),
		SiteID:      lookupCaseInsensitive(fields, "siteID", "site_id"),
		AccountType: lookupCaseInsensitive(fields, "accountType", "account_type"),
		Code:        lookupCaseInsensitive(fields, "code"),
		OpType:      lookupCaseInsensitive(fields, "opType", "op_type"),
		QrCode:      lookupCaseInsensitive(fields, "qrCode", "qr_code"),
	}, nil
}

func callHuaweiCodeRemoteLogin(ctx context.Context, client *http.Client, hctx *huaweiCASContext, qr *huaweiQRInfo, scan *huaweiAsyncResp) (string, error) {
	endpoint := buildHuaweiAjaxEndpoint(hctx.localHttpsAjaxPath, "codeRemoteLogin", hctx.cookieVersion)
	qrCode := qr.QrCode
	if qrCode == "" {
		qrCode = scan.QrCode
	}
	form := url.Values{}
	form.Set("pageToken", hctx.pageToken)
	form.Set("pageTokenKey", hctx.pageTokenKey)
	if hctx.localStorageID != "" {
		form.Set("localStorageID", hctx.localStorageID)
	}
	form.Set("loginUrl", hctx.loginURL)
	form.Set("reqClientType", hctx.reqClientType)
	form.Set("service", hctx.service)
	form.Set("loginChannel", hctx.loginChannel)
	form.Set("lang", hctx.lang)
	form.Set("languageCode", hctx.lang)
	form.Set("appID", "com.huawei.hwidweb")
	form.Set("userID", scan.UserID)
	form.Set("siteID", scan.SiteID)
	form.Set("accountType", scan.AccountType)
	form.Set("code", scan.Code)
	form.Set("qrCode", qrCode)
	form.Set("userAccount", scan.UserAccount)
	if scan.OpType != "" {
		form.Set("opType", scan.OpType)
	}
	if hctx.state != "" {
		form.Set("state", hctx.state)
	}
	if hctx.scope != "" {
		form.Set("scope", hctx.scope)
	}
	if hctx.clientID != "" {
		form.Set("clientID", hctx.clientID)
	}
	if hctx.accessType != "" {
		form.Set("accessType", hctx.accessType)
	}
	return postHuaweiCASLogin(ctx, client, endpoint, hctx.loginURL, form)
}

func callHuaweiJSRemoteLogin(ctx context.Context, client *http.Client, hctx *huaweiCASContext) (string, error) {
	return callHuaweiJSRemoteLoginAt(ctx, client, hctx, hctx.localHttpsAjaxPath, true)
}

func callHuaweiJSRemoteLoginAt(ctx context.Context, client *http.Client, hctx *huaweiCASContext, basePath string, allowSiteRedirect bool) (string, error) {
	endpoint := buildHuaweiAjaxEndpoint(basePath, "jsRemoteLogin", hctx.cookieVersion)
	form := url.Values{}
	form.Set("pageToken", hctx.pageToken)
	form.Set("pageTokenKey", hctx.pageTokenKey)
	if hctx.localStorageID != "" {
		form.Set("localStorageID", hctx.localStorageID)
	}
	form.Set("loginUrl", hctx.loginURL)
	form.Set("reqClientType", hctx.reqClientType)
	form.Set("service", hctx.service)
	form.Set("loginChannel", hctx.loginChannel)
	form.Set("lang", hctx.lang)
	form.Set("languageCode", hctx.lang)
	form.Set("clientID", hctx.clientID)
	form.Set("client_id", hctx.clientID)
	if hctx.state != "" {
		form.Set("state", hctx.state)
	}
	if hctx.scope != "" {
		form.Set("scope", hctx.scope)
	}
	if hctx.accessType != "" {
		form.Set("access_type", hctx.accessType)
	}
	cb, errCode, siteDomain, err := postHuaweiCASLoginRaw(ctx, client, endpoint, hctx.loginURL, form)
	if err == nil {
		return cb, nil
	}
	if allowSiteRedirect && errCode == "10006002" && siteDomain != "" {
		nextBase := strings.TrimRight(siteDomain, "/") + "/CAS/IDM_W"
		return callHuaweiJSRemoteLoginAt(ctx, client, hctx, nextBase, false)
	}
	return "", err
}

func postHuaweiCASLogin(ctx context.Context, client *http.Client, endpoint, referer string, form url.Values) (string, error) {
	cb, _, _, err := postHuaweiCASLoginRaw(ctx, client, endpoint, referer, form)
	return cb, err
}

func postHuaweiCASLoginRaw(ctx context.Context, client *http.Client, endpoint, referer string, form url.Values) (callbackURL, errCode, loginSiteDomain string, err error) {
	u, err := url.Parse(endpoint)
	if err != nil {
		return "", "", "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return "", "", "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("User-Agent", huaweiDesktopUA)
	req.Header.Set("Origin", u.Scheme+"://"+u.Host)
	if referer != "" {
		req.Header.Set("Referer", referer)
	}
	resp, err := client.Do(req)
	if err != nil {
		netdns.RecoverOnError(err)
		return "", "", "", err
	}
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 512*1024))
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", "", "", fmt.Errorf("CAS 登录请求失败 http %d: %s", resp.StatusCode, trimBody(raw))
	}
	var fields map[string]any
	if err := json.Unmarshal(raw, &fields); err != nil {
		return "", "", "", fmt.Errorf("解析 CAS 登录响应失败: %w", err)
	}
	cb := html.UnescapeString(strings.TrimSpace(lookupCaseInsensitive(fields, "callbackURL", "callbackUrl")))
	if cb == "" {
		errCode = lookupCaseInsensitive(fields, "errorCode")
		errDesc := lookupCaseInsensitive(fields, "errorDesc", "hwErrorDesc")
		loginSiteDomain = lookupCaseInsensitive(fields, "loginSiteDomain")
		if errCode == "10000707" || errCode == "70001203" || errCode == "70001206" {
			return "", errCode, loginSiteDomain, errors.New("当前华为账号所属站点与登录站点不匹配，请改用网页登录")
		}
		if errDesc != "" {
			return "", errCode, loginSiteDomain, fmt.Errorf("华为登录失败(%s): %s", errCode, errDesc)
		}
		return "", errCode, loginSiteDomain, fmt.Errorf("华为登录未返回回调地址(%s)", errCode)
	}
	return cb, "", "", nil
}

func resolveHuaweiOAuthCallback(ctx context.Context, client *http.Client, hctx *huaweiCASContext, callbackURL string) (string, error) {
	cur := callbackURL
	triedJSRemote := false
	for hop := 0; hop < 5; hop++ {
		parsed, err := url.Parse(cur)
		if err != nil {
			return "", fmt.Errorf("解析回调地址失败: %w", err)
		}
		win.Logf("[auth-huawei-qr] 解析回调 hop=%d host=%s path=%s", hop, parsed.Host, parsed.Path)

		// 已到达最终 TGC oauth_redirect 或华为 oauth2 loginCallback
		if strings.Contains(parsed.Path, "/account/auth/oauth_redirect") || strings.Contains(parsed.Path, "/oauth2/") {
			return cur, nil
		}

		// 华为 CAS 扫码后常见回跳：https://id1.cloud.huawei.com/CAS/remoteLogin?...
		// 与官方 page_huawei_with_login.js 一致：命中 localHttps/remoteLogin 时先调 jsRemoteLogin 换取带 ticket 的 loginCallback。
		isRemoteLogin := strings.Contains(parsed.Path, "/remoteLogin") ||
			(hctx.localHttps != "" && strings.HasPrefix(cur, hctx.localHttps+"/remoteLogin"))
		if isRemoteLogin && !triedJSRemote {
			triedJSRemote = true
			if nextCB, jsErr := callHuaweiJSRemoteLogin(ctx, client, hctx); jsErr == nil && nextCB != "" && nextCB != cur {
				cur = nextCB
				continue
			}
		}

		// 兜底：跟随单跳 HTTP 302 重定向（不自动跳到底，方便拿到 loginCallback?ticket=...）
		noRedirClient := *client
		noRedirClient.CheckRedirect = func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, cur, nil)
		if err != nil {
			return "", err
		}
		req.Header.Set("User-Agent", huaweiDesktopUA)
		resp, err := noRedirClient.Do(req)
		if err != nil {
			netdns.RecoverOnError(err)
			return "", err
		}
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 128*1024))
		resp.Body.Close()

		loc := strings.TrimSpace(resp.Header.Get("Location"))
		if resp.StatusCode >= 300 && resp.StatusCode < 400 && loc != "" {
			if nextU, uErr := parsed.Parse(loc); uErr == nil {
				cur = nextU.String()
				continue
			}
		}
		return cur, nil
	}
	return cur, nil
}

func exchangeHuaweiCallback(ctx context.Context, client *http.Client, hctx *huaweiCASContext, callbackURL string) (*Credential, error) {
	resolvedURL, err := resolveHuaweiOAuthCallback(ctx, client, hctx, callbackURL)
	if err != nil {
		return nil, err
	}
	parsedCB, err := url.Parse(resolvedURL)
	if err != nil {
		return nil, fmt.Errorf("解析回调地址失败: %w", err)
	}

	var redirectTarget string
	if strings.Contains(parsedCB.Path, "/account/auth/oauth_redirect") {
		redirectTarget = resolvedURL
	} else {
		cbOrigin := hctx.authLoginDomain
		if parsedCB.Scheme != "" && parsedCB.Host != "" && strings.Contains(parsedCB.Path, "/oauth2/") {
			cbOrigin = parsedCB.Scheme + "://" + parsedCB.Host
		}
		if cbOrigin == "" {
			cbOrigin = hctx.oauthOrigin
		}

		// 1. 调用 /oauth2/ajax/login 换取授权重定向地址（或待确认的 signatureInfo）
		loginBody := parsedCB.RawQuery
		if loginBody != "" {
			loginBody += "&loginType=CAS_JS_SDK"
		} else {
			loginBody = "loginType=CAS_JS_SDK"
		}
		loginURL := cbOrigin + "/oauth2/ajax/login?reflushCode=0." + randomProtocolDigits(12)
		req1, err := http.NewRequestWithContext(ctx, http.MethodPost, loginURL, strings.NewReader(loginBody))
		if err != nil {
			return nil, err
		}
		req1.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req1.Header.Set("User-Agent", huaweiDesktopUA)
		req1.Header.Set("Origin", cbOrigin)
		req1.Header.Set("Referer", resolvedURL)
		req1.Header.Set("interfaceVersion", "v3")
		req1.Header.Set("fromLoginAuth", "false")

		resp1, err := client.Do(req1)
		if err != nil {
			netdns.RecoverOnError(err)
			return nil, err
		}
		raw1, _ := io.ReadAll(io.LimitReader(resp1.Body, 1024*1024))
		resp1.Body.Close()
		if resp1.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("oauth2/ajax/login http %d (host=%s path=%s): %s", resp1.StatusCode, parsedCB.Host, parsedCB.Path, trimBody(raw1))
		}
		var loginRes struct {
			Code          string                    `json:"code"`
			SignatureInfo map[string]any            `json:"signatureInfo"`
			ScopeInfo     map[string]map[string]any `json:"scopeInfo"`
			ErrorMessage  string                    `json:"errorMessage"`
		}
		if err := json.Unmarshal(raw1, &loginRes); err != nil {
			return nil, fmt.Errorf("解析 oauth2/ajax/login 失败: %w", err)
		}

		redirectTarget = strings.TrimSpace(loginRes.Code)
		// 2. 首次授权时 Huawei 返回 signatureInfo + scopeInfo，自动调用 authorizeConfirm 完成授权确认
		if redirectTarget == "" && len(loginRes.SignatureInfo) > 0 {
			confirmForm := url.Values{}
			for k, v := range loginRes.SignatureInfo {
				confirmForm.Set(k, anyToString(v))
			}
			if hctx.cVersion != "" {
				confirmForm.Set("cVersion", hctx.cVersion)
			}
			if hctx.pageToken != "" {
				confirmForm.Set("pageToken", hctx.pageToken)
			}
			if len(loginRes.ScopeInfo) > 0 {
				scopes := make([]string, 0, len(loginRes.ScopeInfo))
				for k := range loginRes.ScopeInfo {
					scopes = append(scopes, k)
				}
				confirmForm.Set("authorize_scope", strings.Join(scopes, " "))
			}
			confirmURL := cbOrigin + "/oauth2/ajax/authorizeConfirm?reflushCode=0." + randomProtocolDigits(12)
			req2, err := http.NewRequestWithContext(ctx, http.MethodPost, confirmURL, strings.NewReader(confirmForm.Encode()))
			if err != nil {
				return nil, err
			}
			req2.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			req2.Header.Set("User-Agent", huaweiDesktopUA)
			req2.Header.Set("Origin", cbOrigin)
			req2.Header.Set("Referer", resolvedURL)
			req2.Header.Set("interfaceVersion", "v3")
			req2.Header.Set("fromLoginAuth", "false")

			resp2, err := client.Do(req2)
			if err != nil {
				netdns.RecoverOnError(err)
				return nil, err
			}
			raw2, _ := io.ReadAll(io.LimitReader(resp2.Body, 512*1024))
			resp2.Body.Close()
			if resp2.StatusCode != http.StatusOK {
				return nil, fmt.Errorf("authorizeConfirm http %d: %s", resp2.StatusCode, trimBody(raw2))
			}
			var confirmRes struct {
				Code         string `json:"code"`
				ErrorMessage string `json:"errorMessage"`
			}
			if err := json.Unmarshal(raw2, &confirmRes); err != nil {
				return nil, fmt.Errorf("解析 authorizeConfirm 失败: %w", err)
			}
			redirectTarget = strings.TrimSpace(confirmRes.Code)
			if redirectTarget == "" {
				return nil, fmt.Errorf("华为授权确认未返回回调地址: %s", confirmRes.ErrorMessage)
			}
		}
		if redirectTarget == "" {
			return nil, fmt.Errorf("华为 OAuth 未返回重定向地址: %s", loginRes.ErrorMessage)
		}
	}

	// 3. 请求 TGC oauth_redirect 换取标准 {id, alias, token} JSON
	req3, err := http.NewRequestWithContext(ctx, http.MethodGet, redirectTarget, nil)
	if err != nil {
		return nil, err
	}
	req3.Header.Set("User-Agent", huaweiDesktopUA)
	resp3, err := client.Do(req3)
	if err != nil {
		netdns.RecoverOnError(err)
		return nil, err
	}
	raw3, _ := io.ReadAll(io.LimitReader(resp3.Body, 256*1024))
	resp3.Body.Close()
	if resp3.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("TGC oauth_redirect http %d: %s", resp3.StatusCode, trimBody(raw3))
	}
	var payload struct {
		ID    string `json:"id"`
		Alias string `json:"alias"`
		Token string `json:"token"`
	}
	if err := json.Unmarshal(raw3, &payload); err != nil {
		return nil, fmt.Errorf("解析 TGC 凭证 JSON 失败: %w", err)
	}
	if payload.ID == "" || payload.Token == "" {
		return nil, errors.New("TGC 回调返回凭证不完整")
	}
	exp := time.Now().Add(50 * time.Minute)
	if parsedExp, ok := ParseJWTExpiry(payload.Token); ok && parsedExp.After(time.Now().Add(time.Minute)) {
		exp = parsedExp
	}
	return &Credential{
		Channel:   ChannelHuawei,
		PlayerID:  payload.ID,
		Alias:     payload.Alias,
		Token:     payload.Token,
		ExpiresAt: exp,
		AuthRoute: RouteProtocol,
	}, nil
}

func buildHuaweiAjaxEndpoint(basePath, method, cookieVersion string) string {
	cleanMethod := strings.TrimLeft(method, "/")
	if strings.Contains(basePath, "UnifiedIDMPortal") && !strings.HasPrefix(cleanMethod, "login/") {
		cleanMethod = "login/" + cleanMethod
	}
	ep := strings.TrimRight(basePath, "/") + "/ajaxHandler/" + cleanMethod
	sep := "?"
	if strings.Contains(ep, "?") {
		sep = "&"
	}
	ep += sep + "reflushCode=0." + randomProtocolDigits(12)
	if cookieVersion != "" {
		ep += "&cVersion=" + url.QueryEscape(cookieVersion)
	}
	return ep
}

func exportHuaweiCookies(jar *cookiejar.Jar, hctx *huaweiCASContext) []SavedCookie {
	if jar == nil {
		return nil
	}
	urls := []string{
		"https://id1.cloud.huawei.com/",
		"https://oauth-login.cloud.huawei.com/",
		"https://oauth-login1.cloud.huawei.com/",
	}
	if hctx != nil && hctx.oauthOrigin != "" {
		urls = append(urls, hctx.oauthOrigin+"/")
	}
	if hctx != nil && hctx.localHttpsAjaxPath != "" {
		if u, err := url.Parse(hctx.localHttpsAjaxPath); err == nil {
			urls = append(urls, u.Scheme+"://"+u.Host+"/")
		}
	}
	seen := make(map[string]struct{})
	var out []SavedCookie
	for _, rawU := range urls {
		u, err := url.Parse(rawU)
		if err != nil {
			continue
		}
		for _, ck := range jar.Cookies(u) {
			key := u.Host + "|" + ck.Name
			if _, ok := seen[key]; ok {
				continue
			}
			seen[key] = struct{}{}
			out = append(out, SavedCookie{
				URL:      u.Scheme + "://" + u.Host + "/",
				Name:     ck.Name,
				Value:    ck.Value,
				Domain:   ck.Domain,
				Path:     ck.Path,
				Expires:  ck.Expires,
				Secure:   ck.Secure,
				HttpOnly: ck.HttpOnly,
			})
		}
	}
	return out
}

func importSavedCookies(jar *cookiejar.Jar, saved []SavedCookie) {
	if jar == nil || len(saved) == 0 {
		return
	}
	byURL := make(map[string][]*http.Cookie)
	for _, sc := range saved {
		if sc.URL == "" || sc.Name == "" {
			continue
		}
		byURL[sc.URL] = append(byURL[sc.URL], &http.Cookie{
			Name:     sc.Name,
			Value:    sc.Value,
			Domain:   sc.Domain,
			Path:     sc.Path,
			Expires:  sc.Expires,
			Secure:   sc.Secure,
			HttpOnly: sc.HttpOnly,
		})
	}
	for rawU, list := range byURL {
		if u, err := url.Parse(rawU); err == nil {
			jar.SetCookies(u, list)
		}
	}
}

func parseHuaweiExpiry(raw string) int64 {
	raw = strings.TrimSpace(raw)
	if v, err := strconv.ParseInt(raw, 10, 64); err == nil && v > 0 {
		if v > 1e12 {
			return v / 1000
		}
		return v
	}
	return time.Now().Add(180 * time.Second).Unix()
}

func lookupCaseInsensitive(fields map[string]any, names ...string) string {
	for _, want := range names {
		for k, v := range fields {
			if strings.EqualFold(k, want) {
				if s := anyToString(v); s != "" {
					return s
				}
			}
		}
	}
	return ""
}

func anyToString(v any) string {
	switch t := v.(type) {
	case nil:
		return ""
	case string:
		return t
	case float64:
		return strconv.FormatFloat(t, 'f', -1, 64)
	case json.Number:
		return t.String()
	case bool:
		if t {
			return "true"
		}
		return "false"
	default:
		return fmt.Sprint(t)
	}
}

func trimBody(raw []byte) string {
	s := strings.TrimSpace(string(raw))
	if len(s) > 240 {
		return s[:240] + "…"
	}
	return s
}

func randomProtocolHex(nBytes int) string {
	b := make([]byte, nBytes)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func randomProtocolDigits(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	out := make([]byte, n)
	for i, v := range b {
		out[i] = byte('0' + v%10)
	}
	return string(out)
}
