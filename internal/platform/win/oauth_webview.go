// @summary 手机版 WebView2 OAuth 取票窗口与 Session Cookie 长期持久化封装
package win

import (
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"github.com/jchv/go-webview2/pkg/edge"
	"golang.org/x/sys/windows"
)

const (
	wmDestroy        = 0x0002
	wmMove           = 0x0003
	wmSize           = 0x0005
	wmActivate       = 0x0006
	wmClose          = 0x0010
	wmMoving         = 0x0216
	wmAppDispatch    = 0x8001
	wsVisible        = 0x10000000
	idcArrow         = 32512
	colorWindowFrame = 5
)

var (
	kernel32Mod            = windows.NewLazySystemDLL("kernel32.dll")
	procGetModuleHandleW   = kernel32Mod.NewProc("GetModuleHandleW")
	procRegisterClassExW   = user32.NewProc("RegisterClassExW")
	procCreateWindowExW    = user32.NewProc("CreateWindowExW")
	procDefWindowProcW     = user32.NewProc("DefWindowProcW")
	procDestroyWindow      = user32.NewProc("DestroyWindow")
	procPostQuitMessage    = user32.NewProc("PostQuitMessage")
	procGetMessageW        = user32.NewProc("GetMessageW")
	procTranslateMessage   = user32.NewProc("TranslateMessage")
	procDispatchMessageW   = user32.NewProc("DispatchMessageW")
	procLoadCursorW        = user32.NewProc("LoadCursorW")
	procUpdateWindow       = user32.NewProc("UpdateWindow")
	oauthWndClassOnce      sync.Once
	oauthActiveWindowMu    sync.Mutex
	oauthActiveWindowState *oauthWinState
)

type wndClassExW struct {
	cbSize        uint32
	style         uint32
	lpfnWndProc   uintptr
	cbClsExtra    int32
	cbWndExtra    int32
	hInstance     uintptr
	hIcon         uintptr
	hCursor       uintptr
	hbrBackground uintptr
	lpszMenuName  *uint16
	lpszClassName *uint16
	hIconSm       uintptr
}

type winMsg struct {
	hwnd    uintptr
	message uint32
	wParam  uintptr
	lParam  uintptr
	time    uint32
	pt      struct{ x, y int32 }
}

type oauthWinState struct {
	hwnd        uintptr
	webHost     uintptr
	chromium    *edge.Chromium
	wvPtr       unsafe.Pointer
	mu          sync.Mutex
	queue       []func()
	titleMu     sync.Mutex
	title       string
	hoverBtn    int
	mouseTrack  bool
}

func (s *oauthWinState) dispatch(fn func()) {
	s.mu.Lock()
	s.queue = append(s.queue, fn)
	s.mu.Unlock()
	_, _, _ = procPostMessageW.Call(s.hwnd, wmAppDispatch, 0, 0)
}

func (s *oauthWinState) drainQueue() {
	for {
		s.mu.Lock()
		if len(s.queue) == 0 {
			s.mu.Unlock()
			return
		}
		fn := s.queue[0]
		s.queue = s.queue[1:]
		s.mu.Unlock()
		fn()
	}
}

