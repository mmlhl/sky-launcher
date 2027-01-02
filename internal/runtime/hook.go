// @summary 构造 W^X 双页跳板并在进服后自动还原虚表与释放内存
package runtime

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"

	"sky-launcher/internal/platform/win"
)

var channelEnums = map[string]uint32{
	"Google":   3,
	"Facebook": 6,
	"Apple":    7,
	"Nintendo": 9,
	"Huawei":   10,
	"Sony":     11,
	"Steam":    12,
	"Twitch":   13,
}

// ChannelEnum 将渠道名映射为 Sky.exe 内部枚举值。
func ChannelEnum(ch string) (uint32, bool) {
	v, ok := channelEnums[ch]
	return v, ok
}

// BuildHookPage 构造 8KB W^X 双页布局：Page 0 (RW 数据) + Page 1 (RX 跳板代码)。
func BuildHookPage(origSerializeVA uint64, chType uint32, playerID, token, alias string) (page []byte, offHook, offCount uint32) {
	const (
		offCred  = 0x0000
		offVtbl  = 0x0B00
		offOrig  = 0x0D00
		offType  = 0x0D08
		offCnt   = 0x0D0C
		offFalse = 0x1020
		offGetCr = 0x1030
		offEntry = 0x1040
	)
	buf := make([]byte, 0x2000)

	writeCStr := func(off, maxLen int, s string) {
		b := []byte(s)
		if len(b) >= maxLen {
			b = b[:maxLen-1]
		}
		copy(buf[off:], b)
	}
	binary.LittleEndian.PutUint32(buf[offCred:], chType)
	writeCStr(offCred+0x008, 64, playerID)
	writeCStr(offCred+0x048, 2560, token)
	writeCStr(offCred+0xA48, 128, alias)
	buf[offCred+0xAC8] = 0

	binary.LittleEndian.PutUint64(buf[offOrig:], origSerializeVA)
	binary.LittleEndian.PutUint32(buf[offType:], chType)
	binary.LittleEndian.PutUint32(buf[offCnt:], 0)

	copy(buf[offFalse:], []byte{0x31, 0xC0, 0xC3})
	copy(buf[offGetCr:], []byte{0x48, 0x8D, 0x05})
	getCrDisp := int32(offCred) - int32(offGetCr+7)
	binary.LittleEndian.PutUint32(buf[offGetCr+3:], uint32(getCrDisp))
	buf[offGetCr+7] = 0xC3

	var code []byte
	cur := func() int { return offEntry + len(code) }
	emitRIP := func(target int, prefix ...byte) {
		disp := int32(target) - int32(cur()+len(prefix)+4)
		code = append(code, prefix...)
		var b [4]byte
		binary.LittleEndian.PutUint32(b[:], uint32(disp))
		code = append(code, b[:]...)
	}
	appendBytes := func(b ...byte) { code = append(code, b...) }

	appendBytes(0x55, 0x53, 0x56, 0x57, 0x41, 0x54, 0x41, 0x55, 0x41, 0x56, 0x41, 0x57)
	appendBytes(0x48, 0x83, 0xEC, 0x28)
	appendBytes(0x49, 0x89, 0xCC, 0x49, 0x89, 0xD5, 0x4D, 0x89, 0xC6)
	emitRIP(offCnt, 0xFF, 0x05)
	appendBytes(0x41, 0x8B, 0x6C, 0x24, 0x68)
	emitRIP(offType, 0x8B, 0x05)
	appendBytes(0x41, 0x89, 0x44, 0x24, 0x68)
	appendBytes(0x31, 0xC0, 0x49, 0x8D, 0xBC, 0x24, 0x90, 0x00, 0x00, 0x00, 0xB9, 0x08, 0x00, 0x00, 0x00, 0xFC, 0xF3, 0x48, 0xAB)
	appendBytes(0x45, 0x31, 0xFF, 0x31, 0xDB)
	appendBytes(0x4D, 0x85, 0xED)
	jz1 := len(code)
	appendBytes(0x74, 0x00)
	appendBytes(0x4D, 0x8B, 0x7D, 0x30, 0x4D, 0x85, 0xFF)
	jz2 := len(code)
	appendBytes(0x74, 0x00)
	appendBytes(0x49, 0x8B, 0x1F, 0x48, 0x89, 0xDE)
	emitRIP(offVtbl, 0x48, 0x8D, 0x3D)
	appendBytes(0xB9, 0x20, 0x00, 0x00, 0x00, 0xF3, 0x48, 0xA5)
	emitRIP(offVtbl, 0x48, 0x8D, 0x3D)
	emitRIP(offFalse, 0x48, 0x8D, 0x05)
	appendBytes(0x48, 0x89, 0x47, 0x18)
	emitRIP(offGetCr, 0x48, 0x8D, 0x05)
	appendBytes(0x48, 0x89, 0x47, 0x30, 0x49, 0x89, 0x3F)

	callOrig := len(code)
	code[jz1+1] = byte(callOrig - (jz1 + 2))
	code[jz2+1] = byte(callOrig - (jz2 + 2))

	appendBytes(0x4C, 0x89, 0xE1, 0x4C, 0x89, 0xEA, 0x4D, 0x89, 0xF0)
	emitRIP(offOrig, 0xFF, 0x15)
	appendBytes(0x41, 0x89, 0x6C, 0x24, 0x68, 0x4D, 0x85, 0xFF)
	jz3 := len(code)
	appendBytes(0x74, 0x00)
	appendBytes(0x49, 0x89, 0x1F)
	done := len(code)
	code[jz3+1] = byte(done - (jz3 + 2))
	appendBytes(0x48, 0x83, 0xC4, 0x28, 0x41, 0x5F, 0x41, 0x5E, 0x41, 0x5D, 0x41, 0x5C, 0x5F, 0x5E, 0x5B, 0x5D, 0xC3)

	copy(buf[offEntry:], code)
	return buf, offEntry, offCnt
}

