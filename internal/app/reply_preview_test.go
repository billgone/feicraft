package app

import (
	"image"
	"strings"
	"testing"
	"time"

	coremodel "github.com/billgone/feicraft/internal/model"

	"github.com/egoist/mygo/ui"
)

// iter-025 M3b：消息列表回复引用头、根消息蓝行与详情页平铺模式。
// 全部使用 ui.Tester headless，不启动窗口、不访问真实网关。
func replyPreviewTester(state *messageListState, messages []coremodel.Message) *ui.Tester {
	tester := ui.NewTesterWith(func(c *ui.Context) { state.view(c, messages, "暂无消息") }, 660, 520,
		ui.TesterOptions{Now: bubbleNow, Preferences: ui.Preferences{ReduceMotion: true}})
	tester.SetDark(true)
	return tester
}

func TestReplyQuotePreviewKinds(t *testing.T) {
	state := messageListState{selfID: "ou_me"}
	cases := []struct {
		name    string
		message coremodel.Message
		want    string
	}{
		{"文本", coremodel.Message{Kind: coremodel.MessageKindText, Text: "  原消息  "}, "原消息"},
		{"文本不预截断", coremodel.Message{Kind: coremodel.MessageKindText, Text: strings.Repeat("长", 160)}, strings.Repeat("长", 160)},
		{"空文本显式提醒", coremodel.Message{Kind: coremodel.MessageKindText}, "消息内容不可用"},
		{"自己文本", coremodel.Message{SenderID: "ou_me", Text: "我的原消息"}, "我的原消息"},
		{"图片占位", coremodel.Message{Kind: coremodel.MessageKindImage, Text: "不应展示的图片文本"}, "[图片]"},
		{"文件占位", coremodel.Message{Kind: coremodel.MessageKindFile, FileName: "方案.pdf", Text: "[文件]方案.pdf"}, "[文件]方案.pdf"},
		{"语音占位", coremodel.Message{Kind: coremodel.MessageKindAudio, Duration: 3 * time.Second}, "[语音] 3秒"},
		{"视频占位", coremodel.Message{Kind: coremodel.MessageKindVideo}, "[视频]"},
		{"媒体占位", coremodel.Message{Kind: coremodel.MessageKindMedia}, "[媒体]"},
		{"卡片标题", coremodel.Message{Kind: coremodel.MessageKindCard, Card: &coremodel.CardView{Header: coremodel.CardHeader{Title: "值班提醒"}}, CardSummary: "不得带 [卡片] 前缀"}, "值班提醒"},
		{"卡片标题缺失提醒", coremodel.Message{Kind: coremodel.MessageKindCard, Card: &coremodel.CardView{}, CardSummary: "[卡片] 旧摘要"}, "卡片内容缺失"},
		{"缺卡提醒", coremodel.Message{Kind: coremodel.MessageKindCard, Text: "坏卡片"}, "卡片内容缺失"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := replyQuotePreview(&state, tc.message); got != tc.want {
				t.Fatalf("replyQuotePreview = %q，want %q", got, tc.want)
			}
		})
	}
}

