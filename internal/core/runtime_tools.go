// @summary 后台鼠标守护（限时/全程/Alt释鼠）与事件瞬时唤醒型后台节能调度器
package core

import (
	"fmt"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"sky-launcher/internal/platform/win"
	"sky-launcher/internal/runtime"
)

const (
	mouseArbiterDefaultMin   = 3
	mouseGuardPostEnterTail  = 10 * time.Second
	mouseArbiterPollInterval = 1 * time.Second
	mouseArbiterSampleCount  = 6
	mouseArbiterSampleStepMs = 90
	mouseArbiterLockRadiusPx = 8
	mouseArbiterFgGrace      = 2 * time.Second
	mouseArbiterCooldown     = 3 * time.Second
	altReleaseCooldown       = 350 * time.Millisecond
	fgSwitchSettle           = 180 * time.Millisecond
	fgRecentSkip             = 350 * time.Millisecond
	altHoldNudgeDelay        = 180 * time.Millisecond
	altGuardActiveInterval   = 35 * time.Millisecond
	altGuardIdleInterval     = 500 * time.Millisecond

	powerSaverSweepInterval = 3 * time.Second
	powerSaverWarmupAge     = 45 * time.Second
)

// RuntimeGuardConfig 描述后台鼠标守护与节能调度器的运行配置快照。
type RuntimeGuardConfig struct {
	MouseArbiter    bool `json:"mouse_arbiter"`
	MouseArbiterMin int  `json:"mouse_arbiter_min"`
	IdlePowerSave   bool `json:"idle_power_save"`
	IdleCPUCap      int  `json:"idle_cpu_cap"`
	IdleTrimSec     int  `json:"idle_trim_sec"`
}

type fgFocusEvent struct {
	event uint32
	hwnd  uintptr
	pid   uint32
	at    time.Time
}

