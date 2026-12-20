package app

import (
	"testing"

	coremodel "github.com/qiangyt/FeiCraft/internal/model"

	"github.com/egoist/mygo/ui"
)

// 真机交互缺陷回归：悬停工具条曾以正常流渲染在行内，悬停瞬间行高突变，
// 虚拟列表按锚点重排导致消息跳动与新旧两帧叠影。修复后工具条必须是
// 窗口覆盖层（Overlay + AttachTo），不参与行布局，且指针移到工具条上
// 时保持可见。测试永久保留（红→绿）。

// newHoverTester 构造消息流 headless 测试窗：zoom 默认 1、固定时钟、
// 关闭动效，保证坐标断言确定。
func newHoverTester(messages []coremodel.Message, reactions map[string][]messageReaction) (*ui.Tester, *messageListState) {
	state := &messageListState{chatID: "oc_1", selfID: "ou_me", reactions: reactions}
	tester := ui.NewTesterWith(func(c *ui.Context) { state.view(c, messages, "暂无消息") }, 660, 480,
		ui.TesterOptions{Now: bubbleNow, Preferences: ui.Preferences{ReduceMotion: true}})
	return tester, state
}

// TestHoverToolbarOverlayNoLayoutShift 核心回归：悬停任一消息时，其他
// 消息行的位置与尺寸必须逐位不变（工具条为覆盖层，不挤占行布局），
// 工具条五项可见且同一时刻至多一个。
func TestHoverToolbarOverlayNoLayoutShift(t *testing.T) {
	messages := bubbleMessages()
	tester, _ := newHoverTester(messages, nil)
	tester.Frame()
	below, ok := tester.Find("李四: 吃饭去")
	if !ok {
		t.Fatalf("下方目标消息未渲染: %v", tester.Texts())
	}
	hovered, ok := tester.Find("张三: 吃了吗")
	if !ok {
		t.Fatalf("悬停目标消息未渲染: %v", tester.Texts())
	}
	tester.Move(hovered.X+hovered.W/2, hovered.Y+hovered.H/2)
	tester.Frame()
	after, ok := tester.Find("李四: 吃饭去")
	if !ok {
		t.Fatalf("悬停后下方消息消失: %v", tester.Texts())
	}
	if after != below {
		t.Fatalf("悬停导致下方消息行位移（工具条不应参与行布局）: 悬停前 %+v 悬停后 %+v", below, after)
	}
	afterHovered, ok := tester.Find("张三: 吃了吗")
	if !ok {
		t.Fatalf("悬停后被悬停消息消失: %v", tester.Texts())
	}
	if afterHovered != hovered {
		t.Fatalf("悬停导致被悬停消息行自身位移: 悬停前 %+v 悬停后 %+v", hovered, afterHovered)
	}
	for _, want := range []string{"点赞", "引用", "转发", "收藏", "更多"} {
		if _, ok := tester.Find(want); !ok {
			t.Fatalf("悬停工具条缺少 %q: %v", want, tester.Texts())
		}
	}
	if n := countExactText(tester.Texts(), "点赞"); n != 1 {
		t.Fatalf("悬停工具条应恰好一个，实际 %d: %v", n, tester.Texts())
	}
}

// TestHoverToolbarOverlaySelfRowUnmoved 悬停自己消息（右对齐行）同样
// 不得挤占布局：自身行与其上方消息行位置不变，工具条可见。
func TestHoverToolbarOverlaySelfRowUnmoved(t *testing.T) {
	messages := bubbleMessages()
	tester, _ := newHoverTester(messages, nil)
	tester.Frame()
	self, ok := tester.Find("ou_me: 好的")
	if !ok {
		t.Fatalf("自己消息未渲染: %v", tester.Texts())
	}
	above, ok := tester.Find("李四: 走吧")
	if !ok {
		t.Fatalf("上方消息未渲染: %v", tester.Texts())
	}
	tester.Move(self.X+self.W/2, self.Y+self.H/2)
	tester.Frame()
	afterSelf, ok := tester.Find("ou_me: 好的")
	if !ok {
		t.Fatalf("悬停后自己消息消失: %v", tester.Texts())
	}
	if afterSelf != self {
		t.Fatalf("悬停导致自己消息行位移: 悬停前 %+v 悬停后 %+v", self, afterSelf)
	}
	afterAbove, ok := tester.Find("李四: 走吧")
	if !ok {
		t.Fatalf("悬停后上方消息消失: %v", tester.Texts())
	}
	if afterAbove != above {
		t.Fatalf("悬停导致上方消息行位移: 悬停前 %+v 悬停后 %+v", above, afterAbove)
	}
	if _, ok := tester.Find("点赞"); !ok {
		t.Fatalf("悬停自己消息后工具条未渲染: %v", tester.Texts())
	}
}

