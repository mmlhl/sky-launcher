// @summary 运行中 Sky.exe 实例接管（基于镜像路径）、隐私脱敏窗口标题与空闲镜像清理
package runtime

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"sky-launcher/internal/platform/win"
)

// FormatWindowTitle 构造干净的游戏窗口标题（不含内部 ID），支持按隐私开关对备注或邮箱脱敏。
func FormatWindowTitle(label string, mask bool) string {
	lbl := strings.TrimSpace(label)
	if lbl == "" {
		return "Sky"
	}
	if mask {
		lbl = maskLabel(lbl)
	}
	return "Sky · " + lbl
}

func maskLabel(label string) string {
	if at := strings.IndexByte(label, '@'); at > 0 && at < len(label)-1 && !strings.ContainsAny(label, " \t") && strings.Contains(label[at+1:], ".") {
		return maskHead(label[:at]) + label[at:]
	}
	return maskHead(label)
}

func maskHead(s string) string {
	runes := []rune(s)
	if len(runes) <= 1 {
		return "***"
	}
	return string(runes[:1]) + "***"
}

// ParseMirrorSlotID 根据 Sky.exe 的镜像进程路径与镜像根目录反解实例 ID，拒绝非托管目录（如原生 Steam 目录）。
func ParseMirrorSlotID(exePath, mirrorRoot string, knownLabels map[string]string) (string, bool) {
	if strings.TrimSpace(exePath) == "" || strings.TrimSpace(mirrorRoot) == "" {
		return "", false
	}
	cleanRoot := filepath.Clean(strings.TrimSpace(mirrorRoot))
	cleanDir := filepath.Dir(filepath.Clean(strings.TrimSpace(exePath)))
	if !strings.EqualFold(filepath.Dir(cleanDir), cleanRoot) {
		return "", false
	}
	slotName := filepath.Base(cleanDir)
	if slotName == "" || slotName == "." || slotName == ".." {
		return "", false
	}
	if _, ok := knownLabels[slotName]; ok {
		return slotName, true
	}
	const steamPrefix = "steam-"
	if len(slotName) > len(steamPrefix) && strings.EqualFold(slotName[:len(steamPrefix)], steamPrefix) {
		return slotName[len(steamPrefix):], true
	}
	return slotName, true
}

// Recover 扫描运行中的 Sky.exe 窗口，仅接管位于镜像根目录下的托管实例并同步隐私标题。
func (m *Manager) Recover(mirrorRoot string, knownLabels map[string]string, mask bool) []Instance {
	if strings.TrimSpace(mirrorRoot) == "" {
		return nil
	}
	wins := win.ListVisibleWindowsByExe("Sky.exe")
	if len(wins) == 0 {
		return nil
	}
	type titleUpdate struct {
		hwnd  uintptr
		title string
	}

	m.mu.Lock()
	trackedPID := make(map[uint32]bool, len(m.instances))
	for _, cur := range m.instances {
		if win.IsProcessAlive(cur.PID) {
			trackedPID[cur.PID] = true
		}
	}
	var recovered []Instance
	var updates []titleUpdate
	for _, w := range wins {
		if trackedPID[w.PID] {
			continue
		}
		id, ok := ParseMirrorSlotID(w.ExePath, mirrorRoot, knownLabels)
		if !ok {
			continue
		}
		cleanDir := filepath.Dir(filepath.Clean(w.ExePath))
		lbl := strings.TrimSpace(knownLabels[id])
		if lbl == "" {
			lbl = id
		}
		inst := Instance{
			InstanceID: id,
			Label:      lbl,
			PID:        w.PID,
			HWND:       w.HWND,
			Status:     "connected",
			Recovered:  true,
			StartedAt:  time.Now(),
		}
		m.instances[id] = inst
		m.mirrors[id] = cleanDir
		m.maskTitles[w.PID] = mask
		trackedPID[w.PID] = true
		recovered = append(recovered, inst)
		updates = append(updates, titleUpdate{
			hwnd:  w.HWND,
			title: FormatWindowTitle(lbl, mask),
		})
	}
	m.mu.Unlock()

	for _, u := range updates {
		win.SetWindowTitle(u.hwnd, u.title)
	}
	if len(recovered) > 0 {
		m.ensureMirrorWatcher()
		win.Logf("[runtime] 重启接管 %d 个运行中实例", len(recovered))
	}
	return recovered
}

