package feishu

import (
	"context"
	"strings"
	"testing"

	pbentities "github.com/billgone/feicraft/internal/pb/basic/v1/entities"
	pbfeed "github.com/billgone/feicraft/internal/pb/feed"
	pbtranslate "github.com/billgone/feicraft/internal/pb/im/v1/translate"
	pbpin "github.com/billgone/feicraft/internal/pb/im/v1/universal_chat_pin"
	pbmessages "github.com/billgone/feicraft/internal/pb/messages"
	"github.com/billgone/feicraft/internal/proto"
	goproto "google.golang.org/protobuf/proto"
)

func TestMessageMenuStrictDecimalIDs(t *testing.T) {
	for _, id := range []string{"", " ", "om_123", "oc_123", "+123", "-1", "0", " 123", "123 ", "1.0", "9223372036854775808"} {
		t.Run("invalid_"+id, func(t *testing.T) {
			if got, err := parseMessageMenuInt64(id); err == nil || got != 0 {
				t.Fatalf("parseMessageMenuInt64(%q) = %d, %v；应拒绝且不泄露原值", id, got, err)
			} else if strings.TrimSpace(id) != "" && strings.Contains(err.Error(), id) {
				t.Fatalf("错误泄露输入 ID: %v", err)
			}
		})
	}
	for raw, want := range map[string]int64{"1": 1, "000123": 123, "9223372036854775807": 9223372036854775807} {
		got, err := parseMessageMenuInt64(raw)
		if err != nil || got != want {
			t.Fatalf("parseMessageMenuInt64(%q) = %d, %v；want %d", raw, got, err, want)
		}
	}
}

func TestMessageMenuUpdateMessageFlagRequest(t *testing.T) {
	for _, flagged := range []bool{true, false} {
		client := actionGateway(t, []actionExchange{{command: 1027, validate: func(t *testing.T, payload []byte) {
			var request pbfeed.UpdateFlagsRequest
			if err := goproto.Unmarshal(payload, &request); err != nil {
				t.Fatal(err)
			}
			items, deleted := request.GetItems(), request.GetDeletedItems()
			if !flagged {
				items, deleted = deleted, items
			}
			if len(items) != 1 || len(deleted) != 0 {
				t.Fatalf("items/deleted_items = %d/%d，flag=%v", len(items), len(deleted), flagged)
			}
			item := items[0]
			if item.GetItemId() != 123 || item.GetItemType() != 0 || item.GetFlagType() != 2 || item.ItemType == nil || item.FlagType == nil {
				t.Fatalf("标记项字段不符: %+v", item)
			}
		}}}, []actionReply{{command: 1027, message: &pbfeed.UpdateFlagsResponse{}}})
		if err := client.UpdateMessageFlag(context.Background(), "123", flagged); err != nil {
			t.Fatal(err)
		}
	}
}

