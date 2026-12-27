// @summary 窗口布局规划与导出窗口 API 的单元测试
package win

import "testing"

func rectsOverlap(a, b WindowRect) bool {
	return a.X < b.X+b.W && b.X < a.X+a.W && a.Y < b.Y+b.H && b.Y < a.Y+a.H
}

func rectInside(r WindowRect, wa WorkArea) bool {
	return r.X >= wa.X && r.Y >= wa.Y &&
		r.X+r.W <= wa.X+wa.W && r.Y+r.H <= wa.Y+wa.H
}

func TestPlanLayoutTileGrid(t *testing.T) {
	wa := WorkArea{X: 0, Y: 0, W: 3840, H: 2160}
	rects := PlanLayout("tile", 4, wa, 2, 2, false, 1024, 720)
	if len(rects) != 4 {
		t.Fatalf("期望 4 个矩形，实际 %d", len(rects))
	}
	for i, r := range rects {
		if !rectInside(r, wa) {
			t.Fatalf("第 %d 个矩形超出工作区: %+v", i, r)
		}
		if r.W < 1024 || r.H < 720 {
			t.Fatalf("第 %d 个矩形小于下限: %+v", i, r)
		}
		for j := i + 1; j < len(rects); j++ {
			if rectsOverlap(r, rects[j]) {
				t.Fatalf("平铺矩形重叠: %+v 与 %+v", r, rects[j])
			}
		}
	}
}

func TestPlanLayoutSmallWindow(t *testing.T) {
	wa := WorkArea{X: 0, Y: 0, W: 1920, H: 1080}
	rects := PlanLayout("tile", 4, wa, 2, 2, true, 640, 360)
	if len(rects) != 4 {
		t.Fatalf("期望 4 个矩形，实际 %d", len(rects))
	}
	for i, r := range rects {
		if !rectInside(r, wa) {
			t.Fatalf("第 %d 个矩形超出工作区: %+v", i, r)
		}
		if r.W < 640 || r.H < 360 {
			t.Fatalf("第 %d 个矩形小于小窗口下限: %+v", i, r)
		}
		if r.W >= 1024 && r.H >= 720 {
			t.Fatalf("小窗口模式应允许小于引擎下限: %+v", r)
		}
		for j := i + 1; j < len(rects); j++ {
			if rectsOverlap(r, rects[j]) {
				t.Fatalf("小窗口平铺矩形重叠: %+v 与 %+v", r, rects[j])
			}
		}
	}
}

func TestPlanLayoutTileFallbackCascade(t *testing.T) {
	wa := WorkArea{X: 100, Y: 50, W: 1920, H: 1080}
	d := PlanLayoutWithDetail("tile", 4, wa, 2, 2, false, 1024, 720)
	if d.Feasible || d.Mode != "cascade" || len(d.Rects) != 4 {
		t.Fatalf("容量不足时应回退 cascade 并返回 4 个矩形，实际 %+v", d)
	}
	for i, r := range d.Rects {
		if r.W < EngineMinW || r.H < EngineMinH || !rectInside(r, wa) {
			t.Fatalf("第 %d 个矩形尺寸或边界异常: %+v", i, r)
		}
	}
}

func TestPlanLayoutCascadeModes(t *testing.T) {
	wa := WorkArea{X: 0, Y: 0, W: 1920, H: 1080}
	for _, mode := range []string{"cascade", "cascade:cols", "cascade:rows", "cascade:dual", "cascade:fan"} {
		rects := PlanLayout(mode, 5, wa, 0, 0, false, 1024, 720)
		if len(rects) != 5 {
			t.Fatalf("模式 %s 期望 5 个矩形，实际 %d", mode, len(rects))
		}
		for i, r := range rects {
			if !rectInside(r, wa) {
				t.Fatalf("模式 %s 第 %d 个矩形超出工作区: %+v", mode, i, r)
			}
		}
	}
}

func TestPlanLayoutFocusAllCounts(t *testing.T) {
	wa := WorkArea{X: 0, Y: 0, W: 2560, H: 1390}
	for _, n := range []int{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 12} {
		d := PlanLayoutWithDetail("focus", n, wa, 0, 0, true, 320, 180)
		if !d.Feasible || d.Mode != "focus" || len(d.Rects) != n {
			t.Fatalf("N=%d focus 模式规划失败: %+v", n, d)
		}
		for i, r := range d.Rects {
			if !rectInside(r, wa) {
				t.Fatalf("N=%d 第 %d 窗超出工作区: %+v", n, i, r)
			}
			for j := i + 1; j < len(d.Rects); j++ {
				if rectsOverlap(r, d.Rects[j]) {
					t.Fatalf("N=%d 主副模式重叠: %+v 与 %+v", n, r, d.Rects[j])
				}
			}
		}
	}
}

