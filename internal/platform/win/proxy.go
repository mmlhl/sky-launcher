// @summary 读取 Windows 系统代理（WinINet 注册表 ProxyEnable/ProxyServer）供纯 Go HTTP/WSS 客户端继承
package win

import (
	"strings"

	"golang.org/x/sys/windows/registry"
)

const internetSettingsRegPath = `Software\Microsoft\Windows\CurrentVersion\Internet Settings`

// SystemHTTPProxy 读取当前用户 Windows 系统代理配置（如 Clash / v2rayN 设置的 127.0.0.1:7890）。
// 若未开启系统代理或配置为空则返回空字符串。
func SystemHTTPProxy() string {
	k, err := registry.OpenKey(registry.CURRENT_USER, internetSettingsRegPath, registry.QUERY_VALUE)
	if err != nil {
		return ""
	}
	defer k.Close()

	enabled, _, err := k.GetIntegerValue("ProxyEnable")
	if err != nil || enabled == 0 {
		return ""
	}
	raw, _, err := k.GetStringValue("ProxyServer")
	if err != nil {
		return ""
	}
	return parseWindowsProxyServer(raw)
}

// parseWindowsProxyServer 兼容 "127.0.0.1:7890"、"http://..." 与 "http=...;https=...;socks=..." 三种 Windows 注册表格式。
func parseWindowsProxyServer(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if !strings.Contains(s, "=") {
		if strings.Contains(s, "://") {
			return s
		}
		return "http://" + s
	}

	entries := make(map[string]string)
	for _, part := range strings.Split(s, ";") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		k, v, ok := strings.Cut(part, "=")
		if !ok {
			continue
		}
		k = strings.ToLower(strings.TrimSpace(k))
		v = strings.TrimSpace(v)
		if k != "" && v != "" {
			entries[k] = v
		}
	}
	for _, scheme := range []string{"https", "http"} {
		if v := entries[scheme]; v != "" {
			if strings.Contains(v, "://") {
				return v
			}
			return "http://" + v
		}
	}
	if v := entries["socks"]; v != "" {
		if strings.Contains(v, "://") {
			return v
		}
		return "socks5://" + v
	}
	return ""
}
