// @summary 轻量 WebView2 多容器停靠宿主：无边框深色窗口、槽位吸附、拖拽缩放与层级协调
package win

import (
	"encoding/json"
	"errors"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	webview2 "github.com/jchv/go-webview2"
)

// WebDockSlot 描述容器页面上报的单个游戏槽位（CSS 像素坐标）。
type WebDockSlot struct {
	AccountID string  `json:"account_id"`
	PID       uint32  `json:"pid"`
	HWND      uintptr `json:"hwnd"`
	Label     string  `json:"label"`
	Primary   bool    `json:"primary"`
	Visible   bool    `json:"visible"`
	X         float64 `json:"x"`
	Y         float64 `json:"y"`
	W         float64 `json:"w"`
	H         float64 `json:"h"`
}

// WebDockOptions 启动单个 WebView2 容器窗口的参数。
type WebDockOptions struct {
	DockID    string
	Title     string
	TargetURL string
	DataDir   string
	X, Y      int
	W, H      int
}

// WebDockRect 返回给前端的当前容器原生窗口物理像素矩形（供保存布局持久化）。
type WebDockRect struct {
	X         int  `json:"x"`
	Y         int  `json:"y"`
	W         int  `json:"w"`
	H         int  `json:"h"`
	Maximized bool `json:"maximized"`
}

const (
	dockMinWinW             = 480
	dockMinWinH             = 320
	dockDefaultWinW         = 1280
	dockDefaultWinH         = 760
	dockSwpShowWindow       = 0x0040
	dockSwShowNoActivate    = 4
	dockDwmwaCloaked        = 14
	dockGwHwndNext          = 2
	dockGwHwndPrev          = 3
	dockGwOwner             = 4
	dockHwndTopmost         = ^uintptr(0)     // (HWND)-1
	dockHwndNoTopmost       = ^uintptr(0) - 1 // (HWND)-2
	dockRdwInvalidate       = 0x0001
	dockRdwAllChildren      = 0x0080
	dockRdwFrame            = 0x0400
	dockWmWindowPosChanging = 0x0046
	dockWmWindowPosChanged  = 0x0047
	dockWmDestroy           = 0x0002
	dockSizeMinimized       = 1
	dockSubclassID          = 0x444F434B // "DOCK"
	dockThumbMaxWidth       = 960
	dockThumbTimeout        = 180 * time.Millisecond

	dockCoinitApartmentThreaded = 0x2
	dockClsctxInprocServer      = 0x1
	dockENotImpl                = 0x80004001
	dockErrChangedMode          = 0x80010106
)

var (
	dockComctl32                 = syscall.NewLazyDLL("comctl32.dll")
	dockProcGetWindow            = user32.NewProc("GetWindow")
	dockProcGetClassNameW        = user32.NewProc("GetClassNameW")
	dockProcRedrawWindow         = user32.NewProc("RedrawWindow")
	dockProcUnhookWinEvent       = user32.NewProc("UnhookWinEvent")
	dockProcSetWindowSubclass    = dockComctl32.NewProc("SetWindowSubclass")
	dockProcRemoveWindowSubclass = dockComctl32.NewProc("RemoveWindowSubclass")
	dockProcDefSubclassProc      = dockComctl32.NewProc("DefSubclassProc")

	dockProcCoInitializeEx   = ole32.NewProc("CoInitializeEx")
	dockProcCoCreateInstance = ole32.NewProc("CoCreateInstance")
)

type dockWindowPos struct {
	hwnd            uintptr
	hwndInsertAfter uintptr
	x               int32
	y               int32
	cx              int32
	cy              int32
	flags           uint32
}

type dockAttachedSlot struct {
	pid           uint32
	hwnd          uintptr
	localRc       windowRect // 相对容器客户区左上角的物理像素矩形
	screenRc      windowRect // 最近一次下发的屏幕物理矩形
	visible       bool
	stripped      bool
	taskbarHidden bool
}

type dockHostRuntime struct {
	mu                 sync.Mutex
	hwnd               uintptr
	wv                 webview2.WebView
	dockID             string
	coverMode          bool
	swapAnimating      bool
	swapAnimSeq        uint64
	swapTracks         []dockSwapTrack
	minimized          bool
	minimizedAt        time.Time
	dragBusy           bool
	inInternalZSync    bool
	slots              []dockAttachedSlot
	byHwnd             map[uintptr]int
	activeGame         uintptr
	lastFocusedPID     uint32
	lastFocusNotifyPID uint32
	lastFocusNotifyAt  time.Time
	rectVerifySeq      atomic.Uint64
	lastWinX           int32
	lastWinY           int32
	lastWinW           int32
	lastWinH           int32
	lastCSSW           float64
	lastCSSH           float64
	lastSlots          []WebDockSlot
	previewCache       *dockPreviewCache
	thumbRenderBusy    atomic.Bool
	livePrevBusy       atomic.Bool
	lastLivePrevAt     atomic.Int64
	closeRequested     atomic.Bool
	watchStop          chan struct{}
}

var (
	dockActiveHostMu sync.Mutex
	dockActiveHost   *dockHostRuntime
)

// dockSafeDirName 将容器 ID 清洗为可安全用作目录名的字符串。
func dockSafeDirName(id string) string {
	var b strings.Builder
	for _, r := range id {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	if b.Len() == 0 {
		return "default"
	}
	return b.String()
}

func dockAlive(hwnd uintptr) bool {
	if hwnd == 0 {
		return false
	}
	ok, _, _ := procIsWindow.Call(hwnd)
	return ok != 0
}

func dockInt32Param(v int32) uintptr {
	return uintptr(uint32(v))
}

func dockAbs32(v int32) int32 {
	if v < 0 {
		return -v
	}
	return v
}

func dockRectDrift(actual rect, target windowRect, tol int32) bool {
	return dockAbs32(actual.Left-target.left) > tol ||
		dockAbs32(actual.Top-target.top) > tol ||
		dockAbs32((actual.Right-actual.Left)-(target.right-target.left)) > tol ||
		dockAbs32((actual.Bottom-actual.Top)-(target.bottom-target.top)) > tol
}

func dockSizeDrift(actual rect, target windowRect, tol int32) bool {
	return dockAbs32((actual.Right-actual.Left)-(target.right-target.left)) > tol ||
		dockAbs32((actual.Bottom-actual.Top)-(target.bottom-target.top)) > tol
}

// dockApplyWindowRect 按目标尺寸智能决定是否携带 SWP_NOSENDCHANGING：
// 仅小窗口（低于引擎 1024x720 下限）使用 SWP_NOSENDCHANGING 绕过引擎限制；
// 大主区走标准 SetWindowPos，确保游戏收到完整 WM_WINDOWPOSCHANGING / WM_SIZE 并正确放大画布。
func dockApplyWindowRect(hwnd uintptr, target windowRect, skipSize bool) {
	gw := target.right - target.left
	gh := target.bottom - target.top
	if hwnd == 0 || gw <= 20 || gh <= 20 {
		return
	}
	flags := uintptr(swpNoZOrder | swpNoActivate | swpAsyncWindowPos)
	if skipSize {
		flags |= swpNoSize
	} else if int(gw) < EngineMinW || int(gh) < EngineMinH {
		flags |= swpNoSendChanging
	}
	procSetWindowPos.Call(hwnd, 0,
		dockInt32Param(target.left), dockInt32Param(target.top),
		dockInt32Param(gw), dockInt32Param(gh), flags)
}

// dockWakeWindowSurface 唤醒因屏外停放或启动期缩放而暂停提交的 Vulkan/DWM 交换链表面：
// 通过 1px 微调回弹触发真实 WM_SIZE 投递，并辅以 RedrawWindow 刷新非客户区与客户区。
func dockWakeWindowSurface(hwnd uintptr, target windowRect) {
	gw := target.right - target.left
	gh := target.bottom - target.top
	if hwnd == 0 || gw <= 24 || gh <= 24 || !dockAlive(hwnd) {
		return
	}
	if iconic, _, _ := procIsIconic.Call(hwnd); iconic != 0 {
		return
	}
	nudge := target
	nudge.right = target.right - 1
	dockApplyWindowRect(hwnd, nudge, false)
	time.Sleep(16 * time.Millisecond)
	if !dockAlive(hwnd) {
		return
	}
	dockApplyWindowRect(hwnd, target, false)
	dockProcRedrawWindow.Call(hwnd, 0, 0, dockRdwInvalidate|dockRdwAllChildren|dockRdwFrame)
}

var (
	dockFindMu       sync.Mutex
	dockFindTarget   uint32
	dockFindBestHWND uintptr
	dockFindBestArea int64
	dockFindEnumCb   = syscall.NewCallback(func(hwnd, _ uintptr) uintptr {
		var wpid uint32
		_, _, _ = procGetWindowThread.Call(hwnd, uintptr(unsafe.Pointer(&wpid)))
		if wpid != dockFindTarget {
			return 1
		}
		if vis, _, _ := procIsWindowVisible.Call(hwnd); vis == 0 {
			return 1
		}
		ex, _, _ := procGetWindowLongPtr.Call(hwnd, gwlExStyle)
		if ex&wsExToolWindow != 0 {
			return 1
		}
		var rc rect
		if ok, _, _ := procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&rc))); ok == 0 {
			return 1
		}
		w := int64(rc.Right - rc.Left)
		h := int64(rc.Bottom - rc.Top)
		if w < 60 || h < 40 {
			return 1
		}
		if area := w * h; area > dockFindBestArea {
			dockFindBestArea = area
			dockFindBestHWND = hwnd
		}
		return 1
	})
)

// dockFindGameWindow 优先使用 FindLargestVisibleWindow，若窗口被缩成极小副窗（高 <= 150px）则放宽阈值回退查找。
func dockFindGameWindow(pid uint32) uintptr {
	if pid == 0 {
		return 0
	}
	if h := FindLargestVisibleWindow(pid); h != 0 {
		return h
	}
	dockFindMu.Lock()
	defer dockFindMu.Unlock()
	dockFindTarget = pid
	dockFindBestHWND = 0
	dockFindBestArea = 0
	_, _, _ = procEnumWindows.Call(dockFindEnumCb, 0)
	return dockFindBestHWND
}

func dockIsTopmost(hwnd uintptr) bool {
	if hwnd == 0 {
		return false
	}
	ex, _, _ := procGetWindowLongPtr.Call(hwnd, gwlExStyle)
	return ex&wsExTopmost != 0
}

