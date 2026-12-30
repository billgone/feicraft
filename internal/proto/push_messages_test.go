package proto

// 网关 P1 接收广度的解码层测试：群聊/话题群文本、消息元数据、@我标记与
// 非文本占位。夹具一律用生成类型构造（与手写 wire 对照的既有惯例一致），
// 字段号依据 docs/research/feishu-gateway-protocol.md §3/§3.2 与
// pb-desc-arbitration.md §3。

import (
	"testing"
	"time"

	"github.com/billgone/feicraft/internal/model"
	pbentities "github.com/billgone/feicraft/internal/pb/entities/entities"
	pbmessages "github.com/billgone/feicraft/internal/pb/messages"
	goproto "google.golang.org/protobuf/proto"
)

// textEntityFixture 用生成类型构造一条文本消息实体。
func textEntityFixture(t *testing.T, id, chatID, sender, text string, chatType pbentities.Message_ChatType) *pbentities.Message {
	t.Helper()
	content, err := goproto.Marshal(&pbentities.TextContent{Text: goproto.String(text)})
	if err != nil {
		t.Fatal(err)
	}
	return &pbentities.Message{
		Id:       goproto.String(id),
		Type:     pbentities.Message_TEXT.Enum(),
		FromId:   goproto.String(sender),
		Content:  content,
		ChatId:   goproto.String(chatID),
		ChatType: chatType.Enum(),
	}
}

// pushMessagesFixture 用生成类型构造 cmd 6 推送载荷；atMe 对应
// messages_at_me=9（map<消息 id, bool>）。
func pushMessagesFixture(t *testing.T, msgs map[string]*pbentities.Message, atMe map[string]bool) []byte {
	t.Helper()
	push := pbmessages.PushMessagesRequest{Messages: msgs}
	if atMe != nil {
		push.MessagesAtMe = atMe
	}
	payload, err := goproto.Marshal(&push)
	if err != nil {
		t.Fatal(err)
	}
	return payload
}

// 群聊（chatType=2）与话题群（chatType=3）文本必须被解码并携带会话形态；
// 话题群里无 rootId 的非系统消息以自身 id 作为话题锚点（研究文档 §3）。
func TestParsePushMessagesSurfacesGroupAndTopicText(t *testing.T) {
	group := textEntityFixture(t, "om_group", "oc_group", "ou_peer", "群聊文本", pbentities.Message_GROUP)
	topicReply := textEntityFixture(t, "om_topic_reply", "oc_topic", "ou_peer", "话题回复", pbentities.Message_TOPIC_GROUP)
	topicReply.RootId = goproto.String("om_root")
	topicReply.ThreadId = goproto.String("om_thread")
	topicRoot := textEntityFixture(t, "om_topic_root", "oc_topic", "ou_peer", "话题首条", pbentities.Message_TOPIC_GROUP)
	payload := pushMessagesFixture(t, map[string]*pbentities.Message{
		"om_topic_root": topicRoot, "om_group": group, "om_topic_reply": topicReply,
	}, nil)
	messages, err := ParsePushMessages(payload)
	if err != nil {
		t.Fatal(err)
	}
	if len(messages) != 3 {
		t.Fatalf("解码消息数 = %d, want 3（群聊与话题群文本都应出现）: %+v", len(messages), messages)
	}
	byID := map[string]model.Message{}
	for _, m := range messages {
		byID[m.ID] = m
	}
	got := byID["om_group"]
	if got.ChatType != model.ChatTypeGroup || got.P2P || got.Text != "群聊文本" || got.ChatID != "oc_group" {
		t.Fatalf("群聊文本解码 = %+v", got)
	}
	reply := byID["om_topic_reply"]
	if reply.ChatType != model.ChatTypeTopicGroup || reply.RootID != "om_root" || reply.ThreadID != "om_thread" {
		t.Fatalf("话题回复解码 = %+v", reply)
	}
	root := byID["om_topic_root"]
	if root.RootID != "om_topic_root" {
		t.Fatalf("话题群首条消息应锚定自身话题: %+v", root)
	}
}