type hookResult struct {
	HWND              uintptr
	SteamClientLoaded bool
	HookCount         uint32
	HookCleaned       bool
	Connected         bool
	TgcUUID           string
}

var reTgcUUID = regexp.MustCompile(`(?m)^uuid:\s*([0-9a-fA-F-]{8,})`)

// ExtractTgcUUID 从 Sky.log 文本中提取服务端下发的游戏账号 UUID。
func ExtractTgcUUID(logText string) string {
	m := reTgcUUID.FindStringSubmatch(logText)
	if len(m) >= 2 {
		return strings.TrimSpace(m[1])
	}
	return ""
}

func waitNativeSteamLaunch(ctx context.Context, pid uint32, logPath, windowTitle string, autoEnter bool, onHWND func(uintptr)) (hookResult, error) {
	hwnd, connected := waitTitleAndWindow(ctx, pid, logPath, onHWND)
	if hwnd != 0 && windowTitle != "" {
		win.SetWindowTitle(hwnd, windowTitle)
	}
	if connected {
		claimEnteredWindow(pid, hwnd)
	}
	steamLoaded := checkSteamClientLoaded(pid)
	if hwnd != 0 && !connected && autoEnter {
		playDeadline := time.Now().Add(30 * time.Second)
		newHWND, conn, clickedAndGone, err := autoClickPlayButton(ctx, pid, hwnd, logPath, playDeadline, nil)
		hwnd = applyRefreshedHWND(hwnd, newHWND, windowTitle, onHWND)
		if err != nil {
			return hookResult{HWND: hwnd}, err
		}
		connected = conn
		if !connected && clickedAndGone {
			waitDeadline := playDeadline
			if maxWait := time.Now().Add(20 * time.Second); maxWait.Before(waitDeadline) {
				waitDeadline = maxWait
			}
			for time.Now().Before(waitDeadline) {
				if ctx.Err() != nil || !win.IsProcessAlive(pid) {
					break
				}
				if logHasConnected(logPath) {
					connected = true
					break
				}
				if !sleepCtx(ctx, 400*time.Millisecond) {
					break
				}
			}
		}
	}
	if connected {
		claimEnteredWindow(pid, hwnd)
	}
	var tgcUUID string
	if raw, err := os.ReadFile(logPath); err == nil {
		tgcUUID = ExtractTgcUUID(string(raw))
	}
	win.Logf("[runtime] 原生启动完成 pid=%d connected=%v steamLoaded=%v", pid, connected, steamLoaded)
	return hookResult{HWND: hwnd, SteamClientLoaded: steamLoaded, HookCleaned: true, Connected: connected, TgcUUID: tgcUUID}, nil
}