func dockIsCloaked(hwnd uintptr) bool {
	if hwnd == 0 {
		return false
	}
	var cloaked uint32
	hr, _, _ := procDwmGetWinAttr.Call(hwnd, dockDwmwaCloaked, uintptr(unsafe.Pointer(&cloaked)), unsafe.Sizeof(cloaked))
	return hr == 0 && cloaked != 0
}

func dockWindowClassName(hwnd uintptr) string {
	if hwnd == 0 {
		return ""
	}
	var buf [96]uint16
	n, _, _ := dockProcGetClassNameW.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	if n == 0 {
		return ""
	}
	return syscall.UTF16ToString(buf[:n])
}

// dockIsIgnoredTransientClass 识别系统输入法、弹出菜单、任务栏与预览浮层等不应视为“外部遮挡应用”的系统瞬态窗。
func dockIsIgnoredTransientClass(cls string) bool {
	switch cls {
	case "IME", "MSCTFIME UI", "CiceroUIWndFrame", "CiceroUIWndFrame-IME",
		"#32768", "tooltips_class32",
		"Shell_TrayWnd", "Shell_SecondaryTrayWnd", "TaskListThumbnailWnd",
		"NotifyIconOverflowWindow", "Progman", "WorkerW":
		return true
	}
	return false
}

// dockBuildOwnSets 构建容器与全部纳管游戏窗口的句柄集、可见列表与己方 PID 集（供 Z 序健康检查与预览复用）。
func dockBuildOwnSets(containerHwnd uintptr, slots []dockAttachedSlot) (vis []uintptr, allOwn map[uintptr]bool, ownPIDs map[uint32]bool) {
	allOwn = make(map[uintptr]bool, len(slots)+1)
	ownPIDs = make(map[uint32]bool, len(slots)+1)
	if containerHwnd != 0 {
		allOwn[containerHwnd] = true
	}
	if selfPID := uint32(os.Getpid()); selfPID != 0 {
		ownPIDs[selfPID] = true
	}
	vis = make([]uintptr, 0, len(slots))
	for _, sl := range slots {
		if sl.pid != 0 {
			ownPIDs[sl.pid] = true
		}
		if sl.hwnd != 0 && dockAlive(sl.hwnd) {
			allOwn[sl.hwnd] = true
			if p := wallWindowPID(sl.hwnd); p != 0 {
				ownPIDs[p] = true
			}
			if sl.visible {
				vis = append(vis, sl.hwnd)
			}
		}
	}
	return vis, allOwn, ownPIDs
}

// dockIsForeignVisibleWindow 判断句柄是否为会真正遮挡画面的外部非置顶可见窗口。
// 排除己方游戏/容器同进程弹窗（如冥想输入框、游戏子窗）、归属己方窗口的 Owned 浮层、
// 输入法/菜单/任务栏缩略图等瞬态系统窗，从根源杜绝冥想、按 Alt 或点任务栏触发误判闪烁。
func dockIsForeignVisibleWindow(hwnd uintptr, ownSet map[uintptr]bool, ownPIDs map[uint32]bool) bool {
	if hwnd == 0 || ownSet[hwnd] || !dockAlive(hwnd) || dockIsTopmost(hwnd) {
		return false
	}
	if len(ownPIDs) > 0 {
		if p := wallWindowPID(hwnd); p != 0 && ownPIDs[p] {
			return false
		}
	}
	if owner, _, _ := dockProcGetWindow.Call(hwnd, dockGwOwner); owner != 0 {
		if ownSet[owner] {
			return false
		}
		if len(ownPIDs) > 0 {
			if op := wallWindowPID(owner); op != 0 && ownPIDs[op] {
				return false
			}
		}
	}
	if vis, _, _ := procIsWindowVisible.Call(hwnd); vis == 0 {
		return false
	}
	if iconic, _, _ := procIsIconic.Call(hwnd); iconic != 0 {
		return false
	}
	if dockIsCloaked(hwnd) {
		return false
	}
	ex, _, _ := procGetWindowLongPtr.Call(hwnd, gwlExStyle)
	if ex&(wsExToolWindow|wsExNoActivate) != 0 {
		return false
	}
	if dockIsIgnoredTransientClass(dockWindowClassName(hwnd)) {
		return false
	}
	r, ok := getWindowRect(hwnd)
	if !ok {
		return false
	}
	return r.Right-r.Left > 16 && r.Bottom-r.Top > 16
}

// dockWindowUsable 判断句柄是否为指定进程当前可纳管的游戏主窗口。
func dockWindowUsable(hwnd uintptr, pid uint32) bool {
	if hwnd == 0 || !dockAlive(hwnd) {
		return false
	}
	if pid != 0 && wallWindowPID(hwnd) != pid {
		return false
	}
	ex, _, _ := procGetWindowLongPtr.Call(hwnd, gwlExStyle)
	if ex&wsExToolWindow != 0 {
		return false
	}
	if iconic, _, _ := procIsIconic.Call(hwnd); iconic != 0 {
		return true
	}
	if vis, _, _ := procIsWindowVisible.Call(hwnd); vis == 0 {
		return false
	}
	r, ok := getWindowRect(hwnd)
	if !ok {
		return false
	}
	return r.Right-r.Left >= 16 && r.Bottom-r.Top >= 16
}

// dockClientRect 读取容器客户区在屏幕物理像素坐标系下的矩形。
func dockClientRect(hwnd uintptr) (windowRect, bool) {
	var cr windowRect
	if ret, _, _ := procGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&cr))); ret != 0 && cr.right > cr.left && cr.bottom > cr.top {
		var origin point
		if r2, _, _ := procClientToScreen.Call(hwnd, uintptr(unsafe.Pointer(&origin))); r2 != 0 {
			return windowRect{
				left:   origin.X,
				top:    origin.Y,
				right:  origin.X + cr.right,
				bottom: origin.Y + cr.bottom,
			}, true
		}
	}
	if r, ok := getWindowRect(hwnd); ok {
		return windowRect{left: r.Left, top: r.Top, right: r.Right, bottom: r.Bottom}, true
	}
	return windowRect{}, false
}

// dockCollapsedRect 将折叠/隐藏槽位安全钳制在实心容器内部，由容器底窗完全遮盖。
func dockCollapsedRect(container, cur windowRect) windowRect {
	cw := container.right - container.left
	ch := container.bottom - container.top
	if cw <= 0 || ch <= 0 {
		return cur
	}
	gw := cur.right - cur.left
	gh := cur.bottom - cur.top
	if gw <= 20 || gh <= 20 {
		gw = cw - 16
		gh = ch - 16
		if gw < 120 {
			gw = cw
		}
		if gh < 68 {
			gh = ch
		}
	}
	maxW := cw - 16
	maxH := ch - 16
	if maxW < 120 {
		maxW = cw
	}
	if maxH < 68 {
		maxH = ch
	}
	if gw > maxW {
		gw = maxW
	}
	if gh > maxH {
		gh = maxH
	}
	x, y := cur.left, cur.top
	if cur.right <= cur.left || cur.bottom <= cur.top ||
		x < container.left || y < container.top || x+gw > container.right || y+gh > container.bottom {
		x = container.left + (cw-gw)/2
		y = container.top + (ch-gh)/2
	}
	return windowRect{left: x, top: y, right: x + gw, bottom: y + gh}
}

// dockResolveWindowRect 解析容器初始矩形：宽高非法时回退默认尺寸并居中于主屏工作区，
// 其余情况按显示器工作区夹紧，避免落到屏外。
func dockResolveWindowRect(x, y, w, h int) (int, int, int, int) {
	if w <= 0 || h <= 0 {
		w, h = dockDefaultWinW, dockDefaultWinH
		wa := currentMonitorWorkArea()
		if wa.W > 0 && w > wa.W {
			w = wa.W
		}
		if wa.H > 0 && h > wa.H {
			h = wa.H
		}
		x = wa.X + (wa.W-w)/2
		y = wa.Y + (wa.H-h)/2
	}
	r := WindowRect{X: x, Y: y, W: w, H: h}
	if mons := ListMonitors(); len(mons) > 0 {
		r = ClampRectToMonitors(r, mons)
	}
	return r.X, r.Y, r.W, r.H
}

// ---------- ITaskbarList COM 自包含辅助（独立 STA 工作线程） ----------

type dockGUID struct {
	Data1 uint32
	Data2 uint16
	Data3 uint16
	Data4 [8]byte
}

var (
	// CLSID_TaskbarList = {56FDF344-FD6D-11d0-958A-006097C9A090}
	dockClsidTaskbarList = dockGUID{
		Data1: 0x56FDF344,
		Data2: 0xFD6D,
		Data3: 0x11d0,
		Data4: [8]byte{0x95, 0x8A, 0x00, 0x60, 0x97, 0xC9, 0xA0, 0x90},
	}
	// IID_ITaskbarList = {56FDF342-FD6D-11d0-958A-006097C9A090}
	dockIIDTaskbarList = dockGUID{
		Data1: 0x56FDF342,
		Data2: 0xFD6D,
		Data3: 0x11d0,
		Data4: [8]byte{0x95, 0x8A, 0x00, 0x60, 0x97, 0xC9, 0xA0, 0x90},
	}
)

type dockTaskbarVtbl struct {
	QueryInterface uintptr
	AddRef         uintptr
	Release        uintptr
	HrInit         uintptr
	AddTab         uintptr
	DeleteTab      uintptr
	ActivateTab    uintptr
	SetActiveAlt   uintptr
}

type dockTaskbarObj struct {
	vtbl *dockTaskbarVtbl
}

type dockTaskbarOp struct {
	hwnd uintptr
	hide bool
	done chan struct{}
}

var (
	dockTaskbarOnce sync.Once
	dockTaskbarCh   chan dockTaskbarOp
)

func dockTaskbarEnsureWorker() {
	dockTaskbarOnce.Do(func() {
		dockTaskbarCh = make(chan dockTaskbarOp, 256)
		go dockTaskbarWorkerLoop()
	})
}

func dockTaskbarWorkerLoop() {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	obj, err := dockTaskbarInit()
	for op := range dockTaskbarCh {
		if obj == nil {
			obj, err = dockTaskbarInit()
		}
		if err == nil && obj != nil && dockAlive(op.hwnd) {
			_ = dockTaskbarApply(obj, op.hwnd, op.hide)
		}
		if op.done != nil {
			close(op.done)
		}
	}
}

