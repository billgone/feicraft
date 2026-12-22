package app

import (
	"os"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// 整体缩放——官方九档状态机、每帧 SetZoom 接线、Ctrl+=/-/0 快捷键、
// 持久化（重启恢复）与 iter-015 缩放挡位指示器（3 秒自动隐藏、边界刷新、
// 居中、尺寸、五主题配色）。

// TestZoomStepLevelsAndClamp 表驱动官方九档步进与越界截断。
func TestZoomStepLevelsAndClamp(t *testing.T) {
	// 官方默认档位表：70/80/90/100/110/125/150/175/200（百分比）。
	wantLevels := []float32{0.7, 0.8, 0.9, 1.0, 1.1, 1.25, 1.5, 1.75, 2.0}
	if len(zoomLevels) != len(wantLevels) {
		t.Fatalf("zoomLevels 数量 = %d，官方档位应为 %d: %v", len(zoomLevels), len(wantLevels), zoomLevels)
	}
	for i, want := range wantLevels {
		if zoomLevels[i] != want {
			t.Fatalf("zoomLevels[%d] = %g，官方档位应为 %g", i, zoomLevels[i], want)
		}
	}
	cases := []struct {
		current float32
		dir     int
		want    float32
	}{
		{1.0, 1, 1.1},   // 放大一档
		{1.0, -1, 0.9},  // 缩小一档
		{1.1, 1, 1.25},  // 中段跳档
		{1.25, 1, 1.5},  // 中段跳档
		{1.5, 1, 1.75},  // 中段跳档
		{1.75, 1, 2.0},  // 到顶
		{2.0, 1, 2.0},   // 顶端越界截断
		{0.9, -1, 0.8},  // 中段缩小
		{0.8, -1, 0.7},  // 到底
		{0.7, -1, 0.7},  // 底端越界截断
		{0.7, 1, 0.8},   // 底档放大
		{1.25, -1, 1.1},
		{1.05, 1, 1.1}, // 非档位值向上吸附
		{1.05, -1, 1.0},
	}
	for _, tc := range cases {
		if got := zoomStep(tc.current, tc.dir); got != tc.want {
			t.Fatalf("zoomStep(%g, %d) = %g，want %g", tc.current, tc.dir, got, tc.want)
		}
	}
	if got := clampZoom(4); got != 2.0 {
		t.Fatalf("clampZoom(4) = %g，want 2.0（官方末档）", got)
	}
	if got := clampZoom(0.1); got != 0.7 {
		t.Fatalf("clampZoom(0.1) = %g，want 0.7（官方首档）", got)
	}
}

// TestZoomStatePersistsAndRestores 缩放状态写盘并在"重启"（新 App 实例
// 加载同一目录）后恢复；损坏文件回退 100%。
func TestZoomStatePersistsAndRestores(t *testing.T) {
	dir := t.TempDir()
	a, err := New(Config{})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Controller().Close()
	a.setZoomDir(dir)
	a.setZoom(1.25)
	if got := a.Zoom(); got != 1.25 {
		t.Fatalf("setZoom 后 Zoom() = %g，want 1.25", got)
	}
	// 重启语义：新实例从同一目录恢复。
	b, err := New(Config{})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Controller().Close()
	b.loadZoomState(dir)
	if got := b.Zoom(); got != 1.25 {
		t.Fatalf("重启后未恢复缩放: %g，want 1.25", got)
	}
	// 越界持久值截断回官方末档 200%。
	if err := writeZoomFile(dir, 4); err != nil {
		t.Fatal(err)
	}
	c, err := New(Config{})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Controller().Close()
	c.loadZoomState(dir)
	if got := c.Zoom(); got != 2.0 {
		t.Fatalf("越界持久值应截断到 2.0: %g", got)
	}
	// 损坏文件回退 100%。
	if err := writeZoomFileRaw(dir, "{not-json"); err != nil {
		t.Fatal(err)
	}
	d, err := New(Config{})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Controller().Close()
	d.loadZoomState(dir)
	if got := d.Zoom(); got != 1 {
		t.Fatalf("损坏缩放文件应回退 100%%: %g", got)
	}
	// 启动恢复档位不显示缩放指示（仅快捷键触发）。
	tester := newIter006Tester(t, b)
	tester.Frame()
	if _, ok := tester.Find("缩放指示"); ok {
		t.Fatalf("启动恢复缩放不应显示指示: %v", tester.Texts())
	}
}

// TestZoomWithoutDirDoesNotPersist 断言空 zoomDir（headless 测试或用户目录
// 不可用）时 setZoom 只改内存状态，不向任何目录写出 zoom 状态文件。
func TestZoomWithoutDirDoesNotPersist(t *testing.T) {
	dir := t.TempDir()
	a, err := New(Config{})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Controller().Close()
	if a.Zoom() != 1 {
		t.Fatalf("初始缩放应为 100%%: %g", a.Zoom())
	}
	a.setZoom(1.25) // zoomDir 为空：不落盘，仅状态。
	if got := a.Zoom(); got != 1.25 {
		t.Fatalf("setZoom 后 Zoom() = %g，want 1.25", got)
	}
	// 预期持久化路径不得出现状态文件。
	if _, err := os.Stat(zoomStatePath(dir)); !os.IsNotExist(err) {
		t.Fatalf("空 zoomDir 不应写出缩放状态文件: %v", err)
	}
	// 临时目录整体保持为空（不得有 zoom.json 或其临时文件）。
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		names := make([]string, 0, len(entries))
		for _, entry := range entries {
			names = append(names, entry.Name())
		}
		t.Fatalf("空 zoomDir 场景向临时目录写出了文件: %v", names)
	}
}

