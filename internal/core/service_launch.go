// @summary 并发多渠道容灾取票、部分失败跳过确认与多开启动编排
package core

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"sky-launcher/internal/auth"
	"sky-launcher/internal/platform/win"
	"sky-launcher/internal/runtime"
)

// LaunchFailure 描述单个账号在启动准备阶段失败的原因。
type LaunchFailure struct {
	ID      string `json:"id"`
	Label   string `json:"label"`
	Channel string `json:"channel"`
	Error   string `json:"error"`
}

// LaunchSkipped 描述多选启动时因同号冲突（如与当前本机 Steam 为同一账号）被自动去重跳过的账号。
type LaunchSkipped struct {
	ID        string `json:"id"`
	Label     string `json:"label"`
	Reason    string `json:"reason"`
	KeptID    string `json:"kept_id,omitempty"`
	KeptLabel string `json:"kept_label,omitempty"`
}

// SlotLaunchOverride 描述启动组中单个账号槽位的画面覆盖参数。
type SlotLaunchOverride struct {
	DisplayMode string `json:"display_mode,omitempty"`
	QualityMode string `json:"quality_mode,omitempty"`
	QualityFps  int    `json:"quality_fps,omitempty"`
	AutoEnter   *bool  `json:"auto_enter,omitempty"`
}

// LaunchOptions 描述单/多开启动参数（支持批量覆盖与启动后自动布局排列）。
type LaunchOptions struct {
	IDs                 []string                      `json:"ids"`
	SkipFailed          bool                          `json:"skip_failed"`
	LayoutMode          string                        `json:"layout_mode,omitempty"`
	Cols                int                           `json:"cols,omitempty"`
	Rows                int                           `json:"rows,omitempty"`
	SmallWindow         *bool                         `json:"small_window,omitempty"`
	DisplayMode         string                        `json:"display_mode,omitempty"`
	QualityMode         string                        `json:"quality_mode,omitempty"`
	QualityFps          int                           `json:"quality_fps,omitempty"`
	AutoEnter           *bool                         `json:"auto_enter,omitempty"`
	SlotOverrides       map[string]SlotLaunchOverride `json:"-"`
	SuppressAutoArrange bool                          `json:"-"`
}

// LaunchResult 描述单/多开启动结果（支持部分失败跳过确认与同号自动去重反馈）。
type LaunchResult struct {
	Instances   []*runtime.Instance `json:"instances,omitempty"`
	Failed      []LaunchFailure     `json:"failed,omitempty"`
	Skipped     []LaunchSkipped     `json:"skipped,omitempty"`
	NeedConfirm bool                `json:"need_confirm,omitempty"`
	ReadyIDs    []string            `json:"ready_ids,omitempty"`
}

// LaunchAccounts 为一个或多个账号并发取票（支持多渠道自动容灾重试）并冷启动隔离游戏实例。
func (s *Service) LaunchAccounts(ctx context.Context, ids []string, skipFailed bool) (LaunchResult, error) {
	return s.LaunchAccountsWithOptions(ctx, LaunchOptions{
		IDs:        ids,
		SkipFailed: skipFailed,
	})
}

