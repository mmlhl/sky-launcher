// @summary 多显示器物理工作区枚举、离屏矩形回正夹紧与可见窗口 Z 序映射
package win

import (
	"runtime"
	"sort"
	"sync"
	"syscall"
	"unsafe"
)

var monProcEnumDisplayMonitors = user32.NewProc("EnumDisplayMonitors")

const monFlagPrimary = 1

// MonitorInfo 描述单个显示器的物理像素工作区与完整屏幕边界。
type MonitorInfo struct {
	Index    int      `json:"index"`
	Primary  bool     `json:"primary"`
	WorkArea WorkArea `json:"work_area"`
	Bounds   WorkArea `json:"bounds"`
}

var monEnumState struct {
	sync.Mutex
	list []MonitorInfo
}

var monEnumCallback = syscall.NewCallback(func(hmon, hdc, lprc, dwData uintptr) uintptr {
	var mi monitorInfo
	mi.cbSize = uint32(unsafe.Sizeof(mi))
	if ret, _, _ := procGetMonitorInfoW.Call(hmon, uintptr(unsafe.Pointer(&mi))); ret != 0 {
		bounds := WorkArea{
			X: int(mi.rcMonitor.Left),
			Y: int(mi.rcMonitor.Top),
			W: int(mi.rcMonitor.Right - mi.rcMonitor.Left),
			H: int(mi.rcMonitor.Bottom - mi.rcMonitor.Top),
		}
		work := WorkArea{
			X: int(mi.rcWork.Left),
			Y: int(mi.rcWork.Top),
			W: int(mi.rcWork.Right - mi.rcWork.Left),
			H: int(mi.rcWork.Bottom - mi.rcWork.Top),
		}
		if work.W <= 0 || work.H <= 0 {
			work = bounds
		}
		if bounds.W > 0 && bounds.H > 0 {
			monEnumState.list = append(monEnumState.list, MonitorInfo{
				Primary:  mi.dwFlags&monFlagPrimary != 0,
				WorkArea: work,
				Bounds:   bounds,
			})
		}
	}
	return 1
})

// ListMonitors 在物理像素坐标系下枚举所有已连接显示器：
// 主显示器固定在索引 0，其余显示器按 Bounds.X 从左到右升序排列。
func ListMonitors() []MonitorInfo {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	px := enterPhysicalPixels()
	defer px.restore()

	monEnumState.Lock()
	monEnumState.list = nil
	_, _, _ = monProcEnumDisplayMonitors.Call(0, 0, monEnumCallback, 0)
	out := append([]MonitorInfo(nil), monEnumState.list...)
	monEnumState.list = nil
	monEnumState.Unlock()

	if len(out) == 0 {
		wa := currentMonitorWorkArea()
		return []MonitorInfo{{Index: 0, Primary: true, WorkArea: wa, Bounds: wa}}
	}

	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Primary != out[j].Primary {
			return out[i].Primary
		}
		if out[i].Bounds.X != out[j].Bounds.X {
			return out[i].Bounds.X < out[j].Bounds.X
		}
		return out[i].Bounds.Y < out[j].Bounds.Y
	})
	for i := range out {
		out[i].Index = i
	}
	return out
}

// monIntersectArea 计算矩形 r 与工作区 wa 的交集面积（不相交返回 0）。
func monIntersectArea(r WindowRect, wa WorkArea) int64 {
	if r.W <= 0 || r.H <= 0 || wa.W <= 0 || wa.H <= 0 {
		return 0
	}
	x0 := max(r.X, wa.X)
	y0 := max(r.Y, wa.Y)
	x1 := min(r.X+r.W, wa.X+wa.W)
	y1 := min(r.Y+r.H, wa.Y+wa.H)
	if x1 <= x0 || y1 <= y0 {
		return 0
	}
	return int64(x1-x0) * int64(y1-y0)
}