// TestViewAppliesZoomAndShortcuts 断言根视图每帧应用 zoom，且 Ctrl+=/-/0
// 快捷键按官方九档步进与重置。Find 返回窗口 DIPs 坐标，随 zoom 等比放大，
// 因此用相对比例断言（内容坐标不依赖具体布局常数）。
func TestViewAppliesZoomAndShortcuts(t *testing.T) {
	a, err := New(Config{})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Controller().Close()
	a.setZoom(1.25) // zoomDir 为空：不落盘，仅状态。
	tester := newIter006Tester(t, a)
	tester.Frame()
	base, ok := tester.Find("新建")
	if !ok {
		t.Fatalf("缺少新建按钮: %v", tester.Texts())
	}
	// Ctrl+= 放大一档：1.25 → 1.5，坐标按 1.5/1.25 = 1.2 倍放大。
	tester.Key(ui.Ctrl, ui.KeyEqual)
	tester.Frame()
	tester.Frame() // 缩放变化后的重建帧在下一拍显示。
	if got := a.Zoom(); got != 1.5 {
		t.Fatalf("Ctrl+= 后 Zoom() = %g，want 1.5", got)
	}
	up, _ := tester.Find("新建")
	if up.Y < base.Y*1.15 || up.Y > base.Y*1.25 {
		t.Fatalf("1.25→1.5 后坐标未等比放大: base=%v up=%v", base, up)
	}
	// 继续放大到官方末档 2.0，再按截断保持 2.0。
	for _, want := range []float32{1.75, 2.0, 2.0} {
		tester.Key(ui.Ctrl, ui.KeyEqual)
		tester.Frame()
		tester.Frame()
		if got := a.Zoom(); got != want {
			t.Fatalf("Ctrl+= 后 Zoom() = %g，want %g", got, want)
		}
	}
	// Ctrl+0 重置 100%：坐标回到内容坐标（小于 1.25 时的坐标）。
	tester.Key(ui.Ctrl, ui.Key0)
	tester.Frame()
	tester.Frame()
	if got := a.Zoom(); got != 1 {
		t.Fatalf("Ctrl+0 后 Zoom() = %g，want 1", got)
	}
	reset, _ := tester.Find("新建")
	if reset.Y >= base.Y {
		t.Fatalf("重置后未回到 100%%: base=%v reset=%v", base, reset)
	}
	// Ctrl+- 缩小到官方首档 0.7：1 → 0.9 → 0.8 → 0.7；底端再按保持 0.7。
	for _, want := range []float32{0.9, 0.8, 0.7, 0.7} {
		tester.Key(ui.Ctrl, ui.KeyMinus)
		tester.Frame()
		tester.Frame()
		if got := a.Zoom(); got != want {
			t.Fatalf("Ctrl+- 后 Zoom() = %g，want %g", got, want)
		}
	}
	down, _ := tester.Find("新建")
	if down.Y >= reset.Y*0.95 {
		t.Fatalf("1→0.7 后坐标未等比缩小: reset=%v down=%v", reset, down)
	}
}

