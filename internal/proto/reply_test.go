package proto

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/billgone/feicraft/internal/model"
	pbbasic "github.com/billgone/feicraft/internal/pb/basic/v1/basic"
	pbbasicentities "github.com/billgone/feicraft/internal/pb/basic/v1/entities"
	pbentities "github.com/billgone/feicraft/internal/pb/entities/entities"
	pbim "github.com/billgone/feicraft/internal/pb/im/v1/messages"
	pbmessages "github.com/billgone/feicraft/internal/pb/messages"
	"google.golang.org/protobuf/proto"
)

func TestMessageFromMessageReplyCountAndPersistence(t *testing.T) {
	m := textEntityFixture(t, "om_root", "oc_group", "ou_self", "root", pbentities.Message_GROUP)
	m.ReplyCount = proto.String("2")
	msg, ok, err := MessageFromMessage("", m, false)
	if err != nil || !ok || msg.ReplyCount != 2 || !msg.ReplyCountKnown {
		t.Fatalf("ReplyCount 投影 = %+v, ok=%v, err=%v", msg, ok, err)
	}
	encoded, err := json.Marshal(msg)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(encoded), `"reply_count":2`) {
		t.Fatalf("content_json 缺少 reply_count: %s", encoded)
	}
	m.ReplyCount = proto.String("0")
	zero, _, err := MessageFromMessage("", m, false)
	if err != nil || zero.ReplyCount != 0 || !zero.ReplyCountKnown {
		t.Fatalf("显式零计数 = %+v, %v", zero, err)
	}
	m.ReplyCount = proto.String("")
	empty, _, err := MessageFromMessage("", m, false)
	if err != nil || empty.ReplyCount != 0 || empty.ReplyCountKnown {
		t.Fatalf("空计数 = %+v, %v", empty, err)
	}
	for _, bad := range []string{"oops", "1.5", " 2", "-1", "2147483648"} {
		m.ReplyCount = proto.String(bad)
		if _, _, err := MessageFromMessage("", m, false); err == nil {
			t.Fatalf("非法 reply_count %q 被静默接受", bad)
		}
	}
}

func TestParseThreadCountUpdatesRejectsNegativeCounts(t *testing.T) {
	for _, thread := range []*pbentities.Thread{
		{Id: proto.String("t"), RootMessageId: proto.String("om_root"), ReplyCount: proto.Int32(-1)},
		{Id: proto.String("t"), RootMessageId: proto.String("om_root"), NoReplyCount: proto.Int32(-1)},
	} {
		payload, err := proto.Marshal(&pbmessages.PushMessagesRequest{Threads: map[string]*pbentities.Thread{"t": thread}})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := ParseThreadCountUpdates(payload); err == nil {
			t.Fatalf("负计数被接受: %+v", thread)
		}
	}
}

func TestParseThreadCountUpdates(t *testing.T) {
	payload := pushMessagesFixture(t, nil, nil)
	var push pbmessages.PushMessagesRequest
	if err := proto.Unmarshal(payload, &push); err != nil {
		t.Fatal(err)
	}
	push.Threads = map[string]*pbentities.Thread{
		"thread_a": {Id: proto.String("thread_a"), RootMessageId: proto.String("om_root"), ReplyCount: proto.Int32(3), NoReplyCount: proto.Int32(1), UpdateTime: proto.Int64(100), LatestReplyTime: proto.Int64(99)},
		"thread_b": {Id: proto.String("thread_b"), RootMessageId: proto.String("om_other")},
	}
	payload, _ = proto.Marshal(&push)
	updates, err := ParseThreadCountUpdates(payload)
	if err != nil || len(updates) != 2 {
		t.Fatalf("线程更新 = %+v, %v", updates, err)
	}
	if updates[0].RootID != "om_other" || updates[1].RootID != "om_root" || updates[1].ReplyCount != 3 || updates[1].NoReplyCount != 1 || updates[1].UpdateTime != 100 || updates[1].LatestReplyTime != 99 || !updates[1].HasReplyCount || !updates[1].HasNoReplyCount || updates[0].HasReplyCount {
		t.Fatalf("线程字段投影错误: %+v", updates)
	}
	if _, err := ParseThreadCountUpdates([]byte{0xff}); err == nil {
		t.Fatal("坏线程载荷未报错")
	}
	// 缺少 map value 的条目不能被 protobuf-go 静默当作空 Thread。
	if _, err := ParseThreadCountUpdates([]byte{0x12, 0x02, 0x0a, 0x00}); err == nil {
		t.Fatal("缺 value 的线程映射未报错")
	}
}

