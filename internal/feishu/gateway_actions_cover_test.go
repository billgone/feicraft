package feishu

// gateway_actions 覆盖率补齐新增测试：守卫输入校验、错误透传、上传链路
// 分阶段失败与 markdown 富文本构造的块级/行内语法。全部为确定性本地假网关，
// 只断言行为与边界。

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/qiangyt/FeiCraft/internal/model"
	pbchats "github.com/qiangyt/FeiCraft/internal/pb/chats"
	pbentities "github.com/qiangyt/FeiCraft/internal/pb/entities/entities"
	pbmessages "github.com/qiangyt/FeiCraft/internal/pb/messages"
	pbpan "github.com/qiangyt/FeiCraft/internal/pb/pan/pan"
	goproto "google.golang.org/protobuf/proto"
)

// 各动作的输入守卫：空/负/缺失参数必须显式报错，不发任何网关请求。
func TestGatewayActionInputGuards(t *testing.T) {
	client := actionGateway(t, nil, nil)
	ctx := context.Background()
	if _, err := client.SendTextWithOptions(ctx, "  ", "hi", SendTextOptions{}); err == nil {
		t.Fatal("空会话应拒绝")
	}
	if _, err := client.SendTextWithOptions(ctx, "oc_chat", "", SendTextOptions{}); err == nil {
		t.Fatal("空正文应拒绝")
	}
	if _, err := client.SendTextWithOptions(ctx, "oc_chat", "hi", SendTextOptions{ParentID: "om_p"}); err == nil {
		t.Fatal("缺 root 的 parent 应拒绝")
	}
	if _, err := client.SendTextWithOptions(ctx, "oc_chat", "hi", SendTextOptions{Quote: true}); err == nil {
		t.Fatal("缺 root 的引用回复应拒绝")
	}
	if _, err := client.SendTextWithOptions(ctx, "oc_chat", "hi", SendTextOptions{Markdown: true, AtUserIDs: []int64{0}}); err == nil {
		t.Fatal("非正 @用户 应拒绝")
	}
	if err := client.RecallMessage(ctx, "  "); err == nil {
		t.Fatal("空消息 ID 应拒绝")
	}
	if _, err := client.ForwardMessage(ctx, "  ", []string{"oc_1"}, false, ""); err == nil {
		t.Fatal("空消息 ID 转发应拒绝")
	}
	if _, err := client.ForwardMessage(ctx, "om_x", []string{" ", ""}, false, ""); err == nil {
		t.Fatal("全无效目标应拒绝")
	}
	if _, err := client.MarkRead(ctx, "", 1, nil); err == nil {
		t.Fatal("空会话已读应拒绝")
	}
	if _, err := client.MarkRead(ctx, "oc_chat", -1, nil); err == nil {
		t.Fatal("负已读位置应拒绝")
	}
	if _, err := client.PullHistory(ctx, "", []int32{1}, false); err == nil {
		t.Fatal("空会话历史应拒绝")
	}
	if _, err := client.PullHistory(ctx, "oc_chat", []int32{0, -1}, false); err == nil {
		t.Fatal("非正历史位置应拒绝")
	}
	if _, err := client.CreateP2PChat(ctx, "  "); err == nil {
		t.Fatal("空用户 ID 建单聊应拒绝")
	}
	if _, err := client.CreateGroupChat(ctx, "  ", []string{"ou_1"}); err == nil {
		t.Fatal("空群名应拒绝")
	}
	if _, err := client.CreateGroupChat(ctx, "群", []string{" ", ""}); err == nil {
		t.Fatal("无有效成员应拒绝")
	}
	if _, err := client.UploadImage(ctx, nil, "a.png"); err == nil {
		t.Fatal("空图片应拒绝")
	}
	if _, err := client.UploadImage(ctx, []byte("d"), "  "); err == nil {
		t.Fatal("空图片名应拒绝")
	}
	if _, err := client.UploadFile(ctx, UploadFileRequest{FileName: " ", Data: nil}); err == nil {
		t.Fatal("空文件名/内容应拒绝")
	}
	if _, err := client.UploadFile(ctx, UploadFileRequest{FileName: "a.bin", Data: bytes.Repeat([]byte("x"), maxActionUploadBytes+1)}); err == nil {
		t.Fatal("超上限文件应拒绝")
	}
}

