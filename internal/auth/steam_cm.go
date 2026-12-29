// @summary Steam CM WebSocket 协议客户端：使用 refresh_token 免本机客户端签发 AppID 2325290 WebApi 票据
package auth

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"sky-launcher/internal/platform/win"
)

const (
	steamSkyAppID    uint32 = 2325290
	steamProtoMask   uint32 = 0x80000000
	steamLogonProto  uint32 = 65580
	steamPlaceholder uint64 = 0x0110000100000000 // Universe=1, Type=1(Individual), Instance=1(Desktop), AccountID=0
	steamOSTypeWin10 uint32 = 16

	steamEMsgMulti                      uint32 = 1
	steamEMsgClientLogOnResponse        uint32 = 751
	steamEMsgClientAccountInfo          uint32 = 768
	steamEMsgClientGameConnectTokens    uint32 = 779
	steamEMsgClientGetAppOwnership      uint32 = 857
	steamEMsgClientGetAppOwnershipResp  uint32 = 858
	steamEMsgClientAuthList             uint32 = 5432
	steamEMsgClientLogon                uint32 = 5514
	steamEMsgClientRequestFreeLicense   uint32 = 5572
	steamEMsgClientRequestFreeLicResp   uint32 = 5573
	steamEMsgClientAuthListAck          uint32 = 5575
	steamTicketTypeWebAPI               uint32 = 5
	defaultSteamCMListEndpoint                 = "https://api.steampowered.com/ISteamDirectory/GetCMListForConnect/v1/?cmtype=websockets&maxcount=8"
)

var steamTicketSeq uint32

// SteamSessionToken 保存一次 Steam QR 登录产出的长效刷新会话。
type SteamSessionToken struct {
	AccountName  string
	RefreshToken string
	SteamID64    uint64
	PersonaName  string
}

type cmHeader struct {
	SteamID         uint64
	ClientSessionID int32
	JobIDSource     uint64
	JobIDTarget     uint64
	EResult         int32
}

type cmPacket struct {
	EMsg   uint32
	Header cmHeader
	Body   []byte
}

func encodeCMHeader(h cmHeader) []byte {
	var b pbBuf
	if h.SteamID != 0 {
		b.writeFixed64(1, h.SteamID)
	}
	if h.ClientSessionID != 0 {
		b.writeInt32(2, h.ClientSessionID)
	}
	if h.JobIDSource != 0 {
		b.writeFixed64(10, h.JobIDSource)
	}
	if h.JobIDTarget != 0 {
		b.writeFixed64(11, h.JobIDTarget)
	}
	return b.bytes()
}

func decodeCMHeader(raw []byte) cmHeader {
	var h cmHeader
	fields, err := pbParse(raw)
	if err != nil {
		return h
	}
	for _, f := range fields {
		switch f.Num {
		case 1:
			h.SteamID = f.Fixed64
		case 2:
			h.ClientSessionID = int32(f.Varint)
		case 10:
			h.JobIDSource = f.Fixed64
		case 11:
			h.JobIDTarget = f.Fixed64
		case 13:
			h.EResult = int32(f.Varint)
		}
	}
	return h
}

func packCMProto(emsg uint32, hdr cmHeader, body []byte) []byte {
	hBytes := encodeCMHeader(hdr)
	out := make([]byte, 8+len(hBytes)+len(body))
	binary.LittleEndian.PutUint32(out[0:4], emsg|steamProtoMask)
	binary.LittleEndian.PutUint32(out[4:8], uint32(len(hBytes)))
	copy(out[8:8+len(hBytes)], hBytes)
	copy(out[8+len(hBytes):], body)
	return out
}