// 话题群里的系统消息（type=6）不锚定自身话题；无 rootId 时保持为空。
func TestParsePushMessagesDoesNotAnchorSystemMessageInTopicGroup(t *testing.T) {
	sys := &pbentities.Message{
		Id:       goproto.String("om_sys"),
		Type:     pbentities.Message_SYSTEM.Enum(),
		FromId:   goproto.String("ou_system"),
		Content:  mustSystemContent(t, "群主修改了群名"),
		ChatId:   goproto.String("oc_topic"),
		ChatType: pbentities.Message_TOPIC_GROUP.Enum(),
	}
	messages, err := ParsePushMessages(pushMessagesFixture(t, map[string]*pbentities.Message{"om_sys": sys}, nil))
	if err != nil {
		t.Fatal(err)
	}
	if len(messages) != 1 || messages[0].RootID != "" {
		t.Fatalf("话题群系统消息不应锚定自身: %+v", messages)
	}
}

// 推送必须携带消息元数据（position=13/status=6/createTime=4/fromId=3/
// rootId=8/parentId=9/threadId=20）与 messagesAtMe=9 的 @我标记。
func TestParsePushMessagesCarriesMetadataAndAtMe(t *testing.T) {
	m := textEntityFixture(t, "om_meta", "oc_group", "ou_peer", "带元数据", pbentities.Message_GROUP)
	m.Position = goproto.Int32(13)
	m.Status = pbentities.Message_NORMAL.Enum()
	m.CreateTime = goproto.Int64(1700000000)
	m.RootId = goproto.String("om_root_meta")
	m.ParentId = goproto.String("om_parent_meta")
	m.ThreadId = goproto.String("om_thread_meta")
	other := textEntityFixture(t, "om_other", "oc_group", "ou_peer", "未被@", pbentities.Message_GROUP)
	messages, err := ParsePushMessages(pushMessagesFixture(t,
		map[string]*pbentities.Message{"om_meta": m, "om_other": other},
		map[string]bool{"om_meta": true}))
	if err != nil {
		t.Fatal(err)
	}
	byID := map[string]model.Message{}
	for _, got := range messages {
		byID[got.ID] = got
	}
	got := byID["om_meta"]
	if got.Position != 13 || got.Status != model.MessageStatusNormal || !got.CreatedAt.Equal(time.Unix(1700000000, 0)) {
		t.Fatalf("position/status/createTime 解码 = %+v", got)
	}
	if got.RootID != "om_root_meta" || got.ParentID != "om_parent_meta" || got.ThreadID != "om_thread_meta" {
		t.Fatalf("话题元数据解码 = %+v", got)
	}
	if !got.AtMe {
		t.Fatalf("messagesAtMe=true 的消息未记录 @我: %+v", got)
	}
	if byID["om_other"].AtMe {
		t.Fatalf("未@的消息不应带 @我标记: %+v", byID["om_other"])
	}
}

