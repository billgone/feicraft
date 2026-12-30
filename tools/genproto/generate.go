package main

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strings"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/descriptorpb"
	"google.golang.org/protobuf/types/pluginpb"
)

// DefaultImportPath 是生成代码的默认 Go 导入路径前缀：每个 proto 包映射为
// <前缀>/<proto 包路径>（如 github.com/billgone/feicraft/internal/pb/messages）。
const DefaultImportPath = "github.com/billgone/feicraft/internal/pb"

// DefaultModulePath 是当前模块路径，用于让插件输出相对模块根的文件名。
const DefaultModulePath = "github.com/billgone/feicraft"

// Config 是一次生成任务的路径参数。
type Config struct {
	ImportPrefix string // Go 导入路径前缀，如 github.com/billgone/feicraft/internal/pb
	ModulePath   string // 当前 Go 模块路径，如 github.com/billgone/feicraft
}

// ImportPathFor 返回无环 proto 文件的整包 Go 导入路径（供 PlanLayout 使用）：
// proto 包名点号转目录；无包文件回退到 proto 文件所在目录（占位文件没有包名）。
func ImportPathFor(f *descriptorpb.FileDescriptorProto, cfg Config) string {
	return importPathForDir(packageDir(f), cfg)
}

// ResponseName 是一个 proto 文件对应的插件输出文件名（相对模块根）。
// impPath 为该文件在 LayoutPlan 中映射到的 Go 导入路径。
func ResponseName(f *descriptorpb.FileDescriptorProto, impPath string, cfg Config) string {
	base := strings.TrimSuffix(path.Base(f.GetName()), ".proto")
	return path.Join(strings.TrimPrefix(impPath, cfg.ModulePath+"/"), base+".pb.go")
}

// BuildParameter 构造 CodeGeneratorRequest 的 Parameter：把每个 proto 文件用
// M 标记映射到 LayoutPlan 分配的 Go 导入路径，并附带 module 标记让插件输出
// 相对模块根的文件名。M 值还带 ;包名 后缀，统一覆盖源文件 go_package 里
// 各不相同的包名（否则 protogen 的一致性检查会因同名导入路径下包名不一致而失败）。
// protoc 插件参数以逗号分隔；顺序与输入一致，保证同一输入得到同一参数串。
func BuildParameter(files []*descriptorpb.FileDescriptorProto, plan *LayoutPlan, cfg Config) string {
	var parts []string
	for _, f := range files {
		imp := plan.ImportPaths[f.GetName()]
		parts = append(parts, "M"+f.GetName()+"="+imp+";"+path.Base(imp))
	}
	parts = append(parts, "module="+cfg.ModulePath)
	return strings.Join(parts, ",")
}

// BuildRequest 构造一次插件调用请求：ProtoFile 与 SourceFileDescriptors 均
// 为全部文件（调用方须传入拓扑序；protoc-gen-go 实际从 ProtoFile 解析模型），
// FileToGenerate 为本批文件名。
func BuildRequest(all, gen []*descriptorpb.FileDescriptorProto, parameter string) (*pluginpb.CodeGeneratorRequest, error) {
	inAll := map[string]*descriptorpb.FileDescriptorProto{}
	for _, f := range all {
		inAll[f.GetName()] = f
	}
	req := &pluginpb.CodeGeneratorRequest{Parameter: proto.String(parameter)}
	for _, f := range all {
		req.ProtoFile = append(req.ProtoFile, f)
		req.SourceFileDescriptors = append(req.SourceFileDescriptors, f)
	}
	for _, f := range gen {
		if _, ok := inAll[f.GetName()]; !ok {
			return nil, fmt.Errorf("生成批次中的 %s 不在源文件集合内", f.GetName())
		}
		req.FileToGenerate = append(req.FileToGenerate, f.GetName())
	}
	return req, nil
}

// FindModuleRoot 从 start 向上查找包含 go.mod 的目录。
func FindModuleRoot(start string) (string, error) {
	dir, err := filepath.Abs(start)
	if err != nil {
		return "", err
	}
	for {
		if info, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil && !info.IsDir() {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", fmt.Errorf("从 %s 向上未找到 go.mod", start)
		}
		dir = parent
	}
}

// ReadModulePath 从 go.mod 第一行读取模块路径。
func ReadModulePath(moduleRoot string) (string, error) {
	raw, err := os.ReadFile(filepath.Join(moduleRoot, "go.mod"))
	if err != nil {
		return "", fmt.Errorf("读取 go.mod 失败: %w", err)
	}
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "module ") {
			return strings.TrimSpace(strings.TrimPrefix(line, "module ")), nil
		}
	}
	return "", fmt.Errorf("go.mod 缺少 module 声明")
}

