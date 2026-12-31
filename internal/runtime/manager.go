// @summary 单开与平滑错峰多开调度管理器（含启动期标题守卫、进程接管与退出镜像清理）
package runtime

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"sky-launcher/internal/platform/win"
)

// Manager 管理已拉起的游戏实例与平滑错峰多开调度。
type Manager struct {
	stubCacheDir  string
	mu            sync.Mutex
	instances     map[string]Instance
	mirrors       map[string]string
	cancels       map[string]context.CancelFunc
	maskTitles    map[uint32]bool
	breaker       *launchCircuitBreaker
	onTgcUUID     func(instanceID, uuid string)
	arrangeSeq    atomic.Uint64
	watcherActive bool
}

// NewManager 创建运行时调度管理器。
func NewManager(stubCacheDir string) *Manager {
	return &Manager{
		stubCacheDir: stubCacheDir,
		instances:    make(map[string]Instance),
		mirrors:      make(map[string]string),
		cancels:      make(map[string]context.CancelFunc),
		maskTitles:   make(map[uint32]bool),
		breaker:      newLaunchCircuitBreaker(),
	}
}

// titleForPID 为已有运行中实例提供受保护的窗口标题（供标题守卫在启动前同步清扫默认标题）。
func (m *Manager) titleForPID(pid uint32) string {
	if pid == 0 {
		return ""
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, inst := range m.instances {
		if inst.PID == pid {
			return FormatWindowTitle(inst.Label, m.maskTitles[pid])
		}
	}
	return ""
}

// SetOnTgcUUID 注册后台登录完成后回写 TGC UUID 的回调。
func (m *Manager) SetOnTgcUUID(fn func(instanceID, uuid string)) {
	m.mu.Lock()
	m.onTgcUUID = fn
	m.mu.Unlock()
}

// Launch 启动单个游戏实例。
func (m *Manager) Launch(ctx context.Context, spec LaunchSpec) (*Instance, error) {
	list, err := m.LaunchBatch(ctx, []LaunchSpec{spec})
	if err != nil {
		return nil, err
	}
	return list[0], nil
}

// LaunchBatch 预先制备全部镜像与画质设置后，结合启动期标题守卫与平滑错峰顺序拉起实例。
func (m *Manager) LaunchBatch(ctx context.Context, specs []LaunchSpec) ([]*Instance, error) {
	if len(specs) == 0 {
		return nil, nil
	}
	limit := NormalizeMaxLaunchFailures(specs[0].MaxLaunchFailures)
	m.mu.Lock()
	liveCount := 0
	for id, cur := range m.instances {
		if win.IsProcessAlive(cur.PID) {
			liveCount++
		} else {
			delete(m.instances, id)
			delete(m.maskTitles, cur.PID)
			win.ForgetSkyWindowTitle(cur.PID)
			if cancel, ok := m.cancels[id]; ok {
				cancel()
				delete(m.cancels, id)
			}
		}
	}
	for _, sp := range specs {
		if cur, ok := m.instances[sp.InstanceID]; ok && win.IsProcessAlive(cur.PID) {
			m.mu.Unlock()
			return nil, fmt.Errorf("实例已在运行中: %s (PID %d)", sp.InstanceID, cur.PID)
		}
	}
	m.mu.Unlock()

	if liveCount == 0 {
		m.breaker.Reset()
	} else if err := m.breaker.Check(liveCount, limit); err != nil {
		return nil, err
	}

	type prepared struct {
		spec    LaunchSpec
		chEnum  uint32
		logPath string
		rvaSer  uint32
		rvaVtbl uint32
	}
	preps := make([]prepared, 0, len(specs))
	rvaCache := make(map[string][2]uint32)

	loggedLang := false
	for _, sp := range specs {
		chEnum, ok := ChannelEnum(sp.Channel)
		if !ok {
			return nil, fmt.Errorf("不支持的渠道: %s", sp.Channel)
		}
		steamLang := ""
		if sp.SteamFree {
			steamLang = ResolveSteamLanguage(sp.GameDir, sp.SteamLang, sp.Locale)
			if !loggedLang {
				win.Logf("[runtime] 免 Steam 补丁语言: %s", steamLang)
				loggedLang = true
			}
		}
		logPath, err := PrepareMirror(sp.GameDir, sp.MirrorDir, m.stubCacheDir, sp.SteamFree, steamLang)
		if err != nil {
			return nil, err
		}
		PrepareMirrorPrefs(sp.MirrorDir, sp.DisplayMode, sp.QualityMode, sp.QualityFps)

		if !sp.SkipHook {
			rvas, ok := rvaCache[sp.GameDir]
			if !ok {
				ser, vtbl, err := FindLoginRVAs(filepath.Join(sp.MirrorDir, "Sky.exe"))
				if err != nil {
					return nil, err
				}
				rvas = [2]uint32{ser, vtbl}
				rvaCache[sp.GameDir] = rvas
			}
			preps = append(preps, prepared{spec: sp, chEnum: chEnum, logPath: logPath, rvaSer: rvas[0], rvaVtbl: rvas[1]})
		} else {
			preps = append(preps, prepared{spec: sp, chEnum: chEnum, logPath: logPath})
		}
	}

	// Sky.exe 固定通过 SHGetFolderPathA(CSIDL_APPDATA) 读取系统真实 preferences.sav，
	// 必须在并发拉起进程前统一写入该文件，否则画质/帧率/显示模式不会生效。
	if dMode, qMode, qFps, conflict := mergeBatchPrefs(specs); dMode != "" || qMode != "" || qFps > 0 {
		if conflict {
			win.Logf("[prefs] 多开批次内存在不同画面配置，Sky.exe 共享系统 preferences.sav，本次应用首槽非空值 display=%q quality=%q fps=%d", dMode, qMode, qFps)
		}
		PrepareSystemPrefs(win.RoamingAppDataDir(), dMode, qMode, qFps)
	}

	type launched struct {
		prep prepared
		pid  uint32
		inst Instance
	}
	stagger := preps[0].spec.LaunchStagger
	if stagger < 0 {
		stagger = 0
	}
	if len(preps) > 1 && stagger > 0 {
		win.Logf("[runtime] 多开：按 %v 平滑错峰顺序拉起 %d 个客户端", stagger, len(preps))
	}

	started := make([]launched, 0, len(preps))
	var breakerErr error
	for idx, p := range preps {
		if idx > 0 && stagger > 0 {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(stagger):
			}
		}
		if idx > 0 && limit > 0 {
			// 检查本批前序刚拉起的进程是否已提前闪退，计入连续启动失败并在达到阈值时立即熔断。
			for _, prev := range started {
				if !win.IsProcessAlive(prev.pid) {
					m.breaker.RecordFailure(prev.pid, "游戏进程在启动期提前退出")
				}
			}
			curLive := m.countLiveInstances()
			if curLive > 0 {
				if bErr := m.breaker.Check(curLive, limit); bErr != nil {
					breakerErr = bErr
					win.Logf("[runtime] 多开熔断：已拉起 %d/%d 个，停止继续新开剩余 %d 个（%v）",
						len(started), len(preps), len(preps)-idx, bErr)
					break
				}
			}
		}
		// 拉起新 Sky.exe 前同步清扫桌面残留的默认标题 TgcMainWindow，解除 FindWindowW 单实例限制。
		if n := win.EnsureAllSkyTitlesRenamed(m.titleForPID); n > 0 {
			win.Logf("[runtime] 标题守卫：启动前已将 %d 个默认标题窗口改名，防止单实例拦截", n)
		}

		cmd := exec.Command(filepath.Join(p.spec.MirrorDir, "Sky.exe"))
		cmd.Dir = p.spec.MirrorDir
		cmd.Env = buildEnv(p.spec)
		cmd.SysProcAttr = &syscall.SysProcAttr{
			CreationFlags: syscall.CREATE_NEW_PROCESS_GROUP | 0x01000000,
		}
		if err := cmd.Start(); err != nil {
			failCount := m.breaker.RecordFailure(0, "拉起 Sky.exe 失败")
			win.Logf("[runtime] 启动 Sky.exe 失败 (%s, 连续失败 %d 次): %v", p.spec.InstanceID, failCount, err)
			if len(preps) == 1 {
				return nil, fmt.Errorf("启动 Sky.exe 失败 (%s): %w", p.spec.InstanceID, err)
			}
			if limit > 0 && failCount >= limit {
				breakerErr = fmt.Errorf("已连续 %d 次启动失败（拉起 Sky.exe 失败），已停止继续新开剩余账号", failCount)
				break
			}
			continue
		}
		pid := uint32(cmd.Process.Pid)
		_ = cmd.Process.Release()

		lbl := p.spec.Label
		if lbl == "" {
			lbl = p.spec.InstanceID
		}
		title := FormatWindowTitle(lbl, p.spec.MaskTitle)
		inst := Instance{
			InstanceID: p.spec.InstanceID,
			Label:      lbl,
			Channel:    p.spec.Channel,
			PID:        pid,
			Status:     "starting",
			UsedStub:   p.spec.SteamFree,
			StartedAt:  time.Now(),
		}
		m.saveInstance(inst, p.spec.MirrorDir, p.spec.MaskTitle)
		// 仅在启动期按需盯住该 PID 的 TgcMainWindow，建窗改名后立即退出协程（运行期零常驻开销）。
		win.WatchSkyWindowTitleOnce(pid, title)
		started = append(started, launched{prep: p, pid: pid, inst: inst})
	}
	if len(started) == 0 {
		if breakerErr != nil {
			return nil, breakerErr
		}
		return nil, fmt.Errorf("启动 Sky.exe 失败：未能拉起任何游戏进程")
	}
	m.ensureMirrorWatcher()

	// 进程启动后立即返回，把解壳/注入/自动进服放入可随时取消的后台协程，避免阻塞界面与停止按钮。
	results := make([]*Instance, len(started))
	for i, item := range started {
		copyInst := item.inst
		results[i] = &copyInst

		instCtx, instCancel := context.WithCancel(context.Background())
		m.setCancel(item.inst.InstanceID, instCancel)

		go func(it launched, runCtx context.Context, cancelFn context.CancelFunc) {
			defer func() {
				cancelFn()
				m.clearCancel(it.inst.InstanceID, it.pid)
			}()
			autoEnter := true
			if it.prep.spec.AutoEnter != nil {
				autoEnter = *it.prep.spec.AutoEnter
			}
			title := FormatWindowTitle(it.inst.Label, it.prep.spec.MaskTitle)
			onHWND := func(h uintptr) {
				if h == 0 {
					return
				}
				win.SetWindowTitle(h, title)
				m.mu.Lock()
				if cur, ok := m.instances[it.inst.InstanceID]; ok && cur.PID == it.pid {
					cur.HWND = h
					m.instances[it.inst.InstanceID] = cur
				}
				m.mu.Unlock()
			}
			var res hookResult
			var err error
			if it.prep.spec.SkipHook {
				res, err = waitNativeSteamLaunch(runCtx, it.pid, it.prep.logPath, title, autoEnter, onHWND)
			} else {
				res, err = waitAndInstallEarlyHook(runCtx, it.pid, it.prep.logPath, title, autoEnter, it.prep.rvaSer, it.prep.rvaVtbl, it.prep.chEnum, it.prep.spec, onHWND)
			}
			if runCtx.Err() != nil {
				return
			}
			if !win.IsProcessAlive(it.pid) {
				reason := "游戏进程在启动期提前退出"
				if err != nil {
					reason = err.Error()
				}
				n := m.breaker.RecordFailure(it.pid, reason)
				win.ForgetSkyWindowTitle(it.pid)
				m.mu.Lock()
				if cur, ok := m.instances[it.inst.InstanceID]; ok && cur.PID == it.pid {
					delete(m.instances, it.inst.InstanceID)
					delete(m.maskTitles, it.pid)
				}
				m.mu.Unlock()
				win.Logf("[runtime] 实例 %s (pid=%d) 启动期提前退出（连续失败 %d 次）: %s",
					it.inst.Label, it.pid, n, reason)
				return
			}
			m.mu.Lock()
			cur, ok := m.instances[it.inst.InstanceID]
			if !ok || cur.PID != it.pid {
				m.mu.Unlock()
				return
			}
			cur.UsedStub = it.prep.spec.SteamFree
			if res.HWND != 0 {
				cur.HWND = res.HWND
			}
			cur.TgcUUID = res.TgcUUID
			if err != nil {
				cur.Status = "error: " + err.Error()
				m.breaker.RecordFailure(it.pid, err.Error())
			} else {
				cur.SteamClientLoaded = res.SteamClientLoaded
				cur.HookCount = res.HookCount
				cur.HookCleaned = res.HookCleaned
				if res.Connected {
					cur.Status = "connected"
				} else if it.prep.spec.SkipHook {
					cur.Status = "native"
				} else {
					cur.Status = "hooked"
				}
				m.breaker.RecordSuccess()
			}
			m.instances[it.inst.InstanceID] = cur
			cb := m.onTgcUUID
			m.mu.Unlock()

			if cb != nil && res.TgcUUID != "" {
				cb(it.inst.InstanceID, res.TgcUUID)
			}
		}(item, instCtx, instCancel)
	}
	return results, nil
}

