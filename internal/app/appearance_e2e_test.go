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