func TestReplyQuoteOfficialGeometryPixelsAndClickE2E(t *testing.T) {
	var openedRoot, openedTarget string
	state := messageListState{
		chatID: "oc_1", selfID: "ou_me",
		openThread: func(rootID, targetReplyID string) { openedRoot, openedTarget = rootID, targetReplyID },
	}
	messages := []coremodel.Message{
		{ID: "om_root", ChatID: "oc_1", SenderID: "ou_a", SenderName: "张三", Text: "原消息", CreatedAt: bubbleNow},
		{ID: "om_reply", ChatID: "oc_1", RootID: "om_root", ParentID: "om_root", SenderID: "ou_b", SenderName: "李四", Text: "回复内容", CreatedAt: bubbleNow.Add(time.Minute)},
	}
	tester := replyPreviewTester(&state, messages)
	tester.Frame()

	quote, ok := tester.Access("回复引用头")
	if !ok || quote.Bounds.H != ReplyQuoteHeight {
		t.Fatalf("引用头应高 20 DIP: %+v；文本=%v", quote, tester.Texts())
	}
	bar, ok := tester.Find("回复引用竖条")
	if !ok || bar.W != ReplyQuoteBarWidth || bar.H != ReplyQuoteBarHeight || bar.Y-quote.Bounds.Y != ReplyQuoteBarTop {
		t.Fatalf("引用竖条应 2×14、top=3: bar=%+v quote=%+v", bar, quote.Bounds)
	}
	name, ok := tester.Find("回复 张三")
	if !ok || name.X-quote.Bounds.X != ReplyQuoteNameInset {
		t.Fatalf("发送者应左距引用头 6 DIP: name=%+v quote=%+v", name, quote.Bounds)
	}
	if !tester.HasText("回复 张三: 原消息") {
		t.Fatalf("引用头文案不符: %v", tester.Texts())
	}
	img := tester.Image()
	if r, g, b := intRgb(tokenColor(ReplyQuoteBarDark)); !pixelNear(img, int(bar.X+bar.W/2), int(bar.Y+7), r, g, b, 3) {
		t.Fatal("暗色引用竖条应为 #5F5F5F")
	}
	if r, g, b := intRgb(tokenColor(ReplyQuoteTextDark)); countPixelsOfColor(img, name, tokenColor(ReplyQuoteTextDark), 64) == 0 {
		cr, cg, cb, distance := closestPixelColor(img, name, tokenColor(ReplyQuoteTextDark))
		t.Fatalf("暗色引用文案应为 #A6A6A6，采样 (%d,%d,%d)，name=%+v 最近像素=(%d,%d,%d) distance=%d", r, g, b, name, cr, cg, cb, distance)
	}
	if err := tester.Click("回复 张三"); err != nil {
		t.Fatalf("引用头应可点击: %v", err)
	}
	tester.Frame()
	if openedRoot != "om_root" || openedTarget != "om_reply" {
		t.Fatalf("引用头点击应打开 root/current reply，got root=%q target=%q", openedRoot, openedTarget)
	}
}

