// @summary 运行时守护器生命周期与 DWM 监控墙交互编排
package core

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"sky-launcher/internal/platform/win"
)

// StartRuntimeTools 启动鼠标守护/后台节能守护器并注册 DWM 监控墙回调（幂等）。
func (s *Service) StartRuntimeTools() {
	s.initWallHooks()
	if s.guard != nil {
		cfg := s.runtimeGuardConfig()
		s.guard.SyncMouseGuardConfig(cfg.MouseArbiter, cfg.MouseArbiterMin)
		s.guard.Start()
	}
}

// CloseRuntimeTools 停止守护器、关闭 DWM 监控墙并清理透明保活状态与活动容器。
func (s *Service) CloseRuntimeTools() {
	s.stopWallLoop()
	if s.guard != nil {
		s.guard.Close()
	}
	win.CloseWall()
	win.CleanupWallBackgroundPreview()
	if s.dockHub != nil {
		s.dockHub.CloseAll()
	}
}

// ToggleWall 切换 DWM 监控墙开关状态，开启时启动 1 秒定时刷新循环。
func (s *Service) ToggleWall() (bool, error) {
	if win.WallOpen() {
		s.stopWallLoop()
		win.CloseWall()
		win.CleanupWallBackgroundPreview()
		return false, nil
	}
	if err := s.EnsureWallOpen(); err != nil {
		return false, err
	}
	return true, nil
}

// EnsureWallOpen 若监控墙尚未打开则打开并启动刷新循环。
func (s *Service) EnsureWallOpen() error {
	if win.WallOpen() {
		s.RefreshWall()
		return nil
	}
	s.initWallHooks()
	if err := win.OpenWall(); err != nil {
		return err
	}
	s.resetWallLayoutCache("")
	s.RefreshWall()
	s.startWallLoop()
	return nil
}

// WallOpen 返回 DWM 监控墙当前是否处于开启状态。
func (s *Service) WallOpen() bool {
	return win.WallOpen()
}

// RefreshWall 将所有存活实例同步到监控墙，并更新隐私打码与排列高亮状态。
func (s *Service) RefreshWall() {
	if !win.WallOpen() {
		return
	}
	cfg, _ := s.store.LoadConfig()
	insts := s.runtime.List()
	clients := make([]win.WallClient, 0, len(insts))
	for _, inst := range insts {
		hwnd := inst.HWND
		if hwnd == 0 && inst.PID != 0 {
			hwnd = win.FindLargestVisibleWindow(inst.PID)
		}
		if hwnd == 0 {
			continue
		}
		lbl := strings.TrimSpace(inst.Label)
		if lbl == "" {
			lbl = inst.InstanceID
		}
		if cfg.MaskTitles {
			lbl = maskWallLabel(lbl)
		}
		clients = append(clients, win.WallClient{
			Hwnd:  hwnd,
			Pid:   inst.PID,
			Label: lbl,
		})
	}
	win.WallUpdate(clients)
	win.SetWallMenuOn("mask", cfg.MaskTitles)

	s.wallMu.Lock()
	mode := s.activeWallLayout
	if mode == "" {
		mode = cfg.DefaultLayoutMode
	}
	changed := s.lastSentWallLayout != mode
	if changed {
		s.lastSentWallLayout = mode
	}
	s.wallMu.Unlock()

	if changed {
		win.SetWallLayoutMode(mode)
	}
}

func (s *Service) runtimeGuardConfig() RuntimeGuardConfig {
	cfg, err := s.store.LoadConfig()
	if err != nil {
		return RuntimeGuardConfig{MouseArbiter: true, MouseArbiterMin: 3}
	}
	return RuntimeGuardConfig{
		MouseArbiter:    cfg.MouseArbiter,
		MouseArbiterMin: cfg.MouseArbiterMin,
		IdlePowerSave:   cfg.IdlePowerSave,
		IdleCPUCap:      cfg.IdleCPUCap,
		IdleTrimSec:     cfg.IdleTrimSec,
	}
}

func (s *Service) initWallHooks() {
	s.wallHooksOnce.Do(func() {
		win.SetWallHooks(win.WallHooks{
			SavedRect: func() (x, y, w, h int, ok bool) {
				cfg, err := s.store.LoadConfig()
				if err != nil || cfg.WallW <= 0 || cfg.WallH <= 0 {
					return 0, 0, 0, 0, false
				}
				return cfg.WallX, cfg.WallY, cfg.WallW, cfg.WallH, true
			},
			RectSink: func(x, y, w, h int) {
				if err := s.store.SaveWallGeometry(x, y, w, h); err != nil {
					win.Logf("[wall] 保存监控墙几何失败: %v", err)
				}
			},
			Actions: map[string]func(){
				"tile":       func() { s.wallArrange("tile") },
				"cols":       func() { s.wallArrange("cascade:cols") },
				"rows":       func() { s.wallArrange("cascade:rows") },
				"focus":      func() { s.wallArrange("focus") },
				"cascade":    func() { s.wallArrange("cascade") },
				"full":       func() { s.wallArrange("fullscreen") },
				"fullscreen": func() { s.wallArrange("fullscreen") },
				"mask":       s.toggleMaskFromWall,
				"stopall":    s.stopAllFromWall,
			},
			StopClient: s.stopClientByPID,
			SaveTarget: s.getActiveGroup,
			SaveGroup:  s.saveGroupFromWall,
		})
	})
}

