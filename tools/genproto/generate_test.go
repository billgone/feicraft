package main

import (
	"context"
	"os"
	"path"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/descriptorpb"
	"google.golang.org/protobuf/types/pluginpb"
)

func testConfig() Config {
	return Config{ImportPrefix: DefaultImportPath, ModulePath: DefaultModulePath}
}

func TestExpandInputsSortsDirectoryEntries(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"pb_server.desc", "pb.desc", "note.txt"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	got, err := ExpandInputs([]string{filepath.Join(dir, "pb_server.desc"), dir})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{filepath.Join(dir, "pb_server.desc"), filepath.Join(dir, "pb.desc")}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("展开结果 = %v, 期望 %v", got, want)
	}
}

func TestExpandInputsRejectsMissingPath(t *testing.T) {
	if _, err := ExpandInputs([]string{filepath.Join(t.TempDir(), "absent.desc")}); err == nil {
		t.Fatal("缺失输入应报错")
	}
}

func TestLoadFilesParsesDescriptorSet(t *testing.T) {
	fds := &descriptorpb.FileDescriptorSet{File: []*descriptorpb.FileDescriptorProto{
		syntheticFile("a.proto", "demo", nil, nil),
	}}
	path := filepath.Join(t.TempDir(), "mini.desc")
	raw, err := proto.Marshal(fds)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	files, err := LoadFiles(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 1 || files[0].GetName() != "a.proto" {
		t.Fatalf("解析结果 = %v", files)
	}
}

func TestImportPathForMapsPackageToDirectory(t *testing.T) {
	cfg := testConfig()
	cases := []struct {
		file *descriptorpb.FileDescriptorProto
		want string
	}{
		{syntheticFile("frame.proto", "frame", nil, nil), DefaultImportPath + "/frame"},
		{syntheticFile("im/v1/chats.proto", "im.v1", nil, nil), DefaultImportPath + "/im/v1"},
		// 无包文件回退到 proto 文件所在目录。
		{syntheticFile("office_sdk/basic/placeholder.proto", "", nil, nil), DefaultImportPath + "/office_sdk/basic"},
		{syntheticFile("top.proto", "", nil, nil), DefaultImportPath},
	}
	for _, c := range cases {
		if got := ImportPathFor(c.file, cfg); got != c.want {
			t.Fatalf("ImportPathFor(%s) = %s, 期望 %s", c.file.GetName(), got, c.want)
		}
	}
}

func TestResponseNameUsesPackageDirectory(t *testing.T) {
	cfg := testConfig()
	f := syntheticFile("im/v1/chats.proto", "im.v1", nil, nil)
	if got := ResponseName(f, ImportPathFor(f, cfg), cfg); got != "internal/pb/im/v1/chats.pb.go" {
		t.Fatalf("ResponseName = %s", got)
	}
}

func TestBuildParameterMapsEveryFileToItsPackage(t *testing.T) {
	cfg := testConfig()
	files := []*descriptorpb.FileDescriptorProto{
		syntheticFile("frame.proto", "frame", nil, nil),
		syntheticFile("im/v1/chats.proto", "im.v1", nil, nil),
	}
	param := BuildParameter(files, PlanLayout(files, cfg), cfg)
	for _, f := range files {
		imp := ImportPathFor(f, cfg)
		want := "M" + f.GetName() + "=" + imp + ";" + path.Base(imp)
		if !strings.Contains(param, want) {
			t.Fatalf("参数缺少 %s: %s", want, param)
		}
	}
	if !strings.Contains(param, "module="+DefaultModulePath) {
		t.Fatalf("参数缺少 module 标记: %s", param)
	}
}

func TestBuildRequestCarriesAllSourcesAndBatch(t *testing.T) {
	base := syntheticFile("base.proto", "demo", nil, []*descriptorpb.DescriptorProto{syntheticMessage("Base")})
	leaf := syntheticFile("leaf.proto", "demo", []string{"base.proto"}, []*descriptorpb.DescriptorProto{syntheticMessage("Leaf")})
	all := []*descriptorpb.FileDescriptorProto{base, leaf}
	req, err := BuildRequest(all, []*descriptorpb.FileDescriptorProto{leaf}, "Mbase.proto=x")
	if err != nil {
		t.Fatal(err)
	}
	if len(req.GetFileToGenerate()) != 1 || req.GetFileToGenerate()[0] != "leaf.proto" {
		t.Fatalf("FileToGenerate = %v", req.GetFileToGenerate())
	}
	if len(req.GetSourceFileDescriptors()) != 2 {
		t.Fatalf("SourceFileDescriptors 应含全部文件: %d", len(req.GetSourceFileDescriptors()))
	}
	if req.GetParameter() != "Mbase.proto=x" {
		t.Fatalf("Parameter = %q", req.GetParameter())
	}
}

func TestBuildRequestRejectsBatchOutsideSources(t *testing.T) {
	base := syntheticFile("base.proto", "demo", nil, nil)
	missing := syntheticFile("absent.proto", "demo", nil, nil)
	if _, err := BuildRequest([]*descriptorpb.FileDescriptorProto{base}, []*descriptorpb.FileDescriptorProto{missing}, ""); err == nil {
		t.Fatal("批次文件不在源集合中应报错")
	}
}

func TestReadModulePathParsesModuleLine(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example.com/demo\n\ngo 1.27\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := ReadModulePath(dir)
	if err != nil || got != "example.com/demo" {
		t.Fatalf("ReadModulePath = %s, %v", got, err)
	}
	if _, err := ReadModulePath(t.TempDir()); err == nil {
		t.Fatal("缺少 go.mod 应报错")
	}
}

func TestFindModuleRootWalksUp(t *testing.T) {
	// 当前测试工作目录在模块内，向上查找必须命中仓库根（含 go.mod）。
	root, err := FindModuleRoot(mustCwd(t))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "go.mod")); err != nil {
		t.Fatalf("模块根缺少 go.mod: %v", err)
	}
	outside := filepath.Dir(filepath.Dir(root)) // 模块之外再退一级
	if _, err := FindModuleRoot(outside); err == nil {
		t.Fatal("模块之外不应找到模块根")
	}
}