func TestPlanLayoutEmptyAndFullscreen(t *testing.T) {
	wa := WorkArea{X: 0, Y: 0, W: 1920, H: 1080}
	if got := PlanLayout("tile", 0, wa, 2, 2, false, 1024, 720); len(got) != 0 {
		t.Fatalf("窗口数为 0 时应返回空结果，实际 %d", len(got))
	}
	if got := PlanLayout("tile", 2, WorkArea{}, 2, 2, false, 1024, 720); len(got) != 0 {
		t.Fatalf("工作区为空时应返回空结果，实际 %d", len(got))
	}
	if got := PlanLayout("fullscreen", 4, wa, 0, 0, false, 1024, 720); len(got) != 0 {
		t.Fatalf("全屏模式不应生成位置矩形，实际 %d", len(got))
	}
}

func TestPlanLayoutColsRowsPreference(t *testing.T) {
	wa := WorkArea{X: 0, Y: 0, W: 3840, H: 2160}
	rects := PlanLayout("tile", 6, wa, 3, 2, false, 1024, 720)
	if len(rects) != 6 {
		t.Fatalf("期望 6 个矩形，实际 %d", len(rects))
	}
	xs := make(map[int]bool)
	ys := make(map[int]bool)
	for _, r := range rects {
		xs[r.X] = true
		ys[r.Y] = true
	}
	if len(xs) != 3 || len(ys) != 2 {
		t.Fatalf("期望 3 列 2 行，实际 %d 列 %d 行", len(xs), len(ys))
	}
}

func TestMonitorWorkArea(t *testing.T) {
	wa := MonitorWorkArea()
	if wa.W <= 0 || wa.H <= 0 {
		t.Fatalf("工作区尺寸无效: %+v", wa)
	}
}

func TestPlanLayoutNonSmallIgnoresSmallMinAndSmallTileFillsGrid(t *testing.T) {
	wa := WorkArea{X: 0, Y: 0, W: 2560, H: 1390}
	// smallWin=false 时即使传入 320x180 也必须严格按 1024x720 规划，3 窗回退整齐阶梯 cascade 且不出屏。
	d1 := PlanLayoutWithDetail("tile", 3, wa, 0, 0, false, 320, 180)
	if d1.Feasible || d1.Mode != "cascade" || len(d1.Rects) != 3 {
		t.Fatalf("非小窗 3 窗应回退 cascade，实际: %+v", d1)
	}
	for i, r := range d1.Rects {
		if r.W < EngineMinW || r.H < EngineMinH || !rectInside(r, wa) {
			t.Fatalf("非小窗第 %d 窗尺寸或边界异常: %+v", i, r)
		}
	}
	// smallWin=true 时 2 窗应限制高度防止竖长条（1280x800）；3 窗按 2x2 铺满每格 1280x695。
	d2 := PlanLayoutWithDetail("tile", 2, wa, 0, 0, true, 320, 180)
	if !d2.Feasible || len(d2.Rects) != 2 || d2.WindowW != 1280 || d2.WindowH != 800 {
		t.Fatalf("小窗 2 窗应为 1280x800，实际: %+v", d2)
	}
	d3 := PlanLayoutWithDetail("tile", 3, wa, 0, 0, true, 320, 180)
	if !d3.Feasible || d3.Cols != 2 || d3.Rows != 2 || d3.WindowW != 1280 || d3.WindowH != 695 {
		t.Fatalf("小窗 3 窗应为 2x2 每格 1280x695，实际: %+v", d3)
	}
}

func TestWindowAPISafeOnEmptyInput(t *testing.T) {
	if err := ArrangeWindows(nil, "tile", 2, 2, false, 1024, 720); err != nil {
		t.Fatalf("空窗口列表应无错误返回: %v", err)
	}
	if ResizeSmallWindow(0, 0, 0, 320, 180, 120, 68) {
		t.Fatal("空句柄不应报告缩放成功")
	}
	ForceWindowedStyle(0)
	SetWindowZOrder(nil)
}
