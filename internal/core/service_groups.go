// @summary 减负版多开启动组编排、物理矩形抓取与内存多容器状态中心
package core

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"sky-launcher/internal/platform/win"
	"sky-launcher/internal/runtime"
)

// CapturedWindowRect 描述当前运行中游戏窗口的物理像素矩形与 Z 序快照。
type CapturedWindowRect struct {
	AccountID  string  `json:"account_id"`
	Label      string  `json:"label"`
	PID        uint32  `json:"pid"`
	HWND       uintptr `json:"hwnd,omitempty"`
	X          int     `json:"x"`
	Y          int     `json:"y"`
	W          int     `json:"w"`
	H          int     `json:"h"`
	ZOrder     int     `json:"z_order"`
	Fullscreen bool    `json:"fullscreen,omitempty"`
}

// CapturedRectsResult 描述当前主屏工作区尺寸与所有存活实例的矩形快照。
type CapturedRectsResult struct {
	ScreenW int                  `json:"screen_w"`
	ScreenH int                  `json:"screen_h"`
	Rects   []CapturedWindowRect `json:"rects"`
}

func (s *Service) ListGroups() ([]LaunchGroup, error)           { return s.store.ListGroups() }
func (s *Service) SaveGroup(g LaunchGroup) (LaunchGroup, error) { return s.store.SaveGroup(g) }
func (s *Service) DeleteGroup(id string) error                  { return s.store.DeleteGroup(id) }
func (s *Service) ListMonitors() []win.MonitorInfo              { return win.ListMonitors() }

// CaptureRunningRects 采集所有存活实例的物理窗口矩形、Z 序索引与当前主屏工作区尺寸。
func (s *Service) CaptureRunningRects() (CapturedRectsResult, error) {
	wa := win.MonitorWorkArea()
	insts := s.runtime.List()

	type resolvedInst struct {
		inst runtime.Instance
		hwnd uintptr
	}
	resolved := make([]resolvedInst, 0, len(insts))
	hwnds := make([]uintptr, 0, len(insts))
	for _, inst := range insts {
		hwnd := inst.HWND
		if hwnd == 0 && inst.PID != 0 {
			hwnd = win.FindLargestVisibleWindow(inst.PID)
		}
		if hwnd == 0 {
			continue
		}
		resolved = append(resolved, resolvedInst{inst: inst, hwnd: hwnd})
		hwnds = append(hwnds, hwnd)
	}

	zMap := win.WindowZOrderMap(hwnds)
	out := make([]CapturedWindowRect, 0, len(resolved))
	for _, item := range resolved {
		rect, fullscreen, ok := win.WallWindowRectOfPID(item.inst.PID)
		if !ok {
			continue
		}
		out = append(out, CapturedWindowRect{
			AccountID:  item.inst.InstanceID,
			Label:      item.inst.Label,
			PID:        item.inst.PID,
			HWND:       item.hwnd,
			X:          rect.X,
			Y:          rect.Y,
			W:          rect.W,
			H:          rect.H,
			ZOrder:     zMap[item.hwnd],
			Fullscreen: fullscreen,
		})
	}
	return CapturedRectsResult{
		ScreenW: wa.W,
		ScreenH: wa.H,
		Rects:   out,
	}, nil
}

// UpdateDockLayout 更新启动组内停靠容器的预设与自定义布局，并同步活动容器运行时状态。
func (s *Service) UpdateDockLayout(groupID, dockID, preset, layoutJSON string) (LaunchGroup, error) {
	updated, err := s.store.UpdateDockLayout(groupID, dockID, preset, layoutJSON)
	if err != nil {
		return LaunchGroup{}, err
	}
	if s.dockHub != nil {
		s.dockHub.SyncDockConfig(updated, dockID)
	}
	return updated, nil
}

// LaunchGroup 按启动组配置执行并发冷启动，并在成功后还原自由窗坐标/Z序、注册多容器状态或打开监控墙。
func (s *Service) LaunchGroup(ctx context.Context, groupID string, skipFailed bool) (LaunchResult, error) {
	g, err := s.store.GetGroup(groupID)
	if err != nil {
		return LaunchResult{}, err
	}
	cfg, err := s.store.LoadConfig()
	if err != nil {
		return LaunchResult{}, err
	}

	if g.StopFirst {
		if s.dockHub != nil {
			s.dockHub.CloseAll()
		}
		running := s.runtime.List()
		if len(running) > 0 {
			for _, inst := range running {
				_ = s.StopInstance(ctx, inst.InstanceID)
			}
			select {
			case <-ctx.Done():
				return LaunchResult{}, ctx.Err()
			case <-time.After(300 * time.Millisecond):
			}
		}
	}

	ids, enabledSlots, slotOverrides := collectGroupLaunchTargets(g)
	if len(ids) == 0 {
		return LaunchResult{}, errors.New("启动组中没有启用的账号")
	}

	autoEnter := g.AutoEnter
	smallWin := g.SmallWindow
	opts := LaunchOptions{
		IDs:           ids,
		SkipFailed:    skipFailed,
		LayoutMode:    g.LayoutMode,
		SmallWindow:   &smallWin,
		DisplayMode:   g.DisplayMode,
		QualityMode:   g.QualityMode,
		QualityFps:    g.QualityFps,
		AutoEnter:     &autoEnter,
		SlotOverrides: slotOverrides,
	}
	if g.Mode == GroupModeFullscreen {
		opts.LayoutMode = "fullscreen"
		if opts.DisplayMode == "" {
			opts.DisplayMode = "fullscreen"
		}
	}

	wa := win.MonitorWorkArea()
	mons := win.ListMonitors()
	useExactFreeRects := g.Mode == GroupModeFree &&
		len(enabledSlots) > 0 &&
		allSlotsHaveValidRect(enabledSlots) &&
		(g.ScreenW == 0 && g.ScreenH == 0 || (g.ScreenW == wa.W && g.ScreenH == wa.H))
	if useExactFreeRects || (g.Mode == GroupModeDock && len(g.Docks) > 0) {
		opts.SuppressAutoArrange = true
	}

	res, lErr := s.LaunchAccountsWithOptions(ctx, opts)
	if lErr != nil || res.NeedConfirm || len(res.Instances) == 0 {
		return res, lErr
	}

	s.setActiveGroup(g.ID, g.Name)

	if useExactFreeRects {
		minW, minH := win.EngineMinW, win.EngineMinH
		if g.SmallWindow {
			minW, minH = cfg.SmallWindowMinW, cfg.SmallWindowMinH
		}
		targets := make(map[string]win.WindowRect, len(enabledSlots))
		zOrder := make(map[string]int, len(enabledSlots))
		for _, slot := range enabledSlots {
			r := win.WindowRect{X: slot.X, Y: slot.Y, W: slot.W, H: slot.H}
			targets[slot.AccountID] = win.ClampRectToMonitors(r, mons)
			zOrder[slot.AccountID] = slot.ZOrder
		}
		s.runtime.ArrangeByRectsWhenReady(targets, zOrder, g.SmallWindow, minW, minH)
	} else if g.Mode == GroupModeDock && len(g.Docks) > 0 && s.dockHub != nil {
		dockGroup := g
		dockInstances := append([]*runtime.Instance(nil), res.Instances...)
		if len(res.Skipped) > 0 {
			skippedSet := make(map[string]bool, len(res.Skipped))
			runningSkipped := make(map[string]bool)
			for _, sk := range res.Skipped {
				if sk.Reason == "already_running" {
					runningSkipped[sk.ID] = true
				} else {
					skippedSet[sk.ID] = true
				}
			}
			// 组员已在运行时不剔除出容器，直接将现存运行实例一并纳入容器管理。
			if len(runningSkipped) > 0 && s.runtime != nil {
				for _, inst := range s.runtime.List() {
					if runningSkipped[inst.InstanceID] {
						cp := inst
						dockInstances = append(dockInstances, &cp)
					}
				}
			}
			if len(skippedSet) > 0 {
				docksCopy := make([]DockContainer, 0, len(g.Docks))
				for _, d := range g.Docks {
					dc := d
					dc.AccountIDs = make([]string, 0, len(d.AccountIDs))
					for _, id := range d.AccountIDs {
						if !skippedSet[id] {
							dc.AccountIDs = append(dc.AccountIDs, id)
						}
					}
					dc.PrimaryKeys = make([]string, 0, len(d.PrimaryKeys))
					for _, id := range d.PrimaryKeys {
						if !skippedSet[id] {
							dc.PrimaryKeys = append(dc.PrimaryKeys, id)
						}
					}
					if len(dc.AccountIDs) > 0 {
						docksCopy = append(docksCopy, dc)
					}
				}
				dockGroup.Docks = docksCopy
			}
		}
		s.dockHub.RegisterFromGroup(dockGroup, dockInstances, mons)
	}

	if g.AutoWall && !s.WallOpen() {
		if wErr := s.EnsureWallOpen(); wErr != nil {
			win.Logf("[groups] 自动开启监控墙失败: %v", wErr)
		}
	}
	if (len(res.Instances) > 1 || len(s.runtime.List()) > 1) && cfg.MouseArbiter && s.guard != nil {
		s.guard.ArmMouseArbiter(cfg.MouseArbiterMin)
	}
	return res, nil
}