func dockTaskbarInit() (*dockTaskbarObj, error) {
	hr, _, _ := dockProcCoInitializeEx.Call(0, dockCoinitApartmentThreaded)
	if hr != 0 && hr != 1 && hr != dockErrChangedMode {
		return nil, syscall.Errno(hr)
	}
	var obj *dockTaskbarObj
	hr, _, _ = dockProcCoCreateInstance.Call(
		uintptr(unsafe.Pointer(&dockClsidTaskbarList)),
		0,
		dockClsctxInprocServer,
		uintptr(unsafe.Pointer(&dockIIDTaskbarList)),
		uintptr(unsafe.Pointer(&obj)),
	)
	if hr != 0 || obj == nil || obj.vtbl == nil {
		if hr == 0 {
			hr = 0x80004005 // E_FAIL
		}
		return nil, syscall.Errno(hr)
	}
	hr, _, _ = syscall.SyscallN(obj.vtbl.HrInit, uintptr(unsafe.Pointer(obj)))
	if hr != 0 && hr != dockENotImpl {
		_, _, _ = syscall.SyscallN(obj.vtbl.Release, uintptr(unsafe.Pointer(obj)))
		return nil, syscall.Errno(hr)
	}
	return obj, nil
}

func dockTaskbarApply(obj *dockTaskbarObj, hwnd uintptr, hide bool) error {
	if obj == nil || obj.vtbl == nil || hwnd == 0 {
		return nil
	}
	var hr uintptr
	if hide {
		hr, _, _ = syscall.SyscallN(obj.vtbl.DeleteTab, uintptr(unsafe.Pointer(obj)), hwnd)
	} else {
		hr, _, _ = syscall.SyscallN(obj.vtbl.AddTab, uintptr(unsafe.Pointer(obj)), hwnd)
	}
	if hr != 0 {
		return syscall.Errno(hr)
	}
	return nil
}

func dockTaskbarSet(hwnd uintptr, hide bool) {
	if hwnd == 0 {
		return
	}
	dockTaskbarEnsureWorker()
	select {
	case dockTaskbarCh <- dockTaskbarOp{hwnd: hwnd, hide: hide}:
	default:
	}
}

// dockTaskbarSetSync 同步等待任务栏操作完成（关闭容器时确保 AddTab 真正落地）。
func dockTaskbarSetSync(hwnd uintptr, hide bool) {
	if hwnd == 0 {
		return
	}
	dockTaskbarEnsureWorker()
	done := make(chan struct{})
	select {
	case dockTaskbarCh <- dockTaskbarOp{hwnd: hwnd, hide: hide, done: done}:
	default:
		return
	}
	select {
	case <-done:
	case <-time.After(300 * time.Millisecond):
	}
}

// ---------- 槽位同步与层级 ----------

func (rt *dockHostRuntime) syncSlots(cssW, cssH float64, slots []WebDockSlot) {
	rt.mu.Lock()
	if rt.swapAnimating {
		rt.mu.Unlock()
		return
	}
	hwnd := rt.hwnd
	minimized := rt.minimized
	cover := rt.coverMode
	oldByHwnd := make(map[uintptr]dockAttachedSlot, len(rt.slots))
	for _, sl := range rt.slots {
		oldByHwnd[sl.hwnd] = sl
	}
	rt.mu.Unlock()

	if hwnd == 0 || cssW < 100 || cssH < 100 {
		return
	}
	container, ok := dockClientRect(hwnd)
	if !ok {
		return
	}
	winW := container.right - container.left
	winH := container.bottom - container.top
	if winW <= 0 || winH <= 0 {
		return
	}
	scaleX := float64(winW) / cssW
	scaleY := float64(winH) / cssH

	newSlots := make([]dockAttachedSlot, 0, len(slots))
	newByHwnd := make(map[uintptr]int, len(slots))
	resizedAny := false
	type wakeTarget struct {
		hwnd uintptr
		rc   windowRect
	}
	var newlyAttached []wakeTarget

	for _, in := range slots {
		gh := in.HWND
		if gh == 0 || !dockWindowUsable(gh, in.PID) {
			gh = dockFindGameWindow(in.PID)
		}
		if gh == 0 || !dockAlive(gh) {
			continue
		}
		prev, hasPrev := oldByHwnd[gh]
		stripped := hasPrev && prev.stripped
		if !stripped {
			if hasNonClientFrame(gh) {
				ForceFullscreenStyle(gh)
			}
			stripped = true
		}
		taskbarHidden := hasPrev && prev.taskbarHidden
		if !taskbarHidden {
			dockTaskbarSet(gh, true)
			taskbarHidden = true
		}

		if in.Visible && in.W > 20 && in.H > 20 {
			l := int32(math.Round(in.X * scaleX))
			t := int32(math.Round(in.Y * scaleY))
			r := int32(math.Round((in.X + in.W) * scaleX))
			b := int32(math.Round((in.Y + in.H) * scaleY))
			if l < 0 {
				l = 0
			}
			if t < 0 {
				t = 0
			}
			if r > int32(winW) {
				r = int32(winW)
			}
			if b > int32(winH) {
				b = int32(winH)
			}
			if r-l > 20 && b-t > 20 {
				localRc := windowRect{left: l, top: t, right: r, bottom: b}
				screenRc := windowRect{
					left:   container.left + l,
					top:    container.top + t,
					right:  container.left + r,
					bottom: container.top + b,
				}
				if !minimized {
					if iconic, _, _ := procIsIconic.Call(gh); iconic != 0 {
						wallShowWindowAsync.Call(gh, swRestore)
					}
					gw := screenRc.right - screenRc.left
					ghgt := screenRc.bottom - screenRc.top
					cur, okG := getWindowRect(gh)
					actualDrift := okG && dockRectDrift(cur, screenRc, 2)
					actualSizeDrift := !okG || dockSizeDrift(cur, screenRc, 2)
					needMove := !hasPrev || !prev.visible || prev.screenRc != screenRc || actualDrift
					if needMove {
						samePrevSize := hasPrev && prev.visible &&
							(prev.screenRc.right-prev.screenRc.left) == gw &&
							(prev.screenRc.bottom-prev.screenRc.top) == ghgt
						skipSize := samePrevSize && !actualSizeDrift
						if !skipSize {
							resizedAny = true
						}
						dockApplyWindowRect(gh, screenRc, skipSize)
					}
				}
				newByHwnd[gh] = len(newSlots)
				newSlots = append(newSlots, dockAttachedSlot{
					pid:           in.PID,
					hwnd:          gh,
					localRc:       localRc,
					screenRc:      screenRc,
					visible:       true,
					stripped:      stripped,
					taskbarHidden: taskbarHidden,
				})
				if !hasPrev {
					newlyAttached = append(newlyAttached, wakeTarget{hwnd: gh, rc: screenRc})
				}
				continue
			}
		}

		// 折叠或隐藏槽位：钳制在实心容器背后，保持屏内渲染。
		curRect := prev.screenRc
		if gRect, okG := getWindowRect(gh); okG {
			curRect = windowRect{left: gRect.Left, top: gRect.Top, right: gRect.Right, bottom: gRect.Bottom}
		}
		target := dockCollapsedRect(container, curRect)
		localRc := windowRect{
			left:   target.left - container.left,
			top:    target.top - container.top,
			right:  target.right - container.left,
			bottom: target.bottom - container.top,
		}
		if !minimized {
			gw := target.right - target.left
			ghgt := target.bottom - target.top
			needMove := !hasPrev || prev.visible || prev.screenRc != target
			if needMove {
				skipSize := hasPrev && !prev.visible &&
					(prev.screenRc.right-prev.screenRc.left) == gw &&
					(prev.screenRc.bottom-prev.screenRc.top) == ghgt
				dockApplyWindowRect(gh, target, skipSize)
			}
		}
		newByHwnd[gh] = len(newSlots)
		newSlots = append(newSlots, dockAttachedSlot{
			pid:           in.PID,
			hwnd:          gh,
			localRc:       localRc,
			screenRc:      target,
			visible:       false,
			stripped:      stripped,
			taskbarHidden: taskbarHidden,
		})
	}

	// 不再属于本容器的旧窗口：恢复其任务栏入口。
	for oldH, prev := range oldByHwnd {
		if _, kept := newByHwnd[oldH]; !kept && prev.taskbarHidden && dockAlive(oldH) {
			dockTaskbarSet(oldH, false)
		}
	}

	payloadCopy := append([]WebDockSlot(nil), slots...)
	rt.mu.Lock()
	rt.slots = newSlots
	rt.byHwnd = newByHwnd
	rt.lastWinX = container.left
	rt.lastWinY = container.top
	rt.lastWinW = int32(winW)
	rt.lastWinH = int32(winH)
	rt.lastCSSW = cssW
	rt.lastCSSH = cssH
	rt.lastSlots = payloadCopy
	rt.mu.Unlock()

	if !cover && !minimized {
		rt.syncZOrderLead(0, false)
	}
	if resizedAny && !minimized {
		rt.scheduleRectVerify()
	}
	if len(newlyAttached) > 0 && !minimized {
		// 首次纳管的小副窗（低于引擎 1024×720 下限且带 SWP_NOSENDCHANGING 缩放）在 1.5s 后补一次轻量表面唤醒，
		// 避免登录期 Vulkan/DWM 停留在旧帧直到手工拆出分窗才刷新。
		go func(targets []wakeTarget) {
			time.Sleep(1500 * time.Millisecond)
			rt.mu.Lock()
			if rt.hwnd == 0 || rt.minimized || rt.dragBusy || rt.coverMode {
				rt.mu.Unlock()
				return
			}
			curByHwnd := make(map[uintptr]dockAttachedSlot, len(rt.slots))
			for _, sl := range rt.slots {
				curByHwnd[sl.hwnd] = sl
			}
			rt.mu.Unlock()
			for _, wt := range targets {
				if sl, ok := curByHwnd[wt.hwnd]; ok && sl.visible && dockAlive(wt.hwnd) {
					w := int(sl.screenRc.right - sl.screenRc.left)
					h := int(sl.screenRc.bottom - sl.screenRc.top)
					if w < EngineMinW || h < EngineMinH {
						dockWakeWindowSurface(wt.hwnd, sl.screenRc)
					} else {
						dockProcRedrawWindow.Call(wt.hwnd, 0, 0, dockRdwInvalidate|dockRdwAllChildren|dockRdwFrame)
					}
				}
			}
			rt.invalidateTaskbarPreview()
		}(newlyAttached)
	}
	rt.invalidateTaskbarPreview()

	// 启动或重建槽位后同步一次当前真实前台游戏，保证活动槽位标题栏立刻高亮。
	if fg, _, _ := procGetForegroundW.Call(); fg != 0 {
		rt.mu.Lock()
		wvNow := rt.wv
		var fgPID uint32
		if idx, ok := rt.byHwnd[fg]; ok && idx >= 0 && idx < len(rt.slots) {
			fgPID = rt.slots[idx].pid
			if fgPID == 0 {
				fgPID = wallWindowPID(fg)
			}
		}
		needSyncFg := fgPID != 0 && fgPID != rt.lastFocusNotifyPID && wvNow != nil
		if needSyncFg {
			rt.lastFocusNotifyPID = fgPID
			rt.lastFocusNotifyAt = time.Now()
		}
		rt.mu.Unlock()
		if needSyncFg {
			pidStr := strconv.FormatUint(uint64(fgPID), 10)
			wvNow.Dispatch(func() {
				wvNow.Eval("window.__dockOnGameFocused && window.__dockOnGameFocused(" + pidStr + ",false)")
			})
		}
	}
}

