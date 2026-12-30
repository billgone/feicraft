package auth_test

// 二维码登录最终化状态机回归。全部请求由内存假客户端承接，不访问真实飞书。

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/billgone/feicraft/internal/auth"
)

const (
	redirectURI = "https://open-dev.feishu.cn/next/messenger"
	localURI    = "https://accounts.feishu.cn/accounts/web/dual_domain/start_sync?bind=1"
	crossURI    = "https://open-dev.feishu.cn/accounts/web/dual_domain/finish?bind=2"
)

func initResponse() *http.Response {
	return jsonResponse(200, `{"code":0,"data":{"next_step":"qr_login_polling","step_info":{"token":"tok"}}}`,
		http.Header{"X-Flow-Key": {"flow-k"}, "Set-Cookie": {"passport_web_did=dev-init; Domain=feishu.cn; Path=/; Secure"}})
}

func enterAppPoll(mode, local, cross string) *http.Response {
	payload := map[string]any{"code": 0, "data": map[string]any{
		"next_step": "enter_app", "front_user_id": "不得使用",
		"step_info": map[string]any{"status": 0, "mode": mode, "local_login_uri": local, "cross_login_uri": cross},
	}}
	raw, _ := json.Marshal(payload)
	return pollingResponse(string(raw), "session=sess-partial; Path=/; Secure; HttpOnly")
}

func loginAppPoll() *http.Response {
	return pollingResponse(`{"code":0,"data":{"next_step":"login_app","front_user_id":"ou_wrong","user_id":"ou_final","flow_type":"qr","step_info":{"status":0}}}`,
		"session=sess-partial; Path=/; Secure; HttpOnly")
}

func TestQrEnterAppDirectlyRunsAllOfficialModesWithoutUserID(t *testing.T) {
	tests := []struct {
		name, mode, local, cross string
		wantPaths                []string
		wantSyncQuery            string
	}{
		{"redirect", "redirect", "https://accounts.feishu.cn/must-not-visit", crossURI, []string{"/accounts/web/dual_domain/finish"}, ""},
		{"proxy", "proxy", localURI, crossURI, []string{"/accounts/web/dual_domain/start_sync", "/accounts/web/dual_domain/finish"}, ""},
		{"dual_domain_sync", "dual_domain_sync", localURI, crossURI, []string{"/accounts/web/dual_domain/start_sync"}, "bind=1&redirect_uri=https%3A%2F%2Fopen-dev.feishu.cn%2Fnext%2Fmessenger"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := newScriptDoer(initResponse(), enterAppPoll(tt.mode, tt.local, tt.cross))
			for range tt.wantPaths {
				d.responses = append(d.responses, jsonResponse(200, `{}`, nil))
			}
			data, err := startFlow(t, d).Run(context.Background(), auth.QrRunOptions{})
			if err != nil {
				t.Fatalf("enter_app 最终化失败: %v", err)
			}
			if got := d.requestCount(); got != 2+len(tt.wantPaths) {
				t.Fatalf("请求数=%d，期望 %d（不得 POST /accounts/app）", got, 2+len(tt.wantPaths))
			}
			for i, path := range tt.wantPaths {
				req, _ := d.requestAt(i + 2)
				if req.Method != http.MethodGet || req.URL.Path != path {
					t.Fatalf("第 %d 跳=%s %s，期望 GET %s", i, req.Method, req.URL.Path, path)
				}
			}
			if tt.wantSyncQuery != "" {
				req, _ := d.requestAt(2)
				if req.URL.RawQuery != tt.wantSyncQuery {
					t.Fatalf("start_sync query=%q", req.URL.RawQuery)
				}
			}
			if len(data.Cookies) == 0 || data.Cookies[0].Value != "sess-partial" {
				t.Fatalf("未采纳最终化会话: %+v", data.Cookies)
			}
		})
	}
}

