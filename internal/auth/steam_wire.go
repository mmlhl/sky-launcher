// @summary 纯 Go 极简 Protobuf 编解码器与支持 HTTP/SOCKS5 代理的 RFC 6455 WSS 客户端
package auth

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha1"
	"crypto/tls"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"sky-launcher/internal/netdns"
)

// ---------- 极简 Protobuf Wire 编解码（零第三方依赖） ----------

type pbBuf struct {
	b []byte
}

func (p *pbBuf) bytes() []byte { return p.b }

func (p *pbBuf) appendVarint(v uint64) {
	var tmp [10]byte
	n := binary.PutUvarint(tmp[:], v)
	p.b = append(p.b, tmp[:n]...)
}

func (p *pbBuf) writeTag(fieldNum uint32, wireType byte) {
	p.appendVarint(uint64(fieldNum)<<3 | uint64(wireType))
}

func (p *pbBuf) writeUint32(fieldNum uint32, v uint32) {
	p.writeTag(fieldNum, 0)
	p.appendVarint(uint64(v))
}

func (p *pbBuf) writeInt32(fieldNum uint32, v int32) {
	p.writeTag(fieldNum, 0)
	p.appendVarint(uint64(int64(v)))
}

func (p *pbBuf) writeBool(fieldNum uint32, v bool) {
	p.writeTag(fieldNum, 0)
	if v {
		p.b = append(p.b, 1)
	} else {
		p.b = append(p.b, 0)
	}
}

func (p *pbBuf) writeFixed64(fieldNum uint32, v uint64) {
	p.writeTag(fieldNum, 1)
	var tmp [8]byte
	binary.LittleEndian.PutUint64(tmp[:], v)
	p.b = append(p.b, tmp[:]...)
}

func (p *pbBuf) writeBytes(fieldNum uint32, v []byte) {
	p.writeTag(fieldNum, 2)
	p.appendVarint(uint64(len(v)))
	p.b = append(p.b, v...)
}

func (p *pbBuf) writeString(fieldNum uint32, s string) {
	p.writeBytes(fieldNum, []byte(s))
}

type pbField struct {
	Num      uint32
	WireType byte
	Varint   uint64
	Fixed64  uint64
	Fixed32  uint32
	Bytes    []byte
}

func pbParse(data []byte) ([]pbField, error) {
	var out []pbField
	i := 0
	for i < len(data) {
		tag, n := binary.Uvarint(data[i:])
		if n <= 0 {
			return nil, errors.New("protobuf: invalid tag varint")
		}
		i += n
		num := uint32(tag >> 3)
		wt := byte(tag & 7)
		f := pbField{Num: num, WireType: wt}
		switch wt {
		case 0:
			v, m := binary.Uvarint(data[i:])
			if m <= 0 {
				return nil, errors.New("protobuf: invalid varint value")
			}
			f.Varint = v
			i += m
		case 1:
			if i+8 > len(data) {
				return nil, io.ErrUnexpectedEOF
			}
			f.Fixed64 = binary.LittleEndian.Uint64(data[i : i+8])
			i += 8
		case 2:
			ln, m := binary.Uvarint(data[i:])
			if m <= 0 {
				return nil, errors.New("protobuf: invalid length")
			}
			i += m
			if ln > uint64(len(data)-i) {
				return nil, io.ErrUnexpectedEOF
			}
			f.Bytes = data[i : i+int(ln)]
			i += int(ln)
		case 5:
			if i+4 > len(data) {
				return nil, io.ErrUnexpectedEOF
			}
			f.Fixed32 = binary.LittleEndian.Uint32(data[i : i+4])
			i += 4
		default:
			return nil, fmt.Errorf("protobuf: unsupported wire type %d", wt)
		}
		out = append(out, f)
	}
	return out, nil
}

func pbDecodePackedUint32(raw []byte) []uint32 {
	var out []uint32
	i := 0
	for i < len(raw) {
		v, n := binary.Uvarint(raw[i:])
		if n <= 0 {
			break
		}
		out = append(out, uint32(v))
		i += n
	}
	return out
}

// ---------- 极简 RFC 6455 WSS 客户端（支持系统/显式 HTTP CONNECT & SOCKS5 代理） ----------

const (
	wsOpCont   = 0x0
	wsOpText   = 0x1
	wsOpBinary = 0x2
	wsOpClose  = 0x8
	wsOpPing   = 0x9
	wsOpPong   = 0xA
)