// RuntimeGuard 复用单一系统焦点钩子，协调三模式鼠标守护（含 Alt 释鼠）与后台游戏节能/瞬时唤醒。
type RuntimeGuard struct {
	listFn func() []runtime.Instance
	cfgFn  func() RuntimeGuardConfig

	mu           sync.Mutex
	started      bool
	closed       bool
	stopCh       chan struct{}
	fgEventCh    chan fgFocusEvent
	wg           sync.WaitGroup
	lastFgAt     map[uint32]time.Time
	lastNotifyAt map[uintptr]time.Time
	throttled    map[uint32]bool
	jobs         map[uint32]*win.CPUJob
	jobCaps      map[uint32]int
	jobFailed    map[uint32]bool
	lastTrimAt   map[uint32]time.Time

	mouseGuardOn      atomic.Bool
	mouseGuardAlways  atomic.Bool
	arbiterUntil      atomic.Int64
	arbiterShortened  atomic.Bool
	arbiterExpireLogd atomic.Bool
	arbiterFgSeq      atomic.Uint64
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

// Start 启动单一共享焦点钩子与后台鼠标守护/节能循环（幂等）。
func (g *RuntimeGuard) Start() {
	g.mu.Lock()
	if g.started || g.closed {
		g.mu.Unlock()
		return
	}
	g.started = true
	g.mu.Unlock()

	cfg := g.cfgFn()
	g.SyncMouseGuardConfig(cfg.MouseArbiter, cfg.MouseArbiterMin)
	win.StartFocusWatch(g.onFocusEvent)

	g.wg.Add(4)
	go g.runFocusWorker()
	go g.runMouseArbiterLoop()
	go g.runAltGuardLoop()
	go g.runPowerSaverLoop()
}

// SyncMouseGuardConfig 运行时同步鼠标守护开关与模式（min < 0 表示全程守护；设置保存时热生效）。
func (g *RuntimeGuard) SyncMouseGuardConfig(enabled bool, min int) {
	prevOn := g.mouseGuardOn.Swap(enabled)
	always := enabled && min < 0
	prevAlways := g.mouseGuardAlways.Swap(always)
	if !enabled || always {
		g.arbiterUntil.Store(0)
		return
	}
	// 若从关闭或全程切换为登录期守护且当前已有运行中的客户端，立即按限时配置武装。
	if (!prevOn || prevAlways) && g.arbiterUntil.Load() == 0 && len(g.listFn()) > 0 {
		m := normalizeMouseGuardLoginMinutes(min)
		g.arbiterShortened.Store(false)
		g.arbiterExpireLogd.Store(false)
		g.arbiterUntil.Store(time.Now().Add(time.Duration(m) * time.Minute).UnixNano())
	}
}

// ArmMouseArbiter 多开启动时按最新配置武装鼠标守护：
// - minutes < 0：全程守护（有游戏运行时持续生效）；
// - minutes >= 0：登录期守护（0 取默认 3 分钟上限，正数钳制 1~60，全部进入游戏后 10 秒提前停止）。
func (g *RuntimeGuard) ArmMouseArbiter(minutes int) {
	g.mu.Lock()
	g.lastFgAt = make(map[uint32]time.Time)
	g.lastNotifyAt = make(map[uintptr]time.Time)
	g.mu.Unlock()

	g.mouseGuardOn.Store(true)
	always := minutes < 0
	g.mouseGuardAlways.Store(always)
	g.arbiterShortened.Store(false)
	g.arbiterExpireLogd.Store(false)

	if always {
		g.arbiterUntil.Store(0)
		win.Logf("鼠标守护已启用（全程守护：防后台抢鼠 + 游戏内按住 Alt 释鼠）")
		return
	}

	m := normalizeMouseGuardLoginMinutes(minutes)
	g.arbiterUntil.Store(time.Now().Add(time.Duration(m) * time.Minute).UnixNano())
	win.Logf("鼠标守护已启用（上限 %d 分钟，全部登录/进入游戏后 10 秒自动停止）", m)
}

// ShortenMouseGuardAfterEnter 全部客户端完成登录/进入游戏后调用：
// 非全程模式下把剩余截止时间收紧至 now+tail（默认 10 秒，只缩不延），给足进大厅过渡后自动退出守护。
func (g *RuntimeGuard) ShortenMouseGuardAfterEnter(tail time.Duration) {
	if !g.mouseGuardOn.Load() || g.mouseGuardAlways.Load() {
		return
	}
	if tail <= 0 {
		tail = mouseGuardPostEnterTail
	}
	cur := g.arbiterUntil.Load()
	if cur == 0 {
		return
	}
	if !g.arbiterShortened.CompareAndSwap(false, true) {
		return
	}
	target := time.Now().Add(tail).UnixNano()
	if target < cur {
		g.arbiterUntil.Store(target)
		win.Logf("鼠标守护：全部客户端已完成登录/进入游戏，将在 %.0f 秒后自动停止", tail.Seconds())
	}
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
	if pid == 0 {
		return
	}
	switch event {
	case win.EvSystemForeground, win.EvObjectFocus, win.EvSystemCaptureStart:
	default:
		return
	}
	select {
	case <-g.stopCh:
		return
	default:
	}
	select {
	case g.fgEventCh <- fgFocusEvent{event: event, hwnd: root, pid: uint32(pid), at: time.Now()}:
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
			g.handleFocusEvent(ev)
		}
	}
}