func TestQrLoginAppPostsRootParamsThenRunsResponseMode(t *testing.T) {
	tests := []struct {
		name     string
		app      string
		wantHost string
	}{
		{"无 next_step 时 data 根级", `{"code":0,"data":{"mode":"redirect","cross_login_uri":"` + crossURI + `"}}`, "open-dev.feishu.cn"},
		{"无 next_step 时 data 根级复数数组", `{"code":0,"data":{"mode":"redirect","cross_login_uris":["` + crossURI + `"]}}`, "open-dev.feishu.cn"},
		{"next_step=enter_app 时 data.step_info", `{"code":0,"data":{"next_step":"enter_app","step_info":{"mode":"redirect","cross_login_uri":"` + crossURI + `"}}}`, "open-dev.feishu.cn"},
		{"无 next_step 根级 cross 空消费 local", `{"code":0,"data":{"mode":"redirect","cross_login_uri":"","local_login_uri":"` + localURI + `"}}`, "accounts.feishu.cn"},
		{"next_step=enter_app cross null 消费 local", `{"code":0,"data":{"next_step":"enter_app","step_info":{"mode":"redirect","cross_login_uri":null,"local_login_uri":"` + localURI + `"}}}`, "accounts.feishu.cn"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := newScriptDoer(initResponse(), loginAppPoll(), jsonResponse(200, tt.app, nil), jsonResponse(200, `{}`, nil))
			data, err := startFlow(t, d).Run(context.Background(), auth.QrRunOptions{})
			if err != nil {
				t.Fatal(err)
			}
			if d.requestCount() != 4 {
				t.Fatalf("请求数=%d，期望 4", d.requestCount())
			}
			req, body := d.requestAt(2)
			if req.Method != http.MethodPost || req.URL.Path != "/accounts/app" {
				t.Fatalf("login_app 必须 POST /accounts/app: %s %s", req.Method, req.URL.Path)
			}
			if body != `{"user_id":"ou_final","flow_type":"qr"}` || strings.Contains(body, "ou_wrong") {
				t.Fatalf("请求体必须使用根级 user_id/flow_type: %q", body)
			}
			last, _ := d.requestAt(3)
			if last.URL.Host != tt.wantHost {
				t.Fatalf("未按响应 redirect 模式执行: %s", last.URL.Host)
			}
			if len(data.Cookies) == 0 {
				t.Fatal("未返回会话")
			}
		})
	}
}

