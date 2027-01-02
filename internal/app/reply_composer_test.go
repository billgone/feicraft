package app

import (
	"strings"
	"testing"

	coremodel "github.com/billgone/feicraft/internal/model"
	uimodel "github.com/billgone/feicraft/internal/ui/model"

	"github.com/egoist/mygo/ui"
)

// iter-025 M3a：官方 simple composer 的 46/82 DIP 几何、回复条像素与
// X/Esc/回车交互。全部经 ui.Tester，不启动窗口、不访问真实网关。
func replyComposerApp(t *testing.T, text string) (*App, *ui.Tester, *messageActionsClient) {
	t.Helper()
	client := newMessageActionsClient()
	a, tester := newMessageActionsApp(t, client)
	tester.SetDark(true)
	client.messages <- coremodel.Message{ID: "om_reply", ChatID: "oc_a", SenderID: "ou_a", SenderName: "测试用户", Text: text, Position: 1, ChatType: coremodel.ChatTypeGroup, CreatedAt: bubbleNow}
	waitMessageListState(t, tester, a.Controller(), func(_ uimodel.State) bool {
		for _, message := range a.Controller().ChatMessages("oc_a") {
			if message.ID == "om_reply" {
				return true
			}
		}
		return false
	})
	return a, tester, client
}

func TestReplyComposerOfficialGeometryAndPixels(t *testing.T) {
	a, tester, _ := replyComposerApp(t, "被引用消息")
	base, ok := tester.Access("消息输入区")
	if !ok || base.Bounds.H != ComposerBaseHeight {
		t.Fatalf("基础 composer 高 = %+v，want 46", base)
	}
	input, _ := tester.Find("消息输入框")
	if input.H != ComposerBaseHeight-2*ComposerBorderSize {
		t.Fatalf("基础输入框内容盒高 = %+v，want 44（46 含上下边框）", input)
	}
	img := tester.Image()
	if !pixelNear(img, int(base.Bounds.X+base.Bounds.W/2), int(base.Bounds.Y), 0x35, 0x35, 0x35, 4) {
		t.Fatal("composer 顶边应为 1px #353535")
	}
	if r, g, b := intRgb(darkPalette.BgComposer); !pixelNear(img, int(base.Bounds.X+base.Bounds.W/2), int(base.Bounds.Y+2), r, g, b, 4) {
		t.Fatal("composer 内部应为 #1A1A1A")
	}

	a.beginReplyNow("om_reply")
	a.composerInputRef.Focus()
	tester.Frame()
	if info, ok := tester.Access("消息输入框"); !ok || !info.Focused {
		t.Fatalf("回复动作后 Handle 应请求输入焦点: %+v", info)
	}
	replyInput, _ := tester.Find("消息输入框")
	if d := replyInput.Y - input.Y; d < -1 || d > 1 {
		t.Fatalf("底部锚定 composer 进入回复态时输入框应保持原位: 前=%+v 后=%+v", input, replyInput)
	}
	bar, ok := tester.Access("回复条")
	if !ok || bar.Bounds.H != ReplyBarHeight || bar.Bounds.Y != base.Bounds.Y-36+ReplyBarTopPadding || bar.Bounds.X != base.Bounds.X+ReplyBarLeftPadding || bar.Bounds.X+bar.Bounds.W != base.Bounds.X+base.Bounds.W-ReplyBarHorizontalPadding {
		t.Fatalf("回复条几何不符: %+v，输入=%+v", bar, replyInput)
	}
	img = tester.Image()
	if r, g, b := intRgb(tokenColor(ReplyBarDark)); !pixelNear(img, int(bar.Bounds.X+bar.Bounds.W/2), int(bar.Bounds.Y+13), r, g, b, 4) {
		t.Fatal("回复条内部应为 #0A0A0A")
	}
	summary, ok := tester.Find("回复摘要")
	if !ok || summary.H != 20 || summary.Y != bar.Bounds.Y+3 {
		t.Fatalf("回复摘要应单行 20 DIP 居中: %+v，回复条=%+v", summary, bar)
	}
	if !tester.HasText("回复 测试用户: 被引用消息") {
		t.Fatalf("回复条文案不符: %v", tester.Texts())
	}
	x, ok := tester.Access("取消回复")
	if !ok {
		t.Fatalf("缺少 ×: %v", tester.Texts())
	}
	line := ui.Rect{X: x.Bounds.X + x.Bounds.W - 5, Y: bar.Bounds.Y + 8, W: 5, H: 10}
	if n := countPixelsOfColor(img, line, darkPalette.HoverLine, 8); n < 6 {
		t.Fatalf("× 右侧应有 1×10 分隔线，像素=%d", n)
	}
	if got, ok := tester.Access("composer区域"); !ok || got.Bounds.Y != bar.Bounds.Y-10 || got.Bounds.H != ComposerReplyHeight {
		t.Fatalf("回复态 composer 区域总高应为 82 DIP: %+v", got)
	}
}

