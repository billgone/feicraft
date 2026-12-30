package model

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/billgone/feicraft/internal/feishu"
	coremodel "github.com/billgone/feicraft/internal/model"
	pbentities "github.com/billgone/feicraft/internal/pb/entities/entities"
	"github.com/billgone/feicraft/internal/store"
	"google.golang.org/protobuf/proto"
)

// TestMemberResolutionPersistsFullProfileAndAvatars 验证 cmd 46 返回的头像、
// 类型与部门信息完整落库，并回填不同会话的消息记录。
func TestMemberResolutionPersistsFullProfileAndAvatars(t *testing.T) {
	ctx := context.Background()
	messageStore := newUserUpsertCapture(t)
	chat := newChatterChat()
	chat.state = coremodel.Connected
	chat.profiles = []feishu.Profile{{
		ID: "ou_a", Name: "张三", AvatarKey: "avatar-key", AvatarURL: "https://cdn.example.test/avatar.png",
		Type: pbentities.ChatterType_USER,
		Departments: []*pbentities.Department{{
			Id: proto.String("dept_1"), Name: proto.String("研发部"),
		}},
	}}
	chat.result = &feishu.CatchUpResult{MissingMessages: []feishu.CatchUpMessage{
		{Message: coremodel.Message{ID: "om_a", ChatID: "oc_a", SenderID: "ou_a", Text: "甲消息", Position: 1, ChatType: coremodel.ChatTypeGroup, CreatedAt: time.Now().UTC().Add(-time.Minute)}},
		{Message: coremodel.Message{ID: "om_b", ChatID: "oc_b", SenderID: "ou_a", Text: "乙消息", Position: 1, ChatType: coremodel.ChatTypeGroup, CreatedAt: time.Now().UTC()}},
	}}
	controller := NewController(ControllerConfig{
		Authenticator: &fakeAuth{data: validSession()},
		NewClient:     func(coremodel.SessionData) (Client, error) { return chat, nil },
		Store:         messageStore,
		Catchup:       feishu.DefaultCatchupOptions(),
	})
	defer controller.Close()
	if err := controller.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	controller.ConnectionReady(chat)
	waitFor(t, controller, func(s State) bool {
		a := controller.ChatMessages("oc_a")
		b := controller.ChatMessages("oc_b")
		return len(a) == 1 && len(b) == 1 && a[0].SenderAvatar != "" && b[0].SenderAvatar != ""
	})
	for _, chatID := range []string{"oc_a", "oc_b"} {
		log := controller.ChatMessages(chatID)
		if log[0].SenderName != "张三" || log[0].SenderAvatar != "https://cdn.example.test/avatar.png" {
			t.Fatalf("%s 消息资料回填不完整: %+v", chatID, log[0])
		}
	}
	waitForUserUpsert(t, messageStore, "ou_self", "ou_a", "张三")
	for _, call := range messageStore.userUpsertCalls() {
		if call.userID != "ou_a" {
			continue
		}
		if call.avatarKey != "avatar-key" || call.avatarURL != "https://cdn.example.test/avatar.png" || call.userType != int(pbentities.ChatterType_USER) {
			t.Fatalf("用户缓存头像或类型缺失: %+v", call)
		}
		if len(call.departments) != 1 || call.departments[0] != "dept_1" {
			t.Fatalf("用户缓存部门缺失: %+v", call)
		}
		return
	}
	t.Fatal("未找到成员用户缓存写入")
}

