package app

import (
	"sort"
	"testing"

	"github.com/egoist/mygo/ui"
	uimodel "github.com/billgone/feicraft/internal/ui/model"
)

func TestEmojiPanelNamesPreferredUniqueAndSorted(t *testing.T) {
	names := emojiPanelNames()
	if len(names) != len(emojiAtlas.coords) {
		t.Fatalf("面板表情数 = %d，雪碧图坐标数 = %d", len(names), len(emojiAtlas.coords))
	}
	if len(names) < 2 || names[0] != "OK" || names[1] != "笑哭" {
		t.Fatalf("常用表情顺序不符: %v", names[:min(8, len(names))])
	}
	seen := map[string]bool{}
	preferredNames := map[string]bool{}
	for _, name := range []string{"OK", "笑哭", "微笑", "赞", "玫瑰", "爱心", "呲牙", "大笑", "偷笑", "调皮", "可爱", "加油", "胜利", "握手", "抱拳", "谢谢"} {
		preferredNames[name] = true
	}
	split := 0
	for split < len(names) && preferredNames[names[split]] {
		split++
	}
	for _, name := range names {
		if seen[name] {
			t.Fatalf("表情重复: %q", name)
		}
		seen[name] = true
	}
	rest := names[split:]
	if !sort.StringsAreSorted(rest) {
		t.Fatalf("非常用表情未按名称排序: %v", rest[:min(8, len(rest))])
	}
}

func TestViewEmojiPanelInsertAndDismiss(t *testing.T) {
	controller := uimodel.NewController(uimodel.ControllerConfig{})
	defer controller.Close()
	if err := controller.SetDraft("原文"); err != nil {
		t.Fatal(err)
	}
	a := &App{controller: controller, emojiPanelOpen: true}
	state := nativeState{draft: "原文"}
	tester := ui.NewTesterWith(func(c *ui.Context) {
		ui.Column(c).Fill().Children(func() { a.viewEmojiPanel(c, state) })
	}, 900, 700, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	tester.SetDark(true)
	tester.Frame()
	for _, label := range []string{"表情选择器", "选择表情", "笑哭"} {
		if _, ok := tester.Access(label); !ok {
			t.Fatalf("表情面板缺少 %q: %v", label, tester.Texts())
		}
	}
	if err := tester.Click("笑哭"); err != nil {
		t.Fatal(err)
	}
	gotState := controller.State()
	if gotState.Draft != "\uFFFC原文" {
		t.Fatalf("插入表情后的草稿 = %q", gotState.Draft)
	}
	if len(gotState.DraftModel.Entities) != 1 || gotState.DraftModel.Entities[0].Key != emojiReactionKey("笑哭") {
		t.Fatalf("插入表情实体 = %#v", gotState.DraftModel.Entities)
	}
	if a.emojiPanelOpen {
		t.Fatal("插入表情后面板应关闭")
	}

	// 关闭状态不创建 Overlay；再次打开后点击卡外背景关闭。
	a.emojiPanelOpen = false
	tester.Frame()
	a.emojiPanelOpen = true
	tester.Frame()
	if err := tester.Click("表情面板背景"); err != nil {
		t.Fatal(err)
	}
	if a.emojiPanelOpen {
		t.Fatal("点击面板背景应关闭")
	}
}

func TestEmojiPanelItemUnknownAndComposerMixedInput(t *testing.T) {
	a := &App{}
	tester := ui.NewTesterWith(func(c *ui.Context) {
		a.emojiPanelItem(c, nativeState{}, "不存在的表情xyz")
		renderComposerInput(c, "文本[笑哭]与[OK]混排", composerCompose{})
	}, 420, 100, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	tester.Frame()
	if tester.HasText("不存在的表情xyz") {
		t.Fatal("未收录表情不应伪造面板项")
	}
	for _, text := range []string{"文本", "与", "混排"} {
		if !tester.HasText(text) {
			t.Fatalf("混排输入框缺少文本段 %q: %v", text, tester.Texts())
		}
	}
}
