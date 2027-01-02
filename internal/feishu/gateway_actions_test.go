package feishu

import (
	"bytes"
	"context"
	"fmt"
	"hash/crc32"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/billgone/feicraft/internal/auth"
	pbchats "github.com/billgone/feicraft/internal/pb/chats"
	pbentities "github.com/billgone/feicraft/internal/pb/entities/entities"
	pbfeed "github.com/billgone/feicraft/internal/pb/feed"
	pbmessages "github.com/billgone/feicraft/internal/pb/messages"
	pbpan "github.com/billgone/feicraft/internal/pb/pan/pan"
	"github.com/billgone/feicraft/internal/proto"
	goproto "google.golang.org/protobuf/proto"
)

type actionExchange struct {
	command      int32
	payload      []byte
	validate     func(*testing.T, []byte)
	checkRequest func(*testing.T, *http.Request)
}

type actionReply struct {
	command int32
	message goproto.Message
}

func actionGateway(t *testing.T, exchanges []actionExchange, replies []actionReply) *Client {
	t.Helper()
	if len(exchanges) != len(replies) {
		t.Fatal("测试夹具的请求与响应数量不一致")
	}
	index := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if index >= len(exchanges) {
			t.Errorf("出现第 %d 个未预期的网关请求", index+1)
			http.Error(w, "unexpected request", http.StatusBadRequest)
			return
		}
		want := exchanges[index]
		reply := replies[index]
		index++
		if want.checkRequest != nil {
			want.checkRequest(t, r)
		}
		if got := r.Header.Get("X-Command"); got != fmt.Sprint(want.command) {
			t.Errorf("X-Command = %q, 期望 %d", got, want.command)
		}
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("读取请求失败: %v", err)
			http.Error(w, "read failed", http.StatusBadRequest)
			return
		}
		packet, err := proto.ParsePacket(body)
		if err != nil {
			t.Errorf("解析 Packet 失败: %v", err)
			http.Error(w, "bad packet", http.StatusBadRequest)
			return
		}
		if packet.Command != want.command || (want.payload != nil && !bytes.Equal(packet.Payload, want.payload)) || (want.payload == nil && want.validate == nil) {
			t.Errorf("第 %d 次请求 cmd/payload = %d/%x, 期望 %d/%x", index, packet.Command, packet.Payload, want.command, want.payload)
		}
		if want.validate != nil {
			want.validate(t, packet.Payload)
		}
		payload, err := goproto.Marshal(reply.message)
		if err != nil {
			t.Errorf("序列化测试响应失败: %v", err)
			http.Error(w, "bad reply", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/x-protobuf")
		_, _ = w.Write(proto.MarshalPacket(proto.Packet{Command: reply.command, Payload: payload}))
	}))
	t.Cleanup(func() {
		server.Close()
		if index != len(exchanges) {
			t.Errorf("网关调用次数 = %d, 期望 %d", index, len(exchanges))
		}
	})
	client, err := New(Options{Session: testSession(), Tickets: fakeTickets{}, GatewayURL: server.URL + "/im/gateway/"})
	if err != nil {
		t.Fatal(err)
	}
	return client
}

func mustActionMarshal(t *testing.T, message goproto.Message) []byte {
	t.Helper()
	payload, err := goproto.Marshal(message)
	if err != nil {
		t.Fatalf("序列化测试载荷失败: %v", err)
	}
	return payload
}

// TestUploadAndDownloadUseRegionWebOrigin 验证上传与媒体下载的 Origin/Referer
// 来自区域派生的 webOrigin，而不是写死的 open-dev.feishu.cn。
func TestUploadAndDownloadUseRegionWebOrigin(t *testing.T) {
	lark, err := auth.RegionByName("lark")
	if err != nil {
		t.Fatal(err)
	}
	if lark.WebOrigin() != "https://open-dev.larksuite.com" {
		t.Fatalf("lark webOrigin = %q", lark.WebOrigin())
	}
	var violations []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got, want := r.Header.Get("Origin"), lark.WebOrigin(); got != want {
			violations = append(violations, r.URL.Path+" Origin="+got)
		}
		if got, want := r.Header.Get("Referer"), lark.WebOrigin()+"/"; got != want {
			violations = append(violations, r.URL.Path+" Referer="+got)
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("data"))
	}))
	t.Cleanup(server.Close)

	oldValidator := validateMediaURL
	validateMediaURL = func(raw string) error { return nil }
	t.Cleanup(func() { validateMediaURL = oldValidator })

	client, err := New(Options{Session: testSession(), Tickets: fakeTickets{},
		GatewayURL: server.URL + "/im/gateway/", Region: lark})
	if err != nil {
		t.Fatal(err)
	}
	// 上传响应体不含有效 key，UploadImage 会报错，但请求头已在 handler 内断言。
	_, _ = client.UploadImage(context.Background(), []byte("img"), "a.png")

	metadata, err := DecodeMediaMetadata(mediaMessage(t, pbentities.Message_FILE, &pbentities.FileContent{Key: goproto.String("k"), Name: goproto.String("f.txt"), Mime: goproto.String("text/plain")}))
	if err != nil {
		t.Fatal(err)
	}
	download, err := client.DownloadMedia(context.Background(), metadata, 1024)
	if err != nil || string(download.Data) != "data" {
		t.Fatalf("DownloadMedia = %+v, %v", download, err)
	}
	if len(violations) != 0 {
		t.Fatalf("Origin/Referer 未按区域派生: %v", violations)
	}
}

