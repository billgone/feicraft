// Command feishumock 启动完备的飞书服务器 Mock（迭代 021）：单一 loopback
// HTTPS/WSS 入口 + CONNECT 代理 + 控制面，并把 server-profile.json 与 CA
// 证书写入 --state-dir。生产二进制经 FEICRAFT_FEISHU_PROFILE=<path> 无缝
// 切换到本 Mock；未设置时走真实网络。
//
// 本命令是开发/测试工具，不进入发布构建产物（见 feishu-mock 规范 §6）。
//
// 用法：
//
//	feishumock --state-dir <目录> [--mode offline|record|passthrough|replay]
//	          [--capture <录制目录>] [--replay <cassette 目录>]
//
// 退出码：0 正常退出（SIGINT）；1 启动失败。
package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"

	"github.com/billgone/feicraft/internal/feishumock"
)

func main() { os.Exit(run(os.Args[1:], os.Stdout, os.Stderr)) }

func run(args []string, stdout, stderr io.Writer) int {
	options, err := parseArgs(args, stderr)
	if err != nil {
		fmt.Fprintf(stderr, "feishumock: %v\n", err)
		return 2
	}
	if err := options.stateAbs(); err != nil {
		fmt.Fprintf(stderr, "feishumock: %v\n", err)
		return 2
	}
	server, err := feishumock.New(options.mockOptions())
	if err != nil {
		fmt.Fprintf(stderr, "feishumock: 初始化失败: %v\n", err)
		return 1
	}
	if err := server.Start(); err != nil {
		fmt.Fprintf(stderr, "feishumock: 启动失败: %v\n", err)
		return 1
	}
	profile, err := server.WriteProfileFiles(options.stateDir)
	if err != nil {
		_ = server.Close()
		fmt.Fprintf(stderr, "feishumock: 写 Profile 失败: %v\n", err)
		return 1
	}
	fmt.Fprintf(stdout, "feishumock 已启动（模式 %s）\n", server.Mode())
	fmt.Fprintf(stdout, "  Profile:   %s\n", filepath.Join(options.stateDir, "server-profile.json"))
	fmt.Fprintf(stdout, "  原生入口:  %s\n", profile.NativeHTTPS)
	fmt.Fprintf(stdout, "  代理入口:  %s\n", profile.Proxy)
	fmt.Fprintf(stdout, "  控制面:    %s\n", server.ControlAddr())
	fmt.Fprintf(stdout, "Ctrl+C 停止；生产切换：FEICRAFT_FEISHU_PROFILE=<Profile 路径>\n")

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	<-ctx.Done()
	// record 模式在 Close 中落盘 manifest；正常关闭不算失败。
	if err := server.Close(); err != nil {
		fmt.Fprintf(stderr, "feishumock: 关闭失败: %v\n", err)
		return 1
	}
	return 0
}

type runOptions struct {
	stateDir  string
	mode      string
	capture   string
	replayDir string
}

func (o *runOptions) stateAbs() error {
	if strings.TrimSpace(o.stateDir) == "" {
		return fmt.Errorf("--state-dir 必填（Profile/CA 输出目录）")
	}
	abs, err := filepath.Abs(o.stateDir)
	if err != nil {
		return err
	}
	o.stateDir = abs
	return nil
}

func (o *runOptions) mockOptions() feishumock.Options {
	opts := feishumock.Options{Name: "feishumock"}
	switch o.mode {
	case "", "offline":
		opts.Mode = feishumock.ModeOffline
	case "record":
		opts.Mode = feishumock.ModeRecord
		opts.CaptureDir = o.capture
	case "passthrough":
		opts.Mode = feishumock.ModePassthrough
	case "replay":
		opts.Mode = feishumock.ModeReplay
		opts.ReplayDir = o.replayDir
	}
	return opts
}

func parseArgs(args []string, stderr io.Writer) (*runOptions, error) {
	options := &runOptions{}
	flags := flag.NewFlagSet("feishumock", flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.StringVar(&options.stateDir, "state-dir", "", "Profile/CA 输出目录（必填）")
	flags.StringVar(&options.mode, "mode", "offline", "offline|record|passthrough|replay")
	flags.StringVar(&options.capture, "capture", "", "record 模式录制输出目录")
	flags.StringVar(&options.replayDir, "replay", "", "replay 模式 cassette 目录")
	if err := flags.Parse(args); err != nil {
		return nil, err
	}
	if err := options.stateAbs(); err != nil {
		return nil, err
	}
	// 显式校验模式（AGENTS.md #19：禁止静默兜底回落 offline）。
	switch options.mode {
	case "offline", "record", "passthrough", "replay":
	default:
		return nil, fmt.Errorf("未知模式 %q（可选 offline/record/passthrough/replay）", options.mode)
	}
	return options, nil
}