// SetLocalBaseURL 注入本地控制面 HTTP 基地址，供停靠容器子进程加载 ?dock=<id> 页面。
func (s *Service) SetLocalBaseURL(baseURL string) {
	if s.dockHub != nil {
		s.dockHub.SetBaseURL(baseURL)
	}
}

// DockHub 返回服务内置的多容器运行时状态中心。
func (s *Service) DockHub() *DockStateHub {
	return s.dockHub
}

func (s *Service) setActiveGroup(id, name string) {
	s.activeGroupMu.Lock()
	s.activeGroupID = id
	s.activeGroupName = name
	s.activeGroupMu.Unlock()
}

func (s *Service) getActiveGroup() (string, string, bool) {
	s.activeGroupMu.RLock()
	id, name := s.activeGroupID, s.activeGroupName
	s.activeGroupMu.RUnlock()
	return id, name, id != ""
}

func collectGroupLaunchTargets(g LaunchGroup) ([]string, []GroupSlot, map[string]SlotLaunchOverride) {
	ids := make([]string, 0, len(g.Slots))
	enabledSlots := make([]GroupSlot, 0, len(g.Slots))
	overrides := make(map[string]SlotLaunchOverride, len(g.Slots))
	seen := make(map[string]bool, len(g.Slots))

	for _, slot := range g.Slots {
		if !slot.Enabled || slot.AccountID == "" || seen[slot.AccountID] {
			continue
		}
		seen[slot.AccountID] = true
		ids = append(ids, slot.AccountID)
		enabledSlots = append(enabledSlots, slot)
		if slot.DisplayMode != "" || slot.QualityMode != "" || slot.QualityFps > 0 || slot.AutoEnter != nil {
			overrides[slot.AccountID] = SlotLaunchOverride{
				DisplayMode: slot.DisplayMode,
				QualityMode: slot.QualityMode,
				QualityFps:  slot.QualityFps,
				AutoEnter:   slot.AutoEnter,
			}
		}
	}

	if len(ids) == 0 && g.Mode == GroupModeDock {
		for _, dock := range g.Docks {
			for _, accID := range dock.AccountIDs {
				if accID == "" || seen[accID] {
					continue
				}
				seen[accID] = true
				ids = append(ids, accID)
			}
		}
	}
	return ids, enabledSlots, overrides
}

func allSlotsHaveValidRect(slots []GroupSlot) bool {
	if len(slots) == 0 {
		return false
	}
	for _, slot := range slots {
		if !slot.HasRect || slot.W <= 0 || slot.H <= 0 {
			return false
		}
	}
	return true
}

// DockSlotState 描述多容器运行时内单个槽位的账号、实时窗口与计算矩形信息。
type DockSlotState struct {
	AccountID string         `json:"account_id"`
	Label     string         `json:"label"`
	PID       uint32         `json:"pid,omitempty"`
	HWND      uintptr        `json:"hwnd,omitempty"`
	Status    string         `json:"status,omitempty"`
	Zone      string         `json:"zone,omitempty"`
	Rect      win.WindowRect `json:"rect"`
}

// DockPeerSummary 描述同会话下可作为合并目标的其它活动容器摘要。
type DockPeerSummary struct {
	DockID string `json:"dock_id"`
	Name   string `json:"name"`
	Count  int    `json:"count"`
}

// DockRuntimeState 描述单个活动停靠容器的完整运行时状态快照。
type DockRuntimeState struct {
	DockID         string            `json:"dock_id"`
	GroupID        string            `json:"group_id,omitempty"`
	Name           string            `json:"name"`
	IsOrigin       bool              `json:"is_origin"`
	OriginName     string            `json:"origin_name,omitempty"`
	MergeHint      string            `json:"merge_hint,omitempty"`
	Monitor        string            `json:"monitor"`
	WorkArea       win.WorkArea      `json:"work_area"`
	Preset         string            `json:"preset"`
	AutoSwapFocus  bool              `json:"auto_swap_focus"`
	PrimaryKeys    []string          `json:"primary_keys,omitempty"`
	AccountIDs     []string          `json:"account_ids"`
	LayoutJSON     string            `json:"layout_json,omitempty"`
	LiveLayoutJSON string            `json:"-"`
	GroupDirty     bool              `json:"group_dirty,omitempty"`
	Top            float64           `json:"top,omitempty"`
	Right          float64           `json:"right,omitempty"`
	CenterCols     int               `json:"center_cols,omitempty"`
	Slots          []DockSlotState   `json:"slots"`
	OtherDocks     []DockPeerSummary `json:"other_docks,omitempty"`
	Active         bool              `json:"active"`
	UpdatedAt      string            `json:"updated_at"`
}

