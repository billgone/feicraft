package auth

// 登录链路脱敏诊断。
//
// 仅当环境变量 FEICRAFT_LOGIN_DEBUG=1（或 true）时，向 stderr 输出登录各步骤的
// 非秘密事实：步骤结果、cookie 数量/名称/域名/值长度、凭据 JSON 字节数等。
// 绝不输出 cookie 值、ticket、token、设备标识值或带参数的完整 URL；
// 名称与域名中的控制字符一律剔除，防止伪造日志行。
// 生产环境默认关闭，不影响任何登录行为。

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/qiangyt/FeiCraft/internal/model"
)

// loginDebugOut 是诊断输出目标；生产为 stderr，测试可替换为缓冲区捕获。
var loginDebugOut io.Writer = os.Stderr

// loginDebugEnabled 每次读取 FEICRAFT_LOGIN_DEBUG，取值 "1" 或 "true" 时开启。
func loginDebugEnabled() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("FEICRAFT_LOGIN_DEBUG"))) {
	case "1", "true":
		return true
	default:
		return false
	}
}

// loginDebugf 输出一条脱敏诊断行；调用方必须保证参数不含秘密值。
func loginDebugf(format string, args ...any) {
	if !loginDebugEnabled() {
		return
	}
	fmt.Fprintf(loginDebugOut, "feicraft-login-debug: "+format+"\n", args...)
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
