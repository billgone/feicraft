package proto

import (
	"testing"

	coremodel "github.com/billgone/feicraft/internal/model"
	pbentities "github.com/billgone/feicraft/internal/pb/entities/entities"
	goproto "google.golang.org/protobuf/proto"
)

// atRichTextFixture 构造含 AT 元素的富文本（TEXT("你好 ") + AT("@张三") +
// TEXT(" 早上好")），供 @提及分段解码测试复用。
func atRichTextFixture(t *testing.T) *pbentities.RichText {
	t.Helper()
	return &pbentities.RichText{
		ElementIds: []string{"e1", "e2", "e3"},
		// inner_text 是 schema 必填字段：置空串保持序列化合法，同时让解码
		// 走元素树提取（GetInnerText()=="" 回退元素树，与既有测试口径一致）。
		InnerText: goproto.String(""),
		Elements: &pbentities.RichTextElements{
			Dictionary: map[string]*pbentities.RichTextElement{
				"e1": {Tag: pbentities.RichTextElement_TEXT.Enum(),
					Property: mustMarshal(t, &pbentities.RichTextElement_TextProperty{Content: goproto.String("你好 ")})},
				"e2": {Tag: pbentities.RichTextElement_AT.Enum(),
					Property: mustMarshal(t, &pbentities.RichTextElement_AtProperty{
						UserId: goproto.String("ou_zhang"), Content: goproto.String("@张三")})},
				"e3": {Tag: pbentities.RichTextElement_TEXT.Enum(),
					Property: mustMarshal(t, &pbentities.RichTextElement_TextProperty{Content: goproto.String(" 早上好")})},
			},
		},
	}
}

// 迭代 014 M1：富文本解码必须产出"普通文本段 + AT 段"的段列表，AT 段携带
// AtProperty.UserId 与显示文本（属性 Content），段序与元素树一致。
func TestDecodeRichTextSegmentsProducesMentionSegments(t *testing.T) {
	segments := decodeRichTextSegments(atRichTextFixture(t))
	if len(segments) != 3 {
		t.Fatalf("段数量 = %d, want 3: %+v", len(segments), segments)
	}
	if segments[0].Text != "你好 " || segments[0].Mention != nil {
		t.Fatalf("第 1 段应为普通文本段: %+v", segments[0])
	}
	mention := segments[1].Mention
	if mention == nil {
		t.Fatalf("第 2 段应为 AT 段: %+v", segments[1])
	}
	if mention.UserID != "ou_zhang" {
		t.Fatalf("AT 段 UserId = %q, want %q", mention.UserID, "ou_zhang")
	}
	if mention.Text != "@张三" {
		t.Fatalf("AT 段显示文本 = %q, want %q", mention.Text, "@张三")
	}
	if segments[2].Text != " 早上好" || segments[2].Mention != nil {
		t.Fatalf("第 3 段应为普通文本段: %+v", segments[2])
	}
}

// 无 AT 元素的消息 Mentions 必须为空。
func TestMessageWithoutAtHasNoMentions(t *testing.T) {
	m := textEntityFixture(t, "om_plain", "oc_group", "ou_peer", "普通文本", pbentities.Message_GROUP)
	message, ok, err := MessageFromMessage("om_plain", m, false)
	if err != nil || !ok {
		t.Fatalf("MessageFromMessage ok=%v err=%v", ok, err)
	}
	if len(message.Mentions) != 0 {
		t.Fatalf("无 AT 消息不应产出 Mentions: %+v", message.Mentions)
	}
}

// 含 AT 元素的文本消息经 MessageFromMessage 必须携带 Mentions（push 与历史
// 两条路径共用本解码入口），段序与富文本元素树一致。
func TestMessageFromMessageCarriesMentions(t *testing.T) {
	content, err := goproto.Marshal(&pbentities.TextContent{RichText: atRichTextFixture(t)})
	if err != nil {
		t.Fatal(err)
	}
	m := textEntityFixture(t, "om_at", "oc_group", "ou_li", "", pbentities.Message_GROUP)
	m.Content = content
	message, ok, err := MessageFromMessage("om_at", m, false)
	if err != nil || !ok {
		t.Fatalf("MessageFromMessage ok=%v err=%v", ok, err)
	}
	if message.Text != "你好 @张三 早上好" {
		t.Fatalf("拼接文本 = %q, want %q", message.Text, "你好 @张三 早上好")
	}
	if len(message.Mentions) != 1 {
		t.Fatalf("Mentions 数量 = %d, want 1: %+v", len(message.Mentions), message.Mentions)
	}
	if message.Mentions[0] != (coremodel.Mention{UserID: "ou_zhang", Text: "@张三"}) {
		t.Fatalf("Mentions[0] = %+v, want {UserID:ou_zhang Text:@张三}", message.Mentions[0])
	}
}