func actionPutRequest(t *testing.T, payload []byte) *pbmessages.PutMessageRequest {
	t.Helper()
	var request pbmessages.PutMessageRequest
	if err := goproto.Unmarshal(payload, &request); err != nil {
		t.Errorf("解析 PutMessageRequest 失败: %v", err)
	}
	return &request
}

func actionPutReply(t *testing.T, id string) actionReply {
	t.Helper()
	return actionReply{command: proto.CommandPutMessage, message: &pbmessages.PutMessageResponse{
		Message: &pbentities.Message{Id: goproto.String(id)},
	}}
}

func TestSendTextWithOptionsReplyQuoteAndMentions(t *testing.T) {
	client := actionGateway(t, []actionExchange{{command: proto.CommandPutMessage, validate: func(t *testing.T, payload []byte) {
		request := actionPutRequest(t, payload)
		if request.GetRootId() != "om_root" || request.GetParentId() != "om_root" || request.GetIsReplyInThread() {
			t.Errorf("引用回复字段 root=%q parent=%q inThread=%v", request.GetRootId(), request.GetParentId(), request.GetIsReplyInThread())
		}
		if !reflect.DeepEqual(request.GetAtUserIdList(), []int64{42}) {
			t.Errorf("at_user_id_list = %v", request.GetAtUserIdList())
		}
		rich := request.GetContent().GetRichText()
		if len(rich.GetAtIds()) != 1 || len(rich.GetElementIds()) != 2 {
			t.Errorf("富文本 @ 元素 atIds=%v elementIds=%v", rich.GetAtIds(), rich.GetElementIds())
		}
	}}}, []actionReply{actionPutReply(t, "om_reply")})
	replyInThread := false
	id, err := client.SendTextWithOptions(context.Background(), "oc_chat", "你好", SendTextOptions{
		RootID: "om_root", Quote: true, AtUserIDs: []int64{42}, ReplyInThread: &replyInThread,
	})
	if err != nil || id != "om_reply" {
		t.Fatalf("发送引用回复 id = %q, err = %v", id, err)
	}
}

// TestSendTextWithOptionsEmojiElements 钉住默认表情发送协议（iter-023 真机
// 缺陷：只发 [泪奔] 后消息为空）：默认表情仍是 Message_TEXT，但正文中每个
// 已收录占位必须拆成 RichTextElement_EMOTION(10)，property 为
// EmotionProperty{key: 官方 key}；普通段继续用 TEXT，未知占位原样保留。
// 不得误走 Message_STICKER（那是图片贴纸消息，不是默认小黄脸）。
func TestSendTextWithOptionsEmojiElements(t *testing.T) {
	client := actionGateway(t, []actionExchange{{command: proto.CommandPutMessage, validate: func(t *testing.T, payload []byte) {
		request := actionPutRequest(t, payload)
		if request.GetType() != pbentities.Message_TEXT {
			t.Fatalf("默认表情消息类型 = %v，应为 TEXT（不是 STICKER）", request.GetType())
		}
		rich := request.GetContent().GetRichText()
		if rich.GetInnerText() != "看[泪奔]与[OK][未收录]" {
			t.Fatalf("inner_text = %q", rich.GetInnerText())
		}
		if len(rich.GetElementIds()) != 5 {
			t.Fatalf("element_ids = %v，应为 TEXT/EMOTION/TEXT/EMOTION/TEXT 五段", rich.GetElementIds())
		}
		wantTags := []pbentities.RichTextElement_Tag{
			pbentities.RichTextElement_TEXT, pbentities.RichTextElement_EMOTION,
			pbentities.RichTextElement_TEXT, pbentities.RichTextElement_EMOTION,
			pbentities.RichTextElement_TEXT,
		}
		wantKeys := []string{"", "TEARS", "", "OK", ""}
		for i, id := range rich.GetElementIds() {
			element := rich.GetElements().GetDictionary()[id]
			if element.GetTag() != wantTags[i] {
				t.Errorf("第 %d 段 tag = %v，期望 %v", i, element.GetTag(), wantTags[i])
			}
			if wantKeys[i] == "" {
				continue
			}
			var property pbentities.RichTextElement_EmotionProperty
			if err := goproto.Unmarshal(element.GetProperty(), &property); err != nil {
				t.Fatalf("第 %d 段 EmotionProperty 解码失败: %v", i, err)
			}
			if property.GetKey() != wantKeys[i] {
				t.Errorf("第 %d 段 emotion key = %q，期望 %q", i, property.GetKey(), wantKeys[i])
			}
		}
		// 真机网关可不回显请求命令（command=1 而非 cmd=5），统一 gatewayProto
		// 以 status 判定成败；旧 SendText 的强制命令回显校验曾在此误报失败。
	}}}, []actionReply{{command: 1, message: &pbmessages.PutMessageResponse{
		Message: &pbentities.Message{Id: goproto.String("om_emoji")},
	}}})
	id, err := client.SendTextWithOptions(context.Background(), "oc_chat", "看[泪奔]与[OK][未收录]", SendTextOptions{
		EmojiKeys: map[string]string{"泪奔": "TEARS", "OK": "OK"},
	})
	if err != nil || id != "om_emoji" {
		t.Fatalf("发送默认表情 id = %q, err = %v", id, err)
	}
}

