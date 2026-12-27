// @summary 原生文件夹选择对话框、资源管理器打开与同盘符校验
package win

import (
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	shell32             = windows.NewLazySystemDLL("shell32.dll")
	ole32               = windows.NewLazySystemDLL("ole32.dll")
	procSHBrowseFolder  = shell32.NewProc("SHBrowseForFolderW")
	procSHGetPathFromID = shell32.NewProc("SHGetPathFromIDListW")
	procCoInitializeEx  = ole32.NewProc("CoInitializeEx")
	procCoTaskMemFree   = ole32.NewProc("CoTaskMemFree")
)

type browseInfo struct {
	hwndOwner      uintptr
	pidlRoot       uintptr
	pszDisplayName *uint16
	lpszTitle      *uint16
	ulFlags        uint32
	lpfn           uintptr
	lParam         uintptr
	iImage         int32
}

const (
	bifReturnOnlyFSDirs = 0x00000001
	bifNewDialogStyle   = 0x00000040
)

// PickFolder 弹出原生系统“选择文件夹”对话框；取消返回空串。
func PickFolder(title string) (string, error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	_, _, _ = procCoInitializeEx.Call(0, 2) // COINIT_APARTMENTTHREADED

	disp := make([]uint16, 260)
	titlePtr, _ := syscall.UTF16PtrFromString(title)
	bi := browseInfo{
		pszDisplayName: &disp[0],
		lpszTitle:      titlePtr,
		ulFlags:        bifReturnOnlyFSDirs | bifNewDialogStyle,
	}
	pidl, _, _ := procSHBrowseFolder.Call(uintptr(unsafe.Pointer(&bi)))
	if pidl == 0 {
		return "", nil
	}
	defer procCoTaskMemFree.Call(pidl)

	buf := make([]uint16, 1024)
	ok, _, _ := procSHGetPathFromID.Call(pidl, uintptr(unsafe.Pointer(&buf[0])))
	if ok == 0 {
		return "", nil
	}
	return syscall.UTF16ToString(buf), nil
}

// OpenFolder 使用资源管理器打开指定目录。
func OpenFolder(dir string) error {
	if strings.TrimSpace(dir) == "" {
		return nil
	}
	cmd := exec.Command("explorer.exe", filepath.Clean(dir))
	return cmd.Start()
}

// SelectFileInExplorer 打开资源管理器并定位选中指定文件。
func SelectFileInExplorer(filePath string) error {
	if strings.TrimSpace(filePath) == "" {
		return nil
	}
	cleaned := filepath.Clean(filePath)
	cmd := exec.Command("explorer.exe")
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CmdLine: `explorer.exe /select,"` + cleaned + `"`,
	}
	return cmd.Start()
}

// SameDrive 判断两个路径是否位于同一卷/盘符（任一为空时返回 true）。
func SameDrive(a, b string) bool {
	a = strings.TrimSpace(a)
	b = strings.TrimSpace(b)
	if a == "" || b == "" {
		return true
	}
	va := strings.ToUpper(filepath.VolumeName(filepath.Clean(a)))
	vb := strings.ToUpper(filepath.VolumeName(filepath.Clean(b)))
	if va == "" || vb == "" {
		return true
	}
	return va == vb
}

// OpenExternalURL 使用系统默认浏览器安全打开 HTTPS 外部链接。
func OpenExternalURL(rawURL string) error {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" {
		return nil
	}
	cmd := exec.Command("rundll32.exe", "url.dll,FileProtocolHandler", rawURL)
	return cmd.Start()
}

// LaunchDetached 脱离当前控制台与进程组独立启动指定可执行文件（用于更新自替换重启）。
func LaunchDetached(exePath string, args ...string) error {
	exePath = filepath.Clean(strings.TrimSpace(exePath))
	cmd := exec.Command(exePath, args...)
	cmd.Dir = filepath.Dir(exePath)
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CreationFlags: syscall.CREATE_NEW_PROCESS_GROUP | 0x00000008, // DETACHED_PROCESS
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	if cmd.Process != nil {
		_ = cmd.Process.Release()
	}
	return nil
}