// scheduleRectVerify 在跨进程异步缩放后补检两次（90ms / 240ms），防止游戏在激活瞬间吞掉尺寸变更或弹回旧小窗尺寸。
func (rt *dockHostRuntime) scheduleRectVerify() {
	seq := rt.rectVerifySeq.Add(1)
	go func() {
		for _, wait := range []time.Duration{90 * time.Millisecond, 150 * time.Millisecond} {
			time.Sleep(wait)
			if rt.rectVerifySeq.Load() != seq {
				return
			}
			rt.enforceVisibleSlotRects(2)
		}
	}()
}

// enforceVisibleSlotRects 校验所有可见槽位真实窗口矩形，偏离超过 tol 像素时立即补发贴合缩放。
func (rt *dockHostRuntime) enforceVisibleSlotRects(tol int32) {
	rt.mu.Lock()
	if rt.hwnd == 0 || rt.minimized || rt.dragBusy || rt.coverMode || len(rt.slots) == 0 {
		rt.mu.Unlock()
		return
	}
	slots := append([]dockAttachedSlot(nil), rt.slots...)
	rt.mu.Unlock()

	for _, sl := range slots {
		if !sl.visible || sl.hwnd == 0 || !dockAlive(sl.hwnd) {
			continue
		}
		if cur, ok := getWindowRect(sl.hwnd); ok && dockRectDrift(cur, sl.screenRc, tol) {
			dockApplyWindowRect(sl.hwnd, sl.screenRc, !dockSizeDrift(cur, sl.screenRc, tol))
		}
	}
}

// dockInsertAnchorAbove 找到容器上方紧邻的第一个非置顶、且不属于本组可见游戏的窗口句柄。
// 必须保留紧贴容器上方的不可见系统非置顶窗作为非 0 锚点：在 Windows 10/11 上，对跨进程窗口调用
// SetWindowPos(..., HWND_TOP(0), SWP_NOACTIVATE|SWP_ASYNCWINDOWPOS) 无法越过当前前台激活的容器窗口，
// 而指定容器上方真实非 0 非置顶句柄则可稳定将全部可见游戏插入容器正上方。
func dockInsertAnchorAbove(containerHwnd uintptr, visSet map[uintptr]bool) uintptr {
	cur, _, _ := dockProcGetWindow.Call(containerHwnd, dockGwHwndPrev)
	for steps := 0; cur != 0 && steps < 128; steps++ {
		if !dockIsTopmost(cur) && !visSet[cur] {
			return cur
		}
		cur, _, _ = dockProcGetWindow.Call(cur, dockGwHwndPrev)
	}
	return 0
}

// dockZOrderHealth 检测容器与可见游戏的 Z 序是否完整紧贴：
// - broken=true 表示存在“容器盖住游戏”或“外部进程窗口夹在游戏与容器之间”；
// - topVis 为当前 Z 序中位于最上方的可见游戏；
// - foreignAboveTop 表示 topVis 上方仍存在其他外部可见窗口（即容器组目前未处于最顶层）。
func dockZOrderHealth(containerHwnd uintptr, vis []uintptr, allOwn map[uintptr]bool, ownPIDs map[uint32]bool) (broken bool, topVis uintptr, foreignAboveTop bool) {
	if containerHwnd == 0 || len(vis) == 0 {
		return false, 0, false
	}
	visSet := make(map[uintptr]bool, len(vis))
	for _, h := range vis {
		visSet[h] = true
	}

	// 1) 从容器往下扫：只要遇到任一可见游戏，说明容器盖住了游戏。
	cur, _, _ := dockProcGetWindow.Call(containerHwnd, dockGwHwndNext)
	for steps := 0; cur != 0 && steps < 128; steps++ {
		if visSet[cur] {
			broken = true
			break
		}
		cur, _, _ = dockProcGetWindow.Call(cur, dockGwHwndNext)
	}

	// 2) 从容器往上扫：记录可见游戏与中间夹杂的外部可见窗口。
	seenForeign := false
	foundVis := 0
	cur, _, _ = dockProcGetWindow.Call(containerHwnd, dockGwHwndPrev)
	for steps := 0; cur != 0 && steps < 160; steps++ {
		if visSet[cur] {
			foundVis++
			topVis = cur
			if seenForeign {
				// 容器与该可见游戏之间夹着其他进程窗口！
				broken = true
			}
		} else if dockIsForeignVisibleWindow(cur, allOwn, ownPIDs) {
			seenForeign = true
			if foundVis >= len(vis) {
				foreignAboveTop = true
				break
			}
		}
		cur, _, _ = dockProcGetWindow.Call(cur, dockGwHwndPrev)
	}
	if foundVis < len(vis) {
		broken = true
	}
	// 如果已找到最顶层游戏，确认其上方是否还有外部可见窗口。
	if !foreignAboveTop && topVis != 0 {
		cur, _, _ = dockProcGetWindow.Call(topVis, dockGwHwndPrev)
		for steps := 0; cur != 0 && steps < 128; steps++ {
			if dockIsForeignVisibleWindow(cur, allOwn, ownPIDs) {
				foreignAboveTop = true
				break
			}
			cur, _, _ = dockProcGetWindow.Call(cur, dockGwHwndPrev)
		}
	}
	return broken, topVis, foreignAboveTop
}

// syncZOrder 将可见游戏窗排到容器正上方，折叠/隐藏游戏窗压到容器正下方。
// fromForeground=true 时以刚获得前台的 lead 游戏为锚：先同步将容器紧贴提到 lead 下方，再把其余可见游戏插入 lead 与容器之间；
// fromForeground=false 时保持容器当前层级不动，以容器上方最近的外部可见窗口（或 HWND_TOP）为固定锚，把全部可见游戏插入该锚与容器之间。
// 两种路径都避免把容器同步挂到尚未完成异步移动的跨进程窗口后面，从根源杜绝 Alt+Tab 漏显容器边框或第三方窗口夹层。
func (rt *dockHostRuntime) syncZOrder() {
	rt.syncZOrderLead(0, false)
}

func (rt *dockHostRuntime) syncZOrderLead(lead uintptr, fromForeground bool) {
	rt.mu.Lock()
	hwnd := rt.hwnd
	if hwnd == 0 || rt.coverMode || rt.minimized {
		rt.mu.Unlock()
		return
	}
	slots := append([]dockAttachedSlot(nil), rt.slots...)
	active := rt.activeGame
	if lead == 0 {
		lead = active
	}
	rt.inInternalZSync = true
	rt.mu.Unlock()
	defer func() {
		rt.mu.Lock()
		rt.inInternalZSync = false
		rt.mu.Unlock()
	}()
	if len(slots) == 0 {
		return
	}

	seen := make(map[uintptr]bool, len(slots))
	allOwn := make(map[uintptr]bool, len(slots)+1)
	ownPIDs := make(map[uint32]bool, len(slots)+1)
	allOwn[hwnd] = true
	if selfPID := uint32(os.Getpid()); selfPID != 0 {
		ownPIDs[selfPID] = true
	}
	vis := make([]uintptr, 0, len(slots))
	col := make([]uintptr, 0, len(slots))
	addVis := func(h uintptr, pid uint32) {
		if pid != 0 {
			ownPIDs[pid] = true
		}
		if h != 0 && !seen[h] && dockAlive(h) {
			seen[h] = true
			allOwn[h] = true
			if p := wallWindowPID(h); p != 0 {
				ownPIDs[p] = true
			}
			vis = append(vis, h)
		}
	}
	if lead != 0 {
		for _, sl := range slots {
			if sl.hwnd == lead && sl.visible {
				addVis(sl.hwnd, sl.pid)
				break
			}
		}
	}
	for _, sl := range slots {
		if sl.pid != 0 {
			ownPIDs[sl.pid] = true
		}
		if sl.hwnd == 0 || !dockAlive(sl.hwnd) {
			continue
		}
		allOwn[sl.hwnd] = true
		if p := wallWindowPID(sl.hwnd); p != 0 {
			ownPIDs[p] = true
		}
		if sl.visible {
			addVis(sl.hwnd, sl.pid)
		} else if !seen[sl.hwnd] {
			seen[sl.hwnd] = true
			col = append(col, sl.hwnd)
		}
	}

	syncFlags := uintptr(swpNoMove | swpNoSize | swpNoActivate | swpNoSendChanging)
	asyncFlags := uintptr(swpNoMove | swpNoSize | swpNoActivate | swpNoSendChanging | swpAsyncWindowPos)

	// 零闪烁快路径：若全部可见游戏已紧贴容器正上方且无外部窗口夹层，不做任何 Z 序重排（避免按 Alt/冥想/点任务栏闪烁）。
	broken, _, foreignAbove := dockZOrderHealth(hwnd, vis, allOwn, ownPIDs)
	if fromForeground && len(vis) > 0 {
		if !broken {
			for _, ch := range col {
				procSetWindowPos.Call(ch, hwnd, 0, 0, 0, 0, asyncFlags)
			}
			return
		}
		// 先把其余可见游戏插入到前台主游戏 vis[0] 之后，再视情况将容器紧贴其下，绝不先将容器盖到兄弟游戏上方。
		for i := len(vis) - 1; i >= 1; i-- {
			procSetWindowPos.Call(vis[i], vis[0], 0, 0, 0, 0, asyncFlags)
		}
		if len(vis) == 1 || foreignAbove {
			procSetWindowPos.Call(hwnd, vis[0], 0, 0, 0, 0, syncFlags)
		} else {
			procSetWindowPos.Call(hwnd, vis[len(vis)-1], 0, 0, 0, 0, syncFlags)
		}
	} else if len(vis) > 0 {
		if !broken && !foreignAbove {
			for _, ch := range col {
				procSetWindowPos.Call(ch, hwnd, 0, 0, 0, 0, asyncFlags)
			}
			return
		}
		// 保持容器不动，以容器上方紧邻的非置顶窗（保留系统非置顶窗，避免退化为 HWND_TOP 被前台锁挡住）为固定锚，
		// 倒序把全部可见游戏插入锚点与容器之间。
		visSet := make(map[uintptr]bool, len(vis))
		for _, vh := range vis {
			visSet[vh] = true
		}
		anchor := dockInsertAnchorAbove(hwnd, visSet)
		for i := len(vis) - 1; i >= 0; i-- {
			if vis[i] != anchor {
				procSetWindowPos.Call(vis[i], anchor, 0, 0, 0, 0, asyncFlags)
			}
		}
		// 极端兜底：仅当容器上方连一个非置顶系统窗都没有（anchor==0）时，若游戏无外部遮挡则把容器主动退到最后一个游戏下方。
		if anchor == 0 {
			_, _, foreignStill := dockZOrderHealth(hwnd, vis, allOwn, ownPIDs)
			if !foreignStill {
				procSetWindowPos.Call(hwnd, vis[len(vis)-1], 0, 0, 0, 0, syncFlags)
			}
		}
	}
	for _, ch := range col {
		procSetWindowPos.Call(ch, hwnd, 0, 0, 0, 0, asyncFlags)
	}
}