func TestReplyQuoteUsesParentAndRootFallbackE2E(t *testing.T) {
	var gotRoot, gotTarget string
	state := messageListState{chatID: "oc_1", selfID: "ou_me", openThread: func(rootID, targetReplyID string) {
		gotRoot, gotTarget = rootID, targetReplyID
	}}
	messages := []coremodel.Message{
		{ID: "om_parent", SenderID: "ou_a", SenderName: "张三", Text: "被回复消息", CreatedAt: bubbleNow},
		{ID: "om_child", ParentID: "om_parent", SenderID: "ou_b", SenderName: "李四", Text: "子回复", CreatedAt: bubbleNow.Add(time.Minute)},
	}
	tester := replyPreviewTester(&state, messages)
	tester.Frame()
	if !tester.HasText("回复 张三: 被回复消息") {
		t.Fatalf("回复回复应展示 parent 摘要: %v", tester.Texts())
	}
	if err := tester.Click("回复 张三"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if gotRoot != "om_parent" || gotTarget != "om_child" {
		t.Fatalf("RootID 为空时应回退 ParentID，got root=%q target=%q", gotRoot, gotTarget)
	}
}

func TestReplyQuoteLongSummarySingleLineE2E(t *testing.T) {
	state := messageListState{chatID: "oc_1", selfID: "ou_me"}
	messages := []coremodel.Message{
		{ID: "om_root", SenderID: "ou_a", SenderName: "张三", Text: strings.Repeat("很长的原消息", 80), CreatedAt: bubbleNow},
		{ID: "om_reply", ParentID: "om_root", SenderID: "ou_b", Text: "回复", CreatedAt: bubbleNow.Add(time.Minute)},
	}
	tester := replyPreviewTester(&state, messages)
	tester.Frame()
	quote, ok := tester.Access("回复引用头")
	if !ok {
		t.Fatal("缺少引用头")
	}
	preview, ok := tester.Find("回复引用预览")
	if !ok || preview.H != ReplyQuoteHeight || preview.X+preview.W > quote.Bounds.X+quote.Bounds.W+1 {
		t.Fatalf("长预览应保持 20 DIP 单行且不溢出引用头: preview=%+v quote=%+v", preview, quote.Bounds)
	}
}

func TestReplyQuoteKeepsExplicitRootE2E(t *testing.T) {
	var gotRoot, gotTarget string
	state := messageListState{chatID: "oc_1", selfID: "ou_me", openThread: func(rootID, targetReplyID string) {
		gotRoot, gotTarget = rootID, targetReplyID
	}}
	messages := []coremodel.Message{
		{ID: "om_root", SenderID: "ou_a", SenderName: "张三", Text: "根消息", CreatedAt: bubbleNow},
		{ID: "om_parent_reply", RootID: "om_root", ParentID: "om_root", SenderID: "ou_b", SenderName: "李四", Text: "被回复的回复", CreatedAt: bubbleNow.Add(time.Minute)},
		{ID: "om_child", RootID: "om_root", ParentID: "om_parent_reply", SenderID: "ou_c", SenderName: "王五", Text: "回复回复", CreatedAt: bubbleNow.Add(2 * time.Minute)},
	}
	tester := replyPreviewTester(&state, messages)
	tester.Frame()
	if !tester.HasText("回复 李四: 被回复的回复") {
		t.Fatalf("回复回复应展示 parent 消息: %v", tester.Texts())
	}
	if err := tester.Click("回复 李四"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if gotRoot != "om_root" || gotTarget != "om_child" {
		t.Fatalf("显式 RootID 不得被 ParentID 覆盖，got root=%q target=%q", gotRoot, gotTarget)
	}
}

func TestReplyQuoteCardTitleAndMissingCardE2E(t *testing.T) {
	cases := []struct {
		name   string
		parent coremodel.Message
		want   string
	}{
		{
			name: "卡片标题",
			parent: coremodel.Message{ID: "om_card", Kind: coremodel.MessageKindCard,
				Card: &coremodel.CardView{Header: coremodel.CardHeader{Title: "值班提醒"}}, CardSummary: "旧摘要"},
			want: "回复 张三: 值班提醒",
		},
		{
			name:   "缺卡提醒",
			parent: coremodel.Message{ID: "om_bad_card", Kind: coremodel.MessageKindCard, Text: "损坏卡片"},
			want:   "回复 张三: 卡片内容缺失",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tc.parent.SenderID, tc.parent.SenderName, tc.parent.CreatedAt = "ou_a", "张三", bubbleNow
			messages := []coremodel.Message{tc.parent, {ID: "om_child", ParentID: tc.parent.ID, SenderID: "ou_b", Text: "回复", CreatedAt: bubbleNow.Add(time.Minute)}}
			state := messageListState{chatID: "oc_1", selfID: "ou_me"}
			tester := replyPreviewTester(&state, messages)
			tester.Frame()
			if !tester.HasText(tc.want) {
				t.Fatalf("卡片引用摘要应为 %q: %v", tc.want, tester.Texts())
			}
			if tester.HasText("回复 张三: [卡片]") || tester.HasText("回复 张三: 旧摘要") {
				t.Fatalf("卡片引用不得带 [卡片] 或使用旧摘要: %v", tester.Texts())
			}
		})
	}
}

func TestReplyQuoteCoversImageAndFileE2E(t *testing.T) {
	for _, kind := range []coremodel.MessageKind{coremodel.MessageKindImage, coremodel.MessageKindFile} {
		t.Run(string(kind), func(t *testing.T) {
			parent := coremodel.Message{ID: "om_media", Kind: kind, SenderID: "ou_a", SenderName: "张三", CreatedAt: bubbleNow}
			if kind == coremodel.MessageKindFile {
				parent.FileName = "方案.pdf"
			}
			messages := []coremodel.Message{parent, {ID: "om_child", ParentID: parent.ID, SenderID: "ou_b", Text: "回复", CreatedAt: bubbleNow.Add(time.Minute)}}
			state := messageListState{chatID: "oc_1", selfID: "ou_me"}
			tester := replyPreviewTester(&state, messages)
			tester.Frame()
			if _, ok := tester.Access("回复引用头"); !ok {
				t.Fatalf("%s 回复消息缺少引用头: %v", kind, tester.Texts())
			}
		})
	}
}

func TestReplyEntryVisibilityGeometryPixelsAndClickE2E(t *testing.T) {
	for _, kind := range []coremodel.MessageKind{coremodel.MessageKindText, coremodel.MessageKindCard, coremodel.MessageKindImage, coremodel.MessageKindFile} {
		t.Run(string(kind), func(t *testing.T) {
			var gotRoot, gotTarget string
			state := messageListState{chatID: "oc_1", selfID: "ou_me", openThread: func(rootID, targetReplyID string) {
				gotRoot, gotTarget = rootID, targetReplyID
			}}
			message := coremodel.Message{ID: "om_root", Kind: kind, SenderID: "ou_a", SenderName: "张三", Text: "根消息", ReplyCount: 2, CreatedAt: bubbleNow}
			if kind == coremodel.MessageKindCard {
				message.Card = &coremodel.CardView{Header: coremodel.CardHeader{Title: "根卡片"}}
			}
			if kind == coremodel.MessageKindFile {
				message.FileName = "根文件.pdf"
			}
			messages := []coremodel.Message{message}
			tester := replyPreviewTester(&state, messages)
			tester.Frame()
			entry, ok := tester.Access("根消息回复计数")
			if !ok || entry.Bounds.H != 16 {
				t.Fatalf("回复入口应高 16 DIP: %+v；文本=%v", entry, tester.Texts())
			}
			if !tester.HasText("2 条回复") {
				t.Fatalf("回复入口计数文案不符: %v", tester.Texts())
			}
			icon, ok := tester.Find("回复入口图标")
			if !ok || icon.W != 12 || icon.H != 12 {
				t.Fatalf("回复图标应 12×12: %+v", icon)
			}
			text, ok := tester.Find("2 条回复")
			if !ok || text.H != 16 || text.X-icon.X-icon.W != 3 {
				t.Fatalf("回复文案应 12/16 且图标间距 3: text=%+v icon=%+v", text, icon)
			}
			img := tester.Image()
			if r, g, b := intRgb(tokenColor(ReplyEntryDark)); countPixelsOfColor(img, text, tokenColor(ReplyEntryDark), 64) == 0 {
				t.Fatalf("暗色回复入口应为 #4C88FF，采样 (%d,%d,%d)，text=%+v img=%v", r, g, b, text, img.Bounds())
			}
			if err := tester.Click("2 条回复"); err != nil {
				t.Fatalf("回复入口应可点击: %v", err)
			}
			tester.Frame()
			if gotRoot != "om_root" || gotTarget != "" {
				t.Fatalf("回复入口应打开 root 且 target 为空，got root=%q target=%q", gotRoot, gotTarget)
			}

			messages[0].ReplyCount = 3
			tester.Frame()
			if !tester.HasText("3 条回复") {
				t.Fatalf("回复计数应随快照刷新: %v", tester.Texts())
			}

			messages[0].ReplyCount = 0
			tester.Frame()
			if _, ok := tester.Access("根消息回复计数"); ok || tester.HasText("0 条回复") {
				t.Fatalf("ReplyCount=0 时应隐藏回复入口: %v", tester.Texts())
			}
		})
	}
}

func TestReplyEntryTopGapAndSelfMirrorE2E(t *testing.T) {
	state := messageListState{chatID: "oc_1", selfID: "ou_me"}
	messages := []coremodel.Message{
		{ID: "om_other", SenderID: "ou_a", SenderName: "张三", Text: "他人根消息", ReplyCount: 1, CreatedAt: bubbleNow},
		{ID: "om_self", SenderID: "ou_me", Text: "自己根消息", ReplyCount: 2, CreatedAt: bubbleNow.Add(time.Minute)},
	}
	tester := replyPreviewTester(&state, messages)
	tester.Frame()
	otherText, ok := tester.Find("他人根消息")
	if !ok {
		t.Fatal("缺少他人根消息")
	}
	selfText, ok := tester.Find("自己根消息")
	if !ok {
		t.Fatal("缺少自己根消息")
	}
	// 两个入口均位于各自气泡下方 8 DIP；自己消息镜像到右侧。
	otherBubble, selfBubble := findBubbleContaining(tester, otherText), findBubbleContaining(tester, selfText)
	if otherBubble == nil || selfBubble == nil {
		t.Fatalf("缺少根消息气泡: other=%v self=%v texts=%v", otherBubble, selfBubble, tester.Texts())
	}
	otherEntry, selfEntry := findReplyEntryBelow(tester, otherBubble.Bounds), findReplyEntryBelow(tester, selfBubble.Bounds)
	if otherEntry == nil || selfEntry == nil {
		t.Fatalf("缺少回复入口: other=%v self=%v texts=%v", otherEntry, selfEntry, tester.Texts())
	}
	if d := otherEntry.Bounds.Y - otherBubble.Bounds.Y - otherBubble.Bounds.H; d < 7 || d > 9 {
		t.Fatalf("他人回复入口上距应约 8 DIP: bubble=%+v entry=%+v delta=%v", otherBubble.Bounds, otherEntry.Bounds, d)
	}
	if d := selfEntry.Bounds.Y - selfBubble.Bounds.Y - selfBubble.Bounds.H; d < 7 || d > 9 {
		t.Fatalf("自己回复入口上距应约 8 DIP: bubble=%+v entry=%+v delta=%v", selfBubble.Bounds, selfEntry.Bounds, d)
	}
	// 自己入口镜像右对齐：入口行是 FillWidth，行 bounds 不反映可见位置，
	// 用可区分的计数文案比较可见入口的实际 X（他人 1 条、自己 2 条）。
	otherText, otherOk := tester.Find("1 条回复")
	if !otherOk {
		t.Fatalf("缺少他人回复入口文案: %v", tester.Texts())
	}
	selfText, selfOk := tester.Find("2 条回复")
	if !selfOk {
		t.Fatalf("缺少自己回复入口文案: %v", tester.Texts())
	}
	if selfText.X <= otherText.X {
		t.Fatalf("自己回复入口应镜像右对齐: otherText=%+v selfText=%+v", otherText, selfText)
	}
}

// 官方 message-meta-reply 渲染在内容列（与气泡/卡片同列，官方 CSS 仅
// margin-top:8px/margin-right:4px，无自身缩进）；FeiCraft 曾把入口挂在
// 整行下导致与头像列左对齐（真机截图对照：入口左缘 1340 vs 卡片左缘 1429）。
func TestReplyEntryAlignsWithContentColumnE2E(t *testing.T) {
	for _, tc := range []struct {
		name string
		kind coremodel.MessageKind
		card bool
	}{
		{"文本气泡", coremodel.MessageKindText, false},
		{"卡片", coremodel.MessageKindCard, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			state := messageListState{chatID: "oc_1", selfID: "ou_me"}
			message := coremodel.Message{ID: "om_root", Kind: tc.kind, SenderID: "ou_a", SenderName: "张三", Text: "根消息", ReplyCount: 2, CreatedAt: bubbleNow}
			if tc.card {
				message.Card = &coremodel.CardView{Header: coremodel.CardHeader{Title: "根卡片"}}
			}
			tester := replyPreviewTester(&state, []coremodel.Message{message})
			tester.Frame()
			entry, ok := tester.Access("根消息回复计数")
			if !ok {
				t.Fatalf("%s 缺少回复入口: %v", tc.name, tester.Texts())
			}
			avatar, ok := tester.Access("张三的头像")
			if !ok {
				t.Fatalf("%s 缺少头像: %v", tc.name, tester.Texts())
			}
			// 内容列左缘 = 头像列（32 DIP）+ 行间隙 8 DIP；入口应落在这里
			// 而不是行左缘（头像列起点）。
			contentX := avatar.Bounds.X + avatar.Bounds.W + 8
			if entry.Bounds.X != contentX {
				t.Fatalf("%s 回复入口应与内容列左对齐: entry.X=%v want=%v (avatar=%+v)", tc.name, entry.Bounds.X, contentX, avatar.Bounds)
			}
			if tc.kind == coremodel.MessageKindText {
				text, ok := tester.Find("根消息")
				if !ok {
					t.Fatalf("%s 缺少根消息文本: %v", tc.name, tester.Texts())
				}
				bubble := findBubbleContaining(tester, text)
				if bubble == nil {
					t.Fatalf("%s 缺少消息气泡: %v", tc.name, tester.Texts())
				}
				if entry.Bounds.X != bubble.Bounds.X {
					t.Fatalf("%s 回复入口应与气泡左对齐: entry.X=%v bubble.X=%v", tc.name, entry.Bounds.X, bubble.Bounds.X)
				}
			}
		})
	}
}

