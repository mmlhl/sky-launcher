// @summary 纯 Go COM (IShellLinkW/IPersistFile) 创建桌面快捷方式（.lnk）与桌面路径获取
package win

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	shortcutShell32                  = windows.NewLazySystemDLL("shell32.dll")
	shortcutOle32                    = windows.NewLazySystemDLL("ole32.dll")
	shortcutProcSHGetKnownFolderPath = shortcutShell32.NewProc("SHGetKnownFolderPath")
	shortcutProcCoInitializeEx       = shortcutOle32.NewProc("CoInitializeEx")
	shortcutProcCoUninitialize       = shortcutOle32.NewProc("CoUninitialize")
	shortcutProcCoCreateInstance     = shortcutOle32.NewProc("CoCreateInstance")
	shortcutProcCoTaskMemFree        = shortcutOle32.NewProc("CoTaskMemFree")
)

const (
	shortcutCoinitApartmentThreaded = 0x2
	shortcutClsctxInprocServer      = 0x1
	shortcutRpcEChangedMode         = 0x80010106
	shortcutMaxNameRunes            = 48
	shortcutStgmRead                = 0x0
	shortcutSlgpRawPath             = 0x4
)

var (
	shortcutClsidShellLink = windows.GUID{
		Data1: 0x00021401,
		Data2: 0x0000,
		Data3: 0x0000,
		Data4: [8]byte{0xC0, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x46},
	}
	shortcutIidIShellLinkW = windows.GUID{
		Data1: 0x000214F9,
		Data2: 0x0000,
		Data3: 0x0000,
		Data4: [8]byte{0xC0, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x46},
	}
	shortcutIidIPersistFile = windows.GUID{
		Data1: 0x0000010B,
		Data2: 0x0000,
		Data3: 0x0000,
		Data4: [8]byte{0xC0, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x46},
	}
	shortcutFolderIDDesktop = windows.GUID{
		Data1: 0xB4BFCC3A,
		Data2: 0xDB2C,
		Data3: 0x424C,
		Data4: [8]byte{0xB0, 0x29, 0x7F, 0xE9, 0x9A, 0x87, 0xC6, 0x41},
	}
)

type shortcutIUnknownVtbl struct {
	QueryInterface uintptr
	AddRef         uintptr
	Release        uintptr
}

type shortcutIShellLinkWVtbl struct {
	QueryInterface      uintptr
	AddRef              uintptr
	Release             uintptr
	GetPath             uintptr
	GetIDList           uintptr
	SetIDList           uintptr
	GetDescription      uintptr
	SetDescription      uintptr
	GetWorkingDirectory uintptr
	SetWorkingDirectory uintptr
	GetArguments        uintptr
	SetArguments        uintptr
	GetHotkey           uintptr
	SetHotkey           uintptr
	GetShowCmd          uintptr
	SetShowCmd          uintptr
	GetIconLocation     uintptr
	SetIconLocation     uintptr
	SetRelativePath     uintptr
	Resolve             uintptr
	SetPath             uintptr
}

type shortcutIPersistFileVtbl struct {
	QueryInterface uintptr
	AddRef         uintptr
	Release        uintptr
	GetClassID     uintptr
	IsDirty        uintptr
	Load           uintptr
	Save           uintptr
}

type shortcutComObj struct {
	vtbl uintptr
}

// ShortcutOptions 描述要创建的 Windows 快捷方式（.lnk）配置。
type ShortcutOptions struct {
	LinkPath    string
	TargetPath  string
	Arguments   string
	WorkingDir  string
	Description string
	IconPath    string
	IconIndex   int32
}

// DesktopDir 返回当前用户的桌面目录（优先通过 SHGetKnownFolderPath 获取重定向后的真实桌面路径）。
func DesktopDir() (string, error) {
	var ptr uintptr
	hr, _, _ := shortcutProcSHGetKnownFolderPath.Call(
		uintptr(unsafe.Pointer(&shortcutFolderIDDesktop)),
		0,
		0,
		uintptr(unsafe.Pointer(&ptr)),
	)
	if int32(hr) >= 0 && ptr != 0 {
		defer shortcutProcCoTaskMemFree.Call(ptr)
		dir := windows.UTF16PtrToString((*uint16)(unsafe.Pointer(ptr)))
		if strings.TrimSpace(dir) != "" {
			return dir, nil
		}
	}
	if home := strings.TrimSpace(os.Getenv("USERPROFILE")); home != "" {
		return filepath.Join(home, "Desktop"), nil
	}
	return "", fmt.Errorf("无法定位桌面目录 (hr=0x%08x)", uint32(hr))
}

// SanitizeShortcutName 清理快捷方式文件名中的非法字符与控制字符，裁剪首尾空白与 '.' 并限长 48 个 rune。
func SanitizeShortcutName(name string) string {
	var b strings.Builder
	for _, r := range strings.TrimSpace(name) {
		switch {
		case r < 0x20 || r == 0x7f:
			continue
		case strings.ContainsRune(`\/:*?"<>|`, r):
			b.WriteRune('_')
		default:
			b.WriteRune(r)
		}
	}
	cleaned := strings.Trim(strings.TrimSpace(b.String()), ".")
	if cleaned == "" {
		return "未命名"
	}
	runes := []rune(cleaned)
	if len(runes) > shortcutMaxNameRunes {
		cleaned = strings.Trim(strings.TrimSpace(string(runes[:shortcutMaxNameRunes])), ".")
	}
	if cleaned == "" {
		return "未命名"
	}
	return cleaned
}