// TestZoomIndicatorLifecycle 断言缩放指示器显示/刷新/3 秒自动隐藏与文本。
func TestZoomIndicatorLifecycle(t *testing.T) {
	a, err := New(Config{})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Controller().Close()
	tester := newIter006Tester(t, a)
	tester.Frame()
	if _, ok := tester.Find("缩放指示"); ok {
		t.Fatalf("初始不应显示缩放指示: %v", tester.Texts())
	}
	if _, ok := tester.Find("110%"); ok {
		t.Fatalf("初始不应显示缩放百分比: %v", tester.Texts())
	}
	// Ctrl+= 1.0 → 1.1：指示可见，文本 110%，见底座与白字。
	tester.Key(ui.Ctrl, ui.KeyEqual)
	tester.Frame()
	tester.Frame()
	pill, ok := tester.Find("缩放指示")
	if !ok {
		t.Fatalf("Ctrl+= 后未显示缩放指示: %v", tester.Texts())
	}
	if _, ok := tester.Find("110%"); !ok {
		t.Fatalf("缩放指示文本应为 110%%: %v", tester.Texts())
	}
	if got := a.Zoom(); got != 1.1 {
		t.Fatalf("Zoom() = %g，want 1.1", got)
	}
	// 官方尺寸 96×48 随整体缩放 1.1 倍；居中于 960×640 窗口 (480,320)。
	if pill.W < 96*1.1-2 || pill.W > 96*1.1+2 || pill.H < 48*1.1-2 || pill.H > 48*1.1+2 {
		t.Fatalf("110%% 指示尺寸应≈%.1fx%.1f，实际 %v", 96*1.1, 48*1.1, pill)
	}
	cx, cy := pill.X+pill.W/2, pill.Y+pill.H/2
	if cx < 478 || cx > 482 || cy < 318 || cy > 322 {
		t.Fatalf("缩放指示未窗口居中: center=(%.1f,%.1f) pill=%v", cx, cy, pill)
	}
	img := tester.Image()
	r, g, b := pixelAt(t, img, int(pill.X)+6, int(cy))
	if r != 0x50 || g != 0x50 || b != 0x50 {
		t.Fatalf("暗色主题指示底色应 #505050，实际 #%02X%02X%02X", r, g, b)
	}
	if n := countPixelsOfColor(img, pill, ui.Hex("#FFFFFF"), 8); n < 5 {
		t.Fatalf("指示文本应有白色像素，实际 %d", n)
	}
	// 约 3 秒自动隐藏：2.9s 仍在，3.0s 后消失。
	tester.Advance(2900 * time.Millisecond)
	tester.Frame()
	if _, ok := tester.Find("缩放指示"); !ok {
		t.Fatalf("指示在 2.9s 时应仍可见: %v", tester.Texts())
	}
	tester.Advance(150 * time.Millisecond)
	tester.Frame()
	if _, ok := tester.Find("缩放指示"); ok {
		t.Fatalf("指示在 3s 后应自动隐藏: %v", tester.Texts())
	}
	if _, ok := tester.Find("110%"); ok {
		t.Fatalf("隐藏后不应残留百分比文本: %v", tester.Texts())
	}
	// 重复按键：文本刷新且计时重置（125% → 2s 后按到 150% → 再 2s 仍在 → 1.1s 后消失）。
	tester.Key(ui.Ctrl, ui.KeyEqual)
	tester.Frame()
	tester.Frame()
	if _, ok := tester.Find("125%"); !ok {
		t.Fatalf("第二次 Ctrl+= 应显示 125%%: %v", tester.Texts())
	}
	tester.Advance(2000 * time.Millisecond)
	tester.Frame()
	if _, ok := tester.Find("125%"); !ok {
		t.Fatalf("125%% 指示在 2s 时应仍可见: %v", tester.Texts())
	}
	tester.Key(ui.Ctrl, ui.KeyEqual)
	tester.Frame()
	tester.Frame()
	if _, ok := tester.Find("150%"); !ok {
		t.Fatalf("第三次 Ctrl+= 应刷新为 150%%: %v", tester.Texts())
	}
	tester.Advance(2000 * time.Millisecond)
	tester.Frame()
	if _, ok := tester.Find("150%"); !ok {
		t.Fatalf("刷新后计时未重置：2s 时仍应可见: %v", tester.Texts())
	}
	tester.Advance(1100 * time.Millisecond)
	tester.Frame()
	if _, ok := tester.Find("缩放指示"); ok {
		t.Fatalf("刷新后 3.1s 应隐藏: %v", tester.Texts())
	}
	// Ctrl+0 显示 100%。
	tester.Key(ui.Ctrl, ui.Key0)
	tester.Frame()
	tester.Frame()
	if _, ok := tester.Find("100%"); !ok {
		t.Fatalf("Ctrl+0 应显示 100%%: %v", tester.Texts())
	}
}

