package model

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	coremodel "github.com/billgone/feicraft/internal/model"
)

// muteChat 在基础 fake 上叠加可选的会话设置能力（iter-020 M1 cmd 60），
// 供 ToggleChatMute 的能力断言命中；gate 通道用于单飞与 generation 竞态。
type muteChat struct {
	*actionChat
	mu           sync.Mutex
	patchCalls   int
	patchArgs    []string // 形如 "chatID|remind"
	patchErr     error
	patchResult  bool
	patchStarted chan struct{}
	patchRelease chan struct{}
	patchOnce    sync.Once
}

func newMuteChat() *muteChat {
	return &muteChat{actionChat: newActionChat(), patchResult: false}
}

func (f *muteChat) PatchChatSetting(_ context.Context, chatID string, remind bool) (bool, error) {
	f.mu.Lock()
	f.patchCalls++
	f.patchArgs = append(f.patchArgs, chatID+"|"+boolTextMute(remind))
	started, release, result, err := f.patchStarted, f.patchRelease, f.patchResult, f.patchErr
	f.mu.Unlock()
	if started != nil {
		f.patchOnce.Do(func() { close(started) })
		<-release
	}
	return result, err
}

func (f *muteChat) counts() (int, []string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.patchCalls, append([]string(nil), f.patchArgs...)
}

func boolTextMute(v bool) string {
	if v {
		return "true"
	}
	return "false"
}

// muteController 以已登记会话 oc_a（rec.muted=muted）搭建最小控制器环境，
// 镜像既有 reactionController 写法。
func muteController(t *testing.T, chat *muteChat, muted bool) *Controller {
	t.Helper()
	c := NewController(ControllerConfig{NewClient: func(coremodel.SessionData) (Client, error) { return chat, nil }})
	chat.state = coremodel.Connected
	c.mu.Lock()
	c.client = chat
	c.accountID = "ou_self"
	c.generation++
	c.state.SignedIn = true
	c.state.Connection = coremodel.Connected
	c.state.ActiveChatID = "oc_a"
	rec := c.chatLocked("oc_a")
	rec.chatID = "oc_a"
	rec.chatType = coremodel.ChatTypeGroup
	rec.muted = muted
	c.commitLocked()
	c.mu.Unlock()
	t.Cleanup(func() { _ = c.Close() })
	return c
}

func muteEntryMuted(c *Controller, chatID string) (bool, bool) {
	for _, entry := range c.State().Chats {
		if entry.ID == chatID {
			return entry.Muted, true
		}
	}
	return false, false
}

// TestToggleChatMuteGuardsAndCommit 表驱动锚定守卫、语义取反与失败不污染：
// is_remind=true ⇒ 非免打扰；目标 remind = rec.muted（免打扰切换即开提醒），
// 成功以响应权威值回写 rec.muted 并提交列表投影；失败不改本地状态。
func TestToggleChatMuteGuardsAndCommit(t *testing.T) {
	cases := []struct {
		name        string
		muted       bool
		confirmed   bool
		patchErr    error
		disconnect  bool
		registered  bool
		wantErr     bool
		wantErrText string
		wantMuted   bool
		wantStatus  string
	}{
		{name: "免打扰切为开提醒", muted: true, confirmed: true, wantMuted: false, wantStatus: "已开启提醒"},
		{name: "开提醒切为免打扰", muted: false, confirmed: false, wantMuted: true, wantStatus: "已开启免打扰"},
		{name: "失败不污染本地状态", muted: true, confirmed: true, patchErr: errors.New("secret-ticket=private"),
			wantErr: true, wantErrText: "private", wantMuted: true, wantStatus: "失败"},
		{name: "断线拒绝", muted: true, confirmed: true, disconnect: true, wantErr: true, wantMuted: true},
		{name: "未登记会话拒绝", muted: true, confirmed: true, registered: true, wantErr: true, wantMuted: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			chat := newMuteChat()
			chat.patchResult = tc.confirmed
			chat.patchErr = tc.patchErr
			// registered=true 表示目标会话未登记：改用不在注册表的 oc_z。
			target := "oc_a"
			c := muteController(t, chat, tc.muted)
			if tc.registered {
				target = "oc_z"
			}
			if tc.disconnect {
				c.mu.Lock()
				c.state.Connection = coremodel.Disconnected
				chat.state = coremodel.Disconnected
				c.mu.Unlock()
			}
			err := c.ToggleChatMute(context.Background(), target)
			if tc.wantErr {
				if err == nil {
					t.Fatal("期望拒绝，实际成功")
				}
				if tc.wantErrText != "" && strings.Contains(err.Error(), tc.wantErrText) {
					t.Fatalf("失败错误未脱敏: %v", err)
				}
			} else if err != nil {
				t.Fatal(err)
			}
			if got, _ := muteEntryMuted(c, "oc_a"); got != tc.wantMuted {
				t.Fatalf("列表投影 muted = %v, 期望 %v", got, tc.wantMuted)
			}
			c.mu.Lock()
			rec := c.chats["oc_a"]
			if rec == nil || rec.muted != tc.wantMuted {
				c.mu.Unlock()
				t.Fatalf("rec.muted = %v, 期望 %v", rec, tc.wantMuted)
			}
			c.mu.Unlock()
			if tc.wantStatus != "" && !strings.Contains(c.State().ActionStatus, tc.wantStatus) {
				t.Fatalf("ActionStatus = %q, 期望含 %q", c.State().ActionStatus, tc.wantStatus)
			}
			calls, args := chat.counts()
			switch {
			case tc.wantErr && (tc.disconnect || tc.registered):
				if calls != 0 {
					t.Fatalf("守卫失败仍发出 %d 次请求", calls)
				}
			case tc.wantErr:
				if calls != 1 || !strings.HasPrefix(args[0], target+"|") {
					t.Fatalf("失败路径请求 = %v", args)
				}
			default:
				wantRemind := boolTextMute(tc.muted)
				if calls != 1 || args[0] != target+"|"+wantRemind {
					t.Fatalf("请求参数 = %v, 期望 [%s|%s]", args, target, wantRemind)
				}
			}
		})
	}
}