func waitAndInstallEarlyHook(ctx context.Context, pid uint32, logPath, windowTitle string, autoEnter bool, rvaSer, rvaVtbl, chType uint32, spec LaunchSpec, onHWND func(uintptr)) (hookResult, error) {
	hProc, err := win.OpenProcessRW(pid)
	if err != nil {
		return hookResult{}, fmt.Errorf("打开进程失败: %w", err)
	}
	defer win.CloseHandle(hProc)

	skyBase, err := waitForUnpackedSky(ctx, hProc, pid, logPath, rvaSer, rvaVtbl)
	if err != nil {
		win.Logf("[runtime] 等待解壳失败 pid=%d err=%v", pid, err)
		return hookResult{}, err
	}
	win.Logf("[runtime] Sky.exe 已解壳 pid=%d base=0x%X", pid, skyBase)

	origVA := uint64(skyBase) + uint64(rvaSer)
	pageBytes, offHook, offCount := BuildHookPage(origVA, chType, spec.PlayerID, spec.Token, spec.Alias)
	remotePage, err := win.VirtualAllocRW(hProc, 0x2000)
	if err != nil {
		return hookResult{}, fmt.Errorf("分配跳板页失败: %w", err)
	}
	if err := win.WriteMemory(hProc, remotePage, pageBytes); err != nil {
		_ = win.VirtualFree(hProc, remotePage)
		return hookResult{}, err
	}
	if _, err := win.VirtualProtectRX(hProc, remotePage+0x1000, 0x1000); err != nil {
		_ = win.VirtualFree(hProc, remotePage)
		return hookResult{}, fmt.Errorf("设置代码页 RX 失败: %w", err)
	}
	win.FlushInstructionCache(hProc, remotePage+0x1000, 0x1000)

	vtblAddr := skyBase + uintptr(rvaVtbl)
	if err := writeRemotePtr(hProc, vtblAddr, uint64(remotePage)+uint64(offHook)); err != nil {
		_ = win.VirtualFree(hProc, remotePage)
		return hookResult{}, err
	}
	win.Logf("[runtime] W^X Hook 已安装 pid=%d ch=%s", pid, spec.Channel)

	hwnd, connected := waitTitleAndWindow(ctx, pid, logPath, onHWND)
	if hwnd != 0 && windowTitle != "" {
		win.SetWindowTitle(hwnd, windowTitle)
	}
	if connected {
		claimEnteredWindow(pid, hwnd)
	}
	steamLoaded := checkSteamClientLoaded(pid)

	var loginErr bool
	if hwnd != 0 && !connected {
		playDeadline := time.Now().Add(30 * time.Second)
		checkState := func() (conn bool, lErr bool, cnt uint32) {
			cnt = readRemoteU32(hProc, remotePage+uintptr(offCount))
			if raw, err := os.ReadFile(logPath); err == nil {
				txt := string(raw)
				if strings.Contains(txt, "Connected to game server:") {
					return true, false, cnt
				}
				if cnt >= 1 && strings.Contains(txt, "Received a list of") {
					return true, false, cnt
				}
				if cnt >= 1 && strings.Contains(txt, "error_login") {
					return false, true, cnt
				}
			}
			return false, false, cnt
		}

		if autoEnter {
			newHWND, conn, _, err := autoClickPlayButton(ctx, pid, hwnd, logPath, playDeadline, func() (bool, bool) {
				conn, lErr, cnt := checkState()
				if conn {
					return true, true
				}
				if lErr {
					loginErr = true
					return false, true
				}
				if cnt >= 1 {
					return false, true
				}
				return false, false
			})
			hwnd = applyRefreshedHWND(hwnd, newHWND, windowTitle, onHWND)
			if err != nil && readRemoteU32(hProc, remotePage+uintptr(offCount)) == 0 {
				return hookResult{HWND: hwnd}, err
			}
			connected = conn
		}

		for !connected && !loginErr && time.Now().Before(playDeadline) {
			if ctx.Err() != nil || !win.IsProcessAlive(pid) {
				break
			}
			conn, lErr, _ := checkState()
			if conn {
				connected = true
				break
			}
			if lErr {
				loginErr = true
				break
			}
			if !sleepCtx(ctx, 400*time.Millisecond) {
				break
			}
		}
		if !connected && !loginErr && ctx.Err() == nil {
			conn, lErr, _ := checkState()
			connected = conn
			loginErr = lErr
		}
	}
	if connected {
		claimEnteredWindow(pid, hwnd)
	}

	cnt := readRemoteU32(hProc, remotePage+uintptr(offCount))
	var cleaned bool
	if connected || loginErr || cnt >= 1 {
		if err := writeRemotePtr(hProc, vtblAddr, origVA); err == nil {
			time.Sleep(150 * time.Millisecond)
			if win.VirtualFree(hProc, remotePage) == nil {
				cleaned = true
			}
		}
	}
	var tgcUUID string
	if raw, err := os.ReadFile(logPath); err == nil {
		tgcUUID = ExtractTgcUUID(string(raw))
	}
	win.Logf("[runtime] 流程结束 pid=%d connected=%v loginErr=%v hooks=%d cleaned=%v", pid, connected, loginErr, cnt, cleaned)
	return hookResult{HWND: hwnd, SteamClientLoaded: steamLoaded, HookCount: cnt, HookCleaned: cleaned, Connected: connected, TgcUUID: tgcUUID}, nil
}

