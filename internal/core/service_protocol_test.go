// @summary 验证协议会话 Cookie DPAPI 存取及 Service 协议登录编排与幂等落库生命周期
package core

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"sky-launcher/internal/auth"
	"sky-launcher/internal/runtime"
	"sky-launcher/internal/tunnel"
)

type mockProtocolSession struct {
	id      string
	channel auth.Channel
	kind    auth.ProtocolKind

	mu       sync.RWMutex
	state    auth.ProtocolState
	canceled atomic.Bool
}

func (m *mockProtocolSession) ID() string            { return m.id }
func (m *mockProtocolSession) Channel() auth.Channel { return m.channel }
func (m *mockProtocolSession) Kind() auth.ProtocolKind {
	return m.kind
}
func (m *mockProtocolSession) State() auth.ProtocolState {
	m.mu.RLock()
	defer m.mu.RUnlock()
	cp := m.state
	if m.state.Cred != nil {
		c := *m.state.Cred
		cp.Cred = &c
	}
	if len(m.state.Cookies) > 0 {
		cp.Cookies = append([]auth.SavedCookie(nil), m.state.Cookies...)
	}
	return cp
}
func (m *mockProtocolSession) Cancel() {
	m.canceled.Store(true)
	m.mu.Lock()
	m.state.Status = auth.ProtocolStatusCanceled
	m.mu.Unlock()
}
func (m *mockProtocolSession) setConfirmed(cred *auth.Credential, cookies []auth.SavedCookie) {
	m.mu.Lock()
	m.state.Status = auth.ProtocolStatusConfirmed
	m.state.Step = 3
	m.state.Cred = cred
	m.state.Cookies = cookies
	m.mu.Unlock()
}

type mockProtocolProvider struct {
	channel auth.Channel
	kind    auth.ProtocolKind

	mu            sync.Mutex
	seq           int
	sessions      []*mockProtocolSession
	silentRefresh func(ctx context.Context, cookies []auth.SavedCookie, opts auth.AcquireOptions) (*auth.Credential, []auth.SavedCookie, error)
}

func (p *mockProtocolProvider) Channel() auth.Channel   { return p.channel }
func (p *mockProtocolProvider) Kind() auth.ProtocolKind { return p.kind }
func (p *mockProtocolProvider) Start(_ context.Context, _ auth.AcquireOptions) (auth.ProtocolSession, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.seq++
	id := "mock-proto-" + string(rune('0'+p.seq))
	sess := &mockProtocolSession{
		id:      id,
		channel: p.channel,
		kind:    p.kind,
		state: auth.ProtocolState{
			SessionID: id,
			Channel:   p.channel,
			Kind:      p.kind,
			Status:    auth.ProtocolStatusWaiting,
			Step:      1,
			QRDataURL: "data:image/png;base64,iVBORw0KGgo=",
			QRContent: "https://mock.invalid/qr/" + id,
			ExpiresAt: time.Now().Add(3 * time.Minute).Unix(),
		},
	}
	p.sessions = append(p.sessions, sess)
	return sess, nil
}
func (p *mockProtocolProvider) SilentRefresh(ctx context.Context, cookies []auth.SavedCookie, opts auth.AcquireOptions) (*auth.Credential, []auth.SavedCookie, error) {
	if p.silentRefresh != nil {
		return p.silentRefresh(ctx, cookies, opts)
	}
	return nil, nil, nil
}

