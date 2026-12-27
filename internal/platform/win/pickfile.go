// @summary 原生 Windows 文件保存与打开对话框封装（comdlg32，支持 .zip 备份过滤）
package win

import (
	"fmt"
	"runtime"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	pickFileComdlg32                 = windows.NewLazySystemDLL("comdlg32.dll")
	pickFileOle32                    = windows.NewLazySystemDLL("ole32.dll")
	pickFileProcGetOpenFileNameW     = pickFileComdlg32.NewProc("GetOpenFileNameW")
	pickFileProcGetSaveFileNameW     = pickFileComdlg32.NewProc("GetSaveFileNameW")
	pickFileProcCommDlgExtendedError = pickFileComdlg32.NewProc("CommDlgExtendedError")
	pickFileProcCoInitializeEx       = pickFileOle32.NewProc("CoInitializeEx")
	pickFileProcCoUninitialize       = pickFileOle32.NewProc("CoUninitialize")
)

const (
	pickFileOfnExplorer        = 0x00080000
	pickFileOfnFileMustExist   = 0x00001000
	pickFileOfnPathMustExist   = 0x00000800
	pickFileOfnNoChangeDir     = 0x00000008
	pickFileOfnOverwritePrompt = 0x00000002

	pickFileCoinitApartmentThreaded = 0x2
	pickFileBufSize                 = 4096
)

type pickFileOpenFileName struct {
	lStructSize       uint32
	hwndOwner         uintptr
	hInstance         uintptr
	lpstrFilter       *uint16
	lpstrCustomFilter *uint16
	nMaxCustFilter    uint32
	nFilterIndex      uint32
	lpstrFile         *uint16
	nMaxFile          uint32
	lpstrFileTitle    *uint16
	nMaxFileTitle     uint32
	lpstrInitialDir   *uint16
	lpstrTitle        *uint16
	flags             uint32
	nFileOffset       uint16
	nFileExtension    uint16
	lpstrDefExt       *uint16
	lCustData         uintptr
	lpfnHook          uintptr
	lpTemplateName    *uint16
	pvReserved        uintptr
	dwReserved        uint32
	flagsEx           uint32
}

// pickFileUtf16z 将多个字符串拼接为以 \0 分隔、以双 \0 结尾的 Win32 过滤器 UTF-16 切片。
func pickFileUtf16z(parts ...string) []uint16 {
	var out []uint16
	for _, p := range parts {
		u, _ := syscall.UTF16FromString(p)
		out = append(out, u[:len(u)-1]...)
		out = append(out, 0)
	}
	out = append(out, 0)
	return out
}

func pickFileShowDialog(isSave bool, title, defaultName, defExt string, flags uint32) (string, bool, error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	// Explorer 风格通用文件对话框依赖 Shell COM，在固定 OS 线程上初始化 STA。
	hr, _, _ := pickFileProcCoInitializeEx.Call(0, pickFileCoinitApartmentThreaded)
	if int32(hr) == 0 || int32(hr) == 1 {
		defer pickFileProcCoUninitialize.Call()
	}

	buf := make([]uint16, pickFileBufSize)
	if defaultName != "" {
		defU16, err := syscall.UTF16FromString(defaultName)
		if err != nil {
			return "", false, fmt.Errorf("编码默认文件名失败: %w", err)
		}
		if len(defU16) >= len(buf) {
			return "", false, fmt.Errorf("默认文件名过长")
		}
		copy(buf, defU16)
	}

	filter := pickFileUtf16z("ZIP 备份文件 (*.zip)", "*.zip", "所有文件 (*.*)", "*.*")

	var titlePtr *uint16
	if title != "" {
		var err error
		titlePtr, err = syscall.UTF16PtrFromString(title)
		if err != nil {
			return "", false, fmt.Errorf("编码对话框标题失败: %w", err)
		}
	}

	var defExtPtr *uint16
	if defExt != "" {
		var err error
		defExtPtr, err = syscall.UTF16PtrFromString(defExt)
		if err != nil {
			return "", false, fmt.Errorf("编码默认扩展名失败: %w", err)
		}
	}

	ofn := pickFileOpenFileName{
		lpstrFilter:  &filter[0],
		nFilterIndex: 1,
		lpstrFile:    &buf[0],
		nMaxFile:     uint32(len(buf)),
		lpstrTitle:   titlePtr,
		lpstrDefExt:  defExtPtr,
		flags:        flags,
	}
	ofn.lStructSize = uint32(unsafe.Sizeof(ofn))

	proc := pickFileProcGetOpenFileNameW
	action := "打开文件对话框"
	if isSave {
		proc = pickFileProcGetSaveFileNameW
		action = "保存文件对话框"
	}

	r, _, _ := proc.Call(uintptr(unsafe.Pointer(&ofn)))
	if r == 0 {
		extErr, _, _ := pickFileProcCommDlgExtendedError.Call()
		if extErr == 0 {
			return "", true, nil
		}
		return "", false, fmt.Errorf("%s失败 (0x%x)", action, extErr)
	}

	selected := strings.TrimSpace(syscall.UTF16ToString(buf))
	if selected == "" {
		return "", true, nil
	}
	return selected, false, nil
}

// PickSaveZipFile 弹出保存 .zip 备份文件对话框；用户取消时 cancelled 返回 true。
func PickSaveZipFile(title, defaultName string) (path string, cancelled bool, err error) {
	flags := uint32(pickFileOfnExplorer | pickFileOfnOverwritePrompt | pickFileOfnPathMustExist | pickFileOfnNoChangeDir)
	return pickFileShowDialog(true, title, defaultName, "zip", flags)
}

// PickOpenZipFile 弹出打开 .zip 备份文件对话框；用户取消时 cancelled 返回 true。
func PickOpenZipFile(title string) (path string, cancelled bool, err error) {
	flags := uint32(pickFileOfnExplorer | pickFileOfnFileMustExist | pickFileOfnPathMustExist | pickFileOfnNoChangeDir)
	return pickFileShowDialog(false, title, "", "", flags)
}
