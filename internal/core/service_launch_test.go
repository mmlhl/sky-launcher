// @summary 验证当前 SteamID64 匹配识别、多选同号自动去重与防顶号拦截逻辑
package core

import (
	"context"
	"testing"

	"sky-launcher/internal/auth"
	"sky-launcher/internal/platform/win"
	"sky-launcher/internal/runtime"
)

type stubRunningLauncher struct {
	running []runtime.Instance
}

func (s *stubRunningLauncher) Launch(context.Context, runtime.LaunchSpec) (*runtime.Instance, error) {
	return nil, nil
}
func (s *stubRunningLauncher) LaunchBatch(context.Context, []runtime.LaunchSpec) ([]*runtime.Instance, error) {
	return nil, nil
}
func (s *stubRunningLauncher) List() []runtime.Instance {
	return append([]runtime.Instance(nil), s.running...)
}
func (s *stubRunningLauncher) Stop(context.Context, string) error { return nil }
func (s *stubRunningLauncher) Recover(string, map[string]string, bool) []runtime.Instance {
	return nil
}
func (s *stubRunningLauncher) UpdateWindowTitles(bool)                                     {}
func (s *stubRunningLauncher) UpdateInstanceLabel(string, string, bool)                    {}
func (s *stubRunningLauncher) Arrange(string, int, int, bool, int, int) (int, error)       { return 0, nil }
func (s *stubRunningLauncher) ArrangeWhenReady([]string, string, int, int, bool, int, int) {}
func (s *stubRunningLauncher) ArrangeByRectsWhenReady(map[string]win.WindowRect, map[string]int, bool, int, int) {
}
func (s *stubRunningLauncher) CleanupIdleMirrors(string) {}

func TestAccountMatchesSteamID(t *testing.T) {
	acc := Account{
		ID:      "acc-web-steam",
		Label:   "Steam 网页号",
		Channel: auth.ChannelSteam,
		Bindings: []ChannelBinding{
			{Channel: auth.ChannelSteam, PlayerID: "76561198000000001", Authorized: true},
		},
	}
	if !AccountMatchesSteamID(acc, "76561198000000001") {
		t.Fatal("应匹配相同的 SteamID64")
	}
	if AccountMatchesSteamID(acc, "76561198000000002") {
		t.Fatal("不同 SteamID64 不应匹配")
	}
	if AccountMatchesSteamID(acc, "") {
		t.Fatal("空 SteamID64 不应匹配")
	}
}

func TestDedupeLaunchIDsWithCurrentSteamAndUUID(t *testing.T) {
	store, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	accounts := []Account{
		{
			ID:      "acc-steam-same",
			Label:   "网页Steam主号",
			Channel: auth.ChannelSteam,
			TgcUUID: "uuid-steam-1",
			Bindings: []ChannelBinding{
				{Channel: auth.ChannelSteam, PlayerID: "76561198000000001", Authorized: true},
			},
		},
		{
			ID:      "acc-steam-alt",
			Label:   "网页Steam小号",
			Channel: auth.ChannelSteam,
			TgcUUID: "uuid-steam-2",
			Bindings: []ChannelBinding{
				{Channel: auth.ChannelSteam, PlayerID: "76561198000000002", Authorized: true},
			},
		},
		{
			ID:      "acc-google-dup",
			Label:   "Google同号",
			Channel: auth.ChannelGoogle,
			TgcUUID: "uuid-steam-2",
			Bindings: []ChannelBinding{
				{Channel: auth.ChannelGoogle, PlayerID: "g-2", Authorized: true},
			},
		},
	}
	if err := store.writeAccountsLocked(accounts); err != nil {
		t.Fatal(err)
	}

	svc := NewService(store, auth.NewRegistry(), nil, nil)
	steamSt := win.SteamStatus{Running: true, LoggedIn: true, SteamID64: "76561198000000001"}

	// 1. 多选包含 steam-current + 同 SteamID 网页号 + 小号 + 与小号同 UUID 的 Google 号
	kept, skipped, err := svc.dedupeLaunchIDs(
		[]string{CurrentSteamAccountID, "acc-steam-same", "acc-steam-alt", "acc-google-dup"},
		steamSt,
	)
	if err != nil {
		t.Fatalf("多选去重不应报错: %v", err)
	}
	if len(kept) != 2 || kept[0] != CurrentSteamAccountID || kept[1] != "acc-steam-alt" {
		t.Fatalf("保留列表异常: got=%v want=[steam-current acc-steam-alt]", kept)
	}
	if len(skipped) != 2 {
		t.Fatalf("应跳过 2 个重复账号, got=%+v", skipped)
	}
	if skipped[0].ID != "acc-steam-same" || skipped[0].Reason != "same_as_current_steam" {
		t.Fatalf("首个跳过项应为 same_as_current_steam: %+v", skipped[0])
	}
	if skipped[1].ID != "acc-google-dup" || skipped[1].Reason != "same_account" {
		t.Fatalf("第二个跳过项应为 same_account: %+v", skipped[1])
	}

	// 2. 本机 Steam 换号后（变成另一个 SteamID64），原网页主号不再冲突，可与 steam-current 同时启动
	steamSwitched := win.SteamStatus{Running: true, LoggedIn: true, SteamID64: "76561198999999999"}
	kept2, skipped2, err := svc.dedupeLaunchIDs(
		[]string{CurrentSteamAccountID, "acc-steam-same", "acc-steam-alt"},
		steamSwitched,
	)
	if err != nil {
		t.Fatalf("Steam 换号后多选不应报错: %v", err)
	}
	if len(kept2) != 3 || len(skipped2) != 0 {
		t.Fatalf("Steam 换号后 3 个号均不冲突，应全部保留: kept=%v skipped=%+v", kept2, skipped2)
	}
}

func TestDedupeLaunchIDsSkipsAlreadyRunning(t *testing.T) {
	store, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	accounts := []Account{
		{ID: "acc-1", Label: "主号", Channel: auth.ChannelHuawei, TgcUUID: "uuid-1"},
		{ID: "acc-2", Label: "小号", Channel: auth.ChannelGoogle, TgcUUID: "uuid-2"},
	}
	if err := store.writeAccountsLocked(accounts); err != nil {
		t.Fatal(err)
	}
	stubRT := &stubRunningLauncher{
		running: []runtime.Instance{
			{InstanceID: "acc-1", Label: "主号", PID: 12345},
		},
	}
	svc := NewService(store, auth.NewRegistry(), nil, stubRT)

	// 1. 运行中追加启动：跳过已在运行的 acc-1，放行未运行的 acc-2
	kept, skipped, err := svc.dedupeLaunchIDs([]string{"acc-1", "acc-2"}, win.SteamStatus{})
	if err != nil {
		t.Fatalf("运行中追加不应报错: %v", err)
	}
	if len(kept) != 1 || kept[0] != "acc-2" {
		t.Fatalf("应保留未运行的 acc-2, got=%v", kept)
	}
	if len(skipped) != 1 || skipped[0].ID != "acc-1" || skipped[0].Reason != "already_running" {
		t.Fatalf("应标记 acc-1 为 already_running, got=%+v", skipped)
	}

	// 2. 所选账号全部已在运行时返回明确提示错误
	if _, _, err := svc.dedupeLaunchIDs([]string{"acc-1"}, win.SteamStatus{}); err == nil {
		t.Fatal("所选账号全部已在运行时应返回错误")
	}
}