func TestMessageMenuPinRequests(t *testing.T) {
	t.Run("create", func(t *testing.T) {
		client := actionGateway(t, []actionExchange{{command: 4177, validate: func(t *testing.T, payload []byte) {
			var request pbpin.CreateMessageChatPinRequest
			if err := goproto.Unmarshal(payload, &request); err != nil {
				t.Fatal(err)
			}
			if request.GetChatId() != 11 || request.GetMessageId() != 22 || !request.GetReplaceOldestPin() {
				t.Fatalf("创建 Pin 请求不符: %+v", &request)
			}
		}}}, []actionReply{{command: 4177, message: &pbpin.CreateMessageChatPinResponse{Pins: []*pbpin.UniversalChatPin{{
			Id: goproto.Int64(33), Type: pbpin.UniversalChatPin_MESSAGE_PIN.Enum(), ChatId: goproto.Int64(11),
			MessagePinData: &pbpin.UniversalChatPin_MessagePin{MessageId: goproto.Int64(22)}, IsTop: goproto.Bool(true),
		}}}}})
		pin, err := client.CreateMessageChatPin(context.Background(), "11", "22", true)
		if err != nil || pin.GetId() != 33 || !pin.GetIsTop() {
			t.Fatalf("创建 Pin = %+v, %v", pin, err)
		}
	})
	t.Run("delete", func(t *testing.T) {
		client := actionGateway(t, []actionExchange{{command: 4180, validate: func(t *testing.T, payload []byte) {
			var request pbpin.DeleteUniversalChatPinRequest
			if err := goproto.Unmarshal(payload, &request); err != nil {
				t.Fatal(err)
			}
			if request.GetChatId() != 11 || request.GetPinId() != 33 {
				t.Fatalf("删除 Pin 请求不符: %+v", &request)
			}
		}}}, []actionReply{{command: 4180, message: &pbpin.DeleteUniversalChatPinResponse{}}})
		if err := client.DeleteUniversalChatPin(context.Background(), "11", "33"); err != nil {
			t.Fatal(err)
		}
	})
	for _, stick := range []bool{true, false} {
		response := &pbpin.StickChatPinToTopResponse{Pins: map[int64]*pbpin.UniversalChatPin{
			33: {Id: goproto.Int64(33), ChatId: goproto.Int64(11), MessagePinData: &pbpin.UniversalChatPin_MessagePin{MessageId: goproto.Int64(22)}, IsTop: goproto.Bool(stick)},
		}}
		client := actionGateway(t, []actionExchange{{command: 4187, validate: func(t *testing.T, payload []byte) {
			var request pbpin.StickChatPinToTopRequest
			if err := goproto.Unmarshal(payload, &request); err != nil {
				t.Fatal(err)
			}
			want := pbpin.StickChatPinToTopRequest_UNSTICK_PIN
			var pinID int64
			if stick {
				want = pbpin.StickChatPinToTopRequest_STICK_PIN
				pinID = request.GetStickPinParam().GetPinId()
			} else {
				pinID = request.GetUnstickPinParam().GetPinId()
			}
			if request.GetChatId() != 11 || request.GetActionType() != want || pinID != 33 {
				t.Fatalf("置顶请求不符: %+v", &request)
			}
			if (!stick && request.GetStickPinParam() != nil) || (stick && request.GetUnstickPinParam() != nil) {
				t.Fatal(" Stick/Unstick 参数不能同时存在")
			}
		}}}, []actionReply{{command: 4187, message: response}})
		pin, err := client.StickChatPinToTop(context.Background(), "11", "33", stick)
		if err != nil || pin.GetId() != 33 || pin.GetIsTop() != stick {
			t.Fatalf("置顶 Pin = %+v, %v", pin, err)
		}
	}
	t.Run("get", func(t *testing.T) {
		client := actionGateway(t, []actionExchange{{command: 4184, validate: func(t *testing.T, payload []byte) {
			var request pbpin.GetChatPinInfoRequest
			if err := goproto.Unmarshal(payload, &request); err != nil {
				t.Fatal(err)
			}
			if request.GetChatId() != 11 {
				t.Fatalf("Pin 信息请求不符: %+v", &request)
			}
		}}}, []actionReply{{command: 4184, message: &pbpin.GetChatPinInfoResponse{
			Version: goproto.Int64(7), Infos: []*pbpin.ChatPinInfo{{PinId: goproto.Int64(33), MessageId: goproto.Int64(22), ChatterId: goproto.Int64(44), Type: pbpin.UniversalChatPin_MESSAGE_PIN.Enum()}},
		}}})
		info, err := client.GetChatPinInfo(context.Background(), "11")
		if err != nil || info.GetVersion() != 7 || len(info.GetInfos()) != 1 || info.GetInfos()[0].GetMessageId() != 22 {
			t.Fatalf("Pin 信息 = %+v, %v", info, err)
		}
	})
}

