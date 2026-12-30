// @summary 验证运行配置夹紧、监控墙几何持久化与启动组/多容器状态中心行为
package core

import (
	"context"
	"strings"
	"testing"

	"sky-launcher/internal/auth"
	"sky-launcher/internal/platform/win"
	"sky-launcher/internal/runtime"
	"sky-launcher/internal/tunnel"
)

func TestStoreConfigRuntimeToolsAndWallGeometry(t *testing.T) {
	st, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatalf("NewStore 失败: %v", err)
	}

	defCfg, err := st.LoadConfig()
	if err != nil {
		t.Fatalf("LoadConfig 失败: %v", err)
	}
	if defCfg.MouseArbiterMin != 3 || defCfg.IdleCPUCap != 0 || defCfg.IdleTrimSec != 0 {
		t.Fatalf("默认运行工具配置异常: %+v", defCfg)
	}

	if err := st.SaveWallGeometry(120, 80, 960, 640); err != nil {
		t.Fatalf("SaveWallGeometry 失败: %v", err)
	}

	// 验证范围夹紧与 SaveConfig 省略 WallX/Y/W/H 时的持久化保留
	saved, err := st.SaveConfig(Config{
		MouseArbiter:    true,
		MouseArbiterMin: 120,
		IdlePowerSave:   true,
		IdleCPUCap:      5,
		IdleTrimSec:     900,
	})
	if err != nil {
		t.Fatalf("SaveConfig 失败: %v", err)
	}
	if saved.MouseArbiterMin != 60 || saved.IdleCPUCap != 15 || saved.IdleTrimSec != 600 {
		t.Fatalf("运行工具配置夹紧异常: %+v", saved)
	}
	if saved.WallX != 120 || saved.WallY != 80 || saved.WallW != 960 || saved.WallH != 640 {
		t.Fatalf("SaveConfig 未保留监控墙几何: %+v", saved)
	}
}

