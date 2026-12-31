// @summary 验证规范 TgcUUID 建号、云端关联发现、长期会话检测、重复提醒与账号合并
package core

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"sky-launcher/internal/auth"
)

func TestStoreMultiChannelBindingsAndMerge(t *testing.T) {
	st, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatalf("NewStore 失败: %v", err)
	}

	defCfg, err := st.LoadConfig()
	if err != nil || !defCfg.AutoEnter || !defCfg.AutoFailover || defCfg.LaunchStagger() != defaultLaunchStagger {
		t.Fatalf("LoadConfig 默认值异常: %+v err=%v", defCfg, err)
	}
	if got := (Config{LaunchStaggerMs: -1}).LaunchStagger(); got != 0 {
		t.Fatalf("负错峰应关闭错峰返回 0, got=%v", got)
	}
	if got := (Config{LaunchStaggerMs: 50}).LaunchStagger(); got != 100*time.Millisecond {
		t.Fatalf("过小错峰应钳制为 100ms, got=%v", got)
	}
	if got := (Config{LaunchStaggerMs: 9999}).LaunchStagger(); got != 5000*time.Millisecond {
		t.Fatalf("过大错峰应钳制为 5000ms, got=%v", got)
	}

	// 1. OAuth + 云端 TgcProfile 建号：直接采用 TgcUUID 作为规范唯一 ID，并自动发现未授权的云端关联 Google
	profile1 := &auth.TgcProfile{
		TgcUUID: "11111111-2222-3333-4444-555555555555",
		Links: []auth.ExternalLink{
			{Channel: auth.ChannelHuawei, PlayerID: "hw-player-001", Alias: "旅人一号"},
			{Channel: auth.ChannelGoogle, PlayerID: "gg-player-002", Alias: "GoogleMain"},
		},
	}
	acc1, dup1, err := st.UpsertFromOAuth("", &auth.Credential{
		Channel:   auth.ChannelHuawei,
		PlayerID:  "hw-player-001",
		Alias:     "旅人一号",
		Token:     "tok_hw_1",
		ExpiresAt: time.Now().Add(45 * time.Minute),
	}, profile1)
	if err != nil || dup1 != nil || acc1.ID != profile1.TgcUUID || acc1.Label != "旅人一号" || len(acc1.Bindings) != 2 {
		t.Fatalf("UpsertFromOAuth 规范建号异常: acc=%+v dup=%+v err=%v", acc1, dup1, err)
	}
	if !acc1.Bindings[0].Authorized || acc1.Bindings[1].Authorized || acc1.Bindings[1].Channel != auth.ChannelGoogle {
		t.Fatalf("云端关联渠道授权状态异常: %+v", acc1.Bindings)
	}

	// 未授权的云端关联渠道不允许设为首选
	if _, err := st.SetPrimaryChannel(acc1.ID, auth.ChannelGoogle); err == nil {
		t.Fatalf("未授权的云端关联渠道不应允许设为首选")
	}

	// 2. 同一 (Channel, PlayerID) 再次登录应刷新而不重复建号
	acc1Refresh, _, err := st.UpsertFromOAuth("", &auth.Credential{
		Channel:   auth.ChannelHuawei,
		PlayerID:  "hw-player-001",
		Alias:     "旅人一号新",
		Token:     "tok_hw_2",
		ExpiresAt: time.Now().Add(50 * time.Minute),
	}, profile1)
	if err != nil || acc1Refresh.ID != acc1.ID {
		t.Fatalf("重复登录去重失败: acc=%+v err=%v", acc1Refresh, err)
	}

	// 3. 模拟用户单独通过「添加账号」又登录了同一光遇号的 Google -> 应返回 duplicateOf 提醒合并！
	acc2, dup2, err := st.UpsertFromOAuth("", &auth.Credential{
		Channel:   auth.ChannelGoogle,
		PlayerID:  "gg-player-002",
		Alias:     "GoogleMain",
		Token:     "tok_gg_1",
		ExpiresAt: time.Now().Add(40 * time.Minute),
	}, profile1)
	if err != nil || dup2 == nil || dup2.ID != acc1.ID || acc2.ID == acc1.ID {
		t.Fatalf("同 UUID 重复账号检测失败: acc2=%+v dup2=%+v err=%v", acc2, dup2, err)
	}

	// 写入 acc2 的 WebView2 长期 Cookie，验证合并后既升级 Google 为 Authorized=true，也迁移 Cookie 且 SessionSaved=true
	ckDir := filepath.Join(st.ProfileDir(acc2.ID, auth.ChannelGoogle), "EBWebView", "Default", "Network")
	_ = os.MkdirAll(ckDir, 0o755)
	_ = os.WriteFile(filepath.Join(ckDir, "Cookies"), []byte("sqlite-cookie-bytes"), 0o600)

	listed, err := st.ListAccounts()
	if err != nil || len(listed) != 2 || len(listed[0].Duplicates) != 1 || listed[0].Duplicates[0].ID != acc2.ID {
		t.Fatalf("ListAccounts 重复 UUID 标记异常: %+v err=%v", listed, err)
	}

	// 4. 合并 acc2 到 acc1：云端占位 Google 应升级为已授权 + 迁移 DPAPI 凭证与 Cookie
	mergedAcc, err := st.MergeAccounts(acc1.ID, acc2.ID)
	if err != nil || len(mergedAcc.Bindings) != 2 || !mergedAcc.SessionSaved {
		t.Fatalf("MergeAccounts 失败: %+v err=%v", mergedAcc, err)
	}
	if _, err := st.LoadCredential(acc1.ID, auth.ChannelGoogle); err != nil {
		t.Fatalf("合并后 Google 凭证未迁移: %v", err)
	}
	acc1Prim, err := st.SetPrimaryChannel(acc1.ID, auth.ChannelGoogle)
	if err != nil || acc1Prim.Channel != auth.ChannelGoogle {
		t.Fatalf("合并升级后 SetPrimaryChannel 失败: %+v err=%v", acc1Prim, err)
	}
	if _, err := os.Stat(st.AccountDir(acc2.ID)); !os.IsNotExist(err) {
		t.Fatalf("合并后源账号目录应删除")
	}

	// 5. 尝试将不同 UUID 的渠道绑定到 acc1 应被拒绝
	if _, _, err := st.UpsertFromOAuth(acc1.ID, &auth.Credential{
		Channel:   auth.ChannelNintendo,
		PlayerID:  "ns-other-999",
		Token:     "tok_ns",
		ExpiresAt: time.Now().Add(40 * time.Minute),
	}, &auth.TgcProfile{TgcUUID: "99999999-aaaa-bbbb-cccc-dddddddddddd"}); err == nil {
		t.Fatalf("跨不同 UUID 绑定应返回错误")
	}

	// 6. 移除一个绑定并删除账号，确认 accounts/<id>/ 彻底清理
	afterRem, err := st.RemoveBinding(acc1.ID, auth.ChannelHuawei)
	if err != nil || len(afterRem.Bindings) != 1 {
		t.Fatalf("RemoveBinding 失败: %+v err=%v", afterRem, err)
	}
	if err := st.DeleteAccount(acc1.ID); err != nil {
		t.Fatalf("DeleteAccount 失败: %v", err)
	}
	if _, err := os.Stat(st.AccountDir(acc1.ID)); !os.IsNotExist(err) {
		t.Fatalf("删号后 accounts/<id> 应被彻底删除")
	}
}
