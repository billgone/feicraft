package app_test

// 迭代 015 S5（红）：系统消息全链路 E2E——假网关推送样本 A 字节（生成类型
// 构造的真实协议形态 SystemContent）→ feishu.Client 解码 → controller 落
// store → 原生视图渲染居中分段行 → 点击可点成员 → cmd 46 资料 → 资料卡。

import (
	"strings"
	"testing"
	"time"

	"github.com/billgone/feicraft/internal/model"
	pbchatters "github.com/billgone/feicraft/internal/pb/chatters"
	pbentities "github.com/billgone/feicraft/internal/pb/entities/entities"
	pbmessages "github.com/billgone/feicraft/internal/pb/messages"
	uimodel "github.com/billgone/feicraft/internal/ui/model"
	goproto "google.golang.org/protobuf/proto"
)

// systemInvitePushPayload 样本 A（typeNum=7 邀请）的 cmd 6 推送载荷：九字段
// 按 REA 探针 dump 实证形态填充（三 values 同构并存、event 与 item_actions
// 空 map）。
func systemInvitePushPayload(t *testing.T) []byte {
	t.Helper()
	values := func() map[string]*pbentities.SystemContent_ContentValue {
		return map[string]*pbentities.SystemContent_ContentValue{
			"from_user": {
				Type:        pbentities.SystemContent_CHATTER.Enum(),
				Ids:         []string{"7532828886712909825"},
				IsClickable: goproto.Bool(true),
			},
			"to_chatters": {
				Type:        pbentities.SystemContent_CHATTER.Enum(),
				Ids:         []string{"7695704667660651522"},
				IsClickable: goproto.Bool(true),
			},
		}
	}
	content, err := goproto.Marshal(&pbentities.SystemContent{
		MessageTemplate: goproto.String("{from_user} invited {to_chatters} to the group. New members can view all chat history."),
		Contents:        map[string]string{"from_user": "沈志凯", "to_chatters": "王雨蓉"},
		Type:            pbentities.SystemContent_USER_INVITE_OTHERS_JOIN.Enum(),
		TypeNum:         goproto.Int32(7),
		ContentValues:   values(),
		NewContentValues: values(),
		SysContentValues: values(),
		ItemActions:      map[int32]*pbentities.SystemMessageItemAction{},
	})
	if err != nil {
		t.Fatal(err)
	}
	entity := &pbentities.Message{
		Id:         goproto.String("om_sys_invite"),
		Type:       pbentities.Message_SYSTEM.Enum(),
		FromId:     goproto.String("ou_system"),
		CreateTime: goproto.Int64(1),
		Content:    content,
		ChatId:     goproto.String("oc_chat"),
		Position:   goproto.Int32(2),
		ChatType:   pbentities.Message_GROUP.Enum(),
	}
	payload, err := goproto.Marshal(&pbmessages.PushMessagesRequest{
		Messages: map[string]*pbentities.Message{"om_sys_invite": entity},
	})
	if err != nil {
		t.Fatal(err)
	}
	return payload
}

// TestSystemMessageInviteFullPipelineE2E 样本 A 字节全链路：解码出九字段
// 投影与本地化正文 + 2 个 Mention，落库往返后渲染居中分段行，点击王雨蓉
// 段经 cmd 46 弹出资料卡。
func TestSystemMessageInviteFullPipelineE2E(t *testing.T) {
	chatters := actionTestResponse(46, pullChattersProto(t))
	cfg := gatewayConfig{
		skipDefaultPush: true,
		extraPushes:     [][]byte{pushFrame("sid-sys-invite", systemInvitePushPayload(t))},
		pullChatters:    func([]byte) []byte { return chatters },
	}
	g := newFakeGatewayWith(t, cfg)
	events := make(chan model.Message, 4)
	controller, _ := buildStoredController(t, g, events)
	tester, _ := newScenarioTester(t, controller)
	scenarioLogin(t, tester, controller)
	clickNativeUI(t, tester, "连接")
	// 推送到达：会话激活且本地化正文进入转录。
	waitNativeUI(t, tester, controller, func(s uimodel.State) bool {
		return s.Connection == model.Connected && s.ActiveChatID == "oc_chat" &&
			strings.Contains(s.Transcript, "沈志凯 邀请 王雨蓉 加入群组，新成员可查看全部历史消息")
	})
	// 解码与落库往返断言：九字段投影 + Kind + Mentions 在 store 读回的消息上。
	messages := controller.ChatMessages("oc_chat")
	if len(messages) != 1 {
		t.Fatalf("会话消息数 = %d: %+v", len(messages), messages)
	}
	got := messages[0]
	if got.Kind != model.MessageKindSystem {
		t.Fatalf("Kind = %q, want system", got.Kind)
	}
	if got.SystemEvent == nil || got.SystemEvent.TypeNum != 7 || got.SystemEvent.Type != "USER_INVITE_OTHERS_JOIN" {
		t.Fatalf("SystemEvent 投影 = %+v", got.SystemEvent)
	}
	if len(got.Mentions) != 2 || got.Mentions[1].UserID != "7695704667660651522" || got.Mentions[1].Text != "王雨蓉" {
		t.Fatalf("Mentions = %+v", got.Mentions)
	}
	// 渲染：居中行分段文本与可点成员段都在原生视图可见。
	if !tester.HasText("王雨蓉") || !tester.HasText("邀请") {
		t.Fatalf("系统行未渲染分段文本: %v", tester.Texts())
	}
	// 点击王雨蓉段：cmd 46 解析资料后弹出资料卡。
	if err := tester.Click("王雨蓉"); err != nil {
		t.Fatalf("成员段不可点击: %v; 视图=%v", err, tester.Texts())
	}
	waitGatewayCommand(t, g, "46")
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		tester.Frame()
		if tester.HasText("成员资料卡") && tester.HasText("平台研发") {
			return
		}
	}
	t.Fatalf("点击成员段未弹出资料卡: %v", tester.Texts())
}

// pullChattersProto 构造 cmd 46 响应载荷体（两个 CHATTER 的资料）。
func pullChattersProto(t *testing.T) *pbchatters.PullChattersByIdsResponse {
	t.Helper()
	return &pbchatters.PullChattersByIdsResponse{
		Chatters: map[string]*pbentities.Chatter{
			"7532828886712909825": {Id: goproto.String("7532828886712909825"), Name: goproto.String("沈志凯")},
			"7695704667660651522": {Id: goproto.String("7695704667660651522"), Name: goproto.String("王雨蓉"), Description: goproto.String("平台研发")},
		},
	}
}