// DockSaveOptions 描述容器运行期保存预设、布局、主副切换与主位账号的可选参数。
type DockSaveOptions struct {
	DockID        string    `json:"dock_id"`
	GroupID       string    `json:"group_id"`
	Preset        string    `json:"preset"`
	LayoutJSON    *string   `json:"layout_json"`
	AutoSwapFocus *bool     `json:"auto_swap_focus"`
	PrimaryKeys   *[]string `json:"primary_keys"`
	Persist       *bool     `json:"persist,omitempty"`
	HasRect       bool      `json:"has_rect"`
	X             int       `json:"x"`
	Y             int       `json:"y"`
	W             int       `json:"w"`
	H             int       `json:"h"`
}

// DockStateHub 管理当前内存中所有活动停靠容器的状态、预设布局求解与 WebView2 容器子进程监管。
type DockStateHub struct {
	svc        *Service
	mu         sync.RWMutex
	docks      map[string]*DockRuntimeState
	order      []string
	groupDirty map[string]bool
	baseURL    string
	supervisor *win.WebDockSupervisor
}

// NewDockStateHub 创建停靠容器运行时状态中心。
func NewDockStateHub(svc *Service) *DockStateHub {
	h := &DockStateHub{
		svc:        svc,
		docks:      make(map[string]*DockRuntimeState),
		groupDirty: make(map[string]bool),
	}
	if exe, err := os.Executable(); err == nil && exe != "" {
		h.supervisor = win.NewWebDockSupervisor(exe, func(dockID string) {
			h.onDockProcessExited(dockID)
		})
	}
	return h
}

// SetBaseURL 设置本地 HTTP 服务地址，供容器子进程加载前端页。
func (h *DockStateHub) SetBaseURL(baseURL string) {
	h.mu.Lock()
	h.baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	h.mu.Unlock()
}

func (h *DockStateHub) onDockProcessExited(dockID string) {
	h.mu.Lock()
	st, existed := h.docks[dockID]
	var accIDs []string
	var pids []uint32
	if existed && st != nil {
		accIDs = append([]string(nil), st.AccountIDs...)
		for _, sl := range st.Slots {
			if sl.PID != 0 {
				pids = append(pids, sl.PID)
			}
		}
	}
	delete(h.docks, dockID)
	h.removeOrderLocked(dockID)
	if existed && st != nil && st.GroupID != "" {
		h.ensureGroupMainDockLocked(st.GroupID)
	}
	h.mu.Unlock()

	// 若容器仍在活动表中（非合并/脱离主动关闭），说明用户从任务栏或 Alt+F4 关闭了容器，并发秒停容器内的游戏进程。
	if existed && (len(accIDs) > 0 || len(pids) > 0) {
		win.Logf("[dock] 容器进程退出，联动关闭游戏 dock=%s accounts=%d pids=%d", dockID, len(accIDs), len(pids))
		h.stopInstancesAndPIDsParallel(accIDs, pids)
	}
}

func (h *DockStateHub) stopInstancesAndPIDsParallel(accIDs []string, fallbackPIDs []uint32) {
	accSeen := make(map[string]bool, len(accIDs))
	uniqAccs := make([]string, 0, len(accIDs))
	for _, id := range accIDs {
		id = strings.TrimSpace(id)
		if id != "" && !accSeen[id] {
			accSeen[id] = true
			uniqAccs = append(uniqAccs, id)
		}
	}

	var wg sync.WaitGroup
	if h.svc != nil {
		for _, id := range uniqAccs {
			wg.Add(1)
			go func(accID string) {
				defer wg.Done()
				if err := h.svc.StopInstance(context.Background(), accID); err != nil {
					win.Logf("[dock] 停止容器内实例失败 account=%s err=%v", accID, err)
				}
			}(id)
		}
	}
	wg.Wait()

	// 兜底：若某个槽位的 Sky.exe 因状态不同步未能通过实例表关闭，则按 PID 直接安全终止。
	pidSeen := make(map[uint32]bool, len(fallbackPIDs))
	for _, pid := range fallbackPIDs {
		if pid == 0 || pidSeen[pid] {
			continue
		}
		pidSeen[pid] = true
		if win.IsProcessAlive(pid) {
			wg.Add(1)
			go func(p uint32) {
				defer wg.Done()
				if err := win.StopSkyProcess(p); err != nil {
					win.Logf("[dock] 兜底终止容器游戏进程失败 pid=%d err=%v", p, err)
				}
			}(pid)
		}
	}
	wg.Wait()
}

// RegisterFromGroup 在启动停靠容器模式启动组后初始化各容器状态并拉起对应的 WebView2 容器子进程。
func (h *DockStateHub) RegisterFromGroup(g LaunchGroup, insts []*runtime.Instance, mons []win.MonitorInfo) {
	if len(mons) == 0 {
		mons = win.ListMonitors()
	}
	instByID := make(map[string]runtime.Instance, len(insts))
	for _, inst := range insts {
		if inst != nil {
			instByID[inst.InstanceID] = *inst
		}
	}

	h.mu.Lock()
	baseURL := h.baseURL
	sup := h.supervisor
	nextIDs := make(map[string]bool, len(g.Docks))
	for _, d := range g.Docks {
		nextIDs[d.ID] = true
	}
	var staleIDs []string
	for oldID := range h.docks {
		if !nextIDs[oldID] {
			staleIDs = append(staleIDs, oldID)
			delete(h.docks, oldID)
			h.removeOrderLocked(oldID)
		}
	}
	accLabels := h.accountLabelMap()
	specs := make([]win.WebDockSpec, 0, len(g.Docks))
	if g.ID != "" {
		delete(h.groupDirty, g.ID)
	}
	mainName := ""
	if len(g.Docks) > 0 {
		mainName = g.Docks[0].Name
	}
	for i, d := range g.Docks {
		state := buildDockRuntimeState(g.ID, d, mons, instByID, accLabels)
		// 每组仅首位容器作为主容器（显示统一保存按钮），其余容器作为分窗跟随主容器统一保存。
		state.IsOrigin = i == 0
		if i > 0 {
			state.OriginName = mainName
		}
		if _, exists := h.docks[d.ID]; !exists {
			h.order = append(h.order, d.ID)
		}
		h.docks[d.ID] = state
		if baseURL != "" && sup != nil {
			dataDir := ""
			if h.svc != nil && h.svc.store != nil {
				dataDir = filepath.Join(h.svc.store.BaseDir(), "webview-dock-"+d.ID)
			}
			specs = append(specs, win.WebDockSpec{
				ID:      d.ID,
				Name:    d.Name,
				URL:     baseURL + "/?dock=" + url.QueryEscape(d.ID),
				DataDir: dataDir,
				X:       state.WorkArea.X,
				Y:       state.WorkArea.Y,
				W:       state.WorkArea.W,
				H:       state.WorkArea.H,
			})
		}
	}
	h.mu.Unlock()

	if sup != nil {
		for _, oldID := range staleIDs {
			sup.CloseDock(oldID)
		}
		for _, sp := range specs {
			if err := sup.LaunchDock(sp); err != nil {
				win.Logf("[dock] 启动停靠容器失败 id=%s err=%v", sp.ID, err)
			}
		}
	}
}

