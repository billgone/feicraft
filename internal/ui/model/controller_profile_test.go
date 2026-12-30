package model

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/billgone/feicraft/internal/feishu"
	coremodel "github.com/billgone/feicraft/internal/model"
)

// 迭代 014 M1：资料卡数据流。ProfileOf 读跨会话缓存；EnsureProfile 异步
// cmd 46 补齐；解析失败必须记录为显式失败态（ProfileFailure），禁止静默
// 降级为"无资料"（AGENTS.md #19 禁止静默兜底）。

// EnsureProfile 成功：异步 cmd 46 后 ProfileOf 命中且失败态清空。
func TestEnsureProfileResolvesMissingProfile(t *testing.T) {
	ctx := context.Background()
	messageStore := newRecordingStore(t)
	seedSelfProfileCache(t, messageStore)
	chat := newChatterChat()
	chat.state = coremodel.Connected
	chat.result = &feishu.CatchUpResult{}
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
	if _, ok := controller.ProfileOf("ou_new"); ok {
		t.Fatal("解析前 ProfileOf 不应命中")
	}
	chat.mu.Lock()
	chat.profiles = []feishu.Profile{{ID: "ou_new", Name: "余强", Alias: "yuqiang"}}
	chat.mu.Unlock()
	controller.EnsureProfile("ou_new")
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if _, ok := controller.ProfileOf("ou_new"); ok {
			break
		}
		time.Sleep(time.Millisecond)
	}
	profile, ok := controller.ProfileOf("ou_new")
	if !ok {
		t.Fatalf("EnsureProfile 后 ProfileOf 未命中: %+v", profile)
	}
	if profile.Name != "余强" || profile.Alias != "yuqiang" {
		t.Fatalf("资料字段不符: %+v", profile)
	}
	if controller.ProfileFailure("ou_new") {
		t.Fatal("解析成功不应保留失败态")
	}
}

// EnsureProfile 失败：必须出现显式失败态（资料卡用它渲染"资料加载失败"
// 错误态），不得静默降级为"查不到"。
func TestEnsureProfileRecordsFailureState(t *testing.T) {
	ctx := context.Background()
	messageStore := newRecordingStore(t)
	seedSelfProfileCache(t, messageStore)
	chat := newChatterChat()
	chat.state = coremodel.Connected
	chat.result = &feishu.CatchUpResult{}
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
	waitFor(t, controller, func(s State) bool { return !s.Busy })
	chat.mu.Lock()
	chat.err = errors.New("gateway unavailable")
	chat.mu.Unlock()
	controller.EnsureProfile("ou_unknown")
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if controller.ProfileFailure("ou_unknown") {
			break
		}
		time.Sleep(time.Millisecond)
	}
	if !controller.ProfileFailure("ou_unknown") {
		t.Fatal("cmd 46 解析失败必须记录显式失败态")
	}
	if _, ok := controller.ProfileOf("ou_unknown"); ok {
		t.Fatal("解析失败不应伪造资料")
	}
}