// UpdateWindowTitles 根据隐私脱敏开关实时刷新所有存活游戏窗口的标题。
func (m *Manager) UpdateWindowTitles(mask bool) {
	type target struct {
		id    string
		pid   uint32
		hwnd  uintptr
		label string
	}
	m.mu.Lock()
	targets := make([]target, 0, len(m.instances))
	for id, inst := range m.instances {
		if !win.IsProcessAlive(inst.PID) {
			delete(m.instances, id)
			delete(m.maskTitles, inst.PID)
			win.ForgetSkyWindowTitle(inst.PID)
			continue
		}
		m.maskTitles[inst.PID] = mask
		targets = append(targets, target{
			id:    id,
			pid:   inst.PID,
			hwnd:  inst.HWND,
			label: inst.Label,
		})
	}
	m.mu.Unlock()

	for _, t := range targets {
		hwnd := t.hwnd
		if hwnd == 0 {
			hwnd = win.FindLargestVisibleWindow(t.pid)
			if hwnd != 0 {
				m.mu.Lock()
				if cur, ok := m.instances[t.id]; ok && cur.PID == t.pid {
					cur.HWND = hwnd
					m.instances[t.id] = cur
				}
				m.mu.Unlock()
			}
		}
		if hwnd != 0 {
			win.SetWindowTitle(hwnd, FormatWindowTitle(t.label, mask))
		}
	}
}

// UpdateInstanceLabel 更新运行中实例的展示标签并立即刷新其窗口标题。
func (m *Manager) UpdateInstanceLabel(instanceID, label string, mask bool) {
	lbl := strings.TrimSpace(label)
	if lbl == "" {
		return
	}
	m.mu.Lock()
	inst, ok := m.instances[instanceID]
	if !ok {
		m.mu.Unlock()
		return
	}
	if !win.IsProcessAlive(inst.PID) {
		delete(m.instances, instanceID)
		m.mu.Unlock()
		return
	}
	inst.Label = lbl
	hwnd := inst.HWND
	pid := inst.PID
	m.instances[instanceID] = inst
	m.mu.Unlock()

	if hwnd == 0 {
		hwnd = win.FindLargestVisibleWindow(pid)
		if hwnd != 0 {
			m.mu.Lock()
			if cur, exists := m.instances[instanceID]; exists && cur.PID == pid {
				cur.HWND = hwnd
				m.instances[instanceID] = cur
			}
			m.mu.Unlock()
		}
	}
	if hwnd != 0 {
		win.SetWindowTitle(hwnd, FormatWindowTitle(lbl, mask))
	}
}

// Arrange 按指定布局模式与小窗口配置排列所有存活游戏窗口，返回实际参与排列的窗口数量。
func (m *Manager) Arrange(mode string, cols, rows int, smallWin bool, minW, minH int) (int, error) {
	// 手动排列会立即接管，取消之前尚未完成的启动期自动排列协程。
	m.arrangeSeq.Add(1)
	return m.arrangeNow(mode, cols, rows, smallWin, minW, minH)
}

func (m *Manager) arrangeNow(mode string, cols, rows int, smallWin bool, minW, minH int) (int, error) {
	type target struct {
		id        string
		pid       uint32
		hwnd      uintptr
		startedAt time.Time
	}
	m.mu.Lock()
	targets := make([]target, 0, len(m.instances))
	for id, inst := range m.instances {
		if !win.IsProcessAlive(inst.PID) {
			delete(m.instances, id)
			delete(m.maskTitles, inst.PID)
			win.ForgetSkyWindowTitle(inst.PID)
			continue
		}
		targets = append(targets, target{
			id:        id,
			pid:       inst.PID,
			hwnd:      inst.HWND,
			startedAt: inst.StartedAt,
		})
	}
	m.mu.Unlock()

	sort.Slice(targets, func(i, j int) bool {
		if !targets[i].startedAt.Equal(targets[j].startedAt) {
			return targets[i].startedAt.Before(targets[j].startedAt)
		}
		return targets[i].id < targets[j].id
	})

	hwnds := make([]uintptr, 0, len(targets))
	for _, t := range targets {
		hwnd := t.hwnd
		if hwnd == 0 {
			hwnd = win.FindLargestVisibleWindow(t.pid)
			if hwnd != 0 {
				m.mu.Lock()
				if cur, ok := m.instances[t.id]; ok && cur.PID == t.pid {
					cur.HWND = hwnd
					m.instances[t.id] = cur
				}
				m.mu.Unlock()
			}
		}
		if hwnd != 0 {
			hwnds = append(hwnds, hwnd)
		}
	}
	if len(hwnds) == 0 {
		return 0, nil
	}
	err := win.ArrangeWindows(hwnds, mode, cols, rows, smallWin, minW, minH)
	return len(hwnds), err
}