// 非文本消息按类型解码为占位展示文本；未知类型显示未知占位。
func TestMessageFromMessageDecodesNonTextPlaceholders(t *testing.T) {
	for _, tc := range []struct {
		name    string
		msgType pbentities.Message_Type
		content func(t *testing.T) []byte
		want    string
	}{
		{name: "图片", msgType: pbentities.Message_IMAGE, want: "[图片]",
			content: func(*testing.T) []byte { return []byte{} }},
		{name: "文件", msgType: pbentities.Message_FILE, want: "[文件]",
			content: func(*testing.T) []byte { return []byte{} }},
		{name: "语音", msgType: pbentities.Message_AUDIO, want: "[语音]",
			content: func(*testing.T) []byte { return []byte{} }},
		{name: "视频", msgType: pbentities.Message_MEDIA, want: "[视频]",
			content: func(*testing.T) []byte { return []byte{} }},
		{name: "卡片", msgType: pbentities.Message_CARD, want: "[卡片]",
			content: func(*testing.T) []byte { return []byte{} }},
		{name: "表情等未支持类型", msgType: pbentities.Message_STICKER, want: "[未知消息类型]",
			content: func(*testing.T) []byte { return []byte{} }},
		{name: "富文本帖占位", msgType: pbentities.Message_POST, want: "[富文本]",
			content: func(*testing.T) []byte { b, _ := goproto.Marshal(&pbentities.PostContent{}); return b }},
		{name: "富文本帖标题与正文", msgType: pbentities.Message_POST, want: "公告标题 正文内容",
			content: func(t *testing.T) []byte {
				rich := richTextFixture(t, "正文内容")
				b, err := goproto.Marshal(&pbentities.PostContent{Title: goproto.String("公告标题"), RichText: rich})
				if err != nil {
					t.Fatal(err)
				}
				return b
			}},
		// 迭代 015：旧 items[].text 拼接已被取代（REA 实证真实数据该字段无
		// 文本）；无模板无 typeNum 的 SystemContent 回退显式占位。
		{name: "系统消息显式占位", msgType: pbentities.Message_SYSTEM, want: "[系统消息 type=0]",
			content: func(t *testing.T) []byte { return mustSystemContent(t, "群主修改了群名") }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := &pbentities.Message{
				Id:       goproto.String("om_place"),
				Type:     tc.msgType.Enum(),
				FromId:   goproto.String("ou_peer"),
				Content:  tc.content(t),
				ChatId:   goproto.String("oc_group"),
				ChatType: pbentities.Message_GROUP.Enum(),
			}
			got, ok, err := MessageFromMessage("om_place", m, false)
			if err != nil || !ok {
				t.Fatalf("MessageFromMessage ok=%v err=%v", ok, err)
			}
			if got.Text != tc.want {
				t.Fatalf("占位文本 = %q, want %q", got.Text, tc.want)
			}
		})
	}
}

// iter-009 N-2（AC-8）：FILE 消息 content 可解出文件名时，占位文本带文件名
// （"[文件]文件名"，无空格）；解不出回退 "[文件]"。文件名来自
// FileContent.name=2，纯函数路径，不依赖控制器。
func TestMessageFromMessageDecodesFileNameForFileMessages(t *testing.T) {
	for _, tc := range []struct {
		name    string
		content func(t *testing.T) []byte
		want    string
	}{
		{"文件名可解", func(t *testing.T) []byte {
			return mustMarshal(t, &pbentities.FileContent{Name: goproto.String("admin-xinai-需求.md")})
		}, "[文件]admin-xinai-需求.md"},
		{"文件名去空白", func(t *testing.T) []byte {
			return mustMarshal(t, &pbentities.FileContent{Name: goproto.String("  方案.pdf  ")})
		}, "[文件]方案.pdf"},
		{"无名回退占位", func(t *testing.T) []byte {
			return mustMarshal(t, &pbentities.FileContent{Key: goproto.String("file_key_1")})
		}, "[文件]"},
		{"坏形内容回退占位", func(*testing.T) []byte { return []byte{0xff} }, "[文件]"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := &pbentities.Message{
				Id:       goproto.String("om_file"),
				Type:     pbentities.Message_FILE.Enum(),
				FromId:   goproto.String("ou_peer"),
				Content:  tc.content(t),
				ChatId:   goproto.String("oc_group"),
				ChatType: pbentities.Message_GROUP.Enum(),
			}
			got, ok, err := MessageFromMessage("om_file", m, false)
			if err != nil || !ok {
				t.Fatalf("MessageFromMessage ok=%v err=%v", ok, err)
			}
			if got.Text != tc.want {
				t.Fatalf("文件占位文本 = %q, want %q", got.Text, tc.want)
			}
		})
	}
}

