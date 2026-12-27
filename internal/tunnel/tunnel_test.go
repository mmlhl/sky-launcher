package tunnel

import (
	"context"
	"testing"
)

func TestNoopProvider(t *testing.T) {
	p := NewNoopProvider()
	ctx := context.Background()

	prof, err := p.Prepare(ctx, "inst-1")
	if err != nil {
		t.Fatalf("Prepare 失败: %v", err)
	}
	if prof.HTTPProxy != "" || prof.SOCKS5Proxy != "" {
		t.Fatalf("Noop 不应返回代理配置: %+v", prof)
	}
	st := p.Health(ctx)
	if !st.Ready || st.Provider != "noop" {
		t.Fatalf("健康状态异常: %+v", st)
	}
	if err := p.Release(ctx, "inst-1"); err != nil {
		t.Fatalf("Release 失败: %v", err)
	}
	if err := p.Close(); err != nil {
		t.Fatalf("Close 失败: %v", err)
	}
}
