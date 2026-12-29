// @summary TGC 国际服官方登录档案解析、PE 哈希提取、设备密钥签名与 JWT 过期时间解析
package auth

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"debug/pe"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"sky-launcher/internal/netdns"
)

const (
	tgcZeroUUID         = "00000000-0000-0000-0000-000000000000"
	skyAnimDefsNeedle   = "Data/Resources/AnimDefs.lua\x00"
	skyResourcePrefix   = "Data/Resources/"
	skyHashTableMaxSize = 40
	skyHashTableMinSize = 35
)

// ExternalLink 表示 TGC 账号下已绑定的外部登录渠道信息。
type ExternalLink struct {
	Channel  Channel `json:"channel"`
	PlayerID string  `json:"player_id"`
	Alias    string  `json:"alias,omitempty"`
}

// TgcProfile 表示通过 TGC 官方接口解析出的账号档案与绑定渠道列表。
type TgcProfile struct {
	TgcUUID     string         `json:"tgc_uuid"`
	WhenCreated int64          `json:"when_created,omitempty"`
	Links       []ExternalLink `json:"links,omitempty"`
}

// AppInfo 表示从游戏目录 data/AppInfo.tgc 读取的应用构建元信息。
type AppInfo struct {
	Bundle    string
	Host      string
	Env       string
	Ver       string
	Build     string
	AccessKey string
}

type skyHashCacheKey struct {
	path    string
	modTime int64
	size    int64
}

var (
	skyHashCacheMu sync.Mutex
	skyHashCache   = make(map[skyHashCacheKey][]uint32)
)

// LoadAppInfo 读取并解析 <gameDir>/data/AppInfo.tgc 文件中的应用元信息。
func LoadAppInfo(gameDir string) (AppInfo, error) {
	if strings.TrimSpace(gameDir) == "" {
		return AppInfo{}, errors.New("游戏目录为空")
	}
	p := filepath.Join(gameDir, "data", "AppInfo.tgc")
	raw, err := os.ReadFile(p)
	if err != nil {
		return AppInfo{}, fmt.Errorf("读取 AppInfo.tgc 失败: %w", err)
	}
	normalized := strings.ReplaceAll(string(raw), "\r\n", "\n")
	normalized = strings.ReplaceAll(normalized, "\r", "\n")
	normalized = strings.TrimRight(normalized, "\n")
	lines := strings.Split(normalized, "\n")
	if len(lines) < 9 {
		return AppInfo{}, fmt.Errorf("AppInfo.tgc 行数不足: 期望至少 9 行，实际 %d 行", len(lines))
	}
	for i := range lines {
		lines[i] = strings.TrimSpace(lines[i])
	}
	info := AppInfo{
		Bundle:    lines[0],
		Host:      lines[1],
		Env:       lines[2],
		Ver:       lines[4],
		Build:     lines[5],
		AccessKey: lines[8],
	}
	if info.Host == "" {
		return AppInfo{}, errors.New("AppInfo.tgc 缺少 Host 字段")
	}
	return info, nil
}

type peSectionView struct {
	name    string
	startVA uint64
	endVA   uint64
	data    []byte
}

// ExtractSkyHashes 从 64 位 PE 文件中提取 40 项资源校验哈希，并按路径、修改时间与大小缓存结果。
func ExtractSkyHashes(exePath string) ([]uint32, error) {
	if strings.TrimSpace(exePath) == "" {
		return nil, errors.New("可执行文件路径为空")
	}
	absPath, err := filepath.Abs(exePath)
	if err != nil {
		absPath = exePath
	}
	st, err := os.Stat(absPath)
	if err != nil {
		return nil, fmt.Errorf("检查可执行文件信息失败: %w", err)
	}
	key := skyHashCacheKey{
		path:    absPath,
		modTime: st.ModTime().UnixNano(),
		size:    st.Size(),
	}

	skyHashCacheMu.Lock()
	if cached, ok := skyHashCache[key]; ok {
		out := append([]uint32(nil), cached...)
		skyHashCacheMu.Unlock()
		return out, nil
	}
	skyHashCacheMu.Unlock()

	hashes, err := parseSkyHashesFromPE(absPath)
	if err != nil {
		return nil, err
	}

	skyHashCacheMu.Lock()
	skyHashCache[key] = append([]uint32(nil), hashes...)
	skyHashCacheMu.Unlock()

	return hashes, nil
}

