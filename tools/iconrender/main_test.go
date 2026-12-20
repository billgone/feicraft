package main

// main.go 的 CLI 入口与作业调度测试：run/runJobsFile/runJob/writeOutput 全部
// 参数可注入，临时目录内完成，不访问网络与真实系统资源。

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const testSVG = `<svg xmlns="http://www.w3.org/2000/svg" width="16" height="16" viewBox="0 0 16 16"><rect width="16" height="16" fill="#FF0000"/></svg>`

func writeTempSVG(t *testing.T, dir, name string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(testSVG), 0o644); err != nil {
		t.Fatalf("写入测试 SVG 失败: %v", err)
	}
	return path
}

func writeTempFile(t *testing.T, dir, name, content string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("写入临时文件失败: %v", err)
	}
	return path
}

// run 的参数解析与错误路径：缺参、互斥、非法模式、非法颜色、非法尺寸。
func TestRunArgumentValidation(t *testing.T) {
	dir := t.TempDir()
	svg := writeTempSVG(t, dir, "icon.svg")
	out := filepath.Join(dir, "out.png")
	cases := []struct {
		name string
		args []string
		want string
	}{
		{"缺少参数", nil, "必须提供 -jobs，或同时提供 -svg 与 -out"},
		{"只有 svg", []string{"-svg", svg}, "必须提供 -jobs，或同时提供 -svg 与 -out"},
		{"jobs 与 svg 互斥", []string{"-jobs", "x", "-svg", svg}, "-jobs 不能与 -svg/-out 同时使用"},
		{"jobs 与 out 互斥", []string{"-jobs", "x", "-out", out}, "-jobs 不能与 -svg/-out 同时使用"},
		{"尺寸为零", []string{"-svg", svg, "-out", out, "-size", "0"}, "输出尺寸必须为正数: 0x0"},
		{"覆盖后高度为零", []string{"-svg", svg, "-out", out, "-size", "0", "-width", "8"}, "输出尺寸必须为正数: 8x0"},
		{"未知模式", []string{"-svg", svg, "-out", out, "-mode", "nope"}, `未知渲染模式: "nope"`},
		{"非法颜色", []string{"-svg", svg, "-out", out, "-current", "#zz"}, "颜色格式非法"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := run(tc.args)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("run(%v) = %v，期望包含 %q", tc.args, err, tc.want)
			}
		})
	}
}

// run 的单文件成功路径：PNG 写入输出目录（含自动建目录），宽度覆盖尺寸。
func TestRunSingleFileWritesPNG(t *testing.T) {
	dir := t.TempDir()
	svg := writeTempSVG(t, dir, "icon.svg")
	out := filepath.Join(dir, "nested", "deep", "icon.png")
	if err := run([]string{"-svg", svg, "-out", out, "-size", "8"}); err != nil {
		t.Fatalf("单文件渲染失败: %v", err)
	}
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatalf("PNG 未写出: %v", err)
	}
	if !bytes.HasPrefix(data, []byte{0x89, 'P', 'N', 'G'}) {
		t.Fatal("输出不是 PNG")
	}
	// -width/-height 覆盖 -size：宽高不同仍应成功。
	other := filepath.Join(dir, "wide.png")
	if err := run([]string{"-svg", svg, "-out", other, "-size", "4", "-width", "12", "-height", "6"}); err != nil {
		t.Fatalf("宽高覆盖失败: %v", err)
	}

	// 输入 SVG 缺失时报读取错误。
	if err := run([]string{"-svg", filepath.Join(dir, "missing.svg"), "-out", out}); err == nil || !strings.Contains(err.Error(), "读取 SVG") {
		t.Fatalf("缺失 SVG 应报读取错误: %v", err)
	}
}