// TestResolvedAvatarBackfillsAcrossChatsOnSelect 验证会话 A 解析出的头像，
// 切换到含同一发送者的会话 B 时无需再次请求即可显示。
func TestResolvedAvatarBackfillsAcrossChatsOnSelect(t *testing.T) {
	ctx := context.Background()
	messageStore := newRecordingStore(t)
	seedStoreMessage(t, messageStore, "oc_a", "om_a", "ou_x", "甲消息", 1)
	seedStoreMessage(t, messageStore, "oc_b", "om_b", "ou_x", "乙消息", 1)
	chat := newChatterChat()
	chat.state = coremodel.Connected
	chat.profiles = []feishu.Profile{{ID: "ou_x", Name: "桑运昌", AvatarURL: "https://cdn.example.test/x.png"}}
	controller := NewController(ControllerConfig{
		Authenticator: &fakeAuth{data: validSession()},
		NewClient:     func(coremodel.SessionData) (Client, error) { return chat, nil },
		Store:         messageStore,
	})
	defer controller.Close()
	if err := controller.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	if err := controller.SelectChat("oc_a"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, controller, func(s State) bool {
		log := controller.ChatMessages("oc_a")
		return len(log) == 1 && log[0].SenderAvatar != ""
	})
	if err := controller.SelectChat("oc_b"); err != nil {
		t.Fatal(err)
	}
	log := controller.ChatMessages("oc_b")
	if len(log) != 1 || log[0].SenderAvatar != "https://cdn.example.test/x.png" {
		t.Fatalf("跨会话头像未回填: %+v", log)
	}
	if calls := chat.chatterCalls(); len(calls) != 1 {
		t.Fatalf("跨会话回填不得重复请求 cmd 46: %v", calls)
	}
}

// TestP2PPeerResolutionPersistsAvatarAndBackfillsMessage 验证单聊对端资料
// 解析同样保留头像并回填消息记录。
func TestP2PPeerResolutionPersistsAvatarAndBackfillsMessage(t *testing.T) {
	ctx := context.Background()
	messageStore := newUserUpsertCapture(t)
	seedStoreMessage(t, messageStore.recordingStore, "oc_p", "om_p", "ou_peer", "私聊消息", 1)
	if err := messageStore.UpsertChat(ctx, "ou_self", "oc_p", "", int(coremodel.ChatTypeP2P)); err != nil {
		t.Fatal(err)
	}
	chat := newP2PBatchChat()
	chat.state = coremodel.Connected
	chat.fakeChat.chats = map[string]coremodel.ChatInfo{"oc_p": {ID: "oc_p", OwnerID: "ou_peer"}}
	chat.profiles = []feishu.Profile{{ID: "ou_peer", Name: "桑运昌", AvatarURL: "https://cdn.example.test/peer.png"}}
	controller := NewController(ControllerConfig{
		Authenticator: &fakeAuth{data: validSession()},
		NewClient:     func(coremodel.SessionData) (Client, error) { return chat, nil },
		Store:         messageStore,
		Catchup:       feishu.DefaultCatchupOptions(),
	})
	defer controller.Close()
	if err := controller.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	if err := controller.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	waitFor(t, controller, func(s State) bool {
		log := controller.ChatMessages("oc_p")
		return len(log) == 1 && log[0].SenderAvatar != ""
	})
	log := controller.ChatMessages("oc_p")
	if log[0].SenderName != "桑运昌" || log[0].SenderAvatar != "https://cdn.example.test/peer.png" {
		t.Fatalf("P2P 消息头像未回填: %+v", log[0])
	}
	waitForUserUpsert(t, messageStore, "ou_self", "ou_peer", "桑运昌")
	for _, call := range messageStore.userUpsertCalls() {
		if call.userID == "ou_peer" && call.avatarURL != "https://cdn.example.test/peer.png" {
			t.Fatalf("P2P 用户缓存头像缺失: %+v", call)
		}
	}
}

