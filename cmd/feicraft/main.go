// Command feicraft 启动 FeiCraft 原生应用；`feicraft login` 在无桌面终端完成扫码登录。
package main

import (
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/qiangyt/FeiCraft/internal/app"
	"github.com/qiangyt/FeiCraft/internal/auth"
	"github.com/qiangyt/FeiCraft/internal/desktop"
)

func main() {
	os.Exit(runWithSmoke(os.Args[1:], os.Stdout, os.Stderr, start, smoke))
}

func start(region auth.Region) error {
	a, err := desktop.New(desktop.Options{Region: region})
	if err != nil {
		return err
	}
	return a.Run()
}

func smoke() error {
	a, err := app.New(app.Config{})
	if err != nil {
		return err
	}
	return a.SmokeTest()
}

func run(args []string, stdout, stderr io.Writer, startApp func(auth.Region) error) int {
	return runWithSmoke(args, stdout, stderr, startApp, nil)
}

func runWithSmoke(args []string, stdout, stderr io.Writer, startApp func(auth.Region) error, smokeApp func() error) int {
	return runWithDeps(args, stdout, stderr, startApp, smokeApp, loginDeps{})
}

// runWithDeps 是顶层命令入口：解析全局参数后分发到 login 子命令或图形应用。
// loginDeps 为 login 子命令的注入点，生产使用零值（真实时钟与 OS 凭据库）。
func runWithDeps(args []string, stdout, stderr io.Writer, startApp func(auth.Region) error, smokeApp func() error, deps loginDeps) int {
	region, rest, err := parseRegion(args)
	if err != nil {
		fmt.Fprintf(stderr, "feicraft: %v\n", err)
		return 2
	}
	if len(rest) > 0 && rest[0] == "login" {
		return runLogin(rest[1:], stdout, stderr, region, deps)
	}
	return runAppCommand(region, rest, stdout, stderr, startApp, smokeApp)
}

// runAppCommand 处理图形应用入口：版本、帮助、冒烟与启动。
func runAppCommand(region auth.Region, rest []string, stdout, stderr io.Writer, startApp func(auth.Region) error, smokeApp func() error) int {
	if len(rest) == 1 {
		switch rest[0] {
		case "-version", "--version":
			fmt.Fprintf(stdout, "%s %s\n", app.AppName, app.Version)
			return 0
		case "--smoke-test":
			if smokeApp == nil {
				fmt.Fprintln(stderr, "feicraft: smoke test unavailable")
				return 1
			}
			if err := smokeApp(); err != nil {
				fmt.Fprintf(stderr, "feicraft: smoke test: %v\n", err)
				return 1
			}
			fmt.Fprintln(stdout, "smoke test passed")
			return 0
		case "-h", "--help", "help":
			fmt.Fprintln(stdout, "Usage: feicraft [--region=feishu|lark] [login] [-version|--help|--smoke-test]")
			fmt.Fprintln(stdout, "启动原生界面，使用飞书 App 扫码登录。")
			fmt.Fprintln(stdout, "子命令 `feicraft login [--qr-png=<路径>]`：无桌面终端扫码登录（--qr-png 同时导出二维码图片）。")
			fmt.Fprintln(stdout, "--region=feishu|lark 选择区域（默认 feishu；lark 为国际版）。")
			return 0
		}
	}
	if len(rest) != 0 {
		fmt.Fprintf(stderr, "unknown option: %s\n", rest[0])
		return 2
	}
	if err := startApp(region); err != nil {
		fmt.Fprintf(stderr, "feicraft: %v\n", err)
		return 1
	}
	return 0
}

// parseRegion 解析 --region=feishu|lark（支持等号与空格两种写法），
// 返回解析后的区域与其余参数；未指定时使用默认区域（feishu）。
func parseRegion(args []string) (auth.Region, []string, error) {
	region := auth.DefaultRegion()
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "--region":
			if i+1 >= len(args) {
				return region, nil, fmt.Errorf("--region 需要取值，可选: feishu, lark")
			}
			i++
			r, err := auth.RegionByName(args[i])
			if err != nil {
				return region, nil, err
			}
			region = r
		case strings.HasPrefix(arg, "--region="):
			r, err := auth.RegionByName(strings.TrimPrefix(arg, "--region="))
			if err != nil {
				return region, nil, err
			}
			region = r
		default:
			// 首个非 --region 参数交回调用方按原有规则处理。
			return region, args[i:], nil
		}
	}
	return region, nil, nil
}
