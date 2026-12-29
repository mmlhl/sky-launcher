// @summary 定义多渠道双路线（网页/协议）能力声明与协议登录会话抽象
package auth

import (
	"context"
	"sort"
	"sync"
	"time"
)

// RouteKind 描述渠道登录所采用的路线类型。
type RouteKind string

const (
	// RouteWeb 表示通过内置 WebView2 打开官方 OAuth 网页完成登录。
	RouteWeb RouteKind = "web"
	// RouteProtocol 表示通过纯 HTTP 协议直连厂商接口完成登录（无需弹出网页窗口）。
	RouteProtocol RouteKind = "protocol"
)

// ProtocolKind 描述协议登录的具体交互形态（便于后续扩展扫码、短信、账密等）。
type ProtocolKind string

const (
	// ProtocolQR 表示应用内展示二维码、手机扫码确认的纯 HTTP 协议流程。
	ProtocolQR ProtocolKind = "qr"
	// ProtocolCredentials 表示应用内通过官方公钥加密提交账密与二次验证码的纯协议流程。
	ProtocolCredentials ProtocolKind = "credentials"
)

// ProtocolStatus 描述协议登录会话的实时状态。
type ProtocolStatus string

const (
	ProtocolStatusWaiting    ProtocolStatus = "waiting"
	ProtocolStatusScanned    ProtocolStatus = "scanned"
	ProtocolStatusNeedGuard  ProtocolStatus = "need_guard"
	ProtocolStatusExchanging ProtocolStatus = "exchanging"
	ProtocolStatusConfirmed  ProtocolStatus = "confirmed"
	ProtocolStatusExpired    ProtocolStatus = "expired"
	ProtocolStatusFailed     ProtocolStatus = "failed"
	ProtocolStatusCanceled   ProtocolStatus = "canceled"
)

// RouteDescriptor 描述单个渠道支持的一条登录路线，由后端统一声明供前端动态渲染。
type RouteDescriptor struct {
	Route               RouteKind    `json:"route"`
	ProtocolKind        ProtocolKind `json:"protocol_kind,omitempty"`
	SupportsCredentials bool         `json:"supports_credentials,omitempty"`
	Recommended         bool         `json:"recommended,omitempty"`
	Available           bool         `json:"available"`
}

// ChannelCapability 描述单个渠道支持的全部登录路线及默认推荐路线。
type ChannelCapability struct {
	Channel      Channel           `json:"channel"`
	DefaultRoute RouteKind         `json:"default_route"`
	Routes       []RouteDescriptor `json:"routes"`
}

// SavedCookie 保存协议登录完成后可用于后续纯 HTTP 静默续期的会话 Cookie。
type SavedCookie struct {
	URL      string    `json:"url"`
	Name     string    `json:"name"`
	Value    string    `json:"value"`
	Domain   string    `json:"domain,omitempty"`
	Path     string    `json:"path,omitempty"`
	Expires  time.Time `json:"expires,omitempty"`
	Secure   bool      `json:"secure,omitempty"`
	HttpOnly bool      `json:"http_only,omitempty"`
}

// ProtocolState 描述协议登录会话的一次状态快照。
type ProtocolState struct {
	SessionID     string         `json:"session_id"`
	Channel       Channel        `json:"channel"`
	Kind          ProtocolKind   `json:"kind"`
	Status        ProtocolStatus `json:"status"`
	Step          int            `json:"step"`
	QRDataURL     string         `json:"qr_data_url,omitempty"`
	QRContent     string         `json:"qr_content,omitempty"`
	ExpiresAt     int64          `json:"expires_at,omitempty"`
	NeedGuardCode bool           `json:"need_guard_code,omitempty"`
	GuardTypes    []int          `json:"guard_types,omitempty"`
	GuardHint     string         `json:"guard_hint,omitempty"`
	ErrorCode     string         `json:"error_code,omitempty"`
	ErrorMsg      string         `json:"error_msg,omitempty"`
	Cred          *Credential    `json:"-"`
	Cookies       []SavedCookie  `json:"-"`
}

// ProtocolCredentialsRequest 描述纯协议账密登录提交的参数（仅在内存 RSA 加密直传，绝不落盘或写日志）。
type ProtocolCredentialsRequest struct {
	AccountName string `json:"account_name"`
	Password    string `json:"password"`
}

// ProtocolGuardCodeRequest 描述二次验证码提交参数（如 Steam 邮箱码=2、手机令牌码=3）。
type ProtocolGuardCodeRequest struct {
	Code     string `json:"code"`
	CodeType int    `json:"code_type"`
}

// ProtocolSession 代表一个正在进行的协议登录会话（例如一次扫码或账密流程）。
type ProtocolSession interface {
	ID() string
	Channel() Channel
	Kind() ProtocolKind
	State() ProtocolState
	Cancel()
}

// GuardCodeSubmitter 表示进行中的协议会话支持提交邮箱或令牌二次验证码。
type GuardCodeSubmitter interface {
	SubmitGuardCode(ctx context.Context, req ProtocolGuardCodeRequest) error
}

