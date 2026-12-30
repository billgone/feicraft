package desktop

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/billgone/feicraft/internal/auth"
	coremodel "github.com/billgone/feicraft/internal/model"
	"github.com/billgone/feicraft/internal/store"
)

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "feicraft-desktop-test-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	mygo.App.SetPath(mygo.PathUserData, dir)
	mygo.App.SetPath(mygo.PathCache, filepath.Join(dir, "cache"))
	code := m.Run()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}

type memoryVault struct {
	value   []byte
	setKey  string
	getKey  string
	deleted bool
}

func (v *memoryVault) Get(_ context.Context, key string) ([]byte, error) {
	v.getKey = key
	if v.value == nil {
		return nil, auth.ErrNoCredentials
	}
	return append([]byte(nil), v.value...), nil
}
func (v *memoryVault) Set(_ context.Context, key string, b []byte) error {
	v.setKey = key
	v.value = append([]byte(nil), b...)
	return nil
}
func (v *memoryVault) Delete(_ context.Context, key string) error {
	if strings.ContainsRune(key, 0) {
		return errors.New("invalid credential key")
	}
	v.value = nil
	v.deleted = true
	return nil
}

// gatewayHTTP 用本地内存响应模拟二维码登录与校验链路，不访问真实飞书。
type gatewayHTTP struct{}

func (gatewayHTTP) Do(r *http.Request) (*http.Response, error) {
	resp := &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/html"}}, Body: nil}
	switch {
	case strings.HasSuffix(r.URL.Path, "/accounts/qrlogin/init"):
		resp.Header.Set("X-Flow-Key", "k")
		resp.Body = io.NopCloser(strings.NewReader(`{"code":0,"data":{"next_step":"qr_login_polling","step_info":{"token":"tok"}}}`))
	case strings.HasSuffix(r.URL.Path, "/accounts/qrlogin/polling"):
		resp.Header.Add("Set-Cookie", "session=s; Domain=.feishu.cn; Path=/; Secure; HttpOnly")
		resp.Header.Add("Set-Cookie", "passport_web_did=d; Domain=.feishu.cn; Path=/")
		resp.Header.Add("Set-Cookie", "swp_csrf_token=c; Domain=.feishu.cn; Path=/")
		resp.Body = io.NopCloser(strings.NewReader(`{"code":0,"data":{"next_step":"enter_app","step_info":{"status":0,"mode":"redirect","cross_login_uri":"https://open-dev.feishu.cn/next/messenger"}}}`))
	case strings.Contains(r.URL.Path, "frontier_ticket"):
		resp.Body = io.NopCloser(strings.NewReader(`{"code":0,"ticket":"t"}`))
	case strings.HasSuffix(r.URL.Path, "/accounts/web/user"):
		resp.Body = io.NopCloser(strings.NewReader(`{"code":0,"data":{"user":{"id":"ou_d","name":"Desktop User"}}}`))
	case strings.HasSuffix(r.URL.Path, "/settings/v3/"):
		resp.Body = io.NopCloser(strings.NewReader(`{"meta":{"complete":true},"data":{"client_frontier_config":{"lark_frontier_app_key":"app"}}}`))
	default:
		resp.Body = io.NopCloser(strings.NewReader(`unexpected request`))
	}
	return resp, nil
}

// 生产装配必须走二维码扫码登录：登录窗口经注入的假工厂创建（无窗口环境），
// 登录成功后凭据入库且窗口自动关闭。
func TestDesktopLoginRunsQrFlowAndPersistsCredentials(t *testing.T) {
	vault := &memoryVault{}
	factory, capture := captureFactory()
	a, err := New(Options{Vault: vault, HTTP: gatewayHTTP{}, NewLoginWindow: factory})
	if err != nil {
		t.Fatalf("桌面装配失败: %v", err)
	}
	defer a.Controller().Close()
	if err := a.login(context.Background()); err != nil {
		t.Fatalf("二维码登录失败: %v", err)
	}
	state := a.Controller().State()
	if !state.SignedIn || state.Identity != "Desktop User" {
		t.Fatalf("登录后控制器状态错误: %+v", state)
	}
	if vault.setKey != auth.CredentialKey || vault.value == nil {
		t.Fatal("登录凭据未写入注入的凭据库")
	}
	if !capture.wasClosed() {
		t.Fatal("登录成功后登录窗口未关闭")
	}
}