// 网关失败必须原样透传给各动作调用方，不得吞错。
func TestGatewayActionsPropagateGatewayError(t *testing.T) {
	client := errorGateway(t)
	ctx := context.Background()
	if _, err := client.SendTextWithOptions(ctx, "oc_chat", "hi", SendTextOptions{RootID: "om_r"}); err == nil {
		t.Fatal("SendTextWithOptions 应透传网关错误")
	}
	if _, err := client.ForwardMessage(ctx, "om_x", []string{"oc_1"}, true, ""); err == nil {
		t.Fatal("合并转发应透传网关错误")
	}
	if _, err := client.ForwardMessage(ctx, "om_x", []string{"oc_1"}, false, ""); err == nil {
		t.Fatal("逐条转发应透传网关错误")
	}
	if _, err := client.MarkRead(ctx, "oc_chat", 3, []string{"om_1"}); err == nil {
		t.Fatal("MarkRead 应透传网关错误")
	}
	if err := client.MarkReadPosition(ctx, "oc_chat", 3, nil); err == nil {
		t.Fatal("MarkReadPosition 应透传网关错误")
	}
	if _, err := client.PullHistoryMessages(ctx, "oc_chat", []int32{1}); err == nil {
		t.Fatal("PullHistoryMessages 应透传网关错误")
	}
	if _, err := client.PullHistory(ctx, "oc_chat", []int32{1}, false); err == nil {
		t.Fatal("PullHistory 应透传网关错误")
	}
	if _, err := client.CreateP2PChat(ctx, "ou_1"); err == nil {
		t.Fatal("建单聊应透传网关错误")
	}
	if _, err := client.CreateGroupChat(ctx, "群", []string{"ou_1"}); err == nil {
		t.Fatal("建群聊应透传网关错误")
	}
	if _, err := client.GetChatsByIds(ctx, []string{"oc_1"}); err == nil {
		t.Fatal("GetChatsByIds 应透传网关错误")
	}
	if _, err := client.UploadImage(ctx, []byte("d"), "a.png"); err == nil {
		t.Fatal("UploadImage 应透传上传错误")
	}
	if _, err := client.UploadFile(ctx, UploadFileRequest{FileName: "a.bin", Data: []byte("d")}); err == nil {
		t.Fatal("UploadFile 应透传上传错误")
	}
}

// PullHistory 空位置集合不发请求并返回空页。
func TestPullHistoryEmptyPositionsReturnsEmptyPage(t *testing.T) {
	client := actionGateway(t, nil, nil)
	page, err := client.PullHistory(context.Background(), "oc_chat", nil, false)
	if err != nil || len(page.Messages) != 0 || page.HasMore || page.NextPosition != 0 {
		t.Fatalf("空位置应返回空页: %+v, %v", page, err)
	}
}

// 响应映射阶段：nil 消息条目跳过；同 position 的跨批消息按 ID 排序兜底。
func TestPullHistorySkipsNilEntriesAndTieBreaksByID(t *testing.T) {
	positions := make([]int32, 0, 60)
	for i := int32(1); i <= 60; i++ {
		positions = append(positions, i)
	}
	var exchanges []actionExchange
	var replies []actionReply
	exchanges = append(exchanges, actionExchange{command: 43, validate: func(t *testing.T, payload []byte) {
		var request pbmessages.PullMessagesByPositionsRequest
		if err := goproto.Unmarshal(payload, &request); err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(fmt.Sprint(request.GetPositions()), "[1 2") {
			t.Errorf("第一批位置 = %v", request.GetPositions())
		}
	}})
	replies = append(replies, actionReply{command: 43, message: &pbmessages.PullMessagesByPositionsResponse{
		Messages: map[int32]*pbentities.Message{
			1: {Id: goproto.String("om_b")}, // 与第二批同 position，应按 ID 排序兜底。
			60: {},                          // 空消息实体（wire 无法表达 nil）应保留 position 占位。
		},
		HasMore: goproto.Bool(true),
	}})
	exchanges = append(exchanges, actionExchange{command: 43, validate: func(t *testing.T, payload []byte) {
		var request pbmessages.PullMessagesByPositionsRequest
		if err := goproto.Unmarshal(payload, &request); err != nil {
			t.Fatal(err)
		}
		if !int32SliceEqual(request.GetPositions(), []int32{51, 52, 53, 54, 55, 56, 57, 58, 59, 60}) {
			t.Errorf("第二批位置 = %v", request.GetPositions())
		}
	}})
	replies = append(replies, actionReply{command: 43, message: &pbmessages.PullMessagesByPositionsResponse{
		Messages:     map[int32]*pbentities.Message{1: {Id: goproto.String("om_a")}},
		HasMore:      goproto.Bool(true),
		NextPosition: goproto.Int32(61),
	}})
	client := actionGateway(t, exchanges, replies)
	page, err := client.PullHistory(context.Background(), "oc_chat", positions, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Messages) != 3 || page.Messages[0].GetId() != "om_a" || page.Messages[1].GetId() != "om_b" {
		t.Fatalf("同 position 应按消息 ID 排序，空消息保留占位: %+v", page.Messages)
	}
	if page.Messages[2].GetId() != "" || page.Messages[2].GetPosition() != 60 {
		t.Fatalf("空消息实体应保留 position 占位: %+v", page.Messages[2])
	}
	if !page.HasMore || page.NextPosition != 61 {
		t.Fatalf("分页元数据应保留最后一页: %+v", page)
	}
}