// richTextDivergenceSink 收集分歧上报便于断言（richTextDivergence 钩子的测试侧）。
var richTextDivergenceSink []string

// resetRichTextDivergence 清空钩子与快照；测试用。
func resetRichTextDivergence(t *testing.T) func() {
	t.Helper()
	prev := RichTextDivergence
	RichTextDivergence = func(inner, tree string) {
		richTextDivergenceSink = append(richTextDivergenceSink, inner+"\x00"+tree)
	}
	sink := richTextDivergenceSink
	richTextDivergenceSink = nil
	return func() { RichTextDivergence = prev; richTextDivergenceSink = sink }
}

// 迭代 014 M5：真实报文的 inner_text 与元素树同时存在（proto2 双 required，
// 参考实现 builders.py 发送侧两者都填、decoders.py 接收侧只走元素树）。
// innerText 非空时元素树仍必须权威展开，否则真实消息的 @提及全部丢失
// （真机复验实证：所有收到的消息 mentions 均为空）。
func TestInnerTextPresentStillWalksTree(t *testing.T) {
	rich := atRichTextFixture(t)
	rich.InnerText = goproto.String("你好 @张三 早上好") // 与树拼接一致的真实形态
	segments := decodeRichTextSegments(rich)
	if len(segments) != 3 {
		t.Fatalf("innerText 存在时段数量 = %d, want 3: %+v", len(segments), segments)
	}
	if segments[1].Mention == nil || segments[1].Mention.UserID != "ou_zhang" {
		t.Fatalf("第 2 段应为 AT 段: %+v", segments[1])
	}
}

// MessageFromMessage 全链路：真实 TEXT 消息（innerText 与 AT 树并存）必须
// 产出 Mentions——修复前该形态 mentions 恒为空（真机缺陷的单元复现）。
func TestMessageFromMessageInnerTextCarriesMentions(t *testing.T) {
	rich := atRichTextFixture(t)
	rich.InnerText = goproto.String("你好 @张三 早上好")
	content, err := goproto.Marshal(&pbentities.TextContent{RichText: rich})
	if err != nil {
		t.Fatal(err)
	}
	m := textEntityFixture(t, "om_inner", "oc_group", "ou_li", "", pbentities.Message_GROUP)
	m.Content = content
	message, ok, err := MessageFromMessage("om_inner", m, false)
	if err != nil || !ok {
		t.Fatalf("MessageFromMessage ok=%v err=%v", ok, err)
	}
	if len(message.Mentions) != 1 || message.Mentions[0].UserID != "ou_zhang" {
		t.Fatalf("Mentions = %+v, want 1 条 ou_zhang（innerText 存在时树丢失）", message.Mentions)
	}
}

// innerText 与树拼接不一致时：树权威（参考实现行为），分歧必须上报可见，
// 禁止静默取一（AGENTS.md 第 19 条）。
func TestRichTextDivergenceReported(t *testing.T) {
	defer resetRichTextDivergence(t)()
	rich := atRichTextFixture(t)
	rich.InnerText = goproto.String("服务端口径与树不同")
	segments := decodeRichTextSegments(rich)
	if len(segments) != 3 || segments[1].Mention == nil {
		t.Fatalf("分歧时段仍应取元素树: %+v", segments)
	}
	if len(richTextDivergenceSink) != 1 {
		t.Fatalf("分歧上报次数 = %d, want 1（必须可见）", len(richTextDivergenceSink))
	}
}

// 仅 innerText、无可用元素树的降级形态（防御性）：返回单文本段。
func TestInnerTextOnlyWithoutTree(t *testing.T) {
	defer resetRichTextDivergence(t)()
	rich := &pbentities.RichText{InnerText: goproto.String("纯文本")}
	segments := decodeRichTextSegments(rich)
	if len(segments) != 1 || segments[0].Text != "纯文本" || segments[0].Mention != nil {
		t.Fatalf("innerText-only 段 = %+v", segments)
	}
	if len(richTextDivergenceSink) != 0 {
		t.Fatalf("无树可对照时不应报分歧: %+v", richTextDivergenceSink)
	}
}
