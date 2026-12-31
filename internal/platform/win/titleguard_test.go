// @summary 单元测试：验证游戏主窗启动期标题守卫的默认标题识别、同步改名与按需协程退出
package win

import (
	"fmt"
	"os"
	"runtime"
	"syscall"
	"testing"
	"time"
	"unsafe"
)

const (
	testWMDestroy          = 0x0002
	testWSOverlappedWindow = 0x00CF0000
)

var (
	procUnregisterClassW = user32.NewProc("UnregisterClassW")

	testSkyWndProcCb = syscall.NewCallback(func(hwnd, msg, wParam, lParam uintptr) uintptr {
		if msg == testWMDestroy {
			_, _, _ = procPostQuitMessage.Call(0)
			return 0
		}
		r, _, _ := procDefWindowProcW.Call(hwnd, msg, wParam, lParam)
		return r
	})
)

// startTestSkyWindow 在独立的锁定 OS 线程中创建真实隐藏的 TgcMainWindow 窗口并运行消息循环，
// 返回窗口句柄及用于发送 WM_CLOSE 并注销窗口类的清理函数。
func startTestSkyWindow(t *testing.T, initialTitle string) (uintptr, func()) {
	t.Helper()

	type initRes struct {
		hwnd uintptr
		err  error
	}
	ready := make(chan initRes, 1)
	done := make(chan struct{})

	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		defer close(done)

		clsPtr, err := syscall.UTF16PtrFromString(SkyWindowClass)
		if err != nil {
			ready <- initRes{err: fmt.Errorf("编码窗口类名失败: %w", err)}
			return
		}
		titlePtr, err := syscall.UTF16PtrFromString(initialTitle)
		if err != nil {
			ready <- initRes{err: fmt.Errorf("编码窗口标题失败: %w", err)}
			return
		}

		hInst, _, _ := procGetModuleHandleW.Call(0)
		wc := wndClassExW{
			cbSize:        uint32(unsafe.Sizeof(wndClassExW{})),
			lpfnWndProc:   testSkyWndProcCb,
			hInstance:     hInst,
			lpszClassName: clsPtr,
		}
		regAtom, _, regErr := procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))
		if regAtom != 0 {
			defer func() {
				_, _, _ = procUnregisterClassW.Call(uintptr(unsafe.Pointer(clsPtr)), hInst)
				runtime.KeepAlive(clsPtr)
			}()
		}

		hwnd, _, createErr := procCreateWindowExW.Call(
			0,
			uintptr(unsafe.Pointer(clsPtr)),
			uintptr(unsafe.Pointer(titlePtr)),
			testWSOverlappedWindow,
			0, 0, 200, 100,
			0, 0, hInst, 0,
		)
		runtime.KeepAlive(titlePtr)
		if hwnd == 0 {
			ready <- initRes{err: fmt.Errorf("CreateWindowExW 失败 (reg=%v, regErr=%v): %v", regAtom, regErr, createErr)}
			return
		}
		ready <- initRes{hwnd: hwnd}

		var msg winMsg
		for {
			r, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
			if int32(r) <= 0 {
				break
			}
			_, _, _ = procTranslateMessage.Call(uintptr(unsafe.Pointer(&msg)))
			_, _, _ = procDispatchMessageW.Call(uintptr(unsafe.Pointer(&msg)))
		}
	}()

	res := <-ready
	if res.err != nil {
		t.Fatalf("创建测试用 TgcMainWindow 失败: %v", res.err)
	}
	cleanup := func() {
		_, _, _ = procPostMessageW.Call(res.hwnd, wmClose, 0, 0)
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Errorf("等待测试窗口消息循环退出超时")
		}
	}
	return res.hwnd, cleanup
}

func TestSkyTitleHelpers(t *testing.T) {
	defaultTitles := []string{
		"",
		"Sky",
		"Sky: Children of Light",
		"Sky: Children of the Light",
		"光·遇",
	}
	for _, title := range defaultTitles {
		if !IsSkyDefaultTitle(title) {
			t.Fatalf("IsSkyDefaultTitle(%q) 应返回 true", title)
		}
	}

	customTitles := []string{
		"Sky · Main",
		"1 · 账号A",
	}
	for _, title := range customTitles {
		if IsSkyDefaultTitle(title) {
			t.Fatalf("IsSkyDefaultTitle(%q) 应返回 false", title)
		}
	}

	// 已登记标题非默认时优先使用已登记标题。
	if got := resolveGuardedTitle(1234, "Sky · 已登记", func(uint32) string { return "1 · 账号A" }); got != "Sky · 已登记" {
		t.Fatalf("resolveGuardedTitle 应保留非默认已登记标题，实际 got=%q", got)
	}

	// 已登记标题为默认标题时回退到 fallback 函数。
	if got := resolveGuardedTitle(1234, "Sky", func(pid uint32) string { return fmt.Sprintf("1 · 账号A (%d)", pid) }); got != "1 · 账号A (1234)" {
		t.Fatalf("resolveGuardedTitle 应跳过默认标题并回退到 fallback，实际 got=%q", got)
	}

	// fallback 也返回默认标题或为 nil 时兜底为 "Sky · <pid>"。
	if got := resolveGuardedTitle(5678, "", func(uint32) string { return "Sky: Children of Light" }); got != "Sky · 5678" {
		t.Fatalf("resolveGuardedTitle 应兜底为 Sky · <pid>，实际 got=%q", got)
	}
	if got := resolveGuardedTitle(9012, "光·遇", nil); got != "Sky · 9012" {
		t.Fatalf("resolveGuardedTitle(nil fallback) 应兜底为 Sky · <pid>，实际 got=%q", got)
	}
}

func TestEnsureAllSkyTitlesRenamed(t *testing.T) {
	StopTitleGuard()
	t.Cleanup(StopTitleGuard)

	hwnd, cleanup := startTestSkyWindow(t, SkyDefaultTitle)
	defer cleanup()

	pid := uint32(os.Getpid())
	renamed := EnsureAllSkyTitlesRenamed(func(gotPID uint32) string {
		if gotPID == pid {
			return "Sky · 单元测试号"
		}
		return fmt.Sprintf("Sky · %d", gotPID)
	})
	if renamed < 1 {
		t.Fatalf("EnsureAllSkyTitlesRenamed 返回值应 >= 1，实际=%d", renamed)
	}
	if got := getWindowTitleRaw(hwnd); got != "Sky · 单元测试号" {
		t.Fatalf("窗口标题未同步修改: got=%q want=%q", got, "Sky · 单元测试号")
	}
}

func TestWatchSkyWindowTitleOnceExitsAfterRename(t *testing.T) {
	StopTitleGuard()
	t.Cleanup(StopTitleGuard)

	hwnd, cleanup := startTestSkyWindow(t, "Sky")
	defer cleanup()

	const wantTitle = "Sky · 自动改名"
	WatchSkyWindowTitleOnce(uint32(os.Getpid()), wantTitle)

	deadline := time.Now().Add(2 * time.Second)
	for {
		curTitle := getWindowTitleRaw(hwnd)
		titleWatch.mu.Lock()
		running := titleWatch.running
		pendingLen := len(titleWatch.pending)
		titleWatch.mu.Unlock()

		if curTitle == wantTitle && !running && pendingLen == 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("超时未完成自动改名或协程未退出: title=%q running=%v pending=%d", curTitle, running, pendingLen)
		}
		time.Sleep(20 * time.Millisecond)
	}
}
