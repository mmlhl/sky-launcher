// @summary 后台鼠标防锁仲裁器与事件瞬时唤醒型后台节能调度器
package core

import (
	"sync"
	"time"

	"sky-launcher/internal/platform/win"
	"sky-launcher/internal/runtime"
)

const (
	mouseArbiterPollInterval = 1 * time.Second
	mouseArbiterSampleCount  = 4
	mouseArbiterSampleStepMs = 90
	mouseArbiterLockRadiusPx = 8
	mouseArbiterFgGrace      = 2 * time.Second
	mouseArbiterCooldown     = 5 * time.Second

	powerSaverSweepInterval = 3 * time.Second
	powerSaverWarmupAge     = 45 * time.Second
)

// RuntimeGuardConfig 描述后台鼠标仲裁器与节能调度器的运行配置快照。
type RuntimeGuardConfig struct {
	MouseArbiter    bool `json:"mouse_arbiter"`
	MouseArbiterMin int  `json:"mouse_arbiter_min"`
	IdlePowerSave   bool `json:"idle_power_save"`
	IdleCPUCap      int  `json:"idle_cpu_cap"`
	IdleTrimSec     int  `json:"idle_trim_sec"`
}

type fgFocusEvent struct {
	hwnd uintptr
	pid  uint32
	at   time.Time
}

// RuntimeGuard 复用单一系统焦点钩子，协调鼠标防锁仲裁与后台游戏节能/瞬时唤醒。
type RuntimeGuard struct {
	listFn func() []runtime.Instance
	cfgFn  func() RuntimeGuardConfig

	mu           sync.Mutex
	started      bool
	closed       bool
	stopCh       chan struct{}
	fgEventCh    chan fgFocusEvent
	wg           sync.WaitGroup
	armedUntil   time.Time
	lastFgAt     map[uint32]time.Time
	lastNotifyAt map[uintptr]time.Time
	throttled    map[uint32]bool
	jobs         map[uint32]*win.CPUJob
	jobCaps      map[uint32]int
	jobFailed    map[uint32]bool
	lastTrimAt   map[uint32]time.Time
}

// NewRuntimeGuard 创建由 Service 持有、可安全启停的运行时守护器。
func NewRuntimeGuard(listFn func() []runtime.Instance, cfgFn func() RuntimeGuardConfig) *RuntimeGuard {
	if listFn == nil {
		listFn = func() []runtime.Instance { return nil }
	}
	if cfgFn == nil {
		cfgFn = func() RuntimeGuardConfig { return RuntimeGuardConfig{} }
	}
	return &RuntimeGuard{
		listFn:       listFn,
		cfgFn:        cfgFn,
		stopCh:       make(chan struct{}),
		fgEventCh:    make(chan fgFocusEvent, 64),
		lastFgAt:     make(map[uint32]time.Time),
		lastNotifyAt: make(map[uintptr]time.Time),
		throttled:    make(map[uint32]bool),
		jobs:         make(map[uint32]*win.CPUJob),
		jobCaps:      make(map[uint32]int),
		jobFailed:    make(map[uint32]bool),
		lastTrimAt:   make(map[uint32]time.Time),
	}
}

// Start 启动单一共享焦点钩子与后台仲裁/节能循环（幂等）。
func (g *RuntimeGuard) Start() {
	g.mu.Lock()
	if g.started || g.closed {
		g.mu.Unlock()
		return
	}
	g.started = true
	g.mu.Unlock()

	win.StartFocusWatch(g.onFocusEvent)

	g.wg.Add(3)
	go g.runFocusWorker()
	go g.runMouseArbiterLoop()
	go g.runPowerSaverLoop()
}

// ArmMouseArbiter 在多开启动后激活鼠标仲裁器持续指定分钟数。
func (g *RuntimeGuard) ArmMouseArbiter(minutes int) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if minutes <= 0 {
		g.armedUntil = time.Time{}
		return
	}
	g.armedUntil = time.Now().Add(time.Duration(minutes) * time.Minute)
}

// ForgetPID 立即恢复并清理已停止或被接管退出实例的后台限速与状态记录。
func (g *RuntimeGuard) ForgetPID(pid uint32) {
	if pid == 0 {
		return
	}
	g.mu.Lock()
	wasThrottled := g.throttled[pid]
	job := g.jobs[pid]
	delete(g.throttled, pid)
	delete(g.jobs, pid)
	delete(g.jobCaps, pid)
	delete(g.jobFailed, pid)
	delete(g.lastTrimAt, pid)
	delete(g.lastFgAt, pid)
	g.mu.Unlock()

	if wasThrottled {
		_ = win.SetBackgroundMode(pid, false)
	}
	if job != nil {
		_ = job.SetCap(0)
		job.Close()
	}
}

