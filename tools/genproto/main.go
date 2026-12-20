// genproto 把飞书桌面客户端自带的官方 FileDescriptorSet（pb_server.desc 与
// pb.desc）完整合并，调用 protoc-gen-go 一次性生成 internal/pb 下的 Go 类型。
//
// 用法（在 app 根目录执行）：
//
//	go run ./tools/genproto -server <pb_server.desc 路径> -client <pb.desc 路径>
//
// 合并与生成规则见 merge.go / generate.go / batch.go 的注释。
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"google.golang.org/protobuf/types/descriptorpb"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "genproto 失败:", err)
		os.Exit(1)
	}
}

func run() error {
	return runWithArgs(os.Args[1:], FindModuleRoot)
}

// runWithArgs 解析命令行参数并执行生成流水线；args 与模块根查找函数均可注入
// 便于测试（生产传 os.Args[1:] 与 FindModuleRoot）。参数格式错误仍按既有
// 行为直接退出进程（flag.ExitOnError，退出码 2）。
func runWithArgs(args []string, findRoot func(string) (string, error)) error {
	flags := flag.NewFlagSet("genproto", flag.ExitOnError)
	server := flags.String("server", "", "pb_server.desc 路径（长连接网关协议，冲突时优先保留）")
	client := flags.String("client", "", "pb.desc 路径（客户端 im/v1 业务对象）")
	out := flags.String("out", "internal/pb", "输出目录（相对模块根，整个目录由本工具托管）")
	batchSize := flags.Int("batch", 40, "每批最多生成的文件数")
	flags.Parse(args)

	start := time.Now()
	if *server == "" || *client == "" {
		return fmt.Errorf("必须同时提供 -server 与 -client 两个 FileDescriptorSet 文件")
	}
	if *batchSize <= 0 {
		return fmt.Errorf("-batch 必须为正整数")
	}
	moduleRoot, err := findRoot(".")
	if err != nil {
		return err
	}
	return generateAt(moduleRoot, *server, *client, *out, *batchSize, start)
}

// generateAt 在给定模块根上执行完整生成流水线；moduleRoot 与 start 注入便于测试。
// 合并与生成规则见 merge.go / generate.go / batch.go 的注释。
func generateAt(moduleRoot, server, client, out string, batchSize int, start time.Time) error {
	modulePath, err := ReadModulePath(moduleRoot)
	if err != nil {
		return err
	}
	cfg := Config{ImportPrefix: modulePath + "/" + filepath.ToSlash(out), ModulePath: modulePath}

	srvFiles, err := LoadFiles(server)
	if err != nil {
		return err
	}
	cliFiles, err := LoadFiles(client)
	if err != nil {
		return err
	}
	fmt.Printf("输入：%s（%d 个 proto 文件）+ %s（%d 个 proto 文件）\n",
		server, len(srvFiles), client, len(cliFiles))

	merged, err := Merge(srvFiles, cliFiles)
	if err != nil {
		return err
	}
	msgs, enums := CountSymbols(merged.Files)
	fmt.Printf("合并结果：%d 个文件（消息 %d、枚举 %d），同名文件冲突 %d 处，符号冲突排除 %d 个文件\n",
		len(merged.Files), msgs, enums, len(merged.Conflicts), len(merged.Excluded))
	for _, c := range merged.Conflicts {
		fmt.Printf("  同名冲突：%s 保留集合 %d 的版本，放弃集合 %v 的版本\n", c.Name, c.KeepFrom, c.Dropped)
	}
	for _, e := range merged.Excluded {
		fmt.Printf("  排除文件：%s（%s）\n", e.Name, e.Reason)
	}

	renames, err := NormalizeNames(merged.Files)
	if err != nil {
		return err
	}
	if len(renames) > 0 {
		fmt.Printf("命名归一化：%d 个嵌套描述符因展平命名冲突在内存副本中改名（wire 格式不受影响）\n", len(renames))
		for _, r := range renames {
			fmt.Printf("  改名：%s：%s -> %s\n", r.File, r.OldFullName, r.NewFullName)
		}
	}

	plan := PlanLayout(merged.Files, cfg)
	if err := VerifyLayout(merged.Files, plan); err != nil {
		return err
	}
	if len(plan.SplitFiles) > 0 {
		pkgs := map[string]bool{}
		for _, name := range plan.SplitFiles {
			pkgs[packageDir(findFile(merged.Files, name))] = true
		}
		fmt.Printf("布局：%d 个 proto 包存在循环引用或包内命名冲突，涉及 %d 个文件按文件拆分为独立 Go 包（%s 等）\n",
			len(pkgs), len(plan.SplitFiles), strings.Join(headStrings(plan.SplitFiles, 3), "、"))
	}

	if err := CleanOutput(filepath.Join(moduleRoot, out)); err != nil {
		return err
	}

	batches := SplitBatches(merged.Files, plan, cfg, batchSize)
	fmt.Printf("生成：%d 个文件分 %d 批调用 protoc-gen-go（每批最多 %d 个）\n",
		len(merged.Files), len(batches), batchSize)

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	var totalBytes int
	for i, batch := range batches {
		param := BuildParameter(merged.Files, plan, cfg)
		req, err := BuildRequest(merged.Files, batch, param)
		if err != nil {
			return err
		}
		resp, err := RunPlugin(ctx, req, moduleRoot)
		if err != nil {
			return fmt.Errorf("第 %d/%d 批（%s …）: %w", i+1, len(batches), batch[0].GetName(), err)
		}
		written, err := WriteGenerated(moduleRoot, cfg, plan, batch, resp)
		if err != nil {
			return fmt.Errorf("第 %d/%d 批写出失败: %w", i+1, len(batches), err)
		}
		for _, generated := range resp.GetFile() {
			totalBytes += len(generated.GetContent())
		}
		fmt.Printf("  批 %d/%d 完成：%d 个文件\n", i+1, len(batches), len(written))
	}

	fmt.Printf("完成：写出 %d 个 .pb.go，共 %d 字节，耗时 %s\n",
		len(merged.Files), totalBytes, time.Since(start).Round(time.Second))
	fmt.Printf("输出目录：%s（Go 包根：%s）\n", filepath.Join(moduleRoot, out), cfg.ImportPrefix)
	return nil
}

// CountSymbols 递归统计文件集合中的消息与枚举个数。
func CountSymbols(files []*descriptorpb.FileDescriptorProto) (msgs, enums int) {
	for _, f := range files {
		msgs += len(f.GetMessageType())
		enums += len(f.GetEnumType())
		for _, m := range f.GetMessageType() {
			cm, ce := countInMessage(m)
			msgs += cm
			enums += ce
		}
	}
	return msgs, enums
}

// findFile 按文件名返回描述符；未找到时返回空描述符（仅用于展示）。
func findFile(files []*descriptorpb.FileDescriptorProto, name string) *descriptorpb.FileDescriptorProto {
	for _, f := range files {
		if f.GetName() == name {
			return f
		}
	}
	return &descriptorpb.FileDescriptorProto{Name: &name}
}

// headStrings 返回前 n 个字符串。
func headStrings(ss []string, n int) []string {
	if len(ss) > n {
		return ss[:n]
	}
	return ss
}

func countInMessage(m *descriptorpb.DescriptorProto) (msgs, enums int) {
	msgs++
	enums += len(m.GetEnumType())
	for _, nested := range m.GetNestedType() {
		nm, ne := countInMessage(nested)
		msgs += nm
		enums += ne
	}
	return msgs, enums
}