func shortcutComRelease(obj *shortcutComObj) {
	if obj == nil {
		return
	}
	vt := (*shortcutIUnknownVtbl)(unsafe.Pointer(obj.vtbl))
	_, _, _ = syscall.SyscallN(vt.Release, uintptr(unsafe.Pointer(obj)))
}

func shortcutComQueryInterface(obj *shortcutComObj, iid *windows.GUID) (*shortcutComObj, int32) {
	var out *shortcutComObj
	vt := (*shortcutIUnknownVtbl)(unsafe.Pointer(obj.vtbl))
	hr, _, _ := syscall.SyscallN(
		vt.QueryInterface,
		uintptr(unsafe.Pointer(obj)),
		uintptr(unsafe.Pointer(iid)),
		uintptr(unsafe.Pointer(&out)),
	)
	return out, int32(hr)
}

func shortcutSetStringField(callAddr uintptr, obj *shortcutComObj, value, fieldName string) error {
	ptr, err := windows.UTF16PtrFromString(value)
	if err != nil {
		return err
	}
	if hr, _, _ := syscall.SyscallN(callAddr, uintptr(unsafe.Pointer(obj)), uintptr(unsafe.Pointer(ptr))); int32(hr) < 0 {
		return fmt.Errorf("%s 失败: 0x%08x", fieldName, uint32(hr))
	}
	return nil
}

// CreateShortcut 通过纯 Go COM (IShellLinkW + IPersistFile) 创建 .lnk 快捷方式，并校验结果文件存在且非空。
func CreateShortcut(opts ShortcutOptions) error {
	if strings.TrimSpace(opts.LinkPath) == "" {
		return fmt.Errorf("快捷方式路径不能为空")
	}
	if strings.TrimSpace(opts.TargetPath) == "" {
		return fmt.Errorf("快捷方式目标程序不能为空")
	}
	if err := os.MkdirAll(filepath.Dir(opts.LinkPath), 0o755); err != nil {
		return fmt.Errorf("创建快捷方式目录失败: %w", err)
	}

	errCh := make(chan error, 1)
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()

		hr, _, _ := shortcutProcCoInitializeEx.Call(0, shortcutCoinitApartmentThreaded)
		needUninit := int32(hr) == 0 || int32(hr) == 1
		if int32(hr) < 0 && uint32(hr) != shortcutRpcEChangedMode {
			errCh <- fmt.Errorf("CoInitializeEx 失败: 0x%08x", uint32(hr))
			return
		}
		if needUninit {
			defer shortcutProcCoUninitialize.Call()
		}

		var linkObj *shortcutComObj
		hr, _, _ = shortcutProcCoCreateInstance.Call(
			uintptr(unsafe.Pointer(&shortcutClsidShellLink)),
			0,
			shortcutClsctxInprocServer,
			uintptr(unsafe.Pointer(&shortcutIidIShellLinkW)),
			uintptr(unsafe.Pointer(&linkObj)),
		)
		if int32(hr) < 0 || linkObj == nil {
			errCh <- fmt.Errorf("CoCreateInstance(ShellLink) 失败: 0x%08x", uint32(hr))
			return
		}
		defer shortcutComRelease(linkObj)

		vt := (*shortcutIShellLinkWVtbl)(unsafe.Pointer(linkObj.vtbl))
		if err := shortcutSetStringField(vt.SetPath, linkObj, opts.TargetPath, "SetPath"); err != nil {
			errCh <- err
			return
		}
		if opts.Arguments != "" {
			if err := shortcutSetStringField(vt.SetArguments, linkObj, opts.Arguments, "SetArguments"); err != nil {
				errCh <- err
				return
			}
		}
		if opts.WorkingDir != "" {
			if err := shortcutSetStringField(vt.SetWorkingDirectory, linkObj, opts.WorkingDir, "SetWorkingDirectory"); err != nil {
				errCh <- err
				return
			}
		}
		if opts.Description != "" {
			if err := shortcutSetStringField(vt.SetDescription, linkObj, opts.Description, "SetDescription"); err != nil {
				errCh <- err
				return
			}
		}

		iconPath := opts.IconPath
		if iconPath == "" {
			iconPath = opts.TargetPath
		}
		iconPtr, err := windows.UTF16PtrFromString(iconPath)
		if err != nil {
			errCh <- err
			return
		}
		if hr, _, _ := syscall.SyscallN(vt.SetIconLocation, uintptr(unsafe.Pointer(linkObj)), uintptr(unsafe.Pointer(iconPtr)), uintptr(opts.IconIndex)); int32(hr) < 0 {
			errCh <- fmt.Errorf("SetIconLocation 失败: 0x%08x", uint32(hr))
			return
		}

		pfObj, hrPF := shortcutComQueryInterface(linkObj, &shortcutIidIPersistFile)
		if hrPF < 0 || pfObj == nil {
			errCh <- fmt.Errorf("QueryInterface(IPersistFile) 失败: 0x%08x", uint32(hrPF))
			return
		}
		defer shortcutComRelease(pfObj)

		pfVt := (*shortcutIPersistFileVtbl)(unsafe.Pointer(pfObj.vtbl))
		linkPtr, err := windows.UTF16PtrFromString(opts.LinkPath)
		if err != nil {
			errCh <- err
			return
		}
		if hrSave, _, _ := syscall.SyscallN(pfVt.Save, uintptr(unsafe.Pointer(pfObj)), uintptr(unsafe.Pointer(linkPtr)), 1); int32(hrSave) < 0 {
			errCh <- fmt.Errorf("保存快捷方式失败: 0x%08x", uint32(hrSave))
			return
		}

		errCh <- nil
	}()

	if err := <-errCh; err != nil {
		return err
	}

	info, err := os.Stat(opts.LinkPath)
	if err != nil {
		return fmt.Errorf("校验快捷方式文件失败: %w", err)
	}
	if info.IsDir() || info.Size() == 0 {
		return fmt.Errorf("快捷方式文件无效或为空: %s", opts.LinkPath)
	}
	return nil
}

