// @summary 单元测试：验证 DWM 换位动画贝塞尔缓动与矩形插值精度
package win

import (
	"math"
	"testing"
)

func TestDockCubicBezierMonotonicAndBounds(t *testing.T) {
	if got := dockCubicBezier(0, 0.4, 0, 0.2, 1); got != 0 {
		t.Fatalf("t=0 应返回 0, got=%v", got)
	}
	if got := dockCubicBezier(1, 0.4, 0, 0.2, 1); got != 1 {
		t.Fatalf("t=1 应返回 1, got=%v", got)
	}
	prev := 0.0
	for i := 1; i <= 20; i++ {
		u := float64(i) / 20.0
		v := dockCubicBezier(u, 0.4, 0, 0.2, 1)
		if v < prev-1e-6 || v > 1+1e-6 {
			t.Fatalf("曲线在 t=%.2f 不满足单调有界: prev=%v cur=%v", u, prev, v)
		}
		prev = v
	}
	// cubic-bezier(0.4, 0, 0.2, 1) 属标准屏内物体位移曲线（柔和起步、平顺落位），中点应落在 0.70~0.85 之间
	mid := dockCubicBezier(0.5, 0.4, 0, 0.2, 1)
	if mid < 0.70 || mid > 0.85 {
		t.Fatalf("中点缓动值偏离预期: got=%v", mid)
	}
}

func TestDockLerpRect(t *testing.T) {
	a := windowRect{left: 100, top: 40, right: 420, bottom: 220}
	b := windowRect{left: 0, top: 32, right: 960, bottom: 632}

	start := dockLerpRect(a, b, 0)
	if start != a {
		t.Fatalf("k=0 应等于起点: got=%+v want=%+v", start, a)
	}
	end := dockLerpRect(a, b, 1)
	if end != b {
		t.Fatalf("k=1 应等于终点: got=%+v want=%+v", end, b)
	}
	mid := dockLerpRect(a, b, 0.5)
	if math.Abs(float64(mid.left-50)) > 1 || math.Abs(float64(mid.right-690)) > 1 {
		t.Fatalf("k=0.5 插值异常: got=%+v", mid)
	}
}