func TestRunPluginGeneratesSyntheticFile(t *testing.T) {
	cfg := testConfig()
	a := &descriptorpb.FileDescriptorProto{
		Name:        proto.String("a.proto"),
		Package:     proto.String("demo"),
		Syntax:      proto.String("proto2"),
		MessageType: []*descriptorpb.DescriptorProto{syntheticMessage("Widget", syntheticStringField("text", 1))},
	}
	req, err := BuildRequest([]*descriptorpb.FileDescriptorProto{a}, []*descriptorpb.FileDescriptorProto{a},
		BuildParameter([]*descriptorpb.FileDescriptorProto{a}, PlanLayout([]*descriptorpb.FileDescriptorProto{a}, cfg), cfg))
	if err != nil {
		t.Fatal(err)
	}
	root, err := FindModuleRoot(mustCwd(t))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	resp, err := RunPlugin(ctx, req, root)
	if err != nil {
		t.Fatal(err)
	}
	if resp.GetError() != "" {
		t.Fatalf("插件报错: %s", resp.GetError())
	}
	if len(resp.GetFile()) != 1 {
		t.Fatalf("应生成一个文件，实际 %v", resp.GetFile())
	}
	if got, want := resp.GetFile()[0].GetName(), "internal/pb/demo/a.pb.go"; got != want {
		t.Fatalf("输出名 = %s, 期望 %s", got, want)
	}
	body := resp.GetFile()[0].GetContent()
	if !strings.Contains(body, "type Widget struct") {
		t.Fatal("生成代码缺少 Widget 类型")
	}
}

