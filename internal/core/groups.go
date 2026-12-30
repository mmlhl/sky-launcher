// @summary 减负版多开启动组与多容器配置持久化（支持自由窗、多容器与全屏模式）
package core

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"sky-launcher/internal/runtime"
)

const (
	GroupModeDock       = "dock"
	GroupModeFree       = "free"
	GroupModeFullscreen = "fullscreen"

	LayoutModeTile    = "tile"
	LayoutModeFocus   = "focus"
	LayoutModeCascade = "cascade"

	DockMonitorPrimary   = "primary"
	DockMonitorSecondary = "secondary"
	DockMonitorCustom    = "custom"

	DockPresetGrid   = "grid"
	DockPresetAuto   = "auto"
	DockPresetTop    = "top"
	DockPresetRight  = "right"
	DockPresetDual   = "dual"
	DockPresetCustom = "custom"

	maxDockLayoutJSONBytes = 64 * 1024
)

// DockContainer 描述停靠容器模式下的单个多开容器布局与绑定账号。
type DockContainer struct {
	ID            string   `json:"id"`
	Name          string   `json:"name"`
	Monitor       string   `json:"monitor"`
	X             int      `json:"x,omitempty"`
	Y             int      `json:"y,omitempty"`
	W             int      `json:"w,omitempty"`
	H             int      `json:"h,omitempty"`
	Preset        string   `json:"preset"`
	AutoSwapFocus bool     `json:"auto_swap_focus"`
	PrimaryKeys   []string `json:"primary_keys,omitempty"`
	AccountIDs    []string `json:"account_ids"`
	LayoutJSON    string   `json:"layout_json,omitempty"`
}

// GroupSlot 描述启动组内单个账号槽位及可选的独立覆盖参数与自由窗几何信息。
type GroupSlot struct {
	AccountID   string `json:"account_id"`
	Enabled     bool   `json:"enabled"`
	DisplayMode string `json:"display_mode,omitempty"`
	QualityMode string `json:"quality_mode,omitempty"`
	QualityFps  int    `json:"quality_fps,omitempty"`
	AutoEnter   *bool  `json:"auto_enter,omitempty"`
	HasRect     bool   `json:"has_rect,omitempty"`
	X           int    `json:"x,omitempty"`
	Y           int    `json:"y,omitempty"`
	W           int    `json:"w,omitempty"`
	H           int    `json:"h,omitempty"`
	ZOrder      int    `json:"z_order,omitempty"`
}

// LaunchGroup 描述减负版多开启动组配置（支持停靠容器、自由窗与全屏模式）。
type LaunchGroup struct {
	ID          string          `json:"id"`
	Name        string          `json:"name"`
	Mode        string          `json:"mode"`
	LayoutMode  string          `json:"layout_mode"`
	SmallWindow bool            `json:"small_window"`
	StopFirst   bool            `json:"stop_first"`
	AutoWall    bool            `json:"auto_wall"`
	DisplayMode string          `json:"display_mode,omitempty"`
	QualityMode string          `json:"quality_mode,omitempty"`
	QualityFps  int             `json:"quality_fps,omitempty"`
	AutoEnter   bool            `json:"auto_enter"`
	ScreenW     int             `json:"screen_w,omitempty"`
	ScreenH     int             `json:"screen_h,omitempty"`
	Slots       []GroupSlot     `json:"slots"`
	Docks       []DockContainer `json:"docks,omitempty"`
	CreatedAt   string          `json:"created_at"`
	UpdatedAt   string          `json:"updated_at"`
}

// ListGroups 读取并返回全部已保存的启动组列表。
func (s *Store) ListGroups() ([]LaunchGroup, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.readGroupsLocked()
}

// GetGroup 按 ID 查询单个启动组配置。
func (s *Store) GetGroup(id string) (LaunchGroup, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return LaunchGroup{}, errors.New("启动组 ID 不能为空")
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	list, err := s.readGroupsLocked()
	if err != nil {
		return LaunchGroup{}, err
	}
	for _, g := range list {
		if g.ID == id {
			return g, nil
		}
	}
	return LaunchGroup{}, fmt.Errorf("未找到启动组: %s", id)
}

