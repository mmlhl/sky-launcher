// @summary 原生 Windows TaskDialog（ComCtl32 v6 Command Links + 复选框）与 MessageBoxW 降级封装
package win

import (
	"encoding/binary"
	"fmt"
	"os"
	"runtime"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// TaskDialog 图标常量（对应 Win32 CommCtrl.h 的 MAKEINTRESOURCEW 负值资源 ID）。
const (
	TaskIconWarning     uintptr = 0xFFFF // MAKEINTRESOURCEW(-1) TD_WARNING_ICON
	TaskIconError       uintptr = 0xFFFE // MAKEINTRESOURCEW(-2) TD_ERROR_ICON
	TaskIconInformation uintptr = 0xFFFD // MAKEINTRESOURCEW(-3) TD_INFORMATION_ICON
	TaskIconShield      uintptr = 0xFFFC // MAKEINTRESOURCEW(-4) TD_SHIELD_ICON
)

// TaskDialogButton 描述 TaskDialog 上的自定义按钮或 Command Link。
type TaskDialogButton struct {
	ID   int32
	Text string // 支持 "主标题\n副说明"（在 UseCmdLinks=true 时呈现为 Command Link）
}

// TaskDialogOptions 描述原生 TaskDialog 的显示配置。
type TaskDialogOptions struct {
	Title               string
	MainIcon            uintptr
	Instruction         string
	Content             string
	Footer              string
	VerificationText    string
	VerificationChecked bool
	Buttons             []TaskDialogButton
	DefaultID           int32
	UseCmdLinks         bool
	AllowCancel         bool
}

const (
	taskDlgConfigSize         = 160 // amd64 pshpack1.h 1 字节对齐 TASKDIALOGCONFIG 大小
	taskDlgButtonSize         = 12  // amd64 pshpack1.h 1 字节对齐 TASKDIALOG_BUTTON 大小
	taskDlgAllowCancel        = 0x0008
	taskDlgUseCmdLinks        = 0x0010
	taskDlgVerifyChecked      = 0x0100
	taskDlgCommonOK           = 0x0001
	taskDlgIccStandardClasses = 0x00004000
	taskDlgInvalidHandleValue = ^uintptr(0)
	taskDlgMbYesNoCancel      = 0x00000003
	taskDlgMbIconQuestion     = 0x00000020
	taskDlgIDYes              = 6
	taskDlgIDNo               = 7
	taskDlgIDCancel           = 2
)

const taskDlgComctlV6Manifest = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<assembly xmlns="urn:schemas-microsoft-com:asm.v1" manifestVersion="1.0">
  <dependency>
    <dependentAssembly>
      <assemblyIdentity type="win32" name="Microsoft.Windows.Common-Controls" version="6.0.0.0" processorArchitecture="*" publicKeyToken="6595b64144ccf1df" language="*"/>
    </dependentAssembly>
  </dependency>
</assembly>
`

var (
	taskDlgKernel32      = windows.NewLazySystemDLL("kernel32.dll")
	taskDlgCreateActCtxW = taskDlgKernel32.NewProc("CreateActCtxW")
	taskDlgActivateCtx   = taskDlgKernel32.NewProc("ActivateActCtx")
	taskDlgDeactivateCtx = taskDlgKernel32.NewProc("DeactivateActCtx")
	taskDlgReleaseCtx    = taskDlgKernel32.NewProc("ReleaseActCtx")
	taskDlgLoadLibraryW  = taskDlgKernel32.NewProc("LoadLibraryW")
	taskDlgFreeLibrary   = taskDlgKernel32.NewProc("FreeLibrary")
	taskDlgGetProcAddr   = taskDlgKernel32.NewProc("GetProcAddress")
)

type taskDlgActCtxW struct {
	cbSize                 uint32
	dwFlags                uint32
	lpSource               *uint16
	wProcessorArchitecture uint16
	wLangID                uint16
	lpAssemblyDirectory    *uint16
	lpResourceName         *uint16
	lpApplicationName      *uint16
	hModule                uintptr
}

type taskDlgInitCommonControlsEx struct {
	dwSize uint32
	dwICC  uint32
}

type taskDlgPayload struct {
	config    [taskDlgConfigSize]byte
	buttons   []byte
	keepAlive [][]uint16
}

// ShowTaskDialog 显示 Windows 原生 TaskDialog，不可用时自动降级为 MessageBoxW。
func ShowTaskDialog(opts TaskDialogOptions) (int32, error) {
	btnID, _, err := ShowTaskDialogWithCheck(opts)
	return btnID, err
}

// ShowTaskDialogWithCheck 显示 Windows 原生 TaskDialog 并返回底部可选复选框的勾选状态。
func ShowTaskDialogWithCheck(opts TaskDialogOptions) (buttonID int32, checked bool, err error) {
	btnID, checked, err := showTaskDialogNative(opts)
	if err == nil {
		return btnID, checked, nil
	}
	btnID, fbErr := showTaskDialogFallback(opts)
	return btnID, false, fbErr
}

func showTaskDialogNative(opts TaskDialogOptions) (int32, bool, error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	cleanupCtx, actErr := activateTaskDlgComCtlV6()
	if cleanupCtx != nil {
		defer cleanupCtx()
	}

	libName, err := windows.UTF16PtrFromString("comctl32.dll")
	if err != nil {
		return 0, false, err
	}
	mod, _, loadErr := taskDlgLoadLibraryW.Call(uintptr(unsafe.Pointer(libName)))
	if mod == 0 {
		if actErr != nil {
			return 0, false, fmt.Errorf("激活 ComCtl32 v6 失败(%v) 且加载 comctl32.dll 失败: %v", actErr, loadErr)
		}
		return 0, false, fmt.Errorf("加载 comctl32.dll 失败: %v", loadErr)
	}
	defer taskDlgFreeLibrary.Call(mod)

	if initAddr := taskDlgProcAddress(mod, "InitCommonControlsEx"); initAddr != 0 {
		icc := taskDlgInitCommonControlsEx{
			dwSize: uint32(unsafe.Sizeof(taskDlgInitCommonControlsEx{})),
			dwICC:  taskDlgIccStandardClasses,
		}
		_, _, _ = syscall.SyscallN(initAddr, uintptr(unsafe.Pointer(&icc)))
	}

	procAddr := taskDlgProcAddress(mod, "TaskDialogIndirect")
	if procAddr == 0 {
		if actErr != nil {
			return 0, false, fmt.Errorf("未找到 TaskDialogIndirect（激活 v6 上下文失败: %v）", actErr)
		}
		return 0, false, fmt.Errorf("comctl32.dll 未导出 TaskDialogIndirect")
	}

	payload := buildTaskDialogPayload(opts)
	var nButton int32
	var verifyChecked int32
	hr, _, _ := syscall.SyscallN(
		procAddr,
		uintptr(unsafe.Pointer(&payload.config[0])),
		uintptr(unsafe.Pointer(&nButton)),
		0,
		uintptr(unsafe.Pointer(&verifyChecked)),
	)
	runtime.KeepAlive(payload)

	if hr != 0 {
		return 0, false, fmt.Errorf("TaskDialogIndirect 返回 HRESULT=0x%08X", uint32(hr))
	}
	if nButton == taskDlgIDCancel && !taskDlgHasButtonID(opts.Buttons, taskDlgIDCancel) {
		return 0, verifyChecked != 0, nil
	}
	return nButton, verifyChecked != 0, nil
}

func activateTaskDlgComCtlV6() (func(), error) {
	tmpFile, err := os.CreateTemp("", "sky-launcher-comctl-*.manifest")
	if err != nil {
		return nil, err
	}
	tmpPath := tmpFile.Name()
	defer os.Remove(tmpPath)

	if _, err := tmpFile.WriteString(taskDlgComctlV6Manifest); err != nil {
		_ = tmpFile.Close()
		return nil, err
	}
	if err := tmpFile.Close(); err != nil {
		return nil, err
	}

	pathPtr, err := windows.UTF16PtrFromString(tmpPath)
	if err != nil {
		return nil, err
	}
	ctx := taskDlgActCtxW{
		cbSize:   uint32(unsafe.Sizeof(taskDlgActCtxW{})),
		lpSource: pathPtr,
	}
	hActCtx, _, callErr := taskDlgCreateActCtxW.Call(uintptr(unsafe.Pointer(&ctx)))
	runtime.KeepAlive(pathPtr)
	if hActCtx == 0 || hActCtx == taskDlgInvalidHandleValue {
		return nil, fmt.Errorf("CreateActCtxW 失败: %v", callErr)
	}

	var cookie uintptr
	ok, _, callErr := taskDlgActivateCtx.Call(hActCtx, uintptr(unsafe.Pointer(&cookie)))
	if ok == 0 {
		_, _, _ = taskDlgReleaseCtx.Call(hActCtx)
		return nil, fmt.Errorf("ActivateActCtx 失败: %v", callErr)
	}

	return func() {
		_, _, _ = taskDlgDeactivateCtx.Call(0, cookie)
		_, _, _ = taskDlgReleaseCtx.Call(hActCtx)
	}, nil
}

func taskDlgProcAddress(mod uintptr, name string) uintptr {
	cName := make([]byte, len(name)+1)
	copy(cName, name)
	addr, _, _ := taskDlgGetProcAddr.Call(mod, uintptr(unsafe.Pointer(&cName[0])))
	runtime.KeepAlive(cName)
	return addr
}

func buildTaskDialogPayload(opts TaskDialogOptions) *taskDlgPayload {
	p := &taskDlgPayload{}
	titlePtr := taskDlgOptionalUTF16(opts.Title, &p.keepAlive)
	instructionPtr := taskDlgOptionalUTF16(opts.Instruction, &p.keepAlive)
	contentPtr := taskDlgOptionalUTF16(opts.Content, &p.keepAlive)
	verifyPtr := taskDlgOptionalUTF16(opts.VerificationText, &p.keepAlive)
	footerPtr := taskDlgOptionalUTF16(opts.Footer, &p.keepAlive)

	var buttonsPtr uintptr
	if len(opts.Buttons) > 0 {
		p.buttons = make([]byte, len(opts.Buttons)*taskDlgButtonSize)
		for i, btn := range opts.Buttons {
			off := i * taskDlgButtonSize
			textPtr := taskDlgRequiredUTF16(btn.Text, &p.keepAlive)
			binary.LittleEndian.PutUint32(p.buttons[off:off+4], uint32(btn.ID))
			binary.LittleEndian.PutUint64(p.buttons[off+4:off+12], uint64(textPtr))
		}
		buttonsPtr = uintptr(unsafe.Pointer(&p.buttons[0]))
	}

	var flags uint32
	if opts.AllowCancel {
		flags |= taskDlgAllowCancel
	}
	if opts.UseCmdLinks && len(opts.Buttons) > 0 {
		flags |= taskDlgUseCmdLinks
	}
	if opts.VerificationChecked {
		flags |= taskDlgVerifyChecked
	}

	var commonButtons uint32
	if len(opts.Buttons) == 0 {
		commonButtons = taskDlgCommonOK
	}

	cfg := &p.config
	binary.LittleEndian.PutUint32(cfg[0:4], taskDlgConfigSize)
	binary.LittleEndian.PutUint32(cfg[20:24], flags)
	binary.LittleEndian.PutUint32(cfg[24:28], commonButtons)
	binary.LittleEndian.PutUint64(cfg[28:36], uint64(titlePtr))
	binary.LittleEndian.PutUint64(cfg[36:44], uint64(opts.MainIcon))
	binary.LittleEndian.PutUint64(cfg[44:52], uint64(instructionPtr))
	binary.LittleEndian.PutUint64(cfg[52:60], uint64(contentPtr))
	binary.LittleEndian.PutUint32(cfg[60:64], uint32(len(opts.Buttons)))
	binary.LittleEndian.PutUint64(cfg[64:72], uint64(buttonsPtr))
	binary.LittleEndian.PutUint32(cfg[72:76], uint32(opts.DefaultID))
	binary.LittleEndian.PutUint64(cfg[92:100], uint64(verifyPtr))
	binary.LittleEndian.PutUint64(cfg[132:140], uint64(footerPtr))
	return p
}

func taskDlgOptionalUTF16(s string, keep *[][]uint16) uintptr {
	if s == "" {
		return 0
	}
	return taskDlgRequiredUTF16(s, keep)
}

func taskDlgRequiredUTF16(s string, keep *[][]uint16) uintptr {
	clean := strings.ReplaceAll(s, "\x00", "")
	u16, err := windows.UTF16FromString(clean)
	if err != nil || len(u16) == 0 {
		u16 = []uint16{0}
	}
	*keep = append(*keep, u16)
	return uintptr(unsafe.Pointer(&u16[0]))
}

func taskDlgHasButtonID(buttons []TaskDialogButton, id int32) bool {
	for _, b := range buttons {
		if b.ID == id {
			return true
		}
	}
	return false
}

func showTaskDialogFallback(opts TaskDialogOptions) (int32, error) {
	title := opts.Title
	if title == "" {
		title = "Sky Launcher"
	}
	var parts []string
	if opts.Instruction != "" {
		parts = append(parts, opts.Instruction)
	}
	if opts.Content != "" {
		parts = append(parts, opts.Content)
	}
	if len(opts.Buttons) >= 2 {
		parts = append(parts, fmt.Sprintf("\n[Yes] %s\n[No] %s",
			strings.Split(opts.Buttons[0].Text, "\n")[0],
			strings.Split(opts.Buttons[1].Text, "\n")[0]))
	}
	text := strings.Join(parts, "\n\n")
	tPtr, _ := windows.UTF16PtrFromString(title)
	mPtr, _ := windows.UTF16PtrFromString(text)
	flags := uintptr(taskDlgMbIconQuestion)
	if len(opts.Buttons) >= 2 {
		flags |= taskDlgMbYesNoCancel
	}
	ret, _, _ := procMessageBoxW.Call(0, uintptr(unsafe.Pointer(mPtr)), uintptr(unsafe.Pointer(tPtr)), flags)
	switch ret {
	case taskDlgIDYes:
		if len(opts.Buttons) >= 1 {
			return opts.Buttons[0].ID, nil
		}
		return 1, nil
	case taskDlgIDNo:
		if len(opts.Buttons) >= 2 {
			return opts.Buttons[1].ID, nil
		}
		return 2, nil
	default:
		return 0, nil
	}
}
