package app

import (
	"strings"
	"testing"

	coremodel "github.com/billgone/feicraft/internal/model"
	uimodel "github.com/billgone/feicraft/internal/ui/model"
	"github.com/egoist/mygo/ui"
)

func requireMenuTexts(t *testing.T, tester *ui.Tester, want ...string) {
	t.Helper()
	for _, text := range want {
		if !tester.HasText(text) {
			t.Fatalf("菜单缺少 %q: %v", text, tester.Texts())
		}
	}
}

func TestMessageMenuHoverMoreRendersOfficialItems(t *testing.T) {
	client := newMessageActionsClient()
	a, tester := newMessageActionsApp(t, client)
	deliverActionsMessage(t, a, tester, client, "om_menu", "oc_menu", "ou_a", "More 菜单消息")
	hoverActionsMessage(t, tester, "More 菜单消息")
	clickHoverMore(t, tester)
	requireMenuTexts(t, tester,
		"多选", "标记", "Pin", "置顶消息", "复制消息链接", "翻译", "删除",
		"添加任务", "导出到文档", "快捷应用",
	)
	if tester.HasText("复制文本") {
		t.Fatalf("官方 More 不应包含旧“复制文本”项: %v", tester.Texts())
	}
}

func TestMessageMenuContextMenuAddsPrimaryActionsAndSuppressesHover(t *testing.T) {
	client := newMessageActionsClient()
	a, tester := newMessageActionsApp(t, client)
	deliverActionsMessage(t, a, tester, client, "om_context", "oc_context", "ou_a", "右键菜单消息")
	hoverActionsMessage(t, tester, "右键菜单消息")
	if err := tester.RightClick("右键菜单消息"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	requireMenuTexts(t, tester,
		"表情回复", "回复", "转发", "创建话题", "多选", "标记", "Pin", "置顶消息",
		"复制消息链接", "翻译", "删除", "添加任务", "导出到文档", "快捷应用",
	)
	if tester.HasText("消息操作") {
		t.Fatalf("右键菜单打开时 Hover 工具条应抑制: %v", tester.Texts())
	}
}

func TestMessageMenuCreateTopicCellEnabled(t *testing.T) {
	client := newMessageActionsClient()
	a, tester := newMessageActionsApp(t, client)
	deliverActionsMessage(t, a, tester, client, "om_topic", "oc_topic", "ou_a", "创建话题消息")
	hoverActionsMessage(t, tester, "创建话题消息")
	info, ok := tester.AccessByRole(ui.RoleButton, "创建话题")
	if !ok {
		t.Fatalf("缺少创建话题按钮: %v", tester.Texts())
	}
	if info.Disabled {
		t.Fatal("创建话题应接线到既有线程侧栏，不得禁用")
	}
}

func TestMessageMenuUnwiredItemsShowExplicitNotice(t *testing.T) {
	client := newMessageActionsClient()
	a, tester := newMessageActionsApp(t, client)
	deliverActionsMessage(t, a, tester, client, "om_unwired", "oc_unwired", "ou_a", "未接入项消息")
	hoverActionsMessage(t, tester, "未接入项消息")
	clickHoverMore(t, tester)
	if err := tester.Click("添加任务"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if !strings.Contains(strings.Join(tester.Texts(), "\n"), "暂未接入") {
		t.Fatalf("未接线动作必须明确提示: %v", tester.Texts())
	}
}

func TestMessageMenuContextOnRobotCard(t *testing.T) {
	client := newMessageActionsClient()
	a, tester := newMessageActionsApp(t, client)
	client.messages <- coremodel.Message{
		ID: "om_card_menu", ChatID: "oc_card_menu", SenderID: "ou_bot", SenderName: "机器人",
		Kind: coremodel.MessageKindCard, Position: 1, ChatType: coremodel.ChatTypeGroup, CreatedAt: bubbleNow,
		Card: &coremodel.CardView{
			Header: coremodel.CardHeader{Title: "卡片标题"},
			Body:   []coremodel.Segment{{Text: "卡片正文"}},
		},
	}
	waitMessageListState(t, tester, a.Controller(), func(s uimodel.State) bool {
		for _, message := range a.Controller().ChatMessages("oc_card_menu") {
			if message.ID == "om_card_menu" {
				return true
			}
		}
		return false
	})
	if err := tester.RightClick("卡片正文"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	requireMenuTexts(t, tester, "表情回复", "回复", "转发", "创建话题", "标记", "Pin", "删除")
}

func TestMessageMenuContextOnLinkPreview(t *testing.T) {
	client := newMessageActionsClient()
	a, tester := newMessageActionsApp(t, client)
	client.messages <- coremodel.Message{
		ID: "om_link_menu", ChatID: "oc_link_menu", SenderID: "ou_a", SenderName: "测试用户",
		Text: "https://example.com/doc", Position: 1, ChatType: coremodel.ChatTypeGroup, CreatedAt: bubbleNow,
		URLPreviews: []coremodel.URLPreview{{URL: "https://example.com/doc", Title: "链接标题"}},
	}
	waitMessageListState(t, tester, a.Controller(), func(s uimodel.State) bool {
		for _, message := range a.Controller().ChatMessages("oc_link_menu") {
			if message.ID == "om_link_menu" {
				return true
			}
		}
		return false
	})
	if err := tester.RightClick("链接标题"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	requireMenuTexts(t, tester, "表情回复", "回复", "转发", "创建话题", "标记", "Pin", "删除")
}

func TestMessageMenuContextReactionReusesPicker(t *testing.T) {
	client := newMessageActionsClient()
	a, tester := newMessageActionsApp(t, client)
	deliverActionsMessage(t, a, tester, client, "om_reaction_menu", "oc_reaction_menu", "ou_a", "表情回复消息")
	if err := tester.RightClick("表情回复消息"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if err := tester.Click("表情回复"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if !a.messageActions.reactionPickerOpen || !a.messageActions.reactionPickerFromContext {
		t.Fatalf("右键表情回复应打开既有回应面板: %+v", a.messageActions)
	}
	if !tester.HasText("表情选择器") {
		t.Fatalf("回应面板未渲染: %v", tester.Texts())
	}
	info, ok := tester.Access("表情选择器")
	if !ok {
		t.Fatalf("回应面板缺少可访问标签: %v", tester.Texts())
	}
	if info.Bounds.W < 344 || info.Bounds.W > 346 || info.Bounds.H < 359 || info.Bounds.H > 361 {
		t.Fatalf("回应面板应为官方 345×360: %+v", info.Bounds)
	}
}
