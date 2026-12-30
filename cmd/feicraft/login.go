// `feicraft login` 子命令：无桌面环境（如 SSH 连接的 Linux 服务器）下的终端扫码登录。
// 复用 internal/auth 的二维码扫码 + 轮询单一方案与真实时钟：Init 后用半块字符把
// 二维码渲染到终端，轮询状态变化时更新提示；凭据校验与入库复用既有认证服务。
// 本文件不创建任何窗口，也不依赖 MyGo 图形后端。

package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"time"

	"github.com/billgone/feicraft/internal/auth"
	"github.com/billgone/feicraft/internal/desktop"
	"github.com/billgone/feicraft/internal/logging"
	"github.com/billgone/feicraft/internal/netenv"
	"github.com/billgone/feicraft/internal/serverprofile"

	"github.com/skip2/go-qrcode"
)

// loginPngSize 是导出二维码 PNG 的边长（像素）；qrcode 自带 4 模块静区。
const loginPngSize = 288

// loginDeps 汇总 login 子命令的可注入依赖；零值使用生产实现。
// 生产路径使用真实时钟、真实轮询间隔（2 秒）与 OS 凭据库；测试注入替代实现
// 消除真实等待（门闩式 Pace），保证确定性。
type loginDeps struct {
	// vault 为 nil 时使用生产 OS 凭据库。
	vault auth.Vault
	// http 为 nil 时使用生产 HTTP 客户端。
	http auth.HTTPDoer
	// now 为 nil 时使用真实时钟。
	now func() time.Time
	// pace 为 nil 时使用认证服务默认轮询间隔（真实 2 秒）。
	pace func(context.Context)
	// ctx 为 nil 时使用生产信号上下文（终端 Ctrl+C 取消轮询）。
	ctx context.Context
	// profile 显式指定飞书 Mock Profile（迭代 021）；nil 时读取
	// FEICRAFT_FEISHU_PROFILE 环境变量。
	profile *serverprofile.Profile
}

// loginProfile 解析 login 子命令的 Mock Profile：显式注入优先于环境变量；
// 都未设置时返回未激活零值（走真实网络）。
func loginProfile(deps loginDeps) (serverprofile.Profile, error) {
	if deps.profile != nil {
		return *deps.profile, nil
	}
	return serverprofile.FromEnv(os.Getenv)
}

// loginAuthDeps 按 Profile 返回带隔离的凭据库与 HTTP 客户端：激活时凭据键
// 追加 Profile 后缀，HTTP 为本地 Mock 的不跟随重定向客户端；未激活时保持
// 生产原样。
func loginAuthDeps(deps loginDeps) (auth.Vault, auth.HTTPDoer, serverprofile.Profile, error) {
	profile, err := loginProfile(deps)
	if err != nil {
		return nil, nil, profile, err
	}
	vault := deps.vault
	if vault == nil {
		vault = desktop.NewSecretVault()
	}
	httpDoer := deps.http
	if profile.Active() {
		vault = serverprofile.KeyedVault{Inner: vault, Suffix: profile.VaultKeySuffix()}
		if httpDoer == nil {
			redirection, err := netenv.NewRedirection(profile)
			if err != nil {
				return nil, nil, profile, err
			}
			httpDoer = redirection.AuthHTTPClient()
		}
	}
	return vault, httpDoer, profile, nil
}