func TestMessageMenuPutMessageLinkRequest(t *testing.T) {
	client := actionGateway(t, []actionExchange{{command: 1150, validate: func(t *testing.T, payload []byte) {
		var request pbmessages.PutMessageLinkRequest
		if err := goproto.Unmarshal(payload, &request); err != nil {
			t.Fatal(err)
		}
		if request.GetFromId() != 11 || request.GetFrom() != pbmessages.PutMessageLinkRequest_CHAT || len(request.GetCopiedId()) != 1 || request.GetCopiedId()[0] != 22 {
			t.Fatalf("复制链接请求不符: %+v", &request)
		}
	}}}, []actionReply{{command: 1150, message: &pbmessages.PutMessageLinkResponse{Token: goproto.String("token"), TokenUrl: goproto.String("https://example.test/link")}}})
	link, err := client.PutMessageLink(context.Background(), "11", "22")
	if err != nil || link.GetToken() != "token" || link.GetTokenUrl() != "https://example.test/link" {
		t.Fatalf("复制链接 = %+v, %v", link, err)
	}
}

func TestMessageMenuTranslateRequestsAndEntities(t *testing.T) {
	client := actionGateway(t, []actionExchange{{command: 1306, validate: func(t *testing.T, payload []byte) {
		var request pbtranslate.TranslateMessagesV3Request
		if err := goproto.Unmarshal(payload, &request); err != nil {
			t.Fatal(err)
		}
		if !request.GetIsTranslateByUser() || request.GetIsFromMessageUpdate() || len(request.GetTranslateContexts()) != 2 {
			t.Fatalf("翻译请求不符: %+v", &request)
		}
		contexts := request.GetTranslateContexts()
		if contexts[0].GetMessageId() != "om_original" || contexts[0].GetChatId() != "oc_chat" || contexts[0].GetManualTargetLanguage() != "en" || contexts[0].GetMessageContentVersion() != 3 {
			t.Fatalf("翻译上下文被改写: %+v", contexts[0])
		}
		if contexts[1].GetMessageId() != "om_second" || contexts[1].GetChatId() != "oc_chat" {
			t.Fatalf("第二条翻译上下文不符: %+v", contexts[1])
		}
	}}}, []actionReply{{command: 1306, message: &pbtranslate.TranslateMessagesV3Response{
		MessageIds: []string{"om_original", "om_second"}, TranslatedMessageIds: []string{"om_translated", "om_second_translated"},
		Entities: &pbentities.Entity{Messages: map[string]*pbentities.Message{
			"om_translated": {Id: goproto.String("om_translated"), Type: pbentities.Message_TEXT.Enum(), ChatId: goproto.String("oc_chat"),
				CreateTime: goproto.Int64(1), UpdateTime: goproto.Int64(1), RootId: goproto.String(""), Content: &pbentities.Content{}, UnreadCount: goproto.Int32(0)},
			"om_second_translated": {Id: goproto.String("om_second_translated"), Type: pbentities.Message_TEXT.Enum(), ChatId: goproto.String("oc_chat"),
				CreateTime: goproto.Int64(1), UpdateTime: goproto.Int64(1), RootId: goproto.String(""), Content: &pbentities.Content{}, UnreadCount: goproto.Int32(0)},
		}},
		TranslateErrors: []*pbtranslate.TranslateError{{MessageId: goproto.String("om_failed"), MessageSource: &pbentities.MessageSource{SourceType: pbentities.MessageSourceType_COMMON_MESSAGE.Enum()}, ErrorCode: goproto.Int64(100)}},
	}}})
	response, err := client.TranslateMessagesV3(context.Background(), []*pbtranslate.TranslateMessageContext{
		{MessageId: goproto.String("om_original"), ChatId: goproto.String("oc_chat"), ManualTargetLanguage: goproto.String("en"), MessageContentVersion: goproto.Int32(3)},
		{MessageId: goproto.String("om_second"), ChatId: goproto.String("oc_chat")},
	})
	if err != nil || len(response.GetEntities().GetMessages()) != 2 || len(response.GetTranslateErrors()) != 1 {
		t.Fatalf("翻译响应 = %+v, %v", response, err)
	}
}