// List 返回当前仍存活的实例列表（按启动时间与 ID 稳定排序，避免轮询抖动）。
func (m *Manager) List() []Instance {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]Instance, 0, len(m.instances))
	for id, inst := range m.instances {
		if !win.IsProcessAlive(inst.PID) {
			delete(m.instances, id)
			delete(m.maskTitles, inst.PID)
			win.ForgetSkyWindowTitle(inst.PID)
			if cancel, ok := m.cancels[id]; ok {
				cancel()
				delete(m.cancels, id)
			}
			continue
		}
		out = append(out, inst)
	}
	if len(out) == 0 {
		m.breaker.Reset()
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].StartedAt.Equal(out[j].StartedAt) {
			return out[i].StartedAt.Before(out[j].StartedAt)
		}
		return out[i].InstanceID < out[j].InstanceID
	})
	return out
}

func (m *Manager) countLiveInstances() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	for _, inst := range m.instances {
		if win.IsProcessAlive(inst.PID) {
			n++
		}
	}
	return n
}

// Stop 立即取消后台等待并停止指定实例（释放资源后同步解除多开熔断）。
func (m *Manager) Stop(_ context.Context, instanceID string) error {
	m.mu.Lock()
	inst, ok := m.instances[instanceID]
	cancel := m.cancels[instanceID]
	delete(m.cancels, instanceID)
	delete(m.instances, instanceID)
	if ok {
		delete(m.maskTitles, inst.PID)
	}
	m.mu.Unlock()
	m.breaker.Reset()
	if cancel != nil {
		cancel()
	}
	if !ok {
		return nil
	}
	win.ForgetSkyWindowTitle(inst.PID)
	return win.StopProcess(inst.PID)
}

