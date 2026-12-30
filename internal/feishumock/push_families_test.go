package feishumock_test

// M3b 验收（推送族）：cmd 6 gzip、27 回应事件、41 已读回执、134→cmd 8、
// 6000→cmd 12001，以及异常断开后的自动重连。

import (
	"context"
	"testing"
	"time"

	"github.com/billgone/feicraft/internal/auth"
	"github.com/billgone/feicraft/internal/feishu"
	"github.com/billgone/feicraft/internal/feishumock"
	"github.com/billgone/feicraft/internal/model"
	"github.com/billgone/feicraft/internal/netenv"
)

// authServiceFor 构造经 Mock 的认证服务（轮询无真实等待）。
func authServiceFor(t *testing.T, redirection netenv.Redirection) (*auth.Service, error) {
	t.Helper()
	return auth.New(auth.Options{
		Vault:      &memVault{},
		HTTP:       redirection.AuthHTTPClient(),
		LoginPacer: func(context.Context) {},
	})
}

// journalHasCommand 检查 journal 是否出现指定命令（含 WS 上行）。
func journalHasCommand(entries []feishumock.JournalEntry, command string) bool {
	for _, e := range entries {
		if e.Command == command {
			return true
		}
	}
	return false
}

func TestMockPushFamiliesAndReconnect(t *testing.T) {
	server, profile := startMock(t)
	redirection, err := netenv.NewRedirection(profile)
	if err != nil {
		t.Fatal(err)
	}
	vault := &memVault{}
	service, err := authServiceFor(t, redirection)
	if err != nil {
		t.Fatal(err)
	}
	_ = vault
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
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
	go func() { _ = client.Run(ctx) }()
	waitFor(t, 10*time.Second, func() bool { return client.State() == model.Connected }, "首次连接")

	// 1) gzip 编码的 cmd 6 仍可解压接收。
	if err := server.PushMessageEncoded(testP2PChat, testPeerUser, "gzip 推送", "gzip"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 10*time.Second, func() bool {
		select {
		case msg := <-client.Messages():
			return msg.Text == "gzip 推送"
		default:
			return false
		}
	}, "gzip cmd 6 推送")

	// 2) cmd 27 回应事件（先造一条回应，再触发推送）。
	server.PutReactionForTest("740000000000000101", testPeerUser)
	if err := server.PushReactionEvent("740000000000000101"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 10*time.Second, func() bool {
		select {
		case ev := <-client.ReactionEvents():
			return ev.MessageID == "740000000000000101" && len(ev.Reactions) == 1
		default:
			return false
		}
	}, "cmd 27 回应事件")

	// 3) cmd 41 已读回执。
	if err := server.PushReadReceipt(testP2PChat, "740000000000000114", 1); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 10*time.Second, func() bool {
		select {
		case rc := <-client.ReadReceipts():
			return rc.MessageID == "740000000000000114" && rc.ChatID == testP2PChat
		default:
			return false
		}
	}, "cmd 41 已读回执")

	// 4) cmd 6000 → 客户端按 sid 走 cmd 12001 补拉。
	if err := server.PushSidOnly(); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 10*time.Second, func() bool {
		return journalHasCommand(server.Journal(), "12001")
	}, "cmd 6000 触发 12001 补拉")

	// 5) cmd 134 → 客户端按 id 走 cmd 8 补齐。
	if err := server.PushBatchCopy(testGroup); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 10*time.Second, func() bool {
		return journalHasCommand(server.Journal(), "8")
	}, "cmd 134 触发 cmd 8 补拉")

	// 6) 异常断开 → 自动重连恢复 Connected。
	server.CloseConns(true)
	waitFor(t, 20*time.Second, func() bool {
		return client.State() == model.Connected
	}, "异常断开后重连")
}
