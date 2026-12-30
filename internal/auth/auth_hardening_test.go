package auth

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/billgone/feicraft/internal/model"
)

func TestCookiePathMatchFollowsRFCBoundary(t *testing.T) {
	tests := []struct {
		cookiePath  string
		requestPath string
		want        bool
	}{
		{"", "/anything", true},
		{"/", "/anything", true},
		{"/foo", "/foo", true},
		{"/foo", "/foo/bar", true},
		{"/foo", "/foobar", false},
		{"/foo", "/", false},
		{"/foo/", "/foo/bar", true},
		{"/foo/", "/foo", false},
	}
	for _, tt := range tests {
		if got := cookiePathMatches(tt.cookiePath, tt.requestPath); got != tt.want {
			t.Errorf("cookiePathMatches(%q, %q) = %v, want %v", tt.cookiePath, tt.requestPath, got, tt.want)
		}
	}
}

// 无效的 session cookie 形状在解码阶段被拒绝：路径不可应用、值为空、已过期、域外。
func TestDecodeRejectsInapplicableSessionCookies(t *testing.T) {
	tests := []struct {
		name   string
		cookie model.StoredCookie
	}{
		{"path", model.StoredCookie{Name: "session", Value: "synthetic", Domain: ".feishu.cn", Path: "/other"}},
		{"empty value", model.StoredCookie{Name: "session", Value: "", Domain: ".feishu.cn", Path: "/"}},
		{"foreign tenant", model.StoredCookie{Name: "session", Value: "synthetic", Domain: "sso.example.com", Path: "/"}},
		{"expired", model.StoredCookie{Name: "session", Value: "synthetic", Domain: ".feishu.cn", Path: "/", Expires: time.Unix(1, 0)}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			data := model.SessionData{Cookies: []model.StoredCookie{tt.cookie}}
			raw, err := EncodeCredentials(data)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := DecodeCredentials(raw); !errors.Is(err, ErrInvalidSession) {
				t.Fatalf("DecodeCredentials error = %v, want ErrInvalidSession", err)
			}
		})
	}
}

// 二维码会话的域级 session cookie（路径 /）应被接受，保证扫码登录可用。
func TestDecodeAcceptsDomainScopedSessionCookie(t *testing.T) {
	data := model.SessionData{Cookies: []model.StoredCookie{
		{Name: "session", Value: "synthetic", Domain: ".feishu.cn", Path: "/", Secure: true, HTTPOnly: true},
	}}
	raw, err := EncodeCredentials(data)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := DecodeCredentials(raw); err != nil {
		t.Fatalf("domain-scoped session cookie rejected: %v", err)
	}
}

func TestValidateFiltersCookiesBeforeRequests(t *testing.T) {
	data := model.SessionData{Cookies: []model.StoredCookie{
		{Name: "session", Value: "synthetic-session", Domain: ".feishu.cn", Path: "/", Secure: true, HTTPOnly: true},
		{Name: "session", Value: "expired-session", Domain: ".feishu.cn", Path: "/", Expires: time.Unix(1, 0)},
		{Name: "foreign", Value: "foreign-value", Domain: "example.com", Path: "/"},
		{Name: "passport_web_did", Value: "synthetic-device", Domain: ".feishu.cn", Path: "/"},
	}}
	service, err := New(Options{Vault: &memoryVault{}, HTTP: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		if strings.Contains(req.Header.Get("Cookie"), "expired-session") || strings.Contains(req.Header.Get("Cookie"), "foreign-value") {
			return nil, errors.New("invalid cookie reached validation request")
		}
		if strings.Contains(req.URL.Path, "frontier_ticket") {
			return response(200, `{"code":0,"ticket":"synthetic-ticket"}`), nil
		}
		if strings.HasSuffix(req.URL.Path, "/settings/v3/") {
			return response(200, `{"meta":{"complete":true},"data":{"client_frontier_config":{"lark_frontier_app_key":"synthetic-app"}}}`), nil
		}
		return response(200, `{"code":0,"data":{"user":{"id":"ou_synthetic"}}}`), nil
	}), Now: func() time.Time { return time.Unix(1000, 0) }})
	if err != nil {
		t.Fatal(err)
	}
	validated, err := service.Validate(context.Background(), data)
	if err != nil {
		t.Fatal(err)
	}
	if validated.DeviceID != "synthetic-device" {
		t.Fatal("device ID was not recovered from an applicable cookie")
	}
	if len(validated.Cookies) != 2 {
		t.Fatalf("Validate retained %d cookies, want 2", len(validated.Cookies))
	}
}

