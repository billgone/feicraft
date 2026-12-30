package proto

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/qiangyt/FeiCraft/internal/model"
	pbbasic "github.com/qiangyt/FeiCraft/internal/pb/basic/v1/basic"
	pbbasicentities "github.com/qiangyt/FeiCraft/internal/pb/basic/v1/entities"
	pbentities "github.com/qiangyt/FeiCraft/internal/pb/entities/entities"
	pbim "github.com/qiangyt/FeiCraft/internal/pb/im/v1/messages"
	pbmessages "github.com/qiangyt/FeiCraft/internal/pb/messages"
	"google.golang.org/protobuf/proto"
)

func TestMessageFromMessageReplyCountAndPersistence(t *testing.T) {
	m := textEntityFixture(t, "om_root", "oc_group", "ou_self", "root", pbentities.Message_GROUP)
	m.ReplyCount = proto.String("2")
	msg, ok, err := MessageFromMessage("", m, false)
	if err != nil || !ok || msg.ReplyCount != 2 {
		t.Fatalf("ReplyCount 投影 = %+v, ok=%v, err=%v", msg, ok, err)
	}
	encoded, err := json.Marshal(msg)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(encoded), `"reply_count":2`) {
		t.Fatalf("content_json 缺少 reply_count: %s", encoded)
	}
	m.ReplyCount = proto.String("")
	empty, _, err := MessageFromMessage("", m, false)
	if err != nil || empty.ReplyCount != 0 {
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
	response.Entity.Messages["om_c"].ReplyCount = proto.Int32(6)
	replies, err := ParseGetRepliesResponse(getRepliesPacket(t, response), "om_root")
	if err != nil || len(replies) != 3 {
		t.Fatalf("回复 = %+v, %v", replies, err)
	}
	if replies[0].ID != "om_a" || replies[1].ID != "om_b" || replies[2].ID != "om_c" || replies[0].Text != "om_a" || replies[2].ReplyCount != 6 {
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
	if replies, err := ParseGetRepliesResponse(getRepliesPacket(t, response), "om_root"); err != nil || len(replies) != 0 {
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
		if err != nil || len(replies) != 1 || replies[0].ID != "om_reply" {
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

func TestMessageReplyCountJSONRoundTrip(t *testing.T) {
	var msg model.Message
	if err := json.Unmarshal([]byte(`{"id":"om_root","reply_count":7}`), &msg); err != nil || msg.ReplyCount != 7 {
		t.Fatalf("content_json 恢复 = %+v, %v", msg, err)
	}
}