func oauthWndProc(hwnd, msg, wParam, lParam uintptr) uintptr {
	oauthActiveWindowMu.Lock()
	st := oauthActiveWindowState
	oauthActiveWindowMu.Unlock()

	switch msg {
	case wmNcCalcSizeMsg:
		if wParam != 0 {
			return 0
		}
		r, _, _ := procDefWindowProcW.Call(hwnd, msg, wParam, lParam)
		return r
	case wmNcHitTestMsg:
		return oauthNcHitTest(hwnd, lParam)
	case wmEraseBkgndMsg:
		return 1
	case wmPaintMsg:
		paintOAuthFrame(st)
		return 0
	case wmMouseMoveMsg:
		if st != nil {
			x := int32(int16(lParam & 0xFFFF))
			y := int32(int16((lParam >> 16) & 0xFFFF))
			btn := oauthHitButton(hwnd, x, y)
			if !st.mouseTrack {
				st.mouseTrack = true
				tme := oauthTrackMouseEvent{
					cbSize:    uint32(unsafe.Sizeof(oauthTrackMouseEvent{})),
					dwFlags:   tmeLeaveFlag,
					hwndTrack: hwnd,
				}
				_, _, _ = procTrackMouseEvent.Call(uintptr(unsafe.Pointer(&tme)))
			}
			if btn != st.hoverBtn {
				st.hoverBtn = btn
				var cr rect
				if ret, _, _ := procGetClientRectWin.Call(hwnd, uintptr(unsafe.Pointer(&cr))); ret != 0 {
					bar := rect{Left: 0, Top: 0, Right: cr.Right, Bottom: oauthTitleBarHeight(hwnd)}
					_, _, _ = procInvalidate.Call(hwnd, uintptr(unsafe.Pointer(&bar)), 0)
				}
			}
		}
		return 0
	case wmMouseLeaveMsg:
		if st != nil {
			st.mouseTrack = false
			if st.hoverBtn != oauthBtnNone {
				st.hoverBtn = oauthBtnNone
				var cr rect
				if ret, _, _ := procGetClientRectWin.Call(hwnd, uintptr(unsafe.Pointer(&cr))); ret != 0 {
					bar := rect{Left: 0, Top: 0, Right: cr.Right, Bottom: oauthTitleBarHeight(hwnd)}
					_, _, _ = procInvalidate.Call(hwnd, uintptr(unsafe.Pointer(&bar)), 0)
				}
			}
		}
		return 0
	case wmLButtonUpMsg:
		if st != nil {
			x := int32(int16(lParam & 0xFFFF))
			y := int32(int16((lParam >> 16) & 0xFFFF))
			switch oauthHitButton(hwnd, x, y) {
			case oauthBtnMin:
				_, _, _ = procShowWindow.Call(hwnd, swMinimize)
			case oauthBtnClose:
				_, _, _ = procPostMessageW.Call(hwnd, wmClose, 0, 0)
			}
		}
		return 0
	case wmMove, wmMoving:
		if st != nil && st.chromium != nil {
			_ = st.chromium.NotifyParentWindowPositionChanged()
		}
		return 0
	case wmSize:
		layoutOAuthWebHost(st)
		return 0
	case wmActivate:
		if wParam != 0 && st != nil && st.chromium != nil {
			st.chromium.Focus()
		}
		return 0
	case wmAppDispatch:
		if st != nil {
			st.drainQueue()
		}
		return 0
	case wmClose:
		if st != nil && st.chromium != nil {
			closeWebViewController(st.chromium.GetController())
		}
		_, _, _ = procDestroyWindow.Call(hwnd)
		return 0
	case wmDestroy:
		_, _, _ = procPostQuitMessage.Call(0)
		return 0
	default:
		r, _, _ := procDefWindowProcW.Call(hwnd, msg, wParam, lParam)
		return r
	}
}

func registerOAuthWindowClass() (*uint16, uintptr) {
	className, _ := syscall.UTF16PtrFromString("SkyLauncherOAuthWindow")
	hInst, _, _ := procGetModuleHandleW.Call(0)
	oauthWndClassOnce.Do(func() {
		cursor, _, _ := procLoadCursorW.Call(0, idcArrow)
		wc := wndClassExW{
			cbSize:        uint32(unsafe.Sizeof(wndClassExW{})),
			lpfnWndProc:   syscall.NewCallback(oauthWndProc),
			hInstance:     hInst,
			hCursor:       cursor,
			hbrBackground: colorWindowFrame + 1,
			lpszClassName: className,
		}
		_, _, _ = procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))
	})
	return className, hInst
}

