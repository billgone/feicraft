package app

import (
	"os"
	"testing"

	"github.com/egoist/mygo/ui"
)

// R5：整体缩放——档位状态机、每帧 SetZoom 接线、Ctrl+=/-/0 快捷键与
// 持久化（重启恢复）。

// TestZoomStepLevelsAndClamp 表驱动档位步进与越界截断。
func TestZoomStepLevelsAndClamp(t *testing.T) {
	cases := []struct {
		current float32
		dir     int
		want    float32
	}{
		{1.0, 1, 1.1},   // 放大一档
		{1.0, -1, 0.9},  // 缩小一档
		{1.5, 1, 1.5},   // 顶端越界截断
		{0.8, -1, 0.8},  // 底端越界截断
		{0.8, 1, 0.9},   // 底档放大
		{1.25, -1, 1.1}, // 中档缩小
		{1.05, 1, 1.1},  // 非档位值向上吸附
		{1.05, -1, 1.0}, // 非档位值向下吸附
	}
	for _, tc := range cases {
		if got := zoomStep(tc.current, tc.dir); got != tc.want {
			t.Fatalf("zoomStep(%g, %d) = %g，want %g", tc.current, tc.dir, got, tc.want)
		}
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
	// 越界持久值截断回档位范围。
	if err := writeZoomFile(dir, 4); err != nil {
		t.Fatal(err)
	}
	c, err := New(Config{})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Controller().Close()
	c.loadZoomState(dir)
	if got := c.Zoom(); got != 1.5 {
		t.Fatalf("越界持久值应截断到 1.5: %g", got)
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
// 快捷键按档位步进与重置。Find 返回窗口 DIPs 坐标，随 zoom 等比放大，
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
	// 顶端再按 Ctrl+= 截断保持 1.5。
	tester.Key(ui.Ctrl, ui.KeyEqual)
	tester.Frame()
	if got := a.Zoom(); got != 1.5 {
		t.Fatalf("顶端越界应截断: %g", got)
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
	// Ctrl+- 缩小一档：1 → 0.9 → 0.8；底端再按保持 0.8。
	tester.Key(ui.Ctrl, ui.KeyMinus)
	tester.Frame()
	tester.Frame()
	if got := a.Zoom(); got != 0.9 {
		t.Fatalf("Ctrl+- 后 Zoom() = %g，want 0.9", got)
	}
	tester.Key(ui.Ctrl, ui.KeyMinus)
	tester.Frame()
	tester.Frame()
	if got := a.Zoom(); got != 0.8 {
		t.Fatalf("再次 Ctrl+- 后 Zoom() = %g，want 0.8", got)
	}
	down, _ := tester.Find("新建")
	if down.Y >= reset.Y*0.95 {
		t.Fatalf("1→0.8 后坐标未等比缩小: reset=%v down=%v", reset, down)
	}
	tester.Key(ui.Ctrl, ui.KeyMinus)
	tester.Frame()
	if got := a.Zoom(); got != 0.8 {
		t.Fatalf("底端越界应截断: %g", got)
	}
}

// writeZoomFile 以合法 JSON 写入指定缩放值（测试辅助）。
func writeZoomFile(dir string, z float32) error {
	return saveZoomState(dir, z)
}

// writeZoomFileRaw 写入任意原始内容（测试辅助，用于损坏文件场景）。
func writeZoomFileRaw(dir, raw string) error {
	return writeFileRaw(zoomStatePath(dir), raw)
}