// startZOrderWatch 启动 200ms 轻量看门狗与任务栏预览刷新心跳：
// 一旦发现容器盖住可见游戏或外部进程窗口夹在游戏与容器之间，按当前前台归属自动无缝归位。
func (rt *dockHostRuntime) startZOrderWatch() {
	stop := make(chan struct{})
	rt.mu.Lock()
	rt.watchStop = stop
	rt.mu.Unlock()
	rt.startPreviewRefreshTicker(stop)
	go func() {
		ticker := time.NewTicker(200 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-stop:
				return
			case <-ticker.C:
				rt.mu.Lock()
				hwnd := rt.hwnd
				skip := hwnd == 0 || rt.coverMode || rt.minimized || rt.dragBusy || rt.inInternalZSync
				var slotsCopy []dockAttachedSlot
				if !skip {
					slotsCopy = append([]dockAttachedSlot(nil), rt.slots...)
				}
				rt.mu.Unlock()
				if skip || len(slotsCopy) == 0 {
					continue
				}
				vis, allOwn, ownPIDs := dockBuildOwnSets(hwnd, slotsCopy)
				if len(vis) == 0 {
					continue
				}
				// 同步巡检每个可见槽位真实窗口矩形，兜底修正游戏引擎吞掉异步缩放或弹回小尺寸的情况。
				rt.enforceVisibleSlotRects(3)
				broken, _, _ := dockZOrderHealth(hwnd, vis, allOwn, ownPIDs)
				if !broken {
					continue
				}
				fg, _, _ := procGetForegroundW.Call()
				fgIsVis := false
				for _, vh := range vis {
					if vh == fg {
						fgIsVis = true
						break
					}
				}
				if fgIsVis {
					rt.syncZOrderLead(fg, true)
				} else {
					rt.syncZOrderLead(0, false)
				}
			}
		}
	}()
}

// captureAndPushSnapshots 抓取当前所有可见游戏窗口最新画面并推送给前端占位，防止下拉菜单或拖动瞬间黑屏。
// captureVisibleSnapshots 并发抓取当前所有可见游戏窗口的离屏快照，供拖拽缩放与换位动效复用。
func (rt *dockHostRuntime) captureVisibleSnapshots() map[string]string {
	rt.mu.Lock()
	items := make([]dockAttachedSlot, 0, len(rt.slots))
	for _, sl := range rt.slots {
		if sl.visible && sl.hwnd != 0 && dockAlive(sl.hwnd) {
			items = append(items, sl)
		}
	}
	rt.mu.Unlock()
	if len(items) == 0 {
		return map[string]string{}
	}
	hwnds := make([]uintptr, 0, len(items))
	pidByHwnd := make(map[uintptr]uint32, len(items))
	for _, sl := range items {
		hwnds = append(hwnds, sl.hwnd)
		pidByHwnd[sl.hwnd] = sl.pid
	}
	thumbs := CaptureWindowThumbs(hwnds, dockThumbMaxWidth, dockThumbTimeout)
	snaps := make(map[string]string, len(thumbs))
	for h, url := range thumbs {
		if url == "" {
			continue
		}
		pid := pidByHwnd[h]
		key := strconv.FormatUint(uint64(pid), 10)
		if pid == 0 {
			key = strconv.FormatUint(uint64(h), 10)
		}
		snaps[key] = url
	}
	return snaps
}

func (rt *dockHostRuntime) captureAndPushSnapshots() {
	rt.mu.Lock()
	wv := rt.wv
	rt.mu.Unlock()
	if wv == nil {
		return
	}
	snaps := rt.captureVisibleSnapshots()
	if len(snaps) > 0 {
		if raw, err := json.Marshal(snaps); err == nil {
			js := "window.__dockSetSnapshots && window.__dockSetSnapshots(" + string(raw) + ")"
			wv.Dispatch(func() {
				wv.Eval(js)
			})
		}
	}
}

// setCover 开关盖住模式：开启时先截帧占位再把容器提到最前显示 HTML 菜单/弹窗，关闭时恢复游戏在容器上方。
func (rt *dockHostRuntime) setCover(on bool) {
	if on {
		rt.cancelSwapAnim()
	}
	rt.mu.Lock()
	alreadyCover := rt.coverMode
	dragging := rt.dragBusy
	rt.coverMode = on
	if !on {
		rt.swapAnimating = false
	}
	hwnd := rt.hwnd
	wv := rt.wv
	rt.mu.Unlock()
	if hwnd == 0 {
		return
	}
	if on {
		if !alreadyCover && !dragging {
			rt.captureAndPushSnapshots()
		}
		procSetWindowPos.Call(hwnd, 0, 0, 0, 0, 0, swpNoMove|swpNoSize|swpNoActivate)
		return
	}
	rt.cancelSwapAnim()
	rt.syncZOrderLead(0, false)
	if !dragging && wv != nil {
		wv.Dispatch(func() {
			wv.Eval("window.__dockSetSnapshots && window.__dockSetSnapshots({})")
		})
	}
}

func (rt *dockHostRuntime) notifyNativeMotion(moving bool) {
	rt.mu.Lock()
	wv := rt.wv
	rt.mu.Unlock()
	if wv == nil {
		return
	}
	flag := "false"
	if moving {
		flag = "true"
	}
	wv.Dispatch(func() {
		wv.Eval("window.__dockSetNativeMotion && window.__dockSetNativeMotion(" + flag + ")")
		if !moving {
			wv.Eval("window.__dockSetSnapshots && window.__dockSetSnapshots({})")
		}
	})
}

// ---------- 快照封实拖拽 / 缩放 ----------

func (rt *dockHostRuntime) beginLiveResize() {
	rt.mu.Lock()
	hwnd := rt.hwnd
	rt.mu.Unlock()
	if hwnd == 0 {
		return
	}
	rt.captureAndPushSnapshots()
	rt.setCover(true)
	rt.notifyNativeMotion(true)
}

func (rt *dockHostRuntime) endLiveResize() {
	rt.mu.Lock()
	cssW, cssH := rt.lastCSSW, rt.lastCSSH
	lastSlots := append([]WebDockSlot(nil), rt.lastSlots...)
	hwnd := rt.hwnd
	rt.mu.Unlock()
	if hwnd == 0 {
		return
	}

	// 先在盖住模式下把真游戏窗口全部归位到新坐标，等 DWM 合成 1~2 帧后再揭盖，避免松手瞬间黑闪或露底。
	if cssW >= 100 && cssH >= 100 && len(lastSlots) > 0 {
		rt.syncSlots(cssW, cssH, lastSlots)
	} else {
		rt.mu.Lock()
		slots := append([]dockAttachedSlot(nil), rt.slots...)
		rt.mu.Unlock()
		if container, ok := dockClientRect(hwnd); ok {
			flags := uintptr(swpNoZOrder | swpNoActivate | swpNoSendChanging | swpAsyncWindowPos)
			for _, sl := range slots {
				if sl.hwnd == 0 || !dockAlive(sl.hwnd) {
					continue
				}
				target := windowRect{
					left:   container.left + sl.localRc.left,
					top:    container.top + sl.localRc.top,
					right:  container.left + sl.localRc.right,
					bottom: container.top + sl.localRc.bottom,
				}
				gw := target.right - target.left
				gh := target.bottom - target.top
				if gw > 20 && gh > 20 {
					procSetWindowPos.Call(sl.hwnd, 0,
						dockInt32Param(target.left), dockInt32Param(target.top),
						dockInt32Param(gw), dockInt32Param(gh), flags)
				}
			}
		}
	}
	time.Sleep(24 * time.Millisecond)

	rt.mu.Lock()
	rt.coverMode = false
	rt.mu.Unlock()
	rt.syncZOrderLead(0, false)
	// 立刻通知前端退出冻结缩略图态并清空旧缩略图缓存，彻底杜绝糊图残留。
	rt.notifyNativeMotion(false)
	rt.invalidateTaskbarPreview()
}

func (rt *dockHostRuntime) setMotion(active bool) {
	if active {
		rt.beginLiveResize()
	} else {
		rt.endLiveResize()
	}
}

// ---------- 拖拽 / 缩放 / 焦点 / 最大化 / 关闭 ----------