// RunOAuthWindow 打开（或静默运行）手机版 TGC 官方 OAuth 窗口，持久化 Session Cookie 并拦截 oauth_redirect JSON。
func RunOAuthWindow(cfg OAuthWindowConfig) (string, error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	EnterThreadDPIAwareness()

	if cfg.SilentTimeoutSec <= 0 {
		cfg.SilentTimeoutSec = 12
	}
	if cfg.Silent && strings.EqualFold(cfg.Channel, "Facebook") && cfg.SilentTimeoutSec < 18 {
		cfg.SilentTimeoutSec = 18
	}
	if cfg.TimeoutSec <= 0 {
		cfg.TimeoutSec = 180
	}
	if err := os.MkdirAll(cfg.ProfileDir, 0o755); err != nil {
		return "", err
	}
	ensureSessionCookiePersistence(cfg.ProfileDir)

	args := []string{
		"--disable-blink-features=AutomationControlled",
	}
	if cfg.ProxyURL != "" {
		args = append(args, "--proxy-server="+cfg.ProxyURL)
	}
	_ = os.Setenv("WEBVIEW2_ADDITIONAL_BROWSER_ARGUMENTS", strings.Join(args, " "))

	winW, winH := oauthWindowSize(cfg.Channel)
	ox, oy, ow, oh := ScaleWindowToWorkArea(winW, winH)
	className, hInst := registerOAuthWindowClass()
	titleText := "Sky OAuth - " + cfg.Channel
	titlePtr, _ := syscall.UTF16PtrFromString(titleText)
	// 使用无边框 WS_POPUP + WS_THICKFRAME 配合纯 GDI 深色自绘顶栏，彻底杜绝浅色系统下系统标题栏反白及文字黑底块问题。
	style := uintptr(wsPopup | wsThickFrame | wsMinimizeBoxStyle | wsClipChildren)
	if !cfg.Silent {
		style |= wsVisible
	}
	hwnd, _, _ := procCreateWindowExW.Call(
		wsExAppwindow,
		uintptr(unsafe.Pointer(className)),
		uintptr(unsafe.Pointer(titlePtr)),
		style,
		uintptr(int32(ox)),
		uintptr(int32(oy)),
		uintptr(int32(ow)),
		uintptr(int32(oh)),
		0, 0, hInst, 0,
	)
	if hwnd == 0 {
		return "", errors.New("创建 OAuth 窗口失败")
	}

	disableNonClientFrame(hwnd)
	ApplyAppIcon(hwnd)
	webHost := createOAuthWebHost(hwnd)
	if webHost == 0 {
		_, _, _ = procDestroyWindow.Call(hwnd)
		return "", errors.New("创建 OAuth 内容宿主窗口失败")
	}

	chromium := edge.NewChromium()
	chromium.DataPath = filepath.Clean(cfg.ProfileDir)
	st := &oauthWinState{hwnd: hwnd, webHost: webHost, chromium: chromium, title: titleText}

	oauthActiveWindowMu.Lock()
	oauthActiveWindowState = st
	oauthActiveWindowMu.Unlock()
	defer func() {
		oauthActiveWindowMu.Lock()
		if oauthActiveWindowState == st {
			oauthActiveWindowState = nil
		}
		oauthActiveWindowMu.Unlock()
	}()

	if cfg.Silent {
		HideWindow(hwnd)
	} else {
		_, _, _ = procShowWindow.Call(hwnd, swShow)
		_, _, _ = procUpdateWindow.Call(hwnd)
	}

	var once sync.Once
	doneCh := make(chan struct{})
	var resultJSON string
	var retErr error

	closeGracefully := func() {
		st.dispatch(func() {
			closeWebViewController(chromium.GetController())
			_, _, _ = procDestroyWindow.Call(hwnd)
		})
	}

	chromium.NavigationCompletedCallback = func(sender *edge.ICoreWebView2, args *edge.ICoreWebView2NavigationCompletedEventArgs) {
		if sender != nil {
			atomic.StorePointer(&st.wvPtr, unsafe.Pointer(sender))
		}
		if args != nil {
			ok, errCode := readNavigationCompletedArgs(args)
			if !ok {
				Logf("[oauth:%s] 页面导航失败 webError=%d", cfg.Channel, errCode)
				// COREWEBVIEW2_WEB_ERROR_STATUS: 1=CN_INVALID, 2=EXPIRED, 4=REVOKED, 5=CERT_INVALID
				if !cfg.Silent && (errCode == 1 || errCode == 2 || errCode == 4 || errCode == 5) {
					st.dispatch(func() {
						setOAuthFrameTitle(st, "Sky OAuth - "+cfg.Channel+" · 证书/代理异常，请检查代理规则或设置登录代理")
					})
				}
			}
		}
	}

	chromium.MessageCallback = func(msg string) {
		var env struct {
			Type  string `json:"type"`
			Stage string `json:"stage"`
			Raw   string `json:"raw"`
		}
		if err := json.Unmarshal([]byte(msg), &env); err != nil {
			return
		}
		switch env.Type {
		case "log":
			if env.Stage != "" {
				Logf("[oauth:%s] %s", cfg.Channel, env.Stage)
				if !cfg.Silent {
					st.dispatch(func() {
						setOAuthFrameTitle(st, "Sky OAuth - "+cfg.Channel+" · "+env.Stage)
					})
				}
			}
		case "done":
			var parsed struct {
				ID    string `json:"id"`
				Alias string `json:"alias"`
				Token string `json:"token"`
			}
			if err := json.Unmarshal([]byte(env.Raw), &parsed); err != nil || parsed.ID == "" || parsed.Token == "" {
				return
			}
			out, _ := json.Marshal(parsed)
			once.Do(func() {
				resultJSON = string(out)
				close(doneCh)
				// 先把所有 Session Cookie（如华为 CASTGC）升级为 180 天持久化 Cookie，再关闭窗口。
				st.dispatch(func() {
					wv := atomic.LoadPointer(&st.wvPtr)
					if wv == nil {
						wv = getCoreWebView2FromController(chromium.GetController())
					}
					persistSessionCookies(wv, cfg.Channel, func() {
						go func() {
							time.Sleep(350 * time.Millisecond)
							closeGracefully()
						}()
					})
				})
			})
		}
	}

	if !chromium.Embed(webHost) {
		_, _, _ = procDestroyWindow.Call(hwnd)
		return "", errors.New("初始化 OAuth WebView2 失败")
	}
	if settings, err := chromium.GetSettings(); err == nil && settings != nil {
		_ = settings.PutAreDefaultContextMenusEnabled(false)
		_ = settings.PutAreDevToolsEnabled(false)
	}
	layoutOAuthWebHost(st)
	if !cfg.Silent {
		chromium.Focus()
	}
	if wv := getCoreWebView2FromController(chromium.GetController()); wv != nil {
		atomic.StorePointer(&st.wvPtr, wv)
	}

	chromium.Init(oauthInitScript(cfg.Channel, cfg.Silent))
	chromium.Navigate("https://live.radiance.thatgamecompany.com/account/auth/oauth_signin?type=" + url.QueryEscape(cfg.Channel) + "&token=")

	if cfg.Silent {
		go func() {
			select {
			case <-doneCh:
			case <-time.After(time.Duration(cfg.SilentTimeoutSec) * time.Second):
				if cfg.SilentFailOnly {
					once.Do(func() {
						retErr = errors.New("静默续期超时")
						close(doneCh)
						closeGracefully()
					})
					return
				}
				st.dispatch(func() {
					ShowWindowCentered(hwnd, ow, oh)
					chromium.Resize()
				})
			}
		}()
	}

	go func() {
		select {
		case <-doneCh:
		case <-time.After(time.Duration(cfg.TimeoutSec) * time.Second):
			once.Do(func() {
				retErr = errors.New("OAuth 登录超时")
				close(doneCh)
				closeGracefully()
			})
		}
	}()

	var m winMsg
	for {
		r, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(r) <= 0 {
			break
		}
		_, _, _ = procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		_, _, _ = procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
	}

	once.Do(func() {
		if resultJSON == "" && retErr == nil {
			retErr = errors.New("OAuth 窗口已取消关闭")
		}
	})
	return resultJSON, retErr
}