// SyncDockConfig 在启动组配置保存或局部布局更新后同步内存容器快照。
func (h *DockStateHub) SyncDockConfig(g LaunchGroup, dockID string) {
	mons := win.ListMonitors()
	instByID := h.liveInstanceMap()
	accLabels := h.accountLabelMap()

	h.mu.Lock()
	defer h.mu.Unlock()
	for _, d := range g.Docks {
		if dockID != "" && d.ID != dockID {
			continue
		}
		if _, exists := h.docks[d.ID]; !exists {
			continue
		}
		h.docks[d.ID] = buildDockRuntimeState(g.ID, d, mons, instByID, accLabels)
	}
}

// GetDockRuntimeState 返回指定容器（或空 ID 时的首个活动容器）的实时状态快照。
func (h *DockStateHub) GetDockRuntimeState(dockID string) (DockRuntimeState, error) {
	dockID = strings.TrimSpace(dockID)
	instByID := h.liveInstanceMap()

	h.mu.RLock()
	var target *DockRuntimeState
	if dockID != "" {
		target = h.docks[dockID]
	} else {
		for _, id := range h.order {
			if st, ok := h.docks[id]; ok {
				target = st
				break
			}
		}
	}
	var cloned *DockRuntimeState
	if target != nil {
		cp := cloneDockState(target)
		if cp.GroupID != "" {
			cp.GroupDirty = h.groupDirty[cp.GroupID]
		}
		h.populateOtherDocksLocked(&cp)
		cloned = &cp
	}
	h.mu.RUnlock()

	if cloned == nil && dockID != "" && h.svc != nil && h.svc.store != nil {
		accLabels := h.accountLabelMap()
		if groups, err := h.svc.store.ListGroups(); err == nil {
			mons := win.ListMonitors()
			for _, g := range groups {
				for _, d := range g.Docks {
					if d.ID == dockID {
						st := buildDockRuntimeState(g.ID, d, mons, instByID, accLabels)
						st.Active = false
						return *st, nil
					}
				}
			}
		}
	}
	if cloned == nil {
		return DockRuntimeState{}, errors.New("未找到指定的活动容器")
	}

	recomputeDockSlots(cloned, instByID, h.accountLabelMap())
	return *cloned, nil
}

// SaveDockRuntimeLayout 保存容器预设与自定义布局 JSON，并在关联了启动组时持久化回磁盘。
func (h *DockStateHub) SaveDockRuntimeLayout(dockID, groupID, preset, layoutJSON string) (DockRuntimeState, error) {
	return h.SaveDockRuntimeConfig(DockSaveOptions{
		DockID:     dockID,
		GroupID:    groupID,
		Preset:     preset,
		LayoutJSON: &layoutJSON,
	})
}