// TestHoverToolbarOverlayKeepsOnToolbar 悬停保持：指针从气泡移到工具条
// 上，工具条不得消失，引用按钮仍可点；指针移出气泡与工具条后消失。
func TestHoverToolbarOverlayKeepsOnToolbar(t *testing.T) {
	messages := bubbleMessages()
	tester, _ := newHoverTester(messages, nil)
	tester.Frame()
	self, ok := tester.Find("ou_me: 好的")
	if !ok {
		t.Fatalf("自己消息未渲染: %v", tester.Texts())
	}
	tester.Move(self.X+self.W/2, self.Y+self.H/2)
	tester.Frame()
	quote, ok := tester.Find("引用")
	if !ok {
		t.Fatalf("悬停后引用入口未渲染: %v", tester.Texts())
	}
	// 指针移到工具条上：工具条应保持可见（悬停保持，无 timer）。
	tester.Move(quote.X+quote.W/2, quote.Y+quote.H/2)
	tester.Frame()
	if _, ok := tester.Find("点赞"); !ok {
		t.Fatalf("指针移到工具条上后工具条消失（应保持可见）: %v", tester.Texts())
	}
	// 覆盖层不穿透指针：引用按钮可点（TooltipBase 的 IgnoreInput 会点不到）。
	if err := tester.Click("引用"); err != nil {
		t.Fatalf("工具条上的引用入口应可点: %v; 视图=%v", err, tester.Texts())
	}
	// 指针移到远处（列表空白）：工具条消失。
	tester.Move(6, 240)
	tester.Frame()
	if _, ok := tester.Find("点赞"); ok {
		t.Fatalf("指针移出气泡与工具条后工具条应消失: %v", tester.Texts())
	}
}

// TestHoverToolbarOverlaySwitchesMessage 悬停从一条消息滑到另一条：
// 稳定后至多一个工具条（键控 hover-toolbar:<id>，不残留旧条）。
func TestHoverToolbarOverlaySwitchesMessage(t *testing.T) {
	messages := bubbleMessages()
	tester, _ := newHoverTester(messages, nil)
	tester.Frame()
	first, ok := tester.Find("张三: 吃了吗")
	if !ok {
		t.Fatalf("第一条消息未渲染: %v", tester.Texts())
	}
	second, ok := tester.Find("李四: 吃饭去")
	if !ok {
		t.Fatalf("第二条消息未渲染: %v", tester.Texts())
	}
	tester.Move(first.X+first.W/2, first.Y+first.H/2)
	tester.Frame()
	tester.Move(second.X+second.W/2, second.Y+second.H/2)
	tester.Frame()
	if _, ok := tester.Find("点赞"); !ok {
		t.Fatalf("滑到第二条消息后工具条未渲染: %v", tester.Texts())
	}
	if n := countExactText(tester.Texts(), "点赞"); n != 1 {
		t.Fatalf("悬停切换后旧工具条残留（应恰好一个）: %d 个: %v", n, tester.Texts())
	}
}

// TestHoverToolbarReactionRowUnaffected 悬停期间回应 pill 行渲染不变：
// 工具条成为覆盖层后不得影响回应 pill 的显示。
func TestHoverToolbarReactionRowUnaffected(t *testing.T) {
	messages := bubbleMessages()
	reactions := map[string][]messageReaction{"om_d3": {{emoji: "👍", names: "王五"}}}
	tester, _ := newHoverTester(messages, reactions)
	tester.Frame()
	hovered, ok := tester.Find("张三: 吃了吗")
	if !ok {
		t.Fatalf("悬停目标消息未渲染: %v", tester.Texts())
	}
	tester.Move(hovered.X+hovered.W/2, hovered.Y+hovered.H/2)
	tester.Frame()
	pill, ok := tester.Find("王五")
	if !ok {
		t.Fatalf("悬停后回应 pill 消失: %v", tester.Texts())
	}
	if pill.Y <= hovered.Y {
		t.Fatalf("回应 pill 应在悬停消息下方: pill %+v 悬停行 %+v", pill, hovered)
	}
}