// Close 停止全部后台协程，恢复被节能降速的进程并释放 Job Object 句柄。
func (g *RuntimeGuard) Close() {
	g.mu.Lock()
	if g.closed {
		g.mu.Unlock()
		return
	}
	g.closed = true
	wasStarted := g.started
	close(g.stopCh)
	g.mu.Unlock()

	if wasStarted {
		g.wg.Wait()
	}

	g.mu.Lock()
	throttledPIDs := make([]uint32, 0, len(g.throttled))
	for pid, active := range g.throttled {
		if active {
			throttledPIDs = append(throttledPIDs, pid)
		}
	}
	jobs := make([]*win.CPUJob, 0, len(g.jobs))
	for _, job := range g.jobs {
		if job != nil {
			jobs = append(jobs, job)
		}
	}
	g.throttled = make(map[uint32]bool)
	g.jobs = make(map[uint32]*win.CPUJob)
	g.jobCaps = make(map[uint32]int)
	g.jobFailed = make(map[uint32]bool)
	g.lastTrimAt = make(map[uint32]time.Time)
	g.lastFgAt = make(map[uint32]time.Time)
	g.lastNotifyAt = make(map[uintptr]time.Time)
	g.mu.Unlock()

	for _, pid := range throttledPIDs {
		_ = win.SetBackgroundMode(pid, false)
	}
	for _, job := range jobs {
		_ = job.SetCap(0)
		job.Close()
	}
}

// onFocusEvent 运行在 WinEventHook 线程内，仅做轻量过滤并投递至异步队列。
func (g *RuntimeGuard) onFocusEvent(event uint32, root, pid uintptr) {
	if event != win.EvSystemForeground || pid == 0 {
		return
	}
	select {
	case <-g.stopCh:
		return
	default:
	}
	select {
	case g.fgEventCh <- fgFocusEvent{hwnd: root, pid: uint32(pid), at: time.Now()}:
	default:
	}
}

func (g *RuntimeGuard) runFocusWorker() {
	defer g.wg.Done()
	for {
		select {
		case <-g.stopCh:
			return
		case ev := <-g.fgEventCh:
			g.handleForegroundEvent(ev)
		}
	}
}

func (g *RuntimeGuard) handleForegroundEvent(ev fgFocusEvent) {
	if isIgnoredControlProcess(ev.pid) {
		g.restoreAllThrottled()
		return
	}

	insts := g.listFn()
	if !containsManagedPID(insts, ev.pid) {
		return
	}

	// 1. 节能模式瞬时唤醒：切回任意受管 Sky.exe 前台时 0ms 解除后台模式与 CPU 上限。
	g.restorePID(ev.pid)

	// 2. 鼠标防锁仲裁：记录本次前台时间并向其余后台 Sky 窗口补发失活通知。
	cfg := g.cfgFn()
	if !cfg.MouseArbiter {
		return
	}
	if !g.isMouseArbiterArmed(ev.at) && len(insts) < 2 {
		return
	}

	g.mu.Lock()
	g.lastFgAt[ev.pid] = ev.at
	g.mu.Unlock()

	if len(insts) < 2 {
		return
	}
	for _, inst := range insts {
		if inst.PID == 0 || inst.PID == ev.pid {
			continue
		}
		hwnd := resolveInstanceHWND(inst)
		if hwnd == 0 {
			continue
		}
		win.NotifyInactive(hwnd)
		g.mu.Lock()
		g.lastNotifyAt[hwnd] = ev.at
		g.mu.Unlock()
	}
}

func (g *RuntimeGuard) runMouseArbiterLoop() {
	defer g.wg.Done()
	ticker := time.NewTicker(mouseArbiterPollInterval)
	defer ticker.Stop()

	for {
		select {
		case <-g.stopCh:
			return
		case <-ticker.C:
			g.sweepMouseArbiter()
		}
	}
}

