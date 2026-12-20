package main

// main.go 的 CLI 入口与生成流水线测试：
//   - runWithArgs 的参数解析、校验与模块根注入（表驱动）；
//   - generateAt 在假模块根上的端到端生成（经 REA_PROTOC_GEN_GO 调用 vendor
//     内真实 protoc-gen-go，离线、临时目录，不触碰仓库 internal/pb）；
//   - CountSymbols/findFile/headStrings 的纯函数断言。
// main/run 本身（os.Exit / os.Args[1:]）属入口胶水，不在无画面测试范围。

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/descriptorpb"
)

func mustFindModuleRoot(t *testing.T) string {
	t.Helper()
	root, err := FindModuleRoot(mustCwd(t))
	if err != nil {
		t.Fatal(err)
	}
	return root
}

// buildSyntheticPlugin 把 vendor 内的 protoc-gen-go 编译为独立可执行文件，
// 供假模块根上的端到端生成使用（REA_PROTOC_GEN_GO 注入点）。
func buildSyntheticPlugin(t *testing.T) string {
	t.Helper()
	name := "protoc-gen-go"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	plugin := filepath.Join(t.TempDir(), name)
	cmd := exec.Command("go", "build", "-mod=vendor", "-o", plugin, "google.golang.org/protobuf/cmd/protoc-gen-go")
	cmd.Dir = mustFindModuleRoot(t)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("编译 protoc-gen-go 失败: %v\n%s", err, out)
	}
	t.Setenv("REA_PROTOC_GEN_GO", plugin)
	return plugin
}

// writeDescSet 序列化并写出一个 FileDescriptorSet 文件。
func writeDescSet(t *testing.T, dir, name string, files []*descriptorpb.FileDescriptorProto) string {
	t.Helper()
	raw, err := proto.Marshal(&descriptorpb.FileDescriptorSet{File: files})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

// e2eFixtures 构造覆盖 run 全部报告分支的合成描述符：
//   - 同名冲突（server/client 两集合的 a.proto 内容不同）；
//   - 符号冲突排除（b/c 同包同名消息）与级联排除（d 导入被排除的 c）；
//   - 包内跨文件 Go 名冲突（coll 包的 e/f 按文件拆包）；
//   - 单文件展平命名冲突（g 的嵌套 entity 改名）。
func e2eFixtures(t *testing.T, dir string) (server, client string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	widgetServer := syntheticMessage("Widget", syntheticStringField("text", 1))
	widgetClient := syntheticMessage("Widget", syntheticStringField("text", 1), syntheticStringField("extra", 2))
	serverSet := []*descriptorpb.FileDescriptorProto{
		syntheticFile("a.proto", "demo", nil, []*descriptorpb.DescriptorProto{widgetServer}),
	}
	clientSet := []*descriptorpb.FileDescriptorProto{
		syntheticFile("a.proto", "demo", nil, []*descriptorpb.DescriptorProto{widgetClient}),
		syntheticFile("b.proto", "demo", nil, []*descriptorpb.DescriptorProto{syntheticMessage("V", syntheticStringField("name", 1))}),
		syntheticFile("c.proto", "demo", nil, []*descriptorpb.DescriptorProto{syntheticMessage("V", syntheticStringField("name", 1))}),
		syntheticFile("d.proto", "demo2", []string{"c.proto"}, []*descriptorpb.DescriptorProto{syntheticMessage("D", syntheticStringField("v", 1))}),
		syntheticFile("e.proto", "coll", nil, []*descriptorpb.DescriptorProto{syntheticNested("Abbreviation", syntheticMessage("entity"))}),
		syntheticFile("f.proto", "coll", nil, []*descriptorpb.DescriptorProto{syntheticMessage("AbbreviationEntity")}),
		syntheticFile("g.proto", "ren", nil, []*descriptorpb.DescriptorProto{
			syntheticNested("Abbreviation", syntheticMessage("entity")),
			syntheticMessage("AbbreviationEntity"),
		}),
	}
	return writeDescSet(t, dir, "pb_server.desc", serverSet), writeDescSet(t, dir, "pb.desc", clientSet)
}

// runWithArgs 的参数校验表：缺参、非法 batch、模块根查找失败。
func TestRunWithArgsValidation(t *testing.T) {
	dir := t.TempDir()
	server, client := e2eFixtures(t, dir)
	cases := []struct {
		name     string
		args     []string
		findRoot func(string) (string, error)
		want     string
	}{
		{"缺少全部参数", nil, nil, "必须同时提供 -server 与 -client"},
		{"缺少 client", []string{"-server", server}, nil, "必须同时提供 -server 与 -client"},
		{"缺少 server", []string{"-client", client}, nil, "必须同时提供 -server 与 -client"},
		{"batch 为零", []string{"-server", server, "-client", client, "-batch", "0"}, nil, "-batch 必须为正整数"},
		{"batch 为负", []string{"-server", server, "-client", client, "-batch", "-3"}, nil, "-batch 必须为正整数"},
		{"模块根查找失败", []string{"-server", server, "-client", client}, func(string) (string, error) {
			return "", errors.New("找不到模块根")
		}, "找不到模块根"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := runWithArgs(tc.args, tc.findRoot)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("runWithArgs(%v) = %v，期望包含 %q", tc.args, err, tc.want)
			}
		})
	}
}