// monDistSqToWorkArea 计算矩形中心点到工作区 wa 的最小平方距离。
func monDistSqToWorkArea(r WindowRect, wa WorkArea) int64 {
	cx := int64(r.X) + int64(r.W)/2
	cy := int64(r.Y) + int64(r.H)/2
	var dx, dy int64
	if cx < int64(wa.X) {
		dx = int64(wa.X) - cx
	} else if cx > int64(wa.X+wa.W) {
		dx = cx - int64(wa.X+wa.W)
	}
	if cy < int64(wa.Y) {
		dy = int64(wa.Y) - cy
	} else if cy > int64(wa.Y+wa.H) {
		dy = cy - int64(wa.Y+wa.H)
	}
	return dx*dx + dy*dy
}

// monPickMonitorWorkArea 返回第 i 个显示器的可用工作区（退化时回退至 Bounds）。
func monPickMonitorWorkArea(m MonitorInfo) WorkArea {
	if m.WorkArea.W > 0 && m.WorkArea.H > 0 {
		return m.WorkArea
	}
	return m.Bounds
}

// ClampRectToMonitors 将可能已离屏（例如副屏拔掉后）的保存矩形平滑夹紧或平移到最近的在线显示器工作区内。
func ClampRectToMonitors(r WindowRect, mons []MonitorInfo) WindowRect {
	if len(mons) == 0 {
		mons = ListMonitors()
	}

	// 优先选择与 r 交集面积最大的显示器；若完全离屏（交集为 0），选距离中心最近者（平手优先主屏）。
	bestIdx := 0
	bestArea := int64(-1)
	for i, m := range mons {
		wa := monPickMonitorWorkArea(m)
		area := monIntersectArea(r, wa)
		if area == 0 && m.Bounds.W > 0 && m.Bounds.H > 0 {
			if monIntersectArea(r, m.Bounds) > 0 {
				area = 1
			}
		}
		if area > bestArea || (area == bestArea && area > 0 && m.Primary && !mons[bestIdx].Primary) {
			bestArea = area
			bestIdx = i
		}
	}

	if bestArea <= 0 {
		bestDist := int64(-1)
		for i, m := range mons {
			wa := monPickMonitorWorkArea(m)
			d := monDistSqToWorkArea(r, wa)
			if bestDist < 0 || d < bestDist || (d == bestDist && m.Primary && !mons[bestIdx].Primary) {
				bestDist = d
				bestIdx = i
			}
		}
	}

	wa := monPickMonitorWorkArea(mons[bestIdx])
	if wa.W <= 0 || wa.H <= 0 {
		return r
	}

	out := r
	if out.W > wa.W {
		out.W = wa.W
	}
	if out.H > wa.H {
		out.H = wa.H
	}
	if out.W < 0 {
		out.W = 0
	}
	if out.H < 0 {
		out.H = 0
	}
	if out.X < wa.X {
		out.X = wa.X
	} else if out.X+out.W > wa.X+wa.W {
		out.X = wa.X + wa.W - out.W
	}
	if out.Y < wa.Y {
		out.Y = wa.Y
	} else if out.Y+out.H > wa.Y+wa.H {
		out.Y = wa.Y + wa.H - out.H
	}
	return out
}

// WindowZOrderMap 返回每个可见句柄的 1-based 自底向上 Z 序索引（1 为最底层，N 为最顶层），
// 供编组矩形快照保存精确的窗口堆叠顺序。
func WindowZOrderMap(hwnds []uintptr) map[uintptr]int {
	if len(hwnds) == 0 {
		return map[uintptr]int{}
	}
	visible := make([]uintptr, 0, len(hwnds))
	seen := make(map[uintptr]bool, len(hwnds))
	for _, h := range hwnds {
		if h == 0 || seen[h] {
			continue
		}
		seen[h] = true
		if vis, _, _ := procIsWindowVisible.Call(h); vis != 0 {
			visible = append(visible, h)
		}
	}
	if len(visible) == 0 {
		return map[uintptr]int{}
	}
	topDown := currentWindowZOrder(visible)
	n := len(topDown)
	out := make(map[uintptr]int, n)
	for i, h := range topDown {
		out[h] = n - i
	}
	return out
}
