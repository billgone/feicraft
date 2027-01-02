package app

import (
	"strings"
	"testing"

	uimodel "github.com/billgone/feicraft/internal/ui/model"
)

// iter-043 官方聊天消息多选：更多菜单入口、复选框、选择以下消息、合并转发。
func TestMessageMultiSelectMergeForward(t *testing.T) {
	client := newMessageActionsClient()
	a, tester := newMessageActionsApp(t, client)
	deliverActionsMessage(t, a, tester, client, "om_m1", "oc_a", "ou_a", "第一条")
	deliverActionsMessage(t, a, tester, client, "om_m2", "oc_a", "ou_a", "第二条")
	if err := a.Controller().SelectChat("oc_a"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	hoverActionsMessage(t, tester, "第一条")
	clickHoverMore(t, tester)
	if !tester.HasText("多选") {
		t.Fatalf("更多菜单缺少多选: %v", tester.Texts())
	}
	if err := tester.Click("多选"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if !tester.HasText("已选 1 条") {
		t.Fatalf("进入多选应默认选中入口消息: %v", tester.Texts())
	}
	if err := tester.Click("选择消息 om_m2"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if !tester.HasText("已选 2 条") {
		t.Fatalf("勾选第二条后计数错误: %v", tester.Texts())
	}
	if err := tester.Click("合并转发"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if !tester.HasText("最近对话") {
		t.Fatalf("多选转发弹窗未打开: %v", tester.Texts())
	}
	if got := strings.Join(a.messageActions.forwardDialog.messageIDs, ","); got != "om_m1,om_m2" {
		t.Fatalf("转发消息序 = %q", got)
	}
	if err := tester.Click("转发目标 甲会话"); err != nil {
		t.Fatal(err)
	}
	waitMessageListState(t, tester, a.Controller(), func(s uimodel.State) bool {
		return strings.Contains(s.ActionStatus, "已转发到")
	})
	client.actionMu.Lock()
	defer client.actionMu.Unlock()
	if client.batchCalls != 1 || strings.Join(client.batchIDs[0], ",") != "om_m1,om_m2" {
		t.Fatalf("合并转发请求 = %+v", client.batchIDs)
	}
	if a.messageActions.messageMultiSelect {
		t.Fatal("转发成功应退出消息多选")
	}
}

func TestMessageMultiSelectRangeFollowAndClose(t *testing.T) {
	client := newMessageActionsClient()
	a, tester := newMessageActionsApp(t, client)
	for i, text := range []string{"范围一", "范围二", "范围三"} {
		deliverActionsMessage(t, a, tester, client, "om_r"+string(rune('1'+i)), "oc_a", "ou_a", text)
	}
	if err := a.Controller().SelectChat("oc_a"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	a.enterMessageMultiSelectNow("om_r1")
	a.toggleMessageMultiSelectNow("om_r3", true)
	if got := len(a.selectedMessageIDsNow()); got != 3 {
		t.Fatalf("Shift 范围选择 = %d", got)
	}
	a.clearMessageMultiSelectNow()
	a.enterMessageMultiSelectNow("om_r2")
	a.selectFollowingMessagesNow()
	if got := strings.Join(a.selectedMessageIDsNow(), ","); got != "om_r2,om_r3" {
		t.Fatalf("选择以下消息 = %q", got)
	}
	a.toggleMessageMultiSelectNow("om_r2", false)
	if got := strings.Join(a.selectedMessageIDsNow(), ","); got != "om_r3" {
		t.Fatalf("取消勾选 = %q", got)
	}
	tester.Frame()
	if err := tester.Click("关闭"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if a.messageActions.messageMultiSelect {
		t.Fatal("关闭按钮未退出多选")
	}
}

func TestMessageMultiSelectQuickForward(t *testing.T) {
	client := newMessageActionsClient()
	a, tester := newMessageActionsApp(t, client)
	deliverActionsMessage(t, a, tester, client, "om_q1", "oc_a", "ou_a", "逐条一")
	deliverActionsMessage(t, a, tester, client, "om_q2", "oc_a", "ou_a", "逐条二")
	if err := a.Controller().SelectChat("oc_a"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	a.enterMessageMultiSelectNow("om_q1")
	a.toggleMessageMultiSelectNow("om_q2", false)
	a.openMultiMessageForwardNow(false)
	tester.Frame()
	if a.messageActions.forwardDialog.multiForwardMode != 2 {
		t.Fatal("逐条转发模式未设置")
	}
	if err := tester.Click("转发目标 甲会话"); err != nil {
		t.Fatal(err)
	}
	waitMessageListState(t, tester, a.Controller(), func(s uimodel.State) bool {
		return strings.Contains(s.ActionStatus, "已转发到")
	})
	_, _, _, forwards, _ := client.counts()
	if forwards != 2 {
		t.Fatalf("逐条转发应发两次 cmd51，实际 %d", forwards)
	}
}
