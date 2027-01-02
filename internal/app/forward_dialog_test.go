package app

import (
	"testing"
	"time"

	"github.com/billgone/feicraft/internal/feishu"
	coremodel "github.com/billgone/feicraft/internal/model"
	uimodel "github.com/billgone/feicraft/internal/ui/model"

	"github.com/egoist/mygo/ui"
)

// iter-043 官方「转发」弹窗几何/交互精度断言（研究文档 §5.1）。

// forwardDialogBoundsForTest 通过列容器标签读取弹窗根 Bounds（列容器与标题
// 同名“转发”，取可见尺寸最大且高大于 100 的匹配）。
func (a *App) forwardDialogBoundsForTest(tester *ui.Tester) ui.Rect {
	var best ui.Rect
	for _, info := range tester.AccessAll() {
		if info.Name == "转发" && info.Bounds.W >= best.W && info.Bounds.H > 100 {
			best = info.Bounds
		}
	}
	return best
}

func TestForwardDialogGeometry(t *testing.T) {
	client := newMessageActionsClient()
	client.actionMu.Lock()
	client.chatInfos = map[string]coremodel.ChatInfo{
		"oc_a": {ID: "oc_a", Name: "甲会话"},
		"oc_g": {ID: "oc_g", Name: "研发群", Group: true, MemberCount: 23},
	}
	client.actionMu.Unlock()
	a, tester := newMessageActionsAppAtSize(t, client, 900, 800)
	deliverActionsMessage(t, a, tester, client, "om_1", "oc_a", "ou_a", "甲消息")
	deliverActionsMessage(t, a, tester, client, "om_2", "oc_g", "ou_g", "群消息")
	if err := a.Controller().SelectChat("oc_a"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	a.openForwardNow("om_1")
	tester.Frame()
	if !tester.HasText("最近对话") {
		t.Fatalf("弹窗未打开: %v", tester.Texts())
	}
	// 弹窗根 500×642（官方 rect.width=iP=500 与截图实测高）。
	for _, info := range tester.AccessAll() {
		name := info.Name
		if len(name) > 8 {
			name = name[:8]
		}
		t.Logf("ACC %-10q %+v role=%v", name, info.Bounds, info.Role)
	}
	dialog := a.forwardDialogBoundsForTest(tester)
	if dialog.W != 500 || dialog.H != 642 {
		t.Fatalf("弹窗尺寸 = %+v，期望 500×642", dialog)
	}
	// 搜索框 32 高（UD 输入标准）。
	search, _ := tester.Find("搜索转发目标")
	if h := search.H; h < 31 || h > 33 {
		t.Fatalf("搜索框高 = %.2f，期望 32", h)
	}
	// 行高 40（截图头像中心距 90 设备 px ÷ K=2.25）。
	row, ok := tester.AccessByRole(ui.RoleButton, "转发目标 甲会话")
	if !ok {
		t.Fatalf("目标行缺失: %v", tester.Texts())
	}
	if row.Bounds.H != 40 {
		t.Fatalf("行高 = %.2f，期望 40", row.Bounds.H)
	}
	// 群会话行显示成员计数 (23)。
	if !tester.HasText("(23)") {
		t.Fatalf("群会话缺少成员计数: %v", tester.Texts())
	}
}

func TestForwardDialogShiftEnterTogglesMulti(t *testing.T) {
	client := newMessageActionsClient()
	a, tester := newMessageActionsAppAtSize(t, client, 900, 800)
	deliverActionsMessage(t, a, tester, client, "om_1", "oc_a", "ou_a", "切换消息")
	if err := a.Controller().SelectChat("oc_a"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	a.openForwardNow("om_1")
	tester.Frame()
	if !tester.HasText("最近对话") {
		t.Fatalf("弹窗未打开: %v", tester.Texts())
	}
	if tester.HasText("切换单选") {
		t.Fatal("初始应为单选模式")
	}
	// 官方键盘语义：Shift+Enter 切换多选（研究文档 §3）。
	tester.TypeKey(ui.Shift, ui.KeyEnter, "")
	tester.Frame()
	if !tester.HasText("切换单选") {
		t.Fatalf("Shift+Enter 未切换到多选: %v", tester.Texts())
	}
	// 复选框出现（多选行渲染复选框，行仍可交互）。
	if !tester.HasText("转发目标 甲会话") {
		t.Fatal("多选模式丢失目标行")
	}
	// 再按 Shift+Enter 切回单选。
	tester.TypeKey(ui.Shift, ui.KeyEnter, "")
	tester.Frame()
	if tester.HasText("切换单选") {
		t.Fatal("Shift+Enter 未切回单选")
	}
}

func TestForwardDialogCtrlEnterConfirmsMulti(t *testing.T) {
	client := newMessageActionsClient()
	a, tester := newMessageActionsAppAtSize(t, client, 900, 800)
	deliverActionsMessage(t, a, tester, client, "om_1", "oc_a", "ou_a", "甲消息")
	deliverActionsMessage(t, a, tester, client, "om_2", "oc_b", "ou_b", "乙消息")
	if err := a.Controller().SelectChat("oc_a"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	a.openForwardNow("om_1")
	tester.Frame()
	if err := tester.Click("切换多选"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if err := tester.Click("转发目标 甲会话"); err != nil {
		t.Fatal(err)
	}
	if err := tester.Click("转发目标 乙会话"); err != nil {
		t.Fatal(err)
	}
	// Ctrl+Enter 提交（官方 primary-button-hot-key-text）。
	tester.TypeKey(ui.Ctrl, ui.KeyEnter, "")
	waitMessageListState(t, tester, a.Controller(), func(s uimodel.State) bool {
		return s.ActionStatus == "已转发到 2 个会话"
	})
	_, _, _, forwards, _ := client.counts()
	if forwards != 1 {
		t.Fatalf("Ctrl+Enter 应一次提交，实际 %d 次", forwards)
	}
}

func TestForwardDialogSearchTooltip(t *testing.T) {
	client := newMessageActionsClient()
	a, tester := newMessageActionsAppAtSize(t, client, 900, 800)
	deliverActionsMessage(t, a, tester, client, "om_1", "oc_a", "ou_a", "提示消息")
	if err := a.Controller().SelectChat("oc_a"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	a.openForwardNow("om_1")
	tester.Frame()
	// 悬停搜索框出现模式切换提示（官方输入框悬浮提示）。
	search, _ := tester.Find("搜索转发目标")
	tester.Move(search.X+search.W/2, search.Y+search.H/2)
	// TooltipBase 悬停 0.6s 出现（vendor 默认 TooltipDelay）。
	tester.Advance(600 * time.Millisecond)
	tester.Frame()
	if !tester.HasText("切换多选 (Shift+Enter)") {
		t.Fatalf("悬停搜索框应显示切换多选提示: %v", tester.Texts())
	}
	// 指针保持在搜索框上，Shift+Enter 切到多选后提示文案同步（官方同一
	// tooltip 双文案；键盘切换不移动指针，悬停持续）。
	tester.TypeKey(ui.Shift, ui.KeyEnter, "")
	tester.Advance(600 * time.Millisecond)
	tester.Frame()
	if !tester.HasText("切换单选 (Shift+Enter)") {
		t.Fatalf("多选模式提示未切换: %v", tester.Texts())
	}
}

func TestForwardDialogBotInfoOpensChatPreview(t *testing.T) {
	client := newMessageActionsClient()
	client.recentTransmit = []feishu.RecentForwardTarget{{ID: "oc_bot", Name: "假勤", Kind: 1, Bot: true, Timestamp: 1}}
	a, tester := newMessageActionsAppAtSize(t, client, 900, 800)
	deliverActionsMessage(t, a, tester, client, "om_1", "oc_a", "ou_a", "预览消息")
	if err := a.Controller().SelectChat("oc_a"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	a.openForwardNow("om_1")
	waitForwardDialogText(t, tester, "转发目标 假勤")
	if err := tester.Click("打开会话预览"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if !tester.HasText("会话预览") || !tester.HasText("暂无聊天记录") {
		t.Fatalf("ⓘ 应打开 700×650 会话预览: %v", tester.Texts())
	}
	if err := tester.Click("关闭会话预览"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if a.messageActions.forwardPreview.open {
		t.Fatal("关闭按钮未关闭预览")
	}
}

func waitForwardDialogText(t *testing.T, tester *ui.Tester, text string) {
	t.Helper()
	for i := 0; i < 100; i++ {
		tester.Frame()
		if tester.HasText(text) {
			return
		}
	}
	t.Fatalf("未显示 %q: %v", text, tester.Texts())
}

func TestForwardDialogUsesOfficialRecentTargets(t *testing.T) {
	client := newMessageActionsClient()
	client.recentTransmit = []feishu.RecentForwardTarget{{ID: "oc_recent", Name: "最近转发群", Kind: 1, Timestamp: 10}}
	client.recentVisit = []feishu.RecentForwardTarget{{ID: "oc_visit", Name: "最近访问群", Kind: 1, Timestamp: 20}}
	a, tester := newMessageActionsAppAtSize(t, client, 900, 800)
	deliverActionsMessage(t, a, tester, client, "om_1", "oc_a", "ou_a", "最近消息")
	if err := a.Controller().SelectChat("oc_a"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	a.openForwardNow("om_1")
	waitForwardDialogText(t, tester, "转发目标 最近访问群")
	if !tester.HasText("转发目标 最近转发群") {
		t.Fatalf("最近转发目标未合并: %v", tester.Texts())
	}
	if !tester.HasText("转发目标 甲会话") {
		t.Fatal("最近转发应与本地最近会话合并，不能只显示少量远端目标")
	}
}

func TestMergeForwardRecentOptionsDeduplicates(t *testing.T) {
	remote := []forwardOption{{kind: forwardOptionChat, id: "oc_a", name: "远端甲"}, {kind: forwardOptionContact, id: "ou_b", name: "联系人乙"}}
	chats := []uimodel.ChatEntry{{ID: "oc_a", Name: "本地甲"}, {ID: "oc_c", Name: "本地丙"}}
	got := mergeForwardRecentOptions(remote, chats)
	if len(got) != 3 || got[0].id != "oc_a" || got[1].id != "ou_b" || got[2].id != "oc_c" {
		t.Fatalf("最近对话合并去重 = %+v", got)
	}
}

func TestMergeForwardRecentOptionsFillsEmptyRemoteNames(t *testing.T) {
	remote := []forwardOption{{kind: forwardOptionChat, id: "oc_a", name: ""}}
	chats := []uimodel.ChatEntry{{ID: "oc_a", Name: "研发群", MemberCount: 23, Bot: true}}
	got := mergeForwardRecentOptions(remote, chats)
	if len(got) != 1 || got[0].name != "研发群" || got[0].memberCount != 23 || !got[0].bot {
		t.Fatalf("远端空名称未用本地资料补齐: %+v", got)
	}
}

func TestMergeForwardRecentOptionsDropsUnresolvedEmptyNames(t *testing.T) {
	remote := []forwardOption{{kind: forwardOptionChat, id: "oc_unknown", name: ""}}
	got := mergeForwardRecentOptions(remote, nil)
	if len(got) != 0 {
		t.Fatalf("未解析空名称目标不应渲染: %+v", got)
	}
}