func unpackCMFrame(raw []byte) ([]cmPacket, error) {
	if len(raw) < 8 {
		return nil, io.ErrUnexpectedEOF
	}
	rawEMsg := binary.LittleEndian.Uint32(raw[0:4])
	isProto := (rawEMsg & steamProtoMask) != 0
	emsg := rawEMsg &^ steamProtoMask
	if !isProto {
		// 非 protobuf 遗留包忽略即可
		return nil, nil
	}
	hLen := int(binary.LittleEndian.Uint32(raw[4:8]))
	if hLen < 0 || 8+hLen > len(raw) {
		return nil, fmt.Errorf("CM 包头长度异常: %d", hLen)
	}
	hdr := decodeCMHeader(raw[8 : 8+hLen])
	body := raw[8+hLen:]

	if emsg == steamEMsgMulti {
		return unpackCMMulti(body)
	}
	return []cmPacket{{EMsg: emsg, Header: hdr, Body: body}}, nil
}

func unpackCMMulti(body []byte) ([]cmPacket, error) {
	fields, err := pbParse(body)
	if err != nil {
		return nil, err
	}
	var unzipped uint32
	var payload []byte
	for _, f := range fields {
		switch f.Num {
		case 1:
			unzipped = uint32(f.Varint)
		case 2:
			payload = f.Bytes
		}
	}
	if len(payload) == 0 {
		return nil, nil
	}
	if unzipped > 0 {
		gr, err := gzip.NewReader(bytes.NewReader(payload))
		if err != nil {
			return nil, fmt.Errorf("解压 CMsgMulti 失败: %w", err)
		}
		decoded, err := io.ReadAll(io.LimitReader(gr, 8<<20))
		_ = gr.Close()
		if err != nil {
			return nil, fmt.Errorf("读取解压 CMsgMulti 失败: %w", err)
		}
		payload = decoded
	}
	var out []cmPacket
	off := 0
	for off+4 <= len(payload) {
		subLen := int(binary.LittleEndian.Uint32(payload[off : off+4]))
		off += 4
		if subLen <= 0 || off+subLen > len(payload) {
			break
		}
		pkts, err := unpackCMFrame(payload[off : off+subLen])
		if err == nil {
			out = append(out, pkts...)
		}
		off += subLen
	}
	return out, nil
}

