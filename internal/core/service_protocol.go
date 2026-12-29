// @summary 多渠道登录路线能力查询与纯 HTTP 协议登录会话编排（扫码、确认、落库与取消）
package core

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"sky-launcher/internal/auth"
	"sky-launcher/internal/platform/win"
)

// ProtocolAuthStartRequest 描述前端发起协议登录时的意图参数。
type ProtocolAuthStartRequest struct {
	Channel     string `json:"channel"`
	Intent      string `json:"intent"` // "add" | "bind" | "login"
	AccountID   string `json:"account_id,omitempty"`
	Mode        string `json:"mode,omitempty"` // "" / "qr" | "credentials"
	AccountName string `json:"account_name,omitempty"`
	Password    string `json:"password,omitempty"`
}

// ProtocolGuardCodeSubmitRequest 描述前端提交二次验证码的参数。
type ProtocolGuardCodeSubmitRequest struct {
	SessionID string `json:"session_id"`
	Code      string `json:"code"`
	CodeType  int    `json:"code_type,omitempty"`
}

// ProtocolAuthPollResult 描述协议登录会话的轮询视图（确认后附带落盘账号及重复提示）。
type ProtocolAuthPollResult struct {
	SessionID     string              `json:"session_id"`
	Channel       auth.Channel        `json:"channel"`
	Kind          auth.ProtocolKind   `json:"kind"`
	Intent        string              `json:"intent"`
	AccountID     string              `json:"account_id,omitempty"`
	Status        auth.ProtocolStatus `json:"status"`
	Step          int                 `json:"step"`
	QRDataURL     string              `json:"qr_data_url,omitempty"`
	QRContent     string              `json:"qr_content,omitempty"`
	ExpiresAt     int64               `json:"expires_at,omitempty"`
	NeedGuardCode bool                `json:"need_guard_code,omitempty"`
	GuardTypes    []int               `json:"guard_types,omitempty"`
	GuardHint     string              `json:"guard_hint,omitempty"`
	ErrorCode     string              `json:"error_code,omitempty"`
	ErrorMsg      string              `json:"error_msg,omitempty"`
	Account       *Account            `json:"account,omitempty"`
	DuplicateOf   *DuplicateRef       `json:"duplicate_of,omitempty"`
}

type managedProtocolSession struct {
	session   auth.ProtocolSession
	intent    string
	accountID string
	proxyURL  string
	createdAt time.Time

	finMu       sync.Mutex
	finalized   bool
	account     *Account
	duplicateOf *DuplicateRef
	finalErr    error
}

// AuthCapabilities 返回全部渠道支持的登录路线（网页 / 协议）及默认推荐路线。
func (s *Service) AuthCapabilities() []auth.ChannelCapability {
	return s.protoAuth.Capabilities(s.auth)
}

