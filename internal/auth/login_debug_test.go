package auth

// 登录诊断辅助函数的直接回归：这些辅助函数负责把服务端可控文本渲染为
// "非秘密事实"（键名、长度、固定占位）。若控制字符剔除、键名排序或路径
// 遍历出错，诊断日志就可能被伪造或误导排障，因此逐项钉住行为。

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/billgone/feicraft/internal/model"
)

// 控制字符必须剔除，防止服务端可控文本伪造诊断日志行；普通文本（含中文）
// 必须原样保留。
func TestDebugSafeStripsControlCharacters(t *testing.T) {
	if got := debugSafe("a\x00b\nc\x7fd"); got != "abcd" {
		t.Fatalf("控制字符未剔除: %q", got)
	}
	if got := debugSafe("普通文本 ok"); got != "普通文本 ok" {
		t.Fatalf("普通文本被改动: %q", got)
	}
}

// cookie 摘要只含名称/域名/值长度，绝不包含 cookie 值本身。
func TestCookieDebugSummaryOnlyFactsNoValues(t *testing.T) {
	cookies := []model.StoredCookie{
		{Name: "sess", Domain: ".feishu.cn", Value: "secret-value-should-not-appear"},
		{Name: "c\x01ontrol", Domain: "d\nbad", Value: "v"},
	}
	got := cookieDebugSummary(cookies)
	if !strings.Contains(got, "sess@.feishu.cn(len=30)") || !strings.Contains(got, "control@dbad(len=1)") {
		t.Fatalf("摘要缺少预期事实: %q", got)
	}
	if strings.Contains(got, "secret-value") {
		t.Fatalf("cookie 摘要泄露值: %q", got)
	}
}

// plainCredentialSize 返回会话明文 JSON 的字节数，与实际 Marshal 长度一致。
func TestPlainCredentialSizeMatchesJSONLength(t *testing.T) {
	data := model.SessionData{DeviceID: "did", CSRFToken: "csrf"}
	raw, err := json.Marshal(data)
	if err != nil {
		t.Fatal(err)
	}
	if got := plainCredentialSize(data); got != len(raw) {
		t.Fatalf("plainCredentialSize = %d, want %d", got, len(raw))
	}
}

func TestDebugOptionalIntRendersMissingAsDash(t *testing.T) {
	if got := debugOptionalInt(nil); got != "-" {
		t.Fatalf("缺失 code 应显示 -: %q", got)
	}
	code := 4401
	if got := debugOptionalInt(&code); got != "4401" {
		t.Fatalf("code 渲染错误: %q", got)
	}
}

func TestDebugMsgRendersEmptyAsDashAndTruncates(t *testing.T) {
	for _, blank := range []string{"", "  \n\t"} {
		if got := debugMsg(blank); got != "-" {
			t.Fatalf("空白 message 应显示 -: %q", got)
		}
	}
	if got := debugMsg("被拒\x00原因"); got != "被拒原因" {
		t.Fatalf("message 控制字符未剔除: %q", got)
	}
	long := strings.Repeat("长", 300)
	if got := debugMsg(long); len([]rune(got)) != 200 {
		t.Fatalf("超长 message 未截断到 200 rune: %d", len([]rune(got)))
	}
}

func TestDebugJSONKeySummaryShapes(t *testing.T) {
	if got := debugJSONKeySummary([]byte("<html>not json")); got != "" {
		t.Fatalf("非 JSON 应返回空串: %q", got)
	}
	// 顶层键排序、对象值列一层子键、标量值只列键名、键内控制字符剔除。
	raw := `{"z":"scalar","a":{"y":1,"x":2},"b\tn":{"c":3}}`
	if got := debugJSONKeySummary([]byte(raw)); got != "a:x,y,bn:c,z" {
		t.Fatalf("键名形状 = %q, want a:x,y,bn:c,z", got)
	}
	// 空对象值不再展开子键。
	if got := debugJSONKeySummary([]byte(`{"e":{}}`)); got != "e" {
		t.Fatalf("空对象值应只列键名: %q", got)
	}
}

func TestDebugJSONKeysAtPathShapes(t *testing.T) {
	if got := debugJSONKeysAt([]byte("not json"), "data"); got != "" {
		t.Fatalf("非 JSON 应返回空串: %q", got)
	}
	doc := []byte(`{"code":0,"data":{"step_info":{"flow_type":1,"user_id":"u"},"other":true}}`)
	if got := debugJSONKeysAt(doc, "data", "step_info"); got != "flow_type,user_id" {
		t.Fatalf("嵌套路径键名 = %q, want flow_type,user_id", got)
	}
	if got := debugJSONKeysAt(doc, "data", "missing"); got != "" {
		t.Fatalf("路径缺失应返回空串: %q", got)
	}
	// 路径中途是标量（非对象）时返回空串，不得 panic。
	if got := debugJSONKeysAt(doc, "code"); got != "" {
		t.Fatalf("标量路径应返回空串: %q", got)
	}
	if got := debugJSONKeysAt(doc); got != "code,data" {
		t.Fatalf("无路径时列顶层键: %q", got)
	}
	// 逐层必须用全新 map 承接，键名不得混入上一层。
	mixed := []byte(`{"x":{"stale":1},"data":{"fresh":2}}`)
	if got := debugJSONKeysAt(mixed, "data"); got != "fresh" {
		t.Fatalf("下一层键名混入了上一层: %q", got)
	}
}