func parseSkyHashesFromPE(exePath string) ([]uint32, error) {
	f, err := pe.Open(exePath)
	if err != nil {
		return nil, fmt.Errorf("打开 PE 文件失败: %w", err)
	}
	defer f.Close()

	oh64, ok := f.OptionalHeader.(*pe.OptionalHeader64)
	if !ok {
		return nil, errors.New("仅支持 64 位 PE32+ 可执行文件")
	}
	imageBase := oh64.ImageBase

	views := make([]peSectionView, 0, len(f.Sections))
	for _, sec := range f.Sections {
		if sec.Size == 0 {
			continue
		}
		data, err := sec.Data()
		if err != nil || len(data) == 0 {
			continue
		}
		startVA := imageBase + uint64(sec.VirtualAddress)
		views = append(views, peSectionView{
			name:    sec.Name,
			startVA: startVA,
			endVA:   startVA + uint64(len(data)),
			data:    data,
		})
	}
	if len(views) == 0 {
		return nil, errors.New("PE 文件不包含有效节区数据")
	}

	hasResourcePrefixAtVA := func(va uint64) bool {
		for _, v := range views {
			if va >= v.startVA && va < v.endVA {
				off := va - v.startVA
				return bytes.HasPrefix(v.data[off:], []byte(skyResourcePrefix))
			}
		}
		return false
	}

	// 优先在 .rdata 节区检索指针表，未命中时再回退遍历全部节区。
	orderedViews := make([]peSectionView, 0, len(views))
	for _, v := range views {
		if v.name == ".rdata" {
			orderedViews = append(orderedViews, v)
		}
	}
	for _, v := range views {
		if v.name != ".rdata" {
			orderedViews = append(orderedViews, v)
		}
	}

	needleBytes := []byte(skyAnimDefsNeedle)
	var ptrNeedle [8]byte

	for _, strView := range views {
		cursor := 0
		for cursor < len(strView.data) {
			idx := bytes.Index(strView.data[cursor:], needleBytes)
			if idx < 0 {
				break
			}
			strOffset := cursor + idx
			cursor = strOffset + 1

			strVA := strView.startVA + uint64(strOffset)
			binary.LittleEndian.PutUint64(ptrNeedle[:], strVA)

			for _, tblView := range orderedViews {
				tCursor := 0
				for tCursor+16 <= len(tblView.data) {
					tIdx := bytes.Index(tblView.data[tCursor:], ptrNeedle[:])
					if tIdx < 0 {
						break
					}
					pos := tCursor + tIdx
					tCursor = pos + 1

					hashes := collectHashTable(tblView.data, pos, hasResourcePrefixAtVA)
					if len(hashes) >= skyHashTableMinSize {
						return hashes, nil
					}
				}
			}
		}
	}

	return nil, errors.New("未能在 PE 文件中定位有效的 Sky 资源哈希表")
}

func collectHashTable(data []byte, startPos int, isResourceVA func(uint64) bool) []uint32 {
	hashes := make([]uint32, 0, skyHashTableMaxSize)
	for i := 0; i < skyHashTableMaxSize; i++ {
		off := startPos + i*16
		if off+16 > len(data) {
			break
		}
		ptr := binary.LittleEndian.Uint64(data[off : off+8])
		if !isResourceVA(ptr) {
			break
		}
		val := binary.LittleEndian.Uint64(data[off+8 : off+16])
		hashes = append(hashes, uint32(val>>32))
	}
	return hashes
}

