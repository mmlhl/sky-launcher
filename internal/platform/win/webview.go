// @summary 主控台 WebView2 桌面窗口与 OAuth 窗口公共配置
package win

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"time"

	webview2 "github.com/jchv/go-webview2"
)

var (
	mainWinMu   sync.Mutex
	mainWinView webview2.WebView
	mainWinHwnd uintptr
)

// FocusMainWindow 将主控台窗口从托盘/最小化状态恢复并置前。
func FocusMainWindow() bool {
	mainWinMu.Lock()
	w := mainWinView
	h := mainWinHwnd
	mainWinMu.Unlock()
	if w != nil && h != 0 {
		w.Dispatch(func() { restoreAndFocus(h) })
		return true
	}
	if h != 0 {
		return FocusWindowHandle(h)
	}
	return false
}

// QuitMainWindow 安全关闭主控台 WebView2 窗口以退出应用程序。
func QuitMainWindow() {
	mainWinMu.Lock()
	w := mainWinView
	mainWinMu.Unlock()
	if w != nil {
		w.Dispatch(func() { w.Terminate() })
	}
}

// DesktopWindowOptions 描述主控台 WebView2 桌面窗口的尺寸、几何恢复与托盘配置。
type DesktopWindowOptions struct {
	Title            string
	TargetURL        string
	DataDir          string
	DefaultWidth     int
	DefaultHeight    int
	Geometry         WindowGeometry
	OnGeometryChange func(WindowGeometry)
	TrayShowLabel    string
	TrayQuitLabel    string
}

// OAuthWindowConfig 描述独立 WebView2 OAuth 取票窗口参数。
type OAuthWindowConfig struct {
	Channel          string
	ProfileDir       string
	ProxyURL         string
	Silent           bool
	SilentFailOnly   bool
	SilentTimeoutSec int
	TimeoutSec       int
}

// RunDesktopWindow 启动主控台 WebView2 桌面窗口并阻塞至窗口关闭。
func RunDesktopWindow(title, targetURL, dataDir string, width, height int) error {
	return RunDesktopWindowWithOptions(DesktopWindowOptions{
		Title:         title,
		TargetURL:     targetURL,
		DataDir:       dataDir,
		DefaultWidth:  width,
		DefaultHeight: height,
	})
}

// RunDesktopWindowWithOptions 按几何恢复与系统托盘配置启动主控台 WebView2 桌面窗口。
func RunDesktopWindowWithOptions(opts DesktopWindowOptions) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	EnterThreadDPIAwareness()

	if err := os.MkdirAll(opts.DataDir, 0o755); err != nil {
		return err
	}
	defW, defH := opts.DefaultWidth, opts.DefaultHeight
	if defW <= 0 {
		defW = 980
	}
	if defH <= 0 {
		defH = 720
	}
	_, _, wPx, hPx := ScaleWindowToWorkArea(defW, defH)
	w := webview2.NewWithOptions(webview2.WebViewOptions{
		Debug:     false,
		DataPath:  filepath.Clean(opts.DataDir),
		AutoFocus: true,
		WindowOptions: webview2.WindowOptions{
			Title:  opts.Title,
			Width:  uint(wPx),
			Height: uint(hPx),
			Center: false,
		},
	})
	if w == nil {
		return errors.New("创建桌面 WebView2 窗口失败")
	}
	defer w.Destroy()

	hwnd := uintptr(w.Window())
	mainWinMu.Lock()
	mainWinView = w
	mainWinHwnd = hwnd
	mainWinMu.Unlock()
	defer func() {
		mainWinMu.Lock()
		if mainWinView == w {
			mainWinView = nil
			mainWinHwnd = 0
		}
		mainWinMu.Unlock()
	}()
	ApplyWindowGeometry(hwnd, opts.Geometry, opts.DefaultWidth, opts.DefaultHeight)
	ApplyAppIcon(hwnd)
	MakeBorderless(hwnd)

	tray, trayErr := StartTray(opts.Title, TrayCallbacks{
		OnShow: func() {
			w.Dispatch(func() { restoreAndFocus(hwnd) })
		},
		OnQuit: func() {
			w.Dispatch(func() { w.Terminate() })
		},
		ShowLabel: opts.TrayShowLabel,
		QuitLabel: opts.TrayQuitLabel,
	})
	if trayErr != nil {
		Logf("[tray] 启动系统托盘失败（已降级继续）: %v", trayErr)
	}
	if tray != nil {
		defer tray.Close()
	}

	lastSaved := opts.Geometry
	saveIfChanged := func() {
		if opts.OnGeometryChange == nil {
			return
		}
		if g, ok := CaptureWindowGeometry(hwnd); ok && g != lastSaved {
			lastSaved = g
			opts.OnGeometryChange(g)
		}
	}

	stopGeo := make(chan struct{})
	geoDone := make(chan struct{})
	go func() {
		defer close(geoDone)
		if opts.OnGeometryChange == nil {
			return
		}
		ticker := time.NewTicker(3 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				saveIfChanged()
			case <-stopGeo:
				return
			}
		}
	}()

	w.Navigate(opts.TargetURL)
	w.Run()

	close(stopGeo)
	<-geoDone
	saveIfChanged()
	return nil
}

func restoreAndFocus(hwnd uintptr) {
	if hwnd == 0 {
		return
	}
	if iconic, _, _ := procIsIconic.Call(hwnd); iconic != 0 {
		_, _, _ = procShowWindow.Call(hwnd, swRestore)
	} else {
		_, _, _ = procShowWindow.Call(hwnd, swShow)
	}
	_, _, _ = procSetForeground.Call(hwnd)
}

func ensureSessionCookiePersistence(profileDir string) {
	defDir := filepath.Join(profileDir, "EBWebView", "Default")
	if err := os.MkdirAll(defDir, 0o755); err != nil {
		return
	}
	prefPath := filepath.Join(defDir, "Preferences")
	prefs := make(map[string]any)
	if raw, err := os.ReadFile(prefPath); err == nil {
		_ = json.Unmarshal(raw, &prefs)
	}
	sess, _ := prefs["session"].(map[string]any)
	if sess == nil {
		sess = make(map[string]any)
	}
	sess["restore_on_startup"] = 1
	prefs["session"] = sess
	if out, err := json.Marshal(prefs); err == nil {
		_ = os.WriteFile(prefPath, out, 0o644)
	}
}
