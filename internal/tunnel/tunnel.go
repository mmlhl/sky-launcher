// @summary 可插拔加速隧道契约与默认直连空实现
package tunnel

import "context"

// NetworkProfile 描述隧道为单个游戏或 OAuth 实例分配的出口配置。
type NetworkProfile struct {
	HTTPProxy   string            `json:"http_proxy,omitempty"`
	SOCKS5Proxy string            `json:"socks5_proxy,omitempty"`
	Env         map[string]string `json:"env,omitempty"`
}

// HealthStatus 描述当前隧道运行状态。
type HealthStatus struct {
	Provider string `json:"provider"`
	Ready    bool   `json:"ready"`
	Detail   string `json:"detail,omitempty"`
}

// Provider 定义加速隧道插件接口。
type Provider interface {
	Name() string
	Prepare(ctx context.Context, instanceID string) (NetworkProfile, error)
	Health(ctx context.Context) HealthStatus
	Release(ctx context.Context, instanceID string) error
	Close() error
}

// NoopProvider 为默认空实现（直连，不改动任何代理或路由）。
type NoopProvider struct{}

// NewNoopProvider 创建直连空隧道实现。
func NewNoopProvider() *NoopProvider {
	return &NoopProvider{}
}

func (n *NoopProvider) Name() string { return "noop" }

func (n *NoopProvider) Prepare(context.Context, string) (NetworkProfile, error) {
	return NetworkProfile{}, nil
}

func (n *NoopProvider) Health(context.Context) HealthStatus {
	return HealthStatus{Provider: "noop", Ready: true, Detail: "直连模式"}
}

func (n *NoopProvider) Release(context.Context, string) error { return nil }
func (n *NoopProvider) Close() error                          { return nil }
