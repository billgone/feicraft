// Package webview 提供复杂模块的受控 WebView 生命周期与安全边界。
package webview

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"

	"github.com/billgone/feicraft/internal/auth"
)

// Module 是允许使用 WebView 的复杂模块；核心聊天、联系人、会话与登录不在此列。
type Module string

const (
	ModuleDocuments Module = "documents"
	ModuleWorkplace Module = "workplace"
	ModuleCalendar  Module = "calendar"
	ModuleApprovals Module = "approvals"
)

// Label 返回原生导航壳使用的简体中文名称。
func (m Module) Label() string {
	switch m {
	case ModuleDocuments:
		return "文档"
	case ModuleWorkplace:
		return "工作台"
	case ModuleCalendar:
		return "日历"
	case ModuleApprovals:
		return "审批"
	default:
		return "模块"
	}
}

// Modules 返回允许的模块登记顺序。
func Modules() []Module {
	return []Module{ModuleDocuments, ModuleWorkplace, ModuleCalendar, ModuleApprovals}
}

// ErrOriginDenied 是统一的脱敏来源拒绝错误，绝不拼接原始 URL。
var ErrOriginDenied = errors.New("已拒绝不安全或未登记的链接来源")

// DefaultRoots 返回明确登记的模块入口；集成层必须显式选用，不会自动挂载。
// 真实入口与飞书 SSO 流程仍需 B-10 受控桌面评审。
func DefaultRoots(region auth.Region) map[Module]string {
	if region.Name == "lark" {
		return map[Module]string{
			ModuleDocuments: "https://docs.larksuite.com/",
			ModuleWorkplace: "https://base.larksuite.com/",
			ModuleCalendar:  "https://calendar.larksuite.com/",
			ModuleApprovals: "https://applink.larksuite.com/client/approval/",
		}
	}
	return map[Module]string{
		ModuleDocuments: "https://docs.feishu.cn/",
		ModuleWorkplace: "https://base.feishu.cn/",
		ModuleCalendar:  "https://calendar.feishu.cn/",
		ModuleApprovals: "https://applink.feishu.cn/client/approval/",
	}
}

// Policy 保存逐模块确切 HTTPS host 白名单，不接受通配符。
type Policy struct {
	roots  map[Module]*url.URL
	hosts  map[Module]string
	region auth.Region
}

// NewPolicy 校验并复制模块登记表。空登记表表示所有模块默认关闭。
func NewPolicy(roots map[Module]string) (Policy, error) {
	p := Policy{roots: map[Module]*url.URL{}, hosts: map[Module]string{}}
	for module, raw := range roots {
		if !knownModule(module) {
			return Policy{}, fmt.Errorf("未登记的 WebView 模块")
		}
		u, host, err := parseHTTPS(raw)
		if err != nil || host == "" || strings.Contains(raw, "*") {
			return Policy{}, fmt.Errorf("WebView 模块入口必须是确切 HTTPS 来源")
		}
		region, ok := policyRegion(host)
		if !ok {
			return Policy{}, fmt.Errorf("WebView 模块入口不在飞书或 Lark 区域")
		}
		if p.region.Name != "" && p.region.Name != region.Name {
			return Policy{}, fmt.Errorf("WebView 模块入口不能混合区域")
		}
		if _, exists := p.roots[module]; exists {
			return Policy{}, fmt.Errorf("WebView 模块入口重复")
		}
		p.region, p.roots[module], p.hosts[module] = region, u, host
	}
	if len(p.roots) == 0 {
		return Policy{}, fmt.Errorf("WebView 模块入口尚未登记")
	}
	return p, nil
}

func knownModule(m Module) bool {
	for _, candidate := range Modules() {
		if m == candidate {
			return true
		}
	}
	return false
}

func policyRegion(host string) (auth.Region, bool) {
	for _, name := range []string{"feishu", "lark"} {
		r := auth.Regions[name]
		if host == r.Domain || strings.HasSuffix(host, "."+r.Domain) {
			return r, true
		}
	}
	return auth.Region{}, false
}

// Region 返回登记表所属区域。
func (p Policy) Region() auth.Region { return p.region }

// Root 返回已登记的模块入口。
func (p Policy) Root(module Module) string {
	if u := p.roots[module]; u != nil {
		return u.String()
	}
	return ""
}

type DecisionKind int

const (
	DecisionDeny DecisionKind = iota
	DecisionInternal
	DecisionExternal
)

// Decision 表示一次导航的处置方式。Err 只包含固定脱敏文案。
type Decision struct {
	Kind DecisionKind
	URL  string
	Err  error
}

// Decide 统一校验初始加载、重定向、链接和新窗口请求。
func (p Policy) Decide(module Module, raw string) Decision {
	u, host, err := parseHTTPS(raw)
	if err != nil || host == "" {
		return Decision{Kind: DecisionDeny, Err: ErrOriginDenied}
	}
	if p.hosts[module] == host {
		root := p.roots[module]
		if root == nil || !strings.HasPrefix(u.Path, root.Path) {
			return Decision{Kind: DecisionDeny, Err: ErrOriginDenied}
		}
		return Decision{Kind: DecisionInternal, URL: u.String()}
	}
	// 飞书/Lark 的非本模块来源不能借“外部链接”绕过模块白名单。
	if _, feishu := policyRegion(host); feishu || strings.Contains(host, ".feishu.cn.") || strings.Contains(host, ".larksuite.com.") {
		return Decision{Kind: DecisionDeny, Err: ErrOriginDenied}
	}
	// 非白名单 HTTPS 页面只交给系统浏览器，绝不进入带登录态的 WebView。
	return Decision{Kind: DecisionExternal, URL: u.String()}
}

func parseHTTPS(raw string) (*url.URL, string, error) {
	if raw == "" || len(raw) > 8192 || strings.ContainsAny(raw, "\r\n\t") {
		return nil, "", ErrOriginDenied
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Opaque != "" || u.User != nil || u.Host == "" {
		return nil, "", ErrOriginDenied
	}
	if u.Port() != "" && u.Port() != "443" {
		return nil, "", ErrOriginDenied
	}
	host := strings.ToLower(u.Hostname())
	if host == "" || strings.HasSuffix(host, ".") || net.ParseIP(host) != nil {
		return nil, "", ErrOriginDenied
	}
	for _, label := range strings.Split(host, ".") {
		if label == "" || strings.HasPrefix(label, "-") || strings.HasSuffix(label, "-") {
			return nil, "", ErrOriginDenied
		}
	}
	return u, host, nil
}
