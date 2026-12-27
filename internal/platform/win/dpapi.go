// @summary Windows DPAPI 本地数据加解密封装（CryptProtectData / CryptUnprotectData）
package win

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	crypt32               = windows.NewLazySystemDLL("crypt32.dll")
	procCryptProtectData  = crypt32.NewProc("CryptProtectData")
	procCryptUnprotectData = crypt32.NewProc("CryptUnprotectData")
)

type dataBlob struct {
	cbData uint32
	pbData *byte
}

func makeBlob(b []byte) dataBlob {
	if len(b) == 0 {
		return dataBlob{}
	}
	return dataBlob{cbData: uint32(len(b)), pbData: &b[0]}
}

// ProtectData 使用当前 Windows 用户 DPAPI 密钥加密敏感字节。
func ProtectData(plain []byte) ([]byte, error) {
	in := makeBlob(plain)
	var out dataBlob
	const cryptProtectUIForbidden = 0x1
	r, _, err := procCryptProtectData.Call(
		uintptr(unsafe.Pointer(&in)),
		0, 0, 0, 0,
		cryptProtectUIForbidden,
		uintptr(unsafe.Pointer(&out)),
	)
	if r == 0 {
		return nil, err
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(out.pbData)))
	res := make([]byte, out.cbData)
	copy(res, unsafe.Slice(out.pbData, out.cbData))
	return res, nil
}

// UnprotectData 解密由 ProtectData 加密的字节。
func UnprotectData(cipher []byte) ([]byte, error) {
	in := makeBlob(cipher)
	var out dataBlob
	const cryptProtectUIForbidden = 0x1
	r, _, err := procCryptUnprotectData.Call(
		uintptr(unsafe.Pointer(&in)),
		0, 0, 0, 0,
		cryptProtectUIForbidden,
		uintptr(unsafe.Pointer(&out)),
	)
	if r == 0 {
		return nil, err
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(out.pbData)))
	res := make([]byte, out.cbData)
	copy(res, unsafe.Slice(out.pbData, out.cbData))
	return res, nil
}