// ArrangeWhenReady 监听刚启动的窗口创建，窗口一出现并稳定即刻排列，无需等待游戏登录进服。
func (m *Manager) ArrangeWhenReady(instanceIDs []string, mode string, cols, rows int, smallWin bool, minW, minH int) {
	if len(instanceIDs) == 0 {
		return
	}
	seq := m.arrangeSeq.Add(1)
	watchSet := make(map[string]bool, len(instanceIDs))
	for _, id := range instanceIDs {
		watchSet[id] = true
	}

	go func() {
		deadline := time.Now().Add(35 * time.Second)
		firstSeen := make(map[uint32]time.Time)
		lastArrangedCount := 0

		for time.Now().Before(deadline) {
			if m.arrangeSeq.Load() != seq {
				return
			}
			alive := m.List()
			targetAlive := 0
			readyTotal := 0
			targetReady := 0
			now := time.Now()

			for _, inst := range alive {
				if watchSet[inst.InstanceID] {
					targetAlive++
				}
				hwnd := inst.HWND
				if hwnd == 0 {
					hwnd = win.FindLargestVisibleWindow(inst.PID)
					if hwnd != 0 {
						m.mu.Lock()
						if cur, ok := m.instances[inst.InstanceID]; ok && cur.PID == inst.PID {
							cur.HWND = hwnd
							m.instances[inst.InstanceID] = cur
						}
						m.mu.Unlock()
					}
				}
				if hwnd == 0 {
					continue
				}
				t0, seen := firstSeen[inst.PID]
				if !seen {
					firstSeen[inst.PID] = now
					t0 = now
				}
				// 窗口出现 350ms 后即可视为已创建完成，立刻参与排列。
				if now.Sub(t0) >= 350*time.Millisecond {
					readyTotal++
					if watchSet[inst.InstanceID] {
						targetReady++
					}
				}
			}

			if targetAlive == 0 {
				return
			}

			allTargetsReady := targetReady >= targetAlive
			if readyTotal > lastArrangedCount && (allTargetsReady || readyTotal >= 2) {
				if n, err := m.arrangeNow(mode, cols, rows, smallWin, minW, minH); err == nil && n > 0 {
					lastArrangedCount = n
					win.Logf("[runtime] 窗口就绪即刻排列 mode=%s ready=%d/%d", mode, targetReady, targetAlive)
				}
			}

			if allTargetsReady {
				// 全部窗口排完后再等 1.2s 做一次补位，防止引擎标题页初始化阶段弹回默认尺寸，之后彻底释放不干扰手动拖动。
				time.Sleep(1200 * time.Millisecond)
				if m.arrangeSeq.Load() == seq {
					_, _ = m.arrangeNow(mode, cols, rows, smallWin, minW, minH)
				}
				return
			}
			time.Sleep(250 * time.Millisecond)
		}
	}()
}