// StartProtocolAuth 启动指定渠道的纯 HTTP 协议登录会话（如华为应用内扫码）。
func (s *Service) StartProtocolAuth(ctx context.Context, req ProtocolAuthStartRequest) (ProtocolAuthPollResult, error) {
	ch := auth.Channel(strings.TrimSpace(req.Channel))
	prov, ok := s.protoAuth.Get(ch)
	if !ok {
		return ProtocolAuthPollResult{}, fmt.Errorf("渠道 %s 暂未接入协议登录，请使用网页登录", req.Channel)
	}
	intent := strings.TrimSpace(req.Intent)
	if intent == "" {
		intent = "add"
	}
	switch intent {
	case "add":
	case "bind", "login":
		if strings.TrimSpace(req.AccountID) == "" {
			return ProtocolAuthPollResult{}, errors.New("缺少目标账号 ID")
		}
		if _, err := s.findAccount(req.AccountID); err != nil {
			return ProtocolAuthPollResult{}, err
		}
	default:
		return ProtocolAuthPollResult{}, fmt.Errorf("不支持的登录意图: %s", intent)
	}

	s.pruneProtocolSessions()
	proxyKey := "proto-" + string(ch) + "-" + randomHex4()
	proxyURL := s.resolveOAuthProxy(ctx, proxyKey)

	var (
		sess auth.ProtocolSession
		err  error
	)
	if strings.EqualFold(strings.TrimSpace(req.Mode), string(auth.ProtocolCredentials)) {
		credProv, ok := prov.(auth.CredentialsProtocolProvider)
		if !ok {
			return ProtocolAuthPollResult{}, fmt.Errorf("渠道 %s 暂不支持协议账密登录", req.Channel)
		}
		sess, err = credProv.StartCredentials(ctx, auth.ProtocolCredentialsRequest{
			AccountName: req.AccountName,
			Password:    req.Password,
		}, auth.AcquireOptions{ProxyURL: proxyURL})
	} else {
		sess, err = prov.Start(ctx, auth.AcquireOptions{ProxyURL: proxyURL})
	}
	if err != nil {
		return ProtocolAuthPollResult{}, err
	}

	managed := &managedProtocolSession{
		session:   sess,
		intent:    intent,
		accountID: req.AccountID,
		proxyURL:  proxyURL,
		createdAt: time.Now(),
	}
	s.protoMu.Lock()
	if s.protoSessions == nil {
		s.protoSessions = make(map[string]*managedProtocolSession)
	}
	s.protoSessions[sess.ID()] = managed
	s.protoMu.Unlock()

	return protocolStateToResult(managed, sess.State()), nil
}

// PollProtocolAuth 轮询协议登录状态；当手机确认并换票成功后自动完成建号/绑定/保存会话 Cookie。
func (s *Service) PollProtocolAuth(ctx context.Context, sessionID string) (ProtocolAuthPollResult, error) {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return ProtocolAuthPollResult{}, errors.New("缺少 session_id")
	}
	s.protoMu.Lock()
	managed := s.protoSessions[sessionID]
	s.protoMu.Unlock()
	if managed == nil {
		return ProtocolAuthPollResult{}, errors.New("登录会话不存在或已过期，请重新获取二维码")
	}

	st := managed.session.State()
	res := protocolStateToResult(managed, st)
	if st.Status != auth.ProtocolStatusConfirmed {
		return res, nil
	}

	managed.finMu.Lock()
	defer managed.finMu.Unlock()
	if !managed.finalized {
		acc, dup, err := s.finalizeProtocolAuth(ctx, managed, st)
		managed.finalized = true
		managed.account = acc
		managed.duplicateOf = dup
		managed.finalErr = err
	}
	if managed.finalErr != nil {
		res.Status = auth.ProtocolStatusFailed
		res.ErrorCode = "FINALIZE_FAILED"
		res.ErrorMsg = managed.finalErr.Error()
		return res, nil
	}
	res.Account = managed.account
	res.DuplicateOf = managed.duplicateOf
	return res, nil
}

// SubmitProtocolGuardCode 向进行中的协议账密会话提交二次验证码（如 Steam 邮箱码 / 手机令牌码）。
func (s *Service) SubmitProtocolGuardCode(ctx context.Context, req ProtocolGuardCodeSubmitRequest) (ProtocolAuthPollResult, error) {
	sid := strings.TrimSpace(req.SessionID)
	if sid == "" {
		return ProtocolAuthPollResult{}, errors.New("缺少 session_id")
	}
	s.protoMu.Lock()
	managed := s.protoSessions[sid]
	s.protoMu.Unlock()
	if managed == nil || managed.session == nil {
		return ProtocolAuthPollResult{}, errors.New("登录会话不存在或已过期，请重新登录")
	}
	sub, ok := managed.session.(auth.GuardCodeSubmitter)
	if !ok {
		return ProtocolAuthPollResult{}, errors.New("当前会话不支持提交验证码")
	}
	if err := sub.SubmitGuardCode(ctx, auth.ProtocolGuardCodeRequest{
		Code:     req.Code,
		CodeType: req.CodeType,
	}); err != nil {
		return ProtocolAuthPollResult{}, err
	}
	return protocolStateToResult(managed, managed.session.State()), nil
}