func (g *RuntimeGuard) sweepMouseArbiter() {
	now := time.Now()
	cfg := g.cfgFn()
	if !cfg.MouseArbiter || !g.isMouseArbiterArmed(now) {
		return
	}
	insts := g.listFn()
	if len(insts) < 2 {
		return
	}

	fgHWND, fgPID := win.ForegroundWindow()
	if isIgnoredControlProcess(fgPID) {
		return
	}

	type candidate struct {
		pid  uint32
		hwnd uintptr
		cx   int32
		cy   int32
	}
	candidates := make([]candidate, 0, len(insts))

	g.mu.Lock()
	for _, inst := range insts {
		if inst.PID == 0 || inst.PID == fgPID {
			continue
		}
		if lastFg, ok := g.lastFgAt[inst.PID]; ok && now.Sub(lastFg) < mouseArbiterFgGrace {
			continue
		}
		hwnd := resolveInstanceHWND(inst)
		if hwnd == 0 || hwnd == fgHWND {
			continue
		}
		if lastNotify, ok := g.lastNotifyAt[hwnd]; ok && now.Sub(lastNotify) < mouseArbiterCooldown {
			continue
		}
		cx, cy, ok := win.WindowInputCenter(hwnd)
		if !ok {
			continue
		}
		candidates = append(candidates, candidate{pid: inst.PID, hwnd: hwnd, cx: cx, cy: cy})
	}
	g.mu.Unlock()

	if len(candidates) == 0 {
		return
	}

	samples, ok := g.sampleCursorPositions()
	if !ok {
		return
	}

	// 复查前台窗口，避免采样期间用户刚好点击切入目标窗口。
	fgHWND2, fgPID2 := win.ForegroundWindow()
	if isIgnoredControlProcess(fgPID2) {
		return
	}

	for _, c := range candidates {
		if c.pid == fgPID2 || c.hwnd == fgHWND2 {
			continue
		}
		if allCursorSamplesNear(samples, c.cx, c.cy, mouseArbiterLockRadiusPx) {
			win.NotifyInactive(c.hwnd)
			g.mu.Lock()
			g.lastNotifyAt[c.hwnd] = time.Now()
			g.mu.Unlock()
		}
	}
}

func (g *RuntimeGuard) sampleCursorPositions() ([mouseArbiterSampleCount][2]int32, bool) {
	var samples [mouseArbiterSampleCount][2]int32
	for i := 0; i < mouseArbiterSampleCount; i++ {
		if i > 0 {
			if !g.sleepOrStop(time.Duration(mouseArbiterSampleStepMs) * time.Millisecond) {
				return samples, false
			}
		}
		x, y, ok := win.CursorPos()
		if !ok {
			return samples, false
		}
		samples[i] = [2]int32{x, y}
	}
	return samples, true
}

func (g *RuntimeGuard) sleepOrStop(d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-g.stopCh:
		return false
	case <-timer.C:
		return true
	}
}

func allCursorSamplesNear(samples [mouseArbiterSampleCount][2]int32, cx, cy, radius int32) bool {
	maxDistSq := int64(radius) * int64(radius)
	for _, s := range samples {
		dx := int64(s[0] - cx)
		dy := int64(s[1] - cy)
		if dx*dx+dy*dy > maxDistSq {
			return false
		}
	}
	return true
}

func (g *RuntimeGuard) runPowerSaverLoop() {
	defer g.wg.Done()
	ticker := time.NewTicker(powerSaverSweepInterval)
	defer ticker.Stop()

	for {
		select {
		case <-g.stopCh:
			return
		case <-ticker.C:
			g.sweepPowerSaver()
		}
	}
}

func (g *RuntimeGuard) sweepPowerSaver() {
	now := time.Now()
	insts := g.listFn()
	g.pruneStalePIDs(insts)

	cfg := g.cfgFn()
	if !cfg.IdlePowerSave || len(insts) < 2 {
		g.restoreAllThrottled()
		return
	}

	fgHWND, fgPID := win.ForegroundWindow()
	if isIgnoredControlProcess(fgPID) {
		g.restoreAllThrottled()
		return
	}

	for _, inst := range insts {
		if inst.PID == 0 {
			continue
		}
		if inst.PID == fgPID || (fgHWND != 0 && inst.HWND != 0 && inst.HWND == fgHWND) {
			g.restorePID(inst.PID)
			continue
		}
		if !isInstanceReadyForThrottle(inst, now) {
			continue
		}
		g.throttlePID(inst.PID, cfg.IdleCPUCap, cfg.IdleTrimSec, now)
	}
}

