package auth

// 网关身份必须来自官方 settings/v3；不得访问 messenger 或使用默认 appKey。

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/billgone/feicraft/internal/model"
)

type settingsOverrideHTTP struct {
	HTTPDoer
	status         int
	contentType    string
	body           string
	settingsCalls  int
	messengerCalls int
	lastSettings   *http.Request
}

func (f *settingsOverrideHTTP) Do(req *http.Request) (*http.Response, error) {
	if strings.HasSuffix(req.URL.Path, "/settings/v3/") {
		f.settingsCalls++
		f.lastSettings = req
		resp := response(f.status, f.body)
		resp.Header.Set("Content-Type", f.contentType)
		return resp, nil
	}
	if strings.HasSuffix(req.URL.Path, "/messenger/") {
		f.messengerCalls++
		return response(500, `messenger must not be called`), nil
	}
	return f.HTTPDoer.Do(req)
}

func gatewaySessionData() model.SessionData {
	return gatewaySessionDataForRegion(DefaultRegion())
}

func gatewaySessionDataForRegion(region Region) model.SessionData {
	domain := "." + region.Domain
	return model.SessionData{
		DeviceID: "synthetic-device",
		Cookies: []model.StoredCookie{
			{Name: "session", Value: "synthetic-session", Domain: domain, Path: "/", Secure: true},
			{Name: "passport_web_did", Value: "synthetic-device", Domain: domain, Path: "/"},
		},
	}
}

func validSettingsBody(appKey string) string {
	return fmt.Sprintf(`{"meta":{"complete":true},"data":{"client_frontier_config":{"lark_frontier_app_key":%q}}}`, appKey)
}

func TestGatewayIdentityUsesOfficialSettingsRequestShape(t *testing.T) {
	tests := []struct {
		region Region
		appID  string
		locale string
		host   string
	}{
		{DefaultRegion(), "161471", "zh_CN", "internal-api-lark-api.feishu.cn"},
		{Regions["lark"], "166462", "en_US", "internal-api-lark-api.larksuite.com"},
	}
	for _, tt := range tests {
		t.Run(tt.region.Name, func(t *testing.T) {
			fake := &settingsOverrideHTTP{HTTPDoer: &qrFlowHTTP{}, status: 200, contentType: "application/json", body: validSettingsBody("cli_test_123")}
			service := newQrService(t, fake, func(o *Options) { o.Region = tt.region })
			data, err := service.Validate(context.Background(), gatewaySessionDataForRegion(tt.region))
			if err != nil {
				t.Fatal(err)
			}
			if data.AppKey != "cli_test_123" || data.WebAppID != tt.appID {
				t.Fatalf("网关身份错误: app_key=%q web_app_id=%q", data.AppKey, data.WebAppID)
			}
			if fake.settingsCalls != 1 || fake.messengerCalls != 0 || fake.lastSettings == nil {
				t.Fatalf("必须只调用 settings/v3: settings=%d messenger=%d", fake.settingsCalls, fake.messengerCalls)
			}
			req := fake.lastSettings
			if req.Method != http.MethodGet || req.URL.Host != tt.host || req.URL.Path != "/settings/v3/" {
				t.Fatalf("settings 请求形状错误: %s %s", req.Method, req.URL)
			}
			wantQuery := url.Values{
				"version": {"7.65.2"}, "app_id": {tt.appID}, "app": {"lark"}, "platform": {"web"},
				"action": {"startup"}, "locale": {tt.locale}, "app_channel": {"saas"},
			}
			if req.URL.Query().Encode() != wantQuery.Encode() {
				t.Fatalf("settings query=%q，期望 %q", req.URL.Query().Encode(), wantQuery.Encode())
			}
			for _, key := range []string{"tags", "fg_tags", "user_brand", "user_unit", "device_id"} {
				if req.URL.Query().Has(key) {
					t.Fatalf("主 settings 不得发送 passport 参数 %s", key)
				}
			}
			if got := req.Header.Get("User-Agent"); got != browserUserAgent {
				t.Fatalf("settings User-Agent=%q，期望浏览器 UA", got)
			}
			if got := req.Header.Get("Accept"); got != "application/json, text/plain, */*" {
				t.Fatalf("settings Accept=%q", got)
			}
			if got := req.Header.Get("X-LS-Caller-Type"); got != "web-core" {
				t.Fatalf("settings X-LS-Caller-Type=%q，期望 web-core", got)
			}
			for _, header := range []string{"Cookie", "Authorization", "X-Csrf-Token", "X-Ticket", "X-Flow-Key", "X-App-Id", "X-Appid", "X-Device-Info", "Origin", "Referer"} {
				if req.Header.Get(header) != "" {
					t.Fatalf("settings 不得发送凭据或额外网页头 %s", header)
				}
			}
		})
	}
}