// CancelProtocolAuth 主动取消并清理指定协议登录会话。
func (s *Service) CancelProtocolAuth(sessionID string) {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return
	}
	s.protoMu.Lock()
	managed := s.protoSessions[sessionID]
	delete(s.protoSessions, sessionID)
	s.protoMu.Unlock()
	if managed != nil && managed.session != nil {
		managed.session.Cancel()
	}
}

func (s *Service) finalizeProtocolAuth(ctx context.Context, managed *managedProtocolSession, st auth.ProtocolState) (*Account, *DuplicateRef, error) {
	if st.Cred == nil {
		return nil, nil, errors.New("协议登录未返回有效凭证")
	}
	cred := st.Cred
	cred.AuthRoute = auth.RouteProtocol

	var profile *auth.TgcProfile
	targetID := ""
	switch managed.intent {
	case "add":
		profile = s.resolveTgcProfileBestEffort(ctx, cred, managed.proxyURL)
	case "bind":
		targetID = managed.accountID
		if !s.isAccountRunning(targetID) {
			profile = s.resolveTgcProfileBestEffort(ctx, cred, managed.proxyURL)
		}
	case "login":
		targetID = managed.accountID
		if !s.isAccountRunning(targetID) {
			if acc, err := s.findAccount(targetID); err == nil && (acc.TgcUUID == "" || len(acc.Bindings) <= 1) {
				profile = s.resolveTgcProfileBestEffort(ctx, cred, managed.proxyURL)
			}
		}
	}

	acc, dup, err := s.store.UpsertFromOAuth(targetID, cred, profile)
	if err != nil {
		return nil, nil, err
	}
	if len(st.Cookies) > 0 {
		if ckErr := s.store.SaveProtocolCookies(acc.ID, cred.Channel, st.Cookies); ckErr != nil {
			win.Logf("[auth] 保存协议会话 Cookie 失败 (%s/%s): %v", acc.ID, cred.Channel, ckErr)
		}
	}
	if refreshed, fErr := s.findAccount(acc.ID); fErr == nil {
		acc = refreshed
	}
	return &acc, dup, nil
}

func (s *Service) tryProtocolSilentRefresh(ctx context.Context, accountID string, ch auth.Channel, proxyURL string) (*auth.Credential, bool) {
	prov, ok := s.protoAuth.Get(ch)
	if !ok {
		return nil, false
	}
	cookies, err := s.store.LoadProtocolCookies(accountID, ch)
	if err != nil || len(cookies) == 0 {
		return nil, false
	}
	cred, updated, err := prov.SilentRefresh(ctx, cookies, auth.AcquireOptions{ProxyURL: proxyURL})
	if err != nil {
		win.Logf("[auth] 渠道 %s 协议静默续期未命中（将回退其他可用方式）: %v", ch, err)
		return nil, false
	}
	if len(updated) > 0 {
		_ = s.store.SaveProtocolCookies(accountID, ch, updated)
	}
	_, _, _ = s.store.UpsertFromOAuth(accountID, cred, nil)
	return cred, true
}

func (s *Service) pruneProtocolSessions() {
	s.protoMu.Lock()
	defer s.protoMu.Unlock()
	now := time.Now()
	for id, m := range s.protoSessions {
		if now.Sub(m.createdAt) > 10*time.Minute {
			if m.session != nil {
				m.session.Cancel()
			}
			delete(s.protoSessions, id)
		}
	}
}

func protocolStateToResult(managed *managedProtocolSession, st auth.ProtocolState) ProtocolAuthPollResult {
	return ProtocolAuthPollResult{
		SessionID:     st.SessionID,
		Channel:       st.Channel,
		Kind:          st.Kind,
		Intent:        managed.intent,
		AccountID:     managed.accountID,
		Status:        st.Status,
		Step:          st.Step,
		QRDataURL:     st.QRDataURL,
		QRContent:     st.QRContent,
		ExpiresAt:     st.ExpiresAt,
		NeedGuardCode: st.NeedGuardCode,
		GuardTypes:    st.GuardTypes,
		GuardHint:     st.GuardHint,
		ErrorCode:     st.ErrorCode,
		ErrorMsg:      st.ErrorMsg,
	}
}