func int32SliceEqual(got, want []int32) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if got[i] != want[i] {
			return false
		}
	}
	return true
}

// 上传链路各阶段的失败都必须显式报错：非法基址、传输中断、HTTP 500、
// 响应体读取失败、非法 upload id、分块失败、完成失败与非成功完成码。
func TestUploadStageFailures(t *testing.T) {
	ctx := context.Background()

	badBase := actionGateway(t, nil, nil)
	badBase.gatewayURL = ":://bad"
	if _, err := badBase.UploadImage(ctx, []byte("d"), "a.png"); err == nil || !strings.Contains(err.Error(), "invalid upload base URL") {
		t.Fatalf("非法上传基址应报错: %v", err)
	}

	doFail := actionGateway(t, nil, nil)
	doFail.http = roundTripFunc(func(*http.Request) (*http.Response, error) { return nil, errors.New("连接重置") })
	if _, err := doFail.UploadImage(ctx, []byte("d"), "a.png"); err == nil || !strings.Contains(err.Error(), "upload request failed") {
		t.Fatalf("传输中断应报错: %v", err)
	}
	if _, err := doFail.UploadFile(ctx, UploadFileRequest{FileName: "a.bin", Data: []byte("d")}); err == nil {
		t.Fatal("UploadFile 创建阶段传输中断应报错")
	}

	newUploadClient := func(t *testing.T, handler http.HandlerFunc) *Client {
		t.Helper()
		client := actionGateway(t, nil, nil)
		server := httptest.NewServer(handler)
		t.Cleanup(server.Close)
		client.gatewayURL = server.URL + "/im/gateway/"
		return client
	}

	if _, err := newUploadClient(t, func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "server down", http.StatusInternalServerError)
	}).UploadImage(ctx, []byte("d"), "a.png"); err == nil || !strings.Contains(err.Error(), "HTTP 500") {
		t.Fatalf("上传非 2xx 应报错: %v", err)
	}

	// Content-Length 撒谎：声明 100 字节只发 5 字节，读取必须失败。
	if _, err := newUploadClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "100")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("short"))
	}).UploadImage(ctx, []byte("d"), "a.png"); err == nil || !strings.Contains(err.Error(), "read Feishu upload response failed") {
		t.Fatalf("响应体读取失败应报错: %v", err)
	}

	// UploadFile：create 返回坏载荷。
	if _, err := newUploadClient(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.ReadAll(r.Body)
		_, _ = w.Write([]byte("not-protobuf"))
	}).UploadFile(ctx, UploadFileRequest{FileName: "a.bin", Data: []byte("d")}); err == nil || !strings.Contains(err.Error(), "upload ID") {
		t.Fatalf("非法 upload id 应报错: %v", err)
	}

	// UploadFile：分块上传 HTTP 500。
	if _, err := newUploadClient(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.ReadAll(r.Body)
		if r.URL.Path == "/upload/create" {
			_, _ = w.Write(mustActionMarshal(t, &pbpan.CreateFileUploadResponse{UploadId: goproto.String("upload_key")}))
			return
		}
		http.Error(w, "part failed", http.StatusInternalServerError)
	}).UploadFile(ctx, UploadFileRequest{FileName: "a.bin", Data: []byte("chunk")}); err == nil {
		t.Fatal("分块失败应报错")
	}

	// UploadFile：完成上传 HTTP 500。
	if _, err := newUploadClient(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.ReadAll(r.Body)
		switch r.URL.Path {
		case "/upload/create":
			_, _ = w.Write(mustActionMarshal(t, &pbpan.CreateFileUploadResponse{UploadId: goproto.String("upload_key")}))
		case "/upload/part":
			_, _ = w.Write(mustActionMarshal(t, &pbpan.UploadFilePartResponse{PartId: goproto.Uint32(1), Crc32: goproto.Uint32(crc32ForActionTest([]byte("chunk")))}))
		default:
			http.Error(w, "complete failed", http.StatusInternalServerError)
		}
	}).UploadFile(ctx, UploadFileRequest{FileName: "a.bin", Data: []byte("chunk")}); err == nil {
		t.Fatal("完成上传失败应报错")
	}

	// UploadFile：完成码非 SUCCESS。
	if _, err := newUploadClient(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.ReadAll(r.Body)
		switch r.URL.Path {
		case "/upload/create":
			_, _ = w.Write(mustActionMarshal(t, &pbpan.CreateFileUploadResponse{UploadId: goproto.String("upload_key")}))
		case "/upload/part":
			_, _ = w.Write(mustActionMarshal(t, &pbpan.UploadFilePartResponse{PartId: goproto.Uint32(1), Crc32: goproto.Uint32(crc32ForActionTest([]byte("chunk")))}))
		default:
			_, _ = w.Write(mustActionMarshal(t, &pbpan.CompleteFileUploadResponse{Code: pbpan.CompleteFileUploadResponse_FAIL.Enum()}))
		}
	}).UploadFile(ctx, UploadFileRequest{FileName: "a.bin", Data: []byte("chunk")}); err == nil || !strings.Contains(err.Error(), "completion failed") {
		t.Fatalf("完成码非 SUCCESS 应报错: %v", err)
	}
}