func TestGatewayIdentityRejectsInvalidSettingsResponses(t *testing.T) {
	tests := []struct {
		name, contentType, body string
		status                  int
	}{
		{"缺 meta", "application/json", `{"data":{"client_frontier_config":{"lark_frontier_app_key":"cli_test_123"}}}`, 200},
		{"meta.complete=false", "application/json", `{"meta":{"complete":false},"data":{"client_frontier_config":{"lark_frontier_app_key":"cli_test_123"}}}`, 200},
		{"meta.complete 缺失", "application/json", `{"meta":{},"data":{"client_frontier_config":{"lark_frontier_app_key":"cli_test_123"}}}`, 200},
		{"meta.complete 类型错误", "application/json", `{"meta":{"complete":"true"},"data":{"client_frontier_config":{"lark_frontier_app_key":"cli_test_123"}}}`, 200},
		{"缺 data", "application/json", `{"meta":{"complete":true}}`, 200},
		{"缺 client_frontier_config", "application/json", `{"meta":{"complete":true},"data":{}}`, 200},
		{"缺 appKey", "application/json", `{"meta":{"complete":true},"data":{"client_frontier_config":{}}}`, 200},
		{"空 appKey", "application/json", `{"meta":{"complete":true},"data":{"client_frontier_config":{"lark_frontier_app_key":""}}}`, 200},
		{"非法 appKey 字符", "application/json", `{"meta":{"complete":true},"data":{"client_frontier_config":{"lark_frontier_app_key":"bad key"}}}`, 200},
		{"appKey 数字", "application/json", `{"meta":{"complete":true},"data":{"client_frontier_config":{"lark_frontier_app_key":123}}}`, 200},
		{"appKey null", "application/json", `{"meta":{"complete":true},"data":{"client_frontier_config":{"lark_frontier_app_key":null}}}`, 200},
		{"非 JSON", "text/html", `<html>login required</html>`, 200},
		{"HTTP 错误", "application/json", validSettingsBody("cli_test_123"), 500},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake := &settingsOverrideHTTP{HTTPDoer: &qrFlowHTTP{}, status: tt.status, contentType: tt.contentType, body: tt.body}
			service := newQrService(t, fake, nil)
			data, err := service.Validate(context.Background(), gatewaySessionData())
			if err == nil || !errors.Is(err, ErrInvalidSession) || !errors.Is(err, ErrGatewayIdentity) {
				t.Fatalf("非法 settings 响应必须类型化失败: data=%+v err=%v", data, err)
			}
			if data.AppKey != "" || data.WebAppID != "" {
				t.Fatalf("失败结果不得携带部分网关身份: %+v", data)
			}
			if fake.messengerCalls != 0 {
				t.Fatal("settings 失败不得回退 messenger")
			}
		})
	}
}

func TestGatewayIdentityRejectsOversizedSettingsResponse(t *testing.T) {
	body := validSettingsBody("cli_test_123") + strings.Repeat(" ", (4<<20)+1)
	fake := &settingsOverrideHTTP{HTTPDoer: &qrFlowHTTP{}, status: 200, contentType: "application/json", body: body}
	service := newQrService(t, fake, nil)
	if _, err := service.Validate(context.Background(), gatewaySessionData()); err == nil || !errors.Is(err, ErrGatewayIdentity) {
		t.Fatalf("超过 4MiB 的 settings 响应必须失败: %v", err)
	}
}

func TestGatewayIdentityDiagnosticsDoNotLeakAppKey(t *testing.T) {
	t.Setenv("FEICRAFT_LOGIN_DEBUG", "1")
	buf := captureLoginDebug(t)
	secret := "cli_super_secret_value"
	fake := &settingsOverrideHTTP{HTTPDoer: &qrFlowHTTP{}, status: 200, contentType: "application/json", body: validSettingsBody(secret)}
	service := newQrService(t, fake, nil)
	if _, err := service.Validate(context.Background(), gatewaySessionData()); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	for _, marker := range []string{"status=200", "content_type=application/json", "body_len=", "app_key=true", "app_key_len="} {
		if !strings.Contains(out, marker) {
			t.Fatalf("缺少 settings 安全诊断 %q: %s", marker, out)
		}
	}
	if strings.Contains(out, secret) {
		t.Fatalf("settings 诊断泄露 appKey: %s", out)
	}
}

func TestLoginAndRestoreFailClosedWhenSettingsIdentityMissing(t *testing.T) {
	fake := &settingsOverrideHTTP{HTTPDoer: &qrFlowHTTP{}, status: 200, contentType: "application/json", body: `{"meta":{"complete":true},"data":{}}`}
	vault := &memoryVault{}
	service := newQrService(t, fake, func(o *Options) { o.Vault = vault })
	if _, err := service.Login(context.Background()); err == nil || !errors.Is(err, ErrInvalidSession) {
		t.Fatalf("settings 身份缺失时登录必须失败: %v", err)
	}
	if vault.value != nil {
		t.Fatal("settings 身份缺失时不得保存半登录凭据")
	}

	raw, err := EncodeCredentials(gatewaySessionData())
	if err != nil {
		t.Fatal(err)
	}
	vault.value = raw
	if _, err := service.Restore(context.Background()); err == nil || !errors.Is(err, ErrInvalidSession) {
		t.Fatalf("恢复时 settings 身份缺失必须失败: %v", err)
	}
}