var (
	autoEnterQueueMu   sync.Mutex
	claimedPlayMu      sync.Mutex
	claimedPlayWindows = make(map[uint32]uintptr) // pid -> hwnd（已进入游戏的受管进程窗口）
)

// claimEnteredWindow 记录已进入游戏（已 claim）的受管进程及其主窗口句柄。
func claimEnteredWindow(pid uint32, hwnd uintptr) {
	if pid == 0 {
		return
	}
	claimedPlayMu.Lock()
	if hwnd == 0 {
		if cur := claimedPlayWindows[pid]; cur != 0 {
			hwnd = cur
		}
	}
	claimedPlayWindows[pid] = hwnd
	claimedPlayMu.Unlock()
}

// notifyClaimedWindowsInactive 在排队点击当前窗口前，对其他已进入游戏的受管窗口补发失活通知，
// 防止刚进大厅的后台窗口残留焦点锁定在 40ms 点击间隙把光标拽回其中心。
func notifyClaimedWindowsInactive(excludePID uint32) {
	claimedPlayMu.Lock()
	if len(claimedPlayWindows) == 0 {
		claimedPlayMu.Unlock()
		return
	}
	type target struct {
		pid  uint32
		hwnd uintptr
	}
	targets := make([]target, 0, len(claimedPlayWindows))
	for pid, hwnd := range claimedPlayWindows {
		if pid == 0 || pid == excludePID {
			continue
		}
		if !win.IsProcessAlive(pid) {
			delete(claimedPlayWindows, pid)
			continue
		}
		targets = append(targets, target{pid: pid, hwnd: hwnd})
	}
	claimedPlayMu.Unlock()

	for _, t := range targets {
		h := t.hwnd
		if h == 0 {
			h = win.FindLargestVisibleWindow(t.pid)
			if h != 0 {
				claimedPlayMu.Lock()
				if _, ok := claimedPlayWindows[t.pid]; ok {
					claimedPlayWindows[t.pid] = h
				}
				claimedPlayMu.Unlock()
			}
		}
		if h != 0 {
			win.NotifyInactive(h)
		}
	}
}

