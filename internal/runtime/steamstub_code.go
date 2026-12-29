// @summary .stub 节区 x64 机器码与 Steam 虚表/0xA8 回调构造器
package runtime

import "encoding/binary"

const (
	stubVtblGeneric = 0x0000
	stubVtblFriends = 0x0400
	stubVtblUser    = 0x0800
	stubVtblApps    = 0x0C00
	stubObjGeneric  = 0x1000
	stubObjFriends  = 0x1008
	stubObjUser     = 0x1010
	stubObjApps     = 0x1018
	stubInited      = 0x1020
	stubCB0xA8      = 0x1028
	stubPending0xA8 = 0x1030
	stubStrings     = 0x1100
	stubCode        = 0x1200
	stubSectionSize = 0x3000
)

type builtStub struct {
	data        []byte
	rvaInit     uint32
	rvaFindUser uint32
	rvaRegCB    uint32
	rvaUnregCB  uint32
	rvaRunCB    uint32
}

func buildStubSection(stubRVA, rvaInitCounter uint32, steamLang string) builtStub {
	steamLang = sanitizeSteamLanguage(steamLang)
	stub := make([]byte, stubSectionSize)
	sc := stubStrings
	addStr := func(s string) uint32 {
		b := append([]byte(s), 0)
		rva := stubRVA + uint32(sc)
		copy(stub[sc:], b)
		sc += len(b)
		return rva
	}
	rvaEmpty := addStr("")
	rvaPlayer := addStr("Player")
	rvaLang := addStr(steamLang)
	rvaSteamFr := addStr("SteamFr")
	rvaSteamUs := addStr("SteamUs")
	rvaSteamAp := addStr("STEAMAP")

	cc := stubCode
	curRVA := func() uint32 { return stubRVA + uint32(cc) }
	emit := func(b ...byte) uint32 {
		r := curRVA()
		copy(stub[cc:], b)
		cc += len(b)
		return r
	}
	emitU32 := func(v uint32) {
		binary.LittleEndian.PutUint32(stub[cc:], v)
		cc += 4
	}
	emitI32 := func(v int32) { emitU32(uint32(v)) }
	emitU64 := func(v uint64) {
		binary.LittleEndian.PutUint64(stub[cc:], v)
		cc += 8
	}
	leaRAX := func(target uint32) {
		emit(0x48, 0x8D, 0x05)
		emitI32(int32(target) - int32(curRVA()+4))
	}
	leaRDX := func(target uint32) {
		emit(0x48, 0x8D, 0x15)
		emitI32(int32(target) - int32(curRVA()+4))
	}

	rvaRet0 := emit(0x31, 0xC0, 0xC3)
	rvaRet1 := emit(0xB8, 0x01, 0x00, 0x00, 0x00, 0xC3)
	rvaRetEmpty := curRVA(); leaRAX(rvaEmpty); emit(0xC3)
	rvaRetPlayer := curRVA(); leaRAX(rvaPlayer); emit(0xC3)
	rvaRetLang := curRVA(); leaRAX(rvaLang); emit(0xC3)

	rvaGetSteamID := curRVA()
	emit(0x48, 0xB8); emitU64(0x0110000100000001)
	emit(0x48, 0x89, 0x02, 0x48, 0x89, 0xD0, 0xC3)

	rvaGetAuthTicket := curRVA()
	emit(0xC7, 0x05); emitI32(int32(stubRVA+stubPending0xA8) - int32(curRVA()+8)); emitU32(1)
	emit(0xB8, 0x01, 0x00, 0x00, 0x00, 0xC3)

	rvaRegCB := curRVA()
	emit(0x81, 0xFA, 0xA8, 0x00, 0x00, 0x00)
	jneReg := cc
	emit(0x75, 0x00)
	emit(0x48, 0x89, 0x0D); emitI32(int32(stubRVA+stubCB0xA8) - int32(curRVA()+4))
	stub[jneReg+1] = byte(cc - (jneReg + 2))
	emit(0xC3)

	rvaUnregCB := curRVA()
	emit(0x48, 0x39, 0x0D); emitI32(int32(stubRVA+stubCB0xA8) - int32(curRVA()+4))
	jneUnreg := cc
	emit(0x75, 0x00)
	emit(0x48, 0xC7, 0x05); emitI32(int32(stubRVA+stubCB0xA8) - int32(curRVA()+8)); emitU32(0)
	stub[jneUnreg+1] = byte(cc - (jneUnreg + 2))
	emit(0xC3)

	rvaRunCB := curRVA()
	emit(0x83, 0x3D); emitI32(int32(stubRVA+stubPending0xA8) - int32(curRVA()+5)); emit(0x00)
	jeRC1 := cc; emit(0x74, 0x00)
	emit(0x48, 0x8B, 0x0D); emitI32(int32(stubRVA+stubCB0xA8) - int32(curRVA()+4))
	emit(0x48, 0x85, 0xC9)
	jeRC2 := cc; emit(0x74, 0x00)
	emit(0xC7, 0x05); emitI32(int32(stubRVA+stubPending0xA8) - int32(curRVA()+8)); emitU32(0)
	emit(0x48, 0x83, 0xEC, 0x38)
	emit(0xC7, 0x44, 0x24, 0x20, 0x01, 0x00, 0x00, 0x00)
	emit(0xC7, 0x44, 0x24, 0x24, 0x01, 0x00, 0x00, 0x00)
	emit(0xC7, 0x44, 0x24, 0x28, 0x04, 0x00, 0x00, 0x00)
	emit(0xC7, 0x44, 0x24, 0x2C, 0x01, 0x02, 0x03, 0x04)
	emit(0x48, 0x8D, 0x54, 0x24, 0x20)
	emit(0x48, 0x8B, 0x01, 0xFF, 0x50, 0x08)
	emit(0x48, 0x83, 0xC4, 0x38)
	stub[jeRC1+1] = byte(cc - (jeRC1 + 2))
	stub[jeRC2+1] = byte(cc - (jeRC2 + 2))
	emit(0xC3)

	rvaEnsureInit := curRVA()
	emit(0x83, 0x3D); emitI32(int32(stubRVA+stubInited) - int32(curRVA()+5)); emit(0x01)
	jeDone := cc; emit(0x0F, 0x84, 0x00, 0x00, 0x00, 0x00)
	emit(0x57, 0x56)
	leaRAX(rvaRet0)
	emit(0x48, 0x8D, 0x3D); emitI32(int32(stubRVA+stubVtblGeneric) - int32(curRVA()+4))
	emit(0xB9, 0x00, 0x02, 0x00, 0x00, 0xFC, 0xF3, 0x48, 0xAB)

	patchSlot := func(vtblOff, slotIdx uint32, fnRVA uint32) {
		leaRAX(fnRVA)
		emit(0x48, 0x8D, 0x3D); emitI32(int32(stubRVA+vtblOff+slotIdx*8) - int32(curRVA()+4))
		emit(0x48, 0x89, 0x07)
	}
	patchSlot(stubVtblGeneric, 23, rvaRetLang)
	patchSlot(stubVtblFriends, 0, rvaRetPlayer)
	patchSlot(stubVtblUser, 1, rvaRet1)
	patchSlot(stubVtblUser, 2, rvaGetSteamID)
	patchSlot(stubVtblUser, 14, rvaGetAuthTicket)
	patchSlot(stubVtblApps, 4, rvaRetLang)
	patchSlot(stubVtblApps, 23, rvaRetEmpty)

	for _, pair := range [][2]uint32{
		{stubObjGeneric, stubVtblGeneric},
		{stubObjFriends, stubVtblFriends},
		{stubObjUser, stubVtblUser},
		{stubObjApps, stubVtblApps},
	} {
		leaRAX(stubRVA + pair[1])
		emit(0x48, 0x8D, 0x3D); emitI32(int32(stubRVA+pair[0]) - int32(curRVA()+4))
		emit(0x48, 0x89, 0x07)
	}
	emit(0x48, 0xC7, 0x05); emitI32(int32(rvaInitCounter) - int32(curRVA()+8)); emitU32(1)
	emit(0xC7, 0x05); emitI32(int32(stubRVA+stubInited) - int32(curRVA()+8)); emitU32(1)
	emit(0x5E, 0x5F)
	binary.LittleEndian.PutUint32(stub[jeDone+2:], uint32(int32(curRVA())-int32(stubRVA+uint32(jeDone)+6)))
	emit(0xC3)

	rvaStubInit := curRVA()
	emit(0x48, 0x83, 0xEC, 0x28)
	emit(0xE8); emitI32(int32(rvaEnsureInit) - int32(curRVA()+4))
	emit(0xB8, 0x01, 0x00, 0x00, 0x00, 0x48, 0x83, 0xC4, 0x28, 0xC3)

	rvaMatch7 := curRVA()
	emit(0x45, 0x31, 0xC0)
	loopRVA := curRVA()
	emit(0x42, 0x0F, 0xB6, 0x04, 0x01, 0x42, 0x3A, 0x04, 0x02)
	jneM := cc; emit(0x75, 0x00)
	emit(0x49, 0xFF, 0xC0, 0x49, 0x83, 0xF8, 0x07)
	emit(0x72, byte(int32(loopRVA)-int32(curRVA()+2)))
	emit(0xB0, 0x01, 0xC3)
	stub[jneM+1] = byte(cc - (jneM + 2))
	emit(0x30, 0xC0, 0xC3)

	rvaFindUser := curRVA()
	emit(0x48, 0x81, 0xC4, 0x28, 0x04, 0x00, 0x00)
	emit(0x53, 0x48, 0x83, 0xEC, 0x20, 0x48, 0x89, 0xD3)
	emit(0xE8); emitI32(int32(rvaEnsureInit) - int32(curRVA()+4))
	emit(0x48, 0x85, 0xDB)
	jzGen := cc; emit(0x74, 0x00)
	chk := func(strRVA, objOff uint32) {
		emit(0x48, 0x89, 0xD9)
		leaRDX(strRVA)
		emit(0xE8); emitI32(int32(rvaMatch7) - int32(curRVA()+4))
		emit(0x84, 0xC0)
		jzN := cc; emit(0x74, 0x00)
		leaRAX(stubRVA + objOff)
		emit(0x48, 0x83, 0xC4, 0x20, 0x5B, 0xC3)
		stub[jzN+1] = byte(cc - (jzN + 2))
	}
	chk(rvaSteamFr, stubObjFriends)
	chk(rvaSteamUs, stubObjUser)
	chk(rvaSteamAp, stubObjApps)
	stub[jzGen+1] = byte(cc - (jzGen + 2))
	leaRAX(stubRVA + stubObjGeneric)
	emit(0x48, 0x83, 0xC4, 0x20, 0x5B, 0xC3)

	return builtStub{
		data: stub, rvaInit: rvaStubInit, rvaFindUser: rvaFindUser,
		rvaRegCB: rvaRegCB, rvaUnregCB: rvaUnregCB, rvaRunCB: rvaRunCB,
	}
}
