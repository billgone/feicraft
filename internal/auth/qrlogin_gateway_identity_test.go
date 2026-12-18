package auth

// 网关身份缺失必须使校验与登录失败，不能保存半登录凭据。

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/qiangyt/FeiCraft/internal/model"
)

type gatewayOverrideHTTP struct {
	HTTPDoer
	status      int
	contentType string
	body        string
}

func (f gatewayOverrideHTTP) Do(req *http.Request) (*http.Response, error) {
	if strings.HasSuffix(req.URL.Path, "/messenger/") {
		resp := response(f.status, f.body)
		resp.Header.Set("Content-Type", f.contentType)
		return resp, nil
	}
	return f.HTTPDoer.Do(req)
}

func gatewaySessionData() model.SessionData {
	return model.SessionData{
		DeviceID: "synthetic-device",
		Cookies: []model.StoredCookie{
			{Name: "session", Value: "synthetic-session", Domain: ".feishu.cn", Path: "/", Secure: true},
			{Name: "passport_web_did", Value: "synthetic-device", Domain: ".feishu.cn", Path: "/"},
		},
	}
}

func TestValidateRequiresCompleteMatchingGatewayIdentity(t *testing.T) {
	tests := []struct {
		name, contentType, body string
		status                  int
	}{
		{"缺 appKey", "text/html", `<script>teaAppId: "161471"</script>`, 200},
		{"缺 teaAppId", "text/html", `<script>appKey: "qr-app"</script>`, 200},
		{"teaAppId 不匹配", "text/html", `<script>appKey: "qr-app"; teaAppId: "999"</script>`, 200},
		{"非 HTML", "application/json", `{"appKey":"qr-app","teaAppId":"161471"}`, 200},
		{"HTTP 错误", "text/html", `<script>appKey: "qr-app"; teaAppId: "161471"</script>`, 500},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake := gatewayOverrideHTTP{HTTPDoer: &qrFlowHTTP{}, status: tt.status, contentType: tt.contentType, body: tt.body}
			service := newQrService(t, fake, nil)
			data, err := service.Validate(context.Background(), gatewaySessionData())
			if err == nil || !errors.Is(err, ErrInvalidSession) {
				t.Fatalf("网关身份不完整必须失败: data=%+v err=%v", data, err)
			}
			if data.AppKey != "" || data.WebAppID != "" {
				t.Fatalf("失败结果不得携带部分网关身份: %+v", data)
			}
		})
	}
}

func TestLoginAndRestoreFailClosedWhenGatewayIdentityMissing(t *testing.T) {
	fake := gatewayOverrideHTTP{HTTPDoer: &qrFlowHTTP{}, status: 200, contentType: "text/html", body: `<html>login required</html>`}
	vault := &memoryVault{}
	service := newQrService(t, fake, func(o *Options) { o.Vault = vault })
	if _, err := service.Login(context.Background()); err == nil || !errors.Is(err, ErrInvalidSession) {
		t.Fatalf("网关身份缺失时登录必须失败: %v", err)
	}
	if vault.value != nil {
		t.Fatal("网关身份缺失时不得保存半登录凭据")
	}

	raw, err := EncodeCredentials(gatewaySessionData())
	if err != nil {
		t.Fatal(err)
	}
	vault.value = raw
	if _, err := service.Restore(context.Background()); err == nil || !errors.Is(err, ErrInvalidSession) {
		t.Fatalf("恢复时网关身份缺失必须失败: %v", err)
	}
}
