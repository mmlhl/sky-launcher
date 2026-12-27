package auth

import (
	"context"
	"testing"
)

type stubProvider struct{ ch Channel }

func (s stubProvider) Channel() Channel { return s.ch }
func (s stubProvider) Acquire(context.Context, AcquireOptions) (*Credential, error) {
	return &Credential{Channel: s.ch}, nil
}

func TestRegistry(t *testing.T) {
	reg := NewRegistry()
	reg.Register(stubProvider{ch: ChannelHuawei})
	reg.Register(stubProvider{ch: ChannelGoogle})

	if _, ok := reg.Get(ChannelHuawei); !ok {
		t.Fatal("未找到已注册的 Huawei 渠道")
	}
	if _, ok := reg.Get(ChannelApple); ok {
		t.Fatal("未注册的 Apple 渠道不应命中")
	}
	chs := reg.Channels()
	if len(chs) != 2 || chs[0] != ChannelGoogle || chs[1] != ChannelHuawei {
		t.Fatalf("渠道列表不符: %v", chs)
	}
}
