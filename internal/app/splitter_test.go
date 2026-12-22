package app

import (
	"image/color"
	"math"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// splitterNow 固定测试时钟，避免日历角标与动画引入真实时间。
var splitterNow = time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)

func newSplitterTester(t *testing.T, a *App) *ui.Tester {
	t.Helper()
	return ui.NewTesterWith(a.NativeView(), 960, 640, ui.TesterOptions{
		Dark: true, Now: splitterNow, Preferences: ui.Preferences{ReduceMotion: true},
	})
}

func newSplitterApp(t *testing.T) *App {
	t.Helper()
	a, err := New(Config{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { a.Controller().Close() })
	return a
}

func splitterBounds(t *testing.T, tester *ui.Tester) []ui.AccessInfo {
	t.Helper()
	var splitters []ui.AccessInfo
	for _, info := range tester.AccessAll() {
		if info.Role == ui.RoleSplitter {
			splitters = append(splitters, info)
		}
	}
	return splitters
}

func requireSplitterCount(t *testing.T, tester *ui.Tester, want int) []ui.AccessInfo {
	t.Helper()
	splitters := splitterBounds(t, tester)
	if len(splitters) != want {
		t.Fatalf("分隔条数量 = %d，期望 %d；无障碍节点=%+v", len(splitters), want, splitters)
	}
	return splitters
}

func dividerCenter(info ui.AccessInfo) (float32, float32) {
	return info.Bounds.X + info.Bounds.W/2, info.Bounds.Y + info.Bounds.H/2
}

func dragDivider(t *testing.T, tester *ui.Tester, index int, dx float32) {
	t.Helper()
	x, y := dividerCenter(requireSplitterCount(t, tester, 2)[index])
	tester.Press(x, y)
	tester.Move(x+dx, y)
	tester.Frame()
	tester.Release(x+dx, y)
	tester.Frame()
}

// TestSplitterDefaultLayoutKeepsGeometry 钉住默认 195/375 坐标与零值回退
// （iter-017：图标栏移除，聊天列宽 = 会话列表宽；外层 SecondMin 上调 778
// 后，960 默认窗宽下导航列视觉让位到 182——设计 §6 接受的最小窗宽偏差在
// 默认窗宽上的连带效应，navWidth 存储值仍为 195）。
func TestSplitterDefaultLayoutKeepsGeometry(t *testing.T) {
	for _, zeroFallback := range []bool{false, true} {
		name := "构造初始化"
		if zeroFallback {
			name = "零值回退"
		}
		t.Run(name, func(t *testing.T) {
			a := newSplitterApp(t)
			if zeroFallback {
				a.navWidth, a.chatColumnWidth = 0, 0
			}
			tester := newSplitterTester(t, a)
			tester.Frame()
			if a.navWidth != NavWidth || a.chatColumnWidth != ChatListWidth {
				t.Fatalf("默认列宽 = %.0f/%.0f，期望 %d/%d", a.navWidth, a.chatColumnWidth, NavWidth, ChatListWidth)
			}
			splitters := requireSplitterCount(t, tester, 2)
			t.Logf("默认状态：navWidth=%.0f chatColumnWidth=%.0f splitters=%+v", a.navWidth, a.chatColumnWidth, splitters)
			// 无障碍边界包含握柄：外层 4px 间距两侧各覆盖 1px，内层 1px 线两侧各覆盖 3px。
			// 960 窗宽 − 外层 SecondMin 778 − 分隔间距 4 = 178：导航列被压到
			// 最小可用宽度（navWidth 存储值仍为 195）。
			wantNav := float32(960 - GroupPanelWidth - ChatListMinWidth - DetailMinWidth - NavDividerWidth)
			if got := splitters[0].Bounds.X + 1; got != wantNav {
				t.Fatalf("导航分隔线 X = %v，期望 %v", got, wantNav)
			}
			if got := splitters[0].Bounds.W - 2; got != NavDividerWidth {
				t.Fatalf("导航分隔线宽 = %v，期望 %d", got, NavDividerWidth)
			}
			if got := splitters[1].Bounds.X + 3; got != wantNav+NavDividerWidth+ChatListWidth {
				t.Fatalf("列表分隔线 X = %v，期望 %v", got, wantNav+NavDividerWidth+ChatListWidth)
			}
			// 默认不悬停时内层分隔线不绘制，边界两侧像素应与列表/详情同色。
			img := tester.Image()
			if img == nil {
				t.Fatal("默认布局未生成图像")
			}
			boundary := int(wantNav + NavDividerWidth + ChatListWidth)
			lineColor := color.RGBAModel.Convert(img.At(boundary, 300)).(color.RGBA)
			for _, x := range []int{boundary - 1, boundary + 1} {
				if got := color.RGBAModel.Convert(img.At(x, 300)).(color.RGBA); got != lineColor {
					t.Fatalf("内层默认边界绘有分隔线：x=%d 颜色=%v，邻像素=%v", boundary, lineColor, got)
				}
			}
			if detail, ok := tester.Find("选择一个会话"); !ok || detail.X < splitters[1].Bounds.X+1 {
				t.Fatalf("详情区起点未保持：detail=%+v ok=%v", detail, ok)
			}
		})
	}
}

// TestSplitterOuterDragsContinuously 验证导航分隔线连续跟随两次移动且松手保持
// （iter-017 起外层上限受 SecondMin 778 约束，960 窗宽不足，放大到 1280 驱动）。
func TestSplitterOuterDragsContinuously(t *testing.T) {
	a := newSplitterApp(t)
	tester := newSplitterTester(t, a)
	tester.SetSize(1280, 640)
	tester.Frame()
	splitters := requireSplitterCount(t, tester, 2)
	x, y := dividerCenter(splitters[0])
	tester.Press(x, y)
	tester.Move(x+30, y)
	tester.Frame()
	if got := a.navWidth; got != NavWidth+30 {
		t.Fatalf("拖动 30 后导航宽 = %v，期望 %d", got, NavWidth+30)
	}
	first := a.navWidth
	t.Logf("外层第一次 Move +30：navWidth=%.0f", first)
	tester.Move(x+60, y)
	tester.Frame()
	if got := a.navWidth; got != NavWidth+60 || got <= first {
		t.Fatalf("继续拖动后导航宽 = %v，应连续增至 %d", got, NavWidth+60)
	}
	t.Logf("外层累计 Move +60：navWidth=%.0f", a.navWidth)
	tester.Release(x+60, y)
	tester.Frame()
	if got := a.navWidth; got != NavWidth+60 {
		t.Fatalf("松手后导航宽 = %v，期望保持 %d", got, NavWidth+60)
	}
}

// TestSplitterInnerDragsContinuously 验证列表/详情分隔线不改变导航列宽
// （iter-017：图标栏移除，聊天列宽即存储值）。
func TestSplitterInnerDragsContinuously(t *testing.T) {
	a := newSplitterApp(t)
	tester := newSplitterTester(t, a)
	// 960 默认宽度下详情仅剩 333px；放大窗口以完整验证 +80 的连续拖动。
	tester.SetSize(1280, 640)
	tester.Frame()
	splitters := requireSplitterCount(t, tester, 2)
	x, y := dividerCenter(splitters[1])
	tester.Press(x, y)
	tester.Move(x+40, y)
	tester.Frame()
	if got := a.chatColumnWidth; got != ChatListWidth+40 {
		t.Fatalf("拖动 40 后聊天列宽 = %v，期望 %d", got, ChatListWidth+40)
	}
	tester.Move(x+80, y)
	tester.Frame()
	if got := a.chatColumnWidth; got != ChatListWidth+80 {
		t.Fatalf("继续拖动后聊天列宽 = %v，期望 %d", got, ChatListWidth+80)
	}
	if a.navWidth != NavWidth {
		t.Fatalf("内层拖动改变了导航宽：%v", a.navWidth)
	}
	// 分组面板头部按钮仍在会话窗格左缘（导航列与分隔线未动）。
	if toggle, ok := tester.Access("分组切换"); !ok || math.Abs(float64(toggle.Bounds.X)-float64(NavWidth+NavDividerWidth+11)) > 2 {
		t.Fatalf("会话窗格位置改变：toggle=%+v ok=%v", toggle, ok)
	}
	splitters = requireSplitterCount(t, tester, 2)
	if got, want := splitters[1].Bounds.X+3, float32(NavWidth+NavDividerWidth+ChatListWidth+80); got != want {
		t.Fatalf("详情区左边界 = %v，期望随分隔线移动至 %v", got, want)
	}
	if detail, ok := tester.Find("选择一个会话"); !ok || detail.X < splitters[1].Bounds.X+4 {
		t.Fatalf("详情区未相应缩小：detail=%+v ok=%v", detail, ok)
	}
	t.Logf("内层累计 Move +80：navWidth=%.0f chatColumnWidth=%.0f 分隔线X=%.0f", a.navWidth, a.chatColumnWidth, splitters[1].Bounds.X+3)
	tester.Release(x+80, y)
	tester.Frame()
	if got := a.chatColumnWidth; got != ChatListWidth+80 {
		t.Fatalf("松手后聊天列宽 = %v，期望保持 %d", got, ChatListWidth+80)
	}
}

// TestSplitterLimitsAndReverse 验证两条分隔线的上下限及反向拖动立即响应
// （iter-017：列表上限 = 列表 520 + 展开态面板 178；导航子用例放大窗口，
// 避开 SecondMin 778 对 960 窗宽的导航压缩）。
func TestSplitterLimitsAndReverse(t *testing.T) {
	t.Run("导航", func(t *testing.T) {
		a := newSplitterApp(t)
		tester := newSplitterTester(t, a)
		tester.SetSize(1280, 640)
		tester.Frame()
		dragDivider(t, tester, 0, 1000)
		if got := a.navWidth; got != 280 {
			t.Fatalf("导航拖过上限 = %v，期望 280", got)
		}
		t.Logf("外层拖过上限：navWidth=%.0f", a.navWidth)
		dragDivider(t, tester, 0, -30)
		if got := a.navWidth; got != 250 {
			t.Fatalf("外层反向拖动 = %v，期望 250", got)
		}
		t.Logf("外层反向 Move -30：navWidth=%.0f", a.navWidth)
		dragDivider(t, tester, 0, -1000)
		if got := a.navWidth; got != NavMinWidth {
			t.Fatalf("导航拖过下限 = %v，期望 %d", got, NavMinWidth)
		}
		dragDivider(t, tester, 0, 30)
		if got := a.navWidth; got != NavMinWidth+30 {
			t.Fatalf("外层从下限反向拖动 = %v，期望 %d", got, NavMinWidth+30)
		}
	})
	t.Run("会话列表", func(t *testing.T) {
		a := newSplitterApp(t)
		tester := newSplitterTester(t, a)
		// 上限需要同时容纳列表 520、展开态面板 178 与详情最小 320。
		tester.SetSize(1280, 640)
		tester.Frame()
		dragDivider(t, tester, 1, 1000)
		if got, want := a.chatColumnWidth, float32(ChatListMaxWidth+GroupPanelWidth); got != want {
			t.Fatalf("列表拖过上限 = %v，期望 %v", got, want)
		}
		t.Logf("内层拖过上限：chatColumnWidth=%.0f", a.chatColumnWidth)
		dragDivider(t, tester, 1, -30)
		if got, want := a.chatColumnWidth, float32(ChatListMaxWidth+GroupPanelWidth-30); got != want {
			t.Fatalf("内层反向拖动 = %v，期望 %v", got, want)
		}
		t.Logf("内层反向 Move -30：chatColumnWidth=%.0f", a.chatColumnWidth)
		dragDivider(t, tester, 1, -1000)
		if got, want := a.chatColumnWidth, float32(ChatListMinWidth); got != want {
			t.Fatalf("列表拖过下限 = %v，期望 %v", got, want)
		}
	})
}

// TestSplitterDoubleClickResets 验证两条分隔线双击分别恢复默认宽度
// （iter-017：内层复位值 = 会话列表宽 375，无图标栏基数）。
func TestSplitterDoubleClickResets(t *testing.T) {
	for _, index := range []int{0, 1} {
		a := newSplitterApp(t)
		tester := newSplitterTester(t, a)
		// 放大窗口避开 SecondMin 778 对 960 窗宽的导航压缩（复位值本身不变）。
		tester.SetSize(1280, 640)
		tester.Frame()
		dragDivider(t, tester, index, 30)
		splitters := requireSplitterCount(t, tester, 2)
		x, y := dividerCenter(splitters[index])
		tester.ClickAt(x, y)
		tester.ClickAt(x, y)
		tester.Frame()
		if index == 0 && a.navWidth != NavWidth {
			t.Fatalf("外层双击复位导航宽 = %v，期望 %d", a.navWidth, NavWidth)
		}
		if index == 1 && a.chatColumnWidth != ChatListWidth {
			t.Fatalf("内层双击复位聊天列宽 = %v，期望 %d", a.chatColumnWidth, ChatListWidth)
		}
	}
}

// TestSplitterWindowShrinkKeepsStoredWidths 验证窗口让位时保留存储尺寸，放大后恢复。
func TestSplitterWindowShrinkKeepsStoredWidths(t *testing.T) {
	a := newSplitterApp(t)
	tester := newSplitterTester(t, a)
	tester.Frame()
	initial := requireSplitterCount(t, tester, 2)[1].Bounds.X
	tester.SetSize(800, 640)
	tester.Frame()
	if a.navWidth != NavWidth || a.chatColumnWidth != ChatListWidth {
		t.Fatalf("窗口缩小覆盖了存储列宽：nav=%.0f chat=%.0f", a.navWidth, a.chatColumnWidth)
	}
	if got := requireSplitterCount(t, tester, 2)[1].Bounds.X; got >= initial {
		t.Fatalf("窗口缩小后内层分隔线未让位：%.0f -> %.0f", initial, got)
	}
	tester.SetSize(960, 640)
	tester.Frame()
	if got := requireSplitterCount(t, tester, 2)[1].Bounds.X; got != initial {
		t.Fatalf("窗口恢复后分隔线未回到默认位置：%.0f -> %.0f", initial, got)
	}
}

// TestSplitterCountMatchesSection 验证聊天区两条分隔线，其他 section 仅一条。
func TestSplitterCountMatchesSection(t *testing.T) {
	a := newSplitterApp(t)
	tester := newSplitterTester(t, a)
	tester.Frame()
	requireSplitterCount(t, tester, 2)
	a.selectSection(sectionContacts)
	tester.Frame()
	requireSplitterCount(t, tester, 1)
	a.selectSection(sectionChats)
	tester.Frame()
	requireSplitterCount(t, tester, 2)
}
