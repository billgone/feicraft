package auth

// 二维码登录服务层测试：Login 走 QR 流程并复用既有 ticket/user-info 校验与凭据库存储。
// 全部离线：HTTP 客户端为本地假实现，不访问真实飞书。

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
)

// qrFlowHTTP 模拟完整的二维码登录与校验链路：init → polling（下发 session cookie）→
// ticket → user-info → messenger 页面。记录关键请求供断言使用。
type qrFlowHTTP struct {
	ticketDeviceIDs []string
	pollFlowKeys    []string
	initBodies      []string
	cookieDomain    string // 会话 cookie 域名；默认 .feishu.cn，lark 场景用 .larksuite.com
	omitDevice      bool   // 省略设备/CSRF cookie，验证随机本地设备标识回退
}

func (f *qrFlowHTTP) domain() string {
	if f.cookieDomain != "" {
		return f.cookieDomain
	}
	return ".feishu.cn"
}

func (f *qrFlowHTTP) Do(r *http.Request) (*http.Response, error) {
	switch {
	case strings.HasSuffix(r.URL.Path, "/accounts/qrlogin/init"):
		body := readAllString(r)
		f.initBodies = append(f.initBodies, body)
		resp := response(200, `{"code":0,"data":{"next_step":"qr_login_polling","step_info":{"token":"qr-token"}}}`)
		resp.Header.Set("X-Flow-Key", "qr-flow-key")
		return resp, nil
	case strings.HasSuffix(r.URL.Path, "/accounts/qrlogin/polling"):
		f.pollFlowKeys = append(f.pollFlowKeys, r.Header.Get("X-Flow-Key"))
		resp := response(200, `{"code":0,"data":{"next_step":"qr_login_polling","step_info":{"status":0}}}`)
		resp.Header.Add("Set-Cookie", "session=qr-session; Domain="+f.domain()+"; Path=/; Secure; HttpOnly")
		if !f.omitDevice {
			resp.Header.Add("Set-Cookie", "passport_web_did=qr-device; Domain="+f.domain()+"; Path=/; Secure")
			resp.Header.Add("Set-Cookie", "swp_csrf_token=qr-csrf; Domain="+f.domain()+"; Path=/; Secure")
		}
		return resp, nil
	case strings.Contains(r.URL.Path, "frontier_ticket"):
		f.ticketDeviceIDs = append(f.ticketDeviceIDs, r.URL.Query().Get("local_device_id"))
		if r.URL.Query().Get("local_device_id") == "" {
			return response(401, `{"code":1}`), nil
		}
		return response(200, `{"code":0,"ticket":"qr-ticket"}`), nil
	case strings.HasSuffix(r.URL.Path, "/accounts/web/user"):
		if _, err := r.Cookie("session"); err != nil {
			return response(401, `{"code":1}`), nil
		}
		return response(200, `{"code":0,"data":{"user":{"id":"ou_qr","name":"QR User"}}}`), nil
	default:
		return response(200, `<script>appKey: "qr-app"; teaAppId: "161471"</script>`), nil
	}
}

func readAllString(r *http.Request) string {
	if r.Body == nil {
		return ""
	}
	var sb strings.Builder
	buf := make([]byte, 1024)
	for {
		n, err := r.Body.Read(buf)
		sb.Write(buf[:n])
		if err != nil {
			break
		}
	}
	r.Body = http.NoBody
	return sb.String()
}

func newQrService(t *testing.T, httpDoer HTTPDoer, mutate func(*Options)) *Service {
	t.Helper()
	opts := Options{Vault: &memoryVault{}, HTTP: httpDoer}
	if mutate != nil {
		mutate(&opts)
	}
	service, err := New(opts)
	if err != nil {
		t.Fatalf("构造服务失败: %v", err)
	}
	return service
}

// Login 必须走二维码扫码流程并复用既有校验与凭据库存储。
func TestLoginRunsQrFlowValidatesAndStores(t *testing.T) {
	fake := &qrFlowHTTP{}
	vault := &memoryVault{}
	opts := Options{Vault: vault, HTTP: fake}
	service, err := New(opts)
	if err != nil {
		t.Fatalf("不带 Browser 的服务构造应成功: %v", err)
	}
	data, err := service.Login(context.Background())
	if err != nil {
		t.Fatalf("二维码登录失败: %v", err)
	}
	if data.User.ID != "ou_qr" || data.AppKey != "qr-app" || data.WebAppID != "161471" {
		t.Fatalf("登录后的非秘密身份错误: %+v", data.User)
	}
	if data.DeviceID != "qr-device" || data.CSRFToken != "qr-csrf" {
		t.Fatalf("设备与 CSRF 派生错误: %q/%q", data.DeviceID, data.CSRFToken)
	}
	if len(data.Cookies) != 3 {
		t.Fatalf("应保留 3 个 cookie，实际 %d", len(data.Cookies))
	}
	if fake.ticketDeviceIDs == nil || fake.ticketDeviceIDs[0] != "qr-device" {
		t.Fatal("ticket 校验未携带二维码会话的设备标识")
	}
	if fake.pollFlowKeys == nil || fake.pollFlowKeys[0] != "qr-flow-key" {
		t.Fatal("轮询未携带 X-Flow-Key")
	}
	if len(fake.initBodies) != 1 || !strings.Contains(fake.initBodies[0], "open-dev.feishu.cn/next/messenger") {
		t.Fatalf("init 请求体错误: %q", fake.initBodies)
	}
	if vault.value == nil || vault.setKey != CredentialKey {
		t.Fatal("登录成功后凭据未写入凭据库")
	}
}