// SignDeviceKey 生成临时 P-256 设备密钥并对公钥与时间戳拼接摘要执行 ECDSA ASN.1 签名。
func SignDeviceKey() (pubB64 string, sigTS int64, sigB64 string, err error) {
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return "", 0, "", fmt.Errorf("生成 P-256 密钥失败: %w", err)
	}

	var compressed [33]byte
	if priv.PublicKey.Y.Bit(0) == 0 {
		compressed[0] = 0x02
	} else {
		compressed[0] = 0x03
	}
	priv.PublicKey.X.FillBytes(compressed[1:33])
	pubB64 = base64.StdEncoding.EncodeToString(compressed[:])

	sigTS = time.Now().Unix()
	digest := sha256.Sum256([]byte(fmt.Sprintf("%s%d", pubB64, sigTS)))
	sigBytes, err := ecdsa.SignASN1(rand.Reader, priv, digest[:])
	if err != nil {
		return "", 0, "", fmt.Errorf("签名设备密钥失败: %w", err)
	}
	sigB64 = base64.StdEncoding.EncodeToString(sigBytes)
	return pubB64, sigTS, sigB64, nil
}

// ResolveTgcProfile 调用 TGC 官方登录接口解析当前凭证对应的 TGC UUID 与已绑定外部渠道列表。
func ResolveTgcProfile(ctx context.Context, gameDir string, cred *Credential, proxyURL string) (*TgcProfile, error) {
	if cred == nil {
		return nil, errors.New("凭证为空")
	}
	info, err := LoadAppInfo(gameDir)
	if err != nil {
		return nil, err
	}
	hashes, err := ExtractSkyHashes(filepath.Join(gameDir, "Sky.exe"))
	if err != nil {
		return nil, err
	}
	endpoint := "https://" + info.Host + "/account/auth/login"
	return resolveTgcProfileWithEndpoint(ctx, endpoint, info, hashes, cred, proxyURL)
}

type tgcLoginRequest struct {
	Type                string                 `json:"type"`
	ExternalCredentials tgcExternalCredentials `json:"external_credentials"`
	User                string                 `json:"user"`
	Device              string                 `json:"device"`
	Key                 string                 `json:"key"`
	DeviceKey           string                 `json:"device_key"`
	SigTS               int64                  `json:"sig_ts"`
	Sig                 string                 `json:"sig"`
	Hashes              []uint32               `json:"hashes"`
	Integrity           bool                   `json:"integrity"`
	DeviceName          string                 `json:"device_name"`
	Production          bool                   `json:"production"`
}

type tgcExternalCredentials struct {
	ExternalAccountType string `json:"external_account_type"`
	PlayerID            string `json:"player_id"`
	Signature           string `json:"signature"`
	Alias               string `json:"alias"`
}

type tgcLoginResponse struct {
	AuthInfo struct {
		User string `json:"user"`
	} `json:"authinfo"`
	WhenCreated   int64 `json:"when_created"`
	ExternalLinks []struct {
		Type     string `json:"type"`
		PlayerID string `json:"player_id"`
		Alias    string `json:"alias"`
	} `json:"external_links"`
}

