package app

import (
	"testing"
	"time"

	coremodel "github.com/billgone/feicraft/internal/model"

	"github.com/egoist/mygo/ui"
)

// iter-009 M7：低优先视觉收尾保真度测试（AC-18 图片+文字复合消息合卡，
// N-7）。N-6（图片纵横比）已在 M3 落地（m3_stream_fidelity_test.go：
// TestImageDisplayHeightFollowsAspectAndClamps /
// TestImageRowHeightFollowsDecodedAspect），不在本文件重复。
// 渲染断言走 ui.Tester headless 与像素采样（与文件卡绿勾/已读单勾同一
// 策略），固定暗色外观保证像素判定确定；派生断言走纯函数 UT；时钟注入，
// 无固定等待。

// m7At N-7 场景固定时刻（时钟注入）。
var m7At = time.Date(2026, 12, 18, 11, 0, 0, 0, time.UTC)

// m7CompositeTester 构造单条图片消息的 headless 测试窗：Media 挂假存储，
// 消息形态由用例给定；固定暗色外观保证像素判定确定。
func m7CompositeTester(t *testing.T, message coremodel.Message) (*ui.Tester, *messageListState) {
	t.Helper()
	store := newFakeMediaStore(t)
	state := messageListState{chatID: "oc_1", selfID: "ou_me", Media: NewMediaUI(store, nil, nil, nil)}
	tester := ui.NewTesterWith(func(c *ui.Context) { state.view(c, []coremodel.Message{message}, "暂无消息") }, 660, 480,
		ui.TesterOptions{Dark: true, Now: m7At, Preferences: ui.Preferences{ReduceMotion: true}})
	return tester, &state
}

// assertCaptionInsideImageCard 复合消息"单容器"结构断言（AC-18，被自己/
// 他人两场景共用）：文字区渲染在图片区下方、水平落在卡内（卡 = 图片区
// 四周 4 DIP 内缩），且文字左邻像素是气泡底色而非详情背景——分立两块时
// 文字区会落在详情背景（#151515）上。
func assertCaptionInsideImageCard(t *testing.T, tester *ui.Tester, captionText string, bubble ui.Color) {
	t.Helper()
	caption, ok := tester.Find(captionText)
	if !ok {
		t.Fatalf("复合消息文字区 %q 未渲染（应与图片同卡）: %v", captionText, tester.Texts())
	}
	image, ok := tester.Find("预览图片")
	if !ok {
		t.Fatalf("复合消息图片区未渲染: %v", tester.Texts())
	}
	// 文字区在图片区下方（同一卡内的下一行）。
	if caption.Y < image.Y+image.H-2 {
		t.Fatalf("复合消息文字区应在图片区下方: 文字顶=%.1f 图片底=%.1f", caption.Y, image.Y+image.H)
	}
	// 文字区水平落在卡内。
	if caption.X < image.X-6 || caption.X+caption.W > image.X+image.W+6 {
		t.Fatalf("复合消息文字区应落在卡内: 文字=[%.1f,%.1f] 图片区=[%.1f,%.1f]", caption.X, caption.X+caption.W, image.X, image.X+image.W)
	}
	// 同一容器：文字左邻像素是气泡底色，不是详情背景。
	img := tester.Image()
	if img == nil {
		t.Fatal("无渲染帧")
	}
	x, y := int(caption.X)-2, int(caption.Y+caption.H/2)
	br, bg, bb := intRgb(bubble)
	dr, dg, db := intRgb(darkPalette.BgDetail)
	if !pixelNear(img, x, y, br, bg, bb, 10) {
		t.Fatalf("复合消息文字区应与图片同一气泡容器（文字左邻像素应为气泡底色）: 采样点=(%d,%d)", x, y)
	}
	if pixelNear(img, x, y, dr, dg, db, 6) {
		t.Fatalf("复合消息文字区不应落在详情背景上（分立两块回归）: 采样点=(%d,%d)", x, y)
	}
}