// 二维码会话缺少设备 cookie 时，应生成随机本地设备标识完成校验，而不是失败。
func TestLoginGeneratesLocalDeviceIDWhenMissing(t *testing.T) {
	fake := &qrFlowHTTP{}
	sawDevice := false
	wrapped := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if strings.Contains(r.URL.Path, "frontier_ticket") {
			sawDevice = r.URL.Query().Get("local_device_id") != ""
		}
		return fake.Do(r)
	})
	fake.omitDevice = true
	service := newQrService(t, wrapped, nil)
	data, err := service.Login(context.Background())
	if err != nil {
		t.Fatalf("缺少设备 cookie 的二维码登录失败: %v", err)
	}
	if data.DeviceID == "" {
		t.Fatal("未生成随机本地设备标识")
	}
	if !sawDevice {
		t.Fatal("ticket 校验未携带生成的设备标识")
	}
}

// 轮询持续返回过期且刷新次数用尽时，登录必须失败且不得写入凭据库。
func TestLoginFailsWhenQrExpiresWithoutRefreshBudget(t *testing.T) {
	vault := &memoryVault{}
	service := newQrService(t, roundTripFunc(func(r *http.Request) (*http.Response, error) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/accounts/qrlogin/init"):
			resp := response(200, `{"code":0,"data":{"next_step":"qr_login_polling","step_info":{"token":"qr-token"}}}`)
			resp.Header.Set("X-Flow-Key", "k")
			return resp, nil
		case strings.HasSuffix(r.URL.Path, "/accounts/qrlogin/polling"):
			return response(200, `{"code":0,"data":{"next_step":"qr_login_polling","step_info":{"status":5}}}`), nil
		default:
			return response(500, `{}`), nil
		}
	}), func(o *Options) {
		o.Vault = vault
	})
	_, err := service.Login(context.Background())
	if err == nil {
		t.Fatal("二维码连续过期必须报错")
	}
	if vault.value != nil {
		t.Fatal("登录失败不得写入凭据库")
	}
}

// 已取消的上下文必须让登录立即失败。
func TestLoginHonorsContextCancellation(t *testing.T) {
	service := newQrService(t, &qrFlowHTTP{}, nil)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := service.Login(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("取消后登录错误 = %v，期望 context.Canceled", err)
	}
}

// SignOut 只清理凭据库；不再存在浏览器会话。
func TestSignOutOnlyDeletesCredentials(t *testing.T) {
	deleteErr := errors.New("synthetic delete failure")
	vault := &memoryVault{value: []byte(`{}`), deleteErr: deleteErr}
	service := newQrService(t, &qrFlowHTTP{}, func(o *Options) { o.Vault = vault })
	if err := service.SignOut(context.Background()); !errors.Is(err, deleteErr) {
		t.Fatalf("SignOut 错误 = %v，期望凭据删除失败", err)
	}
	vault.deleteErr = nil
	if err := service.SignOut(context.Background()); err != nil {
		t.Fatalf("SignOut 失败: %v", err)
	}
	if vault.value != nil || !vault.deleted || vault.deleteKey != CredentialKey {
		t.Fatal("退出登录未删除凭据")
	}
}

// 区域决定校验链路的域名：lark 区域使用 larksuite.com。
func TestRegionDrivesValidationEndpoints(t *testing.T) {
	var hosts []string
	fake := &qrFlowHTTP{cookieDomain: ".larksuite.com"}
	lark, err := RegionByName("lark")
	if err != nil {
		t.Fatal(err)
	}
	wrapped := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if strings.Contains(r.URL.Path, "frontier_ticket") || strings.HasSuffix(r.URL.Path, "/accounts/web/user") {
			hosts = append(hosts, r.URL.Host)
		}
		return fake.Do(r)
	})
	service := newQrService(t, wrapped, func(o *Options) { o.Region = lark })
	data, err := service.Login(context.Background())
	if err != nil {
		t.Fatalf("lark 区域登录失败: %v", err)
	}
	if len(hosts) < 2 {
		t.Fatalf("校验请求数不足: %v", hosts)
	}
	for _, host := range hosts {
		if !strings.HasSuffix(host, "larksuite.com") {
			t.Fatalf("lark 区域请求到达了错误域名: %s", host)
		}
	}
	if data.User.ID != "ou_qr" {
		t.Fatalf("lark 登录身份错误: %+v", data.User)
	}
}