// runLogin 执行 `feicraft login [--qr-png=<路径>] [--help]`。
// 退出码：0 成功；1 登录失败或被取消；2 参数/路径错误。
func runLogin(args []string, stdout, stderr io.Writer, region auth.Region, deps loginDeps) int {
	pngPath, help, err := parseLoginArgs(args)
	if err != nil {
		logging.Component("login").Error("登录命令参数错误", "error", logging.RedactText(err.Error()))
		fmt.Fprintf(stderr, "feicraft login: %v\n", err)
		return 2
	}
	if help {
		printLoginHelp(stdout)
		return 0
	}
	if pngPath != "" {
		if err := validatePngPath(pngPath); err != nil {
			logging.Component("login").Error("二维码图片路径不可写", "error", logging.RedactText(err.Error()))
			fmt.Fprintf(stderr, "feicraft login: %v\n", err)
			return 2
		}
	}
	vault, httpDoer, profile, err := loginAuthDeps(deps)
	if err != nil {
		logging.Component("login").Error("初始化 Mock 登录环境失败", "error", logging.RedactText(err.Error()))
		fmt.Fprintf(stderr, "feicraft login: 初始化 Mock 登录环境失败：%v\n", err)
		return 1
	}
	if profile.Active() {
		logging.Component("login").Info("使用飞书 Mock Profile", "profile", profile.Name)
	}
	service, err := auth.New(auth.Options{
		Vault:      vault,
		HTTP:       httpDoer,
		Now:        deps.now,
		Region:     region,
		LoginPacer: deps.pace,
	})
	if err != nil {
		logging.Component("login").Error("初始化认证服务失败", "error", logging.RedactText(err.Error()))
		fmt.Fprintf(stderr, "feicraft login: 初始化认证服务失败：%v\n", err)
		return 1
	}

	ctx := deps.ctx
	if ctx == nil {
		var cancel context.CancelFunc
		// 终端 Ctrl+C 取消轮询；进程退出时一并恢复默认信号行为。
		ctx, cancel = signal.NotifyContext(context.Background(), os.Interrupt)
		defer cancel()
	}

	printer := &terminalLoginPrinter{stdout: stdout, pngPath: pngPath}
	fmt.Fprintf(stdout, "正在获取二维码…（区域：%s）\n", region.Label)
	data, err := service.LoginWithHooks(ctx, auth.LoginRunOptions{
		Hooks: &auth.LoginHooks{
			OnReady:   printer.onReady,
			OnStatus:  printer.onStatus,
			OnRefresh: printer.onRefresh,
		},
		Pace: deps.pace,
	})
	if err != nil {
		level := logging.Component("login")
		if errors.Is(err, context.Canceled) {
			level.Info("终端登录已取消")
		} else {
			level.Warn("终端登录失败", "error", logging.RedactText(err.Error()))
		}
		reason := loginFailureText(err)
		if errors.Is(err, context.Canceled) {
			fmt.Fprintf(stderr, "feicraft login: %s\n", reason)
		} else {
			fmt.Fprintf(stderr, "feicraft login: 登录失败：%s\n", reason)
		}
		return 1
	}
	fmt.Fprintln(stdout, "登录成功")
	logging.Component("login").Info("终端登录成功")
	if name := strings.TrimSpace(data.User.Name); name != "" {
		fmt.Fprintf(stdout, "已登录：%s（%s）\n", name, data.User.ID)
	} else {
		fmt.Fprintf(stdout, "已登录：%s\n", data.User.ID)
	}
	fmt.Fprintln(stdout, "凭据已保存到系统凭据库，可直接启动 feicraft 连接。")
	return 0
}

// terminalLoginPrinter 把二维码登录进度渲染到终端：初始二维码、状态迁移、
// 过期后的新二维码，以及可选的 PNG 导出。它不打印任何二维码令牌原文。
type terminalLoginPrinter struct {
	stdout  io.Writer
	pngPath string
	// lastStatus 记录上次打印的状态，避免逐次轮询重复打印同一提示。
	lastStatus auth.QrPollStatus
}

func (p *terminalLoginPrinter) onReady(qrText string) {
	p.printQR("请使用飞书 App 扫描下方二维码登录：", qrText)
}

func (p *terminalLoginPrinter) onRefresh(qrText string) {
	p.printQR("二维码已过期，正在刷新，请扫描下方新的二维码：", qrText)
}

func (p *terminalLoginPrinter) onStatus(status auth.QrPollStatus) {
	if status == p.lastStatus {
		return
	}
	p.lastStatus = status
	switch status {
	case auth.QrStatusWaiting, auth.QrStatusScanned:
		// 过期提示与新二维码由 OnRefresh 统一打印；成功由终态统一打印。
		fmt.Fprintln(p.stdout, loginStatusText(status))
	}
}

// printQR 打印标题、终端半块二维码字符画，并按需导出 PNG。
// PNG 导出失败按登录失败处理（调用方统一收尾）。
func (p *terminalLoginPrinter) printQR(title, qrText string) {
	fmt.Fprintln(p.stdout, title)
	art, err := renderTerminalQR(qrText)
	if err != nil {
		fmt.Fprintf(p.stdout, "（终端二维码渲染失败：%v）\n", err)
	} else {
		fmt.Fprintf(p.stdout, "%s\n", art)
	}
	if p.pngPath != "" {
		if err := exportQrPng(qrText, p.pngPath); err != nil {
			fmt.Fprintf(p.stdout, "（二维码图片导出失败：%v）\n", err)
		} else {
			fmt.Fprintf(p.stdout, "二维码图片已保存：%s\n", p.pngPath)
		}
	}
}

