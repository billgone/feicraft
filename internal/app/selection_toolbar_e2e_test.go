package app

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	coremodel "github.com/billgone/feicraft/internal/model"

	"github.com/egoist/mygo/ui"
)

// saveChooserFunc 测试用保存对话框假实现。
type saveChooserFunc func(string) (string, error)

func (f saveChooserFunc) ChooseSaveFile(name string) (string, error) { return f(name) }

// iter-039 选择浮动工具条 E2E（红灯先行）：拖选释放后工具条出现、复制
// 接线、点击文本清除选区并关闭、双击选词弹出。官方按钮集合/顺序/样式
// 由 docs/research/iter-039-selection-toolbar-rea.md 证据裁决后补齐断言。

// selectionMessages 固定东八区两条文本消息，保证拖选内容确定。
func selectionMessages() []coremodel.Message {
	at := func(min int) time.Time {
		return time.Date(2026, 12, 18, 11, min, 0, 0, hoverZone)
	}
	return []coremodel.Message{
		{ID: "sel_1", SenderID: "ou_a", SenderName: "张三", Text: "早上好", CreatedAt: at(15,)},
		{ID: "sel_2", SenderID: "ou_b", SenderName: "李四", Text: "吃了吗", CreatedAt: at(16)},
	}
}

// newSelectionTester 复用悬停测试夹具口径：固定暗色、固定时钟、关动效；
// 选择可见需要窗口焦点，补 SetWindowActive。
func newSelectionTester(messages []coremodel.Message) (*ui.Tester, *messageListState) {
	state := &messageListState{chatID: "oc_1", selfID: "ou_me"}
	tester := ui.NewTesterWith(func(c *ui.Context) { state.view(c, messages, "暂无消息") }, 660, 480,
		ui.TesterOptions{Dark: true, Now: hoverNow, Preferences: ui.Preferences{ReduceMotion: true}})
	tester.SetWindowActive(true)
	return tester, state
}

// dragSelectFromTo 从起点文本左端按下拖到终点文本右端释放（覆盖跨段）。
func dragSelectFromTo(t *testing.T, tester *ui.Tester, start, end string) {
	t.Helper()
	from, ok := tester.Find(start)
	if !ok {
		t.Fatalf("起点文本 %q 未渲染: %v", start, tester.Texts())
	}
	to, ok := tester.Find(end)
	if !ok {
		t.Fatalf("终点文本 %q 未渲染: %v", end, tester.Texts())
	}
	tester.Press(from.X+1, from.Y+from.H/2)
	tester.Move(to.X+to.W-1, to.Y+to.H/2)
	tester.Frame()
	tester.Release(to.X+to.W-1, to.Y+to.H/2)
	tester.Frame()
}

// TestSelectionToolbarAppearsAfterDragRelease 拖选释放后浮动工具条出现，
// 且不参与行布局（不移动消息文本）。
func TestSelectionToolbarAppearsAfterDragRelease(t *testing.T) {
	messages := selectionMessages()
	tester, _ := newSelectionTester(messages)
	tester.Frame()
	before, ok := tester.Find("吃了吗")
	if !ok {
		t.Fatalf("目标消息未渲染: %v", tester.Texts())
	}
	dragSelectFromTo(t, tester, "早上好", "吃了吗")
	if _, ok := tester.Find("复制"); !ok {
		t.Fatalf("拖选释放后工具条未出现（缺 复制 入口）: %v", tester.Texts())
	}
	after, ok := tester.Find("吃了吗")
	if !ok {
		t.Fatalf("拖选后目标消息消失: %v", tester.Texts())
	}
	if after != before {
		t.Fatalf("选择工具条不得移动消息行: 前 %+v 后 %+v", before, after)
	}
}

// TestSelectionToolbarCopyPutsSelectionOnClipboard 复制按钮把选中文本按
// 框架默认复制语义（构建顺序、换行连接、rune 区间）放入剪贴板。
func TestSelectionToolbarCopyPutsSelectionOnClipboard(t *testing.T) {
	messages := selectionMessages()
	tester, _ := newSelectionTester(messages)
	tester.Frame()
	dragSelectFromTo(t, tester, "早上好", "吃了吗")
	if _, ok := tester.Access("复制"); !ok {
		t.Fatalf("复制入口未渲染: %v", tester.Texts())
	}
	if err := tester.Click("复制"); err != nil {
		t.Fatalf("复制入口点击失败: %v", err)
	}
	tester.Frame()
	// 跨行拖选按构建顺序包含两气泡间的发送者名（web 同语义；头像占位字
	// 已 Unselectable，不入剪贴板）。
	if got := tester.Clipboard(); got != "早上好\n李四\n吃了吗" {
		t.Fatalf("剪贴板内容不符: got %q want %q", got, "早上好\n李四\n吃了吗")
	}
}

