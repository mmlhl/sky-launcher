// @summary 验证 Steam 纯协议登录的 Protobuf 编解码、CM 组包拆包、WebApi 票据布局、JWT/Cookie 转换及能力声明
package auth

import (
	"bytes"
	"compress/gzip"
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

func makeSteamTestJWT(claims map[string]any) string {
	hdr := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"EdDSA","typ":"JWT"}`))
	payloadRaw, _ := json.Marshal(claims)
	payload := base64.RawURLEncoding.EncodeToString(payloadRaw)
	sig := base64.RawURLEncoding.EncodeToString([]byte("mock-steam-sig"))
	return hdr + "." + payload + "." + sig
}

func TestSteamPbRoundtripAndPackedUint32(t *testing.T) {
	var packed pbBuf
	packedNums := []uint32{0, 1, 127, 128, 2325290, 0xDEADBEEF}
	for _, v := range packedNums {
		packed.appendVarint(uint64(v))
	}

	var buf pbBuf
	buf.writeUint32(1, 2325290)
	buf.writeInt32(2, -12345)
	buf.writeBool(3, true)
	buf.writeBool(4, false)
	buf.writeFixed64(5, 0x0110000112345678)
	buf.writeBytes(6, []byte{0xAA, 0xBB, 0x00, 0xCC})
	buf.writeString(7, "SkyLauncher")
	buf.writeBytes(8, packed.bytes())

	fields, err := pbParse(buf.bytes())
	if err != nil {
		t.Fatalf("pbParse 失败: %v", err)
	}
	if len(fields) != 8 {
		t.Fatalf("期望解析 8 个字段，实际 %d", len(fields))
	}

	if fields[0].Num != 1 || fields[0].WireType != 0 || uint32(fields[0].Varint) != 2325290 {
		t.Fatalf("uint32 字段还原异常: %+v", fields[0])
	}
	if fields[1].Num != 2 || fields[1].WireType != 0 || int32(fields[1].Varint) != -12345 {
		t.Fatalf("负 int32 字段还原异常: %+v", fields[1])
	}
	if fields[2].Num != 3 || fields[2].WireType != 0 || fields[2].Varint != 1 {
		t.Fatalf("bool(true) 字段还原异常: %+v", fields[2])
	}
	if fields[3].Num != 4 || fields[3].WireType != 0 || fields[3].Varint != 0 {
		t.Fatalf("bool(false) 字段还原异常: %+v", fields[3])
	}
	if fields[4].Num != 5 || fields[4].WireType != 1 || fields[4].Fixed64 != 0x0110000112345678 {
		t.Fatalf("fixed64 字段还原异常: %+v", fields[4])
	}
	if fields[5].Num != 6 || fields[5].WireType != 2 || !bytes.Equal(fields[5].Bytes, []byte{0xAA, 0xBB, 0x00, 0xCC}) {
		t.Fatalf("bytes 字段还原异常: %+v", fields[5])
	}
	if fields[6].Num != 7 || fields[6].WireType != 2 || string(fields[6].Bytes) != "SkyLauncher" {
		t.Fatalf("string 字段还原异常: %+v", fields[6])
	}
	gotPacked := pbDecodePackedUint32(fields[7].Bytes)
	if len(gotPacked) != len(packedNums) {
		t.Fatalf("packed uint32 长度不一致: got=%v want=%v", gotPacked, packedNums)
	}
	for i := range packedNums {
		if gotPacked[i] != packedNums[i] {
			t.Fatalf("packed uint32[%d] 不一致: got=%d want=%d", i, gotPacked[i], packedNums[i])
		}
	}

	if got := pbDecodePackedUint32(nil); len(got) != 0 {
		t.Fatalf("空 packed uint32 应返回空切片: %v", got)
	}
	// 测试异常 wire 输入会返回错误而非 panic
	if _, err := pbParse([]byte{0x08 | 3}); err == nil {
		t.Fatal("不支持的 wire type 3 应返回错误")
	}
	if _, err := pbParse([]byte{0x09, 0x01, 0x02}); err == nil {
		t.Fatal("截断的 fixed64 应返回错误")
	}
	if _, err := pbParse([]byte{0x12, 0x05, 0x01, 0x02}); err == nil {
		t.Fatal("截断的 bytes 应返回错误")
	}
}

func buildMultiSubPayload(frames ...[]byte) []byte {
	var out bytes.Buffer
	for _, f := range frames {
		var lenBuf [4]byte
		binary.LittleEndian.PutUint32(lenBuf[:], uint32(len(f)))
		out.Write(lenBuf[:])
		out.Write(f)
	}
	return out.Bytes()
}

func TestSteamCMProtoAndMultiFrame(t *testing.T) {
	hdr1 := cmHeader{
		SteamID:         76561198012345678,
		ClientSessionID: 998877,
		JobIDSource:     101,
		JobIDTarget:     202,
	}
	body1 := []byte{0x08, 0x01, 0x12, 0x03, 'a', 'b', 'c'}
	raw1 := packCMProto(steamEMsgClientLogOnResponse, hdr1, body1)

	pkts, err := unpackCMFrame(raw1)
	if err != nil {
		t.Fatalf("unpackCMFrame 单包解析失败: %v", err)
	}
	if len(pkts) != 1 {
		t.Fatalf("单包应解出 1 个 cmPacket，实际 %d", len(pkts))
	}
	if pkts[0].EMsg != steamEMsgClientLogOnResponse ||
		pkts[0].Header.SteamID != hdr1.SteamID ||
		pkts[0].Header.ClientSessionID != hdr1.ClientSessionID ||
		pkts[0].Header.JobIDSource != hdr1.JobIDSource ||
		pkts[0].Header.JobIDTarget != hdr1.JobIDTarget ||
		!bytes.Equal(pkts[0].Body, body1) {
		t.Fatalf("单包解包字段不匹配: got=%+v wantHdr=%+v", pkts[0], hdr1)
	}

	hdr2 := cmHeader{SteamID: 76561198099999999, ClientSessionID: -5, JobIDSource: 303}
	body2 := []byte("second-packet-payload")
	raw2 := packCMProto(steamEMsgClientGameConnectTokens, hdr2, body2)

	// 1. 未压缩 CMsgMulti（包含两个子包）
	multiPayload := buildMultiSubPayload(raw1, raw2)
	var multiPlain pbBuf
	multiPlain.writeBytes(2, multiPayload)
	plainFrame := packCMProto(steamEMsgMulti, cmHeader{}, multiPlain.bytes())

	plainPkts, err := unpackCMFrame(plainFrame)
	if err != nil {
		t.Fatalf("未压缩 CMsgMulti 解包失败: %v", err)
	}
	if len(plainPkts) != 2 {
		t.Fatalf("未压缩 CMsgMulti 应解出 2 个子包，实际 %d", len(plainPkts))
	}
	if plainPkts[0].EMsg != steamEMsgClientLogOnResponse || !bytes.Equal(plainPkts[0].Body, body1) {
		t.Fatalf("未压缩 CMsgMulti 子包[0]异常: %+v", plainPkts[0])
	}
	if plainPkts[1].EMsg != steamEMsgClientGameConnectTokens ||
		plainPkts[1].Header.ClientSessionID != -5 ||
		!bytes.Equal(plainPkts[1].Body, body2) {
		t.Fatalf("未压缩 CMsgMulti 子包[1]异常: %+v", plainPkts[1])
	}

	// 2. Gzip 压缩 CMsgMulti（包含两个子包）
	var gzBuf bytes.Buffer
	gw := gzip.NewWriter(&gzBuf)
	if _, err := gw.Write(multiPayload); err != nil {
		t.Fatalf("gzip.Write 失败: %v", err)
	}
	if err := gw.Close(); err != nil {
		t.Fatalf("gzip.Close 失败: %v", err)
	}
	var multiGzip pbBuf
	multiGzip.writeUint32(1, uint32(len(multiPayload)))
	multiGzip.writeBytes(2, gzBuf.Bytes())
	gzipFrame := packCMProto(steamEMsgMulti, cmHeader{}, multiGzip.bytes())

	gzipPkts, err := unpackCMFrame(gzipFrame)
	if err != nil {
		t.Fatalf("Gzip CMsgMulti 解包失败: %v", err)
	}
	if len(gzipPkts) != 2 {
		t.Fatalf("Gzip CMsgMulti 应解出 2 个子包，实际 %d", len(gzipPkts))
	}
	if gzipPkts[0].EMsg != steamEMsgClientLogOnResponse || gzipPkts[0].Header.SteamID != hdr1.SteamID || !bytes.Equal(gzipPkts[0].Body, body1) {
		t.Fatalf("Gzip CMsgMulti 子包[0]异常: %+v", gzipPkts[0])
	}
	if gzipPkts[1].EMsg != steamEMsgClientGameConnectTokens || gzipPkts[1].Header.JobIDSource != 303 || !bytes.Equal(gzipPkts[1].Body, body2) {
		t.Fatalf("Gzip CMsgMulti 子包[1]异常: %+v", gzipPkts[1])
	}

	// 3. 遗留非 proto 包应忽略返回 nil, nil；过短帧或非法头长应报错
	nonProto := make([]byte, 12)
	binary.LittleEndian.PutUint32(nonProto[0:4], 123)
	if pkts, err := unpackCMFrame(nonProto); err != nil || pkts != nil {
		t.Fatalf("非 proto 帧应被忽略: pkts=%v err=%v", pkts, err)
	}
	if _, err := unpackCMFrame([]byte{1, 2, 3}); err == nil {
		t.Fatal("过短帧应返回错误")
	}
}

func TestSteamWebApiTicketLayout(t *testing.T) {
	gcToken := []byte{
		0x01, 0x02, 0x03, 0x04, 0x05, 0x06, 0x07, 0x08, 0x09, 0x0A,
		0x11, 0x12, 0x13, 0x14, 0x15, 0x16, 0x17, 0x18, 0x19, 0x1A,
	}

	auth1 := buildSteamWebApiAuthTicket(gcToken)
	auth2 := buildSteamWebApiAuthTicket(gcToken)

	wantAuthLen := 4 + len(gcToken) + 4 + 24 // 20 字节 gcToken 时恰好 52 字节
	if len(auth1) != wantAuthLen || len(auth1) != 52 {
		t.Fatalf("authTicket 长度异常: got=%d want=%d (52)", len(auth1), wantAuthLen)
	}

	gotTokenLen := binary.LittleEndian.Uint32(auth1[0:4])
	if gotTokenLen != uint32(len(gcToken)) {
		t.Fatalf("gcToken 长度前缀异常: got=%d want=%d", gotTokenLen, len(gcToken))
	}
	if !bytes.Equal(auth1[4:4+len(gcToken)], gcToken) {
		t.Fatal("authTicket 内嵌 gcToken 内容不匹配")
	}

	off := 4 + len(gcToken)
	sessionSize := binary.LittleEndian.Uint32(auth1[off : off+4])
	unk := binary.LittleEndian.Uint32(auth1[off+4 : off+8])
	ticketType := binary.LittleEndian.Uint32(auth1[off+8 : off+12])
	seq1 := binary.LittleEndian.Uint32(auth1[off+24 : off+28])
	seq2 := binary.LittleEndian.Uint32(auth2[off+24 : off+28])

	if sessionSize != 24 {
		t.Fatalf("sessionSize 应为 24，实际 %d", sessionSize)
	}
	if unk != 1 {
		t.Fatalf("unknown 字段应为 1，实际 %d", unk)
	}
	if ticketType != 5 {
		t.Fatalf("ticketType 应为 5 (WebApiTicket)，实际 %d", ticketType)
	}
	if seq2 != seq1+1 {
		t.Fatalf("序列号应单调递增: seq1=%d seq2=%d", seq1, seq2)
	}

	appTicket := []byte("mock-app-ownership-ticket-bytes-2325290")
	combined := combineSteamWebApiTicket(auth1, appTicket)
	wantTotalLen := len(auth1) + 4 + len(appTicket)
	if len(combined) != wantTotalLen {
		t.Fatalf("combined 票据总长度异常: got=%d want=%d", len(combined), wantTotalLen)
	}
	if !bytes.Equal(combined[:len(auth1)], auth1) {
		t.Fatal("combined 前半段 authTicket 不一致")
	}
	gotAppLen := binary.LittleEndian.Uint32(combined[len(auth1) : len(auth1)+4])
	if gotAppLen != uint32(len(appTicket)) {
		t.Fatalf("appTicket 长度前缀异常: got=%d want=%d", gotAppLen, len(appTicket))
	}
	if !bytes.Equal(combined[len(auth1)+4:], appTicket) {
		t.Fatal("combined 后半段 appTicket 不一致")
	}
}

func TestParseSteamIDFromJWT(t *testing.T) {
	validJWT := makeSteamTestJWT(map[string]any{
		"iss": "steam",
		"sub": "76561198012345678",
		"exp": time.Now().Add(24 * time.Hour).Unix(),
	})
	if got := parseSteamIDFromJWT(validJWT); got != 76561198012345678 {
		t.Fatalf("有效 JWT 解析 SteamID 失败: got=%d want=76561198012345678", got)
	}

	cases := []struct {
		name string
		jwt  string
	}{
		{"空字符串", ""},
		{"单段非JWT", "not-a-jwt"},
		{"非法Base64载荷", "aaa.!!!.ccc"},
		{"非JSON载荷", "aaa." + base64.RawURLEncoding.EncodeToString([]byte("{bad-json")) + ".ccc"},
		{"缺少sub字段", makeSteamTestJWT(map[string]any{"iss": "steam"})},
		{"非数字sub", makeSteamTestJWT(map[string]any{"sub": "not-numeric"})},
	}
	for _, tc := range cases {
		if got := parseSteamIDFromJWT(tc.jwt); got != 0 {
			t.Fatalf("无效 JWT (%s) 应返回 0，实际 %d", tc.name, got)
		}
	}
}

func TestSteamSessionCookiesRoundtrip(t *testing.T) {
	jwt := makeSteamTestJWT(map[string]any{"sub": "76561198087654321"})
	want := SteamSessionToken{
		AccountName:  "sky_tester",
		RefreshToken: jwt,
		SteamID64:    76561198087654321,
		PersonaName:  "SkyTester",
	}

	cookies := encodeSteamSessionCookies(want)
	if len(cookies) != 4 {
		t.Fatalf("完整会话应编码为 4 条 Cookie，实际 %d", len(cookies))
	}
	for _, ck := range cookies {
		if ck.URL != steamCookieOrigin {
			t.Fatalf("Cookie Origin 异常: got=%s want=%s", ck.URL, steamCookieOrigin)
		}
	}

	got, ok := decodeSteamSessionCookies(cookies)
	if !ok {
		t.Fatal("decodeSteamSessionCookies 应返回 true")
	}
	if got != want {
		t.Fatalf("Cookie 往返还原不一致:\ngot:  %+v\nwant: %+v", got, want)
	}

	// 当未显式存储 steam_id64 Cookie 时，应自动从 refresh_token JWT 的 sub 回填 SteamID64
	noIDCookies := encodeSteamSessionCookies(SteamSessionToken{
		AccountName:  "sky_tester",
		RefreshToken: jwt,
	})
	gotFallback, ok := decodeSteamSessionCookies(noIDCookies)
	if !ok || gotFallback.SteamID64 != 76561198087654321 {
		t.Fatalf("缺失 steam_id64 时应从 JWT 回填 SteamID64: got=%+v ok=%v", gotFallback, ok)
	}

	// 缺少 refresh_token 或 account_name 时应返回 false
	if _, ok := decodeSteamSessionCookies([]SavedCookie{{Name: steamCookieAccountName, Value: "only_user"}}); ok {
		t.Fatal("缺少 refresh_token 时应返回 false")
	}
	if _, ok := decodeSteamSessionCookies([]SavedCookie{{Name: steamCookieRefreshToken, Value: jwt}}); ok {
		t.Fatal("缺少 account_name 时应返回 false")
	}
}

func TestSteamProtocolRegistryCapabilities(t *testing.T) {
	webReg := NewRegistry()
	RegisterAllWebOAuth(webReg)

	protoReg := NewProtocolRegistry()
	RegisterDefaultProtocols(protoReg)

	if _, ok := webReg.Get(ChannelSteam); ok {
		t.Fatal("RegisterAllWebOAuth 不应再注册 Steam 网页渠道")
	}

	caps := protoReg.Capabilities(webReg)
	var steamCap, huaweiCap *ChannelCapability
	for i := range caps {
		switch caps[i].Channel {
		case ChannelSteam:
			steamCap = &caps[i]
		case ChannelHuawei:
			huaweiCap = &caps[i]
		}
	}

	if steamCap == nil {
		t.Fatal("Capabilities 缺少 Steam 渠道")
	}
	if steamCap.DefaultRoute != RouteProtocol {
		t.Fatalf("Steam 默认路线应为 protocol，实际 %s", steamCap.DefaultRoute)
	}
	if len(steamCap.Routes) != 1 {
		t.Fatalf("Steam 应仅包含 1 条协议路线（无 web 路线），实际 %+v", steamCap.Routes)
	}
	sr := steamCap.Routes[0]
	if sr.Route != RouteProtocol || sr.ProtocolKind != ProtocolQR || !sr.Available || !sr.Recommended || !sr.SupportsCredentials {
		t.Fatalf("Steam 协议路线描述异常: %+v", sr)
	}

	if huaweiCap == nil {
		t.Fatal("Capabilities 缺少 Huawei 渠道")
	}
	if huaweiCap.DefaultRoute != RouteProtocol || len(huaweiCap.Routes) != 2 {
		t.Fatalf("Huawei 应保持双路线能力: %+v", huaweiCap)
	}
	if huaweiCap.Routes[0].Route != RouteProtocol || huaweiCap.Routes[0].SupportsCredentials || huaweiCap.Routes[1].Route != RouteWeb {
		t.Fatalf("Huawei 路线列表异常: %+v", huaweiCap.Routes)
	}
}

func TestEncryptSteamPasswordRSA(t *testing.T) {
	priv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("生成 2048 位 RSA 密钥失败: %v", err)
	}

	modLower := priv.N.Text(16)
	expLower := fmt.Sprintf("%x", priv.E)
	modUpper := strings.ToUpper(modLower)
	expUpper := strings.ToUpper(expLower)

	password := "Sky#Steam$Pwd!2026"
	for _, tc := range []struct {
		name   string
		modHex string
		expHex string
	}{
		{"小写十六进制", modLower, expLower},
		{"大写十六进制带空白", "  " + modUpper + " ", " " + expUpper + " "},
	} {
		t.Run(tc.name, func(t *testing.T) {
			enc, err := encryptSteamPasswordRSA(password, tc.modHex, tc.expHex)
			if err != nil {
				t.Fatalf("encryptSteamPasswordRSA 失败: %v", err)
			}
			cipherBytes, err := base64.StdEncoding.DecodeString(enc)
			if err != nil {
				t.Fatalf("Base64 解码密文失败: %v", err)
			}
			plain, err := rsa.DecryptPKCS1v15(rand.Reader, priv, cipherBytes)
			if err != nil {
				t.Fatalf("RSA PKCS#1 v1.5 解密失败: %v", err)
			}
			if string(plain) != password {
				t.Fatalf("解密明文不匹配: got=%q want=%q", string(plain), password)
			}
		})
	}

	invalidCases := []struct {
		name   string
		modHex string
		expHex string
	}{
		{"空模数", "", expLower},
		{"非十六进制模数", "ZZZZ", expLower},
		{"零模数", "0", expLower},
		{"负模数", "-10", expLower},
		{"空指数", modLower, ""},
		{"非十六进制指数", modLower, "XYZ"},
		{"零指数", modLower, "0"},
		{"指数为1", modLower, "1"},
	}
	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := encryptSteamPasswordRSA(password, tc.modHex, tc.expHex); err == nil {
				t.Fatalf("非法参数 (%s) 应返回错误", tc.name)
			}
		})
	}
}

func TestMapSteamEResultMessage(t *testing.T) {
	const fallback = "默认兜底错误提示"
	cases := []struct {
		code string
		want string
	}{
		{"5", "Steam 账号名或密码错误"},
		{" 5 ", "Steam 账号名或密码错误"},
		{"20", "Steam 认证服务暂时不可用，请检查网络或登录代理后重试"},
		{"63", "邮箱或令牌验证码不正确，请核对后重试"},
		{"65", "邮箱或令牌验证码不正确，请核对后重试"},
		{"84", "尝试次数过多已被 Steam 临时限流，请稍后再试"},
		{"88", "手机令牌码不匹配，请等待下一组 5 位码后重试"},
		{"999", fallback},
		{"", fallback},
	}
	for _, tc := range cases {
		if got := mapSteamEResultMessage(tc.code, fallback); got != tc.want {
			t.Fatalf("mapSteamEResultMessage(%q) = %q, want %q", tc.code, got, tc.want)
		}
	}
}