// parseLoginArgs 解析 login 子命令参数：--qr-png=<路径>（等号与空格两种写法）。
// 未指定时返回空路径；缺取值或未知参数返回简体中文错误。
func parseLoginArgs(args []string) (pngPath string, help bool, err error) {
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "-h" || arg == "--help":
			help = true
		case arg == "--qr-png":
			if i+1 >= len(args) || strings.TrimSpace(args[i+1]) == "" {
				return "", help, fmt.Errorf("--qr-png 需要取值，例如 --qr-png=qr.png")
			}
			i++
			pngPath = args[i]
		case strings.HasPrefix(arg, "--qr-png="):
			value := strings.TrimPrefix(arg, "--qr-png=")
			if strings.TrimSpace(value) == "" {
				return "", help, fmt.Errorf("--qr-png 需要取值，例如 --qr-png=qr.png")
			}
			pngPath = value
		default:
			return "", help, fmt.Errorf("未知参数: %s", arg)
		}
	}
	return pngPath, help, nil
}

// printLoginHelp 输出 login 子命令的用法说明。
func printLoginHelp(stdout io.Writer) {
	fmt.Fprintln(stdout, "Usage: feicraft [--region=feishu|lark] [--log-level=debug|info|warn|error] login [--qr-png=<路径>]")
	fmt.Fprintln(stdout, "在无桌面的终端（如 SSH 连接的 Linux 服务器）完成飞书扫码登录。")
	fmt.Fprintln(stdout, "二维码以半块字符渲染到终端；--qr-png=<路径> 同时把二维码导出为 PNG 图片。")
	fmt.Fprintln(stdout, "日志级别也可用 FEICRAFT_LOG_LEVEL 设置；登录诊断默认开启，FEICRAFT_LOGIN_DEBUG=0/false/off 只关闭 login-debug 组件。")
	fmt.Fprintln(stdout, "退出码：0 登录成功；1 登录失败或被取消（Ctrl+C）；2 参数或路径错误。")
}

// validatePngPath 以不截断的方式尽早验证图片路径可写，避免登录中途才失败。
func validatePngPath(path string) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE, 0o644)
	if err != nil {
		return fmt.Errorf("二维码图片路径不可写：%s（%v）", path, err)
	}
	return f.Close()
}

// exportQrPng 把二维码文本渲染为 PNG 并写入指定路径。
func exportQrPng(qrText, path string) error {
	code, err := qrcode.New(qrText, qrcode.Medium)
	if err != nil {
		return fmt.Errorf("生成二维码图片失败: %w", err)
	}
	png, err := code.PNG(loginPngSize)
	if err != nil {
		return fmt.Errorf("编码二维码图片失败: %w", err)
	}
	if err := os.WriteFile(path, png, 0o644); err != nil {
		return fmt.Errorf("写入二维码图片失败: %w", err)
	}
	return nil
}

// renderTerminalQR 把二维码文本渲染为终端半块字符画（▀▄█ 与空白）。
func renderTerminalQR(qrText string) (string, error) {
	if strings.TrimSpace(qrText) == "" {
		return "", errors.New("二维码内容为空")
	}
	code, err := qrcode.New(qrText, qrcode.Medium)
	if err != nil {
		return "", fmt.Errorf("生成终端二维码失败: %w", err)
	}
	return code.ToSmallString(false), nil
}

// loginStatusText 返回轮询状态的终端提示文案（简体中文）。
func loginStatusText(status auth.QrPollStatus) string {
	switch status {
	case auth.QrStatusWaiting:
		return "等待扫码"
	case auth.QrStatusScanned:
		return "已扫码待确认"
	case auth.QrStatusExpired:
		return "二维码已过期，正在刷新"
	case auth.QrStatusSuccess:
		return "登录成功"
	case auth.QrStatusCanceled:
		return "手机端已取消登录"
	case auth.QrStatusError:
		return "登录流程出错"
	default:
		return ""
	}
}

// loginFailureText 把登录失败原因翻译为面向终端用户的简体中文提示；
// 未知原因透出原文（认证层错误本身不含凭据等秘密）。
func loginFailureText(err error) string {
	switch {
	case errors.Is(err, context.Canceled):
		return "登录已取消"
	case errors.Is(err, auth.ErrQrRefreshBudgetExhausted):
		return "二维码多次过期仍未完成扫码登录"
	case errors.Is(err, auth.ErrQrTimedOut):
		return "等待扫码超时"
	default:
		return err.Error()
	}
}