// panAttachedGames 仅平移所有已吸附和折叠的游戏窗口（SWP_NOSIZE | SWP_ASYNCWINDOWPOS），
// 不冻结画面、不触发缩放重绘，也绝不将游戏停放到 -32000 屏外（避免游戏误判最小化/后台弹出设置框）。
func (rt *dockHostRuntime) panAttachedGames(newWinX, newWinY int32) {
	rt.mu.Lock()
	if len(rt.slots) == 0 || rt.minimized {
		rt.lastWinX = newWinX
		rt.lastWinY = newWinY
		rt.mu.Unlock()
		return
	}
	dx := newWinX - rt.lastWinX
	dy := newWinY - rt.lastWinY
	if dx == 0 && dy == 0 {
		rt.mu.Unlock()
		return
	}
	type panItem struct {
		hwnd uintptr
		x, y int32
	}
	items := make([]panItem, 0, len(rt.slots))
	winW, winH := rt.lastWinW, rt.lastWinH
	for i := range rt.slots {
		sl := &rt.slots[i]
		if sl.hwnd == 0 {
			continue
		}
		var tx, ty int32
		if sl.visible {
			tx = newWinX + sl.localRc.left
			ty = newWinY + sl.localRc.top
		} else {
			colRc := dockCollapsedRect(
				windowRect{left: newWinX, top: newWinY, right: newWinX + winW, bottom: newWinY + winH},
				windowRect{
					left:   sl.screenRc.left + dx,
					top:    sl.screenRc.top + dy,
					right:  sl.screenRc.right + dx,
					bottom: sl.screenRc.bottom + dy,
				},
			)
			tx, ty = colRc.left, colRc.top
			sl.localRc = windowRect{
				left:   tx - newWinX,
				top:    ty - newWinY,
				right:  tx - newWinX + (colRc.right - colRc.left),
				bottom: ty - newWinY + (colRc.bottom - colRc.top),
			}
		}
		w := sl.screenRc.right - sl.screenRc.left
		h := sl.screenRc.bottom - sl.screenRc.top
		sl.screenRc = windowRect{left: tx, top: ty, right: tx + w, bottom: ty + h}
		items = append(items, panItem{hwnd: sl.hwnd, x: tx, y: ty})
	}
	rt.lastWinX = newWinX
	rt.lastWinY = newWinY
	rt.mu.Unlock()

	flags := uintptr(swpNoSize | swpNoZOrder | swpNoActivate | swpNoSendChanging | swpAsyncWindowPos)
	for _, it := range items {
		if dockAlive(it.hwnd) {
			procSetWindowPos.Call(it.hwnd, 0, dockInt32Param(it.x), dockInt32Param(it.y), 0, 0, flags)
		}
	}
}

func (rt *dockHostRuntime) startDrag() {
	rt.cancelSwapAnim()
	rt.mu.Lock()
	if rt.dragBusy || rt.hwnd == 0 {
		rt.mu.Unlock()
		return
	}
	rt.dragBusy = true
	h := rt.hwnd
	wv := rt.wv
	rt.mu.Unlock()

	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		px := enterPhysicalPixels()
		defer px.restore()

		moved := false
		defer func() {
			rt.mu.Lock()
			rt.dragBusy = false
			rt.mu.Unlock()
			rt.syncZOrderLead(0, false)
			if moved {
				rt.invalidateTaskbarPreview()
				if wv != nil {
					wv.Dispatch(func() {
						wv.Eval("window.__dockOnDragEnd && window.__dockOnDragEnd()")
					})
				}
			}
		}()

		var pt point
		if r, _, _ := procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt))); r == 0 {
			return
		}
		startX, startY := pt.X, pt.Y
		var wr windowRect
		if r, _, _ := procGetWindowRect.Call(h, uintptr(unsafe.Pointer(&wr))); r == 0 {
			return
		}
		dx, dy := pt.X-wr.left, pt.Y-wr.top
		lastX, lastY := wr.left, wr.top
		wasZoomed := false
		if z, _, _ := procIsZoomed.Call(h); z != 0 {
			wasZoomed = true
		}

		for {
			time.Sleep(7 * time.Millisecond)
			if k, _, _ := procGetAsyncKeyState.Call(vkLButton); k&0x8000 == 0 {
				return
			}
			if r, _, _ := procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt))); r == 0 {
				return
			}
			if !moved {
				// 位移超过 4px 才正式拖动，避免单击或双击最大化误触发。
				if dockAbs32(pt.X-startX) < 4 && dockAbs32(pt.Y-startY) < 4 {
					continue
				}
				if wasZoomed {
					procShowWindow.Call(h, swRestore)
					time.Sleep(40 * time.Millisecond)
					if r, _, _ := procGetWindowRect.Call(h, uintptr(unsafe.Pointer(&wr))); r != 0 {
						w := wr.right - wr.left
						dx = w / 2
						dy = 16
						lastX, lastY = wr.left, wr.top
						rt.mu.Lock()
						rt.lastWinX, rt.lastWinY = wr.left, wr.top
						rt.lastWinW, rt.lastWinH = wr.right-wr.left, wr.bottom-wr.top
						rt.mu.Unlock()
					}
				}
				moved = true
			}
			nx, ny := pt.X-dx, pt.Y-dy
			if nx == lastX && ny == lastY {
				continue
			}
			procSetWindowPos.Call(h, 0, dockInt32Param(nx), dockInt32Param(ny), 0, 0, swpNoSize|swpNoZOrder|swpNoActivate)
			rt.panAttachedGames(nx, ny)
			lastX, lastY = nx, ny
		}
	}()
}

func (rt *dockHostRuntime) startResize(edge string) {
	rt.cancelSwapAnim()
	var top, bottom, left, right bool
	for _, c := range edge {
		switch c {
		case 'n':
			top = true
		case 's':
			bottom = true
		case 'e':
			right = true
		case 'w':
			left = true
		}
	}
	rt.mu.Lock()
	if rt.dragBusy || rt.hwnd == 0 || rt.minimized || (!top && !bottom && !left && !right) {
		rt.mu.Unlock()
		return
	}
	rt.dragBusy = true
	h := rt.hwnd
	rt.mu.Unlock()

	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		px := enterPhysicalPixels()
		defer px.restore()
		rt.mu.Lock()
		wv := rt.wv
		rt.mu.Unlock()
		defer func() {
			rt.mu.Lock()
			rt.dragBusy = false
			rt.mu.Unlock()
			if wv != nil {
				wv.Dispatch(func() {
					wv.Eval("window.__dockOnDragEnd && window.__dockOnDragEnd()")
				})
			}
		}()

		if z, _, _ := procIsZoomed.Call(h); z != 0 {
			procShowWindow.Call(h, swRestore)
			time.Sleep(60 * time.Millisecond)
		}
		var pt point
		if r, _, _ := procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt))); r == 0 {
			return
		}
		var wr windowRect
		if r, _, _ := procGetWindowRect.Call(h, uintptr(unsafe.Pointer(&wr))); r == 0 {
			return
		}
		startX, startY := pt.X, pt.Y
		startW, startH := wr.right-wr.left, wr.bottom-wr.top
		// 仅做截帧盖住，严禁将游戏停放到 -32000 屏外（国际服 Sky.exe 收到 -32000 会误判最小化并弹出设置框）。
		rt.beginLiveResize()
		defer rt.endLiveResize()

		lastX, lastY, lastW, lastH := wr.left, wr.top, startW, startH
		for {
			time.Sleep(8 * time.Millisecond)
			if k, _, _ := procGetAsyncKeyState.Call(vkLButton); k&0x8000 == 0 {
				return
			}
			if r, _, _ := procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt))); r == 0 {
				return
			}
			nx, ny, nw, nh := wr.left, wr.top, startW, startH
			if right {
				nw = max(dockMinWinW, startW+pt.X-startX)
			}
			if bottom {
				nh = max(dockMinWinH, startH+pt.Y-startY)
			}
			if left {
				nw = max(dockMinWinW, startW-(pt.X-startX))
				nx = wr.left + (startW - nw)
			}
			if top {
				nh = max(dockMinWinH, startH-(pt.Y-startY))
				ny = wr.top + (startH - nh)
			}
			if nx == lastX && ny == lastY && nw == lastW && nh == lastH {
				continue
			}
			procSetWindowPos.Call(h, 0,
				dockInt32Param(nx), dockInt32Param(ny),
				dockInt32Param(nw), dockInt32Param(nh),
				swpNoZOrder|swpNoActivate)
			rt.mu.Lock()
			rt.lastWinX, rt.lastWinY, rt.lastWinW, rt.lastWinH = nx, ny, nw, nh
			rt.mu.Unlock()
			lastX, lastY, lastW, lastH = nx, ny, nw, nh
		}
	}()
}

func (rt *dockHostRuntime) focusGame(pid uint32) {
	rt.mu.Lock()
	var target uintptr
	for _, sl := range rt.slots {
		if sl.pid == pid {
			target = sl.hwnd
			break
		}
	}
	wv := rt.wv
	rt.mu.Unlock()
	if target == 0 || !dockAlive(target) {
		target = dockFindGameWindow(pid)
	}
	if target == 0 || !dockAlive(target) {
		return
	}
	rt.mu.Lock()
	rt.coverMode = false
	rt.activeGame = target
	if pid != 0 {
		rt.lastFocusedPID = pid
	}
	rt.mu.Unlock()
	if iconic, _, _ := procIsIconic.Call(target); iconic != 0 {
		procShowWindow.Call(target, swRestore)
	}
	procSetForeground.Call(target)
	rt.syncZOrderLead(target, true)
	// WebView2 在点击 HTML 标题栏的 mouseup 瞬间可能把焦点拉回容器底窗，补一次短延迟归位确保游戏始终在容器上方。
	// 若期间已进入换位动效盖住态，则交给 setSwapCover(false) 在落位时统一归位，避免中途强行抢层。
	go func(h uintptr) {
		time.Sleep(45 * time.Millisecond)
		rt.mu.Lock()
		busy := rt.coverMode || rt.swapAnimating || rt.minimized
		rt.mu.Unlock()
		if !busy && dockAlive(h) {
			procSetForeground.Call(h)
			rt.syncZOrderLead(h, true)
		}
	}(target)
	if wv != nil && pid != 0 {
		js := "window.__dockOnGameFocused && window.__dockOnGameFocused(" + strconv.FormatUint(uint64(pid), 10) + ",true)"
		wv.Dispatch(func() {
			wv.Eval(js)
		})
	}
}

func (rt *dockHostRuntime) minimizeWindow() {
	rt.cancelSwapAnim()
	// 最小化前先缓存在屏游戏合成画面，确保最小化后悬停任务栏预览依然可见游戏画面。
	rt.cacheTaskbarPreviewBeforeMinimize()
	rt.mu.Lock()
	hwnd := rt.hwnd
	if hwnd == 0 {
		rt.mu.Unlock()
		return
	}
	rt.minimized = true
	rt.minimizedAt = time.Now()
	hwnds := make([]uintptr, 0, len(rt.slots))
	for _, sl := range rt.slots {
		if sl.hwnd != 0 {
			hwnds = append(hwnds, sl.hwnd)
		}
	}
	rt.mu.Unlock()
	// 先异步最小化所有游戏窗口再最小化容器，避免最小化容器瞬间焦点顺延给尚未缩下的游戏导致反弹。
	for _, gh := range hwnds {
		if dockAlive(gh) {
			wallShowWindowAsync.Call(gh, wallSwShowMinNoActive)
		}
	}
	procShowWindow.Call(hwnd, swMinimize)
}