func TestQrCrossURISelectionUsesPolicyThenWebOriginTieBreak(t *testing.T) {
	accountsCross := "https://accounts.feishu.cn/accounts/web/cross?token=hidden"
	openCross := "https://open.feishu.cn/accounts/web/cross?token=hidden"
	tests := []struct {
		name, fields string
		want         string
		wantErr      bool
	}{
		{"singular accounts 主机", `"cross_login_uri":"` + accountsCross + `"`, accountsCross, false},
		{"singular WebOrigin 主机", `"cross_login_uri":"` + crossURI + `"`, crossURI, false},
		{"singular open 主机", `"cross_login_uri":"` + openCross + `"`, openCross, false},
		{"plural 唯一合法项", `"cross_login_uris":["https://evil.test/secret","` + accountsCross + `"]`, accountsCross, false},
		{"plural 多个但 WebOrigin 唯一", `"cross_login_uris":["` + accountsCross + `","` + crossURI + `","` + openCross + `"]`, crossURI, false},
		{"plural 多个无 WebOrigin 歧义", `"cross_login_uris":["` + accountsCross + `","` + openCross + `"]`, "", true},
		{"非法主机", `"cross_login_uri":"https://evil.test/secret"`, "", true},
		{"相对 cross", `"cross_login_uri":"/accounts/web/cross?token=hidden"`, "https://accounts.feishu.cn/accounts/web/cross?token=hidden", false},
		{"越界协议相对", `"cross_login_uri":"//evil.test/secret"`, "", true},
		{"非法 scheme", `"cross_login_uri":"javascript:alert(1)"`, "", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			body := `{"code":0,"data":{"next_step":"enter_app","step_info":{"status":0,"mode":"redirect",` + tt.fields + `}}}`
			d := newScriptDoer(initResponse(), pollingResponse(body, "session=sess-partial; Path=/; Secure"))
			if !tt.wantErr {
				d.responses = append(d.responses, jsonResponse(200, `{}`, nil))
			}
			data, err := startFlow(t, d).Run(context.Background(), auth.QrRunOptions{})
			if tt.wantErr {
				if err == nil || !errors.Is(err, auth.ErrQrFlowAborted) || len(data.Cookies) != 0 {
					t.Fatalf("非法或歧义地址必须失败: data=%+v err=%v", data, err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			req, _ := d.requestAt(2)
			if req.URL.String() != tt.want {
				t.Fatalf("选择地址=%s，期望 %s", req.URL, tt.want)
			}
		})
	}
}

func TestQrRedirectEmptyURIsSkipNavigationButRequireSession(t *testing.T) {
	fields := []string{
		`"cross_login_uri":"","local_login_uri":""`,
		`"cross_login_uri":null,"local_login_uri":null`,
		``,
	}
	for _, field := range fields {
		stepInfo := `{"status":0,"mode":"redirect"`
		if field != "" {
			stepInfo += "," + field
		}
		stepInfo += "}"
		body := `{"code":0,"data":{"next_step":"enter_app","step_info":` + stepInfo + `}}`
		d := newScriptDoer(initResponse(), pollingResponse(body, "session=sess-partial; Path=/; Secure; HttpOnly"))
		data, err := startFlow(t, d).Run(context.Background(), auth.QrRunOptions{})
		if err != nil {
			t.Fatalf("空 redirect 应继续会话校验: %v", err)
		}
		if d.requestCount() != 2 {
			t.Fatalf("空 redirect 不得发送最终化 GET，请求数=%d", d.requestCount())
		}
		if len(data.Cookies) == 0 || data.Cookies[0].Value != "sess-partial" {
			t.Fatalf("空 redirect 应返回轮询会话: %+v", data.Cookies)
		}

		noSession := newScriptDoer(initResponse(), pollingResponse(body))
		if _, err := startFlow(t, noSession).Run(context.Background(), auth.QrRunOptions{}); err == nil {
			t.Fatal("空 redirect 无 session 仍必须失败")
		}
		if noSession.requestCount() != 2 {
			t.Fatalf("无 session 时也不得发送最终化 GET，请求数=%d", noSession.requestCount())
		}
	}
}

func TestQrRedirectWithoutCrossConsumesLocalAsOfficialHostBranch(t *testing.T) {
	tests := []struct {
		name, fields string
		wantErr      bool
		wantHost     string
		wantPath     string
	}{
		{"cross 空字符串使用 local", `"cross_login_uri":"","local_login_uri":"` + localURI + `"`, false, "accounts.feishu.cn", "/accounts/web/dual_domain/start_sync"},
		{"cross 缺失使用 local", `"local_login_uri":"` + localURI + `"`, false, "accounts.feishu.cn", "/accounts/web/dual_domain/start_sync"},
		{"cross null 使用 local", `"cross_login_uri":null,"local_login_uri":"` + localURI + `"`, false, "accounts.feishu.cn", "/accounts/web/dual_domain/start_sync"},
		{"相对 local 合法", `"cross_login_uri":"","local_login_uri":"/accounts/web/dual_domain/start_sync?bind=1"`, false, "accounts.feishu.cn", "/accounts/web/dual_domain/start_sync"},
		{"local 越界主机", `"cross_login_uri":"","local_login_uri":"https://evil.test/secret"`, true, "", ""},
		{"local 非 HTTPS", `"cross_login_uri":"","local_login_uri":"http://accounts.feishu.cn/secret"`, true, "", ""},
		{"local 越界协议相对", `"cross_login_uri":"","local_login_uri":"//evil.test/secret"`, true, "", ""},
		{"plural 歧义不得回退 local", `"cross_login_uris":["` + crossURI + `","https://open-dev.feishu.cn/other"],"local_login_uri":"` + localURI + `"`, true, "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			body := `{"code":0,"data":{"next_step":"enter_app","step_info":{"status":0,"mode":"redirect",` + tt.fields + `}}}`
			d := newScriptDoer(initResponse(), pollingResponse(body, "session=sess-partial; Path=/; Secure"))
			if !tt.wantErr {
				d.responses = append(d.responses, jsonResponse(200, `{}`, nil))
			}
			data, err := startFlow(t, d).Run(context.Background(), auth.QrRunOptions{})
			if tt.wantErr {
				if err == nil || !errors.Is(err, auth.ErrQrFlowAborted) || len(data.Cookies) != 0 {
					t.Fatalf("redirect 无可用 cross/local 必须失败: data=%+v err=%v", data, err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			req, _ := d.requestAt(2)
			if req.URL.Host != tt.wantHost || req.URL.Path != tt.wantPath {
				t.Fatalf("redirect else 未消费 local: %s", req.URL)
			}
		})
	}
}

func TestQrRelativeLocalFinalizationResolvesAgainstAccountsOrigin(t *testing.T) {
	body := `{"code":0,"data":{"next_step":"enter_app","step_info":{"status":0,"mode":"dual_domain_sync","local_login_uri":"/accounts/web/dual_domain/start_sync?bind=1"}}}`
	d := newScriptDoer(initResponse(), pollingResponse(body, "session=sess-partial; Path=/; Secure"), jsonResponse(200, `{}`, nil))
	if _, err := startFlow(t, d).Run(context.Background(), auth.QrRunOptions{}); err != nil {
		t.Fatal(err)
	}
	req, _ := d.requestAt(2)
	if req.URL.Host != "accounts.feishu.cn" || req.URL.Path != "/accounts/web/dual_domain/start_sync" {
		t.Fatalf("相对 local 未基于 accounts 解析: %s", req.URL)
	}
}

func TestQrRedirectAcceptsCrossLoginURIsVariantDeterministically(t *testing.T) {
	tests := []struct {
		name, cross string
		wantErr     bool
	}{
		{"复数字符串", `"cross_login_uris":"` + crossURI + `"`, false},
		{"复数数组唯一可用", `"cross_login_uris":["https://evil.test/secret","` + crossURI + `"]`, false},
		{"同区域多个歧义", `"cross_login_uris":["` + crossURI + `","https://open-dev.feishu.cn/other"]`, true},
		{"复数对象非法", `"cross_login_uris":{"uri":"` + crossURI + `"}`, true},
		{"复数数字非法", `"cross_login_uris":123`, true},
		{"复数数组混合非法", `"cross_login_uris":["` + crossURI + `",123]`, true},
		{"singular 类型非法", `"cross_login_uri":123`, true},
		{"local 类型非法", `"local_login_uri":123`, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			body := `{"code":0,"data":{"next_step":"enter_app","step_info":{"status":0,"mode":"redirect",` + tt.cross + `}}}`
			d := newScriptDoer(initResponse(), pollingResponse(body, "session=sess-partial; Path=/; Secure"))
			if !tt.wantErr {
				d.responses = append(d.responses, jsonResponse(200, `{}`, nil))
			}
			data, err := startFlow(t, d).Run(context.Background(), auth.QrRunOptions{})
			if tt.wantErr {
				if err == nil || !errors.Is(err, auth.ErrQrFlowAborted) || len(data.Cookies) != 0 {
					t.Fatalf("非法或歧义跨域地址必须失败: data=%+v err=%v", data, err)
				}
				if strings.Contains(err.Error(), "evil.test") || strings.Contains(err.Error(), "secret") {
					t.Fatalf("错误泄露地址: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			req, _ := d.requestAt(2)
			if req.URL.String() != crossURI {
				t.Fatalf("未选择唯一可用跨域地址: %s", req.URL)
			}
		})
	}
}

func TestQrFinalizationTreatsNullUnusedFieldsAsMissing(t *testing.T) {
	tests := []struct {
		name, mode, fields string
		wantErr            bool
		wantPath           string
	}{
		{"redirect 忽略 local null 且使用 singular", "redirect", `"local_login_uri":null,"cross_login_uri":"` + crossURI + `"`, false, "/accounts/web/dual_domain/finish"},
		{"redirect 忽略 local null 且使用 plural", "redirect", `"local_login_uri":null,"cross_login_uris":["` + crossURI + `"]`, false, "/accounts/web/dual_domain/finish"},
		{"dual 忽略 cross null", "dual_domain_sync", `"local_login_uri":"` + localURI + `","cross_login_uri":null`, false, "/accounts/web/dual_domain/start_sync"},
		{"dual 忽略 plural null", "dual_domain_sync", `"local_login_uri":"` + localURI + `","cross_login_uris":null`, false, "/accounts/web/dual_domain/start_sync"},
		{"proxy local null 失败", "proxy", `"local_login_uri":null,"cross_login_uri":"` + crossURI + `"`, true, ""},
		{"redirect local 非 null 错误类型仍失败", "redirect", `"local_login_uri":123,"cross_login_uri":"` + crossURI + `"`, true, ""},
		{"dual cross 非 null 错误类型仍失败", "dual_domain_sync", `"local_login_uri":"` + localURI + `","cross_login_uri":123`, true, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			body := `{"code":0,"data":{"next_step":"enter_app","step_info":{"status":0,"mode":"` + tt.mode + `",` + tt.fields + `}}}`
			d := newScriptDoer(initResponse(), pollingResponse(body, "session=sess-partial; Path=/; Secure"))
			if !tt.wantErr {
				d.responses = append(d.responses, jsonResponse(200, `{}`, nil))
			}
			data, err := startFlow(t, d).Run(context.Background(), auth.QrRunOptions{})
			if tt.wantErr {
				if err == nil || !errors.Is(err, auth.ErrQrFlowAborted) || len(data.Cookies) != 0 {
					t.Fatalf("模式必需地址缺失或类型非法必须失败: data=%+v err=%v", data, err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			req, _ := d.requestAt(2)
			if req.URL.Path != tt.wantPath {
				t.Fatalf("最终化路径=%s，期望 %s", req.URL.Path, tt.wantPath)
			}
		})
	}
}

func TestQrDualDomainSyncPreservesExistingRedirectURI(t *testing.T) {
	uri := localURI + "&redirect_uri=https%3A%2F%2Fopen-dev.feishu.cn%2Fexisting"
	d := newScriptDoer(initResponse(), enterAppPoll("dual_domain_sync", uri, crossURI), jsonResponse(200, `{}`, nil))
	if _, err := startFlow(t, d).Run(context.Background(), auth.QrRunOptions{}); err != nil {
		t.Fatal(err)
	}
	req, _ := d.requestAt(2)
	if req.URL.Query().Get("redirect_uri") != "https://open-dev.feishu.cn/existing" {
		t.Fatalf("已有 redirect_uri 被覆盖: %q", req.URL.RawQuery)
	}
}

func TestQrDualDomainSyncMatchesStartSyncPathVariants(t *testing.T) {
	uri := "https://accounts.feishu.cn/prefix/accounts/web/dual_domain/start_sync/complete?bind=1"
	d := newScriptDoer(initResponse(), enterAppPoll("dual_domain_sync", uri, crossURI), jsonResponse(200, `{}`, nil))
	if _, err := startFlow(t, d).Run(context.Background(), auth.QrRunOptions{}); err != nil {
		t.Fatal(err)
	}
	req, _ := d.requestAt(2)
	if req.URL.Query().Get("redirect_uri") != redirectURI {
		t.Fatalf("start_sync 路径变体未补齐 redirect_uri: %q", req.URL.RawQuery)
	}
}

func TestQrLoginAppRequiresRootParamsAndDoesNotUseFrontUserID(t *testing.T) {
	for _, body := range []string{
		`{"code":0,"data":{"next_step":"login_app","front_user_id":"ou_front","flow_type":"qr"}}`,
		`{"code":0,"data":{"next_step":"login_app","user_id":"ou_user"}}`,
	} {
		d := newScriptDoer(initResponse(), pollingResponse(body, "session=sess-partial; Path=/; Secure"))
		if _, err := startFlow(t, d).Run(context.Background(), auth.QrRunOptions{}); err == nil || !errors.Is(err, auth.ErrQrFlowAborted) {
			t.Fatalf("login_app 缺根级参数必须失败: %v", err)
		}
		if d.requestCount() != 2 {
			t.Fatalf("缺参数不得 POST /accounts/app: %d", d.requestCount())
		}
	}
}

func TestQrFinalizationCollectsCookiesOnEveryHop(t *testing.T) {
	d := newScriptDoer(initResponse(), enterAppPoll("dual_domain_sync", localURI, crossURI),
		jsonResponse(302, ``, http.Header{"Location": {"/accounts/page/login?finish=1"}, "Set-Cookie": {"session=sess-final; Domain=feishu.cn; Path=/; Secure"}}),
		jsonResponse(200, `{}`, http.Header{"Set-Cookie": {"swp_csrf_token=csrf-final; Domain=feishu.cn; Path=/; Secure"}}))
	data, err := startFlow(t, d).Run(context.Background(), auth.QrRunOptions{})
	if err != nil {
		t.Fatal(err)
	}
	req, _ := d.requestAt(3)
	if c, err := req.Cookie("session"); err != nil || c.Value != "sess-final" {
		t.Fatalf("第二跳未携带第一跳收集的 session: %v", err)
	}
	if data.CSRFToken != "csrf-final" {
		t.Fatalf("末跳 cookie 未收集: %q", data.CSRFToken)
	}
}

func TestQrProxySharesFiveHopBudgetAcrossBothChains(t *testing.T) {
	d := newScriptDoer(initResponse(), enterAppPoll("proxy", localURI, crossURI))
	for i := 0; i < 6; i++ {
		next := fmt.Sprintf("https://accounts.feishu.cn/local/%d", i)
		if i >= 3 {
			next = crossURI
		}
		d.responses = append(d.responses, jsonResponse(302, ``, http.Header{"Location": {next}}))
	}
	if _, err := startFlow(t, d).Run(context.Background(), auth.QrRunOptions{}); err == nil {
		t.Fatal("proxy 两条链合计超过五跳必须失败")
	}
	if d.requestCount() != 7 {
		t.Fatalf("最终化请求总数必须限制为五，实际 %d", d.requestCount())
	}
}

func TestQrPollingStatusZeroIsNotAnOfficialSuccessExit(t *testing.T) {
	d := newScriptDoer(initResponse(), pollingResponse(`{"code":0,"data":{"next_step":"qr_login_polling","step_info":{"status":0}}}`,
		"session=sess-partial; Path=/; Secure"))
	if _, err := startFlow(t, d).Run(context.Background(), auth.QrRunOptions{}); err == nil || !errors.Is(err, auth.ErrQrFlowAborted) {
		t.Fatalf("官方轮询没有 status=0 成功出口，必须失败: %v", err)
	}
	if d.requestCount() != 2 {
		t.Fatalf("不得补造最终化请求: %d", d.requestCount())
	}
}

func TestQrFinalizationRejectsProtocolViolationsWithoutPartialSuccess(t *testing.T) {
	tests := []struct{ name, next, mode, local, cross string }{
		{"未知步骤", "future_step", "redirect", localURI, crossURI},
		{"用户列表", "user_list", "redirect", localURI, crossURI},
		{"未知模式", "enter_app", "future_mode", localURI, crossURI},
		{"proxy 缺 local", "enter_app", "proxy", "", crossURI},
		{"proxy 缺 cross", "enter_app", "proxy", localURI, ""},
		{"sync 缺 local", "enter_app", "dual_domain_sync", "", crossURI},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := newScriptDoer(initResponse())
			if tt.next == "enter_app" {
				d.responses = append(d.responses, enterAppPoll(tt.mode, tt.local, tt.cross))
			} else {
				d.responses = append(d.responses, pollingResponse(fmt.Sprintf(`{"code":0,"data":{"next_step":%q,"step_info":{"status":0}}}`, tt.next), "session=sess-partial; Path=/; Secure"))
			}
			data, err := startFlow(t, d).Run(context.Background(), auth.QrRunOptions{})
			if err == nil || !errors.Is(err, auth.ErrQrFlowAborted) || len(data.Cookies) != 0 {
				t.Fatalf("必须类型化失败且不返回部分会话: data=%+v err=%v", data, err)
			}
			if strings.Contains(err.Error(), "sess-partial") || strings.Contains(err.Error(), "accounts.feishu.cn") {
				t.Fatalf("错误包含秘密或完整地址: %v", err)
			}
			if d.requestCount() != 2 {
				t.Fatalf("协议拒绝后不得继续请求: %d", d.requestCount())
			}
		})
	}
}

func TestQrFinalizationRejectsUnsafeURLs(t *testing.T) {
	unsafe := []string{
		"http://accounts.feishu.cn/x", "https://user:pass@accounts.feishu.cn/x", "https://accounts.feishu.cn:444/x",
		"https://accounts.feishu.cn.evil.test/x", "https://127.0.0.1/x", "https://[::1]/x", "https://10.0.0.1/x",
		"https://192.168.1.1/x", "https://169.254.169.254/x", "https://localhost/x", "https://0x7f000001/x",
		"https://accounts.feishu.cn/\r\nx", "https://accounts.feishu.cn/\x00x",
	}
	for _, uri := range unsafe {
		t.Run(uri, func(t *testing.T) {
			d := newScriptDoer(initResponse(), enterAppPoll("redirect", localURI, uri))
			_, err := startFlow(t, d).Run(context.Background(), auth.QrRunOptions{})
			if err == nil || !errors.Is(err, auth.ErrQrFlowAborted) {
				t.Fatalf("危险 URI 必须失败: %v", err)
			}
			if d.requestCount() != 2 {
				t.Fatalf("危险 URI 不得发送请求: %d", d.requestCount())
			}
			for _, secret := range []string{"user:pass", "127.0.0.1", "10.0.0.1", "169.254", "localhost"} {
				if strings.Contains(err.Error(), secret) {
					t.Fatalf("错误泄露 URI: %v", err)
				}
			}
		})
	}
}

func TestQrFinalizationRejectsRedirectFailures(t *testing.T) {
	tests := []struct {
		name string
		make func() *http.Response
	}{
		{"HTTP 错误", func() *http.Response { return jsonResponse(500, `secret-body`, nil) }},
		{"缺 Location", func() *http.Response { return jsonResponse(302, ``, nil) }},
		{"越界 Location", func() *http.Response {
			return jsonResponse(302, ``, http.Header{"Location": {"https://evil.test/x?ticket=secret"}})
		}},
		{"循环", func() *http.Response {
			return jsonResponse(302, ``, http.Header{"Location": {crossURI}})
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			first := tt.make()
			if tt.name == "循环" {
				first.Header.Set("Location", localURI)
			}
			d := newScriptDoer(initResponse(), enterAppPoll("redirect", localURI, crossURI), first, jsonResponse(302, ``, http.Header{"Location": {crossURI}}))
			data, err := startFlow(t, d).Run(context.Background(), auth.QrRunOptions{})
			if err == nil || !errors.Is(err, auth.ErrQrFlowAborted) || len(data.Cookies) != 0 {
				t.Fatalf("跳转失败必须终止: data=%+v err=%v", data, err)
			}
			for _, secret := range []string{"secret-body", "evil.test", "ticket=secret", crossURI} {
				if strings.Contains(err.Error(), secret) {
					t.Fatalf("错误泄露响应或 URL: %v", err)
				}
			}
		})
	}
}

func TestQrFinalizationRedirectBudgetIsFiveRequests(t *testing.T) {
	d := newScriptDoer(initResponse(), enterAppPoll("redirect", localURI, crossURI))
	for i := 0; i < 6; i++ {
		d.responses = append(d.responses, jsonResponse(302, ``, http.Header{"Location": {fmt.Sprintf("https://open-dev.feishu.cn/hop/%d", i)}}))
	}
	if _, err := startFlow(t, d).Run(context.Background(), auth.QrRunOptions{}); err == nil {
		t.Fatal("第六跳必须失败")
	}
	if d.requestCount() != 7 {
		t.Fatalf("最多五个最终化请求，实际 %d", d.requestCount())
	}
}

func TestQrCookiesRejectForeignDomainAndSendByScope(t *testing.T) {
	d := newScriptDoer(initResponse(), pollingResponse(`{"code":0,"data":{"next_step":"qr_login_polling","step_info":{"status":1}}}`,
		"session=sess-ok; Path=/; Secure",
		"path_only=no; Path=/other",
		"expired=no; Path=/; Max-Age=0",
		"foreign=no; Domain=evil.test; Path=/",
		"public=no; Domain=com; Path=/",
	), pollingResponse(`{"code":0,"data":{"next_step":"qr_login_polling","step_info":{"status":2}}}`))
	flow := startFlow(t, d)
	if _, err := flow.Poll(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := flow.Poll(context.Background()); err != nil {
		t.Fatal(err)
	}
	req, _ := d.requestAt(2)
	header := req.Header.Get("Cookie")
	if !strings.Contains(header, "session=sess-ok") || strings.Contains(header, "path_only") || strings.Contains(header, "expired") || strings.Contains(header, "foreign") || strings.Contains(header, "public") {
		t.Fatalf("cookie 发送范围错误: %q", header)
	}
	data, err := flow.Session()
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range data.Cookies {
		if c.Name == "foreign" || c.Name == "public" {
			t.Fatalf("非法 cookie 域被收集: %+v", c)
		}
	}
}

func TestQrFinalizationCollectsCompanionDomainCookiesInFeishuRegion(t *testing.T) {
	d := newScriptDoer(initResponse(), enterAppPoll("redirect", localURI, crossURI), jsonResponse(200, `{}`, http.Header{"Set-Cookie": {
		"passport_trace_id=trace; Domain=larkoffice.com; Path=/; Secure",
		"foreign=no; Domain=evil.test; Path=/",
	}}))
	data, err := startFlow(t, d).Run(context.Background(), auth.QrRunOptions{})
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, c := range data.Cookies {
		if c.Name == "passport_trace_id" && c.Domain == "larkoffice.com" {
			found = true
		}
		if c.Name == "foreign" {
			t.Fatal("无关伴随域被收集")
		}
	}
	if !found {
		t.Fatal("Feishu 区域最终化未收集真机已证实的 larkoffice.com 伴随 cookie")
	}
}

func TestQrCompanionDomainIsNotAcceptedInLarkRegion(t *testing.T) {
	region, _ := auth.RegionByName("lark")
	d := newScriptDoer(
		jsonResponse(200, `{"code":0,"data":{"step_info":{"token":"tok"}}}`, http.Header{"X-Flow-Key": {"k"}}),
		pollingResponse(`{"code":0,"data":{"next_step":"enter_app","step_info":{"mode":"redirect","cross_login_uri":"https://open-dev.larksuite.com/next/messenger"}}}`, "session=s; Path=/; Secure"),
		jsonResponse(200, `{}`, http.Header{"Set-Cookie": {"passport_trace_id=trace; Domain=larkoffice.com; Path=/; Secure"}}))
	flow, err := auth.StartQrLogin(context.Background(), auth.QrLoginOptions{Region: region, HTTP: d})
	if err != nil {
		t.Fatal(err)
	}
	data, err := flow.Run(context.Background(), auth.QrRunOptions{})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range data.Cookies {
		if c.Domain == "larkoffice.com" {
			t.Fatal("Lark 区域不得接受 Feishu 专属伴随域")
		}
	}
}

func TestQrFinalizationHTTPFailureDoesNotReturnPartialSession(t *testing.T) {
	d := newScriptDoer(initResponse(), loginAppPoll(), jsonResponse(200, `{"code":4401,"message":"ticket=secret"}`, nil))
	data, err := startFlow(t, d).Run(context.Background(), auth.QrRunOptions{})
	if err == nil || len(data.Cookies) != 0 || strings.Contains(err.Error(), "secret") {
		t.Fatalf("进应用拒绝必须失败且脱敏: data=%+v err=%v", data, err)
	}
}