type steamWSConn struct {
	conn net.Conn
	br   *bufio.Reader
}

func dialSteamWSS(ctx context.Context, rawURL, proxyURL string) (*steamWSConn, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, err
	}
	host := u.Hostname()
	port := u.Port()
	if port == "" {
		port = "443"
	}
	targetAddr := net.JoinHostPort(host, port)

	resolvedProxy, err := resolveWSProxy(u, proxyURL)
	if err != nil {
		return nil, err
	}

	var rawConn net.Conn
	if resolvedProxy != nil {
		rawConn, err = dialViaProxy(ctx, resolvedProxy, targetAddr)
	} else {
		rawConn, err = dialDirectNetDNS(ctx, host, port)
	}
	if err != nil {
		return nil, err
	}

	tlsConn := tls.Client(rawConn, &tls.Config{
		ServerName: host,
		MinVersion: tls.VersionTLS12,
	})
	if dl, ok := ctx.Deadline(); ok {
		_ = tlsConn.SetDeadline(dl)
	} else {
		_ = tlsConn.SetDeadline(time.Now().Add(15 * time.Second))
	}
	if err := tlsConn.HandshakeContext(ctx); err != nil {
		_ = rawConn.Close()
		return nil, fmt.Errorf("WSS TLS 握手失败: %w", err)
	}

	var keyRaw [16]byte
	_, _ = rand.Read(keyRaw[:])
	secKey := base64.StdEncoding.EncodeToString(keyRaw[:])

	path := u.RequestURI()
	if path == "" {
		path = "/"
	}
	var reqBuf bytes.Buffer
	fmt.Fprintf(&reqBuf, "GET %s HTTP/1.1\r\n", path)
	fmt.Fprintf(&reqBuf, "Host: %s\r\n", u.Host)
	reqBuf.WriteString("Upgrade: websocket\r\n")
	reqBuf.WriteString("Connection: Upgrade\r\n")
	fmt.Fprintf(&reqBuf, "Sec-WebSocket-Key: %s\r\n", secKey)
	reqBuf.WriteString("Sec-WebSocket-Version: 13\r\n")
	reqBuf.WriteString("Origin: https://steamcommunity.com\r\n")
	reqBuf.WriteString("User-Agent: Valve/Steam HTTP Client 1.0\r\n\r\n")

	if _, err := tlsConn.Write(reqBuf.Bytes()); err != nil {
		_ = tlsConn.Close()
		return nil, fmt.Errorf("发送 WSS 升级请求失败: %w", err)
	}

	br := bufio.NewReaderSize(tlsConn, 64*1024)
	resp, err := http.ReadResponse(br, &http.Request{Method: http.MethodGet})
	if err != nil {
		_ = tlsConn.Close()
		return nil, fmt.Errorf("读取 WSS 握手响应失败: %w", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusSwitchingProtocols {
		_ = tlsConn.Close()
		return nil, fmt.Errorf("WSS 握手被拒绝: HTTP %d", resp.StatusCode)
	}
	h := sha1.Sum([]byte(secKey + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"))
	wantAccept := base64.StdEncoding.EncodeToString(h[:])
	if !strings.EqualFold(strings.TrimSpace(resp.Header.Get("Sec-WebSocket-Accept")), wantAccept) {
		_ = tlsConn.Close()
		return nil, errors.New("WSS Sec-WebSocket-Accept 校验失败")
	}

	_ = tlsConn.SetDeadline(time.Time{})
	return &steamWSConn{conn: tlsConn, br: br}, nil
}

func resolveWSProxy(target *url.URL, explicit string) (*url.URL, error) {
	explicit = strings.TrimSpace(explicit)
	if explicit != "" {
		if !strings.Contains(explicit, "://") {
			explicit = "http://" + explicit
		}
		return url.Parse(explicit)
	}
	probe := &http.Request{URL: &url.URL{Scheme: "https", Host: target.Host, Path: target.Path}}
	return http.ProxyFromEnvironment(probe)
}

func dialDirectNetDNS(ctx context.Context, host, port string) (net.Conn, error) {
	d := &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}
	ips, err := netdns.LookupHost(ctx, host)
	if err == nil && len(ips) > 0 {
		var lastErr error
		for _, ip := range ips {
			c, dErr := d.DialContext(ctx, "tcp", net.JoinHostPort(ip, port))
			if dErr == nil {
				return c, nil
			}
			lastErr = dErr
		}
		if lastErr != nil {
			return nil, lastErr
		}
	}
	return d.DialContext(ctx, "tcp", net.JoinHostPort(host, port))
}

func dialViaProxy(ctx context.Context, proxyURL *url.URL, targetAddr string) (net.Conn, error) {
	d := &net.Dialer{Timeout: 10 * time.Second}
	pHost := proxyURL.Hostname()
	pPort := proxyURL.Port()
	if pPort == "" {
		if strings.HasPrefix(strings.ToLower(proxyURL.Scheme), "socks") {
			pPort = "1080"
		} else {
			pPort = "8080"
		}
	}
	conn, err := d.DialContext(ctx, "tcp", net.JoinHostPort(pHost, pPort))
	if err != nil {
		return nil, fmt.Errorf("连接代理失败: %w", err)
	}
	if dl, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(dl)
	} else {
		_ = conn.SetDeadline(time.Now().Add(12 * time.Second))
	}

	scheme := strings.ToLower(proxyURL.Scheme)
	if scheme == "socks5" || scheme == "socks5h" {
		if err := handshakeSOCKS5(conn, proxyURL, targetAddr); err != nil {
			_ = conn.Close()
			return nil, err
		}
		_ = conn.SetDeadline(time.Time{})
		return conn, nil
	}

	// HTTP CONNECT 隧道
	var buf bytes.Buffer
	fmt.Fprintf(&buf, "CONNECT %s HTTP/1.1\r\nHost: %s\r\n", targetAddr, targetAddr)
	if proxyURL.User != nil {
		pass, _ := proxyURL.User.Password()
		cred := base64.StdEncoding.EncodeToString([]byte(proxyURL.User.Username() + ":" + pass))
		fmt.Fprintf(&buf, "Proxy-Authorization: Basic %s\r\n", cred)
	}
	buf.WriteString("\r\n")
	if _, err := conn.Write(buf.Bytes()); err != nil {
		_ = conn.Close()
		return nil, err
	}
	br := bufio.NewReader(conn)
	resp, err := http.ReadResponse(br, &http.Request{Method: http.MethodConnect})
	if err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("读取代理 CONNECT 响应失败: %w", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		_ = conn.Close()
		return nil, fmt.Errorf("代理 CONNECT 拒绝: HTTP %d", resp.StatusCode)
	}
	_ = conn.SetDeadline(time.Time{})
	return conn, nil
}

func handshakeSOCKS5(conn net.Conn, proxyURL *url.URL, targetAddr string) error {
	host, portStr, err := net.SplitHostPort(targetAddr)
	if err != nil {
		return err
	}
	portNum, err := strconv.Atoi(portStr)
	if err != nil || portNum <= 0 || portNum > 65535 {
		return fmt.Errorf("无效目标端口: %s", portStr)
	}

	hasAuth := proxyURL.User != nil && proxyURL.User.Username() != ""
	if hasAuth {
		_, err = conn.Write([]byte{0x05, 0x02, 0x00, 0x02})
	} else {
		_, err = conn.Write([]byte{0x05, 0x01, 0x00})
	}
	if err != nil {
		return err
	}
	var greet [2]byte
	if _, err := io.ReadFull(conn, greet[:]); err != nil {
		return err
	}
	if greet[0] != 0x05 {
		return errors.New("SOCKS5 版本异常")
	}
	if greet[1] == 0x02 {
		if !hasAuth {
			return errors.New("SOCKS5 代理需要鉴权")
		}
		user := proxyURL.User.Username()
		pass, _ := proxyURL.User.Password()
		req := make([]byte, 0, 3+len(user)+len(pass))
		req = append(req, 0x01, byte(len(user)))
		req = append(req, user...)
		req = append(req, byte(len(pass)))
		req = append(req, pass...)
		if _, err := conn.Write(req); err != nil {
			return err
		}
		var aresp [2]byte
		if _, err := io.ReadFull(conn, aresp[:]); err != nil {
			return err
		}
		if aresp[1] != 0x00 {
			return errors.New("SOCKS5 鉴权失败")
		}
	} else if greet[1] != 0x00 {
		return fmt.Errorf("SOCKS5 不支持的鉴权方式: 0x%02x", greet[1])
	}

	// CONNECT 请求（域名模式 ATYP=0x03）
	if len(host) > 255 {
		return errors.New("SOCKS5 主机名过长")
	}
	creq := make([]byte, 0, 7+len(host))
	creq = append(creq, 0x05, 0x01, 0x00, 0x03, byte(len(host)))
	creq = append(creq, host...)
	creq = append(creq, byte(portNum>>8), byte(portNum))
	if _, err := conn.Write(creq); err != nil {
		return err
	}
	var hdr [4]byte
	if _, err := io.ReadFull(conn, hdr[:]); err != nil {
		return err
	}
	if hdr[1] != 0x00 {
		return fmt.Errorf("SOCKS5 CONNECT 失败: code=%d", hdr[1])
	}
	switch hdr[3] {
	case 0x01:
		var skip [6]byte
		_, err = io.ReadFull(conn, skip[:])
	case 0x03:
		var ln [1]byte
		if _, err = io.ReadFull(conn, ln[:]); err == nil {
			skip := make([]byte, int(ln[0])+2)
			_, err = io.ReadFull(conn, skip)
		}
	case 0x04:
		var skip [18]byte
		_, err = io.ReadFull(conn, skip[:])
	default:
		err = errors.New("SOCKS5 未知响应地址类型")
	}
	return err
}

func (c *steamWSConn) Close() error {
	if c == nil || c.conn == nil {
		return nil
	}
	_ = c.writeFrame(wsOpClose, nil)
	return c.conn.Close()
}

func (c *steamWSConn) SetDeadline(t time.Time) error {
	return c.conn.SetDeadline(t)
}

func (c *steamWSConn) WriteBinary(payload []byte) error {
	return c.writeFrame(wsOpBinary, payload)
}

func (c *steamWSConn) writeFrame(opcode byte, payload []byte) error {
	var hdr [14]byte
	hdr[0] = 0x80 | (opcode & 0x0F)
	n := 2
	plen := len(payload)
	switch {
	case plen < 126:
		hdr[1] = 0x80 | byte(plen)
	case plen <= 0xFFFF:
		hdr[1] = 0x80 | 126
		binary.BigEndian.PutUint16(hdr[2:4], uint16(plen))
		n = 4
	default:
		hdr[1] = 0x80 | 127
		binary.BigEndian.PutUint64(hdr[2:10], uint64(plen))
		n = 10
	}
	var mask [4]byte
	_, _ = rand.Read(mask[:])
	copy(hdr[n:n+4], mask[:])
	n += 4

	frame := make([]byte, n+plen)
	copy(frame[:n], hdr[:n])
	for i := 0; i < plen; i++ {
		frame[n+i] = payload[i] ^ mask[i&3]
	}
	_, err := c.conn.Write(frame)
	return err
}

func (c *steamWSConn) ReadBinary() ([]byte, error) {
	var assembled bytes.Buffer
	inFrag := false
	for {
		var hdr [2]byte
		if _, err := io.ReadFull(c.br, hdr[:]); err != nil {
			return nil, err
		}
		fin := (hdr[0] & 0x80) != 0
		op := hdr[0] & 0x0F
		masked := (hdr[1] & 0x80) != 0
		plen := uint64(hdr[1] & 0x7F)
		switch plen {
		case 126:
			var ext [2]byte
			if _, err := io.ReadFull(c.br, ext[:]); err != nil {
				return nil, err
			}
			plen = uint64(binary.BigEndian.Uint16(ext[:]))
		case 127:
			var ext [8]byte
			if _, err := io.ReadFull(c.br, ext[:]); err != nil {
				return nil, err
			}
			plen = binary.BigEndian.Uint64(ext[:])
		}
		if plen > 16<<20 {
			return nil, errors.New("WSS 帧超出大小限制")
		}
		var mask [4]byte
		if masked {
			if _, err := io.ReadFull(c.br, mask[:]); err != nil {
				return nil, err
			}
		}
		data := make([]byte, int(plen))
		if plen > 0 {
			if _, err := io.ReadFull(c.br, data); err != nil {
				return nil, err
			}
			if masked {
				for i := range data {
					data[i] ^= mask[i&3]
				}
			}
		}

		switch op {
		case wsOpPing:
			_ = c.writeFrame(wsOpPong, data)
			continue
		case wsOpPong:
			continue
		case wsOpClose:
			return nil, io.EOF
		case wsOpBinary, wsOpText:
			if fin && !inFrag {
				return data, nil
			}
			assembled.Reset()
			assembled.Write(data)
			inFrag = true
			if fin {
				return assembled.Bytes(), nil
			}
		case wsOpCont:
			assembled.Write(data)
			if fin {
				return assembled.Bytes(), nil
			}
		}
	}
}