// 官方 .message-meta-reply{cursor:pointer}（replyInThread 变体同）；回复
// 引用头为官方可点击元素（打开详情页），按既有原则同为手型（链接预览卡
// iter-024 补修先例）。
func TestReplyEntryAndQuoteHoverCursorE2E(t *testing.T) {
	state := messageListState{chatID: "oc_1", selfID: "ou_me"}
	messages := []coremodel.Message{
		{ID: "om_root", SenderID: "ou_a", SenderName: "张三", Text: "根消息", ReplyCount: 2, CreatedAt: bubbleNow},
		{ID: "om_reply", RootID: "om_root", ParentID: "om_root", SenderID: "ou_b", SenderName: "李四", Text: "回复内容", CreatedAt: bubbleNow.Add(time.Minute)},
	}
	tester := replyPreviewTester(&state, messages)
	tester.Frame()
	entry, ok := tester.Access("根消息回复计数")
	if !ok {
		t.Fatalf("缺少回复入口: %v", tester.Texts())
	}
	tester.Move(entry.Bounds.X+10, entry.Bounds.Y+entry.Bounds.H/2)
	tester.Frame()
	if got := tester.Cursor(); got != ui.CursorPointer {
		t.Fatalf("回复入口悬停光标应为手型: %+v", got)
	}
	quote, ok := tester.Access("回复引用头")
	if !ok {
		t.Fatalf("缺少回复引用头: %v", tester.Texts())
	}
	tester.Move(quote.Bounds.X+quote.Bounds.W/2, quote.Bounds.Y+quote.Bounds.H/2)
	tester.Frame()
	if got := tester.Cursor(); got != ui.CursorPointer {
		t.Fatalf("回复引用头悬停光标应为手型: %+v", got)
	}
}