// TestConnectionResolvesSelfProfileOnce 验证连接后按 accountID 请求本人
// 资料，头像回填本人消息，重复连接就绪或选中会话不重复请求。
func TestConnectionResolvesSelfProfileOnce(t *testing.T) {
	ctx := context.Background()
	messageStore := newUserUpsertCapture(t)
	seedStoreMessage(t, messageStore.recordingStore, "oc_group", "om_self", "ou_self", "自己消息", 1)
	if err := messageStore.UpsertChat(ctx, "ou_self", "oc_group", "研发群", int(coremodel.ChatTypeGroup)); err != nil {
		t.Fatal(err)
	}
	chat := newChatterChat()
	chat.state = coremodel.Connected
	chat.profiles = []feishu.Profile{{
		ID: "ou_self", Name: "羌翼亭", AvatarKey: "self-key", AvatarURL: "https://cdn.example.test/self.png",
		Type: pbentities.ChatterType_USER,
	}}
	controller := NewController(ControllerConfig{
		Authenticator: &fakeAuth{data: validSession()},
		NewClient:     func(coremodel.SessionData) (Client, error) { return chat, nil },
		Store:         messageStore,
		Catchup:       feishu.DefaultCatchupOptions(),
	})
	defer controller.Close()
	if err := controller.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	if err := controller.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	waitFor(t, controller, func(s State) bool {
		log := controller.ChatMessages("oc_group")
		return s.SelfAvatarURL == "https://cdn.example.test/self.png" &&
			s.SelfAvatarKey == "self-key" && len(log) == 1 && log[0].SenderAvatar == s.SelfAvatarURL
	})
	calls := chat.chatterCalls()
	if len(calls) != 1 || len(calls[0]) != 1 || calls[0][0] != "ou_self" {
		t.Fatalf("连接后应仅请求一次本人资料: %v", calls)
	}
	controller.ConnectionReady(chat)
	if err := controller.SelectChat("oc_group"); err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond)
	if calls := chat.chatterCalls(); len(calls) != 1 {
		t.Fatalf("重复触发不得再次请求本人资料: %v", calls)
	}
}

// TestCollectUnresolvedSendersRefreshesMissingAvatar 验证旧缓存“有名字无头像”
// 必须重新进入 cmd 46 刷新；名字与非空头像都齐全时才跳过。
func TestCollectUnresolvedSendersRefreshesMissingAvatar(t *testing.T) {
	const sender = "ou_sang"
	cases := []struct {
		name    string
		profile *feishu.Profile
		want    bool
	}{
		{"名字已解析但资料不存在", nil, true},
		{"名字已解析但头像为空", &feishu.Profile{ID: sender, Name: "桑运昌"}, true},
		{"名字已解析且头像非空", &feishu.Profile{ID: sender, Name: "桑运昌", AvatarURL: "https://cdn.example.test/sang.png"}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			controller := NewController(ControllerConfig{})
			controller.mu.Lock()
			controller.resolvedNames[sender] = "桑运昌"
			if tc.profile != nil {
				controller.resolvedProfiles[sender] = *tc.profile
			}
			// aliasRefresh=false：本表钉住的是默认（补收/本人）路径的跳过条件，
			// 会话激活别名补拉（M4b，true）由专门测试覆盖。
			ids := controller.collectUnresolvedSendersLocked([]coremodel.Message{{SenderID: sender}}, "", false)
			controller.mu.Unlock()
			if got := len(ids) == 1 && ids[0] == sender; got != tc.want {
				t.Fatalf("collectUnresolvedSendersLocked 包含 sender = %v，want %v；ids=%v", got, tc.want, ids)
			}
		})
	}
}