func TestSendTextWithOptionsMarkdownPostTree(t *testing.T) {
	client := actionGateway(t, []actionExchange{{command: proto.CommandPutMessage, validate: func(t *testing.T, payload []byte) {
		request := actionPutRequest(t, payload)
		if request.GetType() != pbentities.Message_POST || request.GetContent().GetRichText() == nil {
			t.Fatalf("markdown 请求 type=%v content=%v", request.GetType(), request.GetContent())
		}
		rich := request.GetContent().GetRichText()
		if rich.GetInnerText() == "" || rich.GetElements() == nil || rich.GetVersion() != 1 || len(rich.GetElementIds()) != 2 || len(rich.GetAtIds()) != 1 {
			t.Errorf("POST 富文本缺少必填字段: %v", rich)
		}
		root := rich.GetElements().GetDictionary()[rich.GetElementIds()[0]]
		if root.GetTag() != pbentities.RichTextElement_DOCS || len(root.GetChildIds()) < 2 {
			t.Errorf("DOCS 根节点 = %v", root)
		}
		tags := map[pbentities.RichTextElement_Tag]bool{}
		for _, element := range rich.GetElements().GetDictionary() {
			tags[element.GetTag()] = true
		}
		for _, tag := range []pbentities.RichTextElement_Tag{pbentities.RichTextElement_H1, pbentities.RichTextElement_P, pbentities.RichTextElement_B, pbentities.RichTextElement_CODE} {
			if !tags[tag] {
				t.Errorf("markdown 富文本缺少标签 %v", tag)
			}
		}
		encoded, _ := goproto.Marshal(rich)
		if !bytes.Contains(encoded, []byte("粗体")) || !bytes.Contains(encoded, []byte("代码")) {
			t.Error("markdown 富文本丢失正文")
		}
	}}}, []actionReply{actionPutReply(t, "om_post")})
	if _, err := client.SendTextWithOptions(context.Background(), "oc_chat", "# 标题\n\n**粗体** 与 `代码`", SendTextOptions{Markdown: true, AtUserIDs: []int64{42}}); err != nil {
		t.Fatal(err)
	}
}

func TestRecallMessageValidatesCommandAndResponse(t *testing.T) {
	request := &pbmessages.DeleteMessageRequest{Id: goproto.String("om_recall")}
	client := actionGateway(t,
		[]actionExchange{{command: 9, payload: mustActionMarshal(t, request)}},
		[]actionReply{{command: 9, message: &pbmessages.DeleteMessageResponse{Message: goproto.String("ok")}}})
	if err := client.RecallMessage(context.Background(), "om_recall"); err != nil {
		t.Fatal(err)
	}
}

func TestForwardMessageSingleAndMerge(t *testing.T) {
	t.Run("逐条转发", func(t *testing.T) {
		client := actionGateway(t, []actionExchange{{command: 51, validate: func(t *testing.T, payload []byte) {
			var request pbmessages.PutTransmitMessageRequest
			if err := goproto.Unmarshal(payload, &request); err != nil {
				t.Error(err)
			}
			if request.GetMessageId() != "om_source" || !reflect.DeepEqual(request.GetChatIds(), []string{"oc_b"}) || len(request.GetCids()["oc_b"]) != 10 {
				t.Errorf("逐条转发请求 = %v", &request)
			}
		}}}, []actionReply{{command: 51, message: &pbmessages.PutTransmitMessageResponse{
			Messages: map[string]*pbentities.Message{"oc_b": {Id: goproto.String("om_b")}},
		}}})
		got, err := client.ForwardMessage(context.Background(), "om_source", []string{"oc_b"}, false, "")
		if err != nil || !reflect.DeepEqual(got, map[string]string{"oc_b": "om_b"}) {
			t.Fatalf("逐条转发结果 = %#v, err = %v", got, err)
		}
	})
	t.Run("合并转发线程回落", func(t *testing.T) {
		client := actionGateway(t, []actionExchange{{command: 1201, validate: func(t *testing.T, payload []byte) {
			var request pbmessages.PutMergeForwardMessageRequest
			if err := goproto.Unmarshal(payload, &request); err != nil {
				t.Error(err)
			}
			if !reflect.DeepEqual(request.GetMessageIds(), []string{"om_source"}) || !reflect.DeepEqual(request.GetToChatIds(), []string{"oc_b"}) || request.GetType() != pbmessages.PutMergeForwardMessageRequest_MESSAGE || request.GetLocale() != "zh_CN" || len(request.GetCids()["oc_b"]) != 10 {
				t.Errorf("合并转发请求 = %v", &request)
			}
		}}}, []actionReply{{command: 1201, message: &pbmessages.PutMergeForwardMessageResponse{
			ThreadMessages: map[string]*pbmessages.ForwardResponseInfo{"oc_b": {
				Message: &pbentities.Message{Id: goproto.String("om_merge")},
			}},
		}}})
		got, err := client.ForwardMessage(context.Background(), "om_source", []string{"oc_b"}, true, "zh_CN")
		if err != nil || got["oc_b"] != "om_merge" {
			t.Fatalf("合并转发结果 = %#v, err = %v", got, err)
		}
	})
}