// autoClickPlayButton 在预算内尝试自动识别并点击登录界面的 Play 按钮，直到连接成功、触发切屏、回调要求停止或超时。
func autoClickPlayButton(ctx context.Context, pid uint32, hwnd uintptr, logPath string, playDeadline time.Time, doneCheck func() (connected bool, stop bool)) (uintptr, bool, bool, error) {
	if !sleepCtx(ctx, 600*time.Millisecond) {
		return hwnd, false, false, ctx.Err()
	}

	clickDeadline := time.Now().Add(30 * time.Second)
	if !playDeadline.IsZero() && playDeadline.Before(clickDeadline) {
		clickDeadline = playDeadline
	}

	checkDone := func() (bool, bool) {
		if doneCheck != nil {
			return doneCheck()
		}
		if logHasConnected(logPath) {
			return true, true
		}
		return false, false
	}

	var bounceFocus bool
	for time.Now().Before(clickDeadline) {
		if ctx.Err() != nil {
			return hwnd, false, false, ctx.Err()
		}
		if !win.IsProcessAlive(pid) {
			return hwnd, false, false, nil
		}
		if conn, stop := checkDone(); stop {
			if conn {
				claimEnteredWindow(pid, hwnd)
			}
			return hwnd, conn, false, nil
		}

		if hwnd == 0 {
			hwnd = win.FindLargestVisibleWindow(pid)
		}
		if hwnd == 0 {
			if !sleepCtx(ctx, 350*time.Millisecond) {
				return hwnd, false, false, ctx.Err()
			}
			continue
		}

		autoEnterQueueMu.Lock()
		notifyClaimedWindowsInactive(pid)
		res := win.TryClickPlayButton(hwnd, pid, bounceFocus, 2*time.Second)
		if res.Clicked && res.Gone {
			claimEnteredWindow(pid, hwnd)
		}
		autoEnterQueueMu.Unlock()

		if res.Clicked && res.Gone {
			win.Logf("[runtime] 已自动点击 Play 按钮并切屏 pid=%d hwnd=0x%X bounce=%v", pid, hwnd, bounceFocus)
			return hwnd, false, true, nil
		}
		if ctx.Err() != nil {
			return hwnd, false, false, ctx.Err()
		}
		if !win.IsProcessAlive(pid) {
			return hwnd, false, false, nil
		}
		if conn, stop := checkDone(); stop {
			if conn {
				claimEnteredWindow(pid, hwnd)
			}
			return hwnd, conn, false, nil
		}

		if res.Yielded {
			if !sleepCtx(ctx, 250*time.Millisecond) {
				return hwnd, false, false, ctx.Err()
			}
			continue
		}
		if res.Found && !res.Gone {
			bounceFocus = true
			if !sleepCtx(ctx, 450*time.Millisecond) {
				return hwnd, false, false, ctx.Err()
			}
			continue
		}
		if !res.Found {
			if cur := win.FindLargestVisibleWindow(pid); cur != 0 {
				hwnd = cur
			}
		}
		if !sleepCtx(ctx, 350*time.Millisecond) {
			return hwnd, false, false, ctx.Err()
		}
	}

	win.Logf("[runtime] 自动点击 Play 按钮超时 pid=%d hwnd=0x%X", pid, hwnd)
	return hwnd, false, false, nil
}