func fetchSteamCMWebSockets(ctx context.Context, client *http.Client) ([]string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, defaultSteamCMListEndpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", steamWebAPIUserAgent)
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("获取 Steam CM 节点列表失败: %w", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 256*1024))
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("Steam CM 列表 HTTP %d: %s", resp.StatusCode, trimBody(raw))
	}
	var parsed struct {
		Response struct {
			Success    bool `json:"success"`
			ServerList []struct {
				Endpoint string `json:"endpoint"`
				Type     string `json:"type"`
			} `json:"serverlist"`
		} `json:"response"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil, fmt.Errorf("解析 Steam CM 列表失败: %w", err)
	}
	var endpoints []string
	for _, s := range parsed.Response.ServerList {
		if s.Endpoint != "" && strings.EqualFold(s.Type, "websockets") {
			endpoints = append(endpoints, s.Endpoint)
		}
	}
	if len(endpoints) == 0 {
		return nil, errors.New("Steam CM WebSocket 节点列表为空")
	}
	return endpoints, nil
}

// buildSteamWebApiAuthTicket 严格按 SteamKit2 SteamAuthTicket.BuildAuthTicket 构造 52 字节 WebApi 认证段。
func buildSteamWebApiAuthTicket(gcToken []byte) []byte {
	const sessionSize uint32 = 24
	buf := make([]byte, 4+len(gcToken)+4+int(sessionSize))
	off := 0
	binary.LittleEndian.PutUint32(buf[off:], uint32(len(gcToken)))
	off += 4
	copy(buf[off:], gcToken)
	off += len(gcToken)
	binary.LittleEndian.PutUint32(buf[off:], sessionSize)
	off += 4
	binary.LittleEndian.PutUint32(buf[off:], 1) // unknown, always 1
	off += 4
	binary.LittleEndian.PutUint32(buf[off:], steamTicketTypeWebAPI) // WebApiTicket = 5
	off += 4
	_, _ = rand.Read(buf[off : off+8]) // random public/private IPv4
	off += 8
	binary.LittleEndian.PutUint32(buf[off:], uint32(time.Now().UnixMilli()))
	off += 4
	binary.LittleEndian.PutUint32(buf[off:], atomic.AddUint32(&steamTicketSeq, 1))
	return buf
}

// combineSteamWebApiTicket 拼接 authTicket + uint32LE(len(appTicket)) + appTicket（对应 GetTicketForWebApiResponse_t 有效长度）。
func combineSteamWebApiTicket(authTicket, appTicket []byte) []byte {
	out := make([]byte, len(authTicket)+4+len(appTicket))
	copy(out, authTicket)
	binary.LittleEndian.PutUint32(out[len(authTicket):], uint32(len(appTicket)))
	copy(out[len(authTicket)+4:], appTicket)
	return out
}

// FetchSteamWebApiTicket 使用长效 refresh_token 直连 Steam CM WebSocket 签发 Sky (AppID 2325290) 的 WebApi 票据。
func FetchSteamWebApiTicket(ctx context.Context, sess SteamSessionToken, proxyURL string) (*Credential, SteamSessionToken, error) {
	if strings.TrimSpace(sess.AccountName) == "" || strings.TrimSpace(sess.RefreshToken) == "" {
		return nil, sess, errors.New("Steam 协议会话缺少 account_name 或 refresh_token")
	}
	httpClient, err := newSteamHTTPClient(proxyURL, 15*time.Second)
	if err != nil {
		return nil, sess, err
	}
	endpoints, err := fetchSteamCMWebSockets(ctx, httpClient)
	if err != nil {
		return nil, sess, err
	}

	var lastErr error
	maxTry := len(endpoints)
	if maxTry > 3 {
		maxTry = 3
	}
	for i := 0; i < maxTry; i++ {
		ep := endpoints[i]
		cred, updated, err := fetchSteamWebApiTicketFromCM(ctx, ep, sess, proxyURL)
		if err == nil {
			return cred, updated, nil
		}
		lastErr = err
		win.Logf("[auth-steam-cm] CM 节点 %s 取票失败(%d/%d): %v", ep, i+1, maxTry, err)
		if errors.Is(err, errSteamTokenExpired) || ctx.Err() != nil {
			break
		}
	}
	return nil, sess, lastErr
}

var errSteamTokenExpired = errors.New("Steam 长期登录态已过期，请重新扫码登录")

func fetchSteamWebApiTicketFromCM(ctx context.Context, endpoint string, sess SteamSessionToken, proxyURL string) (*Credential, SteamSessionToken, error) {
	runCtx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()

	ws, err := dialSteamWSS(runCtx, "wss://"+endpoint+"/cmsocket/", proxyURL)
	if err != nil {
		return nil, sess, err
	}
	defer func() { _ = ws.Close() }()

	if dl, ok := runCtx.Deadline(); ok {
		_ = ws.SetDeadline(dl)
	}

	// 随机 LoginID，避免与本机正在运行的 Steam 桌面客户端冲突顶号。
	var randBytes [4]byte
	_, _ = rand.Read(randBytes[:])
	loginID := binary.LittleEndian.Uint32(randBytes[:])
	if loginID == 0 {
		loginID = 0x13572468
	}

	var logon pbBuf
	logon.writeUint32(1, steamLogonProto)
	logon.writeUint32(2, loginID)
	logon.writeUint32(5, 1771)
	logon.writeString(6, "english")
	logon.writeUint32(7, steamOSTypeWin10)
	logon.writeString(50, sess.AccountName)
	logon.writeString(96, "SkyLauncher")
	logon.writeBool(102, true)
	logon.writeString(108, sess.RefreshToken)

	if err := ws.WriteBinary(packCMProto(steamEMsgClientLogon, cmHeader{SteamID: steamPlaceholder}, logon.bytes())); err != nil {
		return nil, sess, fmt.Errorf("发送 Steam ClientLogon 失败: %w", err)
	}

	var (
		steamID         = sess.SteamID64
		clientSessionID int32
		personaName     = sess.PersonaName
		gcTokens        [][]byte
		appTicket       []byte
		loggedIn        bool
		requestedApp    bool
		requestedFree   bool
		sentAuthList    bool
		wantCRC         uint32
		authTicket      []byte
		jobSeq          uint64 = 1
	)
	nextJob := func() uint64 {
		jobSeq++
		return jobSeq
	}

	sendAppOwnership := func() error {
		var req pbBuf
		req.writeUint32(1, steamSkyAppID)
		return ws.WriteBinary(packCMProto(steamEMsgClientGetAppOwnership, cmHeader{
			SteamID:         steamID,
			ClientSessionID: clientSessionID,
			JobIDSource:     nextJob(),
		}, req.bytes()))
	}

	trySendAuthList := func() error {
		if sentAuthList || len(appTicket) == 0 || len(gcTokens) == 0 {
			return nil
		}
		tok := gcTokens[0]
		gcTokens = gcTokens[1:]
		authTicket = buildSteamWebApiAuthTicket(tok)
		wantCRC = crc32.ChecksumIEEE(authTicket)

		// CMsgAuthTicket: gameid(4)=2325290, ticket_crc(6)=crc, ticket(7)=authTicket
		// Sky.exe 调用 GetAuthTicketForWebApi(NULL)，因此不设置 server_secret(8)。
		var item pbBuf
		item.writeFixed64(4, uint64(steamSkyAppID))
		item.writeUint32(6, wantCRC)
		item.writeBytes(7, authTicket)

		var list pbBuf
		list.writeUint32(1, uint32(len(gcTokens)))
		list.writeBytes(4, item.bytes())
		list.writeUint32(5, steamSkyAppID)

		if err := ws.WriteBinary(packCMProto(steamEMsgClientAuthList, cmHeader{
			SteamID:         steamID,
			ClientSessionID: clientSessionID,
			JobIDSource:     nextJob(),
		}, list.bytes())); err != nil {
			return fmt.Errorf("发送 ClientAuthList 失败: %w", err)
		}
		sentAuthList = true
		return nil
	}

	for {
		raw, err := ws.ReadBinary()
		if err != nil {
			if sentAuthList && len(authTicket) > 0 && len(appTicket) > 0 {
				break
			}
			return nil, sess, fmt.Errorf("读取 Steam CM 消息失败: %w", err)
		}
		pkts, err := unpackCMFrame(raw)
		if err != nil {
			continue
		}
		for _, pkt := range pkts {
			switch pkt.EMsg {
			case steamEMsgClientLogOnResponse:
				eresult := int32(2)
				if fs, err := pbParse(pkt.Body); err == nil {
					for _, f := range fs {
						if f.Num == 1 {
							eresult = int32(f.Varint)
						}
					}
				}
				if eresult != 1 {
					// 5=InvalidPassword, 18=Expired, 63=AccountLogonDenied, 88=InvalidLoginAuthCode
					if eresult == 5 || eresult == 18 || eresult == 63 || eresult == 88 {
						return nil, sess, fmt.Errorf("%w (EResult=%d)", errSteamTokenExpired, eresult)
					}
					return nil, sess, fmt.Errorf("Steam CM 登录失败 (EResult=%d)", eresult)
				}
				loggedIn = true
				if pkt.Header.SteamID != 0 {
					steamID = pkt.Header.SteamID
				}
				clientSessionID = pkt.Header.ClientSessionID
				if !requestedApp {
					requestedApp = true
					if err := sendAppOwnership(); err != nil {
						return nil, sess, fmt.Errorf("请求 AppOwnershipTicket 失败: %w", err)
					}
				}

			case steamEMsgClientAccountInfo:
				if fs, err := pbParse(pkt.Body); err == nil {
					for _, f := range fs {
						if f.Num == 1 && len(f.Bytes) > 0 {
							personaName = string(f.Bytes)
						}
					}
				}

			case steamEMsgClientGameConnectTokens:
				if fs, err := pbParse(pkt.Body); err == nil {
					for _, f := range fs {
						if f.Num == 2 && len(f.Bytes) > 0 {
							cp := make([]byte, len(f.Bytes))
							copy(cp, f.Bytes)
							gcTokens = append(gcTokens, cp)
						}
					}
				}
				if loggedIn {
					if err := trySendAuthList(); err != nil {
						return nil, sess, err
					}
				}

			case steamEMsgClientGetAppOwnershipResp:
				eresult := uint32(2)
				var tk []byte
				if fs, err := pbParse(pkt.Body); err == nil {
					for _, f := range fs {
						switch f.Num {
						case 1:
							eresult = uint32(f.Varint)
						case 3:
							tk = f.Bytes
						}
					}
				}
				if eresult != 1 || len(tk) == 0 {
					if !requestedFree {
						// 若该 Steam 账号尚未入库免费版光遇（2325290），自动请求一次免费许可再重试取票（CMsgClientRequestFreeLicense.appids = field 2）。
						requestedFree = true
						var fl pbBuf
						fl.writeUint32(2, steamSkyAppID)
						_ = ws.WriteBinary(packCMProto(steamEMsgClientRequestFreeLicense, cmHeader{
							SteamID:         steamID,
							ClientSessionID: clientSessionID,
							JobIDSource:     nextJob(),
						}, fl.bytes()))
						continue
					}
					return nil, sess, fmt.Errorf("获取光遇(2325290)应用所有权票据失败 (EResult=%d)", eresult)
				}
				appTicket = append([]byte(nil), tk...)
				if err := trySendAuthList(); err != nil {
					return nil, sess, err
				}

			case steamEMsgClientRequestFreeLicResp:
				var flRes uint32
				if fs, err := pbParse(pkt.Body); err == nil {
					for _, f := range fs {
						if f.Num == 1 {
							flRes = uint32(f.Varint)
						}
					}
				}
				win.Logf("[auth-steam-cm] 自动申请免费版光遇(2325290)许可响应 EResult=%d", flRes)
				time.Sleep(300 * time.Millisecond)
				if err := sendAppOwnership(); err != nil {
					return nil, sess, fmt.Errorf("免费入库后重试获取应用票据失败: %w", err)
				}

			case steamEMsgClientAuthListAck:
				if !sentAuthList {
					continue
				}
				acked := false
				if fs, err := pbParse(pkt.Body); err == nil {
					for _, f := range fs {
						if f.Num == 1 {
							if f.WireType == 0 && uint32(f.Varint) == wantCRC {
								acked = true
							} else if f.WireType == 2 {
								for _, v := range pbDecodePackedUint32(f.Bytes) {
									if v == wantCRC {
										acked = true
									}
								}
							}
						}
					}
				}
				if acked {
					goto done
				}
			}
		}
	}

done:
	if steamID == 0 || len(authTicket) == 0 || len(appTicket) == 0 {
		return nil, sess, errors.New("Steam CM 未返回完整 WebApi 票据")
	}
	combined := combineSteamWebApiTicket(authTicket, appTicket)
	alias := strings.TrimSpace(personaName)
	if alias == "" {
		alias = sess.AccountName
	}
	updated := sess
	updated.SteamID64 = steamID
	updated.PersonaName = alias

	// Steam WebApi 票据生命周期较短且可能单次消耗，设置较短缓存过期时间并在下次启动时由 refresh_token 静默重签。
	cred := &Credential{
		Channel:   ChannelSteam,
		PlayerID:  strconv.FormatUint(steamID, 10),
		Alias:     alias,
		Token:     hex.EncodeToString(combined),
		ExpiresAt: time.Now().Add(3 * time.Minute),
		AuthRoute: RouteProtocol,
	}
	win.Logf("[auth-steam-cm] 签发 WebApi 票据成功 endpoint=%s ticketLen=%d", endpoint, len(combined))
	return cred, updated, nil
}
