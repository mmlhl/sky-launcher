// @summary 验证双路线注册表能力声明及华为纯 HTTP 扫码、静默续期与取消生命周期
package auth

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func makeTestJWT(exp time.Time) string {
	hdr := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"HS256","typ":"JWT"}`))
	payloadRaw, _ := json.Marshal(map[string]any{
		"sub": "hw-player-001",
		"exp": exp.Unix(),
	})
	payload := base64.RawURLEncoding.EncodeToString(payloadRaw)
	sig := base64.RawURLEncoding.EncodeToString([]byte("mock-signature"))
	return hdr + "." + payload + "." + sig
}

func buildMockHWIDConfig(srvURL string) string {
	cfg := map[string]any{
		"localStorageID":     "ls-mock-1",
		"cookieVersion":      "cv-mock-1",
		"localHttpsAjaxPath": srvURL + "/CAS/IDM_W",
		"loginUrl":           srvURL + "/CAS/portal/login.html",
		"service":            srvURL + "/oauth2/v3/callback",
		"reqClientType":      "202",
		"loginChannel":       "90000000",
		"lang":               "zh-cn",
		"clientID":           "105091411",
		"state":              "Huawei",
		"scope":              "openid",
		"access_type":        "offline",
		"getqrContent":       srvURL + "/DimensionalCode/getqrInfo?version=40200&appID=com.huawei.hwidweb",
		"asyncURL":           srvURL + "/DimensionalCode/async?client_id=105091411",
	}
	raw, _ := json.Marshal(cfg)
	return url.QueryEscape(string(raw))
}

func TestProtocolRegistryCapabilities(t *testing.T) {
	webReg := NewRegistry()
	RegisterAllWebOAuth(webReg)

	protoReg := NewProtocolRegistry()
	RegisterDefaultProtocols(protoReg)

	caps := protoReg.Capabilities(webReg)
	if len(caps) != 8 {
		t.Fatalf("期望 8 个渠道能力声明，实际 %d: %+v", len(caps), caps)
	}

	seenHuawei := false
	seenSteam := false
	for _, capItem := range caps {
		switch capItem.Channel {
		case ChannelHuawei:
			seenHuawei = true
			if capItem.DefaultRoute != RouteProtocol {
				t.Fatalf("Huawei 默认路线应为 protocol，实际 %s", capItem.DefaultRoute)
			}
			if len(capItem.Routes) != 2 {
				t.Fatalf("Huawei 应同时包含 protocol 与 web 两条路线，实际 %+v", capItem.Routes)
			}
			r0, r1 := capItem.Routes[0], capItem.Routes[1]
			if r0.Route != RouteProtocol || r0.ProtocolKind != ProtocolQR || !r0.Recommended || !r0.Available {
				t.Fatalf("Huawei 协议路线描述异常: %+v", r0)
			}
			if r1.Route != RouteWeb || r1.Recommended || !r1.Available {
				t.Fatalf("Huawei 网页路线描述异常: %+v", r1)
			}
			continue
		case ChannelSteam:
			seenSteam = true
			if capItem.DefaultRoute != RouteProtocol {
				t.Fatalf("Steam 默认路线应为 protocol，实际 %s", capItem.DefaultRoute)
			}
			if len(capItem.Routes) != 1 {
				t.Fatalf("Steam 应仅包含 1 条 protocol 路线，实际 %+v", capItem.Routes)
			}
			r0 := capItem.Routes[0]
			if r0.Route != RouteProtocol || r0.ProtocolKind != ProtocolQR || !r0.Recommended || !r0.Available {
				t.Fatalf("Steam 协议路线描述异常: %+v", r0)
			}
			continue
		}

		if capItem.DefaultRoute != RouteWeb {
			t.Fatalf("渠道 %s 默认路线应为 web，实际 %s", capItem.Channel, capItem.DefaultRoute)
		}
		if len(capItem.Routes) != 1 {
			t.Fatalf("渠道 %s 应仅包含 web 路线，实际 %+v", capItem.Channel, capItem.Routes)
		}
		r := capItem.Routes[0]
		if r.Route != RouteWeb || !r.Recommended || !r.Available {
			t.Fatalf("渠道 %s 网页路线描述异常: %+v", capItem.Channel, r)
		}
	}
	if !seenHuawei {
		t.Fatal("能力清单缺少 Huawei 渠道")
	}
	if !seenSteam {
		t.Fatal("能力清单缺少 Steam 渠道")
	}
}

func TestHuaweiQRProtocolStartAndExchange(t *testing.T) {
	var asyncCalls atomic.Int32
	var authorizeConfirmCalled atomic.Bool
	jwtToken := makeTestJWT(time.Now().Add(2 * time.Hour))

	var srv *httptest.Server
	mux := http.NewServeMux()
	mux.HandleFunc("/oauth_signin", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = fmt.Fprintf(w, `<meta http-equiv="Refresh" content="0; URL=%s/oauth2/v3/authorize?client_id=105091411&response_type=code&scope=openid&state=Huawei">`, srv.URL)
	})
	mux.HandleFunc("/oauth2/v3/authorize", func(w http.ResponseWriter, r *http.Request) {
		http.SetCookie(w, &http.Cookie{Name: "oauth_sid", Value: "oa-cookie-1", Path: "/"})
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	})
	mux.HandleFunc("/oauth2/ajax/getLoginWay", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if r.Header.Get("interfaceVersion") != "v3" {
			http.Error(w, "missing interfaceVersion=v3", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"isSuccess": "true",
			"cVersion":  "cver-1",
			"loginInteractInfo": map[string]any{
				"cas": map[string]any{
					"casJsSdkInfo": map[string]any{
						"pageToken":    "pt-1",
						"pageTokenKey": "ptk-1",
						"hwidConfig":   buildMockHWIDConfig(srv.URL),
					},
				},
			},
		})
	})
	mux.HandleFunc("/DimensionalCode/getqrInfo", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(huaweiQRInfo{
			Content:          "https://hwid.example.invalid/qr?token=mock-qr-content",
			QrCode:           "qr-code-123",
			QrToken:          "qr-token-123",
			QrCodeCreateTime: strconv.FormatInt(time.Now().UnixMilli(), 10),
			ExpiredTime:      strconv.FormatInt(time.Now().Add(3*time.Minute).UnixMilli(), 10),
			SessionID:        "hw-sess-123",
			Version:          "40200",
		})
	})
	mux.HandleFunc("/DimensionalCode/async", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		n := asyncCalls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		switch n {
		case 1:
			_ = json.NewEncoder(w).Encode(map[string]any{"resultCode": huaweiQRCodeTimeout})
		case 2:
			_ = json.NewEncoder(w).Encode(map[string]any{"resultCode": huaweiQRCodeScanned})
		default:
			_ = json.NewEncoder(w).Encode(map[string]any{
				"resultCode":  huaweiQRCodeConfirmed,
				"userID":      "hw-uid-001",
				"code":        "scan-auth-code-1",
				"siteID":      "1",
				"accountType": "2",
				"userAccount": "hw_tester_001",
			})
		}
	})
	mux.HandleFunc("/CAS/IDM_W/ajaxHandler/codeRemoteLogin", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if err := r.ParseForm(); err != nil || r.Form.Get("code") != "scan-auth-code-1" || r.Form.Get("userID") != "hw-uid-001" {
			http.Error(w, "invalid codeRemoteLogin form", http.StatusBadRequest)
			return
		}
		http.SetCookie(w, &http.Cookie{Name: "CAS_SID", Value: "cas-cookie-1", Path: "/"})
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"callbackURL": srv.URL + "/oauth2/v3/cas_cb?ticket=cas-ticket-1",
		})
	})
	mux.HandleFunc("/oauth2/ajax/login", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		// 首次授权分支：不直接返回 code，而是返回 signatureInfo + scopeInfo 触发 authorizeConfirm
		_ = json.NewEncoder(w).Encode(map[string]any{
			"signatureInfo": map[string]any{
				"sign": "mock-sig-1",
				"uid":  "hw-uid-001",
			},
			"scopeInfo": map[string]any{
				"openid":  map[string]any{"desc": "OpenID"},
				"profile": map[string]any{"desc": "Profile"},
			},
		})
	})
	mux.HandleFunc("/oauth2/ajax/authorizeConfirm", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if r.Header.Get("interfaceVersion") != "v3" {
			http.Error(w, "missing interfaceVersion=v3", http.StatusBadRequest)
			return
		}
		if err := r.ParseForm(); err != nil || r.Form.Get("sign") != "mock-sig-1" || r.Form.Get("authorize_scope") == "" {
			http.Error(w, "invalid authorizeConfirm form", http.StatusBadRequest)
			return
		}
		authorizeConfirmCalled.Store(true)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"code": srv.URL + "/oauth_redirect?code=mock&state=Huawei",
		})
	})
	mux.HandleFunc("/oauth_redirect", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id":    "hw-player-001",
			"alias": "HuaweiTester",
			"token": jwtToken,
		})
	})

	srv = httptest.NewServer(mux)
	defer srv.Close()

	prov := &HuaweiQRProtocolProvider{signInURL: srv.URL + "/oauth_signin"}
	sess, err := prov.Start(context.Background(), AcquireOptions{})
	if err != nil {
		t.Fatalf("Start 失败: %v", err)
	}
	defer sess.Cancel()

	initSt := sess.State()
	if !strings.HasPrefix(initSt.QRDataURL, "data:image/png;base64,") || len(initSt.QRDataURL) <= len("data:image/png;base64,") {
		t.Fatalf("Start 未返回有效 PNG 二维码 DataURL: %q", initSt.QRDataURL)
	}
	if initSt.Status != ProtocolStatusWaiting || initSt.Step != 1 {
		t.Fatalf("初始状态异常: %+v", initSt)
	}

	var finalSt ProtocolState
	sawScanned := false
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		st := sess.State()
		if st.Status == ProtocolStatusScanned {
			sawScanned = true
		}
		if st.Status == ProtocolStatusConfirmed || st.Status == ProtocolStatusFailed || st.Status == ProtocolStatusExpired {
			finalSt = st
			break
		}
		time.Sleep(25 * time.Millisecond)
	}

	if finalSt.Status != ProtocolStatusConfirmed {
		t.Fatalf("轮询未进入 confirmed 状态: %+v (calls=%d)", finalSt, asyncCalls.Load())
	}
	if !sawScanned {
		t.Fatalf("轮询过程未经过 scanned 状态 (calls=%d)", asyncCalls.Load())
	}
	if !authorizeConfirmCalled.Load() {
		t.Fatal("首次授权分支未调用 authorizeConfirm")
	}
	if finalSt.Step != 3 {
		t.Fatalf("确认后 Step 应为 3，实际 %d", finalSt.Step)
	}
	if finalSt.Cred == nil {
		t.Fatal("确认后 Cred 不应为 nil")
	}
	if finalSt.Cred.Channel != ChannelHuawei || finalSt.Cred.AuthRoute != RouteProtocol || finalSt.Cred.PlayerID != "hw-player-001" || finalSt.Cred.Alias != "HuaweiTester" {
		t.Fatalf("返回凭证字段异常: %+v", finalSt.Cred)
	}
	if len(finalSt.Cookies) == 0 {
		t.Fatal("确认后应导出非空会话 Cookies")
	}
}

func TestHuaweiQRProtocolSilentRefresh(t *testing.T) {
	jwtToken := makeTestJWT(time.Now().Add(2 * time.Hour))
	var jsRemoteCookieReceived atomic.Bool

	var srv *httptest.Server
	mux := http.NewServeMux()
	mux.HandleFunc("/oauth_signin", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = fmt.Fprintf(w, `<meta http-equiv="Refresh" content="0; URL=%s/oauth2/v3/authorize?client_id=105091411&state=Huawei">`, srv.URL)
	})
	mux.HandleFunc("/oauth2/v3/authorize", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	mux.HandleFunc("/oauth2/ajax/getLoginWay", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("interfaceVersion") != "v3" {
			http.Error(w, "missing interfaceVersion=v3", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"isSuccess": "true",
			"cVersion":  "cver-silent",
			"loginInteractInfo": map[string]any{
				"cas": map[string]any{
					"casJsSdkInfo": map[string]any{
						"pageToken":    "pt-silent",
						"pageTokenKey": "ptk-silent",
						"hwidConfig":   buildMockHWIDConfig(srv.URL),
					},
				},
			},
		})
	})
	mux.HandleFunc("/CAS/IDM_W/ajaxHandler/jsRemoteLogin", func(w http.ResponseWriter, r *http.Request) {
		if ck, err := r.Cookie("CAS_SID"); err == nil && ck.Value == "saved-cas-sid" {
			jsRemoteCookieReceived.Store(true)
		}
		http.SetCookie(w, &http.Cookie{Name: "CAS_SID", Value: "refreshed-cas-sid", Path: "/"})
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"callbackURL": srv.URL + "/oauth2/v3/cas_cb?ticket=silent-ticket",
		})
	})
	mux.HandleFunc("/oauth2/ajax/login", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		// 已授权账号直接返回 code，跳过 authorizeConfirm
		_ = json.NewEncoder(w).Encode(map[string]any{
			"code": srv.URL + "/oauth_redirect?code=silent-mock&state=Huawei",
		})
	})
	mux.HandleFunc("/oauth2/ajax/authorizeConfirm", func(w http.ResponseWriter, r *http.Request) {
		t.Error("静默续期直接返回 code 时不应调用 authorizeConfirm")
		http.Error(w, "unexpected authorizeConfirm", http.StatusInternalServerError)
	})
	mux.HandleFunc("/oauth_redirect", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id":    "hw-player-001",
			"alias": "HuaweiTester",
			"token": jwtToken,
		})
	})

	srv = httptest.NewServer(mux)
	defer srv.Close()

	prov := &HuaweiQRProtocolProvider{signInURL: srv.URL + "/oauth_signin"}
	saved := []SavedCookie{
		{URL: srv.URL + "/", Name: "CAS_SID", Value: "saved-cas-sid", Path: "/"},
	}

	cred, updatedCookies, err := prov.SilentRefresh(context.Background(), saved, AcquireOptions{})
	if err != nil {
		t.Fatalf("SilentRefresh 失败: %v", err)
	}
	if !jsRemoteCookieReceived.Load() {
		t.Fatal("jsRemoteLogin 请求未携带已导入的 CAS_SID Cookie")
	}
	if cred == nil || cred.Channel != ChannelHuawei || cred.AuthRoute != RouteProtocol || cred.PlayerID != "hw-player-001" || cred.Token != jwtToken {
		t.Fatalf("SilentRefresh 返回凭证异常: %+v", cred)
	}
	if len(updatedCookies) == 0 {
		t.Fatal("SilentRefresh 应返回更新后的会话 Cookies")
	}

	if _, _, err := prov.SilentRefresh(context.Background(), nil, AcquireOptions{}); err == nil {
		t.Fatal("空 Cookie 调用 SilentRefresh 应返回错误")
	}
}

func TestHuaweiQRProtocolCancel(t *testing.T) {
	pollObserved := make(chan struct{}, 1)
	var asyncCalls atomic.Int32

	var srv *httptest.Server
	mux := http.NewServeMux()
	mux.HandleFunc("/oauth_signin", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = fmt.Fprintf(w, `<meta http-equiv="Refresh" content="0; URL=%s/oauth2/v3/authorize?client_id=105091411&state=Huawei">`, srv.URL)
	})
	mux.HandleFunc("/oauth2/v3/authorize", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	mux.HandleFunc("/oauth2/ajax/getLoginWay", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"isSuccess": "true",
			"loginInteractInfo": map[string]any{
				"cas": map[string]any{
					"casJsSdkInfo": map[string]any{
						"pageToken":    "pt-cancel",
						"pageTokenKey": "ptk-cancel",
						"hwidConfig":   buildMockHWIDConfig(srv.URL),
					},
				},
			},
		})
	})
	mux.HandleFunc("/DimensionalCode/getqrInfo", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(huaweiQRInfo{
			Content:          "https://hwid.example.invalid/qr?token=cancel-test",
			QrCode:           "qr-cancel",
			QrToken:          "qrt-cancel",
			QrCodeCreateTime: strconv.FormatInt(time.Now().UnixMilli(), 10),
			ExpiredTime:      strconv.FormatInt(time.Now().Add(3*time.Minute).UnixMilli(), 10),
			SessionID:        "sess-cancel",
			Version:          "40200",
		})
	})
	mux.HandleFunc("/DimensionalCode/async", func(w http.ResponseWriter, r *http.Request) {
		asyncCalls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"resultCode": huaweiQRCodeTimeout})
		select {
		case pollObserved <- struct{}{}:
		default:
		}
	})

	srv = httptest.NewServer(mux)
	defer srv.Close()

	prov := &HuaweiQRProtocolProvider{signInURL: srv.URL + "/oauth_signin"}
	sess, err := prov.Start(context.Background(), AcquireOptions{})
	if err != nil {
		t.Fatalf("Start 失败: %v", err)
	}

	select {
	case <-pollObserved:
	case <-time.After(3 * time.Second):
		t.Fatal("等待后台轮询启动超时")
	}

	sess.Cancel()
	if st := sess.State(); st.Status != ProtocolStatusCanceled {
		t.Fatalf("Cancel 后状态应为 canceled，实际 %+v", st)
	}

	// 等待超过一轮 700ms 轮询退避窗口，确认后台轮询协程已退出不再继续请求
	callsAtCancel := asyncCalls.Load()
	time.Sleep(850 * time.Millisecond)
	if after := asyncCalls.Load(); after != callsAtCancel {
		t.Fatalf("Cancel 后后台轮询协程未退出，轮询次数从 %d 增至 %d", callsAtCancel, after)
	}
	if st := sess.State(); st.Status != ProtocolStatusCanceled {
		t.Fatalf("Cancel 后状态不应被覆写，实际 %+v", st)
	}
}