// TestMemberRefreshSuccessBackfillsAvatarAndStopsRepeat 验证连接后刷新旧缓存
// 头像成功，同一代再次收集不会重复请求。
func TestMemberRefreshSuccessBackfillsAvatarAndStopsRepeat(t *testing.T) {
	ctx := context.Background()
	messageStore := newRecordingStore(t)
	seedSelfProfileCache(t, messageStore)
	seedStoreMessage(t, messageStore, "oc_group", "om_sang", "ou_sang", "对方消息", 1)
	if err := messageStore.UpsertChat(ctx, "ou_self", "oc_group", "研发群", int(coremodel.ChatTypeGroup)); err != nil {
		t.Fatal(err)
	}
	if err := messageStore.UpsertUser(ctx, store.UserCache{
		AccountID: "ou_self", UserID: "ou_sang", DisplayName: "桑运昌",
	}); err != nil {
		t.Fatal(err)
	}
	chat := newChatterChat()
	chat.state = coremodel.Connected
	chat.profiles = []feishu.Profile{{ID: "ou_sang", Name: "桑运昌", AvatarURL: "https://cdn.example.test/sang.png"}}
	controller := NewController(ControllerConfig{
		Authenticator: &fakeAuth{data: validSession()},
		NewClient:     func(coremodel.SessionData) (Client, error) { return chat, nil },
		Store:         messageStore,
		Catchup:       feishu.DefaultCatchupOptions(),
	})
	defer controller.Close()
	if err := controller.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	if err := controller.SelectChat("oc_group"); err != nil {
		t.Fatal(err)
	}
	if err := controller.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	waitFor(t, controller, func(s State) bool {
		log := controller.ChatMessages("oc_group")
		return len(log) == 1 && log[0].SenderAvatar == "https://cdn.example.test/sang.png"
	})
	controller.mu.Lock()
	ids := controller.collectUnresolvedSendersLocked([]coremodel.Message{{SenderID: "ou_sang"}}, "", false)
	controller.mu.Unlock()
	if len(ids) != 0 {
		t.Fatalf("刷新成功后同一代不得重复收集: %v", ids)
	}
	if calls := chat.chatterCalls(); len(calls) != 1 {
		t.Fatalf("刷新成功后 cmd 46 应恰好一次: %v", calls)
	}
}

// TestMemberRefreshFailureRetriesNextTrigger 验证刷新失败按 F1 移除
// memberAttempts，下一个触发点允许以同批 id 重试。
func TestMemberRefreshFailureRetriesNextTrigger(t *testing.T) {
	ctx := context.Background()
	messageStore := newRecordingStore(t)
	seedSelfProfileCache(t, messageStore)
	seedStoreMessage(t, messageStore, "oc_group", "om_sang", "ou_sang", "对方消息", 1)
	if err := messageStore.UpsertChat(ctx, "ou_self", "oc_group", "研发群", int(coremodel.ChatTypeGroup)); err != nil {
		t.Fatal(err)
	}
	if err := messageStore.UpsertUser(ctx, store.UserCache{
		AccountID: "ou_self", UserID: "ou_sang", DisplayName: "桑运昌",
	}); err != nil {
		t.Fatal(err)
	}
	chat := newChatterChat()
	chat.state = coremodel.Connected
	chat.err = errors.New("gateway unavailable")
	controller := NewController(ControllerConfig{
		Authenticator: &fakeAuth{data: validSession()},
		NewClient:     func(coremodel.SessionData) (Client, error) { return chat, nil },
		Store:         messageStore,
		Catchup:       feishu.DefaultCatchupOptions(),
	})
	defer controller.Close()
	if err := controller.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	if err := controller.SelectChat("oc_group"); err != nil {
		t.Fatal(err)
	}
	if err := controller.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	waitForChatterCalls(t, chat, 1)
	waitFor(t, controller, func(s State) bool {
		controller.mu.Lock()
		defer controller.mu.Unlock()
		_, attempted := controller.memberAttempts["ou_sang"]
		resolving := controller.resolving["ou_sang"]
		return !attempted && !resolving
	})
	chat.mu.Lock()
	chat.err = nil
	chat.profiles = []feishu.Profile{{ID: "ou_sang", Name: "桑运昌", AvatarURL: "https://cdn.example.test/sang.png"}}
	chat.mu.Unlock()
	if err := controller.SelectChat("oc_group"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, controller, func(s State) bool {
		log := controller.ChatMessages("oc_group")
		return len(log) == 1 && log[0].SenderAvatar == "https://cdn.example.test/sang.png"
	})
	if calls := chat.chatterCalls(); len(calls) != 2 {
		t.Fatalf("刷新失败后应允许下一次触发重试: %v", calls)
	}
}

