// @summary 应用核心生命周期与可选特性有序初始化/回滚编排
package core

import (
	"context"
	"errors"
	"fmt"

	"sky-launcher/internal/auth"
	"sky-launcher/internal/runtime"
	"sky-launcher/internal/tunnel"
)

// Options 描述应用核心启动所需的外部依赖与可选特性列表。
type Options struct {
	Auth     *auth.Registry
	Runtime  runtime.Launcher
	Tunnel   tunnel.Provider
	Features []Feature
}

// App 负责协调各领域服务与可选特性的有序初始化与安全释放。
type App struct {
	opts        Options
	initialized []Feature
}

// New 创建应用编排实例。
func New(opts Options) *App {
	return &App{opts: opts}
}

// Start 按顺序初始化已挂载的可选特性。若某一步失败，会回滚已初始化的特性。
func (a *App) Start(ctx context.Context) error {
	for _, f := range a.opts.Features {
		if f == nil {
			continue
		}
		if err := f.Init(ctx); err != nil {
			_ = a.Close()
			return fmt.Errorf("初始化特性 %s 失败: %w", f.Name(), err)
		}
		a.initialized = append(a.initialized, f)
	}
	return nil
}

// Close 按初始化逆序释放特性，并关闭隧道提供者。
func (a *App) Close() error {
	var errs []error
	for i := len(a.initialized) - 1; i >= 0; i-- {
		if err := a.initialized[i].Close(); err != nil {
			errs = append(errs, fmt.Errorf("关闭特性 %s: %w", a.initialized[i].Name(), err))
		}
	}
	a.initialized = nil
	if a.opts.Tunnel != nil {
		if err := a.opts.Tunnel.Close(); err != nil {
			errs = append(errs, fmt.Errorf("关闭隧道: %w", err))
		}
	}
	return errors.Join(errs...)
}