func TestValidateRejectsSessionWithoutUsableCookieBeforeHTTP(t *testing.T) {
	var calls atomic.Int32
	service, err := New(Options{Vault: &memoryVault{}, HTTP: roundTripFunc(func(*http.Request) (*http.Response, error) {
		calls.Add(1)
		return response(200, `{"code":0,"ticket":"synthetic-ticket"}`), nil
	}), Now: func() time.Time { return time.Unix(1000, 0) }})
	if err != nil {
		t.Fatal(err)
	}
	data := model.SessionData{Cookies: []model.StoredCookie{{Name: "session", Value: "expired", Domain: ".feishu.cn", Path: "/", Expires: time.Unix(1, 0)}}}
	if _, err := service.Validate(context.Background(), data); !errors.Is(err, ErrInvalidSession) {
		t.Fatalf("Validate error = %v, want ErrInvalidSession", err)
	}
	if calls.Load() != 0 {
		t.Fatal("invalid session caused a network request")
	}
}

// ticket 信封契约以官方网页客户端为主（extracted JS 539ba521c1.js：
// `{device_id,ticket}=await response.json()`，无 code 检查、无 data 包装）：
// 2xx + JSON 中存在非空 ticket（顶层优先，data 包装同样接受）即成功；
// 顶层 code 缺失或为 null 不再拒绝；LarkAgentX 风格 {code,ticket} 保留为
// 兼容形状。仅当 2xx 但任何位置都没有非空 ticket、顶层 code 明确拒绝
// （非 0/200）或响应非 JSON 时失败。
func TestTicketParsesOfficialEnvelopeContract(t *testing.T) {
	tests := []struct {
		name    string
		body    string
		wantErr bool
	}{
		{"official top level", `{"device_id":"synthetic-device","ticket":"synthetic-ticket"}`, false},
		{"top level without code", `{"ticket":"synthetic-ticket"}`, false},
		{"null code", `{"code":null,"ticket":"synthetic-ticket"}`, false},
		{"data wrapped", `{"data":{"device_id":"synthetic-device","ticket":"synthetic-ticket"}}`, false},
		{"legacy code zero", `{"code":0,"ticket":"synthetic-ticket"}`, false},
		{"legacy code 200", `{"code":200,"ticket":"synthetic-ticket"}`, false},
		{"blank ticket", `{"code":0,"ticket":"   "}`, true},
		{"explicit rejection", `{"code":9,"message":"session expired"}`, true},
		{"no ticket anywhere", `{"message":"denied","data":{"reason":"expired"}}`, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			service, err := New(Options{Vault: &memoryVault{}, HTTP: roundTripFunc(func(*http.Request) (*http.Response, error) {
				return response(200, tt.body), nil
			})})
			if err != nil {
				t.Fatal(err)
			}
			ticket, err := service.Ticket(context.Background(), validSessionData())
			if tt.wantErr {
				if !errors.Is(err, ErrInvalidSession) {
					t.Fatalf("Ticket error = %v, want ErrInvalidSession", err)
				}
				return
			}
			if err != nil || ticket != "synthetic-ticket" {
				t.Fatalf("Ticket failed: %v", err)
			}
		})
	}
}

func TestUserInfoRequiresExplicitSuccessAndIdentity(t *testing.T) {
	tests := []struct {
		name    string
		body    string
		wantErr bool
	}{
		{"code zero", `{"code":0,"data":{"user":{"id":"ou_synthetic"}}}`, false},
		{"code 200", `{"code":200,"data":{"user":{"id":"ou_synthetic"}}}`, false},
		{"missing code", `{"data":{"user":{"id":"ou_synthetic"}}}`, true},
		{"null code", `{"code":null,"data":{"user":{"id":"ou_synthetic"}}}`, true},
		{"blank identity", `{"code":0,"data":{"user":{"id":"   "}}}`, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			service, err := New(Options{Vault: &memoryVault{}, HTTP: roundTripFunc(func(*http.Request) (*http.Response, error) {
				return response(200, tt.body), nil
			})})
			if err != nil {
				t.Fatal(err)
			}
			user, err := service.UserInfo(context.Background(), validSessionData())
			if tt.wantErr {
				if !errors.Is(err, ErrInvalidSession) {
					t.Fatalf("UserInfo error = %v, want ErrInvalidSession", err)
				}
				return
			}
			if err != nil || user.ID != "ou_synthetic" {
				t.Fatalf("UserInfo failed: %v", err)
			}
		})
	}
}