func getRepliesPacket(t *testing.T, response *pbim.GetRepliesResponse) []byte {
	t.Helper()
	// 兼容 MarshalPacket 把 proto2 required 缺席转换为 nil，交由解析器报错。
	payload, _ := proto.Marshal(response)
	return MarshalPacket(Packet{PayloadType: PayloadPB, Command: CommandGetReplies, Payload: payload})
}

func replyEntity(t *testing.T, id string, position int32) *pbbasicentities.Message {
	t.Helper()
	return &pbbasicentities.Message{Id: proto.String(id), ChatId: proto.String("oc_group"), Type: pbbasicentities.Message_TEXT.Enum(),
		Content: &pbbasicentities.Content{Text: proto.String(id)}, CreateTime: proto.Int64(1), UpdateTime: proto.Int64(1), UnreadCount: proto.Int32(0), RootId: proto.String("om_root"), ParentId: proto.String("om_root"), Position: proto.Int32(position)}
}

func TestParseGetRepliesResponseSortsAndFailsClosed(t *testing.T) {
	response := &pbim.GetRepliesResponse{
		RootId: proto.String("om_root"), ChildIds: []string{"om_b", "om_a", "om_c"},
		Entity: &pbbasicentities.Entity{Messages: map[string]*pbbasicentities.Message{
			"om_root": replyEntity(t, "om_root", 1),
			"om_a":    replyEntity(t, "om_a", 2), "om_b": replyEntity(t, "om_b", 2), "om_c": replyEntity(t, "om_c", 3),
		}},
	}
	response.Entity.Messages["om_root"].ReplyCount = proto.Int32(7)
	response.Entity.Messages["om_c"].ReplyCount = proto.Int32(6)
	replies, err := ParseGetRepliesResponse(getRepliesPacket(t, response), "om_root")
	if err != nil || len(replies) != 4 {
		t.Fatalf("回复 = %+v, %v", replies, err)
	}
	if replies[0].ID != "om_root" || !replies[0].ReplyCountKnown || replies[0].ReplyCount != 7 || replies[1].ID != "om_a" || replies[2].ID != "om_b" || replies[3].ID != "om_c" || replies[1].Text != "om_a" || replies[1].ReplyCountKnown || replies[3].ReplyCount != 6 {
		t.Fatalf("排序错误: %+v", replies)
	}
	cases := []struct {
		name string
		edit func(*pbim.GetRepliesResponse)
	}{
		{"缺root实体", func(r *pbim.GetRepliesResponse) { delete(r.Entity.Messages, "om_root") }},
		{"缺child实体", func(r *pbim.GetRepliesResponse) { delete(r.Entity.Messages, "om_b") }},
		{"错root", func(r *pbim.GetRepliesResponse) { r.RootId = proto.String("om_other") }},
		{"child实体ID不匹配", func(r *pbim.GetRepliesResponse) { r.Entity.Messages["om_b"].Id = proto.String("om_wrong") }},
		{"child不属于root", func(r *pbim.GetRepliesResponse) { r.Entity.Messages["om_b"].RootId = proto.String("om_other") }},
		{"空root", func(r *pbim.GetRepliesResponse) { r.RootId = nil }},
		{"空entity", func(r *pbim.GetRepliesResponse) { r.Entity = nil }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			copy := proto.Clone(response).(*pbim.GetRepliesResponse)
			tc.edit(copy)
			if _, err := ParseGetRepliesResponse(getRepliesPacket(t, copy), "om_root"); err == nil {
				t.Fatal("异常响应未 fail closed")
			}
		})
	}
	// 有效空回复列表也必须带 root 实体。
	response.ChildIds = nil
	response.Entity.Messages = map[string]*pbbasicentities.Message{"om_root": replyEntity(t, "om_root", 1)}
	if replies, err := ParseGetRepliesResponse(getRepliesPacket(t, response), "om_root"); err != nil || len(replies) != 1 || replies[0].ID != "om_root" {
		t.Fatalf("空回复 = %+v, %v", replies, err)
	}
}

