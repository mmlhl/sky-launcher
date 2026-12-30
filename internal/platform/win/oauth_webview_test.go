// @summary OAuth WebView2 渠道窗口尺寸、脚本域名隔离与风控 Cookie 过滤单元测试
package win

import (
	"strings"
	"testing"
)

func TestOAuthFacebookAntiRiskGuards(t *testing.T) {
	if w, h := oauthWindowSize("Facebook"); w != 960 || h != 720 {
		t.Fatalf("Facebook 窗口应使用标准桌面尺寸 960x720，实际=%dx%d", w, h)
	}
	if w, h := oauthWindowSize("Google"); w != 430 || h != 760 {
		t.Fatalf("其他渠道应保持 430x760，实际=%dx%d", w, h)
	}
	for _, name := range []string{"_abck", "bm_sz", "wd", "presence", "dpr", "act", "m_pixel_ratio"} {
		if !isAntiBotCookie(name) {
			t.Errorf("风控/动态状态 Cookie %q 应被跳过持久化", name)
		}
	}
	if isAntiBotCookie("c_user") || isAntiBotCookie("CASTGC") {
		t.Errorf("正常登录会话 Cookie 不应被误判为风控 Cookie")
	}
	script := oauthInitScript("Facebook", false)
	if !strings.Contains(script, `location.hostname !== "live.radiance.thatgamecompany.com"`) {
		t.Fatalf("oauthInitScript 缺少 TGC 域名隔离守卫，可能向第三方登录页暴露 WebView2 桥接")
	}
	if strings.Contains(script, "/privacy/consent/gdp") {
		t.Fatalf("非静默模式不应注入 Facebook 自动确认脚本")
	}
	if strings.Contains(oauthInitScript("Google", true), "/privacy/consent/gdp") {
		t.Fatalf("非 Facebook 渠道静默模式不应注入 Facebook 自动确认脚本")
	}
	fbSilent := oauthInitScript("Facebook", true)
	if !strings.Contains(fbSilent, "/privacy/consent/gdp") || !strings.Contains(fbSilent, `input[type="password"]`) {
		t.Fatalf("Facebook 静默模式缺少授权确认自动继续逻辑或密码框安全守卫")
	}
}