// ProtocolProvider 定义单个渠道的纯 HTTP 协议登录提供器契约。
// 后续任一渠道（如 Steam、Sony 等）实现该接口并注册到 ProtocolRegistry 即可接入协议路线。
type ProtocolProvider interface {
	Channel() Channel
	Kind() ProtocolKind
	Start(ctx context.Context, opts AcquireOptions) (ProtocolSession, error)
	SilentRefresh(ctx context.Context, cookies []SavedCookie, opts AcquireOptions) (*Credential, []SavedCookie, error)
}

// CredentialsProtocolProvider 表示渠道除扫码外，还支持应用内纯协议账密登录。
type CredentialsProtocolProvider interface {
	StartCredentials(ctx context.Context, req ProtocolCredentialsRequest, opts AcquireOptions) (ProtocolSession, error)
}

// ProtocolRegistry 管理已接入协议路线的渠道提供器。
type ProtocolRegistry struct {
	mu        sync.RWMutex
	providers map[Channel]ProtocolProvider
}

// NewProtocolRegistry 创建空的协议登录注册表。
func NewProtocolRegistry() *ProtocolRegistry {
	return &ProtocolRegistry{providers: make(map[Channel]ProtocolProvider)}
}

// Register 注册单个渠道的协议登录提供器。
func (r *ProtocolRegistry) Register(p ProtocolProvider) {
	if r == nil || p == nil {
		return
	}
	r.mu.Lock()
	r.providers[p.Channel()] = p
	r.mu.Unlock()
}

// Get 按渠道名查找协议登录提供器。
func (r *ProtocolRegistry) Get(ch Channel) (ProtocolProvider, bool) {
	if r == nil {
		return nil, false
	}
	r.mu.RLock()
	p, ok := r.providers[ch]
	r.mu.RUnlock()
	return p, ok
}

// Has 判断指定渠道是否已接入协议登录。
func (r *ProtocolRegistry) Has(ch Channel) bool {
	_, ok := r.Get(ch)
	return ok
}

// Capabilities 结合网页 OAuth 注册表与协议注册表，生成所有渠道的统一登录路线能力清单。
func (r *ProtocolRegistry) Capabilities(webReg *Registry) []ChannelCapability {
	seen := make(map[Channel]struct{})
	order := []Channel{
		ChannelSteam,
		ChannelGoogle,
		ChannelApple,
		ChannelFacebook,
		ChannelHuawei,
		ChannelNintendo,
		ChannelSony,
		ChannelTwitch,
	}
	var channels []Channel
	for _, ch := range order {
		hasWeb := webReg != nil && hasWebChannel(webReg, ch)
		hasProto := r.Has(ch)
		if hasWeb || hasProto {
			seen[ch] = struct{}{}
			channels = append(channels, ch)
		}
	}
	// 兼容后续动态注册的新渠道
	extra := make([]Channel, 0)
	if webReg != nil {
		for _, ch := range webReg.Channels() {
			if _, ok := seen[ch]; !ok {
				seen[ch] = struct{}{}
				extra = append(extra, ch)
			}
		}
	}
	if r != nil {
		r.mu.RLock()
		for ch := range r.providers {
			if _, ok := seen[ch]; !ok {
				seen[ch] = struct{}{}
				extra = append(extra, ch)
			}
		}
		r.mu.RUnlock()
	}
	sort.Slice(extra, func(i, j int) bool { return extra[i] < extra[j] })
	channels = append(channels, extra...)

	out := make([]ChannelCapability, 0, len(channels))
	for _, ch := range channels {
		hasWeb := webReg != nil && hasWebChannel(webReg, ch)
		proto, hasProto := r.Get(ch)
		var routes []RouteDescriptor
		defaultRoute := RouteWeb
		if hasProto {
			defaultRoute = RouteProtocol
			_, hasCreds := proto.(CredentialsProtocolProvider)
			routes = append(routes, RouteDescriptor{
				Route:               RouteProtocol,
				ProtocolKind:        proto.Kind(),
				SupportsCredentials: hasCreds,
				Recommended:         true,
				Available:           true,
			})
		}
		if hasWeb {
			routes = append(routes, RouteDescriptor{
				Route:       RouteWeb,
				Recommended: !hasProto,
				Available:   true,
			})
		}
		out = append(out, ChannelCapability{
			Channel:      ch,
			DefaultRoute: defaultRoute,
			Routes:       routes,
		})
	}
	return out
}

func hasWebChannel(reg *Registry, ch Channel) bool {
	if reg == nil {
		return false
	}
	_, ok := reg.Get(ch)
	return ok
}

// RegisterDefaultProtocols 注册当前已实现的协议登录渠道（华为纯 HTTP 扫码、Steam 纯协议扫码）。
func RegisterDefaultProtocols(reg *ProtocolRegistry) {
	if reg == nil {
		return
	}
	reg.Register(NewHuaweiQRProtocolProvider())
	reg.Register(NewSteamQRProtocolProvider())
}