// RunPlugin 用标准插件协议调用 protoc-gen-go：CodeGeneratorRequest 写 stdin，
// CodeGeneratorResponse 从 stdout 读取。默认执行 go tool protoc-gen-go
// （模块根目录下运行，自动走 vendor）；环境变量 REA_PROTOC_GEN_GO 可指定
// 插件可执行文件路径。
func RunPlugin(ctx context.Context, req *pluginpb.CodeGeneratorRequest, moduleRoot string) (*pluginpb.CodeGeneratorResponse, error) {
	raw, err := proto.Marshal(req)
	if err != nil {
		return nil, fmt.Errorf("序列化插件请求失败: %w", err)
	}
	var argv []string
	if custom := os.Getenv("REA_PROTOC_GEN_GO"); custom != "" {
		argv = []string{custom}
	} else {
		argv = []string{"go", "tool", "protoc-gen-go"}
	}
	cmd := execCommand(ctx, argv[0], argv[1:]...)
	cmd.Dir = moduleRoot
	cmd.Stdin = bytes.NewReader(raw)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("运行 protoc-gen-go 失败: %w；stderr: %s", err, strings.TrimSpace(stderr.String()))
	}
	var resp pluginpb.CodeGeneratorResponse
	if err := proto.Unmarshal(stdout.Bytes(), &resp); err != nil {
		return nil, fmt.Errorf("解析插件响应失败: %w", err)
	}
	if msg := resp.GetError(); msg != "" {
		return nil, fmt.Errorf("protoc-gen-go 报错: %s", msg)
	}
	return &resp, nil
}

// execCommand 是启动外部命令的唯一入口，便于将来注入测试替身。
func execCommand(ctx context.Context, name string, args ...string) *exec.Cmd {
	return exec.CommandContext(ctx, name, args...)
}

// WriteGenerated 把插件响应按模块相对文件名写入 outDir（模块根目录）：
// 响应名形如 internal/pb/messages/messages.pb.go，直接拼接到 outDir 下。
// 每个响应文件必须精确对应本批一个 proto 文件；同名目标出现两次说明存在
// 生成布局冲突，直接报错而不是静默覆盖。
func WriteGenerated(outDir string, cfg Config, plan *LayoutPlan, batch []*descriptorpb.FileDescriptorProto, resp *pluginpb.CodeGeneratorResponse) (map[string]string, error) {
	expected := map[string]string{} // 期望响应名 -> proto 文件名
	for _, f := range batch {
		expected[ResponseName(f, plan.ImportPaths[f.GetName()], cfg)] = f.GetName()
	}
	written := map[string]string{}
	seen := map[string]bool{}
	for _, out := range resp.GetFile() {
		protoName, ok := expected[out.GetName()]
		if !ok {
			return nil, fmt.Errorf("插件输出 %s 不在本批期望文件中", out.GetName())
		}
		if seen[out.GetName()] {
			return nil, fmt.Errorf("插件输出 %s 在本批出现多次，存在生成冲突", out.GetName())
		}
		seen[out.GetName()] = true
		target := filepath.Join(outDir, filepath.FromSlash(out.GetName()))
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return nil, fmt.Errorf("创建目录 %s 失败: %w", filepath.Dir(target), err)
		}
		if err := os.WriteFile(target, []byte(out.GetContent()), 0o644); err != nil {
			return nil, fmt.Errorf("写出 %s 失败: %w", target, err)
		}
		written[protoName] = target
	}
	if len(written) != len(expected) {
		return nil, fmt.Errorf("插件响应文件数 %d 与批次文件数 %d 不一致", len(written), len(expected))
	}
	return written, nil
}

// CleanOutput 清空输出目录（整个目录由本工具托管，删除后重建）。
// 出于安全拒绝清空模块根本身。
func CleanOutput(outDir string) error {
	abs, err := filepath.Abs(outDir)
	if err != nil {
		return err
	}
	if root, err := FindModuleRoot(abs); err == nil && root == abs {
		return fmt.Errorf("输出目录不能是模块根 %s", root)
	}
	if err := os.RemoveAll(abs); err != nil {
		return fmt.Errorf("清空输出目录 %s 失败: %w", abs, err)
	}
	return os.MkdirAll(abs, 0o755)
}