func TestMarkReadUsesChatPositionAndMessageIDs(t *testing.T) {
	request := &pbmessages.PutReadMessagesRequest{
		ChatId: goproto.String("oc_chat"), MessageIds: []string{"om_a", "om_b"}, MaxPosition: goproto.Int32(17),
	}
	client := actionGateway(t,
		[]actionExchange{{command: 40, payload: mustActionMarshal(t, request)}},
		[]actionReply{{command: 40, message: &pbmessages.PutReadMessagesResponse{ReadPosition: goproto.Int32(17)}}})
	result, err := client.MarkRead(context.Background(), "oc_chat", 17, []string{"om_a", "om_b"})
	if err != nil || result.GetReadPosition() != 17 {
		t.Fatalf("已读结果 = %v, err = %v", result, err)
	}
}

func TestPullHistoryBatchesFiftyAndOrdersGeneratedMessages(t *testing.T) {
	positions := make([]int32, 0, 101)
	for i := int32(101); i >= 1; i-- {
		positions = append(positions, i)
	}
	var exchanges []actionExchange
	var replies []actionReply
	for start := 0; start < len(positions); start += 50 {
		end := start + 50
		if end > len(positions) {
			end = len(positions)
		}
		batch := make([]int32, end-start)
		for i := start; i < end; i++ {
			batch[i-start] = positions[len(positions)-1-i]
		}
		request := &pbmessages.PullMessagesByPositionsRequest{
			ChatId: goproto.String("oc_chat"), Positions: batch, NeedNextPosition: goproto.Bool(true),
		}
		exchanges = append(exchanges, actionExchange{command: 43, payload: mustActionMarshal(t, request)})
		response := &pbmessages.PullMessagesByPositionsResponse{Messages: map[int32]*pbentities.Message{}}
		for i, position := range batch {
			response.Messages[position] = &pbentities.Message{Id: goproto.String(fmt.Sprintf("om_%d", position))}
			if i == len(batch)-1 {
				response.HasMore = goproto.Bool(start+50 < len(positions))
				response.NextPosition = goproto.Int32(position - 1)
			}
		}
		replies = append(replies, actionReply{command: 43, message: response})
	}
	client := actionGateway(t, exchanges, replies)
	page, err := client.PullHistory(context.Background(), "oc_chat", positions, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Messages) != 101 || page.HasMore || page.NextPosition != 100 {
		t.Fatalf("历史页消息数=%d, hasMore=%v, next=%d", len(page.Messages), page.HasMore, page.NextPosition)
	}
	for i, message := range page.Messages {
		if got, want := message.GetPosition(), int32(i+1); got != want {
			t.Fatalf("第 %d 条 position = %d, 期望 %d", i, got, want)
		}
	}
}