// 上传请求必须按 cookie 作用域过滤：无关域 cookie 不随上传请求发送。
func TestUploadPostFiltersScopedCookies(t *testing.T) {
	client := actionGateway(t, nil, nil)
	var sawCookie bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, err := r.Cookie("unrelated")
		sawCookie = err == nil
		_, _ = w.Write(mustActionMarshal(t, &pbpan.PutFileResponse{Key: goproto.String("img_key")}))
	}))
	defer server.Close()
	client.gatewayURL = server.URL + "/im/gateway/"
	// 作用域不含 127.0.0.1 的 cookie 必须被过滤掉。
	client.session.Cookies = []model.StoredCookie{{Name: "unrelated", Value: "x", Domain: "example.com", Path: "/"}}
	if _, err := client.UploadImage(context.Background(), []byte("d"), "a.png"); err != nil {
		t.Fatal(err)
	}
	if sawCookie {
		t.Fatal("无关域 cookie 不应随上传请求发送")
	}
}

// markdown 富文本构造：标题层级、列表、引用、围栏代码、行内粗体/斜体/
// 代码/链接与未闭合标记都必须进入元素树，正文不丢失；空链接文本不产元素。
func TestMarkdownRichTextBlockAndInlineSyntax(t *testing.T) {
	text := "# 一级\n## 二级\n### 三级\n段落 **粗** *斜* `行内`\n- 项一\n* 项二\n> 引用\n```go\ncode line\n```\ntail [](https://skip.example) [文本](https://link.example) un**closed *斜体未闭 [没有链接"
	rich, err := markdownRichText(text, nil)
	if err != nil {
		t.Fatal(err)
	}
	if rich.GetInnerText() != text {
		t.Fatalf("InnerText 必须保留原文: %q", rich.GetInnerText())
	}
	tags := map[pbentities.RichTextElement_Tag]int{}
	var codeBlockText, linkHref string
	for _, element := range rich.GetElements().GetDictionary() {
		tags[element.GetTag()]++
		if element.GetTag() == pbentities.RichTextElement_CODE_BLOCK {
			codeBlockText = string(element.GetProperty())
		}
		if element.GetTag() == pbentities.RichTextElement_A && strings.Contains(string(element.GetProperty()), "link.example") {
			linkHref = "found"
		}
	}
	for _, tag := range []pbentities.RichTextElement_Tag{
		pbentities.RichTextElement_H1, pbentities.RichTextElement_H2, pbentities.RichTextElement_H3,
		pbentities.RichTextElement_P, pbentities.RichTextElement_UL, pbentities.RichTextElement_LI,
		pbentities.RichTextElement_QUOTE, pbentities.RichTextElement_CODE_BLOCK, pbentities.RichTextElement_CODE,
		pbentities.RichTextElement_B, pbentities.RichTextElement_I, pbentities.RichTextElement_A,
	} {
		if tags[tag] == 0 {
			t.Errorf("markdown 元素树缺少标签 %v", tag)
		}
	}
	if tags[pbentities.RichTextElement_LI] != 2 {
		t.Errorf("列表应有两个条目: %d", tags[pbentities.RichTextElement_LI])
	}
	if !strings.Contains(codeBlockText, "code line") {
		t.Errorf("围栏代码内容丢失: %q", codeBlockText)
	}
	if linkHref == "" {
		t.Error("链接锚点属性丢失")
	}
	// 未闭合标记按文本保留：正文中未闭合片段不得静默消失。
	encoded, err := goproto.Marshal(rich)
	if err != nil {
		t.Fatal(err)
	}
	for _, fragment := range []string{"un**closed", "*斜体未闭", "[没有链接", "项一", "引用"} {
		if !bytes.Contains(encoded, []byte(fragment)) {
			t.Errorf("未闭合/正文片段丢失: %q", fragment)
		}
	}
}

