package app_test

// iter-009 M5 徽标接线（#1 机器人 / #2 全员 / #5 静音）假网关全链路 E2E。
// 真实 feishu 客户端 + 假网关：cmd 64 按固化形状返回 GroupType[TENANT]/
// IsRemind=false，cmd 46 返回 Type=BOT 资料 → 控制器会话行徽标置位
// （AC-1/AC-2/AC-3；徽标本身的像素渲染由 chat_list_test.go /
// chat_list_fidelity_test.go 的既有 E2E 钉住）。#2/#5 属推断置信度，
// 待真机复验。

import (
	"testing"

	pbentities "github.com/billgone/feicraft/internal/pb/entities/entities"
	"github.com/billgone/feicraft/internal/proto"
	uimodel "github.com/billgone/feicraft/internal/ui/model"
	goproto "google.golang.org/protobuf/proto"
)

// TestFakeGatewayWiresChatBadges 固化形状锚定：
//   - oc_bot_p2p：P2P 会话，cmd 64 只给 owner_id，cmd 46 对端 Type=BOT → Bot；
//   - oc_all：群聊，cmd 64 GroupType{TENANT:true} + IsRemind=false → 全员+静音；
//   - oc_plain：群聊，cmd 64 不带固化字段 → 三徽标全 false（对照）。
func TestFakeGatewayWiresChatBadges(t *testing.T) {
	cfg := gatewayConfig{
		skipDefaultPush: true,
		extraPushes: [][]byte{
			pushFrame("sid-m5-p2p", buildChatTextPush("om_m5_p2p", "oc_bot_p2p", "ou_bot", "审批提醒", proto.ChatP2P)),
			pushFrame("sid-m5-all", buildGroupTextPush("om_m5_all", "oc_all", "ou_human", "全员通知")),
			pushFrame("sid-m5-plain", buildGroupTextPush("om_m5_plain", "oc_plain", "ou_human", "普通消息")),
		},
		pullChats: func(body []byte) []byte {
			return pullChatsResponse(t, map[string]*pbentities.Chat{
				"oc_bot_p2p": {Id: goproto.String("oc_bot_p2p"), Type: pbentities.Chat_P2P.Enum(),
					OwnerId: goproto.String("ou_bot")},
				"oc_all": {Id: goproto.String("oc_all"), Name: goproto.String("上海全员群"),
					Type:      pbentities.Chat_GROUP.Enum(),
					GroupType: map[int32]bool{int32(pbentities.GroupType_TENANT): true},
					IsRemind:  goproto.Bool(false)},
				"oc_plain": {Id: goproto.String("oc_plain"), Name: goproto.String("普通群"),
					Type: pbentities.Chat_GROUP.Enum()},
			})
		},
		pullChatters: func(body []byte) []byte {
			return pullChattersResponse(t, map[string]*pbentities.Chatter{
				"ou_bot":   {Name: goproto.String("审批助手"), Type: pbentities.ChatterType_BOT.Enum()},
				"ou_human": {Name: goproto.String("张三"), Type: pbentities.ChatterType_USER.Enum()},
			})
		},
	}
	_, controller := loginAndConnect(t, cfg)
	// P2P bot 会话：对端资料 Type=BOT → 机器人徽标（会话名取对端名）。
	waitState(t, controller, func(s uimodel.State) bool {
		entry, ok := chatEntryOf(controller, "oc_bot_p2p")
		return ok && entry.Bot && entry.Name == "审批助手"
	})
	// 租户全员群：GroupType[TENANT] → 全员徽标；IsRemind=false → 静音徽标。
	waitState(t, controller, func(s uimodel.State) bool {
		entry, ok := chatEntryOf(controller, "oc_all")
		return ok && entry.AllMembers && entry.Muted
	})
	if entry, ok := chatEntryOf(controller, "oc_plain"); ok && (entry.Bot || entry.AllMembers || entry.Muted) {
		t.Fatalf("不带固化字段的群不应出现徽标: %+v", entry)
	}
	if entry, ok := chatEntryOf(controller, "oc_bot_p2p"); !ok || !entry.Bot {
		t.Fatalf("P2P bot 会话行缺机器人徽标: %+v（存在=%v）", entry, ok)
	}
	if entry, ok := chatEntryOf(controller, "oc_all"); !ok || !entry.AllMembers || !entry.Muted {
		t.Fatalf("全员群行缺全员/静音徽标: %+v（存在=%v）", entry, ok)
	}
}
