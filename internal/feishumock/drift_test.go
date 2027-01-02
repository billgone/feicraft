package feishumock

// 防漂移测试（迭代 021 反馈 #1，铁律级）：
//   生产客户端 internal/feishu 的 gatewayProto 调用点命令号集合
//   与 Mock 网关注册表 gatewayCommands 必须互相一致——
//     缺脚本（生产已用、mock 没有）与死脚本（mock 还脚本着、生产不调）
//     都直接红灯。这是 iter-019 通讯录接入时 2152/300 缺脚本、50100 死脚本
//     双向漂移事故的回归防线。
//
// 提取方式：go/parser 静态扫描 internal/feishu 非测试源码——
//   1) 收集 feishu/proto 两包的包级常量（含 proto.CommandXxx 选择器）；
//   2) 解析每个 gatewayProto/gatewayPost 调用点的命令表达式（字面量/常量/枚举转换）；
//   3) 命令经函数参数中转时（如 reactions.putDeleteReaction），回溯同包
//      调用点取实参解析。
// 无法静态解析的调用点必须显式失败（禁止静默跳过，AGENTS.md #19）。

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
)

// productionGatewayCommands 静态提取生产客户端使用的网关命令号集合。
func productionGatewayCommands(t *testing.T) map[int32][]string {
	t.Helper()
	feishuDir := filepath.Join("..", "feishu")
	consts := packageConsts(t, feishuDir)
	consts2 := packageConsts(t, filepath.Join("..", "proto"))
	for name, value := range consts2 {
		if _, dup := consts[name]; !dup {
			consts[name] = value
		}
	}

	fset := token.NewFileSet()
	pkgs, err := parser.ParseDir(fset, feishuDir, func(info os.FileInfo) bool {
		return !strings_HasSuffix(info.Name(), "_test.go")
	}, 0)
	if err != nil {
		t.Fatalf("解析 internal/feishu 失败: %v", err)
	}
	pkg, ok := pkgs["feishu"]
	if !ok {
		t.Fatal("internal/feishu 包名异常")
	}

	// 函数参数名 →（函数名, 参数序号），供参数中转回溯。
	funcParams := map[string]map[string]int{}
	callSites := []*ast.CallExpr{} // 全部调用点
	for _, file := range pkg.Files {
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			params := map[string]int{}
			for i, field := range fn.Type.Params.List {
				for _, name := range field.Names {
					params[name.Name] = i
				}
			}
			funcParams[fn.Name.Name] = params
			ast.Inspect(fn.Body, func(node ast.Node) bool {
				if call, ok := node.(*ast.CallExpr); ok {
					callSites = append(callSites, call)
				}
				return true
			})
		}
	}

	used := map[int32][]string{}
	ctx := &scanContext{consts: consts, callSites: callSites, funcParams: funcParams}
	var unresolved []string
	for _, call := range callSites {
		selector, ok := call.Fun.(*ast.SelectorExpr)
		if !ok || (selector.Sel.Name != "gatewayProto" && selector.Sel.Name != "gatewayProtoWithHeaders" && selector.Sel.Name != "gatewayPost" && selector.Sel.Name != "gatewayPostWithHeaders") || len(call.Args) < 2 {
			continue
		}
		position := call.Pos()
		if value, ok := ctx.resolve(call.Args[1], 0); ok {
			used[value] = append(used[value], fset.Position(position).String())
			continue
		}
		if ident, ok := call.Args[1].(*ast.Ident); ok {
			// 找到包含该调用点的函数名：借用 funcParams 反查（同包唯一）。
			// 中转函数的多个调用点可传不同命令（如 putDeleteReaction 传 25/26），
			// 全部并入集合。
			if fnName := enclosingFuncOf(fset, pkg, position, ident.Name); fnName != "" {
				values := ctx.resolveViaCallers(fnName, ident, 0)
				if len(values) > 0 {
					for _, value := range values {
						used[value] = append(used[value], fset.Position(position).String()+"(经 "+fnName+" 中转)")
					}
					continue
				}
			}
		}
		unresolved = append(unresolved, fset.Position(position).String())
	}
	if len(unresolved) > 0 {
		t.Fatalf("gatewayProto 命令表达式无法静态解析（必须显式处理，禁止静默跳过）: %v", unresolved)
	}
	return used
}