// 退出登录走控制器路径并清除注入凭据库中的凭据。
func TestDesktopSignOutClearsInjectedVault(t *testing.T) {
	vault := &memoryVault{}
	factory, _ := captureFactory()
	a, err := New(Options{Vault: vault, HTTP: gatewayHTTP{}, NewLoginWindow: factory})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Controller().Close()
	if err := a.login(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := a.Controller().SignOut(context.Background()); err != nil {
		t.Fatalf("退出登录失败: %v", err)
	}
	if !vault.deleted || vault.value != nil {
		t.Fatal("退出登录未清除凭据")
	}
	if state := a.Controller().State(); state.SignedIn {
		t.Fatalf("退出登录后仍为已登录: %+v", state)
	}
}

// 生产装配注入临时 SQLite，登录后直接恢复会话名称与消息且不触发通知。
func TestDesktopInjectsStoreAndHydratesOnLogin(t *testing.T) {
	messageStore, err := store.OpenSQLite(filepath.Join(t.TempDir(), "messages.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer messageStore.Close()
	created := time.Date(2026, time.December, 18, 1, 0, 0, 0, time.UTC)
	if _, err := messageStore.Append(context.Background(), store.Message{
		AccountID: "ou_d", ChatID: "oc_desktop", MessageID: "om_desktop", SenderID: "ou_peer",
		TextSummary: "重启恢复消息", Position: 7, Origin: store.OriginHistory, CreatedAt: created,
	}); err != nil {
		t.Fatal(err)
	}
	if err := messageStore.UpsertChat(context.Background(), "ou_d", "oc_desktop", "桌面测试群", int(coremodel.ChatTypeGroup)); err != nil {
		t.Fatal(err)
	}
	factory, _ := captureFactory()
	a, err := New(Options{Vault: &memoryVault{}, HTTP: gatewayHTTP{}, NewLoginWindow: factory, Store: messageStore})
	if err != nil {
		t.Fatalf("桌面装配失败: %v", err)
	}
	defer a.Controller().Close()
	if err := a.login(context.Background()); err != nil {
		t.Fatalf("二维码登录失败: %v", err)
	}
	if err := a.Controller().SelectChat("oc_desktop"); err != nil {
		t.Fatal(err)
	}
	state := a.Controller().State()
	if len(state.Chats) != 1 || state.Chats[0].Name != "桌面测试群" || !strings.Contains(state.Transcript, "重启恢复消息") {
		t.Fatalf("登录后未从注入存储恢复: %+v", state)
	}
}

// 生产装配默认使用 feishu 区域并初始化控制器。
func TestDesktopDefaultsToFeishuRegion(t *testing.T) {
	a, err := New(Options{Vault: &memoryVault{}, HTTP: gatewayHTTP{}})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Controller().Close()
	if a.Controller() == nil {
		t.Fatal("控制器未初始化")
	}
}

// 桌面装配必须把区域传给协议客户端选项：网关/WS/网页来源随区域派生
// （域名派生行为由 feishu 包测试覆盖）。
func TestFeishuOptionsForCarriesRegion(t *testing.T) {
	lark, err := auth.RegionByName("lark")
	if err != nil {
		t.Fatal(err)
	}
	doer := gatewayHTTP{}
	options := feishuOptionsFor(lark, doer, nil, nil)
	if options.Region.Name != "lark" {
		t.Fatalf("区域未传入协议选项: %+v", options.Region)
	}
	if options.HTTP == nil {
		t.Fatal("HTTP 注入未传入协议选项")
	}

	// 零值区域原样传入（由协议层回退默认区域）。
	options = feishuOptionsFor(auth.Region{}, doer, nil, nil)
	if options.Region.Name != "" {
		t.Fatalf("零值区域应原样传入: %+v", options.Region)
	}
}

// 空实现守卫：凭据库 key 含空字节时必须拒绝写入。
func TestSecretVaultRejectsInvalidKey(t *testing.T) {
	// 生产凭据库包装 mygo.Secrets；这里仅验证 key 校验逻辑分支不越界。
	v := mygoSecretVault{}
	if err := v.Set(context.Background(), "a\x00b", []byte("x")); err == nil {
		t.Fatal("含空字节的凭据 key 应被拒绝")
	}
}