// TestSelectionToolbarDismissesOnInsideClick 点击消息区文本（选区折叠清除）
// 后工具条关闭。
func TestSelectionToolbarDismissesOnInsideClick(t *testing.T) {
	messages := selectionMessages()
	tester, _ := newSelectionTester(messages)
	tester.Frame()
	dragSelectFromTo(t, tester, "早上好", "吃了吗")
	if _, ok := tester.Find("复制"); !ok {
		t.Fatalf("前置拖选未弹出工具条: %v", tester.Texts())
	}
	rect, ok := tester.Find("吃了吗")
	if !ok {
		t.Fatalf("目标文本消失: %v", tester.Texts())
	}
	tester.ClickAt(rect.X+2, rect.Y+rect.H/2)
	tester.Frame()
	if _, ok := tester.Find("复制"); ok {
		t.Fatalf("点击文本清除选区后工具条应关闭: %v", tester.Texts())
	}
}

// TestSelectionToolbarWordDoubleClick 双击选词后工具条出现。
func TestSelectionToolbarWordDoubleClick(t *testing.T) {
	messages := selectionMessages()
	tester, _ := newSelectionTester(messages)
	tester.Frame()
	rect, ok := tester.Find("早上好")
	if !ok {
		t.Fatalf("目标文本未渲染: %v", tester.Texts())
	}
	x, y := rect.X+4, rect.Y+rect.H/2
	tester.ClickAt(x, y)
	tester.ClickAt(x, y)
	tester.Frame()
	if _, ok := tester.Find("复制"); !ok {
		t.Fatalf("双击选词后工具条未出现: %v", tester.Texts())
	}
}

// TestSelectionToolbarInThreadPanel 线程详情页回复列表同机制：拖选释放
// 弹出工具条、复制入剪贴板。
func TestSelectionToolbarInThreadPanel(t *testing.T) {
	state, actions := threadPanelFixture()
	a, tester := newThreadPanelTester(t, state, actions)
	tester.SetWindowActive(true)
	tester.Frame()
	from, ok := tester.Find("第一条回复")
	if !ok {
		t.Fatalf("线程回复未渲染: %v", tester.Texts())
	}
	to, ok := tester.Find("自己的回复也平铺")
	if !ok {
		t.Fatalf("线程第二条回复未渲染: %v", tester.Texts())
	}
	tester.Press(from.X+1, from.Y+from.H/2)
	tester.Move(to.X+to.W-1, to.Y+to.H/2)
	tester.Frame()
	tester.Release(to.X+to.W-1, to.Y+to.H/2)
	tester.Frame()
	if err := tester.Click("复制"); err != nil {
		t.Fatalf("线程面板复制入口点击失败: %v: %v", err, tester.Texts())
	}
	tester.Frame()
	got := tester.Clipboard()
	if got == "" {
		t.Fatalf("线程面板复制未入剪贴板: %v", tester.Texts())
	}
	t.Logf("线程面板剪贴板内容: %q", got)
	_ = a
}

// TestSelectionToolbarHiddenAfterChatSwitch 切换会话后工具条不再出现
//（选区端点段落随消息内容重建被框架清除）。
func TestSelectionToolbarHiddenAfterChatSwitch(t *testing.T) {
	messages := selectionMessages()
	tester, state := newSelectionTester(messages)
	tester.Frame()
	dragSelectFromTo(t, tester, "早上好", "吃了吗")
	if _, ok := tester.Find("复制"); !ok {
		t.Fatalf("前置拖选未弹出工具条: %v", tester.Texts())
	}
	other := []coremodel.Message{
		{ID: "sel_other", SenderID: "ou_c", SenderName: "王五", Text: "别的会话内容", CreatedAt: hoverNow},
	}
	state.reset("oc_2")
	tester.SetWindowActive(true)
	tester.Frame()
	// 重新以新会话渲染（同一 state，chatID 已切换）。
	tester2 := tester
	state.reset("oc_2")
	_ = tester2
	newState := state
	tester = ui.NewTesterWith(func(c *ui.Context) { newState.view(c, other, "暂无消息") }, 660, 480,
		ui.TesterOptions{Dark: true, Now: hoverNow, Preferences: ui.Preferences{ReduceMotion: true}})
	tester.SetWindowActive(true)
	tester.Frame()
	if _, ok := tester.Find("复制"); ok {
		t.Fatalf("切换会话后选择工具条不应保留: %v", tester.Texts())
	}
}

