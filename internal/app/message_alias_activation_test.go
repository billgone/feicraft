package app

import (
	"context"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/billgone/feicraft/internal/feishu"
	coremodel "github.com/billgone/feicraft/internal/model"
	"github.com/billgone/feicraft/internal/store"
	uimodel "github.com/billgone/feicraft/internal/ui/model"

	"github.com/egoist/mygo/ui"
)

// 迭代 014 M4b（app 渲染层）：会话激活对缓存命中（user_cache 已有名字与头像）
// 的发送者补拉 cmd 46 后，消息流发送者名按官方格式渲染"名字（别名）"；
// 别名为空仅显示名字、不追加括号。修复前缓存命中用户永不拉资料，别名缺失。

// aliasActivationChat 实现控制器 Client 与成员资料能力（cmd 46），记录请求
// 供断言；其余能力按最小实现。
type aliasActivationChat struct {
	mu       sync.Mutex
	messages chan coremodel.Message
	state    coremodel.ConnectionState
	calls    [][]string
	profiles []feishu.Profile
}

func (c *aliasActivationChat) Run(context.Context) error { return nil }
func (c *aliasActivationChat) Disconnect() error         { return nil }
func (c *aliasActivationChat) SendText(context.Context, string, string) (string, error) {
	return "", nil
}
func (c *aliasActivationChat) Messages() <-chan coremodel.Message { return c.messages }
func (c *aliasActivationChat) State() coremodel.ConnectionState   { return c.state }
func (c *aliasActivationChat) PullChats(context.Context, []string) ([]coremodel.ChatInfo, error) {
	return nil, nil
}

func (c *aliasActivationChat) PullChattersByIds(_ context.Context, ids []string) ([]feishu.Profile, error) {
	c.mu.Lock()
	c.calls = append(c.calls, append([]string(nil), ids...))
	profiles := c.profiles
	c.mu.Unlock()
	return profiles, nil
}

func (c *aliasActivationChat) chatterCallCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.calls)
}

func TestChatActivationRendersCachedSenderAlias(t *testing.T) {
	ctx := context.Background()
	st, err := store.OpenSQLite(filepath.Join(t.TempDir(), "messages.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	// 预置缓存齐全（display_name 与头像 URL 均非空——现有跳过条件命中的形态）
	// 的两个发送者与会话消息；本人缓存让自动连接的本人资料补拉保持静默。
	for _, user := range []store.UserCache{
		{AccountID: "ou_self", UserID: "ou_self", DisplayName: "羌翼亭", AvatarURL: "https://cdn.example.test/self.png"},
		{AccountID: "ou_self", UserID: "ou_li", DisplayName: "李乐乐", AvatarURL: "https://cdn.example.test/li.png"},
		{AccountID: "ou_self", UserID: "ou_wang", DisplayName: "王五", AvatarURL: "https://cdn.example.test/wang.png"},
	} {
		if err := st.UpsertUser(ctx, user); err != nil {
			t.Fatal(err)
		}
	}
	seededAt := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	for _, row := range []store.Message{
		{AccountID: "ou_self", ChatID: "oc_team", MessageID: "om_1", SenderID: "ou_li",
			TextSummary: "大家好", Position: 1, Origin: store.OriginHistory, CreatedAt: seededAt},
		{AccountID: "ou_self", ChatID: "oc_team", MessageID: "om_2", SenderID: "ou_wang",
			TextSummary: "收到", Position: 2, Origin: store.OriginHistory, CreatedAt: seededAt.Add(time.Minute)},
	} {
		if _, err := st.Append(ctx, row); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.UpsertChat(ctx, "ou_self", "oc_team", "研发群", int(coremodel.ChatTypeGroup)); err != nil {
		t.Fatal(err)
	}
	client := &aliasActivationChat{
		messages: make(chan coremodel.Message, 4),
		state:    coremodel.Connected,
		profiles: []feishu.Profile{
			{ID: "ou_li", Name: "李乐乐", Alias: "lilele", AvatarURL: "https://cdn.example.test/li.png"},
			{ID: "ou_wang", Name: "王五", AvatarURL: "https://cdn.example.test/wang.png"},
		},
	}
	controller := uimodel.NewController(uimodel.ControllerConfig{
		Authenticator: serviceTestAuth{},
		NewClient:     func(coremodel.SessionData) (uimodel.Client, error) { return client, nil },
		Store:         st,
	})
	defer controller.Close()
	if err := controller.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	a, err := NewWithController(Config{}, controller)
	if err != nil {
		t.Fatal(err)
	}
	tester := ui.NewTesterWith(a.NativeView(), 960, 640, ui.TesterOptions{
		Now:         seededAt.Add(2 * time.Minute),
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tester.Frame()
	// 修复前：缓存命中发送者不进 cmd 46，别名永远缺失（红）。
	if client.chatterCallCount() != 0 {
		t.Fatalf("Restore 后未打开会话不得请求 cmd 46: %v", client.chatterCallCount())
	}
	// 点击聊天列表会话（真实打开路径），触发会话激活补拉。
	if err := tester.Click("研发群"); err != nil {
		t.Fatalf("点击会话失败: %v; 视图=%v", err, tester.Texts())
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		tester.Frame()
		if tester.HasText("李乐乐（lilele）") {
			break
		}
		runtime.Gosched()
	}
	if !tester.HasText("李乐乐（lilele）") {
		t.Fatalf("发送者名应渲染 名字（别名）: %v", tester.Texts())
	}
	// 别名为空的发送者仅显示名字，不追加括号。
	if tester.HasText("王五（") {
		t.Fatalf("别名空不应追加括号: %v", tester.Texts())
	}
	if !tester.HasText("王五") {
		t.Fatalf("别名空发送者应仅显示名字: %v", tester.Texts())
	}
	if client.chatterCallCount() == 0 {
		t.Fatal("会话激活必须触发 cmd 46 补拉")
	}
}
