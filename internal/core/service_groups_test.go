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