// SaveDockRuntimeConfig 保存容器布局与窗口位置。
//   - opts.Persist 为 false 时仅将当前容器的最新草稿（布局/矩形）同步到内存并标记同组待保存（供副窗/分窗上报）；
//   - 默认（Persist 为 nil 或 true）由主容器触发整组落盘：一次性采集同组所有在线容器的真实窗口位置、账号归属与最新布局，
//     并全部标记为自定义布局写回启动组，确保下次启动按当前全部窗口原样恢复。
func (h *DockStateHub) SaveDockRuntimeConfig(opts DockSaveOptions) (DockRuntimeState, error) {
	dockID := strings.TrimSpace(opts.DockID)
	groupID := strings.TrimSpace(opts.GroupID)
	preset := strings.TrimSpace(opts.Preset)
	if dockID == "" {
		return DockRuntimeState{}, errors.New("容器 ID 不能为空")
	}
	persist := opts.Persist == nil || *opts.Persist

	var layoutStr string
	var hasLayout bool
	if opts.LayoutJSON != nil {
		layoutStr = strings.TrimSpace(*opts.LayoutJSON)
		if len(layoutStr) > maxDockLayoutJSONBytes {
			return DockRuntimeState{}, fmt.Errorf("容器布局 JSON 超过 %d 字节上限", maxDockLayoutJSONBytes)
		}
	}

	// 双保险采集容器物理矩形：优先使用前端上报的有效矩形，否则主进程直接向子进程窗口实测兜底。
	hasRect := opts.HasRect && opts.W >= 320 && opts.H >= 240
	rx, ry, rw, rh := opts.X, opts.Y, opts.W, opts.H
	if !hasRect && h.supervisor != nil {
		if measured, okRect := h.supervisor.WindowRect(dockID); okRect {
			hasRect = true
			rx, ry, rw, rh = measured.X, measured.Y, measured.W, measured.H
		}
	}

	instByID := h.liveInstanceMap()
	accLabels := h.accountLabelMap()
	var persistToGroup bool
	var groupDockSnapshots []DockContainer

	h.mu.Lock()
	st, ok := h.docks[dockID]
	if ok {
		if groupID == "" {
			groupID = st.GroupID
		}
		if !persist {
			// 仅刷新内存草稿（供副窗/分窗拖动分隔条或移动窗口后同步），并提醒主容器出现未保存更改。
			if opts.LayoutJSON != nil && layoutStr != "" {
				st.LiveLayoutJSON = layoutStr
			}
			if opts.AutoSwapFocus != nil {
				st.AutoSwapFocus = *opts.AutoSwapFocus
			}
			if opts.PrimaryKeys != nil {
				st.PrimaryKeys = dedupeNonEmptyStrings(*opts.PrimaryKeys)
			}
			if hasRect {
				st.Monitor = DockMonitorCustom
				st.WorkArea = win.WorkArea{X: rx, Y: ry, W: rw, H: rh}
			}
			if groupID != "" {
				h.groupDirty[groupID] = true
			}
			st.UpdatedAt = time.Now().Format("2006-01-02 15:04:05")
			h.mu.Unlock()
			return h.GetDockRuntimeState(dockID)
		}

		persistToGroup = groupID != ""
		if preset != "" {
			st.Preset = normalizeDockPreset(preset)
		}
		if opts.LayoutJSON != nil && (layoutStr != "" || st.Preset == DockPresetCustom) {
			st.LayoutJSON = layoutStr
			st.LiveLayoutJSON = layoutStr
			hasLayout = true
		}
		if opts.AutoSwapFocus != nil {
			st.AutoSwapFocus = *opts.AutoSwapFocus
		}
		if opts.PrimaryKeys != nil {
			st.PrimaryKeys = dedupeNonEmptyStrings(*opts.PrimaryKeys)
		}
		if hasRect {
			st.Monitor = DockMonitorCustom
			st.WorkArea = win.WorkArea{X: rx, Y: ry, W: rw, H: rh}
		}
		st.UpdatedAt = time.Now().Format("2006-01-02 15:04:05")
		recomputeDockSlots(st, instByID, accLabels)

		if persistToGroup {
			// 收集同启动组全部在线容器（主容器排首位，其余按顺序排列），统一转为自定义并保存全部窗口位置与布局。
			peerStates := make([]*DockRuntimeState, 0, len(h.docks))
			seen := make(map[string]bool, len(h.docks))
			for _, id := range h.order {
				if peer, exists := h.docks[id]; exists && peer.GroupID == groupID && len(peer.AccountIDs) > 0 && peer.IsOrigin {
					seen[id] = true
					peerStates = append(peerStates, peer)
				}
			}
			for _, id := range h.order {
				if peer, exists := h.docks[id]; exists && !seen[id] && peer.GroupID == groupID && len(peer.AccountIDs) > 0 {
					seen[id] = true
					peerStates = append(peerStates, peer)
				}
			}
			for id, peer := range h.docks {
				if !seen[id] && peer.GroupID == groupID && len(peer.AccountIDs) > 0 {
					peerStates = append(peerStates, peer)
				}
			}

			if len(peerStates) > 0 {
				groupDockSnapshots = make([]DockContainer, 0, len(peerStates))
				for idx, peer := range peerStates {
					wa := peer.WorkArea
					mon := peer.Monitor
					if peer.DockID != dockID && h.supervisor != nil {
						if measured, okRect := h.supervisor.WindowRect(peer.DockID); okRect {
							mon = DockMonitorCustom
							wa = win.WorkArea{X: measured.X, Y: measured.Y, W: measured.W, H: measured.H}
							peer.Monitor = mon
							peer.WorkArea = wa
						}
					}
					if peer.LiveLayoutJSON != "" {
						peer.LayoutJSON = peer.LiveLayoutJSON
					}
					// 主容器保存自定义布局时，同组全部容器统一从预设转为自定义布局与自定义位置。
					if st.Preset == DockPresetCustom || peer.DockID != dockID {
						peer.Preset = DockPresetCustom
					}
					if wa.W >= 320 && wa.H >= 240 {
						mon = DockMonitorCustom
						peer.Monitor = mon
					}
					peer.IsOrigin = idx == 0
					if idx == 0 {
						peer.OriginName = ""
					} else {
						peer.OriginName = peerStates[0].Name
					}
					groupDockSnapshots = append(groupDockSnapshots, DockContainer{
						ID:            peer.DockID,
						Name:          peer.Name,
						Monitor:       mon,
						X:             wa.X,
						Y:             wa.Y,
						W:             wa.W,
						H:             wa.H,
						Preset:        peer.Preset,
						AutoSwapFocus: peer.AutoSwapFocus,
						PrimaryKeys:   append([]string(nil), peer.PrimaryKeys...),
						AccountIDs:    append([]string(nil), peer.AccountIDs...),
						LayoutJSON:    peer.LayoutJSON,
					})
				}
			}
			delete(h.groupDirty, groupID)
		}
	} else {
		persistToGroup = persist && groupID != ""
		hasLayout = opts.LayoutJSON != nil
	}
	h.mu.Unlock()

	if persistToGroup && h.svc != nil {
		if len(groupDockSnapshots) > 0 {
			if _, err := h.svc.store.ReplaceGroupDocks(groupID, groupDockSnapshots); err != nil {
				return DockRuntimeState{}, err
			}
		} else {
			updatedGroup, err := h.svc.store.UpdateDockConfig(groupID, dockID, DockConfigPatch{
				Preset:        preset,
				LayoutJSON:    layoutStr,
				HasLayoutJSON: hasLayout,
				AutoSwapFocus: opts.AutoSwapFocus,
				PrimaryKeys:   opts.PrimaryKeys,
				HasRect:       hasRect,
				X:             rx,
				Y:             ry,
				W:             rw,
				H:             rh,
			})
			if err != nil {
				return DockRuntimeState{}, err
			}
			if !ok {
				mons := win.ListMonitors()
				for _, d := range updatedGroup.Docks {
					if d.ID == dockID {
						built := buildDockRuntimeState(updatedGroup.ID, d, mons, instByID, accLabels)
						built.Active = false
						return *built, nil
					}
				}
			}
		}
	} else if !ok {
		return DockRuntimeState{}, fmt.Errorf("未找到容器: %s", dockID)
	}

	return h.GetDockRuntimeState(dockID)
}

