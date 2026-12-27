// @summary Win32 进程内存读写、模块枚举与优雅/强制停止封装
package win

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	memCommit  = 0x1000
	memReserve = 0x2000
	memRelease = 0x8000
	pageRW     = 0x04
	pageRX     = 0x20
)

var (
	kernel32                  = windows.NewLazySystemDLL("kernel32.dll")
	procVirtualAllocEx        = kernel32.NewProc("VirtualAllocEx")
	procVirtualFreeEx         = kernel32.NewProc("VirtualFreeEx")
	procVirtualProtectEx      = kernel32.NewProc("VirtualProtectEx")
	procFlushInstructionCache = kernel32.NewProc("FlushInstructionCache")
)

// Handle 为 Win32 句柄类型别名，避免上层包直接依赖 x/sys/windows。
type Handle = windows.Handle

// OpenProcessRW 以内存读写与查询权限打开目标进程。
func OpenProcessRW(pid uint32) (windows.Handle, error) {
	access := uint32(windows.PROCESS_VM_OPERATION | windows.PROCESS_VM_READ | windows.PROCESS_VM_WRITE | windows.PROCESS_QUERY_INFORMATION | windows.SYNCHRONIZE)
	return windows.OpenProcess(access, false, pid)
}

// CloseHandle 关闭 Win32 句柄。
func CloseHandle(h windows.Handle) {
	if h != 0 {
		_ = windows.CloseHandle(h)
	}
}

// ReadMemory 读取目标进程指定地址的内存。
func ReadMemory(h windows.Handle, addr uintptr, size int) ([]byte, error) {
	buf := make([]byte, size)
	var read uintptr
	if err := windows.ReadProcessMemory(h, addr, &buf[0], uintptr(size), &read); err != nil {
		return nil, err
	}
	return buf[:read], nil
}

// WriteMemory 向目标进程指定地址写入字节。
func WriteMemory(h windows.Handle, addr uintptr, data []byte) error {
	if len(data) == 0 {
		return nil
	}
	var written uintptr
	return windows.WriteProcessMemory(h, addr, &data[0], uintptr(len(data)), &written)
}

// VirtualAllocRW 在目标进程分配可读写数据页（避免直接申请 RWX）。
func VirtualAllocRW(h windows.Handle, size uintptr) (uintptr, error) {
	r, _, err := procVirtualAllocEx.Call(uintptr(h), 0, size, memCommit|memReserve, pageRW)
	if r == 0 {
		return 0, err
	}
	return r, nil
}

// VirtualFree 释放由 VirtualAllocEx 分配的远程内存区域。
func VirtualFree(h windows.Handle, addr uintptr) error {
	if addr == 0 {
		return nil
	}
	r, _, err := procVirtualFreeEx.Call(uintptr(h), addr, 0, memRelease)
	if r == 0 {
		return err
	}
	return nil
}

// VirtualProtectRX 将代码页降权为只读可执行（W^X 隔离）。
func VirtualProtectRX(h windows.Handle, addr, size uintptr) (uint32, error) {
	return VirtualProtect(h, addr, size, pageRX)
}

// VirtualProtect 更改目标进程内存页保护属性。
func VirtualProtect(h windows.Handle, addr, size uintptr, prot uint32) (uint32, error) {
	var old uint32
	r, _, err := procVirtualProtectEx.Call(uintptr(h), addr, size, uintptr(prot), uintptr(unsafe.Pointer(&old)))
	if r == 0 {
		return 0, err
	}
	return old, nil
}

// VirtualProtectRW 将指定内存页临时改为可读写，返回旧保护属性。
func VirtualProtectRW(h windows.Handle, addr, size uintptr) (uint32, error) {
	return VirtualProtect(h, addr, size, pageRW)
}

// FlushInstructionCache 刷新目标进程指令缓存。
func FlushInstructionCache(h windows.Handle, addr, size uintptr) {
	_, _, _ = procFlushInstructionCache.Call(uintptr(h), addr, size)
}

// ListModuleBases 枚举目标进程已加载模块名（小写）及基址。
func ListModuleBases(pid uint32) (map[string]uintptr, error) {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPMODULE|windows.TH32CS_SNAPMODULE32, pid)
	if err != nil {
		return nil, err
	}
	defer windows.CloseHandle(snap)

	var me windows.ModuleEntry32
	me.Size = uint32(unsafe.Sizeof(me))
	if err := windows.Module32First(snap, &me); err != nil {
		return nil, err
	}
	out := make(map[string]uintptr)
	for {
		name := strings.ToLower(windows.UTF16ToString(me.Module[:]))
		out[name] = uintptr(unsafe.Pointer(me.ModBaseAddr))
		if err := windows.Module32Next(snap, &me); err != nil {
			if errors.Is(err, windows.ERROR_NO_MORE_FILES) {
				break
			}
			return nil, err
		}
	}
	return out, nil
}

// IsProcessAlive 判断进程是否仍在运行。
func IsProcessAlive(pid uint32) bool {
	if pid == 0 {
		return false
	}
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.SYNCHRONIZE, false, pid)
	if err != nil {
		return false
	}
	defer windows.CloseHandle(h)
	var code uint32
	if err := windows.GetExitCodeProcess(h, &code); err != nil {
		return false
	}
	const stillActive = 259
	return code == stillActive
}

// StopProcess 快速终止目标进程及其全部子进程树（不阻塞等待无效的 WM_CLOSE 超时）。
func StopProcess(pid uint32) error {
	if pid == 0 || !IsProcessAlive(pid) {
		return nil
	}
	// 枚举子进程树并由叶向根快速 TerminateProcess，避免残留子进程且 100ms 内完成。
	children := make(map[uint32][]uint32)
	if snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0); err == nil {
		defer windows.CloseHandle(snap)
		var pe windows.ProcessEntry32
		pe.Size = uint32(unsafe.Sizeof(pe))
		if windows.Process32First(snap, &pe) == nil {
			for {
				if pe.ProcessID != 0 && pe.ParentProcessID != 0 && pe.ProcessID != pe.ParentProcessID {
					children[pe.ParentProcessID] = append(children[pe.ParentProcessID], pe.ProcessID)
				}
				if windows.Process32Next(snap, &pe) != nil {
					break
				}
			}
		}
	}

	visited := make(map[uint32]bool)
	var killTree func(p uint32) error
	killTree = func(p uint32) error {
		if p == 0 || visited[p] {
			return nil
		}
		visited[p] = true
		for _, c := range children[p] {
			_ = killTree(c)
		}
		h, err := windows.OpenProcess(windows.PROCESS_TERMINATE, false, p)
		if err != nil {
			if !IsProcessAlive(p) {
				return nil
			}
			return fmt.Errorf("打开进程终止失败 (PID %d): %w", p, err)
		}
		defer windows.CloseHandle(h)
		if err := windows.TerminateProcess(h, 1); err != nil && IsProcessAlive(p) {
			return err
		}
		return nil
	}
	return killTree(pid)
}

// StopSkyProcess 仅当目标 PID 对应进程确认为 Sky.exe 时才终止其进程树，用作兜底清理防 PID 复用误杀。
func StopSkyProcess(pid uint32) error {
	if pid == 0 || !IsProcessAlive(pid) {
		return nil
	}
	img := strings.ToLower(filepath.Base(queryProcessImagePath(pid)))
	if img != "sky.exe" {
		return nil
	}
	return StopProcess(pid)
}