func (rt *dockHostRuntime) toggleMaximize() {
	rt.mu.Lock()
	hwnd := rt.hwnd
	rt.mu.Unlock()
	if hwnd == 0 {
		return
	}
	if z, _, _ := procIsZoomed.Call(hwnd); z != 0 {
		procShowWindow.Call(hwnd, swRestore)
	} else {
		procShowWindow.Call(hwnd, swMaximize)
	}
}

func (rt *dockHostRuntime) getWindowRectInfo() WebDockRect {
	rt.mu.Lock()
	hwnd := rt.hwnd
	fallback := WebDockRect{
		X: int(rt.lastWinX),
		Y: int(rt.lastWinY),
		W: int(rt.lastWinW),
		H: int(rt.lastWinH),
	}
	rt.mu.Unlock()
	if hwnd == 0 || !dockAlive(hwnd) {
		return fallback
	}
	px := enterPhysicalPixels()
	defer px.restore()
	if iconic, _, _ := procIsIconic.Call(hwnd); iconic != 0 {
		return fallback
	}
	var wr windowRect
	if r, _, _ := procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&wr))); r != 0 {
		w := int(wr.right - wr.left)
		h := int(wr.bottom - wr.top)
		if w >= dockMinWinW && h >= dockMinWinH {
			z, _, _ := procIsZoomed.Call(hwnd)
			rt.mu.Lock()
			rt.lastWinX, rt.lastWinY, rt.lastWinW, rt.lastWinH = wr.left, wr.top, int32(w), int32(h)
			rt.mu.Unlock()
			return WebDockRect{
				X:         int(wr.left),
				Y:         int(wr.top),
				W:         w,
				H:         h,
				Maximized: z != 0,
			}
		}
	}
	return fallback
}

// releaseAllTracked 恢复全部纳管游戏的窗口边框与任务栏入口。
func (rt *dockHostRuntime) releaseAllTracked() {
	rt.cancelSwapAnim()
	rt.mu.Lock()
	slots := append([]dockAttachedSlot(nil), rt.slots...)
	minimized := rt.minimized
	rt.slots = nil
	rt.byHwnd = map[uintptr]int{}
	rt.mu.Unlock()

	for _, sl := range slots {
		if sl.hwnd == 0 || !dockAlive(sl.hwnd) {
			continue
		}
		if minimized {
			if iconic, _, _ := procIsIconic.Call(sl.hwnd); iconic != 0 {
				wallShowWindowAsync.Call(sl.hwnd, swRestore)
			}
		}
		ForceWindowedStyle(sl.hwnd)
		if sl.taskbarHidden {
			dockTaskbarSet(sl.hwnd, false)
		}
	}
}

func (rt *dockHostRuntime) closeDockHost(stopGames bool) {
	if !rt.closeRequested.CompareAndSwap(false, true) {
		return
	}
	var pids []uint32
	if stopGames {
		rt.mu.Lock()
		seen := make(map[uint32]bool, len(rt.slots))
		for _, sl := range rt.slots {
			if sl.pid != 0 && !seen[sl.pid] {
				seen[sl.pid] = true
				pids = append(pids, sl.pid)
			}
		}
		rt.mu.Unlock()
	}
	rt.releaseAllTracked()
	if stopGames && len(pids) > 0 {
		var wg sync.WaitGroup
		for _, pid := range pids {
			wg.Add(1)
			go func(p uint32) {
				defer wg.Done()
				_ = StopSkyProcess(p)
			}(pid)
		}
		wg.Wait()
	}
	rt.mu.Lock()
	hwnd := rt.hwnd
	wv := rt.wv
	rt.mu.Unlock()
	if hwnd != 0 {
		procPostMessageW.Call(hwnd, wmClose, 0, 0)
	} else if wv != nil {
		wv.Terminate()
	}
}

func (rt *dockHostRuntime) matchesWindow(hwnd uintptr) bool {
	rt.mu.Lock()
	same := rt.hwnd == hwnd
	rt.mu.Unlock()
	return same
}

// ---------- 窗口子类化与前台事件钩子 ----------

var dockHostSubclassCb = syscall.NewCallback(func(hwnd, msg, wparam, lparam, _idSubclass, _refData uintptr) uintptr {
	dockActiveHostMu.Lock()
	rt := dockActiveHost
	dockActiveHostMu.Unlock()

	if rt != nil && rt.matchesWindow(hwnd) {
		switch msg {
		case dockWmDwmSendIconicThumbnail:
			maxW := int((lparam >> 16) & 0xFFFF)
			maxH := int(lparam & 0xFFFF)
			rt.handleSendIconicThumbnail(maxW, maxH)
			return 0
		case dockWmDwmSendIconicLivePreview:
			rt.handleSendIconicLivePreview()
			return 0
		case dockWmWindowPosChanging:
			if lparam != 0 {
				wp := (*dockWindowPos)(unsafe.Pointer(lparam))
				if wp.flags&uint32(swpNoZOrder) == 0 && wp.hwndInsertAfter == 0 {
					rt.mu.Lock()
					cover := rt.coverMode
					minimized := rt.minimized
					inSync := rt.inInternalZSync
					var slotsCopy []dockAttachedSlot
					if !inSync && !cover && !minimized && len(rt.slots) > 0 {
						slotsCopy = append([]dockAttachedSlot(nil), rt.slots...)
					}
					rt.mu.Unlock()
					if len(slotsCopy) > 0 {
						vis, allOwn, ownPIDs := dockBuildOwnSets(hwnd, slotsCopy)
						if len(vis) > 0 {
							// 容器与全部可见游戏已在最顶层且紧贴时，直接置 SWP_NOZORDER，彻底避免反复点击任务栏或顶栏时容器跳到游戏上方闪烁。
							broken, _, foreignAboveTop := dockZOrderHealth(hwnd, vis, allOwn, ownPIDs)
							if !broken && !foreignAboveTop {
								wp.flags |= uint32(swpNoZOrder)
							}
						}
					}
				}
			}
		case dockWmWindowPosChanged:
			if lparam != 0 {
				wp := (*dockWindowPos)(unsafe.Pointer(lparam))
				if wp.flags&uint32(swpNoZOrder) == 0 {
					rt.mu.Lock()
					need := !rt.inInternalZSync && !rt.dragBusy && !rt.coverMode && !rt.minimized && len(rt.slots) > 0
					var slotsCopy []dockAttachedSlot
					if need {
						slotsCopy = append([]dockAttachedSlot(nil), rt.slots...)
					}
					rt.mu.Unlock()
					if need && len(slotsCopy) > 0 {
						vis, allOwn, ownPIDs := dockBuildOwnSets(hwnd, slotsCopy)
						if broken, _, foreignAbove := dockZOrderHealth(hwnd, vis, allOwn, ownPIDs); broken || foreignAbove {
							go rt.syncZOrderLead(0, false)
						}
					}
				}
			}
		case wmActivate:
			active := wparam&0xFFFF != 0
			rt.mu.Lock()
			cover := rt.coverMode
			swapping := rt.swapAnimating
			minimized := rt.minimized
			dragBusy := rt.dragBusy
			wv := rt.wv
			var slotsCopy []dockAttachedSlot
			if active && !cover && !minimized && !dragBusy && len(rt.slots) > 0 {
				slotsCopy = append([]dockAttachedSlot(nil), rt.slots...)
			}
			rt.mu.Unlock()
			if !active {
				if cover && !swapping {
					rt.setCover(false)
					if wv != nil {
						wv.Dispatch(func() {
							wv.Eval("window.__dockCloseMenus && window.__dockCloseMenus()")
						})
					}
				}
			} else if len(slotsCopy) > 0 {
				// 仅当容器确实被外部窗口遮挡或 Z 序受损时才提层；反复点击已在最顶层的任务栏图标直接零操作、零闪烁。
				vis, allOwn, ownPIDs := dockBuildOwnSets(hwnd, slotsCopy)
				if broken, _, foreignAbove := dockZOrderHealth(hwnd, vis, allOwn, ownPIDs); broken || foreignAbove {
					rt.syncZOrderLead(0, false)
					go func() {
						time.Sleep(60 * time.Millisecond)
						rt.mu.Lock()
						ok := !rt.dragBusy && !rt.coverMode && !rt.minimized
						var recheck []dockAttachedSlot
						if ok {
							recheck = append([]dockAttachedSlot(nil), rt.slots...)
						}
						rt.mu.Unlock()
						if ok && len(recheck) > 0 {
							v2, o2, p2 := dockBuildOwnSets(hwnd, recheck)
							if b2, _, _ := dockZOrderHealth(hwnd, v2, o2, p2); b2 {
								rt.syncZOrderLead(0, false)
							}
						}
					}()
				}
			}
		case wmSizeWin:
			if wparam == dockSizeMinimized {
				rt.mu.Lock()
				was := rt.minimized
				rt.minimized = true
				rt.minimizedAt = time.Now()
				hwnds := make([]uintptr, 0, len(rt.slots))
				for _, sl := range rt.slots {
					if sl.hwnd != 0 {
						hwnds = append(hwnds, sl.hwnd)
					}
				}
				rt.mu.Unlock()
				if !was {
					for _, gh := range hwnds {
						if dockAlive(gh) {
							wallShowWindowAsync.Call(gh, wallSwShowMinNoActive)
						}
					}
				}
			} else {
				rt.mu.Lock()
				was := rt.minimized
				rt.minimized = false
				hwnds := make([]uintptr, 0, len(rt.slots))
				for _, sl := range rt.slots {
					if sl.hwnd != 0 {
						hwnds = append(hwnds, sl.hwnd)
					}
				}
				wv := rt.wv
				rt.mu.Unlock()
				if was {
					for _, gh := range hwnds {
						if dockAlive(gh) {
							if iconic, _, _ := procIsIconic.Call(gh); iconic != 0 {
								wallShowWindowAsync.Call(gh, swRestore)
							}
						}
					}
					if wv != nil {
						wv.Dispatch(func() {
							wv.Eval("window.__dockOnNativeRestore && window.__dockOnNativeRestore()")
						})
					}
					go func() {
						time.Sleep(80 * time.Millisecond)
						rt.syncZOrderLead(0, false)
					}()
				}
			}
		case dockWmDestroy:
			// 实际清理在 RunDockWebView 返回后的 defer 中统一完成。
		}
	}
	r, _, _ := dockProcDefSubclassProc.Call(hwnd, msg, wparam, lparam)
	return r
})