func TestWriteGeneratedPlacesByResponseName(t *testing.T) {
	cfg := testConfig()
	outDir := t.TempDir()
	batch := []*descriptorpb.FileDescriptorProto{
		syntheticFile("im/v1/chats.proto", "im.v1", nil, nil),
		syntheticFile("frame.proto", "frame", nil, nil),
	}
	resp := &pluginpb.CodeGeneratorResponse{File: []*pluginpb.CodeGeneratorResponse_File{
		{Name: proto.String("internal/pb/im/v1/chats.pb.go"), Content: proto.String("// chats")},
		{Name: proto.String("internal/pb/frame/frame.pb.go"), Content: proto.String("// frame")},
	}}
	written, err := WriteGenerated(outDir, cfg, PlanLayout(batch, cfg), batch, resp)
	if err != nil {
		t.Fatal(err)
	}
	wantChat := filepath.Join(outDir, "internal", "pb", "im", "v1", "chats.pb.go")
	if written["im/v1/chats.proto"] != wantChat {
		t.Fatalf("chats 写出路径 = %s", written["im/v1/chats.proto"])
	}
	for _, p := range []string{wantChat, filepath.Join(outDir, "internal", "pb", "frame", "frame.pb.go")} {
		if _, err := os.Stat(p); err != nil {
			t.Fatalf("%s 未写出: %v", p, err)
		}
	}
}

func TestWriteGeneratedRejectsUnknownResponseName(t *testing.T) {
	cfg := testConfig()
	outDir := t.TempDir()
	batch := []*descriptorpb.FileDescriptorProto{syntheticFile("a.proto", "demo", nil, nil)}
	resp := &pluginpb.CodeGeneratorResponse{File: []*pluginpb.CodeGeneratorResponse_File{
		{Name: proto.String("mystery.pb.go"), Content: proto.String("x")},
	}}
	if _, err := WriteGenerated(outDir, cfg, PlanLayout(batch, cfg), batch, resp); err == nil {
		t.Fatal("未知响应文件名应报错")
	}
}

func TestWriteGeneratedRejectsDuplicateTargets(t *testing.T) {
	cfg := testConfig()
	outDir := t.TempDir()
	// 同包同基名的两个文件会映射到同一个输出名，必须报错而不是静默覆盖。
	batch := []*descriptorpb.FileDescriptorProto{
		syntheticFile("a/chats.proto", "demo", nil, nil),
		syntheticFile("b/chats.proto", "demo", nil, nil),
	}
	resp := &pluginpb.CodeGeneratorResponse{File: []*pluginpb.CodeGeneratorResponse_File{
		{Name: proto.String("internal/pb/demo/chats.pb.go"), Content: proto.String("// 一次")},
		{Name: proto.String("internal/pb/demo/chats.pb.go"), Content: proto.String("// 两次")},
	}}
	if _, err := WriteGenerated(outDir, cfg, PlanLayout(batch, cfg), batch, resp); err == nil {
		t.Fatal("重复输出目标应报错")
	}
}

func TestCleanOutputRemovesDirectory(t *testing.T) {
	root, err := FindModuleRoot(mustCwd(t))
	if err != nil {
		t.Fatal(err)
	}
	outDir := filepath.Join(t.TempDir(), "out")
	if err := os.MkdirAll(filepath.Join(outDir, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	stale := filepath.Join(outDir, "sub", "stale.pb.go")
	if err := os.WriteFile(stale, []byte("旧产物"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := CleanOutput(outDir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Fatal("CleanOutput 应清空输出目录")
	}
	if _, err := os.Stat(outDir); err != nil {
		t.Fatal("CleanOutput 后应重建空目录")
	}
	if err := CleanOutput(root); err == nil {
		t.Fatal("清空模块根应被拒绝")
	}
}

func mustCwd(t *testing.T) string {
	t.Helper()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	return wd
}

func TestDefaultModuleAndImportPathAreBillgone(t *testing.T) {
	if DefaultModulePath != "github.com/billgone/feicraft" {
		t.Fatalf("DefaultModulePath = %q", DefaultModulePath)
	}
	if DefaultImportPath != "github.com/billgone/feicraft/internal/pb" {
		t.Fatalf("DefaultImportPath = %q", DefaultImportPath)
	}
}