func TestStoreProtocolCookiesAndSessionSaved(t *testing.T) {
	st, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatalf("NewStore 失败: %v", err)
	}

	// 仅通过协议凭证建号（不创建 WebView2 profile 目录）
	acc, _, err := st.UpsertFromOAuth("", &auth.Credential{
		Channel:   auth.ChannelHuawei,
		PlayerID:  "hw-cookie-001",
		Alias:     "CookieTester",
		Token:     "tok-cookie-1",
		ExpiresAt: time.Now().Add(45 * time.Minute),
		AuthRoute: auth.RouteProtocol,
	}, nil)
	if err != nil {
		t.Fatalf("UpsertFromOAuth 失败: %v", err)
	}

	if st.HasProtocolCookies(acc.ID, auth.ChannelHuawei) {
		t.Fatal("保存前不应存在协议 Cookie")
	}
	listBefore, err := st.ListAccounts()
	if err != nil || len(listBefore) != 1 || listBefore[0].SessionSaved {
		t.Fatalf("保存协议 Cookie 前 SessionSaved 应为 false: list=%+v err=%v", listBefore, err)
	}

	wantCookies := []auth.SavedCookie{
		{
			URL:      "https://id1.cloud.huawei.com/",
			Name:     "CAS_SID",
			Value:    "cas-secret-value-123",
			Domain:   "id1.cloud.huawei.com",
			Path:     "/",
			Expires:  time.Now().Add(24 * time.Hour).Round(time.Second),
			Secure:   true,
			HttpOnly: true,
		},
		{
			URL:    "https://oauth-login.cloud.huawei.com/",
			Name:   "OAUTH_SID",
			Value:  "oauth-secret-456",
			Path:   "/",
			Secure: true,
		},
	}
	if err := st.SaveProtocolCookies(acc.ID, auth.ChannelHuawei, wantCookies); err != nil {
		t.Fatalf("SaveProtocolCookies 失败: %v", err)
	}
	if !st.HasProtocolCookies(acc.ID, auth.ChannelHuawei) {
		t.Fatal("保存后 HasProtocolCookies 应返回 true")
	}

	protoPath := st.ProtocolCookiesPath(acc.ID, auth.ChannelHuawei)
	if filepath.Ext(protoPath) != ".dat" || filepath.Base(protoPath) != "Huawei.proto.dat" {
		t.Fatalf("协议 Cookie 文件命名不符合预期: %s", protoPath)
	}
	if _, err := os.Stat(protoPath); err != nil {
		t.Fatalf("协议 Cookie 文件应已落盘: %v", err)
	}

	gotCookies, err := st.LoadProtocolCookies(acc.ID, auth.ChannelHuawei)
	if err != nil {
		t.Fatalf("LoadProtocolCookies 失败: %v", err)
	}
	if len(gotCookies) != len(wantCookies) {
		t.Fatalf("DPAPI 加解密 Cookie 数量不一致: got=%d want=%d", len(gotCookies), len(wantCookies))
	}
	for i := range wantCookies {
		g, w := gotCookies[i], wantCookies[i]
		if g.URL != w.URL || g.Name != w.Name || g.Value != w.Value ||
			g.Domain != w.Domain || g.Path != w.Path ||
			g.Secure != w.Secure || g.HttpOnly != w.HttpOnly ||
			!g.Expires.Equal(w.Expires) {
			t.Fatalf("DPAPI 加解密 Cookie[%d] 不一致:\ngot:  %+v\nwant: %+v", i, g, w)
		}
	}

	// 无 WebView profile 目录时，仅凭 .proto.dat 即可让 ListAccounts 判定 SessionSaved == true
	if _, err := os.Stat(st.ProfileDir(acc.ID, auth.ChannelHuawei)); !os.IsNotExist(err) {
		t.Fatalf("测试前提不应存在 WebView profile 目录: %v", err)
	}
	listAfter, err := st.ListAccounts()
	if err != nil || len(listAfter) != 1 || !listAfter[0].SessionSaved || !listAfter[0].Bindings[0].SessionSaved {
		t.Fatalf("保存协议 Cookie 后 SessionSaved 应为 true: list=%+v err=%v", listAfter, err)
	}

	// DeleteCredential 应同时清理 .dat 与 .proto.dat
	st.DeleteCredential(acc.ID, auth.ChannelHuawei)
	if st.HasProtocolCookies(acc.ID, auth.ChannelHuawei) {
		t.Fatal("DeleteCredential 后不应保留协议 Cookie")
	}
	if _, err := os.Stat(st.TokenPath(acc.ID, auth.ChannelHuawei)); !os.IsNotExist(err) {
		t.Fatalf("DeleteCredential 后应删除凭证文件: %v", err)
	}
	if _, err := os.Stat(protoPath); !os.IsNotExist(err) {
		t.Fatalf("DeleteCredential 后应删除 .proto.dat: %v", err)
	}
	listDeleted, err := st.ListAccounts()
	if err != nil || len(listDeleted) != 1 || listDeleted[0].SessionSaved {
		t.Fatalf("清理凭证与协议 Cookie 后 SessionSaved 应恢复为 false: list=%+v err=%v", listDeleted, err)
	}
}