// generateAt 缺 go.mod 的模块根必须报错。
func TestGenerateAtRejectsMissingGoMod(t *testing.T) {
	server, client := e2eFixtures(t, t.TempDir())
	err := generateAt(t.TempDir(), server, client, "internal/pb", 40, time.Now())
	if err == nil || !strings.Contains(err.Error(), "读取 go.mod 失败") {
		t.Fatalf("缺 go.mod 应报错: %v", err)
	}
}

// 端到端：假模块根 + 真实 protoc-gen-go；断言产物布局、冲突排除与旧产物清理。
func TestGenerateAtEndToEndWithRealPlugin(t *testing.T) {
	buildSyntheticPlugin(t)
	root := filepath.Join(t.TempDir(), "modroot")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.com/genproto-e2e\n\ngo 1.27\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	server, client := e2eFixtures(t, filepath.Join(t.TempDir(), "descs"))

	// 预置旧产物，验证 CleanOutput 托管整个输出目录。
	stale := filepath.Join(root, "internal", "pb", "stale.pb.go")
	if err := os.MkdirAll(filepath.Dir(stale), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(stale, []byte("// 旧产物"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := runWithArgs([]string{"-server", server, "-client", client, "-out", "internal/pb", "-batch", "3"}, func(string) (string, error) {
		return root, nil
	}); err != nil {
		t.Fatalf("端到端生成失败: %v", err)
	}

	// 产物布局：demo 整包、coll 因跨文件 Go 名冲突按文件拆包、ren 为整包
	// （g 的展平命名冲突已在内存副本中改名解决，无需拆包）。
	for _, rel := range []string{
		filepath.Join("internal", "pb", "demo", "a.pb.go"),
		filepath.Join("internal", "pb", "demo", "b.pb.go"),
		filepath.Join("internal", "pb", "coll", "e", "e.pb.go"),
		filepath.Join("internal", "pb", "coll", "f", "f.pb.go"),
		filepath.Join("internal", "pb", "ren", "g.pb.go"),
	} {
		info, err := os.Stat(filepath.Join(root, rel))
		if err != nil || info.Size() == 0 {
			t.Fatalf("产物 %s 缺失或为空: %v", rel, err)
		}
	}
	// 符号冲突的 c 与级联排除的 d 不产生产物；旧产物被清空。
	for _, rel := range []string{
		filepath.Join("internal", "pb", "demo", "c.pb.go"),
		filepath.Join("internal", "pb", "demo2", "d.pb.go"),
		filepath.Join("internal", "pb", "stale.pb.go"),
	} {
		if _, err := os.Stat(filepath.Join(root, rel)); !os.IsNotExist(err) {
			t.Fatalf("被排除的 %s 不应产生产物", rel)
		}
	}
	// 生成内容锚定包名与类型名。
	raw, err := os.ReadFile(filepath.Join(root, "internal", "pb", "demo", "a.pb.go"))
	if err != nil {
		t.Fatal(err)
	}
	body := string(raw)
	if !strings.Contains(body, "package demo") || !strings.Contains(body, "type Widget struct") {
		t.Fatal("生成的 a.pb.go 缺少 demo 包或 Widget 类型")
	}
	if strings.Contains(body, "Extra") {
		t.Fatal("同名冲突应保留 server 集合版本（无 extra 字段）")
	}
}

// RunPlugin 失败时按批次包装错误上抛。
func TestGenerateAtWrapsPluginFailure(t *testing.T) {
	t.Setenv("REA_PROTOC_GEN_GO", filepath.Join(t.TempDir(), "no-such-plugin.exe"))
	root := filepath.Join(t.TempDir(), "modroot")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.com/genproto-e2e\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	server, client := e2eFixtures(t, filepath.Join(t.TempDir(), "descs"))
	err := runWithArgs([]string{"-server", server, "-client", client, "-out", "internal/pb", "-batch", "3"}, func(string) (string, error) {
		return root, nil
	})
	// 5 个合并后文件分 2 批；第一批失败即按批次包装上抛。
	if err == nil || !strings.Contains(err.Error(), "第 1/2 批") || !strings.Contains(err.Error(), "运行 protoc-gen-go 失败") {
		t.Fatalf("插件失败应按批次上抛: %v", err)
	}
}

// CountSymbols 递归统计嵌套消息与枚举。
func TestCountSymbolsRecursesNesting(t *testing.T) {
	inner := syntheticMessage("B")
	inner.NestedType = []*descriptorpb.DescriptorProto{syntheticMessage("C")}
	inner.EnumType = []*descriptorpb.EnumDescriptorProto{syntheticEnum("E", "A", "B")}
	outer := syntheticMessage("A", syntheticStringField("x", 1))
	outer.NestedType = []*descriptorpb.DescriptorProto{inner}
	file := syntheticFile("n.proto", "demo", nil, []*descriptorpb.DescriptorProto{outer})
	file.EnumType = []*descriptorpb.EnumDescriptorProto{syntheticEnum("Top", "X")}
	msgs, enums := CountSymbols([]*descriptorpb.FileDescriptorProto{file})
	// A 自身 + 嵌套 B + 嵌套 C = 4 个消息；Top + E = 2 个枚举。
	if msgs != 4 || enums != 2 {
		t.Fatalf("CountSymbols = (%d, %d)，期望 (4, 2)", msgs, enums)
	}
	if m, e := CountSymbols(nil); m != 0 || e != 0 {
		t.Fatalf("空集合应为 (0, 0): (%d, %d)", m, e)
	}
}

// findFile 命中返回原描述符，未命中返回仅含名字的占位描述符。
func TestFindFileReturnsPlaceholderWhenMissing(t *testing.T) {
	found := syntheticFile("hit.proto", "demo", nil, nil)
	files := []*descriptorpb.FileDescriptorProto{found}
	if got := findFile(files, "hit.proto"); got != found {
		t.Fatal("命中应返回原描述符")
	}
	got := findFile(files, "missing.proto")
	if got.GetName() != "missing.proto" || len(got.GetMessageType()) != 0 {
		t.Fatalf("未命中应返回占位描述符: %+v", got)
	}
}

// headStrings 截断与原样返回两个分支。
func TestHeadStringsTruncatesAndKeeps(t *testing.T) {
	got := headStrings([]string{"a", "b", "c", "d"}, 3)
	if len(got) != 3 || got[2] != "c" {
		t.Fatalf("headStrings 应截断到 3 个: %v", got)
	}
	if got := headStrings([]string{"a"}, 3); len(got) != 1 {
		t.Fatalf("不足 n 个应原样返回: %v", got)
	}
}