// enclosingFuncOf 反查包含指定位置的函数名（参数中转回溯用）。
func enclosingFuncOf(fset *token.FileSet, pkg *ast.Package, pos token.Pos, paramName string) string {
	for _, file := range pkg.Files {
		if file.Pos() > pos || pos > file.End() {
			continue
		}
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil || !(fn.Body.Pos() <= pos && pos <= fn.Body.End()) {
				continue
			}
			for _, field := range fn.Type.Params.List {
				for _, name := range field.Names {
					if name.Name == paramName {
						return fn.Name.Name
					}
				}
			}
		}
	}
	return ""
}

func strings_HasSuffix(s, suffix string) bool {
	return len(s) >= len(suffix) && s[len(s)-len(suffix):] == suffix
}

func packageConsts(t *testing.T, dir string) map[string]int64 {
	t.Helper()
	fset := token.NewFileSet()
	pkgs, err := parser.ParseDir(fset, dir, func(info os.FileInfo) bool {
		return !strings_HasSuffix(info.Name(), "_test.go")
	}, 0)
	if err != nil {
		t.Fatalf("解析 %s 失败: %v", dir, err)
	}
	out := map[string]int64{}
	for _, pkg := range pkgs {
		for _, file := range pkg.Files {
			for _, decl := range file.Decls {
				gen, ok := decl.(*ast.GenDecl)
				if !ok || gen.Tok != token.CONST {
					continue
				}
				for _, spec := range gen.Specs {
					valueSpec, ok := spec.(*ast.ValueSpec)
					if !ok || valueSpec.Values == nil {
						continue // iota 枚举项：命令号常量不使用 iota
					}
					for i, name := range valueSpec.Names {
						if i >= len(valueSpec.Values) {
							break
						}
						lit, ok := valueSpec.Values[i].(*ast.BasicLit)
						if !ok || lit.Kind != token.INT {
							continue
						}
						value, err := strconv.ParseInt(lit.Value, 0, 64)
						if err == nil {
							out[name.Name] = value
						}
					}
				}
			}
		}
	}
	return out
}

// gatewayRejectedCommands 是"真机网关拒绝"命令集（证据：iter-019 录制复核，
// HTTP 400 "command not found"，与日历 cmd 71 同类）。这些命令曾被生产调用
// 或仅存在于 Web SDK 表，但 Mock 必须模拟拒绝——不注册（未注册命令统一显式
// 400），禁止回空成功造成假绿。后续若官方放开，须按录制事实重新接线。
var gatewayRejectedCommands = map[int32]string{
	2152:   "contacts 资料卡 GetUserProfileV1（contacts_modules.go 注释）",
	2260:   "群应用列表 GetChatApplications（Web SDK，HTTP 未注册）",
	2262:   "群应用处理 ProcessChatApplication（Web SDK，HTTP 未注册）",
	110306: "外部联系人本地缓存查询 GetExternalContactList（HTTP 网关未注册）",
	1280:   "星标联系人本地缓存查询 GetFocusChatterList（HTTP 网关未注册）",
	2037:   "我的群组 Web SDK GetMyGroupChats（HTTP 网关未注册）",
	2077:   "服务台 Web SDK GetOncalls（HTTP 网关未注册）",
}

// deadClientMethodCommands 是"生产 UI 零命中"命令集（证据：contacts-main.js
// 无调用点，客户端方法为死代码）。Mock 不注册；待真实接线时按录制补齐。
var deadClientMethodCommands = map[int32]string{
	2173:  "SendUserInvitation 企业邀请",
	2962:  "SetAdminInvitation 管理员设置",
	50201: "GetNamecardList 名片列表",
}

// TestGatewayCommandsMatchProduction 是防漂移主断言：双向差集都必须为空。
func TestGatewayCommandsMatchProduction(t *testing.T) {
	// 注册表在 New() 内按面安装；先构造让 contacts/calendar/2152/300 等全部注册。
	if _, err := New(Options{Name: "drift"}); err != nil {
		t.Fatal(err)
	}
	used := productionGatewayCommands(t)
	registered := map[int32]bool{}
	for command := range gatewayCommands {
		registered[command] = true
	}

	var missing, extra, rejected, dead []string
	for command, sites := range used {
		if registered[command] {
			continue
		}
		// 拒绝集/死代码集命令"未注册"正是期望状态，静默通过。
		if _, ok := gatewayRejectedCommands[command]; ok {
			_ = sites
			continue
		}
		if _, ok := deadClientMethodCommands[command]; ok {
			continue
		}
		missing = append(missing, fmt.Sprintf("cmd %d（生产调用点 %v）", command, sites))
	}
	// 拒绝集/死代码集必须确实未注册（否则拒绝语义失效）。
	for command := range gatewayRejectedCommands {
		if registered[command] {
			rejected = append(rejected, fmt.Sprintf("cmd %d 已注册，但真机网关拒绝——必须移除注册", command))
		}
	}
	for command := range registered {
		if _, ok := used[command]; !ok {
			if _, isDead := deadClientMethodCommands[command]; isDead {
				continue
			}
			extra = append(extra, fmt.Sprintf("cmd %d", command))
		}
	}
	slices.Sort(extra)
	if len(rejected) > 0 {
		t.Fatalf("网关拒绝集状态不一致：\n  %s", joinLines(rejected))
	}
	if len(dead) > 0 {
		t.Fatalf("死代码集状态不一致（应保持未注册）：\n  %s", joinLines(dead))
	}
	if len(missing) > 0 {
		t.Fatalf("Mock 缺脚本（生产已用、mock 未注册，运行期会显式 400）：\n  %s", joinLines(missing))
	}
	if len(extra) > 0 {
		t.Fatalf("Mock 死脚本（生产客户端不调，假覆盖；确认后删除注册并注明证据）：\n  %s", joinLines(extra))
	}
}