func findBubbleContaining(tester *ui.Tester, text ui.Rect) *ui.AccessInfo {
	for _, info := range tester.AccessAll() {
		if info.Name == "消息气泡" && containsRect(info.Bounds, text) {
			return &info
		}
	}
	return nil
}

func findReplyEntryBelow(tester *ui.Tester, bubble ui.Rect) *ui.AccessInfo {
	var found *ui.AccessInfo
	for _, info := range tester.AccessAll() {
		if info.Name != "根消息回复计数" || info.Bounds.Y < bubble.Y+bubble.H {
			continue
		}
		if found == nil || info.Bounds.Y < found.Bounds.Y {
			found = &info
		}
	}
	return found
}

func closestPixelColor(img *image.RGBA, region ui.Rect, target ui.Color) (int, int, int, int) {
	best := 1 << 30
	bestR, bestG, bestB := 0, 0, 0
	for y := max(0, int(region.Y)); y < min(img.Bounds().Dy(), int(region.Y+region.H)); y++ {
		for x := max(0, int(region.X)); x < min(img.Bounds().Dx(), int(region.X+region.W)); x++ {
			i := img.PixOffset(x, y)
			r, g, b := int(img.Pix[i]), int(img.Pix[i+1]), int(img.Pix[i+2])
			d := absi(r-int(target.R)) + absi(g-int(target.G)) + absi(b-int(target.B))
			if d < best {
				best, bestR, bestG, bestB = d, r, g, b
			}
		}
	}
	return bestR, bestG, bestB, best
}