func TestReplyComposerEmptyTextAndCancelE2E(t *testing.T) {
	for _, mode := range []string{"X", "Esc"} {
		t.Run(mode, func(t *testing.T) {
			a, tester, _ := replyComposerApp(t, "")
			a.beginReplyNow("om_reply")
			tester.Frame()
			if !tester.HasText("回复 测试用户") || tester.HasText("回复 测试用户:") {
				t.Fatalf("空摘要不应伪造冒号/文本: %v", tester.Texts())
			}
			if err := tester.Click("消息输入框"); err != nil {
				t.Fatal(err)
			}
			if mode == "X" {
				if err := tester.Click("取消回复"); err != nil {
					t.Fatal(err)
				}
			} else {
				tester.Key(0, ui.KeyEscape)
			}
			tester.Frame()
			if a.Controller().State().ActiveReply != nil {
				t.Fatalf("%s 应退出回复态", mode)
			}
			if tester.HasText("回复 测试用户") {
				t.Fatalf("%s 后回复条应消失: %v", mode, tester.Texts())
			}
			if got, _ := tester.Find("消息输入框"); got.H != ComposerBaseHeight-2*ComposerBorderSize {
				t.Fatalf("%s 后应恢复 44 DIP 内容盒: %+v", mode, got)
			}
		})
	}
}

func TestReplyComposerEnterStillSendsE2E(t *testing.T) {
	a, tester, client := replyComposerApp(t, "目标")
	a.beginReplyNow("om_reply")
	tester.Frame()
	if err := tester.Click("消息输入框"); err != nil {
		t.Fatal(err)
	}
	tester.Type("回复内容")
	tester.Key(0, ui.KeyEnter)
	waitMessageListState(t, tester, a.Controller(), func(_ uimodel.State) bool {
		_, _, _, _, sends := client.counts()
		return sends == 1
	})
	waitMessageListState(t, tester, a.Controller(), func(s uimodel.State) bool { return s.ActiveReply == nil })
}

func TestReplyComposerEmojiPanelAnchorE2E(t *testing.T) {
	a, tester, _ := replyComposerApp(t, "目标")
	var previous ui.Rect
	for _, replying := range []bool{false, true} {
		a.emojiPanelOpen = false
		tester.Frame()
		if replying {
			a.beginReplyNow("om_reply")
		}
		tester.Frame()
		a.emojiPanelOpen = true
		tester.Frame()
		// AttachTo 使用上一帧已提交的锚点矩形；状态切换后再提交一帧，
		// 与生产 Invalidated 重绘一致，不依赖真实 sleep。
		tester.Frame()
		trigger, ok := tester.Find("表情")
		if !ok {
			t.Fatalf("缺少 composer 表情按钮: %v", tester.Texts())
		}
		panel, ok := tester.Access("表情选择器")
		if !ok {
			t.Fatalf("缺少表情选择器: %v", tester.Texts())
		}
		// 官方 messenger.asar 的 popupAlign 为 bc→tc、offset[-10,-16]。
		// ButtonBase 的锚点命中盒比 28 DIP 可见按钮四边各多 4 DIP，
		// 因此相对可见按钮底边，官方上移量呈现为 12 DIP。
		if got, want := panel.Bounds.Y+panel.Bounds.H, trigger.Y+trigger.H-12; got != want {
			t.Fatalf("回复态=%v 表情面板底边 = %v，want 表情按钮底边上方 12 DIP = %v（panel=%+v trigger=%+v）", replying, got, want, panel.Bounds, trigger)
		}
		if got, want := panel.Bounds.X+panel.Bounds.W/2, trigger.X+trigger.W/2-10; got != want {
			t.Fatalf("回复态=%v 表情面板水平中心 = %v，want 表情按钮中心左移 10 DIP = %v（panel=%+v trigger=%+v）", replying, got, want, panel.Bounds, trigger)
		}
		if replying && panel.Bounds != previous {
			t.Fatalf("回复条不应改变表情面板位置：回复前=%+v 回复后=%+v", previous, panel.Bounds)
		}
		previous = panel.Bounds
	}
}

func TestReplyComposerLongSummaryIsSingleLine(t *testing.T) {
	a, tester, _ := replyComposerApp(t, strings.Repeat("很长摘要", 60))
	a.beginReplyNow("om_reply")
	tester.Frame()
	summary, ok := tester.Access("回复摘要")
	if !ok || summary.Bounds.H > 20 {
		t.Fatalf("长摘要应保持单行: %+v", summary)
	}
	bar, _ := tester.Access("回复条")
	if summary.Bounds.X+summary.Bounds.W > bar.Bounds.X+bar.Bounds.W {
		t.Fatalf("摘要不应溢出回复条: summary=%+v bar=%+v", summary, bar)
	}
}

func TestReplyComposerShortcutAndFocusHandle(t *testing.T) {
	a, tester, _ := replyComposerApp(t, "目标")
	a.beginReplyNow("om_reply")
	a.composerInputRef.Focus()
	tester.Frame()
	if info, ok := tester.Access("消息输入框"); !ok || !info.Focused {
		t.Fatalf("Handle 应聚焦输入框: %+v", info)
	}
	tester.Key(0, ui.KeyEscape)
	tester.Frame()
	if a.Controller().State().ActiveReply != nil {
		t.Fatal("Esc 应走取消回复")
	}
}