func TestDockStateHubAndServiceGroups(t *testing.T) {
	st, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatalf("NewStore 失败: %v", err)
	}
	reg := auth.NewRegistry()
	tun := tunnel.NewNoopProvider()
	rt := runtime.NewManager(st.StubCacheDir())
	svc := NewService(st, reg, tun, rt)
	defer svc.CloseRuntimeTools()

	saved, err := svc.SaveGroup(LaunchGroup{
		Name: "多容器测试组",
		Mode: GroupModeDock,
		Docks: []DockContainer{
			{
				ID:         "dock-a",
				Name:       "主屏容器",
				Monitor:    DockMonitorPrimary,
				Preset:     DockPresetDual,
				AccountIDs: []string{"acc-1", "acc-2", "acc-3"},
			},
			{
				ID:         "dock-b",
				Name:       "副容器",
				Monitor:    DockMonitorPrimary,
				Preset:     DockPresetGrid,
				AccountIDs: []string{"acc-4"},
			},
		},
	})
	if err != nil {
		t.Fatalf("SaveGroup 失败: %v", err)
	}

	svc.DockHub().RegisterFromGroup(saved, nil, []win.MonitorInfo{
		{Index: 0, Primary: true, WorkArea: win.WorkArea{X: 0, Y: 0, W: 1920, H: 1040}},
	})

	stA, err := svc.DockHub().GetDockRuntimeState("dock-a")
	if err != nil || !stA.Active || !stA.IsOrigin || len(stA.Slots) != 3 {
		t.Fatalf("GetDockRuntimeState 异常: %+v err=%v", stA, err)
	}
	if len(stA.OtherDocks) != 1 || stA.OtherDocks[0].DockID != "dock-b" || stA.OtherDocks[0].Count != 1 {
		t.Fatalf("OtherDocks 发现异常: %+v", stA.OtherDocks)
	}

	autoSwap := true
	primaryKeys := []string{"acc-1"}
	updatedStA, err := svc.DockHub().SaveDockRuntimeConfig(DockSaveOptions{
		DockID:        "dock-a",
		GroupID:       saved.ID,
		Preset:        DockPresetGrid,
		AutoSwapFocus: &autoSwap,
		PrimaryKeys:   &primaryKeys,
	})
	if err != nil || updatedStA.Preset != DockPresetGrid || !updatedStA.AutoSwapFocus || len(updatedStA.PrimaryKeys) != 1 {
		t.Fatalf("SaveDockRuntimeConfig 异常: %+v err=%v", updatedStA, err)
	}
	if grpLoaded, gErr := svc.store.GetGroup(saved.ID); gErr != nil || !grpLoaded.Docks[0].AutoSwapFocus || len(grpLoaded.Docks[0].PrimaryKeys) != 1 {
		t.Fatalf("SaveDockRuntimeConfig 未持久化到启动组: %+v err=%v", grpLoaded, gErr)
	}

	detached, err := svc.DockHub().DetachDockSlot("dock-a", "acc-3", 0, 0, 0, 0)
	if err != nil || !strings.HasPrefix(detached.DockID, "dock-detach-") || detached.IsOrigin || detached.OriginName != "主屏容器" || len(detached.AccountIDs) != 1 || detached.AccountIDs[0] != "acc-3" {
		t.Fatalf("DetachDockSlot 异常: %+v err=%v", detached, err)
	}
	stAAfterDetach, err := svc.DockHub().GetDockRuntimeState("dock-a")
	if err != nil || len(stAAfterDetach.AccountIDs) != 2 || len(stAAfterDetach.OtherDocks) != 2 {
		t.Fatalf("分离后源容器状态异常: %+v err=%v", stAAfterDetach, err)
	}

	// 将分窗容器合回 dock-a 主区，并验证 MergeHint 与 PrimaryKeys 同步更新
	mergedBack, err := svc.DockHub().MergeDockInto(detached.DockID, "dock-a", "center")
	if err != nil || mergedBack.MergeHint != "center" || len(mergedBack.AccountIDs) != 3 || len(mergedBack.PrimaryKeys) == 0 || mergedBack.PrimaryKeys[0] != "acc-3" {
		t.Fatalf("MergeDockInto(detached -> dock-a center) 异常: %+v err=%v", mergedBack, err)
	}

	// 关闭单个游戏槽位（非最后一个）
	afterCloseGame, err := svc.DockHub().CloseDockGame(context.Background(), "dock-a", "acc-3", 0)
	if err != nil || !afterCloseGame.Active || len(afterCloseGame.AccountIDs) != 2 {
		t.Fatalf("CloseDockGame 异常: %+v err=%v", afterCloseGame, err)
	}

	// 从仅剩 1 个账号的 dock-b 分离后，源 dock-b 应自动清除
	detachedB, err := svc.DockHub().DetachDockSlot("dock-b", "acc-4", 120, 140, 800, 500)
	if err != nil || detachedB.WorkArea.W != 800 || detachedB.WorkArea.H != 500 {
		t.Fatalf("DetachDockSlot(dock-b) 异常: %+v err=%v", detachedB, err)
	}
	if stB, err := svc.DockHub().GetDockRuntimeState("dock-b"); err != nil || stB.Active {
		t.Fatalf("空源容器 dock-b 应已从活动表清除，当前: %+v err=%v", stB, err)
	}

	// 关闭最后 1 个游戏槽位时，detachedB 应自动关闭
	afterCloseLast, err := svc.DockHub().CloseDockGame(context.Background(), detachedB.DockID, "acc-4", 0)
	if err != nil || afterCloseLast.Active || len(afterCloseLast.AccountIDs) != 0 {
		t.Fatalf("CloseDockGame 最后一个槽位后应关闭容器: %+v err=%v", afterCloseLast, err)
	}

	if err := svc.DockHub().CloseDockRuntime(context.Background(), "dock-a", true); err != nil {
		t.Fatalf("CloseDockRuntime 失败: %v", err)
	}
}