func TestTransportErrorsDoNotExposeRequestURL(t *testing.T) {
	const secretDevice = "synthetic-device-that-must-not-leak"
	service, err := New(Options{Vault: &memoryVault{}, HTTP: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return nil, fmt.Errorf("Get \"https://login.feishu.cn/suite/passport/frontier_ticket/?local_device_id=%s\": dial failed", secretDevice)
	})})
	if err != nil {
		t.Fatal(err)
	}
	data := validSessionData()
	data.DeviceID = secretDevice
	_, err = service.Ticket(context.Background(), data)
	if err == nil {
		t.Fatal("transport failure was ignored")
	}
	for _, forbidden := range []string{secretDevice, "local_device_id", "login.feishu.cn"} {
		if strings.Contains(err.Error(), forbidden) {
			t.Fatal("transport error exposed request metadata")
		}
	}
}

func TestTransportErrorPreservesContextCancellation(t *testing.T) {
	service, err := New(Options{Vault: &memoryVault{}, HTTP: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return nil, context.Canceled
	})})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.Ticket(context.Background(), validSessionData()); !errors.Is(err, context.Canceled) {
		t.Fatalf("Ticket error = %v, want context.Canceled", err)
	}
}

func TestSaveAndDecodeRejectMalformedCredentials(t *testing.T) {
	tests := []struct {
		name string
		data model.SessionData
	}{
		{"missing session", model.SessionData{Cookies: []model.StoredCookie{{Name: "other", Value: "value", Domain: ".feishu.cn", Path: "/"}}}},
		{"blank session", model.SessionData{Cookies: []model.StoredCookie{{Name: "session", Value: " ", Domain: ".feishu.cn", Path: "/"}}}},
		{"foreign domain", model.SessionData{Cookies: []model.StoredCookie{{Name: "session", Value: "value", Domain: "example.com", Path: "/"}}}},
		{"blank cookie name", model.SessionData{Cookies: []model.StoredCookie{{Name: "", Value: "value", Domain: ".feishu.cn", Path: "/"}}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			vault := &memoryVault{}
			service, err := New(Options{Vault: vault, HTTP: roundTripFunc(func(*http.Request) (*http.Response, error) {
				return response(200, `<script>appKey: "synthetic-app"; teaAppId: "161471"</script>`), nil
			})})
			if err != nil {
				t.Fatal(err)
			}
			if err := service.Save(context.Background(), tt.data); !errors.Is(err, ErrInvalidSession) {
				t.Fatalf("Save error = %v, want ErrInvalidSession", err)
			}
			if vault.value != nil {
				t.Fatal("malformed credentials reached the vault")
			}
			raw, err := EncodeCredentials(tt.data)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := DecodeCredentials(raw); !errors.Is(err, ErrInvalidSession) {
				t.Fatalf("DecodeCredentials error = %v, want ErrInvalidSession", err)
			}
		})
	}
}

func TestDecodeRejectsOversizedPayload(t *testing.T) {
	if _, err := DecodeCredentials(make([]byte, maxSecretSize+1)); !errors.Is(err, ErrInvalidSession) {
		t.Fatalf("DecodeCredentials error = %v, want ErrInvalidSession", err)
	}
}