func oauthInitScript(channel string, silent bool) string {
	fbSilentConfirm := ""
	if silent && strings.EqualFold(strings.TrimSpace(channel), "Facebook") {
		// Facebook v24.0 OAuth 即使已登录且已授权过，仍会在 dialog/oauth 或 privacy/consent/gdp 展示「以 XXX 身份继续」确认页。
		// 仅在静默续期模式下、确认页面不存在账密/二次验证输入框且位于授权确认路径时，纯 DOM 自动点击一次继续按钮（不触碰 chrome.webview）。
		fbSilentConfirm = `
(function() {
  var host = (location.hostname || "").toLowerCase();
  if (host !== "facebook.com" && host.slice(-13) !== ".facebook.com") return;
  var path = (location.pathname || "").toLowerCase();
  var isConsentPath = path.indexOf("/dialog/oauth") >= 0 || path.indexOf("/privacy/consent/gdp") >= 0;
  if (!isConsentPath) return;
  if (path.indexOf("/login") >= 0 || path.indexOf("/checkpoint") >= 0 || path.indexOf("/two_step") >= 0) return;

  var clicked = false;
  var tries = 0;
  var confirmPatterns = [
    /^以.+身份继续$/,
    /^以.+身分繼續$/,
    /^继续$/,
    /^繼續$/,
    /^continue as /i,
    /^continue$/i,
    /^.+としてログイン$/,
    /^.+님으로 계속$/
  ];

  function matchesConfirm(text) {
    var s = (text || "").replace(/\s+/g, " ").trim();
    if (!s || s.length > 64) return false;
    for (var i = 0; i < confirmPatterns.length; i++) {
      if (confirmPatterns[i].test(s)) return true;
    }
    return false;
  }

  function isVisible(el) {
    if (!el || !el.getBoundingClientRect) return false;
    var r = el.getBoundingClientRect();
    return r.width > 20 && r.height > 16;
  }

  function findConfirmButton() {
    if (document.querySelector('input[type="password"], input[name="pass"], input[name="email"], input[name="approvals_code"]')) {
      return null;
    }
    var legacy = document.querySelector('button[name="__CONFIRM__"], input[name="__CONFIRM__"]');
    if (legacy && isVisible(legacy) && !legacy.disabled) return legacy;

    var nodes = document.querySelectorAll('div[role="button"], button, span[role="button"]');
    for (var i = 0; i < nodes.length; i++) {
      var el = nodes[i];
      if (!isVisible(el)) continue;
      if (el.getAttribute("aria-disabled") === "true" || el.disabled) continue;
      var label = el.getAttribute("aria-label") || "";
      if (matchesConfirm(label)) return el;
    }
    for (var j = 0; j < nodes.length; j++) {
      var el2 = nodes[j];
      if (!isVisible(el2)) continue;
      if (el2.getAttribute("aria-disabled") === "true" || el2.disabled) continue;
      if (matchesConfirm(el2.innerText || el2.textContent || "")) return el2;
    }
    return null;
  }

  var timer = setInterval(function() {
    if (clicked) { clearInterval(timer); return; }
    tries++;
    var btn = findConfirmButton();
    if (btn) {
      clicked = true;
      clearInterval(timer);
      setTimeout(function() {
        try { btn.click(); } catch (e) {}
      }, 550);
      return;
    }
    if (tries > 60) clearInterval(timer);
  }, 250);
})();
`
	}
	return fbSilentConfirm + `
(function() {
  // 仅在 TGC 中转与回调域名执行，不在 Facebook/Google 等第三方登录页触发任何 DOM 或 window.chrome.webview 访问，降低风控特征。
  if (location.hostname !== "live.radiance.thatgamecompany.com") return;
  function post(obj) {
    try { window.chrome && window.chrome.webview && window.chrome.webview.postMessage(JSON.stringify(obj)); } catch (e) {}
  }
  try {
    if (window.top === window) {
      var host = location.hostname || "";
      var path = location.pathname || "";
      if (host) post({ type: "log", stage: host + path });
    }
  } catch (e) {}

  if (location.href.indexOf("https://live.radiance.thatgamecompany.com/account/auth/oauth_signin") === 0) {
    var paint = function() {
      if (!document.documentElement) return;
      document.documentElement.style.background = "#101012";
      if (document.body && !document.getElementById("__sky_loading")) {
        document.body.style.cssText = "margin:0;background:#101012;color:#f4f2ef;font-family:'Segoe UI','Microsoft YaHei UI',sans-serif;display:flex;align-items:center;justify-content:center;height:100vh;";
        var box = document.createElement("div");
        box.id = "__sky_loading";
        box.style.cssText = "text-align:center;padding:24px;max-width:340px;";
        box.innerHTML = '<div style="width:26px;height:26px;margin:0 auto 14px;border:2px solid rgba(216,180,124,0.25);border-top-color:#d8b47c;border-radius:50%;animation:skyspin 0.8s linear infinite;"></div>' +
          '<div style="font-size:14px;font-weight:600;color:#f4f2ef;">正在跳转至登录页…</div>' +
          '<div style="margin-top:8px;font-size:12px;color:#8f8c85;">若长时间无响应，请检查系统代理或设置中的登录代理</div>';
        var st = document.createElement("style");
        st.textContent = "@keyframes skyspin{to{transform:rotate(360deg)}}";
        document.head && document.head.appendChild(st);
        document.body.appendChild(box);
      }
    };
    if (document.readyState === "loading") document.addEventListener("DOMContentLoaded", paint);
    else paint();
  }

  if (location.href.indexOf("https://live.radiance.thatgamecompany.com/account/auth/oauth_redirect") !== 0) return;
  var tries = 0;
  var timer = setInterval(function() {
    tries++;
    var txt = document.body ? (document.body.innerText || "").trim() : "";
    if (txt.indexOf("{") === 0) {
      try {
        var obj = JSON.parse(txt);
        if (obj && obj.id && obj.token) {
          clearInterval(timer);
          post({ type: "done", raw: txt });
          return;
        }
      } catch (e) {}
    }
    if (tries > 200) clearInterval(timer);
  }, 50);
})();
`
}