// LaunchAccountsWithOptions 支持批量画面覆盖与自动窗口排列的多开启动编排。
func (s *Service) LaunchAccountsWithOptions(ctx context.Context, opts LaunchOptions) (LaunchResult, error) {
	ids := opts.IDs
	if len(ids) == 0 {
		return LaunchResult{}, errors.New("请至少选择一个账号")
	}
	cfg, err := s.store.LoadConfig()
	if err != nil {
		return LaunchResult{}, err
	}
	if !cfg.GameValid {
		return LaunchResult{}, errors.New("游戏路径无效，请先在设置页配置或自动探测 Sky.exe 目录")
	}
	mirrorRoot := cfg.MirrorRoot
	if mirrorRoot == "" {
		mirrorRoot = win.DefaultMirrorRoot(cfg.GameDir)
	}
	steamSt := win.DetectSteamStatus()
	filteredIDs, skipped, conflictErr := s.dedupeLaunchIDs(ids, steamSt)
	if conflictErr != nil {
		return LaunchResult{Skipped: skipped}, conflictErr
	}
	ids = filteredIDs

	type slotPrep struct {
		id      string
		label   string
		channel auth.Channel
		spec    *runtime.LaunchSpec
		acc     *Account
		cands   []auth.Channel
		needTok bool
		err     error
	}

	preps := make([]slotPrep, len(ids))
	for i, id := range ids {
		preps[i] = slotPrep{id: id}
		if id == CurrentSteamAccountID {
			preps[i].label = "Steam"
			preps[i].channel = auth.ChannelSteam
			if !steamSt.Running {
				preps[i].err = errors.New("Steam 客户端未运行，无法启动当前 Steam 账号")
				continue
			}
			netProf, tErr := s.tunnel.Prepare(ctx, id)
			if tErr != nil {
				preps[i].err = fmt.Errorf("准备加速隧道失败: %w", tErr)
				continue
			}
			preps[i].spec = s.buildBaseSpec(id, "Steam", cfg, mirrorRoot, auth.ChannelSteam, false, true, netProf.HTTPProxy, netProf.Env, nil)
			continue
		}

		acc, aErr := s.findAccount(id)
		if aErr != nil {
			preps[i].label = id
			preps[i].err = aErr
			continue
		}
		preps[i].label = acc.Label
		preps[i].channel = acc.Channel
		preps[i].acc = &acc

		if cfg.SteamMode == SteamModeNative && !steamSt.Running {
			preps[i].err = errors.New("当前设置为仅原版 Steam 模式，请先启动 Steam 客户端")
			continue
		}
		// 协议扫码添加的 Steam 账号在自动模式下优先走免 Steam 桩 + Vtable Hook，避免与本机已登录 Steam 客户端冲突。
		useStub := cfg.SteamMode == SteamModeStub || (cfg.SteamMode != SteamModeNative && (!steamSt.LoggedIn || acc.Channel == auth.ChannelSteam))
		netProf, tErr := s.tunnel.Prepare(ctx, acc.ID)
		if tErr != nil {
			preps[i].err = fmt.Errorf("准备加速隧道失败: %w", tErr)
			continue
		}

		cands := candidateChannels(acc, cfg.AutoFailover)
		preps[i].cands = cands
		preps[i].spec = s.buildBaseSpec(acc.ID, acc.Label, cfg, mirrorRoot, acc.Channel, useStub, false, netProf.HTTPProxy, netProf.Env, &acc)

		// Level 1：优先命中任一候选渠道（含网页/扫码 Steam）的有效 DPAPI 缓存凭证
		var cachedCred *auth.Credential
		for _, ch := range cands {
			if cred, cErr := s.store.LoadCredential(acc.ID, ch); cErr == nil && cred != nil && time.Until(cred.ExpiresAt) > 5*time.Minute {
				cachedCred = cred
				break
			}
		}
		if cachedCred != nil {
			preps[i].spec.Channel = string(cachedCred.Channel)
			preps[i].spec.PlayerID = cachedCred.PlayerID
			preps[i].spec.Alias = cachedCred.Alias
			preps[i].spec.Token = cachedCred.Token
		} else {
			preps[i].needTok = true
		}
	}

	// Level 2 & 3：并发执行静默容灾取票（多渠道依次静默重试；单开全部失败时弹出交互窗）
	sem := make(chan struct{}, 4)
	var wg sync.WaitGroup
	singleLaunch := len(ids) == 1
	for i := range preps {
		if preps[i].err != nil || !preps[i].needTok || preps[i].acc == nil {
			continue
		}
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()

			cred, usedCh, fErr := s.acquireWithFailover(ctx, preps[idx].acc, preps[idx].cands, singleLaunch)
			if fErr != nil {
				preps[idx].err = fErr
				return
			}
			preps[idx].spec.Channel = string(usedCh)
			preps[idx].spec.PlayerID = cred.PlayerID
			preps[idx].spec.Alias = cred.Alias
			preps[idx].spec.Token = cred.Token
		}(i)
	}
	wg.Wait()

	var failed []LaunchFailure
	var readySpecs []runtime.LaunchSpec
	var readyIDs []string
	for _, p := range preps {
		if p.err != nil {
			failed = append(failed, LaunchFailure{
				ID:      p.id,
				Label:   p.label,
				Channel: string(p.channel),
				Error:   p.err.Error(),
			})
			continue
		}
		readySpecs = append(readySpecs, *p.spec)
		readyIDs = append(readyIDs, p.id)
	}

	// 多开排列且未强制全屏或显式指定显示模式时，默认切换为窗口化以便平铺/级联。
	multiLaunch := len(ids) > 1
	for i := range readySpecs {
		if multiLaunch && opts.LayoutMode != "" && opts.LayoutMode != "fullscreen" && opts.DisplayMode == "" {
			readySpecs[i].DisplayMode = "window"
		}
		if opts.DisplayMode != "" {
			readySpecs[i].DisplayMode = opts.DisplayMode
		}
		if opts.QualityMode != "" {
			readySpecs[i].QualityMode = opts.QualityMode
		}
		if opts.QualityFps > 0 {
			readySpecs[i].QualityFps = opts.QualityFps
		}
		if opts.AutoEnter != nil {
			v := *opts.AutoEnter
			readySpecs[i].AutoEnter = &v
		}
		if ov, ok := opts.SlotOverrides[readySpecs[i].InstanceID]; ok {
			if ov.DisplayMode != "" {
				readySpecs[i].DisplayMode = ov.DisplayMode
			}
			if ov.QualityMode != "" {
				readySpecs[i].QualityMode = ov.QualityMode
			}
			if ov.QualityFps > 0 {
				readySpecs[i].QualityFps = ov.QualityFps
			}
			if ov.AutoEnter != nil {
				v := *ov.AutoEnter
				readySpecs[i].AutoEnter = &v
			}
		}
	}

	if len(readySpecs) == 0 {
		msg := "所有账号启动准备均失败"
		if len(failed) > 0 {
			msg = failed[0].Error
		}
		return LaunchResult{Failed: failed, Skipped: skipped}, errors.New(msg)
	}
	if len(failed) > 0 && !opts.SkipFailed {
		return LaunchResult{Failed: failed, Skipped: skipped, NeedConfirm: true, ReadyIDs: readyIDs}, nil
	}

	insts, lErr := s.runtime.LaunchBatch(ctx, readySpecs)
	if lErr == nil && len(insts) > 0 {
		// 若批次中途触发多开连续失败熔断，将未继续拉起的剩余账号记入 skipped 以便前端清晰提示。
		if len(insts) < len(readySpecs) {
			launchedSet := make(map[string]bool, len(insts))
			for _, inst := range insts {
				if inst != nil {
					launchedSet[inst.InstanceID] = true
				}
			}
			for _, sp := range readySpecs {
				if !launchedSet[sp.InstanceID] {
					lbl := sp.Label
					if lbl == "" {
						lbl = sp.InstanceID
					}
					skipped = append(skipped, LaunchSkipped{
						ID:     sp.InstanceID,
						Label:  lbl,
						Reason: "launch_breaker",
					})
				}
			}
		}
		if !opts.SuppressAutoArrange && (len(insts) > 1 || opts.LayoutMode != "") {
			mode := opts.LayoutMode
			if mode == "" {
				mode = cfg.DefaultLayoutMode
			}
			smallWin := cfg.SmallWindow
			if opts.SmallWindow != nil {
				smallWin = *opts.SmallWindow
			}
			minW, minH := win.EngineMinW, win.EngineMinH
			if smallWin {
				minW, minH = cfg.SmallWindowMinW, cfg.SmallWindowMinH
			}
			launchedIDs := make([]string, 0, len(insts))
			for _, inst := range insts {
				if inst != nil {
					launchedIDs = append(launchedIDs, inst.InstanceID)
				}
			}
			s.runtime.ArrangeWhenReady(launchedIDs, mode, opts.Cols, opts.Rows, smallWin, minW, minH)
		}
		if len(insts) > 1 || len(s.runtime.List()) > 1 {
			if cfg.MouseArbiter && s.guard != nil {
				s.guard.ArmMouseArbiter(cfg.MouseArbiterMin)
			}
		}
		s.RefreshWall()
	}
	return LaunchResult{Instances: insts, Failed: failed, Skipped: skipped, ReadyIDs: readyIDs}, lErr
}