func TestServiceProtocolAuthLifecycle(t *testing.T) {
	st, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatalf("NewStore 失败: %v", err)
	}
	// 显式指定空临时目录作为 GameDir，确保 GameValid=false，避免触发任何外网 TGC 档案查询
	if _, err := st.SaveConfig(Config{GameDir: t.TempDir()}); err != nil {
		t.Fatalf("SaveConfig 失败: %v", err)
	}

	webReg := auth.NewRegistry()
	auth.RegisterAllWebOAuth(webReg)
	svc := NewService(st, webReg, tunnel.NewNoopProvider(), runtime.NewManager(st.StubCacheDir()))
	defer svc.CloseRuntimeTools()

	mockProv := &mockProtocolProvider{
		channel: auth.ChannelHuawei,
		kind:    auth.ProtocolQR,
	}
	svc.protoAuth.Register(mockProv)

	// 1. 验证 AuthCapabilities 声明（Huawei 双路线，Steam 仅协议路线）
	caps := svc.AuthCapabilities()
	var hwCap, steamCap *auth.ChannelCapability
	for i := range caps {
		switch caps[i].Channel {
		case auth.ChannelHuawei:
			hwCap = &caps[i]
		case auth.ChannelSteam:
			steamCap = &caps[i]
		}
	}
	if hwCap == nil || hwCap.DefaultRoute != auth.RouteProtocol || len(hwCap.Routes) != 2 {
		t.Fatalf("AuthCapabilities 中的 Huawei 能力声明异常: %+v", hwCap)
	}
	if steamCap == nil || steamCap.DefaultRoute != auth.RouteProtocol || len(steamCap.Routes) != 1 || steamCap.Routes[0].Route != auth.RouteProtocol {
		t.Fatalf("AuthCapabilities 中的 Steam 协议独占能力声明异常: %+v", steamCap)
	}

	// 2. 发起协议登录 (intent="add")
	ctx := context.Background()
	startRes, err := svc.StartProtocolAuth(ctx, ProtocolAuthStartRequest{
		Channel: string(auth.ChannelHuawei),
		Intent:  "add",
	})
	if err != nil {
		t.Fatalf("StartProtocolAuth 失败: %v", err)
	}
	if startRes.SessionID == "" || startRes.Status != auth.ProtocolStatusWaiting || startRes.Intent != "add" || startRes.QRDataURL == "" {
		t.Fatalf("StartProtocolAuth 返回结果异常: %+v", startRes)
	}

	// 3. waiting 阶段轮询：不应提前建号
	waitRes, err := svc.PollProtocolAuth(ctx, startRes.SessionID)
	if err != nil || waitRes.Status != auth.ProtocolStatusWaiting || waitRes.Account != nil {
		t.Fatalf("waiting 阶段 PollProtocolAuth 异常: res=%+v err=%v", waitRes, err)
	}
	if accs, err := svc.ListAccounts(); err != nil || len(accs) != 0 {
		t.Fatalf("waiting 阶段不应提前落盘建号: accs=%+v err=%v", accs, err)
	}

	// 4. 模拟扫码确认并换票成功，首次 Poll 应自动建号、保存协议 Cookie 并返回 Account
	sess1 := mockProv.sessions[0]
	sess1.setConfirmed(&auth.Credential{
		Channel:   auth.ChannelHuawei,
		PlayerID:  "hw-mock-001",
		Alias:     "MockHuaweiUser",
		Token:     "mock-token-001",
		ExpiresAt: time.Now().Add(50 * time.Minute),
	}, []auth.SavedCookie{
		{URL: "https://id1.cloud.huawei.com/", Name: "CAS_SID", Value: "cas-mock-cookie", Path: "/"},
	})

	confRes1, err := svc.PollProtocolAuth(ctx, startRes.SessionID)
	if err != nil {
		t.Fatalf("confirmed 阶段首次 PollProtocolAuth 失败: %v", err)
	}
	if confRes1.Status != auth.ProtocolStatusConfirmed || confRes1.Account == nil {
		t.Fatalf("confirmed 阶段未返回落盘账号: %+v", confRes1)
	}
	if confRes1.Account.Channel != auth.ChannelHuawei || !confRes1.Account.SessionSaved || len(confRes1.Account.Bindings) != 1 || confRes1.Account.Bindings[0].AuthRoute != auth.RouteProtocol {
		t.Fatalf("落盘账号字段异常: %+v", confRes1.Account)
	}
	if !st.HasProtocolCookies(confRes1.Account.ID, auth.ChannelHuawei) {
		t.Fatal("confirmed 落盘后应保存协议会话 Cookie")
	}

	// 5. 再次 Poll 同一 session：幂等返回同账号且不重复建号
	confRes2, err := svc.PollProtocolAuth(ctx, startRes.SessionID)
	if err != nil {
		t.Fatalf("重复 PollProtocolAuth 失败: %v", err)
	}
	if confRes2.Account == nil || confRes2.Account.ID != confRes1.Account.ID {
		t.Fatalf("重复 Poll 应幂等返回相同账号: first=%+v second=%+v", confRes1.Account, confRes2.Account)
	}
	accsAfter, err := svc.ListAccounts()
	if err != nil || len(accsAfter) != 1 {
		t.Fatalf("重复 Poll 后账号总数应仍为 1，实际 %d (err=%v)", len(accsAfter), err)
	}

	// 6. 发起第二个会话并主动取消：应触发 Cancel 并从会话表清理
	startRes2, err := svc.StartProtocolAuth(ctx, ProtocolAuthStartRequest{
		Channel: string(auth.ChannelHuawei),
		Intent:  "add",
	})
	if err != nil {
		t.Fatalf("第二次 StartProtocolAuth 失败: %v", err)
	}
	svc.CancelProtocolAuth(startRes2.SessionID)
	if !mockProv.sessions[1].canceled.Load() {
		t.Fatal("CancelProtocolAuth 未调用底层 session.Cancel()")
	}
	if _, err := svc.PollProtocolAuth(ctx, startRes2.SessionID); err == nil {
		t.Fatal("CancelProtocolAuth 清理后再次 PollProtocolAuth 应返回会话不存在错误")
	}
}