func shortcutQueryPath(vt *shortcutIShellLinkWVtbl, linkObj *shortcutComObj, flags uintptr) (string, int32) {
	buf := make([]uint16, 1024)
	hr, _, _ := syscall.SyscallN(
		vt.GetPath,
		uintptr(unsafe.Pointer(linkObj)),
		uintptr(unsafe.Pointer(&buf[0])),
		uintptr(len(buf)),
		0,
		flags,
	)
	if int32(hr) < 0 {
		return "", int32(hr)
	}
	return strings.TrimSpace(windows.UTF16ToString(buf)), int32(hr)
}

// ReadShortcutTarget 通过纯 Go COM (IPersistFile::Load + IShellLinkW::GetPath) 读取 .lnk 快捷方式的目标路径。
func ReadShortcutTarget(linkPath string) (string, error) {
	if strings.TrimSpace(linkPath) == "" {
		return "", fmt.Errorf("快捷方式路径不能为空")
	}

	type readResult struct {
		target string
		err    error
	}
	resCh := make(chan readResult, 1)
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()

		hr, _, _ := shortcutProcCoInitializeEx.Call(0, shortcutCoinitApartmentThreaded)
		needUninit := int32(hr) == 0 || int32(hr) == 1
		if int32(hr) < 0 && uint32(hr) != shortcutRpcEChangedMode {
			resCh <- readResult{err: fmt.Errorf("CoInitializeEx 失败: 0x%08x", uint32(hr))}
			return
		}
		if needUninit {
			defer shortcutProcCoUninitialize.Call()
		}

		var linkObj *shortcutComObj
		hr, _, _ = shortcutProcCoCreateInstance.Call(
			uintptr(unsafe.Pointer(&shortcutClsidShellLink)),
			0,
			shortcutClsctxInprocServer,
			uintptr(unsafe.Pointer(&shortcutIidIShellLinkW)),
			uintptr(unsafe.Pointer(&linkObj)),
		)
		if int32(hr) < 0 || linkObj == nil {
			resCh <- readResult{err: fmt.Errorf("CoCreateInstance(ShellLink) 失败: 0x%08x", uint32(hr))}
			return
		}
		defer shortcutComRelease(linkObj)

		pfObj, hrPF := shortcutComQueryInterface(linkObj, &shortcutIidIPersistFile)
		if hrPF < 0 || pfObj == nil {
			resCh <- readResult{err: fmt.Errorf("QueryInterface(IPersistFile) 失败: 0x%08x", uint32(hrPF))}
			return
		}
		defer shortcutComRelease(pfObj)

		pfVt := (*shortcutIPersistFileVtbl)(unsafe.Pointer(pfObj.vtbl))
		linkPtr, err := windows.UTF16PtrFromString(linkPath)
		if err != nil {
			resCh <- readResult{err: err}
			return
		}
		if hrLoad, _, _ := syscall.SyscallN(
			pfVt.Load,
			uintptr(unsafe.Pointer(pfObj)),
			uintptr(unsafe.Pointer(linkPtr)),
			shortcutStgmRead,
		); int32(hrLoad) < 0 {
			resCh <- readResult{err: fmt.Errorf("加载快捷方式失败: 0x%08x", uint32(hrLoad))}
			return
		}

		vt := (*shortcutIShellLinkWVtbl)(unsafe.Pointer(linkObj.vtbl))
		target, hrGet := shortcutQueryPath(vt, linkObj, shortcutSlgpRawPath)
		if hrGet < 0 || target == "" {
			target, hrGet = shortcutQueryPath(vt, linkObj, 0)
			if hrGet < 0 {
				resCh <- readResult{err: fmt.Errorf("读取快捷方式目标失败: 0x%08x", uint32(hrGet))}
				return
			}
		}

		resCh <- readResult{target: target}
	}()

	res := <-resCh
	return res.target, res.err
}
