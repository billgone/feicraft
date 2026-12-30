package feishu

import (
	"context"
	"errors"
	"strings"

	pbchats "github.com/billgone/feicraft/internal/pb/chats"
	pbentities "github.com/billgone/feicraft/internal/pb/entities/entities"
	goproto "google.golang.org/protobuf/proto"
)

// gatewayPatchChatSetting 是 cmd 60 PATCH_CHAT_SETTING 命令号：修改会话
// 用户设置（免打扰即 chat_setting.is_remind）；协议证据见
// docs/research/iter-020-chat-settings-protocol.md §1。
const gatewayPatchChatSetting int32 = 60

// PatchChatSetting 按 cmd 60 修改会话用户设置；remind=false 即免打扰
// （is_remind=true ⇒ 非免打扰/提醒开启，false ⇒ 免打扰）。
// 请求仅声明 update_field=[IS_REMIND]；成败沿用 gatewayProto 既有约定
// （Packet.status==0，官方网关不回显命令）。返回服务端确认的 is_remind
// 权威值；响应缺 chat_setting 或 is_remind 指针为 nil 视为"未确认"，
// 按错误返回，禁止假写成功（AGENTS.md #19，proto 缺省 true 不得充当确认值）。
func (c *Client) PatchChatSetting(ctx context.Context, chatID string, remind bool) (bool, error) {
	chatID = strings.TrimSpace(chatID)
	if chatID == "" {
		return false, errors.New("会话 ID 不能为空")
	}
	request := &pbchats.PatchChatSettingRequest{
		ChatId:                 goproto.String(chatID),
		ChatSetting:            &pbentities.ChatSetting{IsRemind: goproto.Bool(remind)},
		UpdateChatSettingField: []pbentities.ChatSetting_Field{pbentities.ChatSetting_IS_REMIND},
	}
	response := &pbchats.PatchChatSettingResponse{}
	if _, err := c.gatewayProto(ctx, gatewayPatchChatSetting, request, response); err != nil {
		return false, err
	}
	setting := response.GetChatSetting()
	if setting == nil || setting.IsRemind == nil {
		return false, errors.New("飞书未确认会话设置的 is_remind 值")
	}
	return setting.GetIsRemind(), nil
}

// PatchChatMuteAtAll 按 cmd 60 修改群会话 is_mute_at_all 字段（iter-020 M2，
// 群"@所有人的消息不提示"）：mute=true 即不提示@所有人的消息。
// 与 PatchChatSetting 同信封（chat_id/chat_setting/update_field），仅字段
// 换为 IS_MUTE_AT_ALL——协议证据见
// docs/research/iter-020-chat-settings-protocol.md §1（entities.ChatSetting
// is_mute_at_all=8、Field 枚举 IS_MUTE_AT_ALL=6）。成败沿用 gatewayProto
// 既有约定（Packet.status==0）。返回服务端确认的 is_mute_at_all 权威值；
// 响应缺 chat_setting 或 is_mute_at_all 指针为 nil 视为"未确认"，按错误
// 返回，禁止假写成功（AGENTS.md #19，proto 缺省 false 不得充当确认值）。
func (c *Client) PatchChatMuteAtAll(ctx context.Context, chatID string, mute bool) (bool, error) {
	chatID = strings.TrimSpace(chatID)
	if chatID == "" {
		return false, errors.New("会话 ID 不能为空")
	}
	request := &pbchats.PatchChatSettingRequest{
		ChatId:                 goproto.String(chatID),
		ChatSetting:            &pbentities.ChatSetting{IsMuteAtAll: goproto.Bool(mute)},
		UpdateChatSettingField: []pbentities.ChatSetting_Field{pbentities.ChatSetting_IS_MUTE_AT_ALL},
	}
	response := &pbchats.PatchChatSettingResponse{}
	if _, err := c.gatewayProto(ctx, gatewayPatchChatSetting, request, response); err != nil {
		return false, err
	}
	setting := response.GetChatSetting()
	if setting == nil || setting.IsMuteAtAll == nil {
		return false, errors.New("飞书未确认会话设置的 is_mute_at_all 值")
	}
	return setting.GetIsMuteAtAll(), nil
}