func TestAcquireProtocolOnlyChannelSilentRefresh(t *testing.T) {
	st, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatalf("NewStore 失败: %v", err)
	}
	if _, err := st.SaveConfig(Config{GameDir: t.TempDir()}); err != nil {
		t.Fatalf("SaveConfig 失败: %v", err)
	}

	webReg := auth.NewRegistry()
	auth.RegisterAllWebOAuth(webReg)
	if _, hasSteamWeb := webReg.Get(auth.ChannelSteam); hasSteamWeb {
		t.Fatal("测试前提失败: ChannelSteam 不应注册在 Web OAuth 注册表中")
	}

	svc := NewService(st, webReg, tunnel.NewNoopProvider(), runtime.NewManager(st.StubCacheDir()))
	defer svc.CloseRuntimeTools()

	var refreshCalls atomic.Int32
	var rejectNext atomic.Bool
	mockSteam := &mockProtocolProvider{
		channel: auth.ChannelSteam,
		kind:    auth.ProtocolQR,
		silentRefresh: func(_ context.Context, cookies []auth.SavedCookie, _ auth.AcquireOptions) (*auth.Credential, []auth.SavedCookie, error) {
			refreshCalls.Add(1)
			if rejectNext.Load() {
				return nil, nil, errors.New("mock steam refresh_token expired")
			}
			if len(cookies) == 0 || cookies[0].Value != "rt-valid-1" {
				return nil, nil, errors.New("unexpected steam cookies")
			}
			return &auth.Credential{
				Channel:   auth.ChannelSteam,
				PlayerID:  "76561198012345678",
				Alias:     "SteamSilentUser",
				Token:     "webapi-ticket-refreshed",
				ExpiresAt: time.Now().Add(3 * time.Minute),
				AuthRoute: auth.RouteProtocol,
			}, []auth.SavedCookie{
				{URL: "https://steamcommunity.com/", Name: "steam_refresh_token", Value: "rt-valid-2"},
			}, nil
		},
	}
	svc.protoAuth.Register(mockSteam)

	acc, _, err := st.UpsertFromOAuth("", &auth.Credential{
		Channel:   auth.ChannelSteam,
		PlayerID:  "76561198012345678",
		Alias:     "SteamSilentUser",
		Token:     "webapi-ticket-old",
		ExpiresAt: time.Now().Add(-1 * time.Minute),
		AuthRoute: auth.RouteProtocol,
	}, nil)
	if err != nil {
		t.Fatalf("UpsertFromOAuth 失败: %v", err)
	}

	ctx := context.Background()

	// 1. 缺少协议 Cookie 时调用 silent+failOnly 应返回明确的协议失效提示，而非“渠道未注册”
	if _, err := svc.acquireChannel(ctx, acc.ID, auth.ChannelSteam, true, true, 12); err == nil {
		t.Fatal("缺少协议 Cookie 时 acquireChannel 应报错")
	} else if strings.Contains(err.Error(), "渠道未注册") || !strings.Contains(err.Error(), "协议会话已失效") {
		t.Fatalf("缺少协议 Cookie 时错误信息不符合预期（不应为渠道未注册）: %v", err)
	}
	if refreshCalls.Load() != 0 {
		t.Fatalf("无协议 Cookie 时不应调用 SilentRefresh，实际调用 %d 次", refreshCalls.Load())
	}

	// 2. 保存协议 Cookie 后，acquireChannel(..., silent=true, failOnly=true) 应通过 tryProtocolSilentRefresh 成功续期
	if err := st.SaveProtocolCookies(acc.ID, auth.ChannelSteam, []auth.SavedCookie{
		{URL: "https://steamcommunity.com/", Name: "steam_refresh_token", Value: "rt-valid-1"},
	}); err != nil {
		t.Fatalf("SaveProtocolCookies 失败: %v", err)
	}

	cred, err := svc.acquireChannel(ctx, acc.ID, auth.ChannelSteam, true, true, 12)
	if err != nil {
		t.Fatalf("纯协议渠道静默续期应成功: %v", err)
	}
	if cred == nil || cred.Token != "webapi-ticket-refreshed" || cred.AuthRoute != auth.RouteProtocol {
		t.Fatalf("静默续期返回凭证异常: %+v", cred)
	}
	if refreshCalls.Load() != 1 {
		t.Fatalf("期望调用 SilentRefresh 1 次，实际 %d 次", refreshCalls.Load())
	}
	updatedCookies, err := st.LoadProtocolCookies(acc.ID, auth.ChannelSteam)
	if err != nil || len(updatedCookies) != 1 || updatedCookies[0].Value != "rt-valid-2" {
		t.Fatalf("静默续期后应持久化更新后的协议 Cookie: got=%+v err=%v", updatedCookies, err)
	}

	// 3. 协议 Cookie 存在但 SilentRefresh 判定失效时，failOnly 应返回协议失效提示而非“渠道未注册”
	rejectNext.Store(true)
	if _, err := svc.acquireChannel(ctx, acc.ID, auth.ChannelSteam, true, true, 12); err == nil {
		t.Fatal("SilentRefresh 失败时 acquireChannel 应报错")
	} else if strings.Contains(err.Error(), "渠道未注册") || !strings.Contains(err.Error(), "协议会话已失效") {
		t.Fatalf("SilentRefresh 失败时错误信息不符合预期（不应为渠道未注册）: %v", err)
	}

	// 4. 非静默调用仅协议渠道时，也应提示仅支持协议扫码而非“渠道未注册”
	if _, err := svc.acquireChannel(ctx, acc.ID, auth.ChannelSteam, false, false, 0); err == nil {
		t.Fatal("非静默调用纯协议渠道应返回扫码提示错误")
	} else if strings.Contains(err.Error(), "渠道未注册") || !strings.Contains(err.Error(), "仅支持协议扫码登录") {
		t.Fatalf("非静默调用纯协议渠道错误信息不符合预期: %v", err)
	}
}

