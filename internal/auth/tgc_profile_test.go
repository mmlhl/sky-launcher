// @summary TGC 登录档案解析、PE 哈希提取、设备密钥签名与 JWT 过期时间解析单元测试
package auth

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadAppInfo(t *testing.T) {
	gameDir := t.TempDir()
	dataDir := filepath.Join(gameDir, "data")
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		t.Fatalf("创建测试目录失败: %v", err)
	}

	content := strings.Join([]string{
		"com.tgc.sky.win  ",
		"live.radiance.thatgamecompany.com",
		"Live",
		"ignored-line-3",
		"0.28.5",
		"312345",
		"ignored-line-6",
		"ignored-line-7",
		"test-access-key-001",
	}, "\r\n") + "\r\n"

	if err := os.WriteFile(filepath.Join(dataDir, "AppInfo.tgc"), []byte(content), 0o600); err != nil {
		t.Fatalf("写入 AppInfo.tgc 失败: %v", err)
	}

	info, err := LoadAppInfo(gameDir)
	if err != nil {
		t.Fatalf("LoadAppInfo 返回失败: %v", err)
	}
	if info.Bundle != "com.tgc.sky.win" ||
		info.Host != "live.radiance.thatgamecompany.com" ||
		info.Env != "Live" ||
		info.Ver != "0.28.5" ||
		info.Build != "312345" ||
		info.AccessKey != "test-access-key-001" {
		t.Fatalf("AppInfo 字段解析不符: %+v", info)
	}

	// 行数不足 9 行应报错。
	badDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(badDir, "data"), 0o755); err != nil {
		t.Fatalf("创建测试目录失败: %v", err)
	}
	if err := os.WriteFile(filepath.Join(badDir, "data", "AppInfo.tgc"), []byte("a\nb\nc\n"), 0o600); err != nil {
		t.Fatalf("写入无效 AppInfo.tgc 失败: %v", err)
	}
	if _, err := LoadAppInfo(badDir); err == nil {
		t.Fatal("行数不足时应返回错误")
	}
}

func TestSignDeviceKey(t *testing.T) {
	pubB64, sigTS, sigB64, err := SignDeviceKey()
	if err != nil {
		t.Fatalf("SignDeviceKey 失败: %v", err)
	}
	if sigTS <= 0 {
		t.Fatalf("时间戳非法: %d", sigTS)
	}

	pubBytes, err := base64.StdEncoding.DecodeString(pubB64)
	if err != nil {
		t.Fatalf("解码公钥 Base64 失败: %v", err)
	}
	if len(pubBytes) != 33 {
		t.Fatalf("压缩公钥长度应为 33 字节，实际 %d", len(pubBytes))
	}
	if pubBytes[0] != 0x02 && pubBytes[0] != 0x03 {
		t.Fatalf("压缩公钥前缀字节非法: 0x%02x", pubBytes[0])
	}

	x, y := elliptic.UnmarshalCompressed(elliptic.P256(), pubBytes)
	if x == nil || y == nil {
		t.Fatal("无法反序列化压缩 P-256 公钥")
	}
	pubKey := &ecdsa.PublicKey{
		Curve: elliptic.P256(),
		X:     x,
		Y:     y,
	}

	sigBytes, err := base64.StdEncoding.DecodeString(sigB64)
	if err != nil {
		t.Fatalf("解码签名 Base64 失败: %v", err)
	}
	digest := sha256.Sum256([]byte(fmt.Sprintf("%s%d", pubB64, sigTS)))
	if !ecdsa.VerifyASN1(pubKey, digest[:], sigBytes) {
		t.Fatal("ECDSA ASN.1 签名验签失败")
	}
}