// dedupeLaunchIDs 在多选与启动前自动识别并去重同一游戏账号：
// 1) 同时包含本机当前 Steam (steam-current) 与匹配当前 SteamID64 的网页/扫码或关联账号时，保留原生 steam-current 并跳过重复项；
// 2) 同时包含同 TgcUUID 或同 SteamID 的多个已添加账号时，保留先出现的账号并跳过重复项；
// 3) 若冲突账号已在运行中，多开自动跳过、单开返回防顶号提示。
func (s *Service) dedupeLaunchIDs(rawIDs []string, steamSt win.SteamStatus) ([]string, []LaunchSkipped, error) {
	allAccs, _ := s.store.ListAccounts()
	accByID := make(map[string]Account, len(allAccs))
	for _, a := range allAccs {
		accByID[a.ID] = a
	}

	hasCurrentSteam := false
	for _, id := range rawIDs {
		if id == CurrentSteamAccountID {
			hasCurrentSteam = true
			break
		}
	}

	activeSteamID := strings.TrimSpace(steamSt.SteamID64)
	runningByID := make(map[string]runtime.Instance)
	runningSteamCurrent := false
	runningMatchCurrentSteamLabel := ""
	runningMatchCurrentSteamID := ""
	if s.runtime != nil {
		for _, inst := range s.runtime.List() {
			runningByID[inst.InstanceID] = inst
			if inst.InstanceID == CurrentSteamAccountID {
				runningSteamCurrent = true
			} else if activeSteamID != "" {
				if acc, ok := accByID[inst.InstanceID]; ok && AccountMatchesSteamID(acc, activeSteamID) {
					runningMatchCurrentSteamID = acc.ID
					runningMatchCurrentSteamLabel = acc.Label
				}
			}
		}
	}

	kept := make([]string, 0, len(rawIDs))
	var skipped []LaunchSkipped
	seenID := make(map[string]bool, len(rawIDs))
	seenUUID := make(map[string]struct{ id, label string })
	seenSteamID := make(map[string]struct{ id, label string })

	if hasCurrentSteam && activeSteamID != "" {
		seenSteamID[activeSteamID] = struct{ id, label string }{id: CurrentSteamAccountID, label: "Steam"}
	}

	for _, id := range rawIDs {
		if seenID[id] {
			continue
		}
		seenID[id] = true

		if inst, running := runningByID[id]; running {
			lbl := inst.Label
			if lbl == "" {
				if id == CurrentSteamAccountID {
					lbl = "Steam"
				} else if acc, ok := accByID[id]; ok {
					lbl = acc.Label
				} else {
					lbl = id
				}
			}
			win.Logf("[launch] 运行中追加：跳过已在运行的账号 %s", lbl)
			skipped = append(skipped, LaunchSkipped{
				ID:        id,
				Label:     lbl,
				Reason:    "already_running",
				KeptID:    id,
				KeptLabel: lbl,
			})
			continue
		}

		if id == CurrentSteamAccountID {
			if runningMatchCurrentSteamID != "" {
				skipped = append(skipped, LaunchSkipped{
					ID:        CurrentSteamAccountID,
					Label:     "Steam",
					Reason:    "running_same_steam",
					KeptID:    runningMatchCurrentSteamID,
					KeptLabel: runningMatchCurrentSteamLabel,
				})
				continue
			}
			kept = append(kept, id)
			continue
		}

		acc, ok := accByID[id]
		if !ok {
			kept = append(kept, id)
			continue
		}

		if activeSteamID != "" && AccountMatchesSteamID(acc, activeSteamID) {
			if hasCurrentSteam {
				win.Logf("[launch] 自动去重：跳过与当前本机 Steam 相同的账号 %s，保留原生 Steam 启动", acc.Label)
				skipped = append(skipped, LaunchSkipped{
					ID:        acc.ID,
					Label:     acc.Label,
					Reason:    "same_as_current_steam",
					KeptID:    CurrentSteamAccountID,
					KeptLabel: "Steam",
				})
				continue
			}
			if runningSteamCurrent {
				skipped = append(skipped, LaunchSkipped{
					ID:        acc.ID,
					Label:     acc.Label,
					Reason:    "running_current_steam",
					KeptID:    CurrentSteamAccountID,
					KeptLabel: "Steam",
				})
				continue
			}
		}

		if uid := strings.TrimSpace(acc.TgcUUID); uid != "" {
			if prev, dup := seenUUID[uid]; dup {
				win.Logf("[launch] 自动去重：跳过与 %s 相同游戏 UUID 的账号 %s", prev.label, acc.Label)
				skipped = append(skipped, LaunchSkipped{
					ID:        acc.ID,
					Label:     acc.Label,
					Reason:    "same_account",
					KeptID:    prev.id,
					KeptLabel: prev.label,
				})
				continue
			}
			seenUUID[uid] = struct{ id, label string }{id: acc.ID, label: acc.Label}
		}

		dupSteam := false
		for _, b := range acc.Bindings {
			if b.Channel != auth.ChannelSteam || strings.TrimSpace(b.PlayerID) == "" {
				continue
			}
			sid := strings.TrimSpace(b.PlayerID)
			if prev, exists := seenSteamID[sid]; exists {
				win.Logf("[launch] 自动去重：跳过与 %s 相同 SteamID 的账号 %s", prev.label, acc.Label)
				skipped = append(skipped, LaunchSkipped{
					ID:        acc.ID,
					Label:     acc.Label,
					Reason:    "same_account",
					KeptID:    prev.id,
					KeptLabel: prev.label,
				})
				dupSteam = true
				break
			}
		}
		if dupSteam {
			continue
		}
		for _, b := range acc.Bindings {
			if b.Channel == auth.ChannelSteam && strings.TrimSpace(b.PlayerID) != "" {
				seenSteamID[strings.TrimSpace(b.PlayerID)] = struct{ id, label string }{id: acc.ID, label: acc.Label}
			}
		}
		kept = append(kept, id)
	}

	if len(kept) == 0 && len(skipped) > 0 {
		sk := skipped[0]
		switch sk.Reason {
		case "already_running":
			if len(skipped) == 1 {
				return nil, skipped, fmt.Errorf("账号「%s」已在运行中", sk.Label)
			}
			names := make([]string, 0, len(skipped))
			for _, item := range skipped {
				names = append(names, item.Label)
			}
			return nil, skipped, fmt.Errorf("所选账号均已在运行中（%s）", strings.Join(names, "、"))
		case "running_current_steam":
			return nil, skipped, fmt.Errorf("账号「%s」与正在运行的当前 Steam 客户端为同一账号，已阻止重复启动以防顶号", sk.Label)
		case "running_same_steam":
			return nil, skipped, fmt.Errorf("当前 Steam 客户端登录的账号与正在运行的「%s」为同一账号，已阻止重复启动以防顶号", sk.KeptLabel)
		}
	}
	return kept, skipped, nil
}

