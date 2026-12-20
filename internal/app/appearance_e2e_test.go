package app

import (
	"context"
	"image"
	"os"
	"testing"
	"time"

	coremodel "github.com/qiangyt/FeiCraft/internal/model"
	uimodel "github.com/qiangyt/FeiCraft/internal/ui/model"

	"github.com/egoist/mygo/ui"
)

// T-B 外观主题系统 E2E（ui.Tester headless，确定性：SetDark 驱动系统暗色、
// 固定时钟、无固定等待）。设计见 docs/design/iter-008-brand-logo-and-icons.md §9。

// pixelAt 读取渲染图一个像素的 8bit RGB（headless 软渲染确定性）。
func pixelAt(t *testing.T, img image.Image, x, y int) (uint8, uint8, uint8) {
	t.Helper()
	if img == nil {
		t.Fatal("渲染图为 nil")
	}
	r, g, b, a := img.At(x, y).RGBA()
	if a>>8 != 255 {
		t.Fatalf("像素 (%d,%d) 非不透明: a=%d", x, y, a>>8)
	}
	return uint8(r >> 8), uint8(g >> 8), uint8(b >> 8)
}

// assertNavPixel 断言导航列背景像素与指定令牌表一致（导航列 x<195，取
// (5,300) 纯底色区）。
func assertNavPixel(t *testing.T, tester *ui.Tester, pal palette) {
	t.Helper()
	tester.Frame()
	img := tester.Image()
	if img == nil {
		t.Fatal("导航列渲染失败")
	}
	r, g, b := pixelAt(t, img, 5, 300)
	want := pal.BgNav
	if r != want.R || g != want.G || b != want.B {
		t.Fatalf("导航列底色像素 = #%02X%02X%02X，want %v", r, g, b, want)
	}
}

// appearanceStateText 从隐藏状态行取生效外观标记。
func appearanceStateText(t *testing.T, tester *ui.Tester) string {
	t.Helper()
	for _, text := range tester.Texts() {
		if text == "appearance-dark" || text == "appearance-light" {
			return text
		}
	}
	t.Fatalf("缺少 appearance-state 隐藏状态文本: %v", tester.Texts())
	return ""
}

// newAppearanceTester 以默认（浅色）系统外观挂载主窗口视图。
func newAppearanceTester(t *testing.T, a *App) *ui.Tester {
	t.Helper()
	return ui.NewTesterWith(a.NativeView(), 960, 640, ui.TesterOptions{
		Now:         bubbleNow,
		Preferences: ui.Preferences{ReduceMotion: true},
	})
}

// TestAppearanceE2EFollowsSystemAndOverrides 状态机全链路：默认跟随系统
// （Tester 默认浅色系统）→ 系统切暗色自动跟随 → 面板选深色为强制覆盖 →
// 系统回浅色仍保持深色 → 选浅色回到浅色。
func TestAppearanceE2EFollowsSystemAndOverrides(t *testing.T) {
	dir := t.TempDir()
	a, err := New(Config{})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Controller().Close()
	a.setAppearanceDir(dir)
	tester := newAppearanceTester(t, a)
	tester.Frame()

	// 默认跟随系统 + Tester 默认浅色系统 → 生效浅色（导航底=明表）。
	if got := appearanceStateText(t, tester); got != "appearance-light" {
		t.Fatalf("默认跟随系统应为浅色: %q", got)
	}
	assertNavPixel(t, tester, lightPalette)

	// 系统切暗色：跟随系统自动重估为暗色（mygo themeChanged 推送 + 每帧重估）。
	tester.SetDark(true)
	if got := appearanceStateText(t, tester); got != "appearance-dark" {
		t.Fatalf("系统切暗色后应自动跟随为暗色: %q", got)
	}
	assertNavPixel(t, tester, darkPalette)
	if got := a.Appearance(); got != AppearanceSystem {
		t.Fatalf("跟随系统态不改变设置: %v，want system", got)
	}

	// 打开外观面板，选择"深色"：立即生效并持久化为强制覆盖。
	if err := tester.Click("外观设置"); err != nil {
		t.Fatalf("外观设置入口应可点: %v", err)
	}
	tester.Frame()
	for _, want := range []string{"跟随系统", "浅色", "深色"} {
		if !tester.HasText(want) {
			t.Fatalf("外观面板缺少选项 %q: %v", want, tester.Texts())
		}
	}
	if err := tester.Click("深色"); err != nil {
		t.Fatalf("深色选项应可点: %v", err)
	}
	tester.Frame()
	if got := a.Appearance(); got != AppearanceDark {
		t.Fatalf("点选深色后设置 = %v，want dark", got)
	}
	if got := appearanceStateText(t, tester); got != "appearance-dark" {
		t.Fatalf("强制深色未生效: %q", got)
	}
	assertNavPixel(t, tester, darkPalette)

	// 系统回浅色：强制深色覆盖系统。
	tester.SetDark(false)
	if got := appearanceStateText(t, tester); got != "appearance-dark" {
		t.Fatalf("系统回浅色后强制深色应保持: %q", got)
	}
	assertNavPixel(t, tester, darkPalette)

	// 持久化落盘：appearance.json 已写出。
	if _, err := os.Stat(appearanceStatePath(dir)); err != nil {
		t.Fatalf("外观设置未持久化: %v", err)
	}

	// 切换到"浅色"：立即生效。
	if err := tester.Click("浅色"); err != nil {
		t.Fatalf("浅色选项应可点: %v", err)
	}
	tester.Frame()
	if got := a.Appearance(); got != AppearanceLight {
		t.Fatalf("点选浅色后设置 = %v，want light", got)
	}
	if got := appearanceStateText(t, tester); got != "appearance-light" {
		t.Fatalf("强制浅色未生效: %q", got)
	}
	assertNavPixel(t, tester, lightPalette)
}

