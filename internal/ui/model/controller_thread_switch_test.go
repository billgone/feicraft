package model

import (
	"context"
	"errors"
	"testing"
	"time"

	coremodel "github.com/billgone/feicraft/internal/model"
)

func addThreadSwitchChatLocked(c *Controller, chatID string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	rec := c.chatLocked(chatID)
	rec.chatID = chatID
	rec.chatType = coremodel.ChatTypeGroup
	rec.log = []coremodel.Message{{ID: "om_" + chatID, ChatID: chatID, SenderID: "ou_peer", SenderName: "张三", Text: chatID + " 消息", Position: 1, ChatType: coremodel.ChatTypeGroup, Kind: coremodel.MessageKindText}}
	c.rebuildChatLinesLocked(rec, c.accountID)
}

func TestSelectChatClosesForeignThreadAndPreservesDraft(t *testing.T) {
	chat := newThreadChat()
	root := knownMessage()
	root.ID = "om_root"
	c := threadController(t, chat, root)
	addThreadSwitchChatLocked(c, "oc_b")
	if err := c.OpenThread(context.Background(), root.ID, ""); err != nil {
		t.Fatal(err)
	}
	if err := c.SetThreadDraft("面板草稿"); err != nil {
		t.Fatal(err)
	}
	if err := c.SelectChat("oc_b"); err != nil {
		t.Fatal(err)
	}
	if state := c.State(); state.ActiveThread != nil {
		t.Fatalf("切换到其他会话后应关闭旧详情: %+v", state.ActiveThread)
	}
	c.mu.Lock()
	draft := c.threadDrafts["oc_a/om_root"]
	c.mu.Unlock()
	if draft != "面板草稿" {
		t.Fatalf("关闭详情应保存面板草稿, got %q", draft)
	}
	if err := c.SelectChat("oc_a"); err != nil {
		t.Fatal(err)
	}
	if err := c.OpenThread(context.Background(), root.ID, ""); err != nil {
		t.Fatal(err)
	}
	if got := c.State().ActiveThread.Draft; got != "面板草稿" {
		t.Fatalf("重新打开应恢复面板草稿, got %q", got)
	}
}

func TestSelectSameChatKeepsActiveThread(t *testing.T) {
	chat := newThreadChat()
	root := knownMessage()
	root.ID = "om_root"
	c := threadController(t, chat, root)
	if err := c.OpenThread(context.Background(), root.ID, ""); err != nil {
		t.Fatal(err)
	}
	if err := c.SelectChat("oc_a"); err != nil {
		t.Fatal(err)
	}
	if c.State().ActiveThread == nil {
		t.Fatal("选中同一会话不应关闭详情")
	}
}

func TestOpenChatClosesForeignThread(t *testing.T) {
	chat := newThreadChat()
	root := knownMessage()
	root.ID = "om_root"
	c := threadController(t, chat, root)
	if err := c.OpenThread(context.Background(), root.ID, ""); err != nil {
		t.Fatal(err)
	}
	if err := c.OpenChat("oc_b", "会话 B"); err != nil {
		t.Fatal(err)
	}
	if c.State().ActiveThread != nil {
		t.Fatal("OpenChat 切换到其他会话应关闭旧详情")
	}
}

func TestOpenThreadLateResponseAfterChatSwitchCannotReopenDetail(t *testing.T) {
	chat := newThreadChat()
	chat.replyStarted = make(chan struct{})
	chat.replyRelease = make(chan struct{})
	root := knownMessage()
	root.ID = "om_root"
	c := threadController(t, chat, root)
	addThreadSwitchChatLocked(c, "oc_b")
	done := make(chan error, 1)
	go func() { done <- c.OpenThread(context.Background(), root.ID, "") }()
	select {
	case <-chat.replyStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("详情拉取未开始")
	}
	if err := c.SelectChat("oc_b"); err != nil {
		t.Fatal(err)
	}
	close(chat.replyRelease)
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("迟到响应应返回 context.Canceled, got %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("迟到详情请求未结束")
	}
	if c.State().ActiveThread != nil {
		t.Fatal("迟到响应不得重新打开旧详情")
	}
}

func TestSendThreadCommitsOriginalChatAfterSwitch(t *testing.T) {
	chat := newThreadChat()
	root := knownMessage()
	root.ID = "om_root"
	c := threadController(t, chat, root)
	addThreadSwitchChatLocked(c, "oc_b")
	if err := c.OpenThread(context.Background(), root.ID, ""); err != nil {
		t.Fatal(err)
	}
	if err := c.SetThreadDraft("线程回复"); err != nil {
		t.Fatal(err)
	}
	chat.threadSendHook = func() {
		if err := c.SelectChat("oc_b"); err != nil {
			t.Errorf("发送中切会话失败: %v", err)
			return
		}
		if err := c.SetDraft("新会话草稿"); err != nil {
			t.Errorf("设置新会话草稿失败: %v", err)
		}
	}
	if err := c.SendThread(context.Background()); err != nil {
		t.Fatalf("发送中切会话不应丢弃已发送回复: %v", err)
	}
	state := c.State()
	if state.ActiveChatID != "oc_b" || state.Draft != "新会话草稿" {
		t.Fatalf("发送完成污染新会话: chat=%q draft=%q", state.ActiveChatID, state.Draft)
	}
	if state.ActiveThread != nil {
		t.Fatal("发送中切会话后旧详情应保持关闭")
	}
	messages := c.ChatMessages("oc_a")
	if len(messages) != 2 || messages[len(messages)-1].Text != "线程回复" {
		t.Fatalf("已发送回复应提交原会话: %+v", messages)
	}
}