// TestToggleChatMuteSingleFlight 镜像既有单飞测试：首个请求在途时重复调用
// 必须被拒绝且不发第二次网络请求；释放后后续调用恢复。
func TestToggleChatMuteSingleFlight(t *testing.T) {
	chat := newMuteChat()
	chat.patchStarted = make(chan struct{})
	chat.patchRelease = make(chan struct{})
	chat.patchResult = true
	c := muteController(t, chat, true)
	done := make(chan error, 1)
	go func() { done <- c.ToggleChatMute(context.Background(), "oc_a") }()
	<-chat.patchStarted
	if err := c.ToggleChatMute(context.Background(), "oc_a"); err == nil {
		t.Fatal("免打扰切换在途允许重复请求")
	}
	close(chat.patchRelease)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	calls, _ := chat.counts()
	if calls != 1 {
		t.Fatalf("并发请求发出 %d 次, 期望 1 次", calls)
	}
	if err := c.ToggleChatMute(context.Background(), "oc_a"); err != nil {
		t.Fatal(err)
	}
	calls, args := chat.counts()
	if calls != 2 || args[1] != "oc_a|false" {
		t.Fatalf("后续切换请求 = %v", args)
	}
	if got, _ := muteEntryMuted(c, "oc_a"); got {
		t.Fatal("第二次切换后列表投影未取反")
	}
}

// muteAtAllChat 在 muteChat 之上叠加 iter-020 M2 的"@所有人"免打扰能力
// （cmd 60 IS_MUTE_AT_ALL 变体），供 ToggleChatMuteAtAll 的能力断言命中。
type muteAtAllChat struct {
	*muteChat
	mu           sync.Mutex
	atAllCalls   int
	atAllArgs    []string // 形如 "chatID|mute"
	atAllErr     error
	atAllResult  bool
	atAllStarted chan struct{}
	atAllRelease chan struct{}
	atAllOnce    sync.Once
}

func newMuteAtAllChat() *muteAtAllChat {
	return &muteAtAllChat{muteChat: newMuteChat(), atAllResult: false}
}

func (f *muteAtAllChat) PatchChatMuteAtAll(_ context.Context, chatID string, mute bool) (bool, error) {
	f.mu.Lock()
	f.atAllCalls++
	f.atAllArgs = append(f.atAllArgs, chatID+"|"+boolTextMute(mute))
	started, release, result, err := f.atAllStarted, f.atAllRelease, f.atAllResult, f.atAllErr
	f.mu.Unlock()
	if started != nil {
		f.atAllOnce.Do(func() { close(started) })
		<-release
	}
	return result, err
}

func (f *muteAtAllChat) atAllCounts() (int, []string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.atAllCalls, append([]string(nil), f.atAllArgs...)
}

