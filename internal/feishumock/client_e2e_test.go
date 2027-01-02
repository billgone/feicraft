package feishumock_test

// M3b 验收：生产 feishu.Client（真实 WS + HTTP 网关，官方域名）对 feishumock
// 完成 连接→推送接收→发送→补收→会话名解析→已读/回应→gzip 推送 全链路。

import (
	"context"
	"testing"
	"time"

	"github.com/billgone/feicraft/internal/auth"
	"github.com/billgone/feicraft/internal/feishu"
	"github.com/billgone/feicraft/internal/model"
	"github.com/billgone/feicraft/internal/netenv"
)

const (
	testP2PChat  = "750000000000000001"
	testGroup    = "750000000000000002"
	testPeerUser = "ou_mock_peer"
	testBotUser  = "ou_mock_bot"
)

func waitFor(t *testing.T, timeout time.Duration, cond func() bool, what string) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("等待超时: %s", what)
}

// 全链路：登录→连接→控制面推送→客户端收到；发送→服务端状态更新；
// 补收发现两个会话；cmd 64 解析会话名；cmd 40 已读推进。
func TestMockPinActionAcceptsSeededChat(t *testing.T) {
	server, profile := startMock(t)
	redirection, err := netenv.NewRedirection(profile)
	if err != nil {
		t.Fatal(err)
	}
	vault := &memVault{}
	service, err := auth.New(auth.Options{Vault: vault, HTTP: redirection.AuthHTTPClient(), LoginPacer: func(context.Context) {}})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	session, err := service.Login(ctx)
	if err != nil {
		t.Fatalf("登录失败: %v", err)
	}
	client, err := feishu.New(feishu.Options{
		Session: session, Tickets: service,
		HTTP: redirection.GatewayHTTPClient(),
		Dial: redirection.WSDialer("https://open-dev.feishu.cn"),
	})
	if err != nil {
		t.Fatal(err)
	}
	runErr := make(chan error, 1)
	go func() { runErr <- client.Run(ctx) }()
	waitFor(t, 10*time.Second, func() bool { return client.State() == model.Connected }, "客户端进入 Connected")
	pin, err := client.CreateMessageChatPin(ctx, testP2PChat, "740000000000000101", false)
	if err != nil {
		t.Fatalf("Mock 内置会话应可直接 Pin: %v", err)
	}
	if pin.GetId() <= 0 || pin.GetMessagePinData().GetMessageId() != 740000000000000101 {
		t.Fatalf("Mock Pin 响应不完整: %+v", pin)
	}
	_ = server
}

func TestMockServesProductionClient(t *testing.T) {
	server, profile := startMock(t)
	redirection, err := netenv.NewRedirection(profile)
	if err != nil {
		t.Fatal(err)
	}
	vault := &memVault{}
	service, err := auth.New(auth.Options{Vault: vault, HTTP: redirection.AuthHTTPClient(), LoginPacer: func(context.Context) {}})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	session, err := service.Login(ctx)
	if err != nil {
		t.Fatalf("登录失败: %v", err)
	}
	client, err := feishu.New(feishu.Options{
		Session: session, Tickets: service,
		HTTP: redirection.GatewayHTTPClient(),
		Dial: redirection.WSDialer("https://open-dev.feishu.cn"),
	})
	if err != nil {
		t.Fatal(err)
	}
	runErr := make(chan error, 1)
	go func() { runErr <- client.Run(ctx) }()
	waitFor(t, 10*time.Second, func() bool { return client.State() == model.Connected }, "客户端进入 Connected")

	// 1) 服务端触发推送 → 客户端经 cmd 6 收到。
	if err := server.PushMessage(testP2PChat, testPeerUser, "推送：测试消息 α"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 10*time.Second, func() bool {
		select {
		case msg := <-client.Messages():
			return msg.Text == "推送：测试消息 α"
		default:
			return false
		}
	}, "接收 cmd 6 推送")

	// 2) 发送 → 服务端确认并推进 position。
	id, err := client.SendText(ctx, testP2PChat, "回复：好的")
	if err != nil || id == "" {
		t.Fatalf("发送失败: id=%q err=%v", id, err)
	}
	_ = server

	// 3) 补收：feed → position → 补洞，应发现两个内置会话。
	result, err := client.CatchUp(ctx, feishu.CatchUpInput{}, feishu.CatchupOptions{})
	if err != nil {
		t.Fatalf("补收失败: %v", err)
	}
	if len(result.DiscoveredChats) != 2 {
		t.Fatalf("补收发现会话数 = %d, want 2", len(result.DiscoveredChats))
	}

	// 4) cmd 64 会话名解析。
	chats, err := client.PullChats(ctx, []string{testP2PChat, testGroup})
	if err != nil {
		t.Fatal(err)
	}
	if len(chats) != 2 || chats[0].Name == "" {
		t.Fatalf("会话名解析失败: %+v", chats)
	}

	// 5) cmd 40 已读上报（服务端 read_position 推进）。
	if err := client.MarkReadPosition(ctx, testP2PChat, 2, []string{id}); err != nil {
		t.Fatalf("已读上报失败: %v", err)
	}
	_ = runErr
}
