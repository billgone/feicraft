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
	"io"
	"os"
	"strings"

	"github.com/qiangyt/FeiCraft/internal/model"
)

// loginDebugOut 是诊断输出目标；生产为 stderr，测试可替换为缓冲区捕获。
var loginDebugOut io.Writer = os.Stderr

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
