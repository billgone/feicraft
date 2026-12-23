package model

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	coremodel "github.com/qiangyt/FeiCraft/internal/model"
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