func TestMessageMenuRemoveAndDeriveRequests(t *testing.T) {
	t.Run("remove", func(t *testing.T) {
		client := actionGateway(t, []actionExchange{{command: 1200, validate: func(t *testing.T, payload []byte) {
			var request pbmessages.RemoveMessagesFromUserRequest
			if err := goproto.Unmarshal(payload, &request); err != nil {
				t.Fatal(err)
			}
			if len(request.GetMessageIds()) != 2 || request.GetMessageIds()[0] != "om_original" || request.GetMessageIds()[1] != "123" {
				t.Fatalf("删除请求不符: %+v", &request)
			}
		}}}, []actionReply{{command: 1200, message: &pbmessages.RemoveMessagesFromUserResponse{}}})
		if err := client.RemoveMessagesFromUser(context.Background(), []string{"om_original", "123"}); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("derive", func(t *testing.T) {
		client := actionGateway(t, []actionExchange{{command: 900045, validate: func(t *testing.T, payload []byte) {
			var request pbmessages.DeriveMessagesToDocRequest
			if err := goproto.Unmarshal(payload, &request); err != nil {
				t.Fatal(err)
			}
			if request.GetChatId() != 11 || request.GetUserTimeZone() != "Asia/Shanghai" || len(request.GetMessageIds()) != 2 || request.GetMessageIds()[0] != 22 || request.GetMessageIds()[1] != 23 {
				t.Fatalf("导出请求不符: %+v", &request)
			}
		}}}, []actionReply{{command: 900045, message: &pbmessages.DeriveMessagesToDocResponse{
			DocUrl: goproto.String("https://example.test/doc"), DocTitle: goproto.String("title"), DocumentToken: goproto.String("doc-token"),
			DeriveMessageIds: []int64{22, 23}, RestrictedMessageIds: []int64{24},
		}}})
		doc, err := client.DeriveMessagesToDoc(context.Background(), "11", []string{"22", "23"}, "Asia/Shanghai")
		if err != nil || doc.GetDocUrl() != "https://example.test/doc" || len(doc.GetRestrictedMessageIds()) != 1 {
			t.Fatalf("导出响应 = %+v, %v", doc, err)
		}
	})
}

func TestMessageMenuRequiredResponseValidation(t *testing.T) {
	tests := []struct {
		name    string
		command int32
		call    func(*Client) error
	}{
		{"create_missing_pin", 4177, func(c *Client) error {
			_, err := c.CreateMessageChatPin(context.Background(), "11", "22", false)
			return err
		}},
		{"create_wrong_message", 4177, func(c *Client) error {
			_, err := c.CreateMessageChatPin(context.Background(), "11", "22", false)
			return err
		}},
		{"stick_missing_pin", 4187, func(c *Client) error {
			_, err := c.StickChatPinToTop(context.Background(), "11", "33", true)
			return err
		}},
		{"get_missing_version", 4184, func(c *Client) error { _, err := c.GetChatPinInfo(context.Background(), "11"); return err }},
		{"link_empty_token", 1150, func(c *Client) error { _, err := c.PutMessageLink(context.Background(), "11", "22"); return err }},
		{"translate_missing_entities", 1306, func(c *Client) error {
			_, err := c.TranslateMessagesV3(context.Background(), []*pbtranslate.TranslateMessageContext{{MessageId: goproto.String("om_1"), ChatId: goproto.String("oc_1")}})
			return err
		}},
		{"derive_empty_url", 900045, func(c *Client) error {
			_, err := c.DeriveMessagesToDoc(context.Background(), "11", []string{"22"}, "")
			return err
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var message goproto.Message
			switch tt.name {
			case "create_missing_pin":
				message = &pbpin.CreateMessageChatPinResponse{}
			case "create_wrong_message":
				message = &pbpin.CreateMessageChatPinResponse{Pins: []*pbpin.UniversalChatPin{{Id: goproto.Int64(33), MessagePinData: &pbpin.UniversalChatPin_MessagePin{MessageId: goproto.Int64(99)}}}}
			case "stick_missing_pin":
				message = &pbpin.StickChatPinToTopResponse{}
			case "get_missing_version":
				message = &pbpin.GetChatPinInfoResponse{}
			case "link_empty_token":
				message = &pbmessages.PutMessageLinkResponse{Token: goproto.String(""), TokenUrl: goproto.String("https://example.test")}
			case "translate_missing_entities":
				client := rawPacketGateway(t, proto.Packet{Command: tt.command})
				if err := tt.call(client); err == nil {
					t.Fatal("响应缺少必填语义字段应报错")
				}
				return
			case "derive_empty_url":
				message = &pbmessages.DeriveMessagesToDocResponse{DocUrl: goproto.String("")}
			}
			client := actionGateway(t, []actionExchange{{command: tt.command, validate: func(*testing.T, []byte) {}}}, []actionReply{{command: tt.command, message: message}})
			if err := tt.call(client); err == nil {
				t.Fatal("响应缺少必填语义字段应报错")
			}
		})
	}
}

func TestMessageMenuRejectsInvalidInputsAndNilContext(t *testing.T) {
	client := rawPacketGateway(t, proto.Packet{})
	calls := []struct {
		name string
		call func() error
	}{
		{"flag_id", func() error { return client.UpdateMessageFlag(context.Background(), "om_1", true) }},
		{"flag_context", func() error { return client.UpdateMessageFlag(nil, "1", true) }},
		{"pin_ids", func() error { _, err := client.CreateMessageChatPin(context.Background(), "0", "1", false); return err }},
		{"delete_pin_id", func() error { return client.DeleteUniversalChatPin(context.Background(), "1", "-2") }},
		{"stick_context", func() error { _, err := client.StickChatPinToTop(nil, "1", "2", true); return err }},
		{"get_id", func() error { _, err := client.GetChatPinInfo(context.Background(), "9223372036854775808"); return err }},
		{"link_ids", func() error { _, err := client.PutMessageLink(context.Background(), "1", "om_2"); return err }},
		{"translate_empty", func() error { _, err := client.TranslateMessagesV3(context.Background(), nil); return err }},
		{"translate_nil_item", func() error {
			_, err := client.TranslateMessagesV3(context.Background(), []*pbtranslate.TranslateMessageContext{nil})
			return err
		}},
		{"translate_blank_id", func() error {
			_, err := client.TranslateMessagesV3(context.Background(), []*pbtranslate.TranslateMessageContext{{MessageId: goproto.String(" "), ChatId: goproto.String("oc_1")}})
			return err
		}},
		{"remove_empty", func() error { return client.RemoveMessagesFromUser(context.Background(), nil) }},
		{"remove_blank", func() error { return client.RemoveMessagesFromUser(context.Background(), []string{"om_1", " "}) }},
		{"derive_empty", func() error { _, err := client.DeriveMessagesToDoc(context.Background(), "1", nil, ""); return err }},
		{"derive_overflow", func() error {
			_, err := client.DeriveMessagesToDoc(context.Background(), "1", []string{"1", "9223372036854775808"}, "")
			return err
		}},
	}
	for _, tt := range calls {
		t.Run(tt.name, func(t *testing.T) {
			if err := tt.call(); err == nil {
				t.Fatal("非法输入应报错")
			}
		})
	}
}

func TestMessageMenuGatewayErrorsAreSanitized(t *testing.T) {
	secret := "cookie=secret-cookie; token_url=https://example.test/private?ticket=secret-ticket"
	for _, tt := range []struct {
		name   string
		packet proto.Packet
	}{
		{"status", proto.Packet{Command: 1, Status: 5047, Payload: []byte(secret)}},
		{"bad_protobuf", proto.Packet{Command: 1, Payload: []byte{0xff, 0xff, 0xff}}},
		{"required_fields", proto.Packet{Command: 1}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			client := rawPacketGateway(t, tt.packet)
			_, err := client.PutMessageLink(context.Background(), "11", "22")
			if err == nil {
				t.Fatal("网关错误必须显式返回")
			}
			if strings.Contains(err.Error(), "secret") || strings.Contains(err.Error(), "ticket") || strings.Contains(err.Error(), "cookie") {
				t.Fatalf("错误泄露敏感载荷: %v", err)
			}
		})
	}
}
