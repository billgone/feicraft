package app_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/qiangyt/FeiCraft/internal/app"
	"github.com/qiangyt/FeiCraft/internal/auth"
	"github.com/qiangyt/FeiCraft/internal/feishu"
	"github.com/qiangyt/FeiCraft/internal/model"
	pbentities "github.com/qiangyt/FeiCraft/internal/pb/entities/entities"
	"github.com/qiangyt/FeiCraft/internal/proto"
	uimodel "github.com/qiangyt/FeiCraft/internal/ui/model"
	goproto "google.golang.org/protobuf/proto"

	"github.com/egoist/mygo/ui"
)

// buildScenarioController 装配与生产一致的认证服务和协议客户端；
// vault 为 nil 时使用新的内存凭据库，quickReconnect 用于缩短重连退避。
func buildScenarioController(t *testing.T, cfg gatewayConfig, quickReconnect bool, vault auth.Vault) (*fakeGateway, auth.Vault, *uimodel.Controller) {
	t.Helper()
	g := newFakeGatewayWith(t, cfg)
	if vault == nil {
		vault = newMemoryVault()
	}
	service, err := auth.New(auth.Options{Vault: vault, HTTP: g.http})
	if err != nil {
		t.Fatal(err)
	}
	options := feishu.Options{}
	if quickReconnect {
		options.ReconnectDelay = time.Millisecond
		options.MaxReconnectDelay = 5 * time.Millisecond
	}
	controller := uimodel.NewController(uimodel.ControllerConfig{
		Authenticator: service,
		NewClient: func(session model.SessionData) (uimodel.Client, error) {
			options.Session = session
			options.Tickets = service
			options.HTTP = g.http
			options.Dial = localDialer{url: "ws" + strings.TrimPrefix(g.server.URL, "http") + "/ws"}
			options.GatewayURL = g.server.URL + "/im/gateway/"
			return feishu.New(options)
		},
	})
	t.Cleanup(func() { _ = controller.Close() })
	return g, vault, controller
}

