package win

import (
	"bytes"
	"testing"
)

func TestDPAPIRoundTrip(t *testing.T) {
	plain := []byte(`{"id":"test_user","token":"secret_jwt_payload"}`)
	cipher, err := ProtectData(plain)
	if err != nil {
		t.Fatalf("ProtectData 失败: %v", err)
	}
	if bytes.Equal(cipher, plain) {
		t.Fatal("密文不应等于明文")
	}
	got, err := UnprotectData(cipher)
	if err != nil {
		t.Fatalf("UnprotectData 失败: %v", err)
	}
	if !bytes.Equal(got, plain) {
		t.Fatalf("解密结果不匹配: got=%q want=%q", got, plain)
	}
}