// ---------- COM vtable 辅助：Controller.Close / GetCoreWebView2 / CallDevToolsProtocolMethod ----------

func vtblSlot(comObj unsafe.Pointer, slot int) uintptr {
	vtbl := *(*unsafe.Pointer)(comObj)
	return *(*uintptr)(unsafe.Add(vtbl, uintptr(slot)*unsafe.Sizeof(uintptr(0))))
}

func closeWebViewController(ctrl *edge.ICoreWebView2Controller) {
	if ctrl == nil {
		return
	}
	obj := unsafe.Pointer(ctrl)
	// ICoreWebView2Controller::Close 在 vtable 槽位 24
	_, _, _ = syscall.SyscallN(vtblSlot(obj, 24), uintptr(obj))
}

func getCoreWebView2FromController(ctrl *edge.ICoreWebView2Controller) unsafe.Pointer {
	if ctrl == nil {
		return nil
	}
	obj := unsafe.Pointer(ctrl)
	var wv unsafe.Pointer
	// ICoreWebView2Controller::GetCoreWebView2 在 vtable 槽位 25
	hr, _, _ := syscall.SyscallN(vtblSlot(obj, 25), uintptr(obj), uintptr(unsafe.Pointer(&wv)))
	if int32(hr) < 0 {
		return nil
	}
	return wv
}