// ArrangeByRectsWhenReady 监听刚启动的窗口创建，窗口出现并稳定后按精确坐标矩形与 Z 序还原（用于自由窗启动组）。
func (m *Manager) ArrangeByRectsWhenReady(targets map[string]win.WindowRect, zOrder map[string]int, smallWin bool, minW, minH int) {
	if len(targets) == 0 {
		return
	}
	seq := m.arrangeSeq.Add(1)
	floorW, floorH := normalizeRectFloor(smallWin, minW, minH)

	go func() {
		deadline := time.Now().Add(35 * time.Second)
		firstSeen := make(map[uint32]time.Time)
		lastArrangedCount := 0

		for time.Now().Before(deadline) {
			if m.arrangeSeq.Load() != seq {
				return
			}
			alive := m.List()
			targetAlive := 0
			targetReady := 0
			now := time.Now()

			for _, inst := range alive {
				rect, wanted := targets[inst.InstanceID]
				if !wanted || rect.W <= 0 || rect.H <= 0 {
					continue
				}
				targetAlive++
				hwnd := inst.HWND
				if hwnd == 0 {
					hwnd = win.FindLargestVisibleWindow(inst.PID)
					if hwnd != 0 {
						m.mu.Lock()
						if cur, ok := m.instances[inst.InstanceID]; ok && cur.PID == inst.PID {
							cur.HWND = hwnd
							m.instances[inst.InstanceID] = cur
						}
						m.mu.Unlock()
					}
				}
				if hwnd == 0 {
					continue
				}
				t0, seen := firstSeen[inst.PID]
				if !seen {
					firstSeen[inst.PID] = now
					t0 = now
				}
				if now.Sub(t0) >= 350*time.Millisecond {
					targetReady++
				}
			}

			if targetAlive == 0 {
				return
			}

			allTargetsReady := targetReady >= targetAlive
			if targetReady > lastArrangedCount && (allTargetsReady || targetReady >= 1) {
				if n := m.arrangeByRectsNow(targets, zOrder, floorW, floorH); n > 0 {
					lastArrangedCount = n
					win.Logf("[runtime] 自由窗就绪即刻还原 rects=%d/%d", targetReady, targetAlive)
				}
			}

			if allTargetsReady {
				time.Sleep(1200 * time.Millisecond)
				if m.arrangeSeq.Load() == seq {
					_ = m.arrangeByRectsNow(targets, zOrder, floorW, floorH)
				}
				return
			}
			time.Sleep(250 * time.Millisecond)
		}
	}()
}

func (m *Manager) arrangeByRectsNow(targets map[string]win.WindowRect, zOrder map[string]int, minW, minH int) int {
	alive := m.List()
	type item struct {
		hwnd  uintptr
		z     int
		order int
		rect  win.WindowRect
	}
	items := make([]item, 0, len(alive))
	for idx, inst := range alive {
		rect, ok := targets[inst.InstanceID]
		if !ok || rect.W <= 0 || rect.H <= 0 {
			continue
		}
		hwnd := inst.HWND
		if hwnd == 0 {
			hwnd = win.FindLargestVisibleWindow(inst.PID)
			if hwnd != 0 {
				m.mu.Lock()
				if cur, exists := m.instances[inst.InstanceID]; exists && cur.PID == inst.PID {
					cur.HWND = hwnd
					m.instances[inst.InstanceID] = cur
				}
				m.mu.Unlock()
			}
		}
		if hwnd == 0 {
			continue
		}
		win.ForceWindowedStyle(hwnd)
		win.ResizeSmallWindow(hwnd, rect.X, rect.Y, rect.W, rect.H, minW, minH)
		items = append(items, item{
			hwnd:  hwnd,
			z:     zOrder[inst.InstanceID],
			order: idx,
			rect:  rect,
		})
	}
	if len(items) == 0 {
		return 0
	}
	hasZ := false
	for _, it := range items {
		if it.z > 0 {
			hasZ = true
			break
		}
	}
	if hasZ {
		sort.SliceStable(items, func(i, j int) bool {
			if items[i].z != items[j].z {
				return items[i].z < items[j].z
			}
			return items[i].order < items[j].order
		})
		hwnds := make([]uintptr, len(items))
		for i, it := range items {
			hwnds[i] = it.hwnd
		}
		win.SetWindowZOrder(hwnds)
	}
	return len(items)
}

func normalizeRectFloor(smallWin bool, minW, minH int) (int, int) {
	if !smallWin {
		return win.EngineMinW, win.EngineMinH
	}
	if minW <= 0 {
		minW = win.DefaultSmallFloorW
	}
	if minH <= 0 {
		minH = win.DefaultSmallFloorH
	}
	if minW < win.HardSmallFloorW {
		minW = win.HardSmallFloorW
	}
	if minH < win.HardSmallFloorH {
		minH = win.HardSmallFloorH
	}
	if minW > win.EngineMinW {
		minW = win.EngineMinW
	}
	if minH > win.EngineMinH {
		minH = win.EngineMinH
	}
	return minW, minH
}

// CleanupIdleMirrors 当没有存活实例时清理镜像根目录下的游戏硬链接文件（保留 appdata/）。
func (m *Manager) CleanupIdleMirrors(mirrorRoot string) {
	if strings.TrimSpace(mirrorRoot) == "" || len(m.List()) > 0 {
		return
	}
	entries, err := os.ReadDir(mirrorRoot)
	if err != nil {
		return
	}
	for _, ent := range entries {
		if ent.IsDir() {
			_ = CleanMirrorBinaries(filepath.Join(mirrorRoot, ent.Name()))
		}
	}
}