// TestZoomIndicatorBoundaryRefresh 断言首/末档越界重复按键仍显示当前挡位并刷新计时。
func TestZoomIndicatorBoundaryRefresh(t *testing.T) {
	a, err := New(Config{})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Controller().Close()
	a.setZoom(2.0)
	tester := newIter006Tester(t, a)
	tester.Frame()
	tester.Key(ui.Ctrl, ui.KeyEqual)
	tester.Frame()
	tester.Frame()
	if got := a.Zoom(); got != 2.0 {
		t.Fatalf("末档越界不应改变缩放: %g", got)
	}
	if _, ok := tester.Find("200%"); !ok {
		t.Fatalf("末档越界再按 Ctrl+= 应显示 200%%: %v", tester.Texts())
	}
	if _, ok := tester.Find("缩放指示"); !ok {
		t.Fatalf("末档越界应显示指示: %v", tester.Texts())
	}
	tester.Advance(3000 * time.Millisecond)
	tester.Frame()
	if _, ok := tester.Find("缩放指示"); ok {
		t.Fatalf("3s 后应隐藏: %v", tester.Texts())
	}
	// 首档越界 Ctrl+- 仍显示 70%。
	a.setZoom(0.7)
	tester.Frame()
	tester.Key(ui.Ctrl, ui.KeyMinus)
	tester.Frame()
	tester.Frame()
	if got := a.Zoom(); got != 0.7 {
		t.Fatalf("首档越界不应改变缩放: %g", got)
	}
	if _, ok := tester.Find("70%"); !ok {
		t.Fatalf("首档越界再按 Ctrl+- 应显示 70%%: %v", tester.Texts())
	}
}

