package feishu

import (
	"context"
	"reflect"
	"strings"
	"testing"

	pbchats "github.com/qiangyt/FeiCraft/internal/pb/chats"
	pbentities "github.com/qiangyt/FeiCraft/internal/pb/entities/entities"
	"github.com/qiangyt/FeiCraft/internal/proto"
	goproto "google.golang.org/protobuf/proto"
)

// decodePatchChatSettingRequest 解码 cmd 60 请求载荷并校验关键字段：
// chat_id 去空白回显、is_remind 必须为显式指针值（nil 视为未设置，
// 禁止依赖 proto 默认值 true 造成语义反转）、update_field 恰含 IS_REMIND。
func decodePatchChatSettingRequest(t *testing.T, payload []byte, wantChatID string, wantRemind bool) {
	t.Helper()
	var request pbchats.PatchChatSettingRequest
	if err := goproto.Unmarshal(payload, &request); err != nil {
		t.Fatalf("解析 PatchChatSettingRequest 失败: %v", err)
	}
	if request.GetChatId() != wantChatID {
		t.Errorf("chat_id = %q, 期望 %q", request.GetChatId(), wantChatID)
	}
	setting := request.GetChatSetting()
	if setting == nil || setting.IsRemind == nil {
		t.Fatalf("chat_setting.is_remind 必须显式设置，实际 = %#v", setting)
	}
	if got := *setting.IsRemind; got != wantRemind {
		t.Errorf("chat_setting.is_remind = %v, 期望 %v", got, wantRemind)
	}
	if !reflect.DeepEqual(request.GetUpdateChatSettingField(), []pbentities.ChatSetting_Field{pbentities.ChatSetting_IS_REMIND}) {
		t.Errorf("update_chat_setting_field = %v, 期望恰含 IS_REMIND", request.GetUpdateChatSettingField())
	}
}

// TestPatchChatSettingRequestFieldsAndConfirmedRemind 锚定 cmd 60 请求信封
// 与响应权威值回传：is_remind=false 即免打扰，响应确认值双向断言。
func TestPatchChatSettingRequestFieldsAndConfirmedRemind(t *testing.T) {
	t.Run("切为免打扰且响应确认 false", func(t *testing.T) {
		client := actionGateway(t,
			[]actionExchange{{command: 60, validate: func(t *testing.T, payload []byte) {
				decodePatchChatSettingRequest(t, payload, "oc_chat", false)
			}}},
			[]actionReply{{command: 60, message: &pbchats.PatchChatSettingResponse{
				ChatId:      goproto.String("oc_chat"),
				ChatSetting: &pbentities.ChatSetting{IsRemind: goproto.Bool(false)},
			}}})
		confirmed, err := client.PatchChatSetting(context.Background(), "  oc_chat  ", false)
		if err != nil || confirmed != false {
			t.Fatalf("免打扰确认 = %v, err = %v", confirmed, err)
		}
	})
	t.Run("切为开提醒且响应确认 true", func(t *testing.T) {
		client := actionGateway(t,
			[]actionExchange{{command: 60, validate: func(t *testing.T, payload []byte) {
				decodePatchChatSettingRequest(t, payload, "oc_chat", true)
			}}},
			[]actionReply{{command: 60, message: &pbchats.PatchChatSettingResponse{
				ChatId:      goproto.String("oc_chat"),
				ChatSetting: &pbentities.ChatSetting{IsRemind: goproto.Bool(true)},
			}}})
		confirmed, err := client.PatchChatSetting(context.Background(), "oc_chat", true)
		if err != nil || confirmed != true {
			t.Fatalf("开提醒确认 = %v, err = %v", confirmed, err)
		}
	})
	t.Run("空会话 ID 拒绝且不发请求", func(t *testing.T) {
		client := actionGateway(t, nil, nil)
		if _, err := client.PatchChatSetting(context.Background(), "   ", false); err == nil {
			t.Fatal("空白会话 ID 不应发出请求")
		}
	})
}

// TestPatchChatSettingRejectsNonZeroStatus 锚定成败判据：沿用 gatewayProto
// 既有约定，Packet.status != 0 必须失败（官方网关不回显命令）。
func TestPatchChatSettingRejectsNonZeroStatus(t *testing.T) {
	client := rawPacketGateway(t, proto.Packet{Command: 1, Status: 5, Payload: mustActionMarshal(t, &pbchats.PatchChatSettingResponse{})})
	confirmed, err := client.PatchChatSetting(context.Background(), "oc_chat", false)
	if err == nil {
		t.Fatal("非零 status 响应不应成功")
	}
	if !strings.Contains(err.Error(), "status=5") {
		t.Fatalf("错误缺 status 观测值: %v", err)
	}
	if confirmed {
		t.Fatal("失败路径不得回传确认值")
	}
}

// TestPatchChatSettingRejectsUnconfirmedSetting 锚定"未确认"判据：响应缺
// chat_setting 或 is_remind 指针为 nil 都视为未确认，按错误返回，禁止
// 假写成功（proto 默认值 true 不得充当确认值，AGENTS.md #19）。
func TestPatchChatSettingRejectsUnconfirmedSetting(t *testing.T) {
	t.Run("响应缺 chat_setting", func(t *testing.T) {
		client := actionGateway(t,
			[]actionExchange{{command: 60, validate: func(*testing.T, []byte) {}}},
			[]actionReply{{command: 60, message: &pbchats.PatchChatSettingResponse{}}})
		if _, err := client.PatchChatSetting(context.Background(), "oc_chat", true); err == nil {
			t.Fatal("缺 chat_setting 的响应不应视为成功")
		}
	})
	t.Run("chat_setting.is_remind 指针为 nil", func(t *testing.T) {
		client := actionGateway(t,
			[]actionExchange{{command: 60, validate: func(*testing.T, []byte) {}}},
			[]actionReply{{command: 60, message: &pbchats.PatchChatSettingResponse{
				ChatId:      goproto.String("oc_chat"),
				ChatSetting: &pbentities.ChatSetting{},
			}}})
		if _, err := client.PatchChatSetting(context.Background(), "oc_chat", true); err == nil {
			t.Fatal("is_remind 为 nil 的响应不应视为成功")
		}
	})
}