// 群聊富文本里的 AT/锚点叶子必须计入纯文本提取（@某人显示为属性内容）。
func TestDecodeRichTextIncludesAtAndAnchorLeaves(t *testing.T) {
	rich := &pbentities.RichText{
		ElementIds: []string{"e1", "e2", "e3"},
		InnerText:  goproto.String("你好 @张三 查看文档"),
		Elements: &pbentities.RichTextElements{
			Dictionary: map[string]*pbentities.RichTextElement{
				"e1": {Tag: pbentities.RichTextElement_TEXT.Enum(),
					Property: mustMarshal(t, &pbentities.RichTextElement_TextProperty{Content: goproto.String("你好 ")})},
				"e2": {Tag: pbentities.RichTextElement_AT.Enum(),
					Property: mustMarshal(t, &pbentities.RichTextElement_AtProperty{
						UserId: goproto.String("ou_zhang"), Content: goproto.String("@张三")})},
				"e3": {Tag: pbentities.RichTextElement_A.Enum(),
					Property: mustMarshal(t, &pbentities.RichTextElement_AnchorProperty{
						Href: goproto.String("https://example.com"), Content: goproto.String("查看文档")})},
			},
		},
	}
	rich.InnerText = nil // 清空 inner_text，强制走元素树提取。
	// 叶子文本按树序字面拼接：TEXT("你好 ") + AT("@张三") + A("查看文档")。
	if text := decodeRichText(rich); text != "你好 @张三查看文档" {
		t.Fatalf("富文本纯文本提取 = %q", text)
	}
}

// 文本消息内容解码失败必须 fail closed（与既有 TEXT 路径一致）。
func TestParsePushMessagesFailsClosedOnMalformedTextContent(t *testing.T) {
	m := textEntityFixture(t, "om_bad", "oc_group", "ou_peer", "x", pbentities.Message_GROUP)
	m.Content = []byte{0x08, 0xff} // 非法 varint
	if _, err := ParsePushMessages(pushMessagesFixture(t, map[string]*pbentities.Message{"om_bad": m}, nil)); err == nil {
		t.Fatal("文本内容坏形数据应报错而不是静默丢弃")
	}
}

// 未知会话形态（chatType=0）与缺少会话 id 的消息仍被忽略。
func TestParsePushMessagesIgnoresUnknownChatShape(t *testing.T) {
	unknown := textEntityFixture(t, "om_unknown", "oc_x", "ou_peer", "未知形态", pbentities.Message_ChatType(0))
	noChat := textEntityFixture(t, "om_nochat", "", "ou_peer", "无会话", pbentities.Message_P2P)
	messages, err := ParsePushMessages(pushMessagesFixture(t,
		map[string]*pbentities.Message{"om_unknown": unknown, "om_nochat": noChat}, nil))
	if err != nil {
		t.Fatal(err)
	}
	if len(messages) != 0 {
		t.Fatalf("未知形态消息应被忽略: %+v", messages)
	}
}

func richTextFixture(t *testing.T, text string) *pbentities.RichText {
	t.Helper()
	return &pbentities.RichText{
		ElementIds: []string{"element-1"},
		InnerText:  goproto.String(text),
		Elements: &pbentities.RichTextElements{
			Dictionary: map[string]*pbentities.RichTextElement{
				"element-1": {Tag: pbentities.RichTextElement_TEXT.Enum(), Property: []byte(text)},
			},
		},
	}
}

func mustSystemContent(t *testing.T, text string) []byte {
	t.Helper()
	// message_template 是 proto2 required，夹具必须显式置场（可为空串）。
	content, err := goproto.Marshal(&pbentities.SystemContent{
		MessageTemplate: goproto.String(""),
		SysContentValues: map[string]*pbentities.SystemContent_ContentValue{
			"1": {Items: []*pbentities.SystemContent_ContentValue_Item{{Text: goproto.String(text)}}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	return content
}

func mustMarshal(t *testing.T, m goproto.Message) []byte {
	t.Helper()
	b, err := goproto.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
