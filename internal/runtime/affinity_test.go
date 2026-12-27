// @summary 启动期 P 核亲和性掩码选择与边界条件单元测试
package runtime

import "testing"

func TestPickAffinityMask(t *testing.T) {
	groups := []uintptr{0x03, 0x0C, 0x30, 0xC0}
	threads := []uintptr{0x01, 0x02, 0x04, 0x08, 0x10, 0x20, 0x40, 0x80}
	const (
		perfMask uintptr = 0x00FF
		allMask  uintptr = 0xFFFF
	)

	tests := []struct {
		name     string
		groups   []uintptr
		threads  []uintptr
		perfMask uintptr
		allMask  uintptr
		total    int
		order    int
		want     uintptr
	}{
		// 非法输入边界
		{"perfMask为零", groups, threads, 0, allMask, 2, 0, 0},
		{"allMask为零", groups, threads, perfMask, 0, 2, 0, 0},
		{"groups为空切片", []uintptr{}, threads, perfMask, allMask, 2, 0, 0},
		{"groups为nil", nil, threads, perfMask, allMask, 2, 0, 0},
		{"order为负数", groups, threads, perfMask, allMask, 2, -1, 0},

		// 非混合架构
		{"非混合架构不绑核", groups, threads, allMask, allMask, 2, 0, 0},

		// 独占物理 P 核（2 <= total <= len(groups)）
		{"多开独占物理P核_槽位0", groups, threads, perfMask, allMask, 2, 0, 0x03},
		{"多开独占物理P核_槽位3", groups, threads, perfMask, allMask, 4, 3, 0xC0},
		{"独占物理P核_order模回绕", groups, threads, perfMask, allMask, 3, 5, 0x0C},

		// 独占 P 逻辑线程（len(groups) < total <= len(threads)）
		{"多开独占P逻辑线程_槽位4", groups, threads, perfMask, allMask, 5, 4, 0x10},
		{"多开独占P逻辑线程_模回绕", groups, threads, perfMask, allMask, 8, 9, 0x02},

		// 回退到全部 P 核（perfMask）
		{"单开total为1回退perfMask", groups, threads, perfMask, allMask, 1, 0, perfMask},
		{"total为0回退perfMask", groups, threads, perfMask, allMask, 0, 0, perfMask},
		{"threads为空回退perfMask", groups, nil, perfMask, allMask, 5, 2, perfMask},
		{"超P线程数回退perfMask", groups, threads, perfMask, allMask, 9, 0, perfMask},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := PickAffinityMask(tc.groups, tc.threads, tc.perfMask, tc.allMask, tc.total, tc.order)
			if got != tc.want {
				t.Fatalf("PickAffinityMask() = 0x%X, want 0x%X", got, tc.want)
			}
		})
	}
}

func TestPinStartupPCoresEarlyReturn(t *testing.T) {
	// 验证禁用或 pid=0 时直接安全返回，不触发拓扑探测或系统调用。
	PinStartupPCores(0, 2, 0, true)
	PinStartupPCores(12345, 2, 0, false)
}
