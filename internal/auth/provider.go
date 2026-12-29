// @summary 国际服多渠道认证契约、凭证模型与渠道注册表
package auth

import (
	"context"
	"sort"
	"sync"
	"time"
)

// Channel 表示 TGC 国际服支持的登录渠道标识（与 oauth_signin type 参数一致）。
type Channel string

const (
	ChannelGoogle   Channel = "Google"
	ChannelApple    Channel = "Apple"
	ChannelFacebook Channel = "Facebook"
	ChannelHuawei   Channel = "Huawei"
	ChannelNintendo Channel = "Nintendo"
	ChannelSony     Channel = "Sony"
	ChannelTwitch   Channel = "Twitch"
	ChannelSteam    Channel = "Steam"
)

// Credential 表示单个已脱敏建模的渠道登录三元组及其生命周期。
type Credential struct {
	Channel   Channel   `json:"channel"`
	PlayerID  string    `json:"player_id"`
	Alias     string    `json:"alias"`
	Token     string    `json:"token"`
	ExpiresAt time.Time `json:"expires_at"`
	AuthRoute RouteKind `json:"auth_route,omitempty"`
}

// AcquireOptions 描述单次取票或静默续期参数。
type AcquireOptions struct {
	ProfileDir       string
	Silent           bool
	SilentFailOnly   bool
	SilentTimeoutSec int
	ProxyURL         string
}

// Provider 定义单个渠道或通用 Web OAuth 取票器的统一接口。
type Provider interface {
	Channel() Channel
	Acquire(ctx context.Context, opts AcquireOptions) (*Credential, error)
}

// Registry 维护已注册的渠道取票器。
type Registry struct {
	mu        sync.RWMutex
	providers map[Channel]Provider
}

// NewRegistry 创建空渠道注册表。
func NewRegistry() *Registry {
	return &Registry{providers: make(map[Channel]Provider)}
}

// Register 注册渠道提供者（同名覆盖）。
func (r *Registry) Register(p Provider) {
	if p == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.providers[p.Channel()] = p
}

// Get 按渠道名检索提供者。
func (r *Registry) Get(ch Channel) (Provider, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	p, ok := r.providers[ch]
	return p, ok
}

// Channels 返回已排序的已注册渠道列表。
func (r *Registry) Channels() []Channel {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]Channel, 0, len(r.providers))
	for ch := range r.providers {
		out = append(out, ch)
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}
