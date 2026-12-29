// @summary Windows 系统代理注册表格式解析单元测试
package win

import "testing"

func TestParseWindowsProxyServer(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"", ""},
		{"127.0.0.1:7890", "http://127.0.0.1:7890"},
		{"http://127.0.0.1:7897", "http://127.0.0.1:7897"},
		{"socks5://127.0.0.1:1080", "socks5://127.0.0.1:1080"},
		{"http=127.0.0.1:7890;https=127.0.0.1:7891", "http://127.0.0.1:7891"},
		{"http=127.0.0.1:7890;socks=127.0.0.1:7891", "http://127.0.0.1:7890"},
		{"socks=127.0.0.1:1080", "socks5://127.0.0.1:1080"},
	}
	for _, tc := range cases {
		if got := parseWindowsProxyServer(tc.in); got != tc.want {
			t.Fatalf("parseWindowsProxyServer(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}
