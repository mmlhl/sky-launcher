package runtime

import (
	"encoding/binary"
	"testing"
)

func TestChannelEnumAndWXHookPage(t *testing.T) {
	if v, ok := ChannelEnum("Huawei"); !ok || v != 10 {
		t.Fatalf("Huawei 枚举异常: v=%d ok=%v", v, ok)
	}
	if _, ok := ChannelEnum("Unknown"); ok {
		t.Fatal("未知渠道不应命中")
	}

	page, offHook, offCount := BuildHookPage(0x1419F9C40, 10, "pid_123", "tok_456", "ali_789")
	if len(page) != 0x2000 {
		t.Fatalf("W^X 跳板应为 8192 字节 (2页), got=%d", len(page))
	}
	if offHook != 0x1040 || offCount != 0x0D0C {
		t.Fatalf("偏移异常: hook=0x%X count=0x%X", offHook, offCount)
	}
	if got := binary.LittleEndian.Uint32(page[0:]); got != 10 {
		t.Fatalf("cred.type 异常: got=%d", got)
	}
	if got := binary.LittleEndian.Uint64(page[0x0D00:]); got != 0x1419F9C40 {
		t.Fatalf("orig_serialize 异常: got=0x%X", got)
	}

	// 验证 stub_get_ext_creds (@ 0x1030): lea rax, [rip + (-0x1037)] -> 0x0000
	dispGetCr := int32(binary.LittleEndian.Uint32(page[0x1033:]))
	if target := int32(0x1037) + dispGetCr; target != 0 {
		t.Fatalf("offGetCr RIP 目标错误: got=0x%X want=0x0", target)
	}

	// 逐一解码跳板代码段内 7 条 RIP 相对指令的目标偏移
	wantTargets := []int32{0x0D0C, 0x0D08, 0x0B00, 0x0B00, 0x1020, 0x1030, 0x0D00}
	var gotTargets []int32
	code := page[offHook : offHook+200]
	for i := 0; i+6 < len(code); i++ {
		var opLen int
		switch {
		case code[i] == 0xFF && (code[i+1] == 0x05 || code[i+1] == 0x15):
			opLen = 2
		case code[i] == 0x8B && code[i+1] == 0x05:
			opLen = 2
		case code[i] == 0x48 && code[i+1] == 0x8D && (code[i+2] == 0x05 || code[i+2] == 0x3D):
			opLen = 3
		default:
			continue
		}
		disp := int32(binary.LittleEndian.Uint32(code[i+opLen:]))
		target := int32(offHook) + int32(i) + int32(opLen) + 4 + disp
		gotTargets = append(gotTargets, target)
		i += opLen + 3
	}
	if len(gotTargets) != len(wantTargets) {
		t.Fatalf("RIP 指令数量不符: got=%d (%v) want=%d", len(gotTargets), gotTargets, len(wantTargets))
	}
	for idx, want := range wantTargets {
		if gotTargets[idx] != want {
			t.Fatalf("第 %d 条 RIP 指令目标错误: got=0x%X want=0x%X", idx, gotTargets[idx], want)
		}
	}
}
