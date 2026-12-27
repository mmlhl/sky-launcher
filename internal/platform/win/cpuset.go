// @summary 处理器拓扑探测（识别性能核 P-Core）与进程 CPU 亲和性绑定
package win

import (
	"fmt"
	"sort"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	procGetSystemCpuSetInformation = kernel32.NewProc("GetSystemCpuSetInformation")
	procSetProcessAffinityMask     = kernel32.NewProc("SetProcessAffinityMask")
)

type cpuSetEntry struct {
	Size                  uint32
	Type                  uint32
	Id                    uint32
	Group                 uint16
	LogicalProcessorIndex uint8
	CoreIndex             uint8
	LastLevelCacheIndex   uint8
	NumaNodeIndex         uint8
	EfficiencyClass       uint8
	Flags                 uint8
	Reserved              uint32
	AllocationTag         uint64
}

// CPUTopology 描述 Group 0 处理器拓扑与性能核掩码。
type CPUTopology struct {
	PerformanceGroups  []uintptr
	PerformanceThreads []uintptr
	PerformanceMask    uintptr
	AllMask            uintptr
}

// DetectCPUTopology 探测处理器拓扑并识别 EfficiencyClass 最高的性能核（P 核）。
func DetectCPUTopology() (CPUTopology, bool) {
	var out CPUTopology
	entries, err := readCPUSets()
	if err != nil || len(entries) == 0 {
		return out, false
	}

	maxEff := uint8(0)
	var group0 []cpuSetEntry
	for _, e := range entries {
		if e.Group != 0 {
			continue
		}
		group0 = append(group0, e)
		if e.EfficiencyClass > maxEff {
			maxEff = e.EfficiencyClass
		}
	}
	if len(group0) == 0 {
		return out, false
	}

	coreMasks := map[uint8]uintptr{}
	for _, e := range group0 {
		bit := uintptr(1) << uint(e.LogicalProcessorIndex)
		out.AllMask |= bit
		if e.EfficiencyClass != maxEff {
			continue
		}
		out.PerformanceMask |= bit
		out.PerformanceThreads = append(out.PerformanceThreads, bit)
		coreMasks[e.CoreIndex] |= bit
	}
	if out.PerformanceMask == 0 || out.AllMask == 0 {
		return out, false
	}
	for _, m := range coreMasks {
		out.PerformanceGroups = append(out.PerformanceGroups, m)
	}
	sort.Slice(out.PerformanceGroups, func(i, j int) bool {
		return out.PerformanceGroups[i] < out.PerformanceGroups[j]
	})
	sort.Slice(out.PerformanceThreads, func(i, j int) bool {
		return out.PerformanceThreads[i] < out.PerformanceThreads[j]
	})
	return out, true
}

func readCPUSets() ([]cpuSetEntry, error) {
	var needed uint32
	_, _, _ = procGetSystemCpuSetInformation.Call(0, 0, uintptr(unsafe.Pointer(&needed)), 0, 0)
	if needed == 0 {
		return nil, fmt.Errorf("GetSystemCpuSetInformation 不可用")
	}
	buf := make([]byte, needed)
	var returned uint32
	r, _, callErr := procGetSystemCpuSetInformation.Call(
		uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)),
		uintptr(unsafe.Pointer(&returned)), 0, 0)
	if r == 0 {
		return nil, fmt.Errorf("GetSystemCpuSetInformation 失败: %v", callErr)
	}

	entrySize := int(unsafe.Sizeof(cpuSetEntry{}))
	var out []cpuSetEntry
	for off := 0; off+entrySize <= int(returned); {
		ent := (*cpuSetEntry)(unsafe.Pointer(&buf[off]))
		if ent.Size == 0 {
			break
		}
		if ent.Type == 0 {
			out = append(out, *ent)
		}
		off += int(ent.Size)
	}
	return out, nil
}

// SetProcessAffinity 为指定进程设置 CPU 亲和性掩码。
func SetProcessAffinity(pid uint32, mask uintptr) error {
	if pid == 0 || mask == 0 {
		return nil
	}
	h, err := windows.OpenProcess(
		windows.PROCESS_SET_INFORMATION|windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(h)
	if r, _, callErr := procSetProcessAffinityMask.Call(uintptr(h), mask); r == 0 {
		return fmt.Errorf("SetProcessAffinityMask: %v", callErr)
	}
	return nil
}
