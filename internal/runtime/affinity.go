// @summary 启动期 P 核 CPU 亲和性绑定与延时解绑调度
package runtime

import (
	"sync"
	"time"

	"sky-launcher/internal/platform/win"
)

// affinityReleaseAfter 启动期绑核的持续时间，留足加载窗口余量后恢复全部核心调度。
const affinityReleaseAfter = 30 * time.Second

var (
	topologyOnce sync.Once
	topology     win.CPUTopology
	topologyOK   bool

	pinWarnOnce sync.Once
)

// cpuTopology 懒加载一次处理器拓扑（进程生命周期内保持不变）。
func cpuTopology() (win.CPUTopology, bool) {
	topologyOnce.Do(func() {
		topology, topologyOK = win.DetectCPUTopology()
	})
	return topology, topologyOK
}

// PickAffinityMask 根据实例总数与槽位序号计算启动期绑核掩码，返回 0 表示不绑定。
//
// 分配策略：
//   - 非混合架构（perfMask == allMask）或参数无效：返回 0
//   - 多开且实例数不超过物理 P 核数：每个实例独占一个物理 P 核
//   - 多开且实例数超过物理 P 核数但不超过 P 逻辑线程数：每个实例独占一个 P 逻辑线程
//   - 单开或超出 P 逻辑线程数：回退为绑定全部 P 核
func PickAffinityMask(groups, threads []uintptr, perfMask, allMask uintptr, total, order int) uintptr {
	if perfMask == 0 || allMask == 0 || len(groups) == 0 || order < 0 || perfMask == allMask {
		return 0
	}
	if total >= 2 && total <= len(groups) {
		return groups[order%len(groups)]
	}
	if total >= 2 && len(threads) > 0 && total <= len(threads) {
		return threads[order%len(threads)]
	}
	return perfMask
}

// PinStartupPCores 在进程启动初期将其绑定到性能核，30 秒后若进程仍存活则恢复全核调度。
func PinStartupPCores(pid uint32, total, order int, enabled bool) {
	if !enabled || pid == 0 {
		return
	}
	topo, ok := cpuTopology()
	if !ok {
		return
	}
	mask := PickAffinityMask(topo.PerformanceGroups, topo.PerformanceThreads, topo.PerformanceMask, topo.AllMask, total, order)
	if mask == 0 {
		return
	}
	if err := win.SetProcessAffinity(pid, mask); err != nil {
		pinWarnOnce.Do(func() {
			win.Logf("启动期绑核失败（pid=%d, %v），本次按系统默认调度", pid, err)
		})
		return
	}
	win.Logf("启动期绑核成功（pid=%d, 槽位=%d/%d, mask=0x%X，%v 后解绑）",
		pid, order, total, mask, affinityReleaseAfter)

	go func(p uint32, all uintptr) {
		time.Sleep(affinityReleaseAfter)
		if win.IsProcessAlive(p) {
			// 解绑阶段若进程已退出或受权限限制则忽略错误。
			_ = win.SetProcessAffinity(p, all)
		}
	}(pid, topo.AllMask)
}