func TestReplyThreadPlainSkipsQuoteE2E(t *testing.T) {
	state := messageListState{chatID: "oc_1", selfID: "ou_me", threadPlain: true}
	messages := []coremodel.Message{
		{ID: "om_root", SenderID: "ou_a", SenderName: "张三", Text: "根消息", CreatedAt: bubbleNow},
		{ID: "om_reply", ParentID: "om_root", SenderID: "ou_me", Text: "平铺回复", CreatedAt: bubbleNow.Add(time.Minute)},
	}
	tester := replyPreviewTester(&state, messages)
	tester.Frame()
	if _, ok := tester.Access("回复引用头"); ok {
		t.Fatalf("threadPlain 详情回复列表不应渲染引用头: %v", tester.Texts())
	}
	if !tester.HasText("平铺回复") {
		t.Fatalf("threadPlain 应保留回复正文: %v", tester.Texts())
	}
}

func TestReplyThreadPlainBubbleAndSelfAlignmentE2E(t *testing.T) {
	state := messageListState{chatID: "oc_1", selfID: "ou_me", threadPlain: true}
	messages := []coremodel.Message{{ID: "om_self", SenderID: "ou_me", Text: "平铺回复", CreatedAt: bubbleNow}}
	tester := replyPreviewTester(&state, messages)
	tester.Frame()
	if tester.HasText("消息气泡") {
		t.Fatalf("threadPlain 不应绘制气泡容器: %v", tester.Texts())
	}
	plain, ok := tester.Access("平铺消息")
	if !ok {
		t.Fatalf("threadPlain 应渲染无气泡装饰的消息容器: %v", tester.Texts())
	}
	text, ok := tester.Find("平铺回复")
	if !ok {
		t.Fatal("缺少平铺正文")
	}
	if text.X != plain.Bounds.X || text.Y != plain.Bounds.Y {
		t.Fatalf("threadPlain 不应保留气泡内边距: text=%+v plain=%+v", text, plain.Bounds)
	}
	if plain.Bounds.X >= 330 {
		t.Fatalf("threadPlain 自己回复仍应左对齐: %+v", plain.Bounds)
	}
	if n := countPixelsOfColor(tester.Image(), plain.Bounds, darkPalette.BgBubbleSelf, 2); n != 0 {
		t.Fatalf("threadPlain 不应绘制自己气泡底色，发现 %d 个像素", n)
	}
}
