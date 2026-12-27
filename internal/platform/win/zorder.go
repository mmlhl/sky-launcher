// @summary 窗口前后层级设置：按从底到顶的顺序恢复客户端窗口遮挡关系
package win

import (
	"sync"
	"syscall"
)

// 枚举回调不能使用闭包捕获，统一使用包级状态与互斥锁保护。
var zEnumState struct {
	sync.Mutex
	wanted map[uintptr]bool
	top    []uintptr
}

var zEnumCallback = syscall.NewCallback(func(hwnd, _ uintptr) uintptr {
	if zEnumState.wanted[hwnd] {
		zEnumState.top = append(zEnumState.top, hwnd)
	}
	return 1
})

// currentWindowZOrder 读取目标窗口集合当前自顶向下的系统枚举顺序。
func currentWindowZOrder(handles []uintptr) []uintptr {
	zEnumState.Lock()
	defer zEnumState.Unlock()
	zEnumState.wanted = make(map[uintptr]bool, len(handles))
	for _, h := range handles {
		zEnumState.wanted[h] = true
	}
	zEnumState.top = nil
	_, _, _ = procEnumWindows.Call(zEnumCallback, 0)
	out := append([]uintptr(nil), zEnumState.top...)
	zEnumState.wanted, zEnumState.top = nil, nil
	return out
}

// windowZOrderMatches 校验当前顶层顺序是否与期望的自底到顶顺序一致。
func windowZOrderMatches(handles []uintptr) bool {
	top := currentWindowZOrder(handles)
	if len(top) != len(handles) {
		return false
	}
	for i, h := range top {
		if h != handles[len(handles)-1-i] {
			return false
		}
	}
	return true
}

// SetWindowZOrder 按从底到顶的顺序设置窗口层级，不激活、不移动、不缩放窗口。
// 使用明确的插入链逐个定位，并在原生枚举顺序不一致时重试一次。
func SetWindowZOrder(hwnds []uintptr) {
	if len(hwnds) == 0 {
		return
	}
	handles := make([]uintptr, 0, len(hwnds))
	seen := make(map[uintptr]bool, len(hwnds))
	for _, h := range hwnds {
		if h == 0 || seen[h] {
			continue
		}
		seen[h] = true
		handles = append(handles, h)
	}
	if len(handles) == 0 {
		return
	}
	const flags = swpNoMove | swpNoSize | swpNoActivate | swpNoOwnerZOrder
	for attempt := 0; attempt < 2; attempt++ {
		after := uintptr(0)
		for i := len(handles) - 1; i >= 0; i-- {
			ok, _, _ := procSetWindowPos.Call(handles[i], after, 0, 0, 0, 0, flags)
			if ok != 0 {
				after = handles[i]
			}
		}
		if windowZOrderMatches(handles) {
			return
		}
	}
}
