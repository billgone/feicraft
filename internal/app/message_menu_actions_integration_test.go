package app

import (
	"errors"
	"testing"
	"time"

	uimodel "github.com/billgone/feicraft/internal/ui/model"
)

func TestMessageMenuActionsWireControllerAndResults(t *testing.T) {
	a, tester, client := newPinSurfaceApp(t)
	a.config.MessageTranslationTargetLanguage = "en"
	deliverActionsMessage(t, a, tester, client.messageActionsClient, "105", "oc_actions", "ou_a", "菜单动作消息")

	a.toggleMessageFlagNow("105")
	waitMessageListState(t, tester, a.Controller(), func(s uimodel.State) bool { return s.FlaggedMessages["105"] })
	a.pinMessageNow("oc_actions", "105")
	waitMessageListState(t, tester, a.Controller(), func(s uimodel.State) bool { return s.PinnedMessages["105"] != "" })
	a.copyMessageLinkNow("105")
	waitMessageListState(t, tester, a.Controller(), func(s uimodel.State) bool { return s.ActionStatus == "已复制消息链接" })
	a.translateMessageNow("105")
	waitMessageListState(t, tester, a.Controller(), func(s uimodel.State) bool { return s.Translations["105"].Text == "译文" })
	a.toggleMessageTranslationOriginalNow("105")
	waitMessageListState(t, tester, a.Controller(), func(s uimodel.State) bool { return s.Translations["105"].DisplayRule == "WITH_ORIGINAL" })

	client.mu.Lock()
	defer client.mu.Unlock()
	if client.flagCalls != 1 || client.linkCalls != 1 || client.translateCalls != 1 || client.translateTarget != "en" {
		t.Fatalf("菜单动作未按接线调用控制器: flag=%d link=%d translate=%d target=%q", client.flagCalls, client.linkCalls, client.translateCalls, client.translateTarget)
	}
}

func TestMessageMenuDeriveUsesConfirmedLocalTimezone(t *testing.T) {
	previous := time.Local
	time.Local = time.FixedZone("UTC", 0)
	t.Cleanup(func() { time.Local = previous })
	a, tester, client := newPinSurfaceApp(t)
	deliverActionsMessage(t, a, tester, client.messageActionsClient, "106", "oc_derive", "ou_a", "导出文档消息")
	a.deriveMessageToDocNow("106")
	waitMessageListState(t, tester, a.Controller(), func(s uimodel.State) bool { return s.ActionStatus == "已导出到文档" })
	client.mu.Lock()
	defer client.mu.Unlock()
	if client.deriveCalls != 1 || client.deriveTimezone != "UTC" {
		t.Fatalf("导出应显式传递已确认时区: calls=%d timezone=%q", client.deriveCalls, client.deriveTimezone)
	}
}

func TestMessageMenuResultDrainBranches(t *testing.T) {
	labels := map[messageMenuActionID]string{
		menuActionFlag: "标记", menuActionPin: "Pin", menuActionStickyPin: "置顶",
		menuActionCopyLink: "复制消息链接", menuActionTranslate: "翻译", menuActionDelete: "删除",
		menuActionDeriveToDoc: "导出到文档", messageMenuActionID("unknown"): "操作",
	}
	for action, want := range labels {
		if got := messageMenuActionLabel(action); got != want {
			t.Fatalf("action %q label = %q, want %q", action, got, want)
		}
	}

	a := &App{messageActions: messageActionsUIState{menuDone: map[string]chan messageMenuActionResult{}}}
	done := make(chan messageMenuActionResult, 1)
	done <- messageMenuActionResult{Action: menuActionFlag, Err: errors.New("boom")}
	a.messageActions.menuDone["flag:1"] = done
	a.drainMessageMenuResults()
	if a.messageActions.notice != "标记失败，请重试" {
		t.Fatalf("错误结果必须显式展示: %q", a.messageActions.notice)
	}

	a.messageActions.notice = ""
	done = make(chan messageMenuActionResult, 1)
	done <- messageMenuActionResult{Action: menuActionCopyLink, AccountID: "other", Text: "https://example.test"}
	a.messageActions.menuDone["copyLink:1"] = done
	a.drainMessageMenuResults()
	if a.messageActions.clipboardPending != "" {
		t.Fatal("旧账号结果不得写入当前剪贴板")
	}

	for _, result := range []messageMenuActionResult{
		{Action: menuActionCopyLink, Text: "https://example.test"},
		{Action: menuActionDeriveToDoc, URL: "https://example.test/doc"},
		{Action: menuActionFlag, Text: "已标记"},
	} {
		done = make(chan messageMenuActionResult, 1)
		done <- result
		a.messageActions.menuDone[string(result.Action)+":1"] = done
		a.drainMessageMenuResults()
	}
	if a.messageActions.clipboardPending != "https://example.test" || a.messageActions.openURLPending != "https://example.test/doc" || a.messageActions.toastPending != "已标记" {
		t.Fatalf("成功结果分支未正确投递: %+v", a.messageActions)
	}
}

func TestMessageMenuRequestRejectsDisconnectedWithoutGoroutine(t *testing.T) {
	a, _, _ := newPinSurfaceApp(t)
	if err := a.Controller().Disconnect(); err != nil {
		t.Fatal(err)
	}
	a.toggleMessageFlagNow("105")
	if a.messageActions.notice != "连接不可用，请稍后重试" {
		t.Fatalf("断线动作必须显式拒绝: %q", a.messageActions.notice)
	}
	if len(a.messageActions.menuPending) != 0 {
		t.Fatalf("断线不得启动动作 goroutine: %+v", a.messageActions.menuPending)
	}
}