func TestParseJWTExpiry(t *testing.T) {
	buildFakeJWT := func(payloadJSON string) string {
		hdr := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"HS256","typ":"JWT"}`))
		pld := base64.RawURLEncoding.EncodeToString([]byte(payloadJSON))
		sig := base64.RawURLEncoding.EncodeToString([]byte("stub-sig"))
		return hdr + "." + pld + "." + sig
	}

	wantUnix := int64(1893456000)
	tok := buildFakeJWT(fmt.Sprintf(`{"sub":"player-1","exp":%d}`, wantUnix))
	got, ok := ParseJWTExpiry(tok)
	if !ok {
		t.Fatal("期望成功解析 JWT exp")
	}
	if got.Unix() != wantUnix {
		t.Fatalf("exp 不匹配: got=%d want=%d", got.Unix(), wantUnix)
	}

	if _, ok := ParseJWTExpiry(buildFakeJWT(`{"sub":"no-exp"}`)); ok {
		t.Fatal("缺少 exp 字段时不应返回 ok=true")
	}
	if _, ok := ParseJWTExpiry("not-a-jwt"); ok {
		t.Fatal("非三段式 JWT 不应返回 ok=true")
	}
	if _, ok := ParseJWTExpiry("a.@@@.c"); ok {
		t.Fatal("非法 Base64 Payload 不应返回 ok=true")
	}
}

func TestResolveTgcProfileWithEndpoint(t *testing.T) {
	var gotUA, gotContentType, gotSessionID, gotAccessKey string
	var gotReq tgcLoginRequest

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("期望 POST 请求，实际 %s", r.Method)
		}
		gotUA = r.Header.Get("User-Agent")
		gotContentType = r.Header.Get("Content-Type")
		gotSessionID = r.Header.Get("X-Session-ID")
		gotAccessKey = r.Header.Get("x-sky-build-access-key")

		if err := json.NewDecoder(r.Body).Decode(&gotReq); err != nil {
			t.Fatalf("解析请求体失败: %v", err)
		}

		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"authinfo": {"user": "11111111-2222-3333-4444-555555555555"},
			"when_created": 1700000123,
			"external_links": [
				{"type": "Local", "player_id": "local-id"},
				{"type": "None", "player_id": "none-id"},
				{"type": "", "player_id": "empty-id"},
				{"type": "google", "player_id": "g-100", "alias": "GUser"},
				{"type": "Google", "player_id": "g-dup", "alias": "Dup"},
				{"type": "STEAM", "player_id": "76561198000000001", "alias": "SteamUser"},
				{"type": "Huawei", "player_id": "hw-999"}
			]
		}`))
	}))
	defer srv.Close()

	info := AppInfo{
		Bundle:    "com.tgc.sky.win",
		Host:      "example.invalid",
		Env:       "Live",
		Ver:       "0.28.5",
		Build:     "312345",
		AccessKey: "ak-secret-test",
	}
	cred := &Credential{
		Channel:  ChannelGoogle,
		PlayerID: "g-100",
		Alias:    "GUser",
		Token:    "fake-token-value",
	}
	hashes := []uint32{101, 202, 303}

	profile, err := resolveTgcProfileWithEndpoint(context.Background(), srv.URL, info, hashes, cred, "")
	if err != nil {
		t.Fatalf("resolveTgcProfileWithEndpoint 失败: %v", err)
	}

	wantUA := "Sky-Live-com.tgc.sky.win/0.28.5.312345 (PC; windows 10.0.19045; zh-Hans)"
	if gotUA != wantUA {
		t.Fatalf("User-Agent 不符: got=%q want=%q", gotUA, wantUA)
	}
	if gotContentType != "application/json" {
		t.Fatalf("Content-Type 不符: %q", gotContentType)
	}
	if len(gotSessionID) != 36 {
		t.Fatalf("X-Session-ID 应为 UUID v4，实际 %q", gotSessionID)
	}
	if gotAccessKey != info.AccessKey {
		t.Fatalf("x-sky-build-access-key 不符: got=%q want=%q", gotAccessKey, info.AccessKey)
	}

	if gotReq.Type != "Google" ||
		gotReq.ExternalCredentials.ExternalAccountType != "Google" ||
		gotReq.ExternalCredentials.PlayerID != "g-100" ||
		gotReq.ExternalCredentials.Signature != "fake-token-value" ||
		gotReq.ExternalCredentials.Alias != "GUser" ||
		gotReq.User != tgcZeroUUID ||
		gotReq.Device != tgcZeroUUID ||
		gotReq.Key != strings.Repeat("0", 64) ||
		gotReq.DeviceKey == "" ||
		gotReq.SigTS <= 0 ||
		gotReq.Sig == "" ||
		len(gotReq.Hashes) != 3 ||
		!gotReq.Integrity ||
		gotReq.DeviceName != "PC" ||
		!gotReq.Production {
		t.Fatalf("请求体字段不符: %+v", gotReq)
	}

	if profile.TgcUUID != "11111111-2222-3333-4444-555555555555" {
		t.Fatalf("TgcUUID 不符: %q", profile.TgcUUID)
	}
	if profile.WhenCreated != 1700000123 {
		t.Fatalf("WhenCreated 不符: %d", profile.WhenCreated)
	}
	if len(profile.Links) != 3 {
		t.Fatalf("Links 数量应为 3（去重并过滤 Local/None/空），实际 %d: %+v", len(profile.Links), profile.Links)
	}
	if profile.Links[0].Channel != ChannelGoogle || profile.Links[0].PlayerID != "g-100" ||
		profile.Links[1].Channel != ChannelSteam || profile.Links[1].PlayerID != "76561198000000001" ||
		profile.Links[2].Channel != ChannelHuawei || profile.Links[2].PlayerID != "hw-999" {
		t.Fatalf("Links 解析结果不符: %+v", profile.Links)
	}
}