func (m *Manager) setCancel(id string, cancel context.CancelFunc) {
	m.mu.Lock()
	if prev, ok := m.cancels[id]; ok && prev != nil {
		prev()
	}
	m.cancels[id] = cancel
	m.mu.Unlock()
}

func (m *Manager) clearCancel(id string, pid uint32) {
	m.mu.Lock()
	if cur, ok := m.instances[id]; !ok || cur.PID == pid {
		delete(m.cancels, id)
	}
	m.mu.Unlock()
}

func (m *Manager) saveInstance(inst Instance, mirrorDir string, maskTitle bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.instances[inst.InstanceID] = inst
	if inst.PID != 0 {
		m.maskTitles[inst.PID] = maskTitle
	}
	if mirrorDir != "" {
		m.mirrors[inst.InstanceID] = mirrorDir
	}
}

func (m *Manager) ensureMirrorWatcher() {
	m.mu.Lock()
	if m.watcherActive {
		m.mu.Unlock()
		return
	}
	m.watcherActive = true
	m.mu.Unlock()

	go func() {
		ticker := time.NewTicker(4 * time.Second)
		defer ticker.Stop()
		for range ticker.C {
			if len(m.List()) > 0 {
				continue
			}
			m.mu.Lock()
			dirs := make([]string, 0, len(m.mirrors))
			for k, d := range m.mirrors {
				dirs = append(dirs, d)
				delete(m.mirrors, k)
			}
			m.watcherActive = false
			m.mu.Unlock()
			for _, d := range dirs {
				_ = CleanMirrorBinaries(d)
			}
			if len(dirs) > 0 {
				win.Logf("[runtime] 全部实例已退出，已清理 %d 个镜像硬链接", len(dirs))
			}
			return
		}
	}()
}

func buildEnv(spec LaunchSpec) []string {
	skip := map[string]bool{
		"STEAMAPPID": true, "STEAMGAMEID": true, "STEAMCLIENTLAUNCH": true, "STEAMENV": true, "APPDATA": true,
	}
	var out []string
	for _, kv := range os.Environ() {
		k, _, _ := cutEnv(kv)
		if skip[k] {
			continue
		}
		out = append(out, kv)
	}
	if !spec.SteamFree {
		out = append(out, "SteamAppId=2325290", "SteamGameId=2325290", "SteamClientLaunch=1", "SteamEnv=1")
	}
	out = append(out, "APPDATA="+filepath.Join(spec.MirrorDir, "appdata"))
	for k, v := range spec.Env {
		out = append(out, k+"="+v)
	}
	return out
}

func cutEnv(kv string) (string, string, bool) {
	for i := 0; i < len(kv); i++ {
		if kv[i] == '=' {
			return toUpperASCII(kv[:i]), kv[i+1:], true
		}
	}
	return toUpperASCII(kv), "", false
}

func toUpperASCII(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'a' && c <= 'z' {
			b[i] = c - ('a' - 'A')
		}
	}
	return string(b)
}
