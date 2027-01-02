// @summary 多容器 WebView2 子进程托管：启动参数拼装、关闭、活跃枚举与退出回调
package win

import (
	"errors"
	"fmt"
	"os/exec"
	"sort"
	"sync"
)

// WebDockSpec 描述一个独立 WebView2 容器子进程的启动参数。
type WebDockSpec struct {
	ID      string
	Name    string
	URL     string
	DataDir string
	X, Y    int
	W, H    int
}

// WebDockSupervisor 管理本进程拉起的全部 WebView2 容器子进程。
type WebDockSupervisor struct {
	mu      sync.Mutex
	exePath string
	onExit  func(dockID string)
	procs   map[string]*exec.Cmd
}

var (
	dockProcRegistryMu sync.Mutex
	dockProcRegistry   = map[*exec.Cmd]uint32{}
)

// IsWebDockProcessPID 判断指定 PID 是否属于当前托管中的任意 WebView2 容器子进程。
func IsWebDockProcessPID(pid uint32) bool {
	if pid == 0 {
		return false
	}
	dockProcRegistryMu.Lock()
	defer dockProcRegistryMu.Unlock()
	for _, p := range dockProcRegistry {
		if p == pid {
			return true
		}
	}
	return false
}

// NewWebDockSupervisor 创建容器子进程托管器；onExit 在任一子进程退出后收到对应 dockID。
func NewWebDockSupervisor(exePath string, onExit func(dockID string)) *WebDockSupervisor {
	return &WebDockSupervisor{
		exePath: exePath,
		onExit:  onExit,
		procs:   make(map[string]*exec.Cmd),
	}
}

// LaunchDock 拉起（或重启）指定 ID 的容器子进程。
// 参数严格使用 --dock-window --dock-id --dock-title --dock-url --dock-data --dock-rect 协议。
func (s *WebDockSupervisor) LaunchDock(spec WebDockSpec) error {
	if s == nil {
		return errors.New("WebDockSupervisor 为空")
	}
	if spec.ID == "" || spec.URL == "" {
		return errors.New("LaunchDock 缺少 ID 或 URL")
	}
	if s.exePath == "" {
		return errors.New("LaunchDock 缺少可执行文件路径")
	}

	args := []string{
		"--dock-window",
		"--dock-id", spec.ID,
		"--dock-title", spec.Name,
		"--dock-url", spec.URL,
		"--dock-data", spec.DataDir,
		"--dock-rect", fmt.Sprintf("%d,%d,%d,%d", spec.X, spec.Y, spec.W, spec.H),
	}

	// 同 ID 重启前先结束旧进程，避免两个容器窗口并存。
	s.CloseDock(spec.ID)

	cmd := exec.Command(s.exePath, args...)
	// 不设置 HideWindow：容器进程需正常创建可见的 WebView2 窗口。
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("启动容器子进程失败: %w", err)
	}

	s.mu.Lock()
	if s.procs == nil {
		s.procs = make(map[string]*exec.Cmd)
	}
	s.procs[spec.ID] = cmd
	s.mu.Unlock()
	if cmd.Process != nil && cmd.Process.Pid > 0 {
		dockProcRegistryMu.Lock()
		dockProcRegistry[cmd] = uint32(cmd.Process.Pid)
		dockProcRegistryMu.Unlock()
	}

	go func(id string, c *exec.Cmd) {
		_ = c.Wait()
		dockProcRegistryMu.Lock()
		delete(dockProcRegistry, c)
		dockProcRegistryMu.Unlock()
		s.mu.Lock()
		wasCurrent := s.procs[id] == c
		if wasCurrent {
			delete(s.procs, id)
		}
		s.mu.Unlock()
		// 仅当前活跃句柄退出时才通知上层，避免同 ID 重启容器时旧进程退出误删新容器状态。
		if wasCurrent && s.onExit != nil {
			s.onExit(id)
		}
	}(spec.ID, cmd)

	return nil
}

// CloseDock 结束指定 ID 的容器子进程并从托管表移除。
func (s *WebDockSupervisor) CloseDock(id string) {
	if s == nil || id == "" {
		return
	}
	s.mu.Lock()
	cmd := s.procs[id]
	delete(s.procs, id)
	s.mu.Unlock()

	if cmd != nil {
		dockProcRegistryMu.Lock()
		delete(dockProcRegistry, cmd)
		dockProcRegistryMu.Unlock()
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
	}
}

// CloseAll 结束所有正在托管的容器子进程。
func (s *WebDockSupervisor) CloseAll() {
	if s == nil {
		return
	}
	s.mu.Lock()
	cmds := make([]*exec.Cmd, 0, len(s.procs))
	for id, cmd := range s.procs {
		cmds = append(cmds, cmd)
		delete(s.procs, id)
	}
	s.mu.Unlock()

	dockProcRegistryMu.Lock()
	for _, cmd := range cmds {
		delete(dockProcRegistry, cmd)
	}
	dockProcRegistryMu.Unlock()
	for _, cmd := range cmds {
		if cmd != nil && cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
	}
}

// ActiveIDs 返回当前仍在托管表中的容器 ID（按字典序排列）。
func (s *WebDockSupervisor) ActiveIDs() []string {
	if s == nil {
		return []string{}
	}
	s.mu.Lock()
	ids := make([]string, 0, len(s.procs))
	for id := range s.procs {
		ids = append(ids, id)
	}
	s.mu.Unlock()
	sort.Strings(ids)
	return ids
}

// WindowRect 实测指定容器子进程当前可见主窗口的物理像素矩形（最小化或未就绪时返回 false）。
func (s *WebDockSupervisor) WindowRect(id string) (WindowRect, bool) {
	if s == nil || id == "" {
		return WindowRect{}, false
	}
	s.mu.Lock()
	cmd := s.procs[id]
	s.mu.Unlock()
	if cmd == nil || cmd.Process == nil || cmd.Process.Pid <= 0 {
		return WindowRect{}, false
	}
	h := FindLargestVisibleWindow(uint32(cmd.Process.Pid))
	if h == 0 {
		return WindowRect{}, false
	}
	px := enterPhysicalPixels()
	defer px.restore()
	if iconic, _, _ := procIsIconic.Call(h); iconic != 0 {
		return WindowRect{}, false
	}
	r, ok := getWindowRect(h)
	if !ok {
		return WindowRect{}, false
	}
	w, hgt := int(r.Right-r.Left), int(r.Bottom-r.Top)
	if w < 320 || hgt < 240 {
		return WindowRect{}, false
	}
	return WindowRect{X: int(r.Left), Y: int(r.Top), W: w, H: hgt}, true
}