func TestParseGetRepliesResponseAcceptsSuccessfulNonEchoedCommand(t *testing.T) {
	response := &pbim.GetRepliesResponse{RootId: proto.String("om_root"), ChildIds: []string{"om_reply"},
		Entity: &pbbasicentities.Entity{Messages: map[string]*pbbasicentities.Message{
			"om_root": replyEntity(t, "om_root", 1), "om_reply": replyEntity(t, "om_reply", 2),
		}}}
	payload, err := proto.Marshal(response)
	if err != nil {
		t.Fatal(err)
	}
	for _, command := range []int32{0, 1, 23} {
		packet := MarshalPacket(Packet{Command: command, Payload: payload})
		replies, err := ParseGetRepliesResponse(packet, "om_root")
		if err != nil || len(replies) != 2 || replies[0].ID != "om_root" || replies[1].ID != "om_reply" {
			t.Fatalf("成功响应 command=%d 被拒绝: %+v, %v", command, replies, err)
		}
	}
}

func TestParseGetRepliesResponseRejectsBadPacket(t *testing.T) {
	if _, err := ParseGetRepliesResponse([]byte{0xff}, "om_root"); err == nil {
		t.Fatal("坏 Packet 未报错")
	}
	response := &pbim.GetRepliesResponse{RootId: proto.String("om_root"), Entity: &pbbasicentities.Entity{Messages: map[string]*pbbasicentities.Message{"om_root": replyEntity(t, "om_root", 1)}}}
	if _, err := ParseGetRepliesResponse(getRepliesPacket(t, response), ""); err == nil {
		t.Fatal("空 root 参数未报错")
	}
}

func v1RichTextFixture(t *testing.T, text string) *pbbasicentities.RichText {
	t.Helper()
	return &pbbasicentities.RichText{InnerText: proto.String(text), ElementIds: []string{"txt"},
		Elements: map[string]*pbbasicentities.RichTextElement{"txt": {Tag: pbbasicentities.RichTextElement_TEXT.Enum(), Property: &pbbasicentities.RichTextElement_PropertySet{Text: &pbbasicentities.RichTextElement_TextProperty{Content: proto.String(text)}}}}}
}