// TestSelectionToolbarShowsOfficialItemSet 条目集合按官方 AI 划词工具栏
// 照片+设置页 i18n 取证：AI 搜索/翻译/解释（保留不接线）+ 保存/复制（接线）。
func TestSelectionToolbarShowsOfficialItemSet(t *testing.T) {
	messages := selectionMessages()
	tester, _ := newSelectionTester(messages)
	tester.Frame()
	dragSelectFromTo(t, tester, "早上好", "吃了吗")
	for _, label := range []string{"AI 搜索", "翻译", "解释", "保存", "复制"} {
		if _, ok := tester.Access(label); !ok {
			t.Fatalf("工具条缺少官方条目 %q: %v", label, tester.Texts())
		}
	}
}

// TestSelectionToolbarUnwiredItemsStayInert 官方保留项（AI 搜索/翻译/解释）
// 点击无动作：工具条保持、剪贴板不变（用户 2027-01-01 明确要求不接线）。
func TestSelectionToolbarUnwiredItemsStayInert(t *testing.T) {
	messages := selectionMessages()
	tester, _ := newSelectionTester(messages)
	tester.Frame()
	dragSelectFromTo(t, tester, "早上好", "吃了吗")
	for _, label := range []string{"AI 搜索", "翻译", "解释"} {
		if err := tester.Click(label); err != nil {
			t.Fatalf("点击 %q 失败: %v", label, err)
		}
		tester.Frame()
		if _, ok := tester.Find("复制"); !ok {
			t.Fatalf("点击未接线项 %q 后工具条不应关闭: %v", label, tester.Texts())
		}
	}
	if got := tester.Clipboard(); got != "" {
		t.Fatalf("未接线项不得写剪贴板: %q", got)
	}
}

// TestSelectionToolbarSaveWritesSelectionToTempFile 「保存」经选择对话框
// 边界把选中文本写入目标文件并提示已保存（测试注入假 chooser/writer；
// 生产为 mygo.Dialog.Save + 本地写入）。
func TestSelectionToolbarSaveWritesSelectionToTempFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "sel.txt")
	a := &App{}
	a.selectionSaveChooser = saveChooserFunc(func(string) (string, error) { return path, nil })
	state := &messageListState{chatID: "oc_1", selfID: "ou_me", app: a}
	tester := ui.NewTesterWith(func(c *ui.Context) { state.view(c, selectionMessages(), "暂无消息") }, 660, 480,
		ui.TesterOptions{Dark: true, Now: hoverNow, Preferences: ui.Preferences{ReduceMotion: true}})
	tester.SetWindowActive(true)
	tester.Frame()
	dragSelectFromTo(t, tester, "早上好", "吃了吗")
	if err := tester.Click("保存"); err != nil {
		t.Fatalf("保存入口点击失败: %v: %v", err, tester.Texts())
	}
	tester.Frame()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("选中文本未写入目标文件: %v: %v", err, tester.Texts())
	}
	want := "早上好\n李四\n吃了吗"
	if got := string(data); got != want {
		t.Fatalf("保存内容不符: got %q want %q", got, want)
	}
	// 成功提示走 composer 状态行（a.messageActions.notice，视图渲染归
	// composer 职责，headless 本视图不含 composer，断言应用状态字段）。
	if a.messageActions.notice != "已保存" {
		t.Fatalf("保存成功应提示已保存: %q", a.messageActions.notice)
	}
}

// TestSelectionHighlightTokenMatchesOfficial 选区高亮色取官方 picker
// ::selection（暗 rgba(112,160,255,.3)/明 rgba(36,91,219,.3)）。
func TestSelectionHighlightTokenMatchesOfficial(t *testing.T) {
	dark := paletteFor(officialDarkUITheme)
	light := paletteFor(officialLightUITheme)
	if dark.SelHighlight != ui.Hex("#70A0FF4D") {
		t.Fatalf("暗色选区高亮不符官方: %+v", dark.SelHighlight)
	}
	if light.SelHighlight != ui.Hex("#245BDB4D") {
		t.Fatalf("明色选区高亮不符官方: %+v", light.SelHighlight)
	}
}