// DetachDockSlot 将指定账号槽位从源容器分离，若源容器清空则自动关闭，同时创建并拉起独立分窗容器。
func (h *DockStateHub) DetachDockSlot(sourceDockID, accountID string, x, y, w, hgt int) (DockRuntimeState, error) {
	sourceDockID = strings.TrimSpace(sourceDockID)
	accountID = strings.TrimSpace(accountID)
	if sourceDockID == "" || accountID == "" {
		return DockRuntimeState{}, errors.New("容器 ID 与账号 ID 不能为空")
	}

	instByID := h.liveInstanceMap()
	mons := win.ListMonitors()
	accountLabel := ""
	if inst, ok := instByID[accountID]; ok && strings.TrimSpace(inst.Label) != "" {
		accountLabel = strings.TrimSpace(inst.Label)
	} else if h.svc != nil && h.svc.store != nil {
		if acc, err := h.svc.findAccount(accountID); err == nil && strings.TrimSpace(acc.Label) != "" {
			accountLabel = strings.TrimSpace(acc.Label)
		}
	}

	h.mu.Lock()
	src, ok := h.docks[sourceDockID]
	if !ok {
		h.mu.Unlock()
		return DockRuntimeState{}, fmt.Errorf("未找到活动容器: %s", sourceDockID)
	}
	nextIDs := make([]string, 0, len(src.AccountIDs))
	removed := false
	for _, id := range src.AccountIDs {
		if id == accountID {
			removed = true
			continue
		}
		nextIDs = append(nextIDs, id)
	}
	if !removed {
		h.mu.Unlock()
		return DockRuntimeState{}, fmt.Errorf("容器 %s 中不包含账号: %s", sourceDockID, accountID)
	}
	src.AccountIDs = nextIDs
	src.PrimaryKeys = removeStringItem(src.PrimaryKeys, accountID)

	srcGroupID := src.GroupID
	srcName := src.Name
	srcWorkArea := src.WorkArea
	srcAutoSwap := src.AutoSwapFocus
	if accountLabel == "" {
		for _, sl := range src.Slots {
			if sl.AccountID == accountID && strings.TrimSpace(sl.Label) != "" && sl.Label != accountID {
				accountLabel = strings.TrimSpace(sl.Label)
				break
			}
		}
	}
	if accountLabel == "" {
		if srcName != "" {
			accountLabel = srcName + " · 分窗"
		} else {
			accountLabel = accountID
		}
	}

	closeSource := len(src.AccountIDs) == 0
	accLabels := h.accountLabelMap()
	if closeSource {
		delete(h.docks, sourceDockID)
		h.removeOrderLocked(sourceDockID)
	} else {
		src.UpdatedAt = time.Now().Format("2006-01-02 15:04:05")
		recomputeDockSlots(src, instByID, accLabels)
	}

	resolvedWA := resolveDetachedWorkArea(srcWorkArea, mons, x, y, w, hgt)
	newDockID := "dock-detach-" + randomHex4()
	for h.docks[newDockID] != nil {
		newDockID = "dock-detach-" + randomHex4()
	}

	newDock := &DockRuntimeState{
		DockID:        newDockID,
		GroupID:       srcGroupID,
		Name:          accountLabel,
		IsOrigin:      false,
		OriginName:    srcName,
		Monitor:       DockMonitorCustom,
		WorkArea:      resolvedWA,
		Preset:        DockPresetGrid,
		AutoSwapFocus: srcAutoSwap,
		PrimaryKeys:   []string{accountID},
		AccountIDs:    []string{accountID},
		Active:        true,
		UpdatedAt:     time.Now().Format("2006-01-02 15:04:05"),
	}
	recomputeDockSlots(newDock, instByID, accLabels)
	h.docks[newDockID] = newDock
	h.order = append(h.order, newDockID)
	if srcGroupID != "" {
		h.groupDirty[srcGroupID] = true
		h.ensureGroupMainDockLocked(srcGroupID)
	}

	out := cloneDockState(newDock)
	h.populateOtherDocksLocked(&out)
	baseURL := h.baseURL
	sup := h.supervisor
	h.mu.Unlock()

	if closeSource && sup != nil {
		sup.CloseDock(sourceDockID)
	}
	if baseURL != "" && sup != nil {
		dataDir := ""
		if h.svc != nil && h.svc.store != nil {
			dataDir = filepath.Join(h.svc.store.BaseDir(), "webview-dock-"+newDockID)
		}
		sp := win.WebDockSpec{
			ID:      newDockID,
			Name:    out.Name,
			URL:     baseURL + "/?dock=" + url.QueryEscape(newDockID),
			DataDir: dataDir,
			X:       out.WorkArea.X,
			Y:       out.WorkArea.Y,
			W:       out.WorkArea.W,
			H:       out.WorkArea.H,
		}
		if err := sup.LaunchDock(sp); err != nil {
			win.Logf("[dock] 启动分窗容器失败 id=%s err=%v", sp.ID, err)
		}
	}
	return out, nil
}

// MergeDockInto 将源容器中的全部账号合并至目标容器、记录合入区域提示并关闭源容器窗口。
func (h *DockStateHub) MergeDockInto(sourceDockID, targetDockID, targetZone string) (DockRuntimeState, error) {
	sourceDockID = strings.TrimSpace(sourceDockID)
	targetDockID = strings.TrimSpace(targetDockID)
	targetZone = normalizeMergeHint(targetZone)
	if sourceDockID == "" || targetDockID == "" || sourceDockID == targetDockID {
		return DockRuntimeState{}, errors.New("源容器与目标容器 ID 无效")
	}

	instByID := h.liveInstanceMap()

	accLabels := h.accountLabelMap()
	h.mu.Lock()
	src, okSrc := h.docks[sourceDockID]
	dst, okDst := h.docks[targetDockID]
	if !okSrc || !okDst {
		h.mu.Unlock()
		return DockRuntimeState{}, errors.New("源容器或目标容器未处于活动状态")
	}
	var combined []string
	switch targetZone {
	case "center", "top":
		// 合并到主区或顶部栏时，将合入账号前置，便于前端与预设引擎优先分配目标区域。
		combined = append(combined, src.AccountIDs...)
		combined = append(combined, dst.AccountIDs...)
	default:
		combined = append(combined, dst.AccountIDs...)
		combined = append(combined, src.AccountIDs...)
	}
	dst.AccountIDs = dedupeNonEmptyStrings(combined)
	if targetZone == "center" && len(src.AccountIDs) > 0 {
		if dst.Preset == DockPresetDual {
			nextPri := append([]string{src.AccountIDs[0]}, dst.PrimaryKeys...)
			nextPri = dedupeNonEmptyStrings(nextPri)
			if len(nextPri) > 2 {
				nextPri = nextPri[:2]
			}
			dst.PrimaryKeys = nextPri
		} else {
			dst.PrimaryKeys = []string{src.AccountIDs[0]}
		}
	}
	dst.MergeHint = targetZone
	dst.UpdatedAt = time.Now().Format("2006-01-02 15:04:05")
	recomputeDockSlots(dst, instByID, accLabels)
	delete(h.docks, sourceDockID)
	h.removeOrderLocked(sourceDockID)
	if dst.GroupID != "" {
		h.groupDirty[dst.GroupID] = true
		h.ensureGroupMainDockLocked(dst.GroupID)
	}
	out := cloneDockState(dst)
	h.populateOtherDocksLocked(&out)
	sup := h.supervisor
	h.mu.Unlock()

	if sup != nil {
		sup.CloseDock(sourceDockID)
	}
	return out, nil
}