func TestPullHistoryMessagesMapsUsableEntities(t *testing.T) {
	content, err := goproto.Marshal(&pbentities.TextContent{RichText: &pbentities.RichText{
		ElementIds: []string{"e"}, InnerText: goproto.String("历史"),
		Elements: &pbentities.RichTextElements{Dictionary: map[string]*pbentities.RichTextElement{
			"e": {Tag: pbentities.RichTextElement_TEXT.Enum(), Property: []byte("历史")},
		}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	client := actionGateway(t,
		[]actionExchange{{command: 43, validate: func(t *testing.T, payload []byte) {
			var request pbmessages.PullMessagesByPositionsRequest
			if err := goproto.Unmarshal(payload, &request); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(request.GetPositions(), []int32{1, 2}) {
				t.Errorf("历史位置 = %v", request.GetPositions())
			}
		}}},
		[]actionReply{{command: 43, message: &pbmessages.PullMessagesByPositionsResponse{Messages: map[int32]*pbentities.Message{
			1: {Id: goproto.String("om_a")}, // 非 P2P 文本应跳过。
			2: {Id: goproto.String("om_b"), ChatId: goproto.String("oc_chat"), Type: pbentities.Message_TEXT.Enum(),
				ChatType: pbentities.Message_P2P.Enum(), FromId: goproto.String("ou_peer"),
				Content: content},
		}}}})
	messages, err := client.PullHistoryMessages(context.Background(), "oc_chat", []int32{2, 1})
	if err != nil || len(messages) != 1 || messages[0].ID != "om_b" || messages[0].Text != "历史" || messages[0].Position != 2 {
		t.Fatalf("控制器历史消息 = %#v, err = %v", messages, err)
	}
}

func TestCreateP2PAndGroupChat(t *testing.T) {
	t.Run("P2P", func(t *testing.T) {
		client := actionGateway(t,
			[]actionExchange{{command: 13, validate: func(t *testing.T, payload []byte) {
				var request pbchats.PutChatRequest
				if err := goproto.Unmarshal(payload, &request); err != nil {
					t.Error(err)
				}
				if request.GetType() != pbentities.Chat_P2P || !reflect.DeepEqual(request.GetChatterIds(), []string{"ou_user"}) || len(request.GetCid()) != 10 {
					t.Errorf("P2P 创建请求 = %v", &request)
				}
			}}},
			[]actionReply{{command: 13, message: &pbchats.PutChatResponse{Chat: &pbentities.Chat{Id: goproto.String("oc_p2p"), Type: pbentities.Chat_P2P.Enum()}}}})
		chat, err := client.CreateP2PChat(context.Background(), "ou_user")
		if err != nil || chat.GetId() != "oc_p2p" {
			t.Fatalf("P2P 会话 = %v, err = %v", chat, err)
		}
	})
	t.Run("群聊", func(t *testing.T) {
		client := actionGateway(t,
			[]actionExchange{{command: 13, validate: func(t *testing.T, payload []byte) {
				var request pbchats.PutChatRequest
				if err := goproto.Unmarshal(payload, &request); err != nil {
					t.Error(err)
				}
				if request.GetType() != pbentities.Chat_GROUP || !reflect.DeepEqual(request.GetUserIds(), []string{"ou_a", "ou_b"}) || request.GetGroupName() != "测试群" || len(request.GetCid()) != 10 {
					t.Errorf("群聊创建请求 = %v", &request)
				}
			}}},
			[]actionReply{{command: 13, message: &pbchats.PutChatResponse{Chat: &pbentities.Chat{Id: goproto.String("oc_group"), Type: pbentities.Chat_GROUP.Enum()}}}})
		chat, err := client.CreateGroupChat(context.Background(), "测试群", []string{"ou_a", "ou_b"})
		if err != nil || chat.GetId() != "oc_group" {
			t.Fatalf("群聊 = %v, err = %v", chat, err)
		}
	})
	t.Run("官方PickEntities建群", func(t *testing.T) {
		client := actionGateway(t,
			[]actionExchange{{command: 13, validate: func(t *testing.T, payload []byte) {
				var request pbchats.PutChatRequest
				if err := goproto.Unmarshal(payload, &request); err != nil {
					t.Fatal(err)
				}
				if !reflect.DeepEqual(request.GetUserIds(), []string{"ou_a"}) || len(request.GetPickEntities()) != 2 {
					t.Fatalf("PickEntities 请求 = %v", &request)
				}
				if request.GetPickEntities()[0].GetPickType() != pbchats.PickType_CHAT || !reflect.DeepEqual(request.GetPickEntities()[0].GetPickIds(), []string{"oc_include"}) {
					t.Fatalf("CHAT pick = %v", request.GetPickEntities()[0])
				}
				if request.GetPickEntities()[1].GetPickType() != pbchats.PickType_DEPT || !reflect.DeepEqual(request.GetPickEntities()[1].GetPickIds(), []string{"d1"}) {
					t.Fatalf("DEPT pick = %v", request.GetPickEntities()[1])
				}
			}}},
			[]actionReply{{command: 13, message: &pbchats.PutChatResponse{Chat: &pbentities.Chat{Id: goproto.String("oc_pick"), Type: pbentities.Chat_GROUP.Enum()}}}})
		chatID, err := client.CreateGroupWithPicks(context.Background(), []string{"ou_a"}, []string{"oc_include"}, []string{"d1"})
		if err != nil || chatID != "oc_pick" {
			t.Fatalf("PickEntities 建群 = %q err=%v", chatID, err)
		}
	})
	t.Run("未命名群聊", func(t *testing.T) {
		client := actionGateway(t,
			[]actionExchange{{command: 13, validate: func(t *testing.T, payload []byte) {
				var request pbchats.PutChatRequest
				if err := goproto.Unmarshal(payload, &request); err != nil {
					t.Error(err)
				}
				// 官方创建群组并转发不传 group_name（iter-043 研究 §4）。
				if request.GetType() != pbentities.Chat_GROUP || !reflect.DeepEqual(request.GetUserIds(), []string{"ou_a"}) || request.GetGroupName() != "" || len(request.GetCid()) != 10 {
					t.Errorf("未命名群创建请求 = %v", &request)
				}
			}}},
			[]actionReply{{command: 13, message: &pbchats.PutChatResponse{Chat: &pbentities.Chat{Id: goproto.String("oc_new"), Type: pbentities.Chat_GROUP.Enum()}}}})
		chatID, err := client.CreateUnnamedGroupChat(context.Background(), []string{"ou_a"})
		if err != nil || chatID != "oc_new" {
			t.Fatalf("未命名群 = %q, err = %v", chatID, err)
		}
		if _, err := client.CreateUnnamedGroupChat(context.Background(), nil); err == nil {
			t.Fatal("空成员列表允许建群")
		}
	})
}

func TestGetChatsByIdsUsesGeneratedChatEntities(t *testing.T) {
	request := &pbchats.PullChatsByIdsRequest{ChatIds: []string{"oc_a", "oc_b"}}
	client := actionGateway(t,
		[]actionExchange{{command: 64, payload: mustActionMarshal(t, request)}},
		[]actionReply{{command: 64, message: &pbchats.PullChatsByIdsResponse{Chats: map[string]*pbentities.Chat{
			"oc_a": {Id: goproto.String("oc_a"), Name: goproto.String("甲")},
			"oc_b": {Id: goproto.String("oc_b"), Name: goproto.String("乙")},
		}}}})
	chats, err := client.GetChatsByIds(context.Background(), []string{"oc_b", "oc_a", "oc_a"})
	if err != nil || len(chats) != 2 || chats["oc_a"].GetName() != "甲" || chats["oc_b"].GetName() != "乙" {
		t.Fatalf("会话映射 = %#v, err = %v", chats, err)
	}
}

// TestGatewayActionsTolerateCommandMismatchAndRejectInvalidIDs
// 真机证据（2026-12-19）：官方网关不回显请求命令，gatewayProto 已改为只以
// status 判定成败——命令不匹配但载荷可解析为期望响应类型时必须被接受；
// 无效消息/会话 ID 仍在动作层拒绝。
func TestGatewayActionsTolerateCommandMismatchAndRejectInvalidIDs(t *testing.T) {
	client := actionGateway(t,
		[]actionExchange{{command: 9, payload: mustActionMarshal(t, &pbmessages.DeleteMessageRequest{Id: goproto.String("om_x")})}},
		[]actionReply{{command: 51, message: &pbmessages.DeleteMessageResponse{Message: goproto.String("ok")}}})
	if err := client.RecallMessage(context.Background(), "om_x"); err != nil {
		t.Fatalf("命令不匹配但载荷合法的响应不应被拒绝: %v", err)
	}
	client = actionGateway(t, []actionExchange{{command: 51, validate: func(t *testing.T, payload []byte) {
		var request pbmessages.PutTransmitMessageRequest
		if err := goproto.Unmarshal(payload, &request); err != nil || request.GetMessageId() != "om_x" {
			t.Errorf("错误 ID 测试请求 = %v, err=%v", &request, err)
		}
	}}}, []actionReply{{command: 51, message: &pbmessages.PutTransmitMessageResponse{
		Messages: map[string]*pbentities.Message{"oc_b": {Id: goproto.String("-1")}},
	}}})
	if _, err := client.ForwardMessage(context.Background(), "om_x", []string{"oc_b"}, false, ""); err == nil {
		t.Fatal("负数转发消息 ID 不应成功")
	}
}

func TestUploadImageMultipartAndKeyValidation(t *testing.T) {
	client := actionGateway(t, nil, nil)
	var requests int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		if r.URL.Path != "/api/image" || r.Method != http.MethodPost {
			t.Errorf("图片上传路径/方法 = %s %s", r.Method, r.URL.Path)
		}
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			t.Errorf("解析图片表单失败: %v", err)
			http.Error(w, "bad form", http.StatusBadRequest)
			return
		}
		file, header, err := r.FormFile("image")
		if err != nil || header.Filename != "pixel.png" {
			t.Errorf("图片表单字段错误: %v, %#v", err, header)
			http.Error(w, "bad image", http.StatusBadRequest)
			return
		}
		defer file.Close()
		data, _ := io.ReadAll(file)
		if !bytes.Equal(data, []byte("png-data")) {
			t.Errorf("图片字节 = %q", data)
		}
		_, _ = w.Write(mustActionMarshal(t, &pbpan.PutFileResponse{Key: goproto.String("img_key")}))
	}))
	defer server.Close()
	client.gatewayURL = server.URL + "/im/gateway/"
	key, err := client.UploadImage(context.Background(), []byte("png-data"), "pixel.png")
	if err != nil || key != "img_key" || requests != 1 {
		t.Fatalf("图片 key = %q, requests=%d, err=%v", key, requests, err)
	}
}