// TestCompositeImageCaptionDerivation 验证 N-7 文字区派生纯函数：IMAGE
// 消息携带真实文字 content（非空且非 wire 层"[图片]"占位）→ 复合合卡
// 文字区（去首尾空白）；纯图片（空文本/占位文本）→ 无文字区；非 IMAGE
// 类型不适用（空）。
func TestCompositeImageCaptionDerivation(t *testing.T) {
	cases := []struct {
		name    string
		message coremodel.Message
		want    string
	}{
		{"复合消息出文字区", coremodel.Message{Kind: coremodel.MessageKindImage, Text: "看看这张截图"}, "看看这张截图"},
		{"文字去首尾空白", coremodel.Message{Kind: coremodel.MessageKindImage, Text: "  配图说明  "}, "配图说明"},
		{"纯图片空文本无文字区", coremodel.Message{Kind: coremodel.MessageKindImage}, ""},
		{"wire占位文本不重复渲染", coremodel.Message{Kind: coremodel.MessageKindImage, Text: "[图片]"}, ""},
		{"非图片消息不适用", coremodel.Message{Kind: coremodel.MessageKindText, Text: "正文"}, ""},
	}
	for _, tc := range cases {
		if got := imageCardCaption(tc.message); got != tc.want {
			t.Fatalf("%s: imageCardCaption = %q，want %q", tc.name, got, tc.want)
		}
	}
}

// TestCompositeImageTextSingleContainerSelfE2E 验证 N-7（AC-18）自己侧：
// 图片+文字复合消息在同一容器（同一气泡底色 BgBubbleSelf）内渲染——文字
// 区在图片区下方、卡内，替代分立两块。
func TestCompositeImageTextSingleContainerSelfE2E(t *testing.T) {
	message := coremodel.Message{ID: "m7_self", ChatID: "oc_1", SenderID: "ou_me", Kind: coremodel.MessageKindImage,
		ImageKey: "img_self", Text: "看看这张截图", CreatedAt: m7At}
	tester, _ := m7CompositeTester(t, message)
	tester.Frame()
	assertCaptionInsideImageCard(t, tester, "看看这张截图", darkPalette.BgBubbleSelf)
}

// TestCompositeImageTextSingleContainerOtherE2E 验证 N-7（AC-18）他人侧：
// 他人复合消息同样合卡，文字区落在他人气泡底色（BgBubble）的同一容器内。
func TestCompositeImageTextSingleContainerOtherE2E(t *testing.T) {
	message := coremodel.Message{ID: "m7_other", ChatID: "oc_1", SenderID: "ou_a", SenderName: "张三", Kind: coremodel.MessageKindImage,
		ImageKey: "img_other", Text: "这是我说的图", CreatedAt: m7At}
	tester, _ := m7CompositeTester(t, message)
	tester.Frame()
	assertCaptionInsideImageCard(t, tester, "这是我说的图", darkPalette.BgBubble)
}

// TestPureImageCardKeepsWirePlaceholderSilentE2E 验证 N-7 不回退：wire 层
// 对 IMAGE 恒写"[图片]"占位（decodeMessageText），纯图片卡不得把它当文字
// 区重复渲染（官方纯图片 = 缩略图，无"[图片]"字样）。
func TestPureImageCardKeepsWirePlaceholderSilentE2E(t *testing.T) {
	message := coremodel.Message{ID: "m7_pure", ChatID: "oc_1", SenderID: "ou_a", SenderName: "张三", Kind: coremodel.MessageKindImage,
		ImageKey: "img_pure", Text: "[图片]", CreatedAt: m7At}
	tester, _ := m7CompositeTester(t, message)
	tester.Frame()
	if _, ok := tester.Find("[图片]"); ok {
		t.Fatalf("纯图片卡不应渲染\"[图片]\"占位文字区: %v", tester.Texts())
	}
	if !tester.HasText("预览图片") {
		t.Fatalf("纯图片卡图片区未渲染: %v", tester.Texts())
	}
}