func (g *RuntimeGuard) handleFocusEvent(ev fgFocusEvent) {
	switch ev.event {
	case win.EvSystemForeground:
		// 前台切到容器、启动器主窗或 Steam 覆盖层属于中转/覆盖层瞬态（如点击容器内标题栏），
		// 绝不借此给游戏补发 WA_INACTIVE，否则异步 PostMessage 晚于 SetForegroundWindow 到达
		// 会把正在操作的游戏反向打成失焦。
		if isOwnUIProcess(ev.pid) || isIgnoredControlProcess(ev.pid) {
			g.restoreAllThrottled()
			return
		}

		insts := g.listFn()
		if containsManagedPID(insts, ev.pid) {
			// 节能模式瞬时唤醒：切回任意受管 Sky.exe 前台时 0ms 解除后台模式与 CPU 上限。
			g.restorePID(ev.pid)
			g.markForeground(ev.pid, ev.at)
		}

		if !g.isArbiterActive() || len(insts) == 0 {
			return
		}
		seq := g.arbiterFgSeq.Add(1)
		g.wg.Add(1)
		go func(targetPid uint32, mySeq uint64) {
			defer g.wg.Done()
			if !g.sleepOrStop(fgSwitchSettle) {
				return
			}
			if !g.isArbiterActive() || g.arbiterFgSeq.Load() != mySeq {
				return
			}
			_, cur := win.ForegroundWindow()
			if cur == 0 || cur != targetPid || isOwnUIProcess(cur) || isIgnoredControlProcess(cur) {
				return
			}
			for _, inst := range g.listFn() {
				if inst.PID == 0 || inst.PID == targetPid {
					continue
				}
				if h := resolveInstanceHWND(inst); h != 0 {
					g.notifyInactiveWithCooldown(inst.PID, h, displayNameOfInst(inst), "前台已切换到别的窗口", mouseArbiterCooldown, false)
				}
			}
		}(ev.pid, seq)

	case win.EvObjectFocus, win.EvSystemCaptureStart:
		if !g.isArbiterActive() {
			return
		}
		insts := g.listFn()
		if !containsManagedPID(insts, ev.pid) {
			return
		}
		// 请求焦点的那一刻前台还没切换完，延迟 400ms 复核：仍然不在前台、且光标被钉在它窗口中心，
		// 才认定是后台客户端在自认持有鼠标。
		g.wg.Add(1)
		go func(pid uint32) {
			defer g.wg.Done()
			if !g.sleepOrStop(400 * time.Millisecond) {
				return
			}
			if !g.isArbiterActive() {
				return
			}
			fgHwnd, fgPid := win.ForegroundWindow()
			if fgHwnd == 0 || fgPid == pid || isOwnUIProcess(fgPid) || isIgnoredControlProcess(fgPid) {
				return
			}
			if time.Since(g.lastForegroundAt(pid)) < mouseArbiterFgGrace {
				return
			}
			curInsts := g.listFn()
			inst, ok := findInstanceByPID(curInsts, pid)
			if !ok {
				return
			}
			h := resolveInstanceHWND(inst)
			if h == 0 {
				return
			}
			cx, cy, ok := win.WindowInputCenter(h)
			if !ok {
				return
			}
			x, y, ok := win.CursorPos()
			if !ok || !near2(x, y, cx, cy, mouseArbiterLockRadiusPx) {
				return
			}
			g.notifyInactiveOnce(pid, h, displayNameOfInst(inst), "在后台请求输入焦点")
		}(ev.pid)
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
	insts := g.listFn()
	g.maybeShortenMouseGuardAfterAllSettled(insts)
	if !g.isArbiterActive() || len(insts) < 2 {
		return
	}

	fgHwnd, fgPid := win.ForegroundWindow()
	if fgHwnd == 0 || isOwnUIProcess(fgPid) || isIgnoredControlProcess(fgPid) {
		return
	}

	type candidate struct {
		pid   uint32
		hwnd  uintptr
		label string
		cx    int32
		cy    int32
	}
	candidates := make([]candidate, 0, len(insts))
	for _, inst := range insts {
		if inst.PID == 0 || inst.PID == fgPid {
			continue
		}
		hwnd := resolveInstanceHWND(inst)
		if hwnd == 0 || hwnd == fgHwnd {
			continue
		}
		if cx, cy, ok := win.WindowInputCenter(hwnd); ok {
			candidates = append(candidates, candidate{
				pid:   inst.PID,
				hwnd:  hwnd,
				label: displayNameOfInst(inst),
				cx:    cx,
				cy:    cy,
			})
		}
	}
	if len(candidates) == 0 {
		return
	}

	hits := make(map[uintptr]int, len(candidates))
	total := 0
	for i := 0; i < mouseArbiterSampleCount; i++ {
		if i > 0 && !g.sleepOrStop(time.Duration(mouseArbiterSampleStepMs)*time.Millisecond) {
			return
		}
		if x, y, ok := win.CursorPos(); ok {
			total++
			for _, c := range candidates {
				if near2(x, y, c.cx, c.cy, mouseArbiterLockRadiusPx) {
					hits[c.hwnd]++
				}
			}
		}
	}
	if total < 4 {
		return
	}

	fgHwnd2, fgPid2 := win.ForegroundWindow()
	if fgHwnd2 == 0 || isOwnUIProcess(fgPid2) || isIgnoredControlProcess(fgPid2) {
		return
	}

	for _, c := range candidates {
		if c.pid == fgPid2 || c.hwnd == fgHwnd2 || hits[c.hwnd]*2 < total {
			continue
		}
		if time.Since(g.lastForegroundAt(c.pid)) < mouseArbiterFgGrace {
			continue
		}
		g.notifyInactiveOnce(c.pid, c.hwnd, c.label, "在后台自认持有鼠标")
	}
}

// runAltGuardLoop 实时 Alt 释鼠守护：只读查询 Alt 状态（不挂全局键盘钩子、不拦截任何按键），
// 无运行中光遇或守护停用时 500ms 休眠；有光遇且守护激活时按 35ms 周期守护，保证按住 Alt 必定能释放游戏锁定的鼠标。
func (g *RuntimeGuard) runAltGuardLoop() {
	defer g.wg.Done()
	wasAltDown := false
	altPressedAt := time.Time{}
	var nudgedFgHwnd uintptr
	lastSweepAt := time.Time{}

	releaseNudged := func() {
		if nudgedFgHwnd != 0 {
			win.PostAltKey(nudgedFgHwnd, false)
			nudgedFgHwnd = 0
		}
	}
	defer releaseNudged()

	for {
		if !g.isArbiterActive() {
			releaseNudged()
			wasAltDown = false
			if !g.sleepOrStop(altGuardIdleInterval) {
				return
			}
			continue
		}

		insts := g.listFn()
		if len(insts) == 0 {
			releaseNudged()
			wasAltDown = false
			if !g.sleepOrStop(altGuardIdleInterval) {
				return
			}
			continue
		}

		altDown := win.AltKeyDown()
		if !altDown {
			releaseNudged()
			wasAltDown = false
			if !g.sleepOrStop(altGuardActiveInterval) {
				return
			}
			continue
		}

		comboOther := win.AltComboOtherKeyDown()
		if comboOther {
			releaseNudged()
			if !g.sleepOrStop(altGuardActiveInterval) {
				return
			}
			continue
		}

		fgHwnd, fgPid := win.ForegroundWindow()
		fgIsSky := containsManagedPID(insts, fgPid)
		fgIsUI := isOwnUIProcess(fgPid)
		cursorVis := win.CursorVisible()
		cxCur, cyCur, hasCur := win.CursorPos()

		var pinnedBgPID uint32
		var pinnedBgHwnd uintptr
		var pinnedBgLabel string
		pinnedToFg := false
		if hasCur && (!cursorVis || fgIsSky || fgIsUI) {
			for _, inst := range insts {
				if inst.PID == 0 {
					continue
				}
				h := resolveInstanceHWND(inst)
				if h == 0 {
					continue
				}
				wcx, wcy, ok := win.WindowInputCenter(h)
				if ok && near2(cxCur, cyCur, wcx, wcy, 10) {
					if inst.PID == fgPid {
						pinnedToFg = true
					} else if pinnedBgHwnd == 0 {
						pinnedBgPID = inst.PID
						pinnedBgHwnd = h
						pinnedBgLabel = displayNameOfInst(inst)
					}
				}
			}
		}

		if !shouldTriggerAltGuard(altDown, comboOther, fgIsSky, fgIsUI, cursorVis, pinnedToFg || pinnedBgHwnd != 0) {
			wasAltDown = true
			if !g.sleepOrStop(altGuardActiveInterval) {
				return
			}
			continue
		}

		now := time.Now()
		if !wasAltDown {
			wasAltDown = true
			altPressedAt = now
			// 刚按下 Alt：立刻释放所有非前台光遇的后台鼠标锁定，并解除全局 ClipCursor 禁锢。
			win.ReleaseCursorClipIfRestricted()
			for _, inst := range insts {
				if inst.PID == 0 || inst.PID == fgPid {
					continue
				}
				if h := resolveInstanceHWND(inst); h != 0 {
					g.notifyInactiveWithCooldown(inst.PID, h, displayNameOfInst(inst), "按住 Alt 释鼠", altReleaseCooldown, true)
				}
			}
			lastSweepAt = now
		} else {
			// 按住 Alt 期间持续守护：
			// 1) 若光标仍受限或仍被后台某光遇拽回中心，立即强制解锁该后台光遇；
			win.ReleaseCursorClipIfRestricted()
			if pinnedBgHwnd != 0 {
				g.notifyInactiveWithCooldown(pinnedBgPID, pinnedBgHwnd, pinnedBgLabel, "按住 Alt 期间仍在后台拉拽光标", altReleaseCooldown, true)
			} else if !cursorVis && now.Sub(lastSweepAt) >= altReleaseCooldown {
				for _, inst := range insts {
					if inst.PID == 0 || inst.PID == fgPid {
						continue
					}
					if h := resolveInstanceHWND(inst); h != 0 {
						g.notifyInactiveWithCooldown(inst.PID, h, displayNameOfInst(inst), "按住 Alt 持续释鼠", altReleaseCooldown, true)
					}
				}
				lastSweepAt = now
			}
			// 2) 若按住 Alt 超过 180ms 后，当前前台光遇自己仍处于隐藏光标 + 钉死中心的卡锁态，
			//    仅向该前台光遇补发一条 Alt 按下消息唤醒其释鼠状态机（松开 Alt 时自动补发抬起）。
			if fgIsSky && fgHwnd != 0 && nudgedFgHwnd == 0 && !cursorVis && pinnedToFg && now.Sub(altPressedAt) >= altHoldNudgeDelay {
				win.PostAltKey(fgHwnd, true)
				nudgedFgHwnd = fgHwnd
				if inst, ok := findInstanceByPID(insts, fgPid); ok {
					win.Logf("鼠标守护：%s 按住 Alt 后仍卡锁鼠态，已补发 Alt 释鼠唤醒", displayNameOfInst(inst))
				}
			}
		}

		if !g.sleepOrStop(altGuardActiveInterval) {
			return
		}
	}
}

func (g *RuntimeGuard) notifyInactiveOnce(pid uint32, h uintptr, label, why string) bool {
	return g.notifyInactiveWithCooldown(pid, h, label, why, mouseArbiterCooldown, false)
}

func (g *RuntimeGuard) notifyInactiveWithCooldown(pid uint32, h uintptr, label, why string, cooldown time.Duration, forceAlt bool) bool {
	if h == 0 {
		return false
	}
	fgHwnd, fgPid := win.ForegroundWindow()
	if fgHwnd == 0 || fgPid == pid {
		return false
	}
	if !forceAlt {
		if isOwnUIProcess(fgPid) || isIgnoredControlProcess(fgPid) {
			return false
		}
		if time.Since(g.lastForegroundAt(pid)) < fgRecentSkip {
			return false
		}
	}

	g.mu.Lock()
	cooling := cooldown > 0 && time.Since(g.lastNotifyAt[h]) < cooldown
	if !cooling {
		g.lastNotifyAt[h] = time.Now()
	}
	g.mu.Unlock()
	if cooling {
		return false
	}

	win.NotifyInactive(h)
	win.Logf("鼠标守护：%s %s，已释放后台鼠标锁定", label, why)
	return true
}

func (g *RuntimeGuard) maybeShortenMouseGuardAfterAllSettled(insts []runtime.Instance) {
	if len(insts) == 0 || !g.mouseGuardOn.Load() || g.mouseGuardAlways.Load() || g.arbiterUntil.Load() == 0 || g.arbiterShortened.Load() {
		return
	}
	settledCount := 0
	for _, inst := range insts {
		if inst.PID == 0 {
			continue
		}
		if inst.Status == "" || inst.Status == "starting" {
			return
		}
		switch inst.Status {
		case "connected", "native", "hooked":
			settledCount++
		}
	}
	if settledCount > 0 {
		g.ShortenMouseGuardAfterEnter(mouseGuardPostEnterTail)
	}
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

func (g *RuntimeGuard) markForeground(pid uint32, at time.Time) {
	g.mu.Lock()
	g.lastFgAt[pid] = at
	g.mu.Unlock()
}

func (g *RuntimeGuard) lastForegroundAt(pid uint32) time.Time {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.lastFgAt[pid]
}

func (g *RuntimeGuard) isArbiterActive() bool {
	on := g.mouseGuardOn.Load()
	always := g.mouseGuardAlways.Load()
	until := g.arbiterUntil.Load()
	now := time.Now().UnixNano()
	active := mouseGuardActiveAt(on, always, until, now)
	if !active && on && !always && until != 0 && now > until {
		if g.arbiterExpireLogd.CompareAndSwap(false, true) {
			win.Logf("鼠标守护：登录期守护已到期，自动停止")
		}
	}
	return active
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

// mouseGuardActiveAt 纯函数判定：给定开关、全程标志、截止时刻与当前时刻，守护是否应处于激活态。
func mouseGuardActiveAt(enabled, always bool, untilNano, nowNano int64) bool {
	if !enabled {
		return false
	}
	if always {
		return true
	}
	return untilNano != 0 && nowNano <= untilNano
}

// shouldTriggerAltGuard 纯判定函数：当前按住 Alt 时是否应触发游戏释鼠守护。
// 严格要求：没有按下 Alt+Tab/F4/Enter/Esc 组合键，且满足以下任一游戏相关条件——
//   - 前台窗口是受管光遇或本程序容器；或
//   - 光标处于隐藏锁鼠态（!cursorVisible）；或
//   - 光标正被钉在某个受管光遇窗口中心。
// 用户在其他正常应用（光标可见、前台非光遇）按 Alt 时恒返回 false，确保零干扰。
func shouldTriggerAltGuard(
	altDown bool,
	comboOtherDown bool,
	fgIsSky bool,
	fgIsOwnUI bool,
	cursorVisible bool,
	cursorPinnedToSky bool,
) bool {
	if !altDown || comboOtherDown {
		return false
	}
	return fgIsSky || fgIsOwnUI || !cursorVisible || cursorPinnedToSky
}

func normalizeMouseGuardLoginMinutes(minutes int) int {
	if minutes <= 0 {
		return mouseArbiterDefaultMin
	}
	if minutes > 60 {
		return 60
	}
	return minutes
}

// isOwnUIProcess 判断 pid 是否为启动器主进程或其托管的 WebView2 容器子进程。
// 点击容器标题栏或工具栏时前台会短暂落在容器进程上并立即交还给游戏，绝不能此时给游戏补发 WA_INACTIVE。
func isOwnUIProcess(pid uint32) bool {
	if pid == 0 {
		return false
	}
	return pid == uint32(os.Getpid()) || win.IsWebDockProcessPID(pid)
}

func isIgnoredControlProcess(pid uint32) bool {
	if pid == 0 {
		return false
	}
	if isOwnUIProcess(pid) {
		return true
	}
	name := win.ProcessBaseName(pid)
	return name == "gameoverlayui.exe" || name == "sky-launcher.exe"
}

func containsManagedPID(insts []runtime.Instance, pid uint32) bool {
	if pid == 0 {
		return false
	}
	for _, inst := range insts {
		if inst.PID == pid {
			return true
		}
	}
	return false
}

func findInstanceByPID(insts []runtime.Instance, pid uint32) (runtime.Instance, bool) {
	if pid == 0 {
		return runtime.Instance{}, false
	}
	for _, inst := range insts {
		if inst.PID == pid {
			return inst, true
		}
	}
	return runtime.Instance{}, false
}

func displayNameOfInst(inst runtime.Instance) string {
	if inst.Label != "" {
		return inst.Label
	}
	if inst.InstanceID != "" {
		return inst.InstanceID
	}
	return fmt.Sprintf("pid=%d", inst.PID)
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

func near2(ax, ay, bx, by int32, tol int32) bool {
	dx, dy := ax-bx, ay-by
	if dx < 0 {
		dx = -dx
	}
	if dy < 0 {
		dy = -dy
	}
	return dx <= tol && dy <= tol
}