// 行内扫描器的边界：各类闭合配对正确分类；未闭合配对、空配对按普通文本
// 保留，不产生空 token 或死循环。
func TestInlineMarkdownTokenEdges(t *testing.T) {
	cases := []struct {
		input string
		kind  string
		text  string
		link  string
	}{
		{"*i*", "italic", "i", ""},
		{"_i_", "italic", "i", ""},
		{"`c`", "code", "c", ""},
		{"**b**", "bold", "b", ""},
		{"__b__", "bold", "b", ""},
		{"[t](u)", "link", "t", "u"},
	}
	for _, tc := range cases {
		tokens := inlineMarkdownTokens(tc.input)
		matched := false
		for _, token := range tokens {
			if token.text == tc.text && token.link == tc.link &&
				((tc.kind == "italic" && token.italic) || (tc.kind == "code" && token.code) ||
					(tc.kind == "bold" && token.bold) || (tc.kind == "link" && token.link != "")) {
				matched = true
			}
			if token.text == "" && token.link == "" {
				t.Fatalf("%q 产生空 token: %+v", tc.input, tokens)
			}
		}
		if !matched {
			t.Errorf("%q 缺少 %s token(text=%q link=%q): %+v", tc.input, tc.kind, tc.text, tc.link, tokens)
		}
	}
	// 未闭合配对按普通文本保留：不 panic、不误分类、不丢字。
	for _, input := range []string{"****", "*open", "_open", "`open", "**", "[no](url", "[x"} {
		tokens := inlineMarkdownTokens(input)
		joined := ""
		for _, token := range tokens {
			joined += token.text
			if token.link != "" {
				t.Errorf("%q 不应识别出链接", input)
			}
		}
		if joined != input {
			t.Errorf("未闭合标记丢失字节: %q -> %q", input, joined)
		}
	}
	// 空链接文本 token 必须被构造器跳过（ASCII 以免字节级回退拆分多字节字符）。
	builder := &richTextBuilder{elements: map[string]*pbentities.RichTextElement{}}
	parent := builder.add(pbentities.RichTextElement_P, "", nil)
	builder.addInlineChildren(parent, "[](https://skip.example)abc")
	if len(builder.elements) != 4 { // parent + 3 个纯文本
		t.Fatalf("空链接文本应被跳过: %+v", builder.elements)
	}
}

// 网关响应无 chat 实体时必须显式报"未确认"，不得伪造成功。
// 线上可表达的最接近形状是 chat 实体在但 id 缺席（nil 实体会被 required
// 解码校验拦截，此处钉 id 缺席分支）。
func TestCreateChatRejectsUnconfirmedResponse(t *testing.T) {
	client := actionGateway(t,
		[]actionExchange{{command: 13, validate: func(*testing.T, []byte) {}}},
		[]actionReply{{command: 13, message: &pbchats.PutChatResponse{Chat: &pbentities.Chat{}}}})
	if _, err := client.CreateP2PChat(context.Background(), "ou_1"); err == nil || !strings.Contains(err.Error(), "did not confirm") {
		t.Fatalf("空 ID chat 响应应报未确认: %v", err)
	}
}

