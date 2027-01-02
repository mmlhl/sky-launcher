// @summary 鼠标守护模式、Alt 触发判定与 10 秒收紧单测
package core

import (
	"testing"
	"time"

	"sky-launcher/internal/runtime"
)

func TestShouldTriggerAltGuard(t *testing.T) {
	cases := []struct {
		name              string
		altDown           bool
		comboOtherDown    bool
		fgIsSky           bool
		fgIsOwnUI         bool
		cursorVisible     bool
		cursorPinnedToSky bool
		want              bool
	}{
		{"未按 Alt 不触发", false, false, true, false, false, true, false},
		{"其他应用正常按 Alt（光标可见、非游戏前台）绝不触发", true, false, false, false, true, false, false},
		{"游戏内按 Alt+Tab 切窗不干扰", true, true, true, false, false, true, false},
		{"前景为光遇按 Alt 触发释鼠守护", true, false, true, false, true, false, true},
		{"前景为容器按 Alt 触发后台释鼠", true, false, false, true, true, false, true},
		{"外部应用但光标仍被游戏隐藏锁定，按 Alt 触发救急释放", true, false, false, false, false, false, true},
		{"外部应用但光标被后台游戏钉死在中心，按 Alt 触发救急释放", true, false, false, false, true, true, true},
	}

	for _, tc := range cases {
		got := shouldTriggerAltGuard(
			tc.altDown, tc.comboOtherDown,
			tc.fgIsSky, tc.fgIsOwnUI,
			tc.cursorVisible, tc.cursorPinnedToSky,
		)
		if got != tc.want {
			t.Errorf("%s: got=%v want=%v", tc.name, got, tc.want)
		}
	}
}

func TestMouseGuardModesAndShortenAfterEnter(t *testing.T) {
	now := time.Now().UnixNano()
	in3Min := now + int64(3*time.Minute)
	past := now - int64(time.Second)

	// 关闭时恒为 false
	if mouseGuardActiveAt(false, true, in3Min, now) {
		t.Fatalf("关闭状态不应激活")
	}
	// 全程守护忽略截止时刻
	if !mouseGuardActiveAt(true, true, 0, now) || !mouseGuardActiveAt(true, true, past, now) {
		t.Fatalf("全程守护应无视截止时刻持续激活")
	}
	// 默认限时守护：未到期激活、到期停止
	if !mouseGuardActiveAt(true, false, in3Min, now) {
		t.Fatalf("3 分钟上限内应处于激活态")
	}
	if mouseGuardActiveAt(true, false, past, now) {
		t.Fatalf("超过截止时刻应自动停止")
	}

	guard := NewRuntimeGuard(nil, nil)

	// 默认 3 分钟上限武装与全部进入后 10 秒提前收紧（只缩不延）
	guard.ArmMouseArbiter(0)
	if !guard.isArbiterActive() {
		t.Fatalf("默认 3 分钟上限应处于激活态")
	}
	initialRem := time.Until(time.Unix(0, guard.arbiterUntil.Load()))
	if initialRem <= 2*time.Minute || initialRem > 3*time.Minute+5*time.Second {
		t.Fatalf("默认上限应约为 3 分钟，实际=%v", initialRem)
	}

	guard.ShortenMouseGuardAfterEnter(10 * time.Second)
	rem := time.Until(time.Unix(0, guard.arbiterUntil.Load()))
	if rem <= 5*time.Second || rem > 11*time.Second {
		t.Fatalf("全部进入后应将剩余时间收紧到约 10 秒，实际=%v", rem)
	}

	// 全程守护（-1）模式下 ShortenMouseGuardAfterEnter 不应写入截止时刻
	guard.ArmMouseArbiter(-1)
	if !guard.mouseGuardOn.Load() || !guard.mouseGuardAlways.Load() || guard.arbiterUntil.Load() != 0 {
		t.Fatalf("全程守护模式武装状态异常: on=%v always=%v until=%d",
			guard.mouseGuardOn.Load(), guard.mouseGuardAlways.Load(), guard.arbiterUntil.Load())
	}
	guard.ShortenMouseGuardAfterEnter(10 * time.Second)
	if guard.arbiterUntil.Load() != 0 || !guard.isArbiterActive() {
		t.Fatalf("全程守护模式不应被收紧截止时刻且应持续激活")
	}

	// 同步关闭应立即停用
	guard.SyncMouseGuardConfig(false, -1)
	if guard.isArbiterActive() {
		t.Fatalf("关闭鼠标守护后应立即停用")
	}
}

func TestMouseGuardAutoShortenWhenAllSettledAndStoreMinPersistence(t *testing.T) {
	st, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatalf("NewStore 失败: %v", err)
	}
	defCfg, err := st.LoadConfig()
	if err != nil || !defCfg.MouseArbiter || defCfg.MouseArbiterMin != 3 {
		t.Fatalf("默认鼠标守护配置应为 enabled=true, min=3, got=%+v err=%v", defCfg, err)
	}

	alwaysSaved, err := st.SaveConfig(Config{
		MouseArbiter:    true,
		MouseArbiterMin: -1,
	})
	if err != nil || !alwaysSaved.MouseArbiter || alwaysSaved.MouseArbiterMin != -1 {
		t.Fatalf("SaveConfig 应保留 -1 全程守护配置, got=%+v err=%v", alwaysSaved, err)
	}

	guard := NewRuntimeGuard(nil, nil)
	guard.ArmMouseArbiter(3)

	// 仍有实例处于 starting 时不应提前收紧
	guard.maybeShortenMouseGuardAfterAllSettled([]runtime.Instance{
		{InstanceID: "a", PID: 1001, Status: "connected"},
		{InstanceID: "b", PID: 1002, Status: "starting"},
	})
	if guard.arbiterShortened.Load() {
		t.Fatalf("仍有实例处于 starting 时不应提前收紧")
	}

	// 全部实例进入结算完成后应自动收紧至 10 秒
	guard.maybeShortenMouseGuardAfterAllSettled([]runtime.Instance{
		{InstanceID: "a", PID: 1001, Status: "connected"},
		{InstanceID: "b", PID: 1002, Status: "hooked"},
	})
	if !guard.arbiterShortened.Load() {
		t.Fatalf("全部实例完成后应触发收紧")
	}
	rem := time.Until(time.Unix(0, guard.arbiterUntil.Load()))
	if rem <= 5*time.Second || rem > 11*time.Second {
		t.Fatalf("全部进入后剩余时间应约为 10 秒，实际=%v", rem)
	}
}