// muteAtAllController 镜像 muteController：登记会话 oc_a（chatType/muteAtAll
// 可指定），搭建 ToggleChatMuteAtAll 的最小控制器环境。
func muteAtAllController(t *testing.T, chat *muteAtAllChat, chatType coremodel.ChatType, muteAtAll bool) *Controller {
	t.Helper()
	c := NewController(ControllerConfig{NewClient: func(coremodel.SessionData) (Client, error) { return chat, nil }})
	chat.state = coremodel.Connected
	c.mu.Lock()
	c.client = chat
	c.accountID = "ou_self"
	c.generation++
	c.state.SignedIn = true
	c.state.Connection = coremodel.Connected
	c.state.ActiveChatID = "oc_a"
	rec := c.chatLocked("oc_a")
	rec.chatID = "oc_a"
	rec.chatType = chatType
	rec.muteAtAll = muteAtAll
	c.commitLocked()
	c.mu.Unlock()
	t.Cleanup(func() { _ = c.Close() })
	return c
}

func muteEntryAtAll(c *Controller, chatID string) (bool, bool) {
	for _, entry := range c.State().Chats {
		if entry.ID == chatID {
			return entry.MuteAtAll, true
		}
	}
	return false, false
}

// TestToggleChatMuteAtAllGuardsAndCommit 镜像 M1 表驱动，锚定 M2 增量
// （iter-020）：仅群聊（群组/话题群）支持，非群返回"仅群聊支持"类错误；
// is_mute_at_all 语义取反与响应权威回写、失败不污染、断线/未登记守卫。
func TestToggleChatMuteAtAllGuardsAndCommit(t *testing.T) {
	cases := []struct {
		name        string
		chatType    coremodel.ChatType
		muteAtAll   bool
		confirmed   bool
		atAllErr    error
		disconnect  bool
		registered  bool
		wantErr     bool
		wantErrText string
		forbidText  string // 非空时断言错误不得包含该值（脱敏）
		wantAtAll   bool
		wantStatus  string
	}{
		{name: "群开启不提示@所有人", chatType: coremodel.ChatTypeGroup, muteAtAll: false, confirmed: true,
			wantAtAll: true, wantStatus: "已不提示@所有人的消息"},
		{name: "话题群恢复@所有人提醒", chatType: coremodel.ChatTypeTopicGroup, muteAtAll: true, confirmed: false,
			wantAtAll: false, wantStatus: "已恢复"},
		{name: "失败不污染本地状态", chatType: coremodel.ChatTypeGroup, muteAtAll: true, confirmed: false,
			atAllErr: errors.New("secret-ticket=private"), wantErr: true, forbidText: "private",
			wantAtAll: true, wantStatus: "失败"},
		{name: "断线拒绝", chatType: coremodel.ChatTypeGroup, muteAtAll: true, disconnect: true,
			wantErr: true, wantAtAll: true},
		{name: "未登记会话拒绝", chatType: coremodel.ChatTypeGroup, muteAtAll: true, registered: true,
			wantErr: true, wantAtAll: true},
		{name: "单聊拒绝", chatType: coremodel.ChatTypeP2P, muteAtAll: false,
			wantErr: true, wantErrText: "仅群聊支持", wantAtAll: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			chat := newMuteAtAllChat()
			chat.atAllResult = tc.confirmed
			chat.atAllErr = tc.atAllErr
			// registered=true 表示目标会话未登记：改用不在注册表的 oc_z。
			target := "oc_a"
			c := muteAtAllController(t, chat, tc.chatType, tc.muteAtAll)
			if tc.registered {
				target = "oc_z"
			}
			if tc.disconnect {
				c.mu.Lock()
				c.state.Connection = coremodel.Disconnected
				chat.state = coremodel.Disconnected
				c.mu.Unlock()
			}
			err := c.ToggleChatMuteAtAll(context.Background(), target)
			if tc.wantErr {
				if err == nil {
					t.Fatal("期望拒绝，实际成功")
				}
				if tc.wantErrText != "" && !strings.Contains(err.Error(), tc.wantErrText) {
					t.Fatalf("错误缺 %q 观测值: %v", tc.wantErrText, err)
				}
				if tc.forbidText != "" && strings.Contains(err.Error(), tc.forbidText) {
					t.Fatalf("失败错误未脱敏: %v", err)
				}
			} else if err != nil {
				t.Fatal(err)
			}
			if got, _ := muteEntryAtAll(c, "oc_a"); got != tc.wantAtAll {
				t.Fatalf("列表投影 muteAtAll = %v, 期望 %v", got, tc.wantAtAll)
			}
			c.mu.Lock()
			rec := c.chats["oc_a"]
			if rec == nil || rec.muteAtAll != tc.wantAtAll {
				c.mu.Unlock()
				t.Fatalf("rec.muteAtAll = %v, 期望 %v", rec, tc.wantAtAll)
			}
			c.mu.Unlock()
			if tc.wantStatus != "" && !strings.Contains(c.State().ActionStatus, tc.wantStatus) {
				t.Fatalf("ActionStatus = %q, 期望含 %q", c.State().ActionStatus, tc.wantStatus)
			}
			calls, args := chat.atAllCounts()
			switch {
			case tc.wantErr && (tc.disconnect || tc.registered || tc.chatType == coremodel.ChatTypeP2P):
				if calls != 0 {
					t.Fatalf("守卫失败仍发出 %d 次请求", calls)
				}
			case tc.wantErr:
				if calls != 1 || !strings.HasPrefix(args[0], target+"|") {
					t.Fatalf("失败路径请求 = %v", args)
				}
			default:
				// 请求值取目标态 = 当前 muteAtAll 取反（is_mute_at_all 即开关本身）。
				wantMute := boolTextMute(!tc.muteAtAll)
				if calls != 1 || args[0] != target+"|"+wantMute {
					t.Fatalf("请求参数 = %v, 期望 [%s|%s]", args, target, wantMute)
				}
			}
		})
	}
}