func resolveTgcProfileWithEndpoint(
	ctx context.Context,
	endpoint string,
	info AppInfo,
	hashes []uint32,
	cred *Credential,
	proxyURL string,
) (*TgcProfile, error) {
	if cred == nil {
		return nil, errors.New("凭证为空")
	}
	if cred.Channel == "" || cred.PlayerID == "" || cred.Token == "" {
		return nil, errors.New("凭证缺少渠道、PlayerID 或 Token")
	}

	pubB64, sigTS, sigB64, err := SignDeviceKey()
	if err != nil {
		return nil, err
	}

	sessionID, err := randomUUIDv4()
	if err != nil {
		return nil, fmt.Errorf("生成会话 ID 失败: %w", err)
	}

	payload := tgcLoginRequest{
		Type: string(cred.Channel),
		ExternalCredentials: tgcExternalCredentials{
			ExternalAccountType: string(cred.Channel),
			PlayerID:            cred.PlayerID,
			Signature:           cred.Token,
			Alias:               cred.Alias,
		},
		User:       tgcZeroUUID,
		Device:     tgcZeroUUID,
		Key:        strings.Repeat("0", 64),
		DeviceKey:  pubB64,
		SigTS:      sigTS,
		Sig:        sigB64,
		Hashes:     hashes,
		Integrity:  true,
		DeviceName: "PC",
		Production: true,
	}

	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("序列化登录请求失败: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(bodyBytes))
	if err != nil {
		return nil, fmt.Errorf("构造登录请求失败: %w", err)
	}
	ua := fmt.Sprintf("Sky-%s-%s/%s.%s (PC; windows 10.0.19045; zh-Hans)", info.Env, info.Bundle, info.Ver, info.Build)
	req.Header.Set("User-Agent", ua)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Session-ID", sessionID)
	req.Header.Set("x-sky-build-access-key", info.AccessKey)

	transport := netdns.NewTransport()
	if strings.TrimSpace(proxyURL) != "" {
		rawProxy := strings.TrimSpace(proxyURL)
		if !strings.Contains(rawProxy, "://") {
			rawProxy = "http://" + rawProxy
		}
		u, err := url.Parse(rawProxy)
		if err != nil {
			return nil, fmt.Errorf("解析代理地址失败: %w", err)
		}
		transport.Proxy = http.ProxyURL(u)
	}
	client := &http.Client{
		Transport: transport,
		Timeout:   20 * time.Second,
	}

	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("请求 TGC 登录接口失败: %w", err)
	}
	defer resp.Body.Close()

	respBytes, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, fmt.Errorf("读取 TGC 登录响应失败: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("TGC 登录接口返回异常状态 %d: %s", resp.StatusCode, strings.TrimSpace(string(respBytes)))
	}

	var parsed tgcLoginResponse
	if err := json.Unmarshal(respBytes, &parsed); err != nil {
		return nil, fmt.Errorf("解析 TGC 登录响应失败: %w", err)
	}
	if strings.TrimSpace(parsed.AuthInfo.User) == "" {
		return nil, errors.New("TGC 登录响应缺少 authinfo.user")
	}

	profile := &TgcProfile{
		TgcUUID:     strings.TrimSpace(parsed.AuthInfo.User),
		WhenCreated: parsed.WhenCreated,
	}

	seen := make(map[Channel]bool, len(parsed.ExternalLinks))
	for _, rawLink := range parsed.ExternalLinks {
		ch, ok := normalizeExternalChannel(rawLink.Type)
		if !ok || seen[ch] {
			continue
		}
		seen[ch] = true
		profile.Links = append(profile.Links, ExternalLink{
			Channel:  ch,
			PlayerID: strings.TrimSpace(rawLink.PlayerID),
			Alias:    strings.TrimSpace(rawLink.Alias),
		})
	}

	return profile, nil
}

func normalizeExternalChannel(raw string) (Channel, bool) {
	trimmed := strings.TrimSpace(raw)
	switch strings.ToLower(trimmed) {
	case "", "local", "none":
		return "", false
	case "google":
		return ChannelGoogle, true
	case "apple":
		return ChannelApple, true
	case "facebook":
		return ChannelFacebook, true
	case "huawei":
		return ChannelHuawei, true
	case "nintendo":
		return ChannelNintendo, true
	case "sony":
		return ChannelSony, true
	case "twitch":
		return ChannelTwitch, true
	case "steam":
		return ChannelSteam, true
	default:
		return Channel(trimmed), true
	}
}

func randomUUIDv4() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16]), nil
}

// ParseJWTExpiry 从标准三段式 JWT 的 Payload 中解析 exp 过期时间戳。
func ParseJWTExpiry(token string) (time.Time, bool) {
	parts := strings.Split(strings.TrimSpace(token), ".")
	if len(parts) != 3 || parts[1] == "" {
		return time.Time{}, false
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return time.Time{}, false
	}
	var claims struct {
		Exp float64 `json:"exp"`
	}
	if err := json.Unmarshal(payload, &claims); err != nil || claims.Exp <= 0 {
		return time.Time{}, false
	}
	return time.Unix(int64(claims.Exp), 0), true
}