func TestDockSaveCustomLayoutRectAndDetachRestore(t *testing.T) {
	st, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatalf("NewStore 失败: %v", err)
	}
	reg := auth.NewRegistry()
	tun := tunnel.NewNoopProvider()
	rt := runtime.NewManager(st.StubCacheDir())
	svc := NewService(st, reg, tun, rt)
	defer svc.CloseRuntimeTools()

	mons := []win.MonitorInfo{
		{Index: 0, Primary: true, WorkArea: win.WorkArea{X: 0, Y: 0, W: 1920, H: 1040}},
	}
	saved, err := svc.SaveGroup(LaunchGroup{
		Name: "自定义容器持久化测试",
		Mode: GroupModeDock,
		Docks: []DockContainer{
			{
				ID:         "dock-main",
				Name:       "主容器",
				Monitor:    DockMonitorPrimary,
				Preset:     DockPresetAuto,
				AccountIDs: []string{"acc-1", "acc-2", "acc-3"},
			},
		},
	})
	if err != nil {
		t.Fatalf("SaveGroup 失败: %v", err)
	}

	// 1. 首次启动后，调整位置与自定义布局并保存，验证重新注册后位置、preset=custom 与 layout_json 原样还原
	svc.DockHub().RegisterFromGroup(saved, nil, mons)
	customLayout := `{"version":2,"preset":"custom","base_preset":"auto","top":220,"right":320,"zones":{"center":["acc-2"],"top":["acc-1"],"right":["acc-3"]}}`
	pri := []string{"acc-2"}
	if _, err := svc.DockHub().SaveDockRuntimeConfig(DockSaveOptions{
		DockID:      "dock-main",
		GroupID:     saved.ID,
		Preset:      DockPresetCustom,
		LayoutJSON:  &customLayout,
		PrimaryKeys: &pri,
		HasRect:     true,
		X:           180,
		Y:           90,
		W:           1360,
		H:           820,
	}); err != nil {
		t.Fatalf("SaveDockRuntimeConfig 失败: %v", err)
	}

	reloaded, err := svc.store.GetGroup(saved.ID)
	if err != nil {
		t.Fatalf("GetGroup 失败: %v", err)
	}
	if len(reloaded.Docks) != 1 {
		t.Fatalf("保存后容器数量异常: %d", len(reloaded.Docks))
	}
	d0 := reloaded.Docks[0]
	if d0.Preset != DockPresetCustom || d0.Monitor != DockMonitorCustom || d0.X != 180 || d0.Y != 90 || d0.W != 1360 || d0.H != 820 || d0.LayoutJSON != customLayout {
		t.Fatalf("容器自定义位置/布局未持久化: %+v", d0)
	}

	// 模拟下次重启：从磁盘重新注册，验证恢复的位置与自定义布局
	svc.DockHub().CloseAll()
	svc.DockHub().RegisterFromGroup(reloaded, nil, mons)
	nextSt, err := svc.DockHub().GetDockRuntimeState("dock-main")
	if err != nil {
		t.Fatalf("重启后 GetDockRuntimeState 失败: %v", err)
	}
	if nextSt.Preset != DockPresetCustom || nextSt.LayoutJSON != customLayout ||
		nextSt.WorkArea.X != 180 || nextSt.WorkArea.Y != 90 || nextSt.WorkArea.W != 1360 || nextSt.WorkArea.H != 820 {
		t.Fatalf("重启后未能按保存的位置与自定义布局恢复: %+v", nextSt)
	}

	// 2. 拆出分窗后：分窗仅同步草稿（Persist=false）并标脏整组；点主容器「保存」后统一落盘所有容器且全部转为自定义
	detached, err := svc.DockHub().DetachDockSlot("dock-main", "acc-3", 900, 120, 820, 560)
	if err != nil {
		t.Fatalf("DetachDockSlot 失败: %v", err)
	}
	if detached.GroupID != saved.ID || detached.IsOrigin {
		t.Fatalf("分窗 GroupID/IsOrigin 异常: %+v", detached)
	}
	detLayout := `{"version":2,"preset":"custom","base_preset":"grid","zones":{"center":["acc-3"],"top":[],"right":[]}}`
	draftOnly := false
	if _, err := svc.DockHub().SaveDockRuntimeConfig(DockSaveOptions{
		DockID:     detached.DockID,
		Preset:     DockPresetCustom,
		LayoutJSON: &detLayout,
		Persist:    &draftOnly,
		HasRect:    true,
		X:          920,
		Y:          140,
		W:          840,
		H:          580,
	}); err != nil {
		t.Fatalf("分窗草稿同步失败: %v", err)
	}
	// 草稿同步不落盘，主容器应收到 GroupDirty=true 提示可统一保存
	beforeMainSave, err := svc.store.GetGroup(saved.ID)
	if err != nil || len(beforeMainSave.Docks) != 1 {
		t.Fatalf("分窗草稿不应提前改写磁盘: docks=%+v err=%v", beforeMainSave.Docks, err)
	}
	mainSt, err := svc.DockHub().GetDockRuntimeState("dock-main")
	if err != nil || !mainSt.IsOrigin || !mainSt.GroupDirty {
		t.Fatalf("主容器应保持 IsOrigin=true 且收到 GroupDirty=true: %+v err=%v", mainSt, err)
	}

	// 按主容器保存：一次性保存全部窗口（主容器 + 分窗）且在启动组内全部切换为 custom
	mainLayoutAfterDetach := `{"version":2,"preset":"custom","base_preset":"auto","top":210,"right":0,"zones":{"center":["acc-2"],"top":["acc-1"],"right":[]}}`
	if _, err := svc.DockHub().SaveDockRuntimeConfig(DockSaveOptions{
		DockID:     "dock-main",
		Preset:     DockPresetCustom,
		LayoutJSON: &mainLayoutAfterDetach,
		HasRect:    true,
		X:          120,
		Y:          80,
		W:          1200,
		H:          760,
	}); err != nil {
		t.Fatalf("主容器统一保存失败: %v", err)
	}
	afterDetachGrp, err := svc.store.GetGroup(saved.ID)
	if err != nil || len(afterDetachGrp.Docks) != 2 {
		t.Fatalf("主容器保存后启动组应包含 2 个容器: docks=%+v err=%v", afterDetachGrp.Docks, err)
	}
	if afterDetachGrp.Docks[0].ID != "dock-main" || afterDetachGrp.Docks[0].Preset != DockPresetCustom ||
		afterDetachGrp.Docks[1].ID != detached.DockID || afterDetachGrp.Docks[1].Preset != DockPresetCustom ||
		afterDetachGrp.Docks[1].X != 920 || afterDetachGrp.Docks[1].W != 840 || afterDetachGrp.Docks[1].LayoutJSON != detLayout {
		t.Fatalf("整组保存后容器预设或位置/布局未全部生效: %+v", afterDetachGrp.Docks)
	}

	// 验证下次启动时只有主容器 IsOrigin=true，分窗 IsOrigin=false
	svc.DockHub().CloseAll()
	svc.DockHub().RegisterFromGroup(afterDetachGrp, nil, mons)
	rMain, _ := svc.DockHub().GetDockRuntimeState("dock-main")
	rSub, _ := svc.DockHub().GetDockRuntimeState(detached.DockID)
	if !rMain.IsOrigin || rSub.IsOrigin {
		t.Fatalf("重启后应仅主容器为 IsOrigin=true: main=%v sub=%v", rMain.IsOrigin, rSub.IsOrigin)
	}

	// 3. 将分窗合回主容器并按主容器保存，验证合并后旧分窗被清理且账号合并持久化
	if _, err := svc.DockHub().MergeDockInto(detached.DockID, "dock-main", "right"); err != nil {
		t.Fatalf("MergeDockInto 失败: %v", err)
	}
	if _, err := svc.DockHub().SaveDockRuntimeConfig(DockSaveOptions{
		DockID:     "dock-main",
		Preset:     DockPresetCustom,
		LayoutJSON: &customLayout,
		HasRect:    true,
		X:          200,
		Y:          100,
		W:          1400,
		H:          860,
	}); err != nil {
		t.Fatalf("合并后保存失败: %v", err)
	}
	afterMergeGrp, err := svc.store.GetGroup(saved.ID)
	if err != nil || len(afterMergeGrp.Docks) != 1 || len(afterMergeGrp.Docks[0].AccountIDs) != 3 {
		t.Fatalf("合并保存后应收敛为 1 个包含 3 账号的容器: docks=%+v err=%v", afterMergeGrp.Docks, err)
	}
}
