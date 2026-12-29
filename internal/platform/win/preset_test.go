// @summary 验证容器预设布局主位优先级、双主位挑选与主区最大面积约束
package win

import "testing"

func TestSolvePresetPrimaryPriority(t *testing.T) {
	keys := []string{"acc-0", "acc-1", "acc-2", "acc-3"}

	for _, preset := range []string{"auto", "top", "right"} {
		// 模拟历史多主位列表（acc-3 为当前主位，acc-0 排在槽位顺序首位）
		res, err := SolvePreset(preset, keys, 1894, 1080, DockChrome, []string{"acc-3", "acc-0", "acc-1"}, DefaultTarget)
		if err != nil {
			t.Fatalf("SolvePreset(%s) 失败: %v", preset, err)
		}
		var mainItem PresetItem
		var maxAuxArea float64
		for _, it := range res.Items {
			area := it.W * it.H
			if it.Zone == "center" {
				mainItem = it
			} else if area > maxAuxArea {
				maxAuxArea = area
			}
		}
		if mainItem.Key != "acc-3" {
			t.Fatalf("preset=%s 应按 primaryKeys[0] 将 acc-3 放入主区，实际 main=%q", preset, mainItem.Key)
		}
		if mainItem.W*mainItem.H <= maxAuxArea {
			t.Fatalf("preset=%s 主区面积 %.0f 应严格大于副窗最大面积 %.0f", preset, mainItem.W*mainItem.H, maxAuxArea)
		}
	}
}

func TestSolvePresetDualPrimaryOrder(t *testing.T) {
	keys := []string{"acc-0", "acc-1", "acc-2", "acc-3"}
	res, err := SolvePreset("dual", keys, 1894, 1080, DockChrome, []string{"acc-3", "acc-2", "acc-0"}, DefaultTarget)
	if err != nil {
		t.Fatalf("SolvePreset(dual) 失败: %v", err)
	}
	var centers []string
	for _, it := range res.Items {
		if it.Zone == "center" {
			centers = append(centers, it.Key)
		}
	}
	if len(centers) != 2 {
		t.Fatalf("dual 模式应有 2 个主区槽位, got=%v", centers)
	}
	// Items 按 keys 顺序输出，确认命中的两个主区正是 acc-2 与 acc-3
	hit := map[string]bool{centers[0]: true, centers[1]: true}
	if !hit["acc-3"] || !hit["acc-2"] {
		t.Fatalf("dual 模式应优先取 primaryKeys 前两位 (acc-3, acc-2), got=%v", centers)
	}
}