func (s *Service) acquireWithFailover(ctx context.Context, acc *Account, cands []auth.Channel, interactiveFallback bool) (*auth.Credential, auth.Channel, error) {
	var errs []string
	for i, ch := range cands {
		cred, err := s.acquireChannel(ctx, acc.ID, ch, true, true, 12)
		if err == nil {
			if i > 0 {
				win.Logf("[launch] 账号 %s 主渠道失败，已自动切换备用渠道 %s 静默登录成功", acc.Label, ch)
			}
			return cred, ch, nil
		}
		s.store.SetBindingError(acc.ID, ch, err.Error())
		errs = append(errs, fmt.Sprintf("%s: %v", ch, err))
	}
	if interactiveFallback {
		cred, err := s.acquireChannel(ctx, acc.ID, acc.Channel, false, false, 0)
		if err == nil {
			return cred, acc.Channel, nil
		}
		s.store.SetBindingError(acc.ID, acc.Channel, err.Error())
		errs = append(errs, fmt.Sprintf("%s(交互): %v", acc.Channel, err))
	}
	if len(errs) == 0 {
		return nil, "", errors.New("当前账号没有已授权的可用登录渠道")
	}
	return nil, "", errors.New(errs[len(errs)-1])
}

func candidateChannels(acc Account, autoFailover bool) []auth.Channel {
	out := []auth.Channel{}
	primaryAuthorized := false
	for _, b := range acc.Bindings {
		if b.Channel == acc.Channel && (b.Authorized || b.LastLoginAt != "") {
			primaryAuthorized = true
			break
		}
	}
	if primaryAuthorized || len(acc.Bindings) == 0 {
		out = append(out, acc.Channel)
	}
	if !autoFailover && len(out) > 0 {
		return out
	}
	others := make([]ChannelBinding, 0, len(acc.Bindings))
	for _, b := range acc.Bindings {
		if b.Channel == acc.Channel {
			continue
		}
		if !b.Authorized && b.LastLoginAt == "" {
			continue
		}
		others = append(others, b)
	}
	sort.SliceStable(others, func(i, j int) bool {
		if others[i].TokenValid != others[j].TokenValid {
			return others[i].TokenValid
		}
		if others[i].SessionSaved != others[j].SessionSaved {
			return others[i].SessionSaved
		}
		return others[i].LastLoginAt > others[j].LastLoginAt
	})
	for _, b := range others {
		out = append(out, b.Channel)
	}
	return out
}