// CloseDockGame 停止指定容器内单个匹配的游戏实例并移出槽位；容器清空时自动关闭容器窗口。
func (h *DockStateHub) CloseDockGame(ctx context.Context, dockID, accountID string, pid uint32) (DockRuntimeState, error) {
	dockID = strings.TrimSpace(dockID)
	accountID = strings.TrimSpace(accountID)
	if dockID == "" {
		return DockRuntimeState{}, errors.New("容器 ID 不能为空")
	}
	if accountID == "" && pid == 0 {
		return DockRuntimeState{}, errors.New("账号 ID 与 PID 不能同时为空")
	}

	instByID := h.liveInstanceMap()
	matchedID := accountID
	if matchedID == "" && pid != 0 {
		for id, inst := range instByID {
			if inst.PID == pid {
				matchedID = id
				break
			}
		}
	}

	h.mu.RLock()
	st, ok := h.docks[dockID]
	if !ok {
		h.mu.RUnlock()
		return DockRuntimeState{}, fmt.Errorf("未找到活动容器: %s", dockID)
	}
	if matchedID == "" && pid != 0 {
		for _, sl := range st.Slots {
			if sl.PID == pid {
				matchedID = sl.AccountID
				break
			}
		}
	}
	inDock := false
	for _, id := range st.AccountIDs {
		if id == matchedID {
			inDock = true
			break
		}
	}
	h.mu.RUnlock()

	if matchedID == "" || !inDock {
		return DockRuntimeState{}, fmt.Errorf("容器 %s 中未找到匹配的游戏槽位", dockID)
	}

	if h.svc != nil {
		if err := h.svc.StopInstance(ctx, matchedID); err != nil {
			return DockRuntimeState{}, err
		}
	}

	instAfter := h.liveInstanceMap()

	h.mu.Lock()
	st, ok = h.docks[dockID]
	if !ok {
		h.mu.Unlock()
		return DockRuntimeState{DockID: dockID, Active: false, AccountIDs: []string{}, Slots: []DockSlotState{}}, nil
	}
	st.AccountIDs = removeStringItem(st.AccountIDs, matchedID)
	st.PrimaryKeys = removeStringItem(st.PrimaryKeys, matchedID)

	if len(st.AccountIDs) == 0 {
		sup := h.supervisor
		gid := st.GroupID
		delete(h.docks, dockID)
		h.removeOrderLocked(dockID)
		if gid != "" {
			h.ensureGroupMainDockLocked(gid)
		}
		h.mu.Unlock()
		if sup != nil {
			sup.CloseDock(dockID)
		}
		return DockRuntimeState{
			DockID:     dockID,
			Active:     false,
			AccountIDs: []string{},
			Slots:      []DockSlotState{},
		}, nil
	}

	st.UpdatedAt = time.Now().Format("2006-01-02 15:04:05")
	recomputeDockSlots(st, instAfter, h.accountLabelMap())
	out := cloneDockState(st)
	h.populateOtherDocksLocked(&out)
	h.mu.Unlock()
	return out, nil
}

// CloseDockRuntime 关闭指定活动容器（dockID 为空时关闭全部容器），stopGames 为 true 时一并停止容器内运行中的游戏实例。
func (h *DockStateHub) CloseDockRuntime(ctx context.Context, dockID string, stopGames bool) error {
	return h.CloseDockRuntimeWithFallback(ctx, dockID, stopGames, nil, nil)
}

// CloseDockRuntimeWithFallback 关闭指定活动容器，并合并前端上报的账号/PID 作为兜底清理目标。
func (h *DockStateHub) CloseDockRuntimeWithFallback(ctx context.Context, dockID string, stopGames bool, fallbackAccIDs []string, fallbackPIDs []uint32) error {
	dockID = strings.TrimSpace(dockID)
	if dockID == "" {
		var accIDs []string
		var pids []uint32
		if stopGames {
			h.mu.RLock()
			seen := make(map[string]bool)
			for _, st := range h.docks {
				for _, id := range st.AccountIDs {
					if id != "" && !seen[id] {
						seen[id] = true
						accIDs = append(accIDs, id)
					}
				}
				for _, sl := range st.Slots {
					if sl.PID != 0 {
						pids = append(pids, sl.PID)
					}
				}
			}
			h.mu.RUnlock()
			accIDs = append(accIDs, fallbackAccIDs...)
			pids = append(pids, fallbackPIDs...)
		}
		h.CloseAll()
		if stopGames && (len(accIDs) > 0 || len(pids) > 0) {
			win.Logf("[dock] 关闭全部容器并联动停游 accounts=%d pids=%d", len(accIDs), len(pids))
			h.stopInstancesAndPIDsParallel(accIDs, pids)
		}
		return nil
	}
	h.mu.Lock()
	sup := h.supervisor
	var accIDs []string
	var pids []uint32
	if stopGames {
		if st, ok := h.docks[dockID]; ok {
			accIDs = append([]string(nil), st.AccountIDs...)
			for _, sl := range st.Slots {
				if sl.PID != 0 {
					pids = append(pids, sl.PID)
				}
			}
		}
		accIDs = append(accIDs, fallbackAccIDs...)
		pids = append(pids, fallbackPIDs...)
	}
	var closedGroupID string
	if st, ok := h.docks[dockID]; ok {
		closedGroupID = st.GroupID
	}
	delete(h.docks, dockID)
	h.removeOrderLocked(dockID)
	if closedGroupID != "" {
		h.ensureGroupMainDockLocked(closedGroupID)
	}
	h.mu.Unlock()
	if stopGames {
		win.Logf("[dock] 关闭容器 dock=%s stopGames=true accounts=%d pids=%d", dockID, len(accIDs), len(pids))
	}
	// 同时并发结束容器子进程与全部游戏进程树，容器与游戏在 0.1 秒内同步消失。
	var wg sync.WaitGroup
	if sup != nil {
		wg.Add(1)
		go func() {
			defer wg.Done()
			sup.CloseDock(dockID)
		}()
	}
	if stopGames && (len(accIDs) > 0 || len(pids) > 0) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			h.stopInstancesAndPIDsParallel(accIDs, pids)
		}()
	}
	wg.Wait()
	return nil
}

// CloseAll 清空所有活动容器状态并关闭全部停靠容器子进程。
func (h *DockStateHub) CloseAll() {
	h.mu.Lock()
	sup := h.supervisor
	h.docks = make(map[string]*DockRuntimeState)
	h.order = nil
	h.groupDirty = make(map[string]bool)
	h.mu.Unlock()
	if sup != nil {
		sup.CloseAll()
	}
}

// ensureGroupMainDockLocked 确保同启动组内始终恰好有 1 个在线主容器承接统一保存入口。
func (h *DockStateHub) ensureGroupMainDockLocked(groupID string) {
	if groupID == "" {
		return
	}
	var first *DockRuntimeState
	for _, id := range h.order {
		st, ok := h.docks[id]
		if !ok || st.GroupID != groupID {
			continue
		}
		if st.IsOrigin {
			return
		}
		if first == nil {
			first = st
		}
	}
	if first != nil {
		first.IsOrigin = true
		first.OriginName = ""
		for _, st := range h.docks {
			if st.GroupID == groupID && st != first {
				st.OriginName = first.Name
			}
		}
	}
}

func (h *DockStateHub) removeOrderLocked(dockID string) {
	out := make([]string, 0, len(h.order))
	for _, id := range h.order {
		if id != dockID {
			out = append(out, id)
		}
	}
	h.order = out
}

func (h *DockStateHub) liveInstanceMap() map[string]runtime.Instance {
	if h.svc == nil || h.svc.runtime == nil {
		return nil
	}
	list := h.svc.runtime.List()
	out := make(map[string]runtime.Instance, len(list))
	for _, inst := range list {
		out[inst.InstanceID] = inst
	}
	return out
}

func (h *DockStateHub) accountLabelMap() map[string]string {
	out := map[string]string{
		CurrentSteamAccountID: "Steam",
	}
	if h.svc == nil || h.svc.store == nil {
		return out
	}
	if accs, err := h.svc.store.ListAccounts(); err == nil {
		for _, a := range accs {
			if strings.TrimSpace(a.Label) != "" {
				out[a.ID] = strings.TrimSpace(a.Label)
			}
		}
	}
	return out
}