func (g *RuntimeGuard) throttlePID(pid uint32, cpuCap, trimSec int, now time.Time) {
	g.mu.Lock()
	alreadyThrottled := g.throttled[pid]
	job := g.jobs[pid]
	curCap := g.jobCaps[pid]
	failedBefore := g.jobFailed[pid]
	lastTrim := g.lastTrimAt[pid]
	g.mu.Unlock()

	if !alreadyThrottled {
		if err := win.SetBackgroundMode(pid, true); err == nil {
			g.mu.Lock()
			g.throttled[pid] = true
			g.mu.Unlock()
		}
	}

	if cpuCap > 0 {
		if job != nil {
			if curCap != cpuCap {
				if err := job.SetCap(cpuCap); err == nil {
					g.mu.Lock()
					g.jobCaps[pid] = cpuCap
					g.mu.Unlock()
				}
			}
		} else if !failedBefore {
			newJob, err := win.NewCPUJob(pid, cpuCap)
			g.mu.Lock()
			if err != nil {
				g.jobFailed[pid] = true
			} else {
				g.jobs[pid] = newJob
				g.jobCaps[pid] = cpuCap
			}
			g.mu.Unlock()
		}
	} else if job != nil && curCap != 0 {
		if err := job.SetCap(0); err == nil {
			g.mu.Lock()
			g.jobCaps[pid] = 0
			g.mu.Unlock()
		}
	}

	if trimSec > 0 && (lastTrim.IsZero() || now.Sub(lastTrim) >= time.Duration(trimSec)*time.Second) {
		_ = win.TrimWorkingSet(pid)
		g.mu.Lock()
		g.lastTrimAt[pid] = now
		g.mu.Unlock()
	}
}

func (g *RuntimeGuard) restorePID(pid uint32) {
	if pid == 0 {
		return
	}
	g.mu.Lock()
	wasThrottled := g.throttled[pid]
	if wasThrottled {
		delete(g.throttled, pid)
	}
	job := g.jobs[pid]
	curCap := g.jobCaps[pid]
	if job != nil {
		g.jobCaps[pid] = 0
	}
	g.mu.Unlock()

	if wasThrottled {
		_ = win.SetBackgroundMode(pid, false)
	}
	if job != nil && curCap != 0 {
		_ = job.SetCap(0)
	}
}

func (g *RuntimeGuard) restoreAllThrottled() {
	g.mu.Lock()
	pids := make([]uint32, 0, len(g.throttled)+len(g.jobs))
	seen := make(map[uint32]bool)
	for pid, active := range g.throttled {
		if active && !seen[pid] {
			seen[pid] = true
			pids = append(pids, pid)
		}
	}
	for pid, capVal := range g.jobCaps {
		if capVal != 0 && !seen[pid] {
			seen[pid] = true
			pids = append(pids, pid)
		}
	}
	g.mu.Unlock()

	for _, pid := range pids {
		g.restorePID(pid)
	}
}

func (g *RuntimeGuard) pruneStalePIDs(insts []runtime.Instance) {
	active := make(map[uint32]bool, len(insts))
	for _, inst := range insts {
		if inst.PID != 0 {
			active[inst.PID] = true
		}
	}

	g.mu.Lock()
	var stale []uint32
	seen := make(map[uint32]bool)
	collect := func(pid uint32) {
		if !active[pid] && !seen[pid] {
			seen[pid] = true
			stale = append(stale, pid)
		}
	}
	for pid := range g.throttled {
		collect(pid)
	}
	for pid := range g.jobs {
		collect(pid)
	}
	for pid := range g.jobFailed {
		collect(pid)
	}
	for pid := range g.lastTrimAt {
		collect(pid)
	}
	for pid := range g.lastFgAt {
		collect(pid)
	}
	g.mu.Unlock()

	for _, pid := range stale {
		g.ForgetPID(pid)
	}
}

func (g *RuntimeGuard) isMouseArbiterArmed(now time.Time) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return !g.armedUntil.IsZero() && now.Before(g.armedUntil)
}

func isIgnoredControlProcess(pid uint32) bool {
	if pid == 0 {
		return false
	}
	name := win.ProcessBaseName(pid)
	return name == "gameoverlayui.exe" || name == "sky-launcher.exe"
}

func containsManagedPID(insts []runtime.Instance, pid uint32) bool {
	for _, inst := range insts {
		if inst.PID == pid {
			return true
		}
	}
	return false
}

func isInstanceReadyForThrottle(inst runtime.Instance, now time.Time) bool {
	switch inst.Status {
	case "connected", "native", "hooked":
	default:
		return false
	}
	return !inst.StartedAt.IsZero() && now.Sub(inst.StartedAt) > powerSaverWarmupAge
}

func resolveInstanceHWND(inst runtime.Instance) uintptr {
	if inst.HWND != 0 {
		return inst.HWND
	}
	if inst.PID == 0 {
		return 0
	}
	return win.FindLargestVisibleWindow(inst.PID)
}
