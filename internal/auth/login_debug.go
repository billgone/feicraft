package auth

// 登录链路脱敏诊断。
//
// 默认向 stderr 输出登录各步骤的非秘密事实：步骤结果、cookie 数量/名称/域名/
// 值长度、凭据 JSON 字节数等。绝不输出 cookie 值、ticket、token、设备标识值
// 或带参数的完整 URL；名称与域名中的控制字符一律剔除，防止伪造日志行。
// 显式设置 FEICRAFT_LOGIN_DEBUG=0/false/off 可关闭输出。

import (
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strings"

	"github.com/billgone/feicraft/internal/logging"
	"github.com/billgone/feicraft/internal/model"
)

// loginDebugEnabled 默认开启（真机排障要求）；显式设置
// FEICRAFT_LOGIN_DEBUG=0/false/off 时关闭。
func loginDebugEnabled() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("FEICRAFT_LOGIN_DEBUG"))) {
	case "0", "false", "off":
		return false
	default:
		return true
	}
}

// loginDebugf 输出一条脱敏诊断记录；默认开启并记为 info，在应用默认 info
// 级别下可见。显式 warn/error 会按级别过滤；FEICRAFT_LOGIN_DEBUG 只控制本组件。
func loginDebugf(format string, args ...any) {
	if !loginDebugEnabled() {
		return
	}
	message := logging.RedactText(fmt.Sprintf(format, args...))
	logging.Component("login-debug").Info("feicraft-login-debug: " + message)
}

// debugSafe 剔除字符串中的控制字符，防止伪造诊断日志行。
func debugSafe(s string) string {
	return strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, s)
}

// cookieDebugSummary 把 cookie 的非秘密事实（名称/域名/值长度）拼成一行。
// 只含名称、域名与长度，绝不包含 cookie 值本身。
func cookieDebugSummary(cookies []model.StoredCookie) string {
	parts := make([]string, 0, len(cookies))
	for _, c := range cookies {
		parts = append(parts, fmt.Sprintf("%s@%s(len=%d)", debugSafe(c.Name), debugSafe(c.Domain), len(c.Value)))
	}
	return strings.Join(parts, ",")
}

// plainCredentialSize 返回会话数据的明文 JSON 字节数，仅用于诊断；失败返回 -1。
func plainCredentialSize(data model.SessionData) int {
	raw, err := json.Marshal(data)
	if err != nil {
		return -1
	}
	return len(raw)
}

// debugOptionalInt 把可空的服务端 code 渲染为诊断值；缺失显示 -。
func debugOptionalInt(code *int) string {
	if code == nil {
		return "-"
	}
	return fmt.Sprint(*code)
}

// debugMsg 把服务端声明的 message 渲染为诊断值：空值显示 -，非空剔除控制
// 字符并截断（只用于协议返回文本，绝不用于任何凭据）。
func debugMsg(msg string) string {
	if strings.TrimSpace(msg) == "" {
		return "-"
	}
	return truncateDebugText(msg, 200)
}

// debugJSONKeySummary 列出 JSON 对象的顶层键；对象值再列一层子键。只含键名，
// 绝不含任何值，供"响应缺少 ticket"类形状诊断定位信封差异。
// 非对象 JSON 返回空串。
func debugJSONKeySummary(raw []byte) string {
	var top map[string]json.RawMessage
	if json.Unmarshal(raw, &top) != nil {
		return ""
	}
	keys := make([]string, 0, len(top))
	for k, v := range top {
		var sub map[string]json.RawMessage
		if json.Unmarshal(v, &sub) == nil && len(sub) > 0 {
			subKeys := make([]string, 0, len(sub))
			for sk := range sub {
				subKeys = append(subKeys, debugSafe(sk))
			}
			sort.Strings(subKeys)
			keys = append(keys, debugSafe(k)+":"+strings.Join(subKeys, ","))
			continue
		}
		keys = append(keys, debugSafe(k))
	}
	sort.Strings(keys)
	return strings.Join(keys, ",")
}

// debugJSONKeysAt 列出 JSON 中指定路径对象的键名（按名称排序，不含任何值）；
// 路径缺失或中途不是对象时返回空串。供成功轮询 data/step_info 的键名形状
// 诊断，用于判定进应用参数是否嵌套在解析未覆盖的位置。
func debugJSONKeysAt(raw []byte, path ...string) string {
	var cur map[string]json.RawMessage
	if json.Unmarshal(raw, &cur) != nil {
		return ""
	}
	for _, p := range path {
		v, ok := cur[p]
		if !ok {
			return ""
		}
		// 注意：Unmarshal 到非 nil map 会合并键而不是替换，必须每次用全新
		// map 承接下一层对象，否则键名清单会混入上一层的键。
		var next map[string]json.RawMessage
		if json.Unmarshal(v, &next) != nil {
			return ""
		}
		cur = next
	}
	keys := make([]string, 0, len(cur))
	for k := range cur {
		keys = append(keys, debugSafe(k))
	}
	sort.Strings(keys)
	return strings.Join(keys, ",")
}