// run 的批量模式：读取 jobs JSON、空作业与解析错误、未知 flag。
// JSON 内路径统一用正斜杠（Windows 文件 API 兼容），避免反斜杠转义。
func TestRunJobsMode(t *testing.T) {
	dir := t.TempDir()
	svg := filepath.ToSlash(writeTempSVG(t, dir, "icon.svg"))
	root := filepath.ToSlash(dir)
	jobs := filepath.Join(dir, "jobs.json")
	content := `{"jobs":[` +
		`{"kind":"png","svg":"` + svg + `","path":"` + root + `/a.png","size":8,"mode":"rounded"},` +
		`{"kind":"ico","svg":"` + svg + `","path":"` + root + `/a.ico","sizes":[16,256]},` +
		`{"kind":"icns","svg":"` + svg + `","path":"` + root + `/a.icns","entries":[{"type":"ic07","size":16}]},` +
		`{"kind":"sheet","path":"` + root + `/sheet.png","width":32,"height":32,"cells":[{"svg":"` + svg + `","x":4,"y":4,"size":16,"label":"12","labelX":2,"labelY":24}]}` +
		`]}`
	writeTempFile(t, dir, "jobs.json", content)
	if err := run([]string{"-jobs", jobs}); err != nil {
		t.Fatalf("批量渲染失败: %v", err)
	}
	for _, name := range []string{"a.png", "a.ico", "a.icns", "sheet.png"} {
		info, err := os.Stat(filepath.Join(dir, name))
		if err != nil || info.Size() == 0 {
			t.Fatalf("产物 %s 缺失或为空: %v", name, err)
		}
	}

	empty := writeTempFile(t, dir, "empty.json", `{"jobs":[]}`)
	if err := run([]string{"-jobs", empty}); err == nil || !strings.Contains(err.Error(), "jobs 为空") {
		t.Fatalf("空作业应报错: %v", err)
	}
	broken := writeTempFile(t, dir, "broken.json", `{jobs`)
	if err := run([]string{"-jobs", broken}); err == nil || !strings.Contains(err.Error(), "解析 jobs JSON 失败") {
		t.Fatalf("坏 JSON 应报错: %v", err)
	}
	if err := run([]string{"-jobs", filepath.Join(dir, "missing.json")}); err == nil || !strings.Contains(err.Error(), "读取 jobs JSON 失败") {
		t.Fatalf("缺失 jobs 文件应报错: %v", err)
	}
	if _, err := func() (bool, error) { return false, run([]string{"-bogus"}) }(); err == nil {
		t.Fatal("未知 flag 应返回解析错误")
	}
}