// TestToggleChatMuteAtAllSingleFlight 镜像 M1 单飞测试：首个请求在途时重复
// 调用必须被拒绝且不发第二次网络请求；释放后后续调用恢复。
func TestToggleChatMuteAtAllSingleFlight(t *testing.T) {
	chat := newMuteAtAllChat()
	chat.atAllStarted = make(chan struct{})
	chat.atAllRelease = make(chan struct{})
	chat.atAllResult = true
	c := muteAtAllController(t, chat, coremodel.ChatTypeGroup, false)
	done := make(chan error, 1)
	go func() { done <- c.ToggleChatMuteAtAll(context.Background(), "oc_a") }()
	<-chat.atAllStarted
	if err := c.ToggleChatMuteAtAll(context.Background(), "oc_a"); err == nil {
		t.Fatal("@所有人免打扰切换在途允许重复请求")
	}
	close(chat.atAllRelease)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	calls, _ := chat.atAllCounts()
	if calls != 1 {
		t.Fatalf("并发请求发出 %d 次, 期望 1 次", calls)
	}
	// 首次切换（请求 true）后投影为不提示；恢复服务端确认 false 模拟再切回。
	chat.mu.Lock()
	chat.atAllResult = false
	chat.mu.Unlock()
	if err := c.ToggleChatMuteAtAll(context.Background(), "oc_a"); err != nil {
		t.Fatal(err)
	}
	calls, args := chat.atAllCounts()
	if calls != 2 || args[1] != "oc_a|false" {
		t.Fatalf("后续切换请求 = %v, 期望第二答回到 false", args)
	}
	if got, _ := muteEntryAtAll(c, "oc_a"); got {
		t.Fatal("第二次切换后列表投影未取反")
	}
}

// TestChatEntryMuteAtAllProjection 锚定 ChatEntry.MuteAtAll 列表投影：勾选态
// 从 State 投影读取（iter-020 M2，镜像 Muted）。
func TestChatEntryMuteAtAllProjection(t *testing.T) {
	chat := newMuteAtAllChat()
	c := muteAtAllController(t, chat, coremodel.ChatTypeGroup, true)
	if got, ok := muteEntryAtAll(c, "oc_a"); !ok || !got {
		t.Fatalf("muteAtAll=true 应投影进 ChatEntry.MuteAtAll: got=%v ok=%v", got, ok)
	}
	c.mu.Lock()
	c.chats["oc_a"].muteAtAll = false
	c.commitLocked()
	c.mu.Unlock()
	if got, _ := muteEntryAtAll(c, "oc_a"); got {
		t.Fatal("muteAtAll=false 投影未刷新")
	}
}

// TestOldGenerationMuteActionDoesNotClearNewBusy 镜像既有 generation 竞态
// 测试：旧 generation 的 defer 清理不得删除新 generation 设置的忙标记。
func TestOldGenerationMuteActionDoesNotClearNewBusy(t *testing.T) {
	chat := newMuteChat()
	chat.patchStarted = make(chan struct{})
	chat.patchRelease = make(chan struct{})
	c := muteController(t, chat, false)
	done := make(chan error, 1)
	go func() { done <- c.ToggleChatMute(context.Background(), "oc_a") }()
	<-chat.patchStarted
	c.mu.Lock()
	c.generation++
	c.resetChatsLocked()
	c.muteBusy["oc_a"] = true
	c.state.ActionBusy["mute:oc_a"] = true
	c.mu.Unlock()
	close(chat.patchRelease)
	if err := <-done; err == nil {
		t.Fatal("旧 generation 切换不应成功")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.muteBusy["oc_a"] || !c.state.ActionBusy["mute:oc_a"] {
		t.Fatal("旧 generation 清理了新 generation 的忙标记")
	}
}