// 网关返回无法解析的载荷时必须报解码失败。
func TestGatewayProtoRejectsGarbageBody(t *testing.T) {
	client := nilActionGateway(t)
	if err := client.RecallMessage(context.Background(), "om_x"); err == nil || !strings.Contains(err.Error(), "decode Feishu action response failed") {
		t.Fatalf("垃圾响应体应报解码失败: %v", err)
	}
}

// nilActionGateway 返回总是回 200 + 非法 protobuf 字节的客户端。
func nilActionGateway(t *testing.T) *Client {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/x-protobuf")
		_, _ = w.Write([]byte{0xff, 0x00, 0x01})
	}))
	t.Cleanup(server.Close)
	client, err := New(Options{Session: testSession(), Tickets: fakeTickets{}, GatewayURL: server.URL + "/im/gateway/"})
	if err != nil {
		t.Fatal(err)
	}
	return client
}

// 发送成功但响应缺 message 实体时必须报"未确认"。
// PutMessageResponse.message 为 required，nil 实体会被解码拦截；空 ID 是
// 线上可表达的对应形状（负 ID 分支已由转发测试钉住）。
func TestSendTextRejectsUnconfirmedMessage(t *testing.T) {
	client := actionGateway(t,
		[]actionExchange{{command: 5, validate: func(*testing.T, []byte) {}}},
		[]actionReply{{command: 5, message: &pbmessages.PutMessageResponse{Message: &pbentities.Message{}}}})
	if _, err := client.SendTextWithOptions(context.Background(), "oc_chat", "hi", SendTextOptions{}); err == nil || !strings.Contains(err.Error(), "did not confirm") {
		t.Fatalf("空 ID message 响应应报未确认: %v", err)
	}
}

// 上传响应超过帧上限必须拒绝，防止超大响应撑爆内存。
func TestUploadPostRejectsOversizeResponse(t *testing.T) {
	client := actionGateway(t, nil, nil)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.ReadAll(r.Body)
		_, _ = w.Write(bytes.Repeat([]byte{0x00}, maxFrameBytes+1))
	}))
	defer server.Close()
	client.gatewayURL = server.URL + "/im/gateway/"
	if _, err := client.UploadImage(context.Background(), []byte("d"), "a.png"); err == nil || !strings.Contains(err.Error(), "too large") {
		t.Fatalf("超大上传响应应报错: %v", err)
	}
}

// 上传请求必须携带作用域匹配的 cookie，并过滤无关域 cookie。
func TestUploadPostSendsScopedCookieAndFiltersOthers(t *testing.T) {
	client := actionGateway(t, nil, nil)
	var scoped, unrelated bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, errScoped := r.Cookie("scoped")
		_, errUnrelated := r.Cookie("unrelated")
		scoped, unrelated = errScoped == nil, errUnrelated == nil
		_, _ = w.Write(mustActionMarshal(t, &pbpan.PutFileResponse{Key: goproto.String("img_key")}))
	}))
	defer server.Close()
	client.gatewayURL = server.URL + "/im/gateway/"
	client.session.Cookies = []model.StoredCookie{
		{Name: "scoped", Value: "yes", Domain: "127.0.0.1", Path: "/"},
		{Name: "unrelated", Value: "x", Domain: "example.com", Path: "/"},
	}
	if _, err := client.UploadImage(context.Background(), []byte("d"), "a.png"); err != nil {
		t.Fatal(err)
	}
	if !scoped || unrelated {
		t.Fatalf("cookie 作用域过滤不正确: scoped=%v unrelated=%v", scoped, unrelated)
	}
}

// 上传 key 边界：空、超长、非法字符拒绝；合法字符集通过。
func TestValidUploadKeyBoundaries(t *testing.T) {
	for input, want := range map[string]bool{
		"":                          false,
		strings.Repeat("a", 201):    false,
		strings.Repeat("a", 200):    true,
		"img_key-1.2":               true,
		"bad key":                   false,
		"../escape":                 false,
		"unicode键":                  false,
	} {
		if got := validUploadKey(input); got != want {
			t.Errorf("validUploadKey(%q)=%v, 期望 %v", input, got, want)
		}
	}
}