// SaveGroup 校验、规范化并持久化启动组配置（ID 为空时自动生成，并维护创建/更新时间）。
func (s *Store) SaveGroup(g LaunchGroup) (LaunchGroup, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	list, err := s.readGroupsLocked()
	if err != nil {
		return LaunchGroup{}, err
	}

	norm, err := normalizeLaunchGroup(g, list)
	if err != nil {
		return LaunchGroup{}, err
	}

	now := time.Now().Format("2006-01-02 15:04:05")
	idx := -1
	for i := range list {
		if list[i].ID == norm.ID {
			idx = i
			break
		}
	}
	if idx >= 0 {
		if list[idx].CreatedAt != "" {
			norm.CreatedAt = list[idx].CreatedAt
		} else if norm.CreatedAt == "" {
			norm.CreatedAt = now
		}
		norm.UpdatedAt = now
		list[idx] = norm
	} else {
		if norm.CreatedAt == "" {
			norm.CreatedAt = now
		}
		norm.UpdatedAt = now
		list = append(list, norm)
	}

	if err := s.writeGroupsLocked(list); err != nil {
		return LaunchGroup{}, err
	}
	return norm, nil
}

// DeleteGroup 按 ID 删除指定启动组。
func (s *Store) DeleteGroup(id string) error {
	id = strings.TrimSpace(id)
	if id == "" {
		return errors.New("启动组 ID 不能为空")
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	list, err := s.readGroupsLocked()
	if err != nil {
		return err
	}
	out := make([]LaunchGroup, 0, len(list))
	for _, g := range list {
		if g.ID != id {
			out = append(out, g)
		}
	}
	return s.writeGroupsLocked(out)
}

// DockConfigPatch 描述对启动组内单个停靠容器配置的可选局部更新。
type DockConfigPatch struct {
	Preset        string
	LayoutJSON    string
	HasLayoutJSON bool
	AutoSwapFocus *bool
	PrimaryKeys   *[]string
	AccountIDs    *[]string
	HasRect       bool
	X             int
	Y             int
	W             int
	H             int
}

// UpdateDockLayout 实时更新指定启动组内某停靠容器的预设与自定义布局 JSON（支持容器内拖拽缩放回写）。
func (s *Store) UpdateDockLayout(groupID, dockID, preset, layoutJSON string) (LaunchGroup, error) {
	return s.UpdateDockConfig(groupID, dockID, DockConfigPatch{
		Preset:        preset,
		LayoutJSON:    layoutJSON,
		HasLayoutJSON: true,
	})
}

// UpdateDockConfig 局部更新指定启动组内某停靠容器的预设、布局 JSON、自动主副切换与主位账号列表。
func (s *Store) UpdateDockConfig(groupID, dockID string, patch DockConfigPatch) (LaunchGroup, error) {
	groupID = strings.TrimSpace(groupID)
	dockID = strings.TrimSpace(dockID)
	if groupID == "" || dockID == "" {
		return LaunchGroup{}, errors.New("启动组 ID 与容器 ID 不能为空")
	}
	layoutJSON := strings.TrimSpace(patch.LayoutJSON)
	if patch.HasLayoutJSON && len(layoutJSON) > maxDockLayoutJSONBytes {
		return LaunchGroup{}, fmt.Errorf("容器布局 JSON 超过 %d 字节上限", maxDockLayoutJSONBytes)
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	list, err := s.readGroupsLocked()
	if err != nil {
		return LaunchGroup{}, err
	}
	for gi := range list {
		if list[gi].ID != groupID {
			continue
		}
		for di := range list[gi].Docks {
			if list[gi].Docks[di].ID != dockID {
				continue
			}
			if trimmedPreset := strings.TrimSpace(patch.Preset); trimmedPreset != "" {
				list[gi].Docks[di].Preset = normalizeDockPreset(trimmedPreset)
			} else if list[gi].Docks[di].Preset == "" {
				list[gi].Docks[di].Preset = DockPresetGrid
			}
			if patch.HasLayoutJSON {
				list[gi].Docks[di].LayoutJSON = layoutJSON
			}
			if patch.AutoSwapFocus != nil {
				list[gi].Docks[di].AutoSwapFocus = *patch.AutoSwapFocus
			}
			if patch.PrimaryKeys != nil {
				list[gi].Docks[di].PrimaryKeys = dedupeNonEmptyStrings(*patch.PrimaryKeys)
			}
			if patch.AccountIDs != nil {
				nextAccs := dedupeNonEmptyStrings(*patch.AccountIDs)
				list[gi].Docks[di].AccountIDs = nextAccs
				// 合并容器后，从同组其它容器中摘除已迁入当前容器的账号，并清理因此变空的旧容器。
				moved := make(map[string]bool, len(nextAccs))
				for _, id := range nextAccs {
					moved[id] = true
				}
				filtered := make([]DockContainer, 0, len(list[gi].Docks))
				for oi := range list[gi].Docks {
					if oi == di {
						filtered = append(filtered, list[gi].Docks[oi])
						continue
					}
					other := list[gi].Docks[oi]
					kept := make([]string, 0, len(other.AccountIDs))
					for _, id := range other.AccountIDs {
						if !moved[id] {
							kept = append(kept, id)
						}
					}
					if len(kept) == 0 {
						continue
					}
					other.AccountIDs = kept
					filtered = append(filtered, other)
				}
				list[gi].Docks = filtered
				// 更新 di 指向当前容器以便下方继续写入坐标。
				for ni := range list[gi].Docks {
					if list[gi].Docks[ni].ID == dockID {
						di = ni
						break
					}
				}
			}
			if patch.HasRect && patch.W >= 320 && patch.H >= 240 {
				list[gi].Docks[di].Monitor = DockMonitorCustom
				list[gi].Docks[di].X = patch.X
				list[gi].Docks[di].Y = patch.Y
				list[gi].Docks[di].W = patch.W
				list[gi].Docks[di].H = patch.H
			}
			list[gi].UpdatedAt = time.Now().Format("2006-01-02 15:04:05")
			if err := s.writeGroupsLocked(list); err != nil {
				return LaunchGroup{}, err
			}
			return list[gi], nil
		}
		return LaunchGroup{}, fmt.Errorf("未找到启动组 %s 下的容器: %s", groupID, dockID)
	}
	return LaunchGroup{}, fmt.Errorf("未找到启动组: %s", groupID)
}

// ReplaceGroupDocks 整体替换指定启动组的停靠容器列表（用于拆出分窗或合并容器后保存整组容器布局与位置）。
func (s *Store) ReplaceGroupDocks(groupID string, docks []DockContainer) (LaunchGroup, error) {
	groupID = strings.TrimSpace(groupID)
	if groupID == "" {
		return LaunchGroup{}, errors.New("启动组 ID 不能为空")
	}
	normDocks, err := normalizeDockContainers(docks)
	if err != nil {
		return LaunchGroup{}, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	list, err := s.readGroupsLocked()
	if err != nil {
		return LaunchGroup{}, err
	}
	for gi := range list {
		if list[gi].ID != groupID {
			continue
		}
		list[gi].Docks = normDocks
		list[gi].UpdatedAt = time.Now().Format("2006-01-02 15:04:05")
		if err := s.writeGroupsLocked(list); err != nil {
			return LaunchGroup{}, err
		}
		return list[gi], nil
	}
	return LaunchGroup{}, fmt.Errorf("未找到启动组: %s", groupID)
}

func (s *Store) groupsFilePath() string {
	return filepath.Join(s.baseDir, "groups.json")
}

func (s *Store) readGroupsLocked() ([]LaunchGroup, error) {
	raw, err := os.ReadFile(s.groupsFilePath())
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return []LaunchGroup{}, nil
		}
		return nil, err
	}
	var list []LaunchGroup
	if err := json.Unmarshal(raw, &list); err != nil {
		return nil, err
	}
	if list == nil {
		list = []LaunchGroup{}
	}
	return list, nil
}

func (s *Store) writeGroupsLocked(list []LaunchGroup) error {
	if list == nil {
		list = []LaunchGroup{}
	}
	raw, err := json.MarshalIndent(list, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(s.groupsFilePath(), raw, 0o600)
}

func normalizeLaunchGroup(g LaunchGroup, existing []LaunchGroup) (LaunchGroup, error) {
	g.Name = trimRunes(strings.TrimSpace(g.Name), 64)
	if g.Name == "" {
		return LaunchGroup{}, errors.New("启动组名称不能为空")
	}

	g.ID = strings.TrimSpace(g.ID)
	if g.ID == "" {
		g.ID = generateUniqueGroupID(existing)
	}

	g.DisplayMode = strings.TrimSpace(g.DisplayMode)
	g.QualityMode = runtime.NormalizeQualityMode(g.QualityMode)
	if g.QualityFps < 0 {
		g.QualityFps = 0
	}
	if g.ScreenW < 0 {
		g.ScreenW = 0
	}
	if g.ScreenH < 0 {
		g.ScreenH = 0
	}

	g.Slots = normalizeGroupSlots(g.Slots)

	docks, err := normalizeDockContainers(g.Docks)
	if err != nil {
		return LaunchGroup{}, err
	}
	g.Docks = docks

	g.Mode = normalizeGroupMode(g.Mode, len(g.Docks) > 0)
	g.LayoutMode = normalizeGroupLayoutMode(g.LayoutMode)
	return g, nil
}

func normalizeGroupMode(mode string, hasDocks bool) string {
	switch strings.TrimSpace(mode) {
	case GroupModeDock, GroupModeFree, GroupModeFullscreen:
		return strings.TrimSpace(mode)
	default:
		if hasDocks {
			return GroupModeDock
		}
		return GroupModeFree
	}
}

func normalizeGroupLayoutMode(mode string) string {
	switch strings.TrimSpace(mode) {
	case LayoutModeTile, LayoutModeFocus, LayoutModeCascade:
		return strings.TrimSpace(mode)
	default:
		return LayoutModeTile
	}
}

func normalizeDockMonitor(monitor string) string {
	switch strings.TrimSpace(monitor) {
	case DockMonitorPrimary, DockMonitorSecondary, DockMonitorCustom:
		return strings.TrimSpace(monitor)
	default:
		return DockMonitorPrimary
	}
}

func normalizeDockPreset(preset string) string {
	switch strings.TrimSpace(preset) {
	case DockPresetGrid, DockPresetAuto, DockPresetTop, DockPresetRight, DockPresetDual, DockPresetCustom:
		return strings.TrimSpace(preset)
	default:
		return DockPresetGrid
	}
}

func normalizeGroupSlots(slots []GroupSlot) []GroupSlot {
	out := make([]GroupSlot, 0, len(slots))
	seen := make(map[string]bool, len(slots))
	for _, slot := range slots {
		slot.AccountID = strings.TrimSpace(slot.AccountID)
		if slot.AccountID == "" || seen[slot.AccountID] {
			continue
		}
		seen[slot.AccountID] = true
		slot.DisplayMode = strings.TrimSpace(slot.DisplayMode)
		slot.QualityMode = runtime.NormalizeQualityMode(slot.QualityMode)
		if slot.QualityFps < 0 {
			slot.QualityFps = 0
		}
		if slot.AutoEnter != nil {
			v := *slot.AutoEnter
			slot.AutoEnter = &v
		}
		if !slot.HasRect {
			slot.X, slot.Y, slot.W, slot.H = 0, 0, 0, 0
		} else {
			if slot.W < 0 {
				slot.W = 0
			}
			if slot.H < 0 {
				slot.H = 0
			}
		}
		out = append(out, slot)
	}
	return out
}

func normalizeDockContainers(docks []DockContainer) ([]DockContainer, error) {
	if len(docks) == 0 {
		return nil, nil
	}
	out := make([]DockContainer, 0, len(docks))
	seenIDs := make(map[string]bool, len(docks))
	for i, d := range docks {
		d.ID = strings.TrimSpace(d.ID)
		for d.ID == "" || seenIDs[d.ID] {
			d.ID = "dock-" + randomHexID(6)
		}
		seenIDs[d.ID] = true

		d.Name = trimRunes(strings.TrimSpace(d.Name), 48)
		if d.Name == "" {
			d.Name = fmt.Sprintf("容器 %d", i+1)
		}
		d.Monitor = normalizeDockMonitor(d.Monitor)
		d.Preset = normalizeDockPreset(d.Preset)
		if d.W < 0 {
			d.W = 0
		}
		if d.H < 0 {
			d.H = 0
		}
		d.PrimaryKeys = dedupeNonEmptyStrings(d.PrimaryKeys)
		d.AccountIDs = dedupeNonEmptyStrings(d.AccountIDs)
		d.LayoutJSON = strings.TrimSpace(d.LayoutJSON)
		if len(d.LayoutJSON) > maxDockLayoutJSONBytes {
			return nil, fmt.Errorf("容器 %s 的 layout_json 超过 %d 字节上限", d.Name, maxDockLayoutJSONBytes)
		}
		out = append(out, d)
	}
	return out, nil
}

func dedupeNonEmptyStrings(items []string) []string {
	out := make([]string, 0, len(items))
	seen := make(map[string]bool, len(items))
	for _, item := range items {
		clean := strings.TrimSpace(item)
		if clean == "" || seen[clean] {
			continue
		}
		seen[clean] = true
		out = append(out, clean)
	}
	return out
}

func generateUniqueGroupID(existing []LaunchGroup) string {
	used := make(map[string]bool, len(existing))
	for _, g := range existing {
		used[g.ID] = true
	}
	for {
		id := "grp-" + randomHexID(6)
		if !used[id] {
			return id
		}
	}
}

func randomHexID(byteLen int) string {
	buf := make([]byte, byteLen)
	if _, err := rand.Read(buf); err != nil {
		return fmt.Sprintf("%x", time.Now().UnixNano())
	}
	return hex.EncodeToString(buf)
}
