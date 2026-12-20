package app

import (
	"testing"
)

// R4：保留 Windows 原生标题栏，删除应用内自绘标题栏——根布局不再有标题栏
// 行与最小化/最大化/关闭按钮，三栏内容直接从客户区顶部开始。

// TestIter007NativeTitlebarNoSelfDrawnRow 断言无自绘标题栏：窗口按钮消失
// （旧自绘标题栏有最小化/最大化/关闭三个按钮，全部不得残留），导航列顶端
// 直接贴近客户区顶部（无 28px 标题栏行占位）。
func TestIter007NativeTitlebarNoSelfDrawnRow(t *testing.T) {
	a, err := New(Config{})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Controller().Close()
	tester := newIter006Tester(t, a)
	tester.Frame()
	for _, name := range []string{"最小化", "最大化", "关闭"} {
		if _, ok := tester.Find(name); ok {
			t.Fatalf("自绘标题栏按钮 %s 仍存在: %v", name, tester.Texts())
		}
	}
	// 导航列"新建"按钮直接从客户区顶部开始（导航列自身顶部内边距 12）；
	// 若仍有 28px 标题栏行，其 Y ≥ 40。
	rect, ok := tester.Find("新建")
	if !ok {
		t.Fatalf("导航列缺少新建按钮: %v", tester.Texts())
	}
	if rect.Y >= 28 {
		t.Fatalf("三栏未从客户区顶部开始（残留标题栏行）: 新建按钮 Y=%.1f", rect.Y)
	}
}