func TestUploadFileCreatePartsCompleteAndChecksumValidation(t *testing.T) {
	data := bytes.Repeat([]byte("x"), uploadPartSize+3)
	client := actionGateway(t, nil, nil)
	var requests int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		wantPath := []string{"/upload/create", "/upload/part", "/upload/part", "/upload/complete"}[requests-1]
		if r.URL.Path != wantPath {
			t.Errorf("第 %d 次上传路径 = %q, 期望 %q", requests, r.URL.Path, wantPath)
		}
		body, _ := io.ReadAll(r.Body)
		switch requests {
		case 1:
			var request pbpan.CreateFileUploadRequest
			if err := goproto.Unmarshal(body, &request); err != nil || request.GetFileName() != "data.bin" || request.GetFileSize() != int64(len(data)) {
				t.Errorf("创建上传请求 = %v, err=%v", &request, err)
			}
			_, _ = w.Write(mustActionMarshal(t, &pbpan.CreateFileUploadResponse{UploadId: goproto.String("upload_key")}))
		case 2, 3:
			part := requests - 1
			if r.URL.Query().Get("upload_id") != "upload_key" || r.URL.Query().Get("part_id") != fmt.Sprint(part) {
				t.Errorf("分块查询参数 = %s", r.URL.RawQuery)
			}
			start := (part - 1) * uploadPartSize
			end := start + uploadPartSize
			if end > len(data) {
				end = len(data)
			}
			if !bytes.Equal(body, data[start:end]) {
				t.Errorf("第 %d 块字节不匹配", part)
			}
			response := &pbpan.UploadFilePartResponse{PartId: goproto.Uint32(uint32(part)), Crc32: goproto.Uint32(crc32ForActionTest(data[start:end]))}
			_, _ = w.Write(mustActionMarshal(t, response))
		case 4:
			var request pbpan.CompleteFileUploadRequest
			if err := goproto.Unmarshal(body, &request); err != nil || request.GetUploadId() != "upload_key" || request.GetFileName() != "data.bin" || len(request.GetPartToCrc32()) != 2 {
				t.Errorf("完成上传请求 = %v, err=%v", &request, err)
			}
			_, _ = w.Write(mustActionMarshal(t, &pbpan.CompleteFileUploadResponse{Code: pbpan.CompleteFileUploadResponse_SUCCESS.Enum()}))
		}
	}))
	defer server.Close()
	client.gatewayURL = server.URL + "/im/gateway/"
	result, err := client.UploadFile(context.Background(), UploadFileRequest{FileName: "data.bin", Data: data})
	if err != nil || result.Key != "upload_key" || result.Size != int64(len(data)) || requests != 4 {
		t.Fatalf("文件上传结果 = %#v, requests=%d, err=%v", result, requests, err)
	}
}