func (s *Service) startWallLoop() {
	s.wallMu.Lock()
	if s.wallStop != nil {
		close(s.wallStop)
	}
	stopCh := make(chan struct{})
	s.wallStop = stopCh
	s.wallMu.Unlock()

	go func() {
		ticker := time.NewTicker(1 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-stopCh:
				return
			case <-ticker.C:
				if !win.WallOpen() {
					s.stopWallLoop()
					return
				}
				s.RefreshWall()
			}
		}
	}()
}

func (s *Service) stopWallLoop() {
	s.wallMu.Lock()
	if s.wallStop != nil {
		close(s.wallStop)
		s.wallStop = nil
	}
	s.wallMu.Unlock()
}

func (s *Service) setActiveWallLayout(mode string) {
	s.wallMu.Lock()
	s.activeWallLayout = mode
	changed := mode != "" && s.lastSentWallLayout != mode
	if changed {
		s.lastSentWallLayout = mode
	}
	s.wallMu.Unlock()
	if changed && win.WallOpen() {
		win.SetWallLayoutMode(mode)
	}
}

func (s *Service) resetWallLayoutCache(defaultMode string) {
	s.wallMu.Lock()
	if defaultMode != "" {
		s.activeWallLayout = defaultMode
	}
	s.lastSentWallLayout = ""
	s.wallMu.Unlock()
}

func (s *Service) wallArrange(mode string) {
	res, err := s.ArrangeInstances(mode, 0, 0, nil)
	if err != nil {
		win.Logf("[wall] 快捷排列失败 (%s): %v", mode, err)
		return
	}
	if res.Feasible && mode != "" {
		s.setActiveWallLayout(mode)
	} else {
		s.setActiveWallLayout(res.Mode)
	}
}

func (s *Service) toggleMaskFromWall() {
	cfg, err := s.store.LoadConfig()
	if err != nil {
		return
	}
	cfg.MaskTitles = !cfg.MaskTitles
	if _, err := s.SaveConfig(cfg); err != nil {
		win.Logf("[wall] 切换隐私打码失败: %v", err)
	}
}

func (s *Service) stopAllFromWall() {
	insts := s.runtime.List()
	for _, inst := range insts {
		if err := s.StopInstance(context.Background(), inst.InstanceID); err != nil {
			win.Logf("[wall] 停止实例 %s 失败: %v", inst.InstanceID, err)
		}
	}
	s.RefreshWall()
}

func (s *Service) stopClientByPID(pid uint32) {
	if pid == 0 {
		return
	}
	for _, inst := range s.runtime.List() {
		if inst.PID == pid {
			if err := s.StopInstance(context.Background(), inst.InstanceID); err != nil {
				win.Logf("[wall] 停止客户端 pid=%d 失败: %v", pid, err)
			}
			return
		}
	}
	if s.guard != nil {
		s.guard.ForgetPID(pid)
	}
	_ = win.StopProcess(pid)
	s.RefreshWall()
}

func (s *Service) saveGroupFromWall(asNew bool, expectedID string) (string, error) {
	cfg, _ := s.store.LoadConfig()
	en := cfg.Locale != "" && !strings.HasPrefix(strings.ToLower(cfg.Locale), "zh")

	captured, err := s.CaptureRunningRects()
	if err != nil {
		return "", err
	}
	if len(captured.Rects) == 0 {
		if en {
			return "", errors.New("no visible game windows available to save")
		}
		return "", errors.New("当前没有可保存的可见游戏窗口")
	}

	slots := make([]GroupSlot, 0, len(captured.Rects))
	allFull := true
	for _, r := range captured.Rects {
		if !r.Fullscreen {
			allFull = false
		}
		slots = append(slots, GroupSlot{
			AccountID: r.AccountID,
			Enabled:   true,
			HasRect:   !r.Fullscreen && r.W > 0 && r.H > 0,
			X:         r.X,
			Y:         r.Y,
			W:         r.W,
			H:         r.H,
			ZOrder:    r.ZOrder,
		})
	}

	mode := GroupModeFree
	if allFull {
		mode = GroupModeFullscreen
	}

	var group LaunchGroup
	if !asNew && strings.TrimSpace(expectedID) != "" {
		existing, gErr := s.store.GetGroup(expectedID)
		if gErr == nil {
			group = existing
		}
	}
	if group.ID == "" {
		prefix := "快速编组 "
		if en {
			prefix = "Quick Group "
		}
		group.Name = prefix + time.Now().Format("15:04")
		group.SmallWindow = cfg.SmallWindow
		group.AutoWall = true
		group.AutoEnter = cfg.AutoEnter
	}
	group.Mode = mode
	group.LayoutMode = cfg.DefaultLayoutMode
	group.ScreenW = captured.ScreenW
	group.ScreenH = captured.ScreenH
	group.Slots = slots

	saved, err := s.SaveGroup(group)
	if err != nil {
		return "", err
	}
	s.setActiveGroup(saved.ID, saved.Name)
	if en {
		return fmt.Sprintf("Saved group \"%s\" (%d windows)", saved.Name, len(saved.Slots)), nil
	}
	return fmt.Sprintf("已保存启动组「%s」（%d 个窗口）", saved.Name, len(saved.Slots)), nil
}

func maskWallLabel(label string) string {
	if at := strings.IndexByte(label, '@'); at > 0 && at < len(label)-1 && !strings.ContainsAny(label, " \t") && strings.Contains(label[at+1:], ".") {
		return maskHeadRunes(label[:at]) + label[at:]
	}
	return maskHeadRunes(label)
}

func maskHeadRunes(s string) string {
	runes := []rune(s)
	if len(runes) <= 1 {
		return "***"
	}
	return string(runes[:1]) + "***"
}
