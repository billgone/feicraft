package model

import (
	"context"
	"testing"
	"time"

	"github.com/billgone/feicraft/internal/feishu"
	coremodel "github.com/billgone/feicraft/internal/model"
	"github.com/billgone/feicraft/internal/store"
)

// 迭代 014 M4b：会话激活（SelectChat/OpenChat）对当前窗口消息主动补拉发送者
// 资料。缓存已有名字+头像的用户（旧二进制写入的 user_cache）此前永不拉 cmd 46，
// 别名（alias=19）拿不到，发送者名无法显示"名字（别名）"。

// seedAliasActivationStore 预置两个缓存齐全（display_name 与头像 URL 均非空，
// 即现有跳过条件命中的形态）的发送者、两条消息与会话行。
func seedAliasActivationStore(t *testing.T, messageStore *recordingStore) {
	t.Helper()
	ctx := context.Background()
	for _, user := range []store.UserCache{
		// 本人缓存齐全：真机 user_cache 同样缓存本人资料，且既有语义下本人
		// 豁免由补收/连接路径覆盖（TestConnectionResolvesSelfProfileOnce 钉住）。
		{AccountID: "ou_self", UserID: "ou_self", DisplayName: "羌翼亭", AvatarURL: "https://cdn.example.test/self.png"},
		{AccountID: "ou_self", UserID: "ou_li", DisplayName: "李乐乐", AvatarURL: "https://cdn.example.test/li.png"},
		{AccountID: "ou_self", UserID: "ou_wang", DisplayName: "王五", AvatarURL: "https://cdn.example.test/wang.png"},
	} {
		if err := messageStore.UpsertUser(ctx, user); err != nil {
			t.Fatal(err)
		}
	}
	for _, row := range []store.Message{
		{AccountID: "ou_self", ChatID: "oc_team", MessageID: "om_1", SenderID: "ou_li",
			TextSummary: "大家好", Position: 1, Origin: store.OriginHistory,
			CreatedAt: time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)},
		{AccountID: "ou_self", ChatID: "oc_team", MessageID: "om_2", SenderID: "ou_wang",
			TextSummary: "收到", Position: 2, Origin: store.OriginHistory,
			CreatedAt: time.Date(2026, 12, 18, 10, 1, 0, 0, time.UTC)},
	} {
		if _, err := messageStore.Append(ctx, row); err != nil {
			t.Fatal(err)
		}
	}
	if err := messageStore.UpsertChat(ctx, "ou_self", "oc_team", "研发群", int(coremodel.ChatTypeGroup)); err != nil {
		t.Fatal(err)
	}
}

// aliasActivationProfiles 构造 cmd 46 返回：李乐乐带别名 lilele；王五别名
// 为空（官方语义"无别名"，渲染仅名字）。
func aliasActivationProfiles() []feishu.Profile {
	return []feishu.Profile{
		{ID: "ou_li", Name: "李乐乐", Alias: "lilele", AvatarURL: "https://cdn.example.test/li.png"},
		{ID: "ou_wang", Name: "王五", AvatarURL: "https://cdn.example.test/wang.png"},
	}
}

// M4b 红：缓存已有名字+头像的发送者在 OpenChat 后必须补拉 cmd 46，否则
// Profile.Alias 永远拿不到；本代 memberAttempts 防重保证只拉一次。
func TestOpenChatPullsCachedSenderAlias(t *testing.T) {
	ctx := context.Background()
	messageStore := newRecordingStore(t)
	seedAliasActivationStore(t, messageStore)
	chat := newBackfillChat()
	chat.state = coremodel.Connected
	chat.profiles = aliasActivationProfiles()
	controller := NewController(ControllerConfig{
		Authenticator: &fakeAuth{data: validSession()},
		NewClient:     func(coremodel.SessionData) (Client, error) { return chat, nil },
		Store:         messageStore,
	})
	defer controller.Close()
	if err := controller.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	// 修复前：缓存命中的发送者被跳过，打开会话后 cmd 46 计数为 0（红）。
	if err := controller.OpenChat("oc_team", ""); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if len(chat.chatterCallsFlat()) >= 2 {
			break
		}
		time.Sleep(time.Millisecond)
	}
	flat := chat.chatterCallsFlat()
	if len(flat) != 2 {
		t.Fatalf("OpenChat 应对窗口内缓存发送者补拉 cmd 46: %v", flat)
	}
	if flat[0] != "ou_li" || flat[1] != "ou_wang" {
		t.Fatalf("cmd 46 应覆盖两个发送者: %v", flat)
	}
	profile, ok := controller.ProfileOf("ou_li")
	if !ok || profile.Alias != "lilele" {
		t.Fatalf("李乐乐别名未解析: ok=%v profile=%+v", ok, profile)
	}
	profile, ok = controller.ProfileOf("ou_wang")
	if !ok || profile.Alias != "" || profile.Name != "王五" {
		t.Fatalf("王五资料缺失或别名语义错误: ok=%v profile=%+v", ok, profile)
	}
	// 本代防重：再次打开不重复请求。
	if err := controller.OpenChat("oc_team", ""); err != nil {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond)
	if len(chat.chatterCallsFlat()) != 2 {
		t.Fatalf("本代重复打开不得重复请求 cmd 46: %v", chat.chatterCallsFlat())
	}
}

// M4b：SelectChat（聊天列表点击的真实打开路径）同样触发缓存发送者补拉，
// 且已解析用户本代不再重复请求。
func TestSelectChatPullsCachedSenderAlias(t *testing.T) {
	ctx := context.Background()
	messageStore := newRecordingStore(t)
	seedAliasActivationStore(t, messageStore)
	chat := newBackfillChat()
	chat.state = coremodel.Connected
	chat.profiles = aliasActivationProfiles()
	controller := NewController(ControllerConfig{
		Authenticator: &fakeAuth{data: validSession()},
		NewClient:     func(coremodel.SessionData) (Client, error) { return chat, nil },
		Store:         messageStore,
	})
	defer controller.Close()
	if err := controller.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	if err := controller.SelectChat("oc_team"); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if len(chat.chatterCallsFlat()) >= 2 {
			break
		}
		time.Sleep(time.Millisecond)
	}
	flat := chat.chatterCallsFlat()
	if len(flat) != 2 || flat[0] != "ou_li" || flat[1] != "ou_wang" {
		t.Fatalf("SelectChat 应对缓存发送者补拉 cmd 46: %v", flat)
	}
	if profile, ok := controller.ProfileOf("ou_li"); !ok || profile.Alias != "lilele" {
		t.Fatalf("李乐乐别名未解析: ok=%v profile=%+v", ok, profile)
	}
	if err := controller.SelectChat("oc_team"); err != nil {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond)
	if len(chat.chatterCallsFlat()) != 2 {
		t.Fatalf("已解析发送者本代不得重复请求: %v", chat.chatterCallsFlat())
	}
}
