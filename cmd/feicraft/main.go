// Command feicraft 启动 FeiCraft 原生应用；`feicraft login` 在无桌面终端完成扫码登录。
package main

import (
	"fmt"
	"io"
	"math"
	"net/http"
	_ "net/http/pprof"
	"os"
	"runtime/debug"
	"strconv"
	"strings"

	"github.com/billgone/feicraft/internal/app"
	"github.com/billgone/feicraft/internal/auth"
	"github.com/billgone/feicraft/internal/desktop"
	"github.com/billgone/feicraft/internal/logging"
)

func main() {
	// 诊断开关：FEICRAFT_PPROF=<addr> 时开启 pprof（如 127.0.0.1:16181），
	// 仅用于真机死锁/性能取证；默认关闭，不监听任何端口。
	if addr := pprofAddrFromEnv(os.Getenv); addr != "" {
		go func() { _ = startPprof(addr, http.ListenAndServe) }()
	}
	os.Exit(runLogged(os.Args[1:], os.Stdout, os.Stderr, start, smoke))
}

// pprofAddrFromEnv 读取诊断 pprof 监听地址；未设置或全空白返回空串（不监听）。
// getenv 注入便于测试。
func pprofAddrFromEnv(getenv func(string) string) string {
	return strings.TrimSpace(getenv("FEICRAFT_PPROF"))
}

// startPprof 在 addr 上启动诊断 pprof HTTP 服务；成功时阻塞（服务常驻），
// 错误上抛由调用方决定处理方式（生产入口在后台 goroutine 中忽略）。
// listen 注入便于测试；生产传 http.ListenAndServe。
func startPprof(addr string, listen func(string, http.Handler) error) error {
	return listen(addr, nil)
}

// runLogged 初始化应用日志并保证正常返回时关闭文件；os.Exit 只在函数返回后调用。
func runLogged(args []string, stdout, stderr io.Writer, startApp func(auth.Region) error, smokeApp func() error) int {
	_, level, rest, parseErr := parseGlobalArgs(args)
	if parseErr == nil && isInformationOnlyCommand(rest) {
		// 版本与帮助不应创建用户日志目录，也不要求日志目录可写。
		return runWithSmoke(args, stdout, stderr, startApp, smokeApp)
	}
	level = resolveLogLevel(level)
	if _, err := logging.ParseLevel(level); err != nil {
		fmt.Fprintf(stderr, "feicraft: %v\n", err)
		return 2
	}
	logger, err := logging.New(logging.Options{Level: level, Console: stderr})
	if err != nil {
		// 级别已在创建前校验，此处仅代表目录或文件初始化失败。
		fmt.Fprintf(stderr, "feicraft: 初始化日志失败，改用控制台日志：%v\n", logging.RedactText(err.Error()))
		logger, err = logging.New(logging.Options{Level: level, Console: stderr, DisableFile: true})
		if err != nil {
			fmt.Fprintf(stderr, "feicraft: %v\n", err)
			return 1
		}
	}
	logging.SetDefault(logger)
	defer func() { _ = logger.Close() }()
	return runWithSmoke(args, stdout, stderr, startApp, smokeApp)
}

// resolveLogLevel 让 CLI 优先于环境变量，二者都未设置时使用默认 info。
func resolveLogLevel(cliLevel string) string {
	if level := strings.TrimSpace(cliLevel); level != "" {
		return level
	}
	if level := strings.TrimSpace(os.Getenv("FEICRAFT_LOG_LEVEL")); level != "" {
		return level
	}
	return logging.DefaultLevel
}

func isInformationOnlyCommand(rest []string) bool {
	if len(rest) == 1 {
		switch rest[0] {
		case "-version", "--version", "-h", "--help", "help":
			return true
		}
	}
	return len(rest) == 2 && rest[0] == "login" && (rest[1] == "-h" || rest[1] == "--help")
}

// defaultMemoryLimitMB 是 Go 堆软上限默认值（MiB）：限制 GC 留出的堆余量
// 并更积极归还内存，降低常驻 RSS；FEICRAFT_MEMORY_LIMIT_MB 可覆盖（0 关闭）。
const defaultMemoryLimitMB = 500

// memoryLimitBytes 解析 Go 堆软上限；非法值返回默认值并附告警（禁止静默
// 兜底，AGENTS.md 第 19 条）。
func memoryLimitBytes(getenv func(string) string) (int64, string) {
	raw := strings.TrimSpace(getenv("FEICRAFT_MEMORY_LIMIT_MB"))
	if raw == "" {
		return defaultMemoryLimitMB << 20, ""
	}
	mb, err := strconv.Atoi(raw)
	if err != nil || mb < 0 {
		return defaultMemoryLimitMB << 20, fmt.Sprintf("FEICRAFT_MEMORY_LIMIT_MB=%q 非法，使用默认 %dMiB", raw, defaultMemoryLimitMB)
	}
	if mb == 0 {
		return math.MaxInt64, ""
	}
	return int64(mb) << 20, ""
}