// TestAppearanceE2EPersistsAcrossRestart 设置在"重启"（新 App 实例加载同
// 目录）后恢复，并以隐藏状态文本与像素核对生效主题。
func TestAppearanceE2EPersistsAcrossRestart(t *testing.T) {
	dir := t.TempDir()
	a, err := New(Config{})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Controller().Close()
	a.setAppearanceDir(dir)
	a.setAppearance(AppearanceLight)

	// 重启语义：新实例从同一目录恢复；Tester 以暗色系统启动。
	b, err := New(Config{})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Controller().Close()
	b.loadAppearanceState(dir)
	if got := b.Appearance(); got != AppearanceLight {
		t.Fatalf("重启后未恢复外观设置: %v，want light", got)
	}
	tester := ui.NewTesterWith(b.NativeView(), 960, 640, ui.TesterOptions{
		Dark:        true,
		Now:         bubbleNow,
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tester.Frame()
	if got := appearanceStateText(t, tester); got != "appearance-light" {
		t.Fatalf("暗色系统下强制浅色未生效: %q", got)
	}
	assertNavPixel(t, tester, lightPalette)
}

// navActiveRowPixelCount 统计导航激活行（"消息"行）区域内等于指定颜色
// （每通道 ±tol 6）的像素数。官方深色与品牌深色在该行底色不同（§8.2 旧值
// #535B62 vs 品牌蓝灰 #40577A），以此像素抽查区分两表生效（无文字标签的
// 行底色，与已读单勾同一像素断言策略）。取"消息"文字所在整行：激活行高
// 32、文字垂直居中，文字 rect 上下各扩 8px 覆盖行内空白。
func navActiveRowPixelCount(t *testing.T, tester *ui.Tester, color ui.Color) int {
	t.Helper()
	text, ok := tester.Find("消息")
	if !ok {
		t.Fatalf("导航激活行文字未渲染: %v", tester.Texts())
	}
	img := tester.Image()
	if img == nil {
		t.Fatal("导航激活行渲染失败")
	}
	region := ui.Rect{X: 8, Y: text.Y - 8, W: NavWidth - 16, H: text.H + 16}
	return countPixelsOfColor(img, region, color, 6)
}

// assertNavActiveRowIs 断言导航激活行底色为指定令牌表的 BgNavActive。
func assertNavActiveRowIs(t *testing.T, tester *ui.Tester, p palette) {
	t.Helper()
	if n := navActiveRowPixelCount(t, tester, p.BgNavActive); n < 100 {
		t.Fatalf("导航激活行底色不是 %v（匹配像素 = %d）", p.BgNavActive, n)
	}
}

// assertNavActiveRowIsNot 断言导航激活行底色不是指定令牌表的 BgNavActive
// （两色在 tol 6 下互斥，含抗锯齿混色亦不可能误配，见
// TestAppearanceE2EOfficialDarkOption 注）。
func assertNavActiveRowIsNot(t *testing.T, tester *ui.Tester, p palette) {
	t.Helper()
	if n := navActiveRowPixelCount(t, tester, p.BgNavActive); n != 0 {
		t.Fatalf("导航激活行底色不应为 %v（匹配像素 = %d）", p.BgNavActive, n)
	}
}

// assertOptionHighlight 断言外观面板选项行的选中高亮：选中行底 BgSelected
// （行内右端空白区命中，避开左侧单选点与文案；tester.Find 返回整行元素
// 矩形），未选中行同区域无 BgSelected（行底为面板 BgComposer，与 BgSelected
// 每通道差异远超 tol）。当前项高亮样式与 T-B 三态面板一致（§10 不改样式）。
func assertOptionHighlight(t *testing.T, tester *ui.Tester, label string, want bool) {
	t.Helper()
	row, ok := tester.Find(label)
	if !ok {
		t.Fatalf("外观选项 %q 未渲染: %v", label, tester.Texts())
	}
	img := tester.Image()
	if img == nil {
		t.Fatal("外观面板渲染失败")
	}
	region := ui.Rect{X: row.X + row.W - 40, Y: row.Y + 6, W: 30, H: row.H - 12}
	n := countPixelsOfColor(img, region, darkPalette.BgSelected, 6)
	if want && n < 20 {
		t.Fatalf("外观选项 %q 应为选中高亮（BgSelected 匹配像素 = %d）", label, n)
	}
	if !want && n != 0 {
		t.Fatalf("外观选项 %q 不应有选中高亮（BgSelected 匹配像素 = %d）", label, n)
	}
}

// TestAppearanceE2EOfficialDarkOption 第四主题"官方深色"（§10）：面板四行
// 渲染与高亮样式不变；点"官方深色"立即生效为官方复刻深色表（导航激活行
// 官方旧值 #535B62，非品牌蓝灰）+ appearance.json 落盘；"重启"（新 App 加
// 载同目录）恢复官方深色；切回"深色"回到品牌深色表（既有三态回归不破）。
//
// 两表互斥性：激活行候选色 #535B62 与 #40577A 在 R/B 通道差 19/24（>tol 6）；
// 区域内文字（#EBEBEB）/图标（#B2B5B9）与两底色的抗锯齿混色均不可能同时
// 落入对方 RGB 包络（B 通道 98/122 有间隙），像素抽查确定。
func TestAppearanceE2EOfficialDarkOption(t *testing.T) {
	dir := t.TempDir()
	a, err := New(Config{})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Controller().Close()
	a.setAppearanceDir(dir)
	tester := ui.NewTesterWith(a.NativeView(), 960, 640, ui.TesterOptions{
		Dark:        true,
		Now:         bubbleNow,
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tester.Frame()
	// 基线：暗色系统 + 跟随系统 → 品牌深色表。
	if got := appearanceStateText(t, tester); got != "appearance-dark" {
		t.Fatalf("暗色系统下跟随系统应为暗色: %q", got)
	}
	assertNavActiveRowIs(t, tester, darkPalette)

	// 面板四行渲染；当前项（跟随系统）高亮，其余不高亮。
	if err := tester.Click("外观设置"); err != nil {
		t.Fatalf("外观设置入口应可点: %v", err)
	}
	tester.Frame()
	for _, want := range []string{"跟随系统", "浅色", "深色", "官方深色"} {
		if !tester.HasText(want) {
			t.Fatalf("外观面板缺少选项 %q: %v", want, tester.Texts())
		}
	}
	assertOptionHighlight(t, tester, "跟随系统", true)
	assertOptionHighlight(t, tester, "官方深色", false)

	// 点"官方深色"：立即生效官方复刻深色表并持久化。
	if err := tester.Click("官方深色"); err != nil {
		t.Fatalf("官方深色选项应可点: %v", err)
	}
	tester.Frame()
	if got := a.Appearance(); got != AppearanceOfficial {
		t.Fatalf("点选官方深色后设置 = %v，want official", got)
	}
	if got := appearanceStateText(t, tester); got != "appearance-dark" {
		t.Fatalf("官方深色应为暗色生效外观: %q", got)
	}
	assertNavActiveRowIs(t, tester, officialPalette)
	assertNavActiveRowIsNot(t, tester, darkPalette)
	assertOptionHighlight(t, tester, "官方深色", true)
	assertOptionHighlight(t, tester, "深色", false)
	if _, err := os.Stat(appearanceStatePath(dir)); err != nil {
		t.Fatalf("官方深色设置未持久化: %v", err)
	}

	// 重启语义：新实例从同一目录恢复官方深色（暗色系统下）。
	b, err := New(Config{})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Controller().Close()
	b.loadAppearanceState(dir)
	if got := b.Appearance(); got != AppearanceOfficial {
		t.Fatalf("重启后未恢复官方深色: %v，want official", got)
	}
	restarted := ui.NewTesterWith(b.NativeView(), 960, 640, ui.TesterOptions{
		Dark:        true,
		Now:         bubbleNow,
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	restarted.Frame()
	if got := appearanceStateText(t, restarted); got != "appearance-dark" {
		t.Fatalf("重启后官方深色未生效: %q", got)
	}
	assertNavActiveRowIs(t, restarted, officialPalette)
	assertNavActiveRowIsNot(t, restarted, darkPalette)

	// 切回"深色"：品牌深色表回归（官方深色不污染既有三态）。
	if err := restarted.Click("外观设置"); err != nil {
		t.Fatalf("重启后外观设置入口应可点: %v", err)
	}
	restarted.Frame()
	if err := restarted.Click("深色"); err != nil {
		t.Fatalf("深色选项应可点: %v", err)
	}
	restarted.Frame()
	if got := b.Appearance(); got != AppearanceDark {
		t.Fatalf("点选深色后设置 = %v，want dark", got)
	}
	assertNavActiveRowIs(t, restarted, darkPalette)
	assertNavActiveRowIsNot(t, restarted, officialPalette)
}

// TestAppearanceSwitchRendersKeyComponents 切主题后关键组件渲染冒烟：
// 消息流/会话列表在明暗两态下都渲染出图文（无布局回归）。
func TestAppearanceSwitchRendersKeyComponents(t *testing.T) {
	client := &messageListClient{messages: make(chan coremodel.Message, 8), state: coremodel.Disconnected}
	controller := uimodel.NewController(uimodel.ControllerConfig{
		Authenticator: messageListAuth{},
		NewClient:     func(coremodel.SessionData) (uimodel.Client, error) { return client, nil },
	})
	t.Cleanup(func() { _ = controller.Close() })
	if err := controller.LoginWith(context.Background(), func(context.Context) (coremodel.SessionData, error) {
		return coremodel.SessionData{User: coremodel.User{ID: "ou_me", Name: "我"}, AppKey: "test-app", WebAppID: "161471", DeviceID: "test-device"}, nil
	}); err != nil {
		t.Fatal(err)
	}
	a, err := NewWithController(Config{}, controller)
	if err != nil {
		t.Fatal(err)
	}
	tester := ui.NewTesterWith(a.NativeView(), 960, 640, ui.TesterOptions{
		Now:         bubbleNow,
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tester.Frame()
	if err := tester.Click("连接"); err != nil {
		t.Fatal(err)
	}
	client.messages <- coremodel.Message{ID: "om_1", ChatID: "oc_group", SenderID: "ou_a", SenderName: "研发群", Text: "今天要发版", Position: 1, ChatType: coremodel.ChatTypeGroup, CreatedAt: bubbleNow.Add(-time.Hour)}
	waitRenderState(t, tester, func() bool { return len(a.Controller().State().Chats) >= 1 })

	// 暗色态（强制）渲染出会话与消息文本。
	if err := tester.Click("外观设置"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if err := tester.Click("深色"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if !tester.HasText("今天要发版") {
		t.Fatalf("暗色态消息文本缺失: %v", tester.Texts())
	}
	assertNavPixel(t, tester, darkPalette)

	// 切浅色：同样渲染出消息文本，导航底换明表。
	if err := tester.Click("浅色"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if !tester.HasText("今天要发版") {
		t.Fatalf("明色态消息文本缺失: %v", tester.Texts())
	}
	assertNavPixel(t, tester, lightPalette)
}