func TestExtractSkyHashes(t *testing.T) {
	peBytes := buildSyntheticPE64WithHashes(t, 40)
	exePath := filepath.Join(t.TempDir(), "Sky.exe")
	if err := os.WriteFile(exePath, peBytes, 0o600); err != nil {
		t.Fatalf("写入合成 PE 文件失败: %v", err)
	}

	hashes, err := ExtractSkyHashes(exePath)
	if err != nil {
		t.Fatalf("ExtractSkyHashes 失败: %v", err)
	}
	if len(hashes) != 40 {
		t.Fatalf("期望 40 个哈希，实际 %d", len(hashes))
	}
	for i, h := range hashes {
		want := uint32(0x1000 + i)
		if h != want {
			t.Fatalf("第 %d 项哈希不符: got=0x%x want=0x%x", i, h, want)
		}
	}

	// 验证二次调用命中缓存且返回独立切片副本。
	hashes[0] = 0xdeadbeef
	hashes2, err := ExtractSkyHashes(exePath)
	if err != nil {
		t.Fatalf("缓存读取 ExtractSkyHashes 失败: %v", err)
	}
	if hashes2[0] != 0x1000 {
		t.Fatalf("缓存应返回原始值 0x1000，实际 0x%x", hashes2[0])
	}
}

// buildSyntheticPE64WithHashes 构造包含 .rdata 字符串与 40 项哈希指针表的最小 PE32+ 测试样本。
func buildSyntheticPE64WithHashes(t *testing.T, count int) []byte {
	t.Helper()

	const (
		imageBase  = uint64(0x140000000)
		rdataRVA   = uint32(0x1000)
		rdataOff   = uint32(0x400)
		peHeaderAt = uint32(0x80)
	)

	var rdata bytes.Buffer
	strOffsets := make([]uint64, count)
	for i := 0; i < count; i++ {
		strOffsets[i] = imageBase + uint64(rdataRVA) + uint64(rdata.Len())
		if i == 0 {
			rdata.WriteString(skyAnimDefsNeedle)
		} else {
			rdata.WriteString(fmt.Sprintf("%sFile%02d.lua\x00", skyResourcePrefix, i))
		}
	}
	// 对齐到 8 字节后写入 [count]struct{ ptr uint64; val uint64 } 表。
	for rdata.Len()%8 != 0 {
		rdata.WriteByte(0)
	}
	for i := 0; i < count; i++ {
		_ = binary.Write(&rdata, binary.LittleEndian, strOffsets[i])
		val := uint64(0x1000+i)<<32 | uint64(i+1)
		_ = binary.Write(&rdata, binary.LittleEndian, val)
	}
	// 节区对齐到 0x200。
	for rdata.Len()%0x200 != 0 {
		rdata.WriteByte(0)
	}
	rdataBytes := rdata.Bytes()

	buf := make([]byte, int(rdataOff)+len(rdataBytes))
	// DOS Header
	buf[0] = 'M'
	buf[1] = 'Z'
	binary.LittleEndian.PutUint32(buf[0x3c:0x40], peHeaderAt)

	// PE Signature
	copy(buf[peHeaderAt:peHeaderAt+4], []byte{'P', 'E', 0, 0})

	// COFF FileHeader (20 bytes at peHeaderAt+4)
	coff := peHeaderAt + 4
	binary.LittleEndian.PutUint16(buf[coff+0:coff+2], 0x8664)   // Machine: AMD64
	binary.LittleEndian.PutUint16(buf[coff+2:coff+4], 1)        // NumberOfSections
	binary.LittleEndian.PutUint16(buf[coff+16:coff+18], 0x00f0) // SizeOfOptionalHeader (PE32+: 240)
	binary.LittleEndian.PutUint16(buf[coff+18:coff+20], 0x0022) // Characteristics

	// OptionalHeader64 (240 bytes at coff+20)
	opt := coff + 20
	binary.LittleEndian.PutUint16(buf[opt+0:opt+2], 0x020b) // Magic: PE32+
	binary.LittleEndian.PutUint64(buf[opt+24:opt+32], imageBase)
	binary.LittleEndian.PutUint32(buf[opt+32:opt+36], 0x1000) // SectionAlignment
	binary.LittleEndian.PutUint32(buf[opt+36:opt+40], 0x200)  // FileAlignment
	binary.LittleEndian.PutUint32(buf[opt+56:opt+60], rdataRVA+uint32(len(rdataBytes)))
	binary.LittleEndian.PutUint32(buf[opt+60:opt+64], rdataOff) // SizeOfHeaders
	binary.LittleEndian.PutUint32(buf[opt+108:opt+112], 16)     // NumberOfRvaAndSizes

	// SectionHeader ".rdata" (40 bytes at opt+240)
	sec := opt + 240
	copy(buf[sec+0:sec+8], []byte(".rdata\x00\x00"))
	binary.LittleEndian.PutUint32(buf[sec+8:sec+12], uint32(len(rdataBytes)))  // VirtualSize
	binary.LittleEndian.PutUint32(buf[sec+12:sec+16], rdataRVA)                // VirtualAddress
	binary.LittleEndian.PutUint32(buf[sec+16:sec+20], uint32(len(rdataBytes))) // SizeOfRawData
	binary.LittleEndian.PutUint32(buf[sec+20:sec+24], rdataOff)                // PointerToRawData
	binary.LittleEndian.PutUint32(buf[sec+36:sec+40], 0x40000040)              // IMAGE_SCN_CNT_INITIALIZED_DATA | IMAGE_SCN_MEM_READ

	copy(buf[rdataOff:], rdataBytes)
	return buf
}