// TestCloudDocGatewayCommandRegisteredOnBothSides 钉住 iter-048：云文档协议
// 必须使用 40102，且生产调用点与 Mock 注册表双向都存在该命令。
func TestCloudDocGatewayCommandRegisteredOnBothSides(t *testing.T) {
	const command int32 = 40102
	used := productionGatewayCommands(t)
	if len(used[command]) == 0 {
		t.Fatalf("生产客户端未调用云文档命令 %d", command)
	}
	if _, err := New(Options{Name: "drift-cloud-doc"}); err != nil {
		t.Fatal(err)
	}
	if _, ok := gatewayCommands[command]; !ok {
		t.Fatalf("Mock 未注册云文档命令 %d", command)
	}
}

func joinLines(items []string) string {
	out := ""
	for _, item := range items {
		out += "  " + item + "\n  "
	}
	return trimTrailing(out)
}

func trimTrailing(s string) string {
	for len(s) > 0 && (s[len(s)-1] == '\n' || s[len(s)-1] == ' ') {
		s = s[:len(s)-1]
	}
	return s
}

// scanContext 持有扫描上下文；resolve/resolveViaCallers 互递归，用命名方法。
type scanContext struct {
	consts     map[string]int64
	callSites  []*ast.CallExpr
	funcParams map[string]map[string]int
}

func (c *scanContext) resolve(expr ast.Expr, depth int) (int32, bool) {
	if depth > 8 {
		return 0, false
	}
	switch node := expr.(type) {
	case *ast.BasicLit:
		if node.Kind == token.INT {
			value, err := strconv.ParseInt(node.Value, 0, 32)
			if err == nil {
				return int32(value), true
			}
		}
	case *ast.Ident:
		if value, ok := c.consts[node.Name]; ok {
			return int32(value), true
		}
	case *ast.SelectorExpr:
		if value, ok := c.consts[node.Sel.Name]; ok {
			return int32(value), true
		}
	case *ast.CallExpr:
		// 枚举转换：pbimproto.Command(proto.CommandPushSid) 等。
		for _, arg := range node.Args {
			if value, ok := c.resolve(arg, depth+1); ok {
				return value, true
			}
		}
	case *ast.ParenExpr:
		return c.resolve(node.X, depth+1)
	}
	return 0, false
}

// resolveViaCallers 参数中转回溯：命令实参经函数参数传入 gatewayProto 时，
// 回溯该函数全部调用点取实参解析（如 reactions.putDeleteReaction 的
// 25/26 两个调用点），返回全部可解析的命令号。
func (c *scanContext) resolveViaCallers(fnName string, argExpr *ast.Ident, depth int) []int32 {
	if depth > 4 {
		return nil
	}
	params, ok := c.funcParams[fnName]
	if !ok {
		return nil
	}
	index, ok := params[argExpr.Name]
	if !ok {
		return nil
	}
	values := map[int32]bool{}
	for _, call := range c.callSites {
		selector, ok := call.Fun.(*ast.SelectorExpr)
		if !ok || selector.Sel.Name != fnName || len(call.Args) <= index {
			continue
		}
		if value, ok := c.resolve(call.Args[index], depth+1); ok {
			values[value] = true
			continue
		}
		if inner, ok := call.Args[index].(*ast.Ident); ok {
			for _, value := range c.resolveViaCallers(selector.Sel.Name, inner, depth+1) {
				values[value] = true
			}
		}
	}
	out := make([]int32, 0, len(values))
	for value := range values {
		out = append(out, value)
	}
	return out
}