// TestMemberRefreshEmptyAvatarAttemptedOncePerGeneration 验证用户确实无头像时，
// cmd 46 成功返回空头像后本代只请求一次，避免每个触发点反复刷新。
func TestMemberRefreshEmptyAvatarAttemptedOncePerGeneration(t *testing.T) {
	ctx := context.Background()
	messageStore := newRecordingStore(t)
	seedSelfProfileCache(t, messageStore)
	seedStoreMessage(t, messageStore, "oc_group", "om_sang", "ou_sang", "对方消息", 1)
	if err := messageStore.UpsertChat(ctx, "ou_self", "oc_group", "研发群", int(coremodel.ChatTypeGroup)); err != nil {
		t.Fatal(err)
	}
	if err := messageStore.UpsertUser(ctx, store.UserCache{
		AccountID: "ou_self", UserID: "ou_sang", DisplayName: "桑运昌",
	}); err != nil {
		t.Fatal(err)
	}
	chat := newChatterChat()
	chat.state = coremodel.Connected
	chat.profiles = []feishu.Profile{{ID: "ou_sang", Name: "桑运昌"}}
	controller := NewController(ControllerConfig{
		Authenticator: &fakeAuth{data: validSession()},
		NewClient:     func(coremodel.SessionData) (Client, error) { return chat, nil },
		Store:         messageStore,
		Catchup:       feishu.DefaultCatchupOptions(),
	})
	defer controller.Close()
	if err := controller.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	if err := controller.SelectChat("oc_group"); err != nil {
		t.Fatal(err)
	}
	if err := controller.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	waitForChatterCalls(t, chat, 1)
	waitFor(t, controller, func(s State) bool {
		controller.mu.Lock()
		defer controller.mu.Unlock()
		_, attempted := controller.memberAttempts["ou_sang"]
		return attempted && !controller.resolving["ou_sang"]
	})
	if err := controller.SelectChat("oc_group"); err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond)
	if calls := chat.chatterCalls(); len(calls) != 1 {
		t.Fatalf("空头像成功刷新后本代不得重复请求: %v", calls)
	}
}

// TestHydrateRestoresCachedSenderAvatarsOffline 验证离线重启后从用户缓存
// 恢复他人与本人消息头像，不发起 cmd 46。
func TestHydrateRestoresCachedSenderAvatarsOffline(t *testing.T) {
	ctx := context.Background()
	messageStore := newRecordingStore(t)
	seedStoreMessage(t, messageStore, "oc_group", "om_other", "ou_other", "他人消息", 1)
	seedStoreMessage(t, messageStore, "oc_group", "om_self", "ou_self", "自己消息", 2)
	if err := messageStore.UpsertChat(ctx, "ou_self", "oc_group", "研发群", int(coremodel.ChatTypeGroup)); err != nil {
		t.Fatal(err)
	}
	for _, user := range []store.UserCache{
		{AccountID: "ou_self", UserID: "ou_other", DisplayName: "羌翼亭", AvatarURL: "https://cdn.example.test/other.png"},
		{AccountID: "ou_self", UserID: "ou_self", DisplayName: "羌翼亭", AvatarURL: "https://cdn.example.test/self.png"},
	} {
		if err := messageStore.UpsertUser(ctx, user); err != nil {
			t.Fatal(err)
		}
	}
	chat := newChatterChat()
	controller := NewController(ControllerConfig{
		Authenticator: &fakeAuth{data: validSession()},
		NewClient:     func(coremodel.SessionData) (Client, error) { return chat, nil },
		Store:         messageStore,
		Catchup:       feishu.DefaultCatchupOptions(),
	})
	defer controller.Close()
	if err := controller.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	log := controller.ChatMessages("oc_group")
	if len(log) != 2 {
		t.Fatalf("hydrate 消息数量错误: %+v", log)
	}
	if log[0].SenderAvatar != "https://cdn.example.test/other.png" || log[1].SenderAvatar != "https://cdn.example.test/self.png" {
		t.Fatalf("离线缓存头像未恢复: %+v", log)
	}
	if state := controller.State(); state.SelfAvatarURL != "https://cdn.example.test/self.png" {
		t.Fatalf("离线本人头像状态未恢复: %+v", state)
	}
	if calls := chat.chatterCalls(); len(calls) != 0 {
		t.Fatalf("离线 hydrate 不得请求 cmd 46: %v", calls)
	}
}