func applyRefreshedHWND(cur, next uintptr, windowTitle string, onHWND func(uintptr)) uintptr {
	if next == 0 || next == cur {
		return cur
	}
	if windowTitle != "" {
		win.SetWindowTitle(next, windowTitle)
	}
	if onHWND != nil {
		onHWND(next)
	}
	return next
}

func logHasConnected(logPath string) bool {
	raw, err := os.ReadFile(logPath)
	return err == nil && strings.Contains(string(raw), "Connected to game server:")
}

func sleepCtx(ctx context.Context, d time.Duration) bool {
	if d <= 0 {
		return ctx.Err() == nil
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

func waitForUnpackedSky(ctx context.Context, hProc win.Handle, pid uint32, logPath string, rvaSer, rvaVtbl uint32) (uintptr, error) {
	deadline := time.Now().Add(45 * time.Second)
	for time.Now().Before(deadline) {
		if ctx.Err() != nil {
			return 0, ctx.Err()
		}
		if !win.IsProcessAlive(pid) {
			return 0, errors.New("Sky.exe 在解壳阶段提前退出")
		}
		if raw, err := os.ReadFile(logPath); err == nil && strings.Contains(string(raw), "Version:") {
			if mods, err := win.ListModuleBases(pid); err == nil {
				if base, ok := mods["sky.exe"]; ok {
					sig, e1 := win.ReadMemory(hProc, base+uintptr(rvaSer), len(SerializeSig))
					slot, e2 := win.ReadMemory(hProc, base+uintptr(rvaVtbl), 8)
					if e1 == nil && e2 == nil && bytes.Equal(sig, SerializeSig) &&
						len(slot) == 8 && binary.LittleEndian.Uint64(slot) == uint64(base)+uint64(rvaSer) {
						return base, nil
					}
				}
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	return 0, errors.New("等待 Sky.exe 解壳超时")
}

func waitTitleAndWindow(ctx context.Context, pid uint32, logPath string, onHWND func(uintptr)) (uintptr, bool) {
	var hwnd uintptr
	var notified bool
	var motd, connected bool
	deadline := time.Now().Add(60 * time.Second)
	for time.Now().Before(deadline) {
		if ctx.Err() != nil || !win.IsProcessAlive(pid) {
			break
		}
		if hwnd == 0 {
			hwnd = win.FindLargestVisibleWindow(pid)
			if hwnd != 0 && !notified {
				notified = true
				if onHWND != nil {
					onHWND(hwnd)
				}
			}
		}
		if raw, err := os.ReadFile(logPath); err == nil {
			txt := string(raw)
			if strings.Contains(txt, "ShowMOTD") {
				motd = true
			}
			if strings.Contains(txt, "Connected to game server:") {
				connected = true
			}
		}
		if hwnd != 0 && (motd || connected) {
			break
		}
		time.Sleep(300 * time.Millisecond)
	}
	return hwnd, connected
}

func checkSteamClientLoaded(pid uint32) bool {
	mods, _ := win.ListModuleBases(pid)
	for name := range mods {
		if strings.Contains(name, "steamclient") {
			return true
		}
	}
	return false
}

func writeRemotePtr(hProc win.Handle, addr uintptr, val uint64) error {
	oldProt, err := win.VirtualProtectRW(hProc, addr, 8)
	if err != nil {
		return err
	}
	var b [8]byte
	binary.LittleEndian.PutUint64(b[:], val)
	err = win.WriteMemory(hProc, addr, b[:])
	_, _ = win.VirtualProtect(hProc, addr, 8, oldProt)
	return err
}

func readRemoteU32(hProc win.Handle, addr uintptr) uint32 {
	if raw, err := win.ReadMemory(hProc, addr, 4); err == nil && len(raw) == 4 {
		return binary.LittleEndian.Uint32(raw)
	}
	return 0
}