func readNavigationCompletedArgs(args *edge.ICoreWebView2NavigationCompletedEventArgs) (bool, uint32) {
	obj := unsafe.Pointer(args)
	var okInt int32
	var errStatus uint32
	// GetIsSuccess = slot 3, GetWebErrorStatus = slot 4
	_, _, _ = syscall.SyscallN(vtblSlot(obj, 3), uintptr(obj), uintptr(unsafe.Pointer(&okInt)))
	_, _, _ = syscall.SyscallN(vtblSlot(obj, 4), uintptr(obj), uintptr(unsafe.Pointer(&errStatus)))
	return okInt != 0, errStatus
}

type cdpCompletedVtbl struct {
	QueryInterface uintptr
	AddRef         uintptr
	Release        uintptr
	Invoke         uintptr
}

type cdpCompletedHandler struct {
	vtbl *cdpCompletedVtbl
	id   uint64
}

var (
	cdpNextID     uint64
	cdpHandlers   sync.Map // map[uint64]*cdpCompletedEntry
	cdpSharedVtbl cdpCompletedVtbl
	cdpVtblOnce   sync.Once
)

type cdpCompletedEntry struct {
	handler *cdpCompletedHandler
	cb      func(hr uintptr, jsonStr string)
}

func initCDPVtbl() {
	cdpVtblOnce.Do(func() {
		cdpSharedVtbl = cdpCompletedVtbl{
			QueryInterface: syscall.NewCallback(func(this unsafe.Pointer, _ unsafe.Pointer, ppv *unsafe.Pointer) uintptr {
				if ppv != nil {
					*ppv = this
				}
				return 0
			}),
			AddRef:  syscall.NewCallback(func(_ unsafe.Pointer) uintptr { return 1 }),
			Release: syscall.NewCallback(func(_ unsafe.Pointer) uintptr { return 1 }),
			Invoke: syscall.NewCallback(func(this *cdpCompletedHandler, hr uintptr, jsonPtr *uint16) uintptr {
				var s string
				if jsonPtr != nil {
					s = windows.UTF16PtrToString(jsonPtr)
				}
				if raw, ok := cdpHandlers.LoadAndDelete(this.id); ok {
					if entry, ok2 := raw.(*cdpCompletedEntry); ok2 && entry.cb != nil {
						entry.cb(hr, s)
					}
				}
				return 0
			}),
		}
	})
}