func TestMessageFromV1EntityProjectsRichTypes(t *testing.T) {
	post := replyEntity(t, "om_post", 2)
	post.Type = pbbasicentities.Message_POST.Enum()
	post.Content = &pbbasicentities.Content{Title: proto.String("标题"), RichText: v1RichTextFixture(t, "正文")}
	post.Content.RichText.ElementIds = append(post.Content.RichText.ElementIds, "at")
	post.Content.RichText.Elements["at"] = &pbbasicentities.RichTextElement{Tag: pbbasicentities.RichTextElement_AT.Enum(), Property: &pbbasicentities.RichTextElement_PropertySet{At: &pbbasicentities.RichTextElement_AtProperty{UserId: proto.String("ou_peer"), Content: proto.String("@同事")}}}
	msg, err := messageFromV1Entity("", post)
	if err != nil || msg.Text != "标题 正文@同事" || len(msg.Mentions) != 1 || msg.Mentions[0].UserID != "ou_peer" || msg.Status != model.MessageStatusNormal {
		t.Fatalf("POST 投影 = %+v, %v", msg, err)
	}

	image := replyEntity(t, "om_image", 3)
	image.Type = pbbasicentities.Message_IMAGE.Enum()
	image.Content = &pbbasicentities.Content{Image: &pbbasic.ImageSet{Key: proto.String("img_key")}}
	msg, err = messageFromV1Entity("", image)
	if err != nil || msg.ImageKey != "img_key" || msg.Kind != model.MessageKindImage || msg.Status != model.MessageStatusNormal {
		t.Fatalf("IMAGE 投影 = %+v, %v", msg, err)
	}

	card := replyEntity(t, "om_card", 4)
	card.Type = pbbasicentities.Message_CARD.Enum()
	card.Content = &pbbasicentities.Content{CardContent: &pbbasicentities.CardContent{
		Type: pbbasicentities.CardContent_TEXT.Enum(), CardVersion: proto.Int32(2),
		CardHeader: &pbbasicentities.CardContent_CardHeader{Title: proto.String("卡片标题"), Theme: proto.String("blue"), Style: map[string]string{"color": "#fff"}},
		Richtext: &pbbasicentities.RichText{InnerText: proto.String("卡片正文打开"), ElementIds: []string{"txt", "button"}, Elements: map[string]*pbbasicentities.RichTextElement{
			"txt":    {Tag: pbbasicentities.RichTextElement_TEXT.Enum(), Property: &pbbasicentities.RichTextElement_PropertySet{Text: &pbbasicentities.RichTextElement_TextProperty{Content: proto.String("卡片正文")}}},
			"button": {Tag: pbbasicentities.RichTextElement_BUTTON.Enum(), ChildIds: []string{"label"}, Property: &pbbasicentities.RichTextElement_PropertySet{Button: &pbbasicentities.RichTextElement_ButtonProperty{ActionId: proto.String("open"), Mode: proto.String("primary")}}},
			"label":  {Tag: pbbasicentities.RichTextElement_TEXT.Enum(), Property: &pbbasicentities.RichTextElement_PropertySet{Text: &pbbasicentities.RichTextElement_TextProperty{Content: proto.String("打开")}}},
		}},
		Actions: map[string]*pbbasicentities.CardAction{"open": {Url: proto.String(""), Method: pbbasicentities.CardAction_OPEN_URL.Enum(), OpenUrl: &pbbasicentities.CardAction_Url{Url: proto.String("https://example.test")}}},
	}}
	msg, err = messageFromV1Entity("", card)
	if err != nil || msg.Card == nil || msg.CardSummary != "卡片标题" || msg.Card.Header.Title != "卡片标题" || len(msg.Card.Body) != 1 || msg.Card.Body[0].Text != "卡片正文" {
		t.Fatalf("CARD 投影 = %+v, %v", msg, err)
	}
	if len(msg.Card.Actions) != 1 || msg.Card.Actions[0].Label != "打开" || msg.Card.Actions[0].URL != "https://example.test" || msg.Card.Actions[0].Mode != "primary" {
		t.Fatalf("CARD actions 投影 = %+v", msg.Card.Actions)
	}
}