// dockActivatedByUserClick 判断当前前台切换是否由用户鼠标点击游戏窗口触发。
func dockActivatedByUserClick(hwnd uintptr) bool {
	if hwnd == 0 {
		return false
	}
	var pt point
	if r, _, _ := procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt))); r == 0 {
		return false
	}
	r, ok := getWindowRect(hwnd)
	if !ok {
		return false
	}
	if pt.X < r.Left || pt.X >= r.Right || pt.Y < r.Top || pt.Y >= r.Bottom {
		return false
	}
	if k, _, _ := procGetAsyncKeyState.Call(vkLButton); k&0x8001 != 0 {
		return true
	}
	return false
}

var dockHostFgHookCb = syscall.NewCallback(func(_hook, event, fgHwnd, idObject, _idChild, _thread, _time uintptr) uintptr {
	if event != EvSystemForeground || idObject != 0 || fgHwnd == 0 {
		return 0
	}
	dockActiveHostMu.Lock()
	rt := dockActiveHost
	dockActiveHostMu.Unlock()
	if rt == nil {
		return 0
	}

	rt.mu.Lock()
	idx, ok := rt.byHwnd[fgHwnd]
	if !ok || idx < 0 || idx >= len(rt.slots) {
		// 前台切到容器自身（如点击顶栏按钮）时保持当前活动槽位高亮；切到其它容器游戏或外部软件时清除高亮。
		shouldClear := fgHwnd != rt.hwnd && rt.lastFocusNotifyPID != 0 && rt.wv != nil
		wvClear := rt.wv
		if shouldClear {
			rt.lastFocusNotifyPID = 0
			rt.activeGame = 0
		}
		rt.mu.Unlock()
		if shouldClear && wvClear != nil {
			wvClear.Dispatch(func() {
				wvClear.Eval("window.__dockOnGameFocused && window.__dockOnGameFocused(0,false)")
			})
		}
		return 0
	}
	sl := rt.slots[idx]
	cover := rt.coverMode
	swapping := rt.swapAnimating
	minimized := rt.minimized
	minAt := rt.minimizedAt
	hwnd := rt.hwnd
	wv := rt.wv
	pid := sl.pid
	if pid == 0 {
		pid = wallWindowPID(fgHwnd)
	}
	now := time.Now()
	shouldNotifyFocus := false
	if wv != nil && pid != 0 && (pid != rt.lastFocusNotifyPID || now.Sub(rt.lastFocusNotifyAt) >= 150*time.Millisecond) {
		shouldNotifyFocus = true
		rt.lastFocusNotifyPID = pid
		rt.lastFocusNotifyAt = now
	}
	if !minimized {
		rt.activeGame = fgHwnd
		if pid != 0 {
			rt.lastFocusedPID = pid
		}
		if !swapping {
			rt.coverMode = false
		}
	}
	rt.mu.Unlock()

	if hwnd == 0 {
		return 0
	}
	iconic, _, _ := procIsIconic.Call(hwnd)
	if minimized || iconic != 0 {
		// 最小化后的 800ms 保护期内，忽略系统把焦点顺延给尚未缩下的游戏窗口，直接将其一并压回最小化，绝不把容器弹回。
		if !minAt.IsZero() && time.Since(minAt) < 800*time.Millisecond {
			if dockAlive(fgHwnd) {
				wallShowWindowAsync.Call(fgHwnd, wallSwShowMinNoActive)
			}
			return 0
		}
		// 超过保护期后用户确实通过 Alt+Tab 主动切回了某游戏：无焦点恢复容器以免只见游戏不见边框。
		if gameIconic, _, _ := procIsIconic.Call(fgHwnd); gameIconic != 0 {
			return 0
		}
		procShowWindow.Call(hwnd, dockSwShowNoActivate)
		rt.mu.Lock()
		rt.minimized = false
		rt.activeGame = fgHwnd
		if pid != 0 {
			rt.lastFocusedPID = pid
		}
		rt.coverMode = false
		rt.mu.Unlock()
	}
	if cover && !swapping && wv != nil {
		wv.Dispatch(func() {
			wv.Eval("window.__dockCloseMenus && window.__dockCloseMenus()")
		})
	}
	if swapping {
		return 0
	}
	byUserClick := dockActivatedByUserClick(fgHwnd)
	// 若为用户点击触发潜在自动切主位，避免先用旧小矩形下发异步 SetWindowPos 与即将到来的新大主区尺寸产生竞态。
	if sl.visible && !byUserClick {
		if cur, okG := getWindowRect(fgHwnd); okG && dockRectDrift(cur, sl.screenRc, 4) {
			dockApplyWindowRect(fgHwnd, sl.screenRc, !dockSizeDrift(cur, sl.screenRc, 2))
		}
	}
	rt.syncZOrderLead(fgHwnd, true)
	go func(h uintptr) {
		time.Sleep(60 * time.Millisecond)
		if fg, _, _ := procGetForegroundW.Call(); fg == h && dockAlive(h) {
			rt.syncZOrderLead(h, true)
		}
	}(fgHwnd)
	if shouldNotifyFocus {
		byUser := "false"
		if byUserClick {
			byUser = "true"
		}
		pidStr := strconv.FormatUint(uint64(pid), 10)
		wv.Dispatch(func() {
			wv.Eval("window.__dockOnGameFocused && window.__dockOnGameFocused(" + pidStr + "," + byUser + ")")
		})
	}
	return 0
})

// RunDockWebView 以无边框深色 WebView2 容器窗口运行单个多容器停靠宿主，阻塞至窗口关闭。
func RunDockWebView(opts WebDockOptions) error {
	if strings.TrimSpace(opts.TargetURL) == "" {
		return errors.New("RunDockWebView 缺少 TargetURL")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	px := enterPhysicalPixels()
	defer px.restore()

	title := opts.Title
	if title == "" {
		title = "游戏容器"
	}
	x, y, w, h := dockResolveWindowRect(opts.X, opts.Y, opts.W, opts.H)

	dataDir := strings.TrimSpace(opts.DataDir)
	if dataDir == "" {
		dataDir = filepath.Join(os.TempDir(), "sky-launcher-dock", dockSafeDirName(opts.DockID))
	}
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return err
	}

	wv := webview2.NewWithOptions(webview2.WebViewOptions{
		Debug:     false,
		DataPath:  filepath.Clean(dataDir),
		AutoFocus: true,
		WindowOptions: webview2.WindowOptions{
			Title:  title,
			Width:  uint(w),
			Height: uint(h),
			Center: false,
		},
	})
	if wv == nil {
		return errors.New("创建 WebView2 容器窗口失败")
	}
	defer wv.Destroy()

	hwnd := uintptr(wv.Window())
	rt := &dockHostRuntime{
		hwnd:     hwnd,
		wv:       wv,
		dockID:   opts.DockID,
		byHwnd:   map[uintptr]int{},
		lastWinX: int32(x),
		lastWinY: int32(y),
		lastWinW: int32(w),
		lastWinH: int32(h),
	}
	dockActiveHostMu.Lock()
	dockActiveHost = rt
	dockActiveHostMu.Unlock()
	defer func() {
		rt.mu.Lock()
		stopCh := rt.watchStop
		rt.watchStop = nil
		rt.mu.Unlock()
		if stopCh != nil {
			close(stopCh)
		}
		rt.releaseAllTracked()
		dockActiveHostMu.Lock()
		if dockActiveHost == rt {
			dockActiveHost = nil
		}
		dockActiveHostMu.Unlock()
	}()

	ApplyDarkTitleBar(hwnd)
	ApplyAppIcon(hwnd)
	ForceFullscreenStyle(hwnd)
	procShowWindow.Call(hwnd, swShow)
	procSetWindowPos.Call(hwnd, 0,
		dockInt32Param(int32(x)), dockInt32Param(int32(y)),
		dockInt32Param(int32(w)), dockInt32Param(int32(h)),
		dockSwpShowWindow|swpFrameChanged)
	var cr windowRect
	if ret, _, _ := procGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&cr))); ret != 0 && cr.right > 0 && cr.bottom > 0 {
		lp := uintptr(uint32(cr.right)&0xFFFF | uint32(cr.bottom)<<16)
		procPostMessageW.Call(hwnd, wmSizeWin, 0, lp)
	}

	dockProcSetWindowSubclass.Call(hwnd, dockHostSubclassCb, dockSubclassID, 0)
	defer dockProcRemoveWindowSubclass.Call(hwnd, dockHostSubclassCb, dockSubclassID)
	rt.enableTaskbarPreview()

	fgHook, _, _ := procSetWinEventHook.Call(EvSystemForeground, EvSystemForeground, 0, dockHostFgHookCb, 0, 0, 0)
	if fgHook != 0 {
		defer dockProcUnhookWinEvent.Call(fgHook)
	}
	rt.startZOrderWatch()

	_ = wv.Bind("__dockSyncSlots", func(cssW, cssH float64, slots []WebDockSlot) {
		rt.syncSlots(cssW, cssH, slots)
	})
	_ = wv.Bind("__dockSyncSlotsAnimated", func(cssW, cssH float64, slots []WebDockSlot, focusPid uint32) {
		rt.syncSlotsAnimated(cssW, cssH, slots, focusPid)
	})
	_ = wv.Bind("__dockStartDrag", func() {
		rt.startDrag()
	})
	_ = wv.Bind("__dockStartResize", func(edge string) {
		rt.startResize(edge)
	})
	_ = wv.Bind("__dockSetMotion", func(active bool) {
		rt.setMotion(active)
	})
	_ = wv.Bind("__dockSetCover", func(on bool) {
		rt.setCover(on)
	})
	_ = wv.Bind("__dockFocusGame", func(pid uint32) {
		rt.focusGame(pid)
	})
	_ = wv.Bind("__dockMinimize", func() {
		rt.minimizeWindow()
	})
	_ = wv.Bind("__dockMaximize", func() {
		rt.toggleMaximize()
	})
	_ = wv.Bind("__dockGetWindowRect", func() WebDockRect {
		return rt.getWindowRectInfo()
	})
	_ = wv.Bind("__dockClose", func() {
		rt.closeDockHost(false)
	})
	_ = wv.Bind("__dockCloseWithGames", func() {
		rt.closeDockHost(true)
	})

	wv.Navigate(opts.TargetURL)
	wv.Run()
	return nil
}