// runJob 逐类作业的错误路径：缺路径、非法模式、非法尺寸、非法颜色、未知类型。
func TestRunJobValidation(t *testing.T) {
	dir := t.TempDir()
	svg := writeTempSVG(t, dir, "icon.svg")
	cases := []struct {
		name string
		job  Job
		want string
	}{
		{"缺少路径", Job{Kind: "png", SVG: svg}, "缺少输出路径"},
		{"png 非法模式", Job{Kind: "png", SVG: svg, Path: filepath.Join(dir, "x.png"), Mode: "nope"}, "未知渲染模式"},
		{"png 非法颜色", Job{Kind: "png", SVG: svg, Path: filepath.Join(dir, "x.png"), Current: "#zz"}, "颜色格式非法"},
		{"png 缺失 svg", Job{Kind: "png", SVG: filepath.Join(dir, "missing.svg"), Path: filepath.Join(dir, "x.png"), Size: 16}, "读取 SVG"},
		{"ico 宽幅模式", Job{Kind: "ico", SVG: svg, Path: filepath.Join(dir, "x.ico"), Mode: "wide"}, "ICO 模式非法"},
		{"ico 非法模式", Job{Kind: "ico", SVG: svg, Path: filepath.Join(dir, "x.ico"), Mode: "nope"}, "ICO 模式非法"},
		{"ico 缺少 sizes", Job{Kind: "ico", SVG: svg, Path: filepath.Join(dir, "x.ico")}, "ICO 缺少 sizes"},
		{"ico 尺寸过大", Job{Kind: "ico", SVG: svg, Path: filepath.Join(dir, "x.ico"), Sizes: []int{300}}, "ICO 尺寸非法"},
		{"ico 尺寸为零", Job{Kind: "ico", SVG: svg, Path: filepath.Join(dir, "x.ico"), Sizes: []int{0}}, "ICO 尺寸非法"},
		{"ico 非法颜色", Job{Kind: "ico", SVG: svg, Path: filepath.Join(dir, "x.ico"), Sizes: []int{16}, Current: "#zz"}, "颜色格式非法"},
		{"icns 宽幅模式", Job{Kind: "icns", SVG: svg, Path: filepath.Join(dir, "x.icns"), Mode: "wide"}, "ICNS 模式非法"},
		{"icns 缺少 entries", Job{Kind: "icns", SVG: svg, Path: filepath.Join(dir, "x.icns")}, "ICNS 缺少 entries"},
		{"icns 非法颜色", Job{Kind: "icns", SVG: svg, Path: filepath.Join(dir, "x.icns"), Entries: []icnsEntry{{Type: "ic07", Size: 16}}, Current: "#zz"}, "颜色格式非法"},
		{"sheet 尺寸非法", Job{Kind: "sheet", Path: filepath.Join(dir, "s.png"), Width: 0, Height: 32}, "sheet 画布尺寸非法"},
		{"sheet 背景色非法", Job{Kind: "sheet", Path: filepath.Join(dir, "s.png"), Width: 32, Height: 32, Background: "#zz"}, "颜色格式非法"},
		{"sheet 单元缺 svg", Job{Kind: "sheet", Path: filepath.Join(dir, "s.png"), Width: 32, Height: 32, Cells: []SheetCell{{Size: 16}}}, "缺少 svg"},
		{"sheet 单元尺寸非法", Job{Kind: "sheet", Path: filepath.Join(dir, "s.png"), Width: 32, Height: 32, Cells: []SheetCell{{SVG: svg, Size: 0}}}, "尺寸非法"},
		{"sheet 单元颜色非法", Job{Kind: "sheet", Path: filepath.Join(dir, "s.png"), Width: 32, Height: 32, Cells: []SheetCell{{SVG: svg, Size: 16, Current: "#zz"}}}, "颜色格式非法"},
		{"sheet 单元渲染失败", Job{Kind: "sheet", Path: filepath.Join(dir, "s.png"), Width: 32, Height: 32, Cells: []SheetCell{{SVG: filepath.Join(dir, "missing.svg"), Size: 16}}}, "sheet 第 1 格"},
		{"未知作业类型", Job{Kind: "bogus", Path: filepath.Join(dir, "x")}, "未知作业类型"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := newRenderer()
			err := r.runJob(tc.job)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("runJob(%+v) = %v，期望包含 %q", tc.job, err, tc.want)
			}
		})
	}
}

// sheet 默认背景与标签默认位置的分支：无背景取深色底，无 labelX/Y 时标签画在格下方。
func TestRenderSheetDefaultsAndErrors(t *testing.T) {
	dir := t.TempDir()
	svg := writeTempSVG(t, dir, "icon.svg")
	r := newRenderer()
	job := Job{Kind: "sheet", Path: filepath.Join(dir, "s.png"), Width: 32, Height: 32,
		Cells: []SheetCell{{SVG: svg, X: 4, Y: 4, Size: 16, Label: "1", Current: "#00ff00"}}}
	if err := r.runJob(job); err != nil {
		t.Fatalf("默认背景 sheet 失败: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "s.png"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(data, []byte{0x89, 'P', 'N', 'G'}) {
		t.Fatal("sheet 输出不是 PNG")
	}
	// 浅色背景应使用深色标签（亮度分支）；非数字标签字符被跳过。
	job.Background = "#F2F5FA"
	job.Cells = []SheetCell{{SVG: svg, X: 4, Y: 4, Size: 16, Label: "1a"}}
	if err := r.runJob(job); err != nil {
		t.Fatalf("浅色背景 sheet 失败: %v", err)
	}
}

// writeOutput 落盘行为：子目录自动创建、写入目录路径报错。
func TestWriteOutputErrors(t *testing.T) {
	dir := t.TempDir()
	if err := writeOutput(filepath.Join(dir, "a", "b.png"), []byte("x")); err != nil {
		t.Fatalf("子目录创建失败: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "a", "b.png")); err != nil {
		t.Fatalf("文件未写出: %v", err)
	}
	if err := writeOutput(dir, []byte("x")); err == nil || !strings.Contains(err.Error(), "写入") {
		t.Fatalf("把目录当输出路径应报错: %v", err)
	}
}