// newScenarioTester 挂载与生产窗口相同的内容视图，固定起始时钟。
func newScenarioTester(t *testing.T, controller *uimodel.Controller) (*ui.Tester, *app.App) {
	t.Helper()
	a, err := app.NewWithController(app.Config{}, controller)
	if err != nil {
		t.Fatal(err)
	}
	tester := ui.NewTesterWith(a.NativeView(), 960, 640, ui.TesterOptions{
		Now:         time.Date(2026, 12, 17, 0, 0, 0, 0, time.UTC),
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tester.UseScreenReader()
	return tester, a
}

// scenarioLogin 通过点击驱动登录，与生产按钮路径一致。
func scenarioLogin(t *testing.T, tester *ui.Tester, controller *uimodel.Controller) {
	t.Helper()
	clickNativeUI(t, tester, "Sign in")
	waitNativeUI(t, tester, controller, func(s uimodel.State) bool { return s.SignedIn && !s.Busy })
}

// gatewayUpgrades 返回假网关已完成的 WebSocket 升级次数。
func gatewayUpgrades(g *fakeGateway) int {
	g.http.sendMu.Lock()
	defer g.http.sendMu.Unlock()
	return g.http.upgrades
}

// gatewaySends 返回假网关收到的发送请求数。
func gatewaySends(g *fakeGateway) int {
	g.http.sendMu.Lock()
	defer g.http.sendMu.Unlock()
	return len(g.http.sendBodies)
}

// gatewaySendCounts 按命令号统计假网关收到的网关请求（发送路径恰一次
// cmd 5；会话名解析走 cmd 64，不应计入发送数）。
func gatewaySendCounts(g *fakeGateway) map[string]int {
	g.http.sendMu.Lock()
	defer g.http.sendMu.Unlock()
	counts := map[string]int{}
	for _, cmd := range g.http.sendCommands {
		counts[cmd]++
	}
	return counts
}

// 恢复已过期的保存会话时，原生视图应回到未登录状态并提示重新登录。
func TestNativeHeadlessRestoreWithExpiredSessionShowsSignedOut(t *testing.T) {
	g, vault, controller := buildScenarioController(t, gatewayConfig{}, false, nil)
	tester, _ := newScenarioTester(t, controller)
	expired := model.SessionData{
		Cookies: []model.StoredCookie{{
			Name: "session", Value: "stale-session", Domain: ".feishu.cn", Path: "/messenger/",
			Expires: time.Now().Add(-time.Hour), Secure: true, HTTPOnly: true,
		}},
	}
	raw, err := auth.EncodeCredentials(expired)
	if err != nil {
		t.Fatal(err)
	}
	if err := vault.Set(context.Background(), auth.CredentialKey, raw); err != nil {
		t.Fatal(err)
	}
	if err := controller.Restore(context.Background()); err == nil {
		t.Fatal("过期会话不应恢复登录")
	}
	waitNativeUI(t, tester, controller, func(s uimodel.State) bool {
		return !s.SignedIn && s.Identity == "Not signed in" && s.Status == "Sign in to connect. Saved credentials are unavailable or expired."
	})
	if !tester.HasText("Sign in") || tester.HasText("Connect") {
		t.Fatalf("过期会话视图控件错误: %v", tester.Texts())
	}
	_ = g
}

// 登录失败（例如用户点击取消、手机上取消或轮询失败）时，视图保持未登录并提示重试。
// 处理器与生产 desktop.login 形状一致：先进入控制器，再执行底层二维码登录。
func TestNativeHeadlessLoginFailureShowsRetryStatus(t *testing.T) {
	g, _, controller := buildScenarioController(t, gatewayConfig{}, false, nil)
	tester, a := newScenarioTester(t, controller)
	a.SetLoginHandler(func(ctx context.Context) error {
		return controller.LoginWith(ctx, func(context.Context) (model.SessionData, error) {
			return model.SessionData{}, errors.New("用户取消了扫码登录")
		})
	})
	clickNativeUI(t, tester, "Sign in")
	waitNativeUI(t, tester, controller, func(s uimodel.State) bool {
		return !s.SignedIn && !s.Busy && s.Status == "Sign-in did not complete. Please try again."
	})
	if !tester.HasText("Sign in") || tester.HasText("Connect") {
		t.Fatalf("登录失败后视图控件错误: %v", tester.Texts())
	}
	if gatewayUpgrades(g) != 0 {
		t.Fatal("登录失败不应建立连接")
	}
}

// 客户端工厂失败时，登录流程应提示需要重新登录，而不是进入已登录状态。
func TestNativeHeadlessClientFactoryFailureAsksFreshSignIn(t *testing.T) {
	g := newFakeGatewayWith(t, gatewayConfig{})
	service, err := auth.New(auth.Options{Vault: newMemoryVault(), HTTP: g.http})
	if err != nil {
		t.Fatal(err)
	}
	controller := uimodel.NewController(uimodel.ControllerConfig{
		Authenticator: service,
		NewClient: func(model.SessionData) (uimodel.Client, error) {
			return nil, errors.New("消息客户端不可用")
		},
	})
	t.Cleanup(func() { _ = controller.Close() })
	tester, _ := newScenarioTester(t, controller)
	clickNativeUI(t, tester, "Sign in")
	waitNativeUI(t, tester, controller, func(s uimodel.State) bool {
		return !s.SignedIn && !s.Busy && s.Status == "Session needs a fresh sign-in."
	})
	if !tester.HasText("Sign in") {
		t.Fatalf("客户端工厂失败后视图控件错误: %v", tester.Texts())
	}
}

// 网关拒绝发送请求时，视图应提示未发出并保留草稿。
func TestNativeHeadlessSendFailureKeepsDraftAndReports(t *testing.T) {
	g, _, controller := buildScenarioController(t, gatewayConfig{sendHTTPStatus: 500}, false, nil)
	tester, _ := newScenarioTester(t, controller)
	scenarioLogin(t, tester, controller)
	clickNativeUI(t, tester, "Connect")
	waitNativeUI(t, tester, controller, func(s uimodel.State) bool {
		return s.Connection == model.Connected && s.ActiveChatID == "oc_chat" && !s.Busy
	})
	clickNativeUI(t, tester, "Message text")
	tester.Type("failed-reply")
	waitNativeUI(t, tester, controller, func(s uimodel.State) bool { return s.Draft == "failed-reply" })
	clickNativeUI(t, tester, "Send")
	waitNativeUI(t, tester, controller, func(s uimodel.State) bool {
		return !s.Busy && s.Status == "Message was not sent." && s.Draft == "failed-reply"
	})
	if strings.Contains(controller.State().Transcript, "You: failed-reply") {
		t.Fatalf("失败发送不应进入消息记录: %q", controller.State().Transcript)
	}
	// 会话名解析是异步路径：先等 cmd 64 到达再断言发送恰一次。
	counts := waitGatewayCommand(t, g, "64")
	if counts["5"] != 1 {
		t.Fatalf("发送请求应到达网关一次: counts=%v", counts)
	}
	if gatewayUpgrades(g) != 1 {
		t.Fatalf("发送失败不应重建连接: upgrades=%d", gatewayUpgrades(g))
	}
}

// 非文本推送按类型展示：POST 显示标题/富文本提取，IMAGE 显示 [图片] 占位；
// 无法解析的坏帧被跳过且不影响后续推送，文本消息仍正常显示（P1 接收广度
// 后的行为，不做媒体下载/渲染）。
func TestNativeHeadlessShowsNonTextPlaceholderAndSkipsJunk(t *testing.T) {
	_, _, controller := buildScenarioController(t, gatewayConfig{extraPushes: [][]byte{
		nonTextPush("om_post", "ou_rich"),
		pushFrame("sid-sc-image", buildImagePush("om_image_sc", "oc_chat", "ou_image", proto.ChatP2P)),
		unknownPush(),
	}}, false, nil)
	tester, _ := newScenarioTester(t, controller)
	scenarioLogin(t, tester, controller)
	clickNativeUI(t, tester, "Connect")
	waitNativeUI(t, tester, controller, func(s uimodel.State) bool {
		return s.Connection == model.Connected && s.ActiveChatID == "oc_chat" &&
			strings.Contains(s.Transcript, "ou_rich: card") &&
			strings.Contains(s.Transcript, "ou_image: [图片]") &&
			strings.Contains(s.Transcript, "ou_peer: fake-hello")
	})
	if !nativeAnnouncementContains(tester, "ou_image: [图片]") {
		t.Fatalf("原生视图未宣告非文本占位: %v", tester.Texts())
	}
}

// 网关异常关闭连接后，客户端应按退避策略自动重连，无需用户操作。
func TestNativeHeadlessReconnectsAfterAbnormalWebSocketClose(t *testing.T) {
	g, _, controller := buildScenarioController(t, gatewayConfig{dropAfterPush: true}, true, nil)
	tester, _ := newScenarioTester(t, controller)
	scenarioLogin(t, tester, controller)
	clickNativeUI(t, tester, "Connect")
	waitNativeUI(t, tester, controller, func(s uimodel.State) bool {
		return s.Connection == model.Connected
	})
	// 首条推送后网关立即异常关闭；客户端应自动重连并重新达到 Connected。
	// 不要求中间态恰好只有一次升级：快速重连时两次升级可能先于观察完成。
	waitNativeUI(t, tester, controller, func(s uimodel.State) bool {
		return s.Connection == model.Connected && !s.Busy && gatewayUpgrades(g) >= 2
	})
	if !nativeAnnouncementContains(tester, "ou_peer: fake-hello") {
		t.Fatalf("重连后的推送应继续显示: %q", controller.State().Transcript)
	}
	clickNativeUI(t, tester, "Disconnect")
	waitNativeUI(t, tester, controller, func(s uimodel.State) bool {
		return s.Connection == model.Disconnected && s.Status == "Disconnected."
	})
}

// 凭据删除失败时退出登录应保留会话并提示，删除恢复后可再次退出登录。
func TestNativeHeadlessSignOutRetriesAfterVaultDeleteFailure(t *testing.T) {
	g, vault, controller := buildScenarioController(t, gatewayConfig{}, false, &flakyVault{memoryVault: newMemoryVault()})
	flaky, ok := vault.(*flakyVault)
	if !ok {
		t.Fatal("凭据库应为 flakyVault")
	}
	tester, _ := newScenarioTester(t, controller)
	scenarioLogin(t, tester, controller)
	clickNativeUI(t, tester, "Connect")
	waitNativeUI(t, tester, controller, func(s uimodel.State) bool { return s.Connection == model.Connected && !s.Busy })
	flaky.mu.Lock()
	flaky.failDelete = true
	flaky.mu.Unlock()
	clickNativeUI(t, tester, "Sign out")
	waitNativeUI(t, tester, controller, func(s uimodel.State) bool {
		return s.SignedIn && !s.Busy && s.Status == "Could not clear saved credentials."
	})
	if _, err := vault.Get(context.Background(), auth.CredentialKey); err != nil {
		t.Fatalf("凭据删除失败时应保留凭据: %v", err)
	}
	flaky.mu.Lock()
	flaky.failDelete = false
	flaky.mu.Unlock()
	clickNativeUI(t, tester, "Sign out")
	waitNativeUI(t, tester, controller, func(s uimodel.State) bool {
		return !s.SignedIn && s.Identity == "Not signed in" && s.Connection == model.Disconnected && s.Status == "Signed out."
	})
	if _, err := vault.Get(context.Background(), auth.CredentialKey); err == nil {
		t.Fatal("退出登录成功后不应保留凭据")
	}
	_ = g
}

// nonTextPush 构造一条同会话内的 POST（type=2）推送帧：content 恰好是
// PostContent.title 编码，显示为提取出的标题文本。
func nonTextPush(id, sender string) []byte {
	content := wireBytes(1, []byte("card"))
	message := wireBytes(1, []byte(id))
	message = append(message, wireVarint(2, 2)...) // 非 MessageText 的消息类型
	message = append(message, wireBytes(3, []byte(sender))...)
	message = append(message, wireVarint(4, 1)...)
	message = append(message, wireBytes(5, content)...)
	message = append(message, wireBytes(10, []byte("oc_chat"))...)
	message = append(message, wireVarint(46, proto.ChatP2P)...)
	entry := wireBytes(1, []byte(id))
	entry = append(entry, wireBytes(2, message)...)
	return proto.WrapFrame(proto.Packet{SID: "sid-non-text", PayloadType: proto.PayloadPB, Command: proto.CommandPush, Payload: wireBytes(1, entry)}, time.Unix(1, 0))
}

// unknownPush 构造一条负载无法解析的推送帧。
func unknownPush() []byte {
	return proto.WrapFrame(proto.Packet{SID: "sid-junk", PayloadType: proto.PayloadPB, Command: proto.CommandPush, Payload: []byte{0xff, 0xff}}, time.Unix(2, 0))
}

// flakyVault 在开关打开时让凭据删除失败，用于验证删除失败路径。
type flakyVault struct {
	*memoryVault
	mu         sync.Mutex
	failDelete bool
}

func (v *flakyVault) Delete(ctx context.Context, key string) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.failDelete {
		return errors.New("凭据存储被占用")
	}
	return v.memoryVault.Delete(ctx, key)
}

// 群聊文本到达 → 会话列表出现条目（cmd 64 解析群名 + 未读计数）→ 点击列表
// 条目切换活动会话 → 消息区渲染群聊消息（会话头显示群名）。
func TestNativeHeadlessGroupChatSwitchViaChatList(t *testing.T) {
	cfg := gatewayConfig{
		skipDefaultPush: true,
		extraPushes: [][]byte{
			pushFrame("sid-sc-p2p", buildChatTextPush("om_p2p", "oc_chat", "ou_peer", "私聊-您好", proto.ChatP2P)),
			pushFrame("sid-sc-group", buildGroupTextPush("om_group", "oc_group", "ou_groupie", "群聊-您好")),
		},
		pullChats: func(body []byte) []byte {
			return pullChatsResponse(t, map[string]*pbentities.Chat{
				"oc_group": {Id: goproto.String("oc_group"), Name: goproto.String("研发群"),
					Type: pbentities.Chat_GROUP.Enum()},
			})
		},
	}
	_, _, controller := buildScenarioController(t, cfg, false, nil)
	tester, _ := newScenarioTester(t, controller)
	scenarioLogin(t, tester, controller)
	clickNativeUI(t, tester, "Connect")
	waitNativeUI(t, tester, controller, func(s uimodel.State) bool {
		return s.Connection == model.Connected && s.ActiveChatID == "oc_chat"
	})
	// 群聊条目解析出名称且带未读，列表按钮文案应为 “研发群 (1)”。
	waitNativeUI(t, tester, controller, func(s uimodel.State) bool {
		for _, chat := range s.Chats {
			if chat.ID == "oc_group" && chat.Name == "研发群" && chat.Unread == 1 {
				return true
			}
		}
		return false
	})
	clickNativeUI(t, tester, "研发群 (1)")
	waitNativeUI(t, tester, controller, func(s uimodel.State) bool {
		return s.ActiveChatID == "oc_group" && strings.Contains(s.Transcript, "ou_groupie: 群聊-您好")
	})
	if !nativeAnnouncementContains(tester, "ou_groupie: 群聊-您好") {
		t.Fatalf("原生视图未宣告群聊消息: %v", tester.Texts())
	}
	if !tester.HasText("研发群") {
		t.Fatalf("会话头应显示群名: %v", tester.Texts())
	}
	// 切换后群聊未读清零，列表按钮文案回退为群名。
	waitNativeUI(t, tester, controller, func(s uimodel.State) bool {
		for _, chat := range s.Chats {
			if chat.ID == "oc_group" {
				return chat.Unread == 0 && chat.Active
			}
		}
		return false
	})
	if tester.HasText("研发群 (1)") {
		t.Fatalf("切换后未读应清零: %v", tester.Texts())
	}
}