func TestUploadFileRejectsChecksumMismatch(t *testing.T) {
	client := actionGateway(t, nil, nil)
	var requests int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		switch requests {
		case 1:
			_, _ = w.Write(mustActionMarshal(t, &pbpan.CreateFileUploadResponse{UploadId: goproto.String("upload_key")}))
		case 2:
			_, _ = w.Write(mustActionMarshal(t, &pbpan.UploadFilePartResponse{PartId: goproto.Uint32(1), Crc32: goproto.Uint32(0)}))
		default:
			t.Error("校验失败后不应调用 complete")
		}
	}))
	defer server.Close()
	client.gatewayURL = server.URL + "/im/gateway/"
	if _, err := client.UploadFile(context.Background(), UploadFileRequest{FileName: "data.bin", Data: []byte("not empty")}); err == nil || !strings.Contains(err.Error(), "checksum") {
		t.Fatalf("校验不一致错误 = %v", err)
	}
}

func crc32ForActionTest(data []byte) uint32 { return crc32.ChecksumIEEE(data) }

// TestMarshalActionPayloadConvertsMarshalFailureToError 验证动作载荷编码失败
// 转为返回错误：CompleteFileUploadRequest 含 proto2 required 字段，缺失时
// goproto.Marshal 必然失败，panic 会在后台 goroutine 拖垮整个进程。
func TestMarshalActionPayloadConvertsMarshalFailureToError(t *testing.T) {
	if _, err := marshalActionPayload(&pbpan.CompleteFileUploadRequest{}); err == nil {
		t.Fatal("缺 required 字段的动作载荷应返回错误")
	}
	payload, err := marshalActionPayload(&pbpan.CompleteFileUploadRequest{
		UploadId: goproto.String("upload_1"), FileType: pbpan.CompleteFileUploadRequest_FILE.Enum(),
	})
	if err != nil || len(payload) == 0 {
		t.Fatalf("合法动作载荷应成功编码: %v", err)
	}
}

// rawPacketGateway 返回以原始 Packet 字节应答的假网关，用于无法经
// actionReply 表达的 status 与坏载荷场景。
func rawPacketGateway(t *testing.T, packet proto.Packet) *Client {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, "read failed", http.StatusBadRequest)
			return
		}
		if parsed, err := proto.ParsePacket(body); err != nil || parsed.Command == 0 {
			http.Error(w, "bad request packet", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/x-protobuf")
		_, _ = w.Write(proto.MarshalPacket(packet))
	}))
	t.Cleanup(server.Close)
	client, err := New(Options{Session: testSession(), Tickets: fakeTickets{}, GatewayURL: server.URL + "/im/gateway/"})
	if err != nil {
		t.Fatal(err)
	}
	return client
}

// TestGatewayProtoAcceptsNonEchoedCommandResponse 真机证据（2026-12-19）：
// 官方网关的 HTTP 网关响应不回显请求命令（cmd 1000 请求的响应 command=1、
// status=0 且载荷有效，125,608 字节）。gatewayProto 只能以 status 判定成败；
// 参照 refer/LarkAgentX/larkx/client.py 对响应不做命令回显校验。
func TestGatewayProtoAcceptsNonEchoedCommandResponse(t *testing.T) {
	client := actionGateway(t,
		[]actionExchange{{command: 1000, validate: func(*testing.T, []byte) {}}},
		[]actionReply{{command: 1, message: &pbfeed.PullFeedCardsResponse{
			Cards: []*pbentities.FeedCard{{Id: goproto.String("oc_a"), Type: pbentities.FeedCard_CHAT.Enum()}},
			Chats: map[string]*pbentities.Chat{"oc_a": {Id: goproto.String("oc_a"), Name: goproto.String("甲会话"), LastMessagePosition: goproto.Int32(3)}},
		}}})
	page, err := client.PullFeedCards(context.Background(), 0, 50)
	if err != nil {
		t.Fatalf("非回显命令的成功响应不应被拒绝: %v", err)
	}
	if len(page.Cards) != 1 || page.Cards[0].ID != "oc_a" || len(page.Chats) != 1 || page.Chats[0].Name != "甲会话" {
		t.Fatalf("feed 页解析错误: %+v", page)
	}
}

