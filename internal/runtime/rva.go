// @summary 动态定位 Sky.exe 登录序列化函数及 .rdata 虚表槽位 RVA
package runtime

import (
	"bytes"
	"debug/pe"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
)

// SerializeSig 为 AccountLoginRequest::serialize 的稳定序言特征码。
var SerializeSig = []byte{0x55, 0x41, 0x57, 0x41, 0x56, 0x56, 0x57, 0x53, 0xB8, 0x78, 0x10, 0x00, 0x00}

// FindLoginRVAs 在 Sky.exe 中动态定位 AccountLoginRequest::serialize 及其虚表槽位 RVA。
func FindLoginRVAs(exePath string) (serRVA, vtblRVA uint32, err error) {
	data, err := os.ReadFile(exePath)
	if err != nil {
		return 0, 0, err
	}
	pf, err := pe.NewFile(bytes.NewReader(data))
	if err != nil {
		return 0, 0, fmt.Errorf("解析 Sky.exe PE 失败: %w", err)
	}
	defer pf.Close()

	oh, ok := pf.OptionalHeader.(*pe.OptionalHeader64)
	if !ok {
		return 0, 0, errors.New("Sky.exe 非 PE32+ 64 位格式")
	}
	strOff := bytes.Index(data, []byte("/account/auth/login\x00"))
	if strOff < 0 {
		return 0, 0, errors.New("未找到 /account/auth/login 字符串")
	}
	strRVA, ok := offsetToRVA(pf, uint32(strOff))
	if !ok {
		return 0, 0, errors.New("/account/auth/login 偏移无法映射到 RVA")
	}

	var textSec *pe.Section
	for _, s := range pf.Sections {
		if s.Name == ".text" {
			textSec = s
			break
		}
	}
	if textSec == nil {
		return 0, 0, errors.New("未找到 .text 节区")
	}
	tData := data[textSec.Offset : textSec.Offset+textSec.Size]
	tVA := textSec.VirtualAddress

	for i := 0; i+7 < len(tData); i++ {
		if (tData[i] != 0x48 && tData[i] != 0x4C) || tData[i+1] != 0x8D {
			continue
		}
		modrm := tData[i+2]
		if modrm&0xC7 != 0x05 {
			continue
		}
		disp := int32(binary.LittleEndian.Uint32(tData[i+3:]))
		if uint32(int32(tVA+uint32(i)+7)+disp) != strRVA {
			continue
		}
		end := min(i+0x60, len(tData))
		if idx := bytes.Index(tData[i:end], SerializeSig); idx >= 0 {
			serRVA = tVA + uint32(i+idx)
			break
		}
	}
	if serRVA == 0 {
		return 0, 0, errors.New("未定位到 AccountLoginRequest::serialize 序言")
	}

	var vaBytes [8]byte
	binary.LittleEndian.PutUint64(vaBytes[:], oh.ImageBase+uint64(serRVA))
	vtblOff := bytes.Index(data, vaBytes[:])
	if vtblOff < 0 {
		return 0, 0, fmt.Errorf("未找到指向 RVA 0x%X 的虚表槽位", serRVA)
	}
	vtblRVA, ok = offsetToRVA(pf, uint32(vtblOff))
	if !ok {
		return 0, 0, errors.New("虚表槽位偏移无法映射到 RVA")
	}
	return serRVA, vtblRVA, nil
}

func offsetToRVA(pf *pe.File, off uint32) (uint32, bool) {
	for _, s := range pf.Sections {
		if off >= s.Offset && off < s.Offset+s.Size {
			return s.VirtualAddress + (off - s.Offset), true
		}
	}
	return 0, false
}