func TestMessageFromV1EntityProjectsAttachmentsAndSystem(t *testing.T) {
	file := replyEntity(t, "om_file", 2)
	file.Type = pbbasicentities.Message_FILE.Enum()
	file.Content = &pbbasicentities.Content{Attachments: []*pbbasicentities.File{{Name: proto.String("a.pdf"), Size: proto.Int64(123), Mime: proto.String("application/pdf")}}}
	msg, err := messageFromV1Entity("", file)
	if err != nil || msg.Kind != model.MessageKindFile || msg.FileName != "a.pdf" || msg.FileSize != 123 || msg.FileMIME != "application/pdf" {
		t.Fatalf("FILE 投影 = %+v, %v", msg, err)
	}

	for _, tc := range []struct {
		kind      model.MessageKind
		typeValue pbbasicentities.Message_Type
	}{{model.MessageKindAudio, pbbasicentities.Message_AUDIO}, {model.MessageKindMedia, pbbasicentities.Message_MEDIA}} {
		entity := replyEntity(t, "om_duration", 3)
		entity.Type = tc.typeValue.Enum()
		entity.Content = &pbbasicentities.Content{Duration: proto.Int32(1500)}
		msg, err := messageFromV1Entity("", entity)
		if err != nil || msg.Kind != tc.kind || msg.Duration != 1500*time.Millisecond {
			t.Fatalf("%s 投影 = %+v, %v", tc.kind, msg, err)
		}
	}

	sticker := replyEntity(t, "om_sticker", 4)
	sticker.Type = pbbasicentities.Message_STICKER.Enum()
	sticker.Content = &pbbasicentities.Content{Key: proto.String("sticker_key")}
	msg, err = messageFromV1Entity("", sticker)
	if err != nil || msg.Kind != model.MessageKindImage || msg.ImageKey != "sticker_key" {
		t.Fatalf("STICKER 投影 = %+v, %v", msg, err)
	}

	folder := replyEntity(t, "om_folder", 5)
	folder.Type = pbbasicentities.Message_FOLDER.Enum()
	folder.Content = &pbbasicentities.Content{Name: proto.String("目录"), Size: proto.Int64(0)}
	msg, err = messageFromV1Entity("", folder)
	if err != nil || msg.Kind != model.MessageKindFile || msg.FileName != "目录" {
		t.Fatalf("FOLDER 投影 = %+v, %v", msg, err)
	}

	system := replyEntity(t, "om_system", 6)
	system.Type = pbbasicentities.Message_SYSTEM.Enum()
	system.Content = &pbbasicentities.Content{Template: proto.String("{from_user} invite {to_chatters}"), SystemTypeValue: proto.Int32(7),
		Values: map[string]string{"from_user": "Alice", "to_chatters": "Bob"},
		ContentValues: map[string]*pbbasicentities.Content_ContentValue{
			"from_user":   {Type: pbbasicentities.Content_USER.Enum(), Ids: []string{"ou_a"}},
			"to_chatters": {Type: pbbasicentities.Content_CHATTER.Enum(), Ids: []string{"ou_b"}},
		}}
	msg, err = messageFromV1Entity("", system)
	if err != nil || msg.Kind != model.MessageKindSystem || msg.SystemEvent == nil || msg.SystemEvent.TypeNum != 7 || !strings.Contains(msg.Text, "Alice") || !strings.Contains(msg.Text, "Bob") || len(msg.SystemEvent.Values) != 2 {
		t.Fatalf("SYSTEM 投影 = %+v, %v", msg, err)
	}
}

func TestMessageFromV1EntityProjectsNestedSystemValuesAndActions(t *testing.T) {
	system := replyEntity(t, "om_system_nested", 7)
	system.Type = pbbasicentities.Message_SYSTEM.Enum()
	system.Content = &pbbasicentities.Content{
		Template: proto.String("{user}"),
		SystemContentValues: map[string]*pbbasicentities.Content_SystemContentValue{
			"user": {Type: pbbasicentities.Content_USER.Enum(), ContentValues: []*pbbasicentities.Content_SystemContentValue_ContentValue{
				{Value: proto.String("Alice"), Id: proto.String("ou_a"), IsClickable: proto.Bool(true)},
				{Value: proto.String("!"), Id: proto.String("ou_b")},
			}},
		},
		ItemActions: map[int32]*pbbasicentities.SystemMessageItemAction{
			1: {Action: &pbbasicentities.SystemMessageItemAction_InviteAtChatters_{InviteAtChatters: &pbbasicentities.SystemMessageItemAction_InviteAtChatters{AtChatterIds: []int64{42}}}},
			2: {Action: &pbbasicentities.SystemMessageItemAction_Url_{Url: &pbbasicentities.SystemMessageItemAction_Url{Web: proto.String("https://example.test")}}},
			3: {Action: &pbbasicentities.SystemMessageItemAction_LarkCommand_{LarkCommand: &pbbasicentities.SystemMessageItemAction_LarkCommand{Cmd: proto.Int32(99)}}},
			4: {Action: &pbbasicentities.SystemMessageItemAction_ChatterTooltip_{ChatterTooltip: &pbbasicentities.SystemMessageItemAction_ChatterTooltip{}}},
		},
	}
	msg, err := messageFromV1Entity("", system)
	if err != nil {
		t.Fatal(err)
	}
	value := msg.SystemEvent.Values["user"]
	if value.Text != "Alice!" || len(value.IDs) != 1 || value.IDs[0] != "ou_a" || !value.Clickable {
		t.Fatalf("嵌套系统变量 = %+v", value)
	}
	if len(msg.SystemEvent.Actions) != 4 || msg.SystemEvent.Actions[1].Kind != "invite_at_chatters" || msg.SystemEvent.Actions[2].Kind != "url" || msg.SystemEvent.Actions[3].Kind != "lark_command" || msg.SystemEvent.Actions[4].Kind != "chatter_tooltip" {
		t.Fatalf("系统动作 = %+v", msg.SystemEvent.Actions)
	}

	for _, bad := range []*pbbasicentities.Content{
		{SystemContentValues: map[string]*pbbasicentities.Content_SystemContentValue{"user": {}}},
		{SystemContentValues: map[string]*pbbasicentities.Content_SystemContentValue{"user": {ContentValues: []*pbbasicentities.Content_SystemContentValue_ContentValue{nil}}}},
		{ItemActions: map[int32]*pbbasicentities.SystemMessageItemAction{1: nil}},
	} {
		system.Content = bad
		if _, err := messageFromV1Entity("", system); err == nil {
			t.Fatalf("坏系统内容被静默接受: %+v", bad)
		}
	}
}