// TestCatchupAcceptsNonEchoedCommandReplies 沿补收全链路（cmd 1000/64/43）
// 复刻真机行为：所有响应均以 command=1 返回，CatchUp 必须成功。
func TestCatchupAcceptsNonEchoedCommandReplies(t *testing.T) {
	client := actionGateway(t, []actionExchange{
		{command: 1000, validate: func(*testing.T, []byte) {}},
		{command: 64, validate: func(*testing.T, []byte) {}},
		{command: 43, validate: func(*testing.T, []byte) {}},
	}, []actionReply{
		{command: 1, message: &pbfeed.PullFeedCardsResponse{Cards: []*pbentities.FeedCard{
			{Id: goproto.String("oc_a"), Type: pbentities.FeedCard_CHAT.Enum()},
		}}},
		{command: 1, message: &pbchats.PullChatsByIdsResponse{Chats: map[string]*pbentities.Chat{
			"oc_a": {Id: goproto.String("oc_a"), LastMessagePosition: goproto.Int32(6)},
		}}},
		{command: 1, message: &pbmessages.PullMessagesByPositionsResponse{Messages: map[int32]*pbentities.Message{
			6: batchCopyMessageFixture(t, "om_a6", "六", 6),
		}}},
	})
	opts := DefaultCatchupOptions()
	result, err := client.CatchUp(context.Background(), CatchUpInput{LocalMaxPositions: map[string]int32{"oc_a": 5}}, opts)
	if err != nil {
		t.Fatalf("全链路非回显命令响应不应导致补收失败: %v", err)
	}
	if len(result.MissingMessages) != 1 || result.MissingMessages[0].Message.ID != "om_a6" {
		t.Fatalf("补收结果错误: %+v", result)
	}
}

// TestGatewayProtoRejectsNonZeroStatus 锚定 status 判据：真机证实 status=0
// 即成功；非零 status 必须失败，且错误带 expect_cmd/got_cmd/status/payload_len
// 观测值（仅数字，无内容，供真机排障）。
func TestGatewayProtoRejectsNonZeroStatus(t *testing.T) {
	client := rawPacketGateway(t, proto.Packet{Command: 1, Status: 2, Payload: mustActionMarshal(t, &pbfeed.PullFeedCardsResponse{})})
	_, err := client.PullFeedCards(context.Background(), 0, 50)
	if err == nil {
		t.Fatal("非零 status 响应不应成功")
	}
	for _, want := range []string{"expect_cmd=1000", "got_cmd=1", "status=2", "payload_len="} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("错误缺观测值 %q: %v", want, err)
		}
	}
}

// TestGatewayProtoRejectsUnparseablePayload 锚定载荷判据：status=0 但载荷
// 不是合法 protobuf（截断的 length-delimited 字段）时必须失败。
func TestGatewayProtoRejectsUnparseablePayload(t *testing.T) {
	client := rawPacketGateway(t, proto.Packet{Command: 1, Status: 0, Payload: []byte{0x0A, 0x7F}})
	if _, err := client.PullFeedCards(context.Background(), 0, 50); err == nil {
		t.Fatal("不可解析载荷不应成功")
	}
}

// TestSendTextUsesUnifiedSendPathAndAcceptsGatewayReply 缺陷复现（2026-12-30
// 用户真机反馈：普通文本回车发送后草稿未清空，发出气泡为空）：
//  1. 旧 SendText 用裸字节作为 RichTextElement TextProperty（应为
//     TextProperty{content=text} protobuf），服务端落库/回显为空；
//  2. 旧 SendText 强制 Packet.cmd==5，而真实网关响应可不回显请求命令
//     （iter-023 实证，SendTextWithOptions 已按 status 校验）。
//
// 断言统一发送路径：请求富文本属性可解码出原文，响应 command=1、status=0
// 也成功确认并返回 message_id。
func TestSendTextUsesUnifiedSendPathAndAcceptsGatewayReply(t *testing.T) {
	client := actionGateway(t, []actionExchange{{
		command: proto.CommandPutMessage,
		validate: func(t *testing.T, payload []byte) {
			request := actionPutRequest(t, payload)
			if request.GetType() != pbentities.Message_TEXT {
				t.Errorf("消息类型 = %v，期望 TEXT", request.GetType())
			}
			rich := request.GetContent().GetRichText()
			if rich.GetInnerText() != "hi" || len(rich.GetElementIds()) != 1 {
				t.Fatalf("富文本 inner_text/element_ids = %q/%v", rich.GetInnerText(), rich.GetElementIds())
			}
			element := rich.GetElements().GetDictionary()[rich.GetElementIds()[0]]
			if element.GetTag() != pbentities.RichTextElement_TEXT {
				t.Fatalf("元素 tag = %v，期望 TEXT", element.GetTag())
			}
			var property pbentities.RichTextElement_TextProperty
			if err := goproto.Unmarshal(element.GetProperty(), &property); err != nil {
				t.Fatalf("TextProperty 不是合法 protobuf（旧实现裸字节）: %v", err)
			}
			if property.GetContent() != "hi" {
				t.Fatalf("TextProperty.content = %q，期望 hi", property.GetContent())
			}
			// name「hi」按旧裸字节解会解析失败/空内容（'h'=0x68 非法 tag），
			// 且服务端回显气泡为空。
		},
	}}, []actionReply{{
		// 网关可不回显请求命令（iter-023 真机实证）：响应 command=1、status=0。
		command: 1,
		message: &pbmessages.PutMessageResponse{Message: &pbentities.Message{Id: goproto.String("om_confirmed")}},
	}})
	id, err := client.SendText(context.Background(), "oc_chat", "hi")
	if err != nil || id != "om_confirmed" {
		t.Fatalf("SendText = %q, %v；期望 om_confirmed, nil", id, err)
	}
}