// applyMemoryLimit 应用堆软上限并返回告警文本（空表示正常）。
func applyMemoryLimit(getenv func(string) string, set func(int64) int64) string {
	limit, warning := memoryLimitBytes(getenv)
	set(limit)
	return warning
}

func start(region auth.Region) error {
	if warning := applyMemoryLimit(os.Getenv, debug.SetMemoryLimit); warning != "" {
		logging.Component("main").Warn(warning)
	}
	logging.Component("main").Info("启动 FeiCraft", "region", region.Name)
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
	region, level, rest, err := parseGlobalArgs(args)
	if err != nil {
		fmt.Fprintf(stderr, "feicraft: %v\n", err)
		logging.Component("main").Error("命令行参数错误", "error", logging.RedactText(err.Error()))
		return 2
	}
	if level != "" {
		if err := logging.SetDefaultLevel(level); err != nil {
			fmt.Fprintf(stderr, "feicraft: %v\n", err)
			return 2
		}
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
				logging.Component("main").Error("冒烟测试失败", "error", logging.RedactText(err.Error()))
				fmt.Fprintf(stderr, "feicraft: smoke test: %v\n", err)
				return 1
			}
			fmt.Fprintln(stdout, "smoke test passed")
			return 0
		case "-h", "--help", "help":
			fmt.Fprintln(stdout, "Usage: feicraft [--region=feishu|lark] [--log-level=debug|info|warn|error] [login] [-version|--help|--smoke-test]")
			fmt.Fprintln(stdout, "启动原生界面，使用飞书 App 扫码登录。")
			fmt.Fprintln(stdout, "子命令 `feicraft login [--qr-png=<路径>]`：无桌面终端扫码登录（--qr-png 同时导出二维码图片）。")
			fmt.Fprintln(stdout, "--region=feishu|lark 选择区域（默认 feishu；lark 为国际版）。")
			fmt.Fprintln(stdout, "--log-level=debug|info|warn|error 设置日志级别（默认 info；也可用 FEICRAFT_LOG_LEVEL）。")
			fmt.Fprintln(stdout, "登录诊断默认开启；FEICRAFT_LOGIN_DEBUG=0/false/off 只关闭 login-debug 组件。")
			fmt.Fprintln(stdout, "日志目录：Windows %LOCALAPPDATA%\\FeiCraft\\logs；macOS ~/Library/Logs/FeiCraft；Linux $XDG_STATE_HOME/FeiCraft/logs。")
			return 0
		}
	}
	if len(rest) != 0 {
		logging.Component("main").Error("未知命令行参数", "argument", logging.RedactText(rest[0]))
		fmt.Fprintf(stderr, "unknown option: %s\n", rest[0])
		return 2
	}
	if err := startApp(region); err != nil {
		logging.Component("main").Error("应用启动失败", "error", logging.RedactText(err.Error()))
		fmt.Fprintf(stderr, "feicraft: %v\n", err)
		return 1
	}
	return 0
}

// parseGlobalArgs 解析区域与日志级别；支持等号与空格两种写法。
func parseGlobalArgs(args []string) (auth.Region, string, []string, error) {
	region := auth.DefaultRegion()
	level := ""
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "--region":
			if i+1 >= len(args) {
				return region, level, nil, fmt.Errorf("--region 需要取值，可选: feishu, lark")
			}
			i++
			r, err := auth.RegionByName(args[i])
			if err != nil {
				return region, level, nil, err
			}
			region = r
		case strings.HasPrefix(arg, "--region="):
			r, err := auth.RegionByName(strings.TrimPrefix(arg, "--region="))
			if err != nil {
				return region, level, nil, err
			}
			region = r
		case arg == "--log-level":
			if i+1 >= len(args) {
				return region, level, nil, fmt.Errorf("--log-level 需要取值，可选: debug, info, warn, error")
			}
			i++
			if _, err := logging.ParseLevel(args[i]); err != nil {
				return region, level, nil, err
			}
			level = args[i]
		case strings.HasPrefix(arg, "--log-level="):
			value := strings.TrimPrefix(arg, "--log-level=")
			if _, err := logging.ParseLevel(value); err != nil {
				return region, level, nil, err
			}
			level = value
		default:
			// 首个非全局参数交回调用方按原有规则处理。
			return region, level, args[i:], nil
		}
	}
	return region, level, nil, nil
}

// parseRegion 保留原有区域解析入口，供既有测试与调用方使用。
func parseRegion(args []string) (auth.Region, []string, error) {
	region, _, rest, err := parseGlobalArgs(args)
	return region, rest, err
}
