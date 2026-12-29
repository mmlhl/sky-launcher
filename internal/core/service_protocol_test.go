// @summary 验证协议会话 Cookie DPAPI 存取及 Service 协议登录编排与幂等落库生命周期
package core

import (
	"context"
	"os"
	"path/filepath"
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

func (m *mockProtocolSession) ID() string           { return m.id }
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

	mu       sync.Mutex
	seq      int
	sessions []*mockProtocolSession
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
func (p *mockProtocolProvider) SilentRefresh(_ context.Context, _ []auth.SavedCookie, _ auth.AcquireOptions) (*auth.Credential, []auth.SavedCookie, error) {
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

	// 1. 验证 AuthCapabilities 声明
	caps := svc.AuthCapabilities()
	var hwCap *auth.ChannelCapability
	for i := range caps {
		if caps[i].Channel == auth.ChannelHuawei {
			hwCap = &caps[i]
			break
		}
	}
	if hwCap == nil || hwCap.DefaultRoute != auth.RouteProtocol || len(hwCap.Routes) != 2 {
		t.Fatalf("AuthCapabilities 中的 Huawei 能力声明异常: %+v", hwCap)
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