func callCDP(wvPtr unsafe.Pointer, method, paramsJSON string, cb func(hr uintptr, resJSON string)) {
	if wvPtr == nil {
		if cb != nil {
			cb(1, "")
		}
		return
	}
	initCDPVtbl()
	id := atomic.AddUint64(&cdpNextID, 1)
	h := &cdpCompletedHandler{vtbl: &cdpSharedVtbl, id: id}
	cdpHandlers.Store(id, &cdpCompletedEntry{handler: h, cb: cb})

	mPtr, _ := syscall.UTF16PtrFromString(method)
	pPtr, _ := syscall.UTF16PtrFromString(paramsJSON)
	// ICoreWebView2::CallDevToolsProtocolMethod 在 vtable 槽位 36
	hr, _, _ := syscall.SyscallN(
		vtblSlot(wvPtr, 36),
		uintptr(wvPtr),
		uintptr(unsafe.Pointer(mPtr)),
		uintptr(unsafe.Pointer(pPtr)),
		uintptr(unsafe.Pointer(h)),
	)
	if int32(hr) < 0 {
		if _, loaded := cdpHandlers.LoadAndDelete(id); loaded && cb != nil {
			cb(hr, "")
		}
	}
}

// oauthWindowSize 按渠道返回初始窗口尺寸：Huawei / Facebook 需桌面宽窗以完整展示扫码二维码或桌面布局。
func oauthWindowSize(channel string) (int, int) {
	switch strings.ToLower(strings.TrimSpace(channel)) {
	case "facebook", "huawei":
		return 960, 720
	default:
		return 430, 760
	}
}

func isAntiBotCookie(name string) bool {
	switch name {
	case "_abck", "bm_sz", "bm_sv", "bm_mi", "ak_bmsc",
		"wd", "presence", "dpr", "act", "m_pixel_ratio":
		return true
	default:
		return false
	}
}

type cdpCookie struct {
	Name     string  `json:"name"`
	Value    string  `json:"value"`
	Domain   string  `json:"domain"`
	Path     string  `json:"path"`
	Expires  float64 `json:"expires"`
	HTTPOnly bool    `json:"httpOnly"`
	Secure   bool    `json:"secure"`
	Session  bool    `json:"session"`
	SameSite string  `json:"sameSite,omitempty"`
}

// persistSessionCookies 复刻手机端 WebView 长期保存能力：将所有 Session-only Cookie 升级为 180 天持久化 Cookie。
func persistSessionCookies(wvPtr unsafe.Pointer, channel string, onDone func()) {
	var doneOnce sync.Once
	finish := func() {
		doneOnce.Do(onDone)
	}
	if wvPtr == nil {
		finish()
		return
	}
	// 最长等待 2.5 秒，绝不阻塞 OAuth 返回。
	go func() {
		time.Sleep(2500 * time.Millisecond)
		finish()
	}()

	callCDP(wvPtr, "Network.getAllCookies", "{}", func(hr uintptr, resJSON string) {
		if int32(hr) < 0 || resJSON == "" {
			finish()
			return
		}
		var resp struct {
			Cookies []cdpCookie `json:"cookies"`
		}
		if err := json.Unmarshal([]byte(resJSON), &resp); err != nil {
			finish()
			return
		}
		var sessions []cdpCookie
		for _, c := range resp.Cookies {
			if c.Name == "" || c.Domain == "" || isAntiBotCookie(c.Name) {
				continue
			}
			if c.Session || c.Expires <= 0 {
				sessions = append(sessions, c)
			}
		}
		if len(sessions) == 0 {
			finish()
			return
		}

		exp := float64(time.Now().Add(180 * 24 * time.Hour).Unix())
		var remaining int32 = int32(len(sessions))
		Logf("[oauth:%s] 持久化 %d 个会话 Cookie（180 天）", channel, len(sessions))
		for _, c := range sessions {
			payload := map[string]any{
				"name":     c.Name,
				"value":    c.Value,
				"path":     c.Path,
				"secure":   c.Secure,
				"httpOnly": c.HTTPOnly,
				"expires":  exp,
			}
			if strings.HasPrefix(c.Name, "__Host-") {
				p := c.Path
				if p == "" {
					p = "/"
				}
				payload["url"] = "https://" + strings.TrimPrefix(c.Domain, ".") + p
			} else {
				payload["domain"] = c.Domain
			}
			if c.SameSite != "" {
				payload["sameSite"] = c.SameSite
			}
			raw, err := json.Marshal(payload)
			if err != nil {
				if atomic.AddInt32(&remaining, -1) <= 0 {
					finish()
				}
				continue
			}
			callCDP(wvPtr, "Network.setCookie", string(raw), func(_ uintptr, _ string) {
				if atomic.AddInt32(&remaining, -1) <= 0 {
					finish()
				}
			})
		}
	})
}