// TestZoomIndicatorThemePalettes 断言五主题下指示底色/文本色与尺寸一致：
// 深色系 #505050，浅色系 #1F2329，文本 #FFFFFF。
func TestZoomIndicatorThemePalettes(t *testing.T) {
	cases := []struct {
		name       string
		setting    appearanceSetting
		systemDark bool
		bgHex      string
	}{
		{"brand-dark", AppearanceSystem, true, "#505050"},
		{"brand-light", AppearanceSystem, false, "#1F2329"},
		{"official-dark", AppearanceOfficial, false, "#505050"},
		{"official-light", AppearanceOfficialLight, true, "#1F2329"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			a, err := New(Config{})
			if err != nil {
				t.Fatal(err)
			}
			defer a.Controller().Close()
			a.setAppearance(tc.setting)
			a.setZoom(0.9) // Ctrl+= 后回到 100%，断言 100% 档 96×48。
			tester := newIter006Tester(t, a)
			tester.SetDark(tc.systemDark)
			tester.Frame()
			tester.Key(ui.Ctrl, ui.KeyEqual)
			tester.Frame()
			tester.Frame()
			pill, ok := tester.Find("缩放指示")
			if !ok {
				t.Fatalf("未显示缩放指示: %v", tester.Texts())
			}
			if pill.W < 94 || pill.W > 98 || pill.H < 46 || pill.H > 50 {
				t.Fatalf("100%% 档指示尺寸应≈96x48，实际 %v", pill)
			}
			img := tester.Image()
			want := ui.Hex(tc.bgHex)
			x := int(pill.X) + 6
			y := int(pill.Y + pill.H/2)
			if n := countPixelsOfColor(img, ui.Rect{X: float32(x), Y: float32(y), W: 4, H: 4}, want, 2); n < 8 {
				t.Fatalf("%s 指示底色应接近 %s（采样 4x4 命中 %d）", tc.name, tc.bgHex, n)
			}
			if n := countPixelsOfColor(img, pill, ui.Hex("#FFFFFF"), 8); n < 5 {
				t.Fatalf("%s 指示文本应有白色像素，实际 %d", tc.name, n)
			}
		})
	}
}

// TestZoomIndicatorIgnoresPointerInput 钉住指示覆盖层不拦截指针：全屏透明
// 容器与指示面板均 IgnoreInput，位于其下的按钮点击仍生效。
func TestZoomIndicatorIgnoresPointerInput(t *testing.T) {
	a, err := New(Config{})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Controller().Close()
	now := time.Date(2026, 12, 19, 0, 0, 0, 0, time.UTC)
	a.markZoomIndicator(1.1, now)
	clicked := false
	tester := ui.NewTesterWith(func(c *ui.Context) {
		ui.Themed(c, darkUITheme).Fill().Children(func() {
			ui.Column(c).Fill().Children(func() {
				btn := ui.ButtonBase(c).Key("under").Absolute().Left(0).Top(0).Right(0).Bottom(0).Label("底层按钮")
				if btn.Clicked() {
					clicked = true
				}
			})
			a.viewZoomIndicator(c, now)
		})
	}, 300, 200, ui.TesterOptions{Dark: true, Now: now, Preferences: ui.Preferences{ReduceMotion: true}})
	tester.Frame()
	if _, ok := tester.Find("缩放指示"); !ok {
		t.Fatalf("缩放指示应显示: %v", tester.Texts())
	}
	if err := tester.Click("底层按钮"); err != nil {
		t.Fatalf("底层按钮应可点: %v", err)
	}
	if !clicked {
		t.Fatal("缩放指示覆盖层拦截了指针点击（应 IgnoreInput）")
	}
}

// writeZoomFile 以合法 JSON 写入指定缩放值（测试辅助）。
func writeZoomFile(dir string, z float32) error {
	return saveZoomState(dir, z)
}

// writeZoomFileRaw 写入任意原始内容（测试辅助，用于损坏文件场景）。
func writeZoomFileRaw(dir string, raw string) error {
	return writeFileRaw(zoomStatePath(dir), raw)
}