func TestMessageFromV1EntityRejectsBadAttachmentFields(t *testing.T) {
	for _, tc := range []struct {
		name      string
		typeValue pbbasicentities.Message_Type
		content   *pbbasicentities.Content
	}{
		{"FILE缺名称", pbbasicentities.Message_FILE, &pbbasicentities.Content{Attachments: []*pbbasicentities.File{{Size: proto.Int64(1)}}}},
		{"FILE负大小", pbbasicentities.Message_FILE, &pbbasicentities.Content{Name: proto.String("a"), Size: proto.Int64(-1)}},
		{"FILE nil附件", pbbasicentities.Message_FILE, &pbbasicentities.Content{Attachments: []*pbbasicentities.File{nil}}},
		{"AUDIO负时长", pbbasicentities.Message_AUDIO, &pbbasicentities.Content{Duration: proto.Int32(-1)}},
		{"MEDIA负时长", pbbasicentities.Message_MEDIA, &pbbasicentities.Content{Duration: proto.Int32(-1)}},
		{"STICKER缺key", pbbasicentities.Message_STICKER, &pbbasicentities.Content{}},
		{"SYSTEM nil变量", pbbasicentities.Message_SYSTEM, &pbbasicentities.Content{ContentValues: map[string]*pbbasicentities.Content_ContentValue{"x": nil}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			entity := replyEntity(t, "om_bad", 2)
			entity.Type = tc.typeValue.Enum()
			entity.Content = tc.content
			if _, err := messageFromV1Entity("", entity); err == nil {
				t.Fatal("坏字段被接受")
			}
		})
	}
}

func TestMessageFromV1EntityRejectsMissingOrNegative(t *testing.T) {
	for _, edit := range []func(*pbbasicentities.Message){
		func(m *pbbasicentities.Message) { m.ReplyCount = proto.Int32(-1) },
		func(m *pbbasicentities.Message) { m.Type = pbbasicentities.Message_IMAGE.Enum() },
		func(m *pbbasicentities.Message) { m.Content = nil },
		func(m *pbbasicentities.Message) { m.Type = pbbasicentities.Message_Type(9999).Enum() },
	} {
		entity := replyEntity(t, "om_bad", 2)
		edit(entity)
		if _, err := messageFromV1Entity("", entity); err == nil {
			t.Fatalf("异常实体被接受: %+v", entity)
		}
	}
}

func TestMessageFromV1EntityReplyCountKnown(t *testing.T) {
	entity := replyEntity(t, "om_known", 2)
	absent, err := messageFromV1Entity("", entity)
	if err != nil || absent.ReplyCountKnown {
		t.Fatalf("V1 缺席计数 = %+v, %v", absent, err)
	}
	entity.ReplyCount = proto.Int32(0)
	zero, err := messageFromV1Entity("", entity)
	if err != nil || !zero.ReplyCountKnown || zero.ReplyCount != 0 {
		t.Fatalf("V1 显式零计数 = %+v, %v", zero, err)
	}
}

func TestMessageReplyCountJSONRoundTrip(t *testing.T) {
	var msg model.Message
	if err := json.Unmarshal([]byte(`{"id":"om_root","reply_count":7,"reply_count_known":true}`), &msg); err != nil || msg.ReplyCount != 7 || !msg.ReplyCountKnown {
		t.Fatalf("content_json 恢复 = %+v, %v", msg, err)
	}
}