type mockCredProtocolSession struct {
	mockProtocolSession
	submitCode func(ctx context.Context, req auth.ProtocolGuardCodeRequest) error
}

func (m *mockCredProtocolSession) SubmitGuardCode(ctx context.Context, req auth.ProtocolGuardCodeRequest) error {
	if m.submitCode != nil {
		return m.submitCode(ctx, req)
	}
	return nil
}

type mockCredProtocolProvider struct {
	mockProtocolProvider
	startCredentials func(ctx context.Context, req auth.ProtocolCredentialsRequest, opts auth.AcquireOptions) (auth.ProtocolSession, error)
}

func (p *mockCredProtocolProvider) StartCredentials(ctx context.Context, req auth.ProtocolCredentialsRequest, opts auth.AcquireOptions) (auth.ProtocolSession, error) {
	return p.startCredentials(ctx, req, opts)
}

func TestServiceProtocolCredentialsAndGuardFlow(t *testing.T) {
	st, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatalf("NewStore 失败: %v", err)
	}
	if _, err := st.SaveConfig(Config{GameDir: t.TempDir()}); err != nil {
		t.Fatalf("SaveConfig 失败: %v", err)
	}

	webReg := auth.NewRegistry()
	auth.RegisterAllWebOAuth(webReg)
	svc := NewService(st, webReg, tunnel.NewNoopProvider(), runtime.NewManager(st.StubCacheDir()))
	defer svc.CloseRuntimeTools()

	qrOnlyProv := &mockProtocolProvider{
		channel: auth.ChannelHuawei,
		kind:    auth.ProtocolQR,
	}
	svc.protoAuth.Register(qrOnlyProv)

	wantCookies := []auth.SavedCookie{
		{
			URL:    "https://steamcommunity.com/",
			Name:   "steam_account_name",
			Value:  "steam_cred_user",
			Path:   "/",
			Secure: true,
		},
		{
			URL:      "https://steamcommunity.com/",
			Name:     "steam_refresh_token",
			Value:    "mock-refresh-jwt-cred-001",
			Path:     "/",
			Secure:   true,
			HttpOnly: true,
		},
	}

	var gotReq auth.ProtocolCredentialsRequest
	var gotCode auth.ProtocolGuardCodeRequest
	credProv := &mockCredProtocolProvider{
		mockProtocolProvider: mockProtocolProvider{
			channel: auth.ChannelSteam,
			kind:    auth.ProtocolQR,
		},
		startCredentials: func(_ context.Context, req auth.ProtocolCredentialsRequest, _ auth.AcquireOptions) (auth.ProtocolSession, error) {
			gotReq = req
			sess := &mockCredProtocolSession{
				mockProtocolSession: mockProtocolSession{
					id:      "stpw-mock-001",
					channel: auth.ChannelSteam,
					kind:    auth.ProtocolCredentials,
					state: auth.ProtocolState{
						SessionID:     "stpw-mock-001",
						Channel:       auth.ChannelSteam,
						Kind:          auth.ProtocolCredentials,
						Status:        auth.ProtocolStatusNeedGuard,
						Step:          2,
						ExpiresAt:     time.Now().Add(5 * time.Minute).Unix(),
						NeedGuardCode: true,
						GuardTypes:    []int{3, 4},
						GuardHint:     "m***@example.com",
					},
				},
			}
			sess.submitCode = func(_ context.Context, codeReq auth.ProtocolGuardCodeRequest) error {
				gotCode = codeReq
				sess.mu.Lock()
				sess.state.Status = auth.ProtocolStatusConfirmed
				sess.state.NeedGuardCode = false
				sess.state.Step = 3
				sess.state.Cred = &auth.Credential{
					Channel:   auth.ChannelSteam,
					PlayerID:  "76561198055555555",
					Alias:     "SteamCredUser",
					Token:     "mock-webapi-ticket-cred",
					ExpiresAt: time.Now().Add(3 * time.Minute),
				}
				sess.state.Cookies = append([]auth.SavedCookie(nil), wantCookies...)
				sess.mu.Unlock()
				return nil
			}
			return sess, nil
		},
	}
	svc.protoAuth.Register(credProv)

	ctx := context.Background()

	// 1. 对仅支持扫码的提供器发起 Mode="credentials" 应返回明确错误
	if _, err := svc.StartProtocolAuth(ctx, ProtocolAuthStartRequest{
		Channel:     string(auth.ChannelHuawei),
		Intent:      "add",
		Mode:        "credentials",
		AccountName: "hw_user",
		Password:    "hw_pass",
	}); err == nil {
		t.Fatal("仅支持扫码的渠道调用 Mode=credentials 应返回错误")
	} else if !strings.Contains(err.Error(), "暂不支持协议账密登录") {
		t.Fatalf("仅扫码渠道错误提示不符合预期: %v", err)
	}

	// 2. 发起 Steam 账密协议登录，应返回 NeedGuard 状态及令牌类型/掩码提示
	startRes, err := svc.StartProtocolAuth(ctx, ProtocolAuthStartRequest{
		Channel:     string(auth.ChannelSteam),
		Intent:      "add",
		Mode:        "credentials",
		AccountName: "steam_cred_user",
		Password:    "SuperSecretPwd!",
	})
	if err != nil {
		t.Fatalf("StartProtocolAuth(credentials) 失败: %v", err)
	}
	if gotReq.AccountName != "steam_cred_user" || gotReq.Password != "SuperSecretPwd!" {
		t.Fatalf("StartCredentials 收到参数异常: %+v", gotReq)
	}
	if startRes.SessionID != "stpw-mock-001" ||
		startRes.Status != auth.ProtocolStatusNeedGuard ||
		startRes.Kind != auth.ProtocolCredentials ||
		!startRes.NeedGuardCode ||
		len(startRes.GuardTypes) != 2 || startRes.GuardTypes[0] != 3 || startRes.GuardTypes[1] != 4 ||
		startRes.GuardHint != "m***@example.com" {
		t.Fatalf("StartProtocolAuth(credentials) 返回状态异常: %+v", startRes)
	}

	// 3. 提交二次验证码 "ABCDE"，状态流转至 Confirmed 并携带有效凭证与 Cookie
	guardRes, err := svc.SubmitProtocolGuardCode(ctx, ProtocolGuardCodeSubmitRequest{
		SessionID: startRes.SessionID,
		Code:      "ABCDE",
	})
	if err != nil {
		t.Fatalf("SubmitProtocolGuardCode 失败: %v", err)
	}
	if gotCode.Code != "ABCDE" {
		t.Fatalf("SubmitGuardCode 收到验证码异常: %+v", gotCode)
	}
	if guardRes.Status != auth.ProtocolStatusConfirmed || guardRes.NeedGuardCode {
		t.Fatalf("提交验证码后状态应流转至 Confirmed: %+v", guardRes)
	}

	// 4. PollProtocolAuth 完成建号落库并持久化 DPAPI 协议 Cookie
	pollRes, err := svc.PollProtocolAuth(ctx, startRes.SessionID)
	if err != nil {
		t.Fatalf("PollProtocolAuth 失败: %v", err)
	}
	if pollRes.Status != auth.ProtocolStatusConfirmed || pollRes.Account == nil {
		t.Fatalf("PollProtocolAuth 未返回已确认落盘账号: %+v", pollRes)
	}
	acc := pollRes.Account
	if acc.Channel != auth.ChannelSteam ||
		acc.Label != "SteamCredUser" ||
		!acc.SessionSaved ||
		len(acc.Bindings) != 1 ||
		acc.Bindings[0].Alias != "SteamCredUser" ||
		acc.Bindings[0].AuthRoute != auth.RouteProtocol {
		t.Fatalf("落盘账号字段异常: %+v", acc)
	}
	if !st.HasProtocolCookies(acc.ID, auth.ChannelSteam) {
		t.Fatal("PollProtocolAuth 落盘后应保存 DPAPI 协议 Cookie")
	}
	gotCookies, err := st.LoadProtocolCookies(acc.ID, auth.ChannelSteam)
	if err != nil {
		t.Fatalf("LoadProtocolCookies 失败: %v", err)
	}
	if len(gotCookies) != len(wantCookies) {
		t.Fatalf("持久化的 DPAPI 协议 Cookie 数量不一致: got=%d want=%d", len(gotCookies), len(wantCookies))
	}
	for i := range wantCookies {
		if gotCookies[i].Name != wantCookies[i].Name || gotCookies[i].Value != wantCookies[i].Value || gotCookies[i].URL != wantCookies[i].URL {
			t.Fatalf("DPAPI Cookie[%d] 内容不一致: got=%+v want=%+v", i, gotCookies[i], wantCookies[i])
		}
	}
	accs, err := svc.ListAccounts()
	if err != nil || len(accs) != 1 || accs[0].ID != acc.ID {
		t.Fatalf("ListAccounts 结果异常: accs=%+v err=%v", accs, err)
	}
}