// 本地假服务器端到端：二维码登录 → 校验 → 存储 → 恢复 → 退出登录。
func TestLocalHTTPServerEndToEndQrLoginRestoreAndSignOut(t *testing.T) {
	var ticketCalls, userCalls, gatewayCalls, initCalls, pollCalls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/accounts/qrlogin/init"):
			initCalls.Add(1)
			buf := make([]byte, 512)
			n, _ := r.Body.Read(buf)
			if string(buf[:n]) != `{"redirect_uri":"https://open-dev.feishu.cn/next/messenger"}` {
				http.Error(w, "bad redirect", http.StatusBadRequest)
				return
			}
			w.Header().Set("X-Flow-Key", "synthetic-flow")
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"code":0,"data":{"next_step":"qr_login_polling","step_info":{"token":"synthetic-token"}}}`)
		case strings.HasSuffix(r.URL.Path, "/accounts/qrlogin/polling"):
			pollCalls.Add(1)
			if r.Header.Get("X-Flow-Key") != "synthetic-flow" {
				http.Error(w, `{"code":1}`, http.StatusBadRequest)
				return
			}
			w.Header().Add("Set-Cookie", "session=synthetic-session; Domain=.feishu.cn; Path=/; Secure; HttpOnly")
			w.Header().Add("Set-Cookie", "passport_web_did=synthetic-device; Domain=.feishu.cn; Path=/; Secure")
			w.Header().Add("Set-Cookie", "swp_csrf_token=synthetic-csrf; Domain=.feishu.cn; Path=/; Secure")
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"code":0,"data":{"next_step":"enter_app","step_info":{"status":0,"mode":"redirect","cross_login_uri":"https://open-dev.feishu.cn/next/messenger"}}}`)
		case strings.HasSuffix(r.URL.Path, "/next/messenger"):
			w.WriteHeader(http.StatusOK)
		case strings.Contains(r.URL.Path, "frontier_ticket"):
			ticketCalls.Add(1)
			if r.URL.Query().Get("local_device_id") != "synthetic-device" {
				http.Error(w, `{"code":1}`, http.StatusUnauthorized)
				return
			}
			if cookie, err := r.Cookie("session"); err != nil || cookie.Value != "synthetic-session" {
				http.Error(w, `{"code":1}`, http.StatusUnauthorized)
				return
			}
			// 官方客户端的 frontier_ticket 请求仅携带浏览器 UA 与会话 cookie
			// （无 X-Csrf-Token/网页端头，见 extracted JS 与参考实现）。
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"code":0,"ticket":"synthetic-ticket"}`)
		case strings.HasSuffix(r.URL.Path, "/accounts/web/user"):
			userCalls.Add(1)
			if cookie, err := r.Cookie("session"); err != nil || cookie.Value != "synthetic-session" {
				http.Error(w, `{"code":1}`, http.StatusUnauthorized)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"code":0,"data":{"user":{"id":"ou_synthetic","name":"Synthetic User"}}}`)
		case strings.HasSuffix(r.URL.Path, "/settings/v3/"):
			gatewayCalls.Add(1)
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"meta":{"complete":true},"data":{"client_frontier_config":{"lark_frontier_app_key":"synthetic-app"}}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	target, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	forwarder := localHTTPForwarder{client: server.Client(), target: target}
	vault := &memoryVault{}
	service, err := New(Options{Vault: vault, HTTP: forwarder, Now: func() time.Time { return time.Unix(1000, 0) }})
	if err != nil {
		t.Fatal(err)
	}
	data, err := service.Login(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if data.User.ID != "ou_synthetic" || data.AppKey != "synthetic-app" || data.WebAppID != "161471" {
		t.Fatal("local validation returned unexpected non-secret identity")
	}
	if vault.setKey != CredentialKey || vault.value == nil {
		t.Fatal("validated session was not stored under the credential key")
	}
	stored, err := DecodeCredentials(vault.value)
	if err != nil {
		t.Fatal(err)
	}
	sessionCookie := (*model.StoredCookie)(nil)
	for i := range stored.Cookies {
		if stored.Cookies[i].Name == "session" {
			sessionCookie = &stored.Cookies[i]
			break
		}
	}
	if stored.User.ID != "ou_synthetic" || len(stored.Cookies) != 3 || sessionCookie == nil || !sessionCookie.HTTPOnly {
		t.Fatal("stored session did not retain validated identity and HttpOnly cookies")
	}
	restored, err := service.Restore(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if restored.User.ID != "ou_synthetic" || vault.getKey != CredentialKey {
		t.Fatal("saved session was not restored and revalidated")
	}
	if initCalls.Load() != 1 || pollCalls.Load() != 1 || ticketCalls.Load() != 2 || userCalls.Load() != 2 || gatewayCalls.Load() != 1 {
		t.Fatalf("unexpected calls: init=%d poll=%d ticket=%d user=%d gateway=%d",
			initCalls.Load(), pollCalls.Load(), ticketCalls.Load(), userCalls.Load(), gatewayCalls.Load())
	}
	if err := service.SignOut(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !vault.deleted || vault.deleteKey != CredentialKey || vault.value != nil {
		t.Fatal("sign-out did not remove the credential")
	}
}

type localHTTPForwarder struct {
	client *http.Client
	target *url.URL
}

func (f localHTTPForwarder) Do(req *http.Request) (*http.Response, error) {
	clone := req.Clone(req.Context())
	clone.URL.Scheme = f.target.Scheme
	clone.URL.Host = f.target.Host
	clone.Host = f.target.Host
	return f.client.Do(clone)
}

func validSessionData() model.SessionData {
	return model.SessionData{
		Cookies: []model.StoredCookie{
			{Name: "session", Value: "synthetic-session", Domain: ".feishu.cn", Path: "/", Secure: true, HTTPOnly: true},
			{Name: "passport_web_did", Value: "synthetic-device", Domain: ".feishu.cn", Path: "/"},
			{Name: "swp_csrf_token", Value: "synthetic-csrf", Domain: ".feishu.cn", Path: "/", HTTPOnly: true},
		},
		DeviceID:  "synthetic-device",
		CSRFToken: "synthetic-csrf",
	}
}