func (s *Service) buildBaseSpec(id, label string, cfg Config, mirrorRoot string, ch auth.Channel, steamFree, skipHook bool, proxy string, env map[string]string, acc *Account) *runtime.LaunchSpec {
	qMode := runtime.NormalizeQualityMode(cfg.DefaultQualityMode)
	qFps := cfg.DefaultQualityFps
	dMode := cfg.DefaultDisplayMode
	autoEnt := cfg.AutoEnter
	if acc != nil {
		if acc.QualityMode != "" {
			qMode = runtime.NormalizeQualityMode(acc.QualityMode)
		}
		if acc.QualityFps > 0 {
			qFps = acc.QualityFps
		}
		if acc.DisplayMode != "" {
			dMode = acc.DisplayMode
		}
		switch acc.AutoEnterMode {
		case "on":
			autoEnt = true
		case "off":
			autoEnt = false
		}
	}
	return &runtime.LaunchSpec{
		InstanceID:        id,
		Label:             label,
		GameDir:           cfg.GameDir,
		MirrorDir:         mirrorSlotDir(mirrorRoot, id),
		Channel:           string(ch),
		SteamFree:         steamFree,
		SkipHook:          skipHook,
		LaunchStagger:     cfg.LaunchStagger(),
		MaxLaunchFailures: cfg.MaxConsecutiveLaunchFailures(),
		QualityMode:       qMode,
		QualityFps:        qFps,
		DisplayMode:       dMode,
		AutoEnter:         &autoEnt,
		ProxyURL:          proxy,
		Env:               env,
		MaskTitle:         cfg.MaskTitles,
		Locale:            cfg.Locale,
		SteamLang:         cfg.SteamGameLang,
	}
}

// mirrorSlotDir 保证隔离镜像的完整路径始终包含 "steam" 字样，兼容按路径区分国际服/国服的外部注入 DLL（如 ThatSkyHelper）。
func mirrorSlotDir(mirrorRoot, id string) string {
	if strings.Contains(strings.ToLower(mirrorRoot), "steam") || strings.Contains(strings.ToLower(id), "steam") {
		return filepath.Join(mirrorRoot, id)
	}
	return filepath.Join(mirrorRoot, "steam-"+id)
}