func buildDockRuntimeState(groupID string, d DockContainer, mons []win.MonitorInfo, instByID map[string]runtime.Instance, accLabels map[string]string) *DockRuntimeState {
	wa := resolveDockWorkArea(d, mons)
	st := &DockRuntimeState{
		DockID:        d.ID,
		GroupID:       groupID,
		Name:          d.Name,
		IsOrigin:      true,
		Monitor:       d.Monitor,
		WorkArea:      wa,
		Preset:        normalizeDockPreset(d.Preset),
		AutoSwapFocus: d.AutoSwapFocus,
		PrimaryKeys:   append([]string(nil), d.PrimaryKeys...),
		AccountIDs:    append([]string(nil), d.AccountIDs...),
		LayoutJSON:    d.LayoutJSON,
		Active:        true,
		UpdatedAt:     time.Now().Format("2006-01-02 15:04:05"),
	}
	recomputeDockSlots(st, instByID, accLabels)
	return st
}

func recomputeDockSlots(st *DockRuntimeState, instByID map[string]runtime.Instance, accLabels map[string]string) {
	slots := make([]DockSlotState, 0, len(st.AccountIDs))
	presetItems := make(map[string]win.PresetItem, len(st.AccountIDs))

	if len(st.AccountIDs) > 0 && st.Preset != DockPresetCustom && st.WorkArea.W > 0 && st.WorkArea.H > 0 {
		if solved, err := win.SolvePresetRects(st.Preset, st.AccountIDs, st.WorkArea, st.PrimaryKeys, win.DockChrome); err == nil {
			st.Top = solved.Top
			st.Right = solved.Right
			st.CenterCols = solved.CenterCols
			for _, it := range solved.Items {
				presetItems[it.Key] = it
			}
		}
	}

	for _, accID := range st.AccountIDs {
		lbl := accID
		if name := strings.TrimSpace(accLabels[accID]); name != "" {
			lbl = name
		}
		slot := DockSlotState{
			AccountID: accID,
			Label:     lbl,
		}
		if inst, ok := instByID[accID]; ok {
			slot.PID = inst.PID
			slot.HWND = inst.HWND
			slot.Status = inst.Status
			if inst.Label != "" {
				slot.Label = inst.Label
			}
		}
		if it, ok := presetItems[accID]; ok {
			slot.Zone = it.Zone
			slot.Rect = win.WindowRect{
				X: int(it.X),
				Y: int(it.Y),
				W: int(it.W),
				H: int(it.H),
			}
		}
		slots = append(slots, slot)
	}
	st.Slots = slots
}

func resolveDockWorkArea(d DockContainer, mons []win.MonitorInfo) win.WorkArea {
	if len(mons) == 0 {
		mons = win.ListMonitors()
	}
	switch d.Monitor {
	case DockMonitorCustom:
		if d.W > 0 && d.H > 0 {
			clamped := win.ClampRectToMonitors(win.WindowRect{X: d.X, Y: d.Y, W: d.W, H: d.H}, mons)
			return win.WorkArea{X: clamped.X, Y: clamped.Y, W: clamped.W, H: clamped.H}
		}
	case DockMonitorSecondary:
		for _, m := range mons {
			if !m.Primary && m.WorkArea.W > 0 && m.WorkArea.H > 0 {
				return m.WorkArea
			}
		}
	}
	for _, m := range mons {
		if m.Primary && m.WorkArea.W > 0 && m.WorkArea.H > 0 {
			return m.WorkArea
		}
	}
	if len(mons) > 0 && mons[0].WorkArea.W > 0 && mons[0].WorkArea.H > 0 {
		return mons[0].WorkArea
	}
	return win.MonitorWorkArea()
}

func cloneDockState(st *DockRuntimeState) DockRuntimeState {
	cp := *st
	cp.PrimaryKeys = append([]string(nil), st.PrimaryKeys...)
	cp.AccountIDs = append([]string(nil), st.AccountIDs...)
	cp.Slots = append([]DockSlotState(nil), st.Slots...)
	cp.OtherDocks = append([]DockPeerSummary(nil), st.OtherDocks...)
	return cp
}

func (h *DockStateHub) populateOtherDocksLocked(target *DockRuntimeState) {
	if target == nil {
		return
	}
	others := make([]DockPeerSummary, 0, len(h.docks))
	seen := make(map[string]bool, len(h.docks))
	for _, id := range h.order {
		if id == target.DockID || seen[id] {
			continue
		}
		if st, ok := h.docks[id]; ok {
			seen[id] = true
			others = append(others, DockPeerSummary{
				DockID: st.DockID,
				Name:   st.Name,
				Count:  len(st.AccountIDs),
			})
		}
	}
	for id, st := range h.docks {
		if id == target.DockID || seen[id] {
			continue
		}
		seen[id] = true
		others = append(others, DockPeerSummary{
			DockID: st.DockID,
			Name:   st.Name,
			Count:  len(st.AccountIDs),
		})
	}
	target.OtherDocks = others
}

func removeStringItem(items []string, target string) []string {
	if len(items) == 0 {
		return nil
	}
	out := make([]string, 0, len(items))
	for _, it := range items {
		if it != target {
			out = append(out, it)
		}
	}
	return out
}

func normalizeMergeHint(zone string) string {
	switch strings.ToLower(strings.TrimSpace(zone)) {
	case "center", "top", "right":
		return strings.ToLower(strings.TrimSpace(zone))
	default:
		return strings.TrimSpace(zone)
	}
}

func resolveDetachedWorkArea(srcWA win.WorkArea, mons []win.MonitorInfo, x, y, w, h int) win.WorkArea {
	var target win.WindowRect
	if w > 0 && h > 0 {
		target = win.WindowRect{X: x, Y: y, W: w, H: h}
	} else {
		base := srcWA
		if base.W <= 0 || base.H <= 0 {
			for _, m := range mons {
				if m.Primary && m.WorkArea.W > 0 && m.WorkArea.H > 0 {
					base = m.WorkArea
					break
				}
			}
			if (base.W <= 0 || base.H <= 0) && len(mons) > 0 {
				base = mons[0].WorkArea
			}
		}
		dw := min(960, base.W)
		if dw <= 0 {
			dw = 960
		}
		dh := min(600, base.H)
		if dh <= 0 {
			dh = 600
		}
		target = win.WindowRect{
			X: base.X + 40,
			Y: base.Y + 40,
			W: dw,
			H: dh,
		}
	}
	if len(mons) > 0 {
		target = win.ClampRectToMonitors(target, mons)
	}
	return win.WorkArea{X: target.X, Y: target.Y, W: target.W, H: target.H}
}
