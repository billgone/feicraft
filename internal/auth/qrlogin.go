package auth

// 二维码扫码登录协议层。
//
// 协议事实来自 D:\rea_feishu\scripts\probe_qrlogin_init.py 的实测探测与
// D:\rea_feishu\refer\LarkAgentX\larkx\auth.py 的行为观察（仅架构参考，未复制代码）：
//   - POST {accounts}/accounts/qrlogin/init，body {"redirect_uri": ...}；
//     响应 code=0、data.step_info.token，响应头 x-flow-key。
//   - POST {accounts}/accounts/qrlogin/polling，请求头 X-Flow-Key；
//     data.step_info.status：0=成功 1=等待扫码 2=已扫码待确认 3=已取消 4=错误 5=已过期。
//   - 用户在手机上确认后，session cookie 通过轮询响应的 Set-Cookie 下发给轮询方。
//
// 本层不依赖 GUI，HTTP 客户端与时钟均可注入，测试完全不访问真实飞书。

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/billgone/feicraft/internal/model"
)

const (
	qrMaxJSONBytes = 2 << 20
	// QrMaxRefreshes 是二维码过期后自动重新 Init 的最大次数，超过后报错。
	QrMaxRefreshes = 2
	// qrFinalizeMaxRedirects 限制最终化跳转链长度，防止异常服务器死循环。
	qrFinalizeMaxRedirects = 5
	// browserUserAgent 是登录与校验链路共用的浏览器样 UA。
	browserUserAgent = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/150.0.0.0 Safari/537.36"
)

// 终端登录 CLI（cmd/feicraft login）与桌面适配层据此外推简体中文失败原因。
var (
	// ErrQrTimedOut 表示在轮询截止时间内没有等到登录会话。
	ErrQrTimedOut = errors.New("QR login timed out without a session")
	// ErrQrRefreshBudgetExhausted 表示二维码过期刷新次数已用尽。
	ErrQrRefreshBudgetExhausted = errors.New("QR login expired after the maximum number of refreshes")
)

// QrPollStatus 是轮询响应中 step_info.status 的类型安全包装。
type QrPollStatus int

const (
	QrStatusSuccess  QrPollStatus = 0 // 登录成功
	QrStatusWaiting  QrPollStatus = 1 // 等待扫码
	QrStatusScanned  QrPollStatus = 2 // 已扫码待确认
	QrStatusCanceled QrPollStatus = 3 // 用户在手机上取消
	QrStatusError    QrPollStatus = 4 // 轮询错误
	QrStatusExpired  QrPollStatus = 5 // 二维码已过期
)

// QrLoginOptions 是 StartQrLogin 的注入点。Region 为空时使用默认区域（feishu）。
type QrLoginOptions struct {
	Region Region
	HTTP   HTTPDoer
	Now    func() time.Time
}

// QrLogin 是一次二维码登录流程：Init 拿到 token 与 flowKey，之后轮询推进状态。
// 对象可复用：过期刷新（Refresh）会就地替换令牌与二维码内容。
type QrLogin struct {
	region    Region
	http      HTTPDoer
	now       func() time.Time
	jar       map[string]model.StoredCookie // name+domain+path → cookie，最新覆盖
	token     string
	flowKey   string
	refreshes int
	// pendingFinalize 保存官方 next_step 对应的 EnterApp 步骤；nil 表示尚未进入最终化。
	pendingFinalize *qrEnterApp
	finalizing      bool
	finalizeHops    int
	finalizeSeen    map[string]bool
}

// qrEnterApp 承载服务端下发的步骤信息与 login_app 请求参数；参数不进入日志。
type qrEnterApp struct {
	Mode     string `json:"mode"`
	LocalURI string `json:"local_login_uri"`
	CrossURI string `json:"cross_login_uri"`
	Status   *int   `json:"status"`
	LoginApp bool   `json:"-"`
	UserID   string `json:"-"`
	FlowType string `json:"-"`

	crossCandidates []string
	crossURIKind    string
	crossURIsKind   string
	crossURIsCount  int
	localURIKind    string
}

// UnmarshalJSON 同时接受官方 singular 与真机复数字段。null 表示缺失，由 mode
// 分支决定该字段是否必需；非 null 错误类型与混合数组均为固定脱敏错误。
func (s *qrEnterApp) UnmarshalJSON(raw []byte) error {
	var wire struct {
		Mode      string          `json:"mode"`
		LocalURI  json.RawMessage `json:"local_login_uri"`
		CrossURI  json.RawMessage `json:"cross_login_uri"`
		CrossURIs json.RawMessage `json:"cross_login_uris"`
		Status    *int            `json:"status"`
	}
	if err := json.Unmarshal(raw, &wire); err != nil {
		return finalizeError("进应用步骤字段类型非法")
	}
	s.Mode, s.Status = wire.Mode, wire.Status
	s.crossCandidates, s.crossURIKind, s.crossURIsKind, s.crossURIsCount = nil, "missing", "missing", 0
	s.localURIKind = "missing"
	if len(wire.LocalURI) != 0 {
		if string(wire.LocalURI) == "null" {
			s.localURIKind = "null"
		} else {
			value, err := uriStringField(wire.LocalURI, "local_login_uri")
			if err != nil {
				return err
			}
			s.LocalURI, s.localURIKind = value, "string"
		}
	}
	if len(wire.CrossURI) != 0 {
		if string(wire.CrossURI) == "null" {
			s.crossURIKind = "null"
		} else {
			value, err := crossURIString(wire.CrossURI)
			if err != nil {
				return err
			}
			s.CrossURI, s.crossURIKind = value, "string"
			if value != "" {
				s.crossCandidates = append(s.crossCandidates, value)
			}
		}
	}
	if len(wire.CrossURIs) != 0 {
		if string(wire.CrossURIs) == "null" {
			s.crossURIsKind = "null"
		} else {
			values, kind, err := crossURIList(wire.CrossURIs)
			if err != nil {
				return err
			}
			s.crossCandidates = append(s.crossCandidates, values...)
			s.crossURIsKind, s.crossURIsCount = kind, len(values)
		}
	}
	return nil
}

func uriStringField(raw json.RawMessage, field string) (string, error) {
	var value string
	if string(raw) == "null" || json.Unmarshal(raw, &value) != nil {
		return "", finalizeError(field + " 类型非法")
	}
	return value, nil
}

func crossURIString(raw json.RawMessage) (string, error) {
	return uriStringField(raw, "cross_login_uri")
}

func crossURIList(raw json.RawMessage) ([]string, string, error) {
	if string(raw) == "null" {
		return nil, "invalid", finalizeError("cross_login_uris 类型非法")
	}
	var single string
	if err := json.Unmarshal(raw, &single); err == nil {
		if single == "" {
			return nil, "string", nil
		}
		return []string{single}, "string", nil
	}
	var items []json.RawMessage
	if err := json.Unmarshal(raw, &items); err != nil || string(raw) == "null" {
		return nil, "invalid", finalizeError("cross_login_uris 类型非法")
	}
	values := make([]string, 0, len(items))
	for _, item := range items {
		value, err := crossURIString(item)
		if err != nil {
			return nil, "array", finalizeError("cross_login_uris 数组元素类型非法")
		}
		if value != "" {
			values = append(values, value)
		}
	}
	return values, "array", nil
}

func (q *QrLogin) logCrossURIShape(step *qrEnterApp) {
	loginDebugf("最终化地址形状 mode=%s cross_login_uri=%s singular_len=%d cross_login_uris=%s count=%d local_login_uri=%s",
		safeFinalizeMode(step.Mode), debugSafe(step.crossURIKind), len(step.CrossURI), debugSafe(step.crossURIsKind), step.crossURIsCount, debugSafe(step.localURIKind))
}

type crossURICandidate struct {
	raw       string
	resolved  string
	host      string
	webOrigin bool
}

// resolveCrossURI 先执行区域 URL 安全校验；singular 非空时直接接受唯一合法项。
// plural 多个合法项时，仅用 WebOrigin 精确匹配消歧，仍歧义则失败。
func (q *QrLogin) resolveCrossURI(step *qrEnterApp) error {
	candidates := step.crossCandidates
	if step.CrossURI != "" {
		candidates = []string{step.CrossURI}
	}
	loginDebugf("候选地址总数 singular_len=%d total=%d", len(step.CrossURI), len(candidates))
	seen := map[string]bool{}
	var valid []crossURICandidate
	for _, raw := range candidates {
		candidate, category := q.inspectCrossCandidate(raw)
		loginDebugf("候选地址 host=%s result=%s", candidate.host, category)
		if category != "valid" || seen[candidate.resolved] {
			continue
		}
		seen[candidate.resolved] = true
		valid = append(valid, candidate)
	}
	web, _ := url.Parse(q.region.WebOrigin())
	var webMatches []crossURICandidate
	for _, candidate := range valid {
		u, _ := url.Parse(candidate.resolved)
		if candidate.webOrigin && u != nil && web != nil && u.Scheme == web.Scheme && strings.ToLower(u.Hostname()) == strings.ToLower(web.Hostname()) {
			webMatches = append(webMatches, candidate)
		}
	}
	var selected *crossURICandidate
	switch {
	case len(valid) == 1:
		selected = &valid[0]
	case len(valid) > 1 && len(webMatches) == 1:
		selected = &webMatches[0]
	}
	if selected == nil {
		result := "missing"
		if len(valid) > 1 {
			result = "ambiguous"
		}
		loginDebugf("候选选择 total=%d valid=%d web_origin=%d result=%s", len(candidates), len(valid), len(webMatches), result)
		return finalizeError("cross_login_uri 缺少唯一可用地址")
	}
	step.CrossURI = selected.resolved
	loginDebugf("候选选择 total=%d valid=%d web_origin=%d result=valid host=%s", len(candidates), len(valid), len(webMatches), selected.host)
	return nil
}

func (q *QrLogin) inspectCrossCandidate(raw string) (crossURICandidate, string) {
	candidate := crossURICandidate{raw: raw, host: "unparsed"}
	if raw == "" {
		return candidate, "url_policy"
	}
	u, err := url.Parse(raw)
	if err != nil {
		return candidate, "parse"
	}
	base, err := url.Parse(q.region.AccountsOrigin())
	if err != nil {
		return candidate, "parse"
	}
	if !u.IsAbs() {
		u = base.ResolveReference(u)
	}
	candidate.host = strings.ToLower(u.Hostname())
	if candidate.host == "" {
		candidate.host = "unparsed"
	}
	if err := validateFinalizeURL(u, q.region.Domain); err != nil {
		return candidate, "url_policy"
	}
	candidate.resolved = u.String()
	web, err := url.Parse(q.region.WebOrigin())
	candidate.webOrigin = err == nil && u.Scheme == web.Scheme && strings.ToLower(u.Hostname()) == strings.ToLower(web.Hostname())
	return candidate, "valid"
}

// StartQrLogin 执行 Init，创建登录流程。
func StartQrLogin(ctx context.Context, opts QrLoginOptions) (*QrLogin, error) {
	if opts.Region.Name == "" {
		opts.Region = DefaultRegion()
	}
	if opts.HTTP == nil {
		// 不自动跟随重定向：最终化跳转链必须手动逐跳收集 Set-Cookie。
		opts.HTTP = &http.Client{
			Timeout: 15 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		}
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	q := &QrLogin{region: opts.Region, http: opts.HTTP, now: opts.Now}
	if err := q.init(ctx); err != nil {
		return nil, err
	}
	return q, nil
}

// QRText 返回需要编码为二维码的文本：{"qrlogin":{"token":"..."}}（紧凑 JSON）。
func (q *QrLogin) QRText() string { return qrContent(q.token) }

// Refreshes 返回已经发生的过期刷新次数。
func (q *QrLogin) Refreshes() int { return q.refreshes }

// Region 返回本流程使用的区域。
func (q *QrLogin) Region() Region { return q.region }

func qrContent(token string) string {
	var payload struct {
		QrLogin struct {
			Token string `json:"token"`
		} `json:"qrlogin"`
	}
	payload.QrLogin.Token = token
	raw, err := json.Marshal(payload)
	if err != nil {
		return "" // token 来自 JSON 字符串字段，不会触发编组失败
	}
	return string(raw)
}

// init 请求 qrlogin/init，解析 token 与 x-flow-key，并收集响应 cookie。
func (q *QrLogin) init(ctx context.Context) error {
	body := `{"redirect_uri":` + mustJSONString(q.region.QrRedirectURI()) + `}`
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, q.region.AccountsOrigin()+"/accounts/qrlogin/init", strings.NewReader(body))
	if err != nil {
		return fmt.Errorf("build QR init request: %w", err)
	}
	q.applyQrHeaders(req, "")
	q.sendJarCookies(req)
	resp, err := q.http.Do(req)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		return errors.New("QR login init request failed")
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, qrMaxJSONBytes))
	if err != nil {
		return fmt.Errorf("read QR init response: %w", err)
	}
	q.collectCookies(resp, req.URL.Hostname())
	var out struct {
		Code *int   `json:"code"`
		Msg  string `json:"msg"`
		Data struct {
			NextStep string `json:"next_step"`
			StepInfo struct {
				Token string `json:"token"`
			} `json:"step_info"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return fmt.Errorf("decode QR init response: %w", err)
	}
	if out.Code == nil || *out.Code != 0 {
		return ErrQrInitRejected
	}
	token := strings.TrimSpace(out.Data.StepInfo.Token)
	if token == "" {
		return errors.New("QR login init returned no token")
	}
	q.token = token
	q.flowKey = resp.Header.Get("X-Flow-Key")
	if q.flowKey == "" {
		return errors.New("QR login init returned no flow key")
	}
	return nil
}

// Refresh 在二维码过期后就地重新 Init，最多 QrMaxRefreshes 次。
func (q *QrLogin) Refresh(ctx context.Context) error {
	if q.refreshes >= QrMaxRefreshes {
		return ErrQrRefreshBudgetExhausted
	}
	q.refreshes++
	return q.init(ctx)
}

// Poll 执行一次轮询。next_step 决定状态：qr_login_polling 继续轮询，
// enter_app 直接进入最终化，login_app 先请求 /accounts/app；其他步骤立即失败。
func (q *QrLogin) Poll(ctx context.Context) (QrPollStatus, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, q.region.AccountsOrigin()+"/accounts/qrlogin/polling", strings.NewReader("{}"))
	if err != nil {
		return 0, fmt.Errorf("build QR polling request: %w", err)
	}
	q.applyQrHeaders(req, q.flowKey)
	q.sendJarCookies(req)
	resp, err := q.http.Do(req)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return 0, ctxErr
		}
		return 0, errors.New("QR login polling request failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return 0, fmt.Errorf("%w: polling HTTP status %d", ErrQrPollingRejected, resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, qrMaxJSONBytes))
	if err != nil {
		return 0, fmt.Errorf("read QR polling response: %w", err)
	}
	q.collectCookies(resp, req.URL.Hostname())
	var out struct {
		Code *int `json:"code"`
		Data struct {
			NextStep string     `json:"next_step"`
			UserID   string     `json:"user_id"`
			FlowType string     `json:"flow_type"`
			StepInfo qrEnterApp `json:"step_info"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return 0, finalizeError("轮询响应 JSON 或字段类型非法")
	}
	if out.Code == nil || *out.Code != 0 {
		return 0, ErrQrPollingRejected
	}
	next := strings.TrimSpace(out.Data.NextStep)
	switch next {
	case "enter_app":
		loginDebugf("轮询结束 next_step=enter_app")
		step := out.Data.StepInfo
		step.Mode = strings.TrimSpace(step.Mode)
		step.LocalURI = strings.TrimSpace(step.LocalURI)
		q.logCrossURIShape(&step)
		if (step.Mode == "redirect" || step.Mode == "proxy") && (step.CrossURI != "" || len(step.crossCandidates) > 0) {
			if err := q.resolveCrossURI(&step); err != nil {
				return 0, err
			}
		}
		q.pendingFinalize = &step
		return QrStatusSuccess, nil
	case "login_app":
		loginDebugf("轮询结束 next_step=login_app")
		userID, flowType := strings.TrimSpace(out.Data.UserID), strings.TrimSpace(out.Data.FlowType)
		if userID == "" || flowType == "" {
			return 0, fmt.Errorf("%w: login_app 缺少根级 user_id 或 flow_type", ErrQrFlowAborted)
		}
		q.pendingFinalize = &qrEnterApp{LoginApp: true, UserID: userID, FlowType: flowType}
		return QrStatusSuccess, nil
	case "qr_login_polling":
		if out.Data.StepInfo.Status == nil {
			return QrStatusWaiting, nil
		}
		status := QrPollStatus(*out.Data.StepInfo.Status)
		switch status {
		case QrStatusWaiting, QrStatusScanned, QrStatusCanceled, QrStatusError, QrStatusExpired:
			return status, nil
		case QrStatusSuccess:
			// 官方轮询组件在仍处于 qr_login_polling 时没有成功出口；
			// 成功必须由 enter_app 或 login_app 驱动，不能把 status=0 当成功。
			return 0, fmt.Errorf("%w: qr_login_polling 返回 status=0", ErrQrFlowAborted)
		default:
			return QrStatusError, fmt.Errorf("%w: 未知轮询状态", ErrQrFlowAborted)
		}
	default:
		return 0, fmt.Errorf("%w: 不支持的 next_step", ErrQrFlowAborted)
	}
}

// jarCookies 返回 jar 中全部 cookie 的切片（无特定顺序）。
func (q *QrLogin) jarCookies() []model.StoredCookie {
	cookies := make([]model.StoredCookie, 0, len(q.jar))
	for _, c := range q.jar {
		cookies = append(cookies, c)
	}
	return cookies
}

// Session 在登录成功后收集 cookie jar 中的全部 cookie；缺少 session cookie 时报错。
// 返回的数据还没有经过 ticket/user-info 校验，调用方必须继续走 Service.Validate。
func (q *QrLogin) Session() (model.SessionData, error) {
	if !q.hasSessionCookie() {
		return model.SessionData{}, errors.New("QR login finished without a session cookie")
	}
	cookies := q.jarCookies()
	sort.Slice(cookies, func(i, j int) bool {
		a, b := cookies[i], cookies[j]
		if a.Domain != b.Domain {
			return a.Domain < b.Domain
		}
		if a.Path != b.Path {
			return a.Path < b.Path
		}
		return a.Name < b.Name
	})
	data := model.SessionData{Cookies: cookies, SavedAt: q.now()}
	data.DeviceID = cookieValueForPath(cookies, "passport_web_did", "accounts."+q.region.Domain, "/")
	data.CSRFToken = cookieValueForPath(cookies, "swp_csrf_token", "accounts."+q.region.Domain, "/")
	if loginDebugEnabled() {
		loginDebugf("会话收集 cookies=%d device_id=%v csrf=%v 明文=%d 字节 [%s]", len(cookies), data.DeviceID != "", data.CSRFToken != "", plainCredentialSize(data), cookieDebugSummary(cookies))
	}
	return data, nil
}

// QrRunOptions 驱动 Run 循环。Pacer 在每两次轮询之间调用（生产为真实等待，
// 测试注入推进虚拟时钟或计数器）；Deadline 为零值表示不设轮询截止时间。
type QrRunOptions struct {
	Deadline  time.Time
	Pacer     func(context.Context)
	OnStatus  func(QrPollStatus)
	OnRefresh func()
}

// Run 轮询直到成功、取消、错误或超时。二维码过期时自动 Refresh（最多 2 次）。
// 成功时返回 jar 中收集到的完整会话数据（尚未校验）。
func (q *QrLogin) Run(ctx context.Context, opts QrRunOptions) (model.SessionData, error) {
	for {
		if err := ctx.Err(); err != nil {
			return model.SessionData{}, err
		}
		if !opts.Deadline.IsZero() && q.now().After(opts.Deadline) {
			return model.SessionData{}, ErrQrTimedOut
		}
		status, err := q.Poll(ctx)
		if err != nil {
			return model.SessionData{}, err
		}
		if opts.OnStatus != nil {
			opts.OnStatus(status)
		}
		switch status {
		case QrStatusSuccess:
			if q.pendingFinalize != nil {
				loginDebugf("最终化开始 mode=%s", safeFinalizeMode(q.pendingFinalize.Mode))
				if err := q.finalize(ctx); err != nil {
					return model.SessionData{}, err
				}
			}
			return q.Session()
		case QrStatusExpired:
			if err := q.Refresh(ctx); err != nil {
				return model.SessionData{}, err
			}
			if opts.OnRefresh != nil {
				opts.OnRefresh()
			}
		case QrStatusCanceled:
			return model.SessionData{}, ErrQrCanceledOnPhone
		case QrStatusError:
			return model.SessionData{}, ErrQrFlowAborted
		default: // 等待扫码 / 已扫码待确认
		}
		if opts.Pacer != nil {
			opts.Pacer(ctx)
		}
	}
}

func (q *QrLogin) applyQrHeaders(req *http.Request, flowKey string) {
	req.Header.Set("User-Agent", browserUserAgent)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/plain, */*")
	req.Header.Set("X-App-Id", "1")
	req.Header.Set("X-Api-Version", "1.0.8")
	req.Header.Set("X-Device-Info", "platform=websdk")
	req.Header.Set("X-Terminal-Type", "2")
	req.Header.Set("Origin", q.region.AccountsOrigin())
	req.Header.Set("Referer", q.region.AccountsOrigin()+"/accounts/page/login?app_id=1")
	if flowKey != "" {
		req.Header.Set("X-Flow-Key", flowKey)
	}
}

// finalize 按官方 EnterApp 步骤执行最终化。enter_app 直接消费 step_info；
// login_app 才以根级 user_id/flow_type 请求 /accounts/app，并消费响应 step_info。
// 任一协议、网络、HTTP 或 URL 安全错误均向上传播，绝不返回部分成功。
func (q *QrLogin) finalize(ctx context.Context) error {
	step := q.pendingFinalize
	if step == nil {
		return nil
	}
	q.finalizing = true
	q.finalizeHops = 0
	q.finalizeSeen = map[string]bool{}
	defer func() { q.finalizing = false }()
	if step.LoginApp {
		if err := q.requestEnterApp(ctx, step); err != nil {
			return err
		}
	}
	var uris, targets []string
	switch step.Mode {
	case "redirect":
		// 官方 redirect else 把 localLoginUri 交给宿主；原生宿主消费该地址。
		if step.CrossURI != "" {
			uris, targets = []string{step.CrossURI}, []string{"cross"}
		} else if step.LocalURI != "" {
			uris, targets = []string{step.LocalURI}, []string{"local"}
		} else {
			// 官方 redirect else 仍调用 onLoginSuccess，并将空 URI 交给宿主。
			// 原生宿主不做导航，后续由 Session 与完整校验决定成败。
			q.logFinalizeTarget("none", "")
			return nil
		}
	case "proxy":
		if step.LocalURI == "" || step.CrossURI == "" {
			return finalizeError("proxy 缺少 local_login_uri 或 cross_login_uri")
		}
		uris, targets = []string{step.LocalURI, step.CrossURI}, []string{"local", "cross"}
	case "dual_domain_sync":
		if step.LocalURI == "" {
			return finalizeError("dual_domain_sync 缺少 local_login_uri")
		}
		uris, targets = []string{step.LocalURI}, []string{"local"}
	default:
		return finalizeError("未知最终化 mode")
	}
	for i, uri := range uris {
		if step.Mode == "dual_domain_sync" {
			var err error
			uri, err = ensureRedirectURI(uri, q.region.QrRedirectURI())
			if err != nil {
				return err
			}
		}
		q.logFinalizeTarget(targets[i], uri)
		if err := q.followFinalizeHops(ctx, uri); err != nil {
			return err
		}
		loginDebugf("最终化跳转链完成 mode=%s target=%s chain=%d", step.Mode, targets[i], i+1)
	}
	return nil
}

// logFinalizeTarget 只记录正式路由目标与解析后的主机，不记录 URI、路径或 query。
func (q *QrLogin) logFinalizeTarget(target, raw string) {
	host := "unparsed"
	if target == "none" {
		host = "none"
	} else {
		base, err := url.Parse(q.region.AccountsOrigin())
		if err == nil {
			if u, parseErr := url.Parse(raw); parseErr == nil {
				u = base.ResolveReference(u)
				if u.Hostname() != "" {
					host = strings.ToLower(u.Hostname())
				}
			}
		}
	}
	loginDebugf("最终化目标 target=%s host=%s", target, host)
}

func safeFinalizeMode(mode string) string {
	switch mode {
	case "redirect", "proxy", "dual_domain_sync":
		return mode
	default:
		return "unknown"
	}
}

func finalizeError(reason string) error {
	return fmt.Errorf("%w: %s", ErrQrFlowAborted, reason)
}

// requestEnterApp 仅实现 login_app 的官方预处理，不把 front_user_id 当作用户标识。
func (q *QrLogin) requestEnterApp(ctx context.Context, step *qrEnterApp) error {
	body := `{"user_id":` + mustJSONString(step.UserID) + `,"flow_type":` + mustJSONString(step.FlowType) + `}`
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, q.region.AccountsOrigin()+"/accounts/app", strings.NewReader(body))
	if err != nil {
		return finalizeError("构造进应用请求失败")
	}
	q.applyQrHeaders(req, q.flowKey)
	q.sendJarCookies(req)
	resp, err := q.http.Do(req)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		return finalizeError("进应用请求失败")
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return finalizeError(fmt.Sprintf("进应用 HTTP 状态 %d", resp.StatusCode))
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, qrMaxJSONBytes))
	if err != nil {
		return finalizeError("读取进应用响应失败")
	}
	q.collectCookies(resp, req.URL.Hostname())
	var out struct {
		Code *int            `json:"code"`
		Data json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return finalizeError("进应用响应非 JSON")
	}
	if out.Code == nil || *out.Code != 0 {
		return finalizeError("进应用被服务端拒绝")
	}
	var meta struct {
		NextStep string `json:"next_step"`
	}
	if err := json.Unmarshal(out.Data, &meta); err != nil {
		return finalizeError("进应用响应 data 类型非法")
	}
	if meta.NextStep != "" && meta.NextStep != "enter_app" {
		return finalizeError("进应用返回不支持的 next_step")
	}
	var selected qrEnterApp
	if meta.NextStep == "enter_app" {
		var wrapped struct {
			StepInfo qrEnterApp `json:"step_info"`
		}
		if err := json.Unmarshal(out.Data, &wrapped); err != nil {
			return finalizeError("进应用响应 step_info 类型非法")
		}
		selected = wrapped.StepInfo
	} else if err := json.Unmarshal(out.Data, &selected); err != nil {
		return finalizeError("进应用响应字段类型非法")
	}
	step.Mode = strings.TrimSpace(selected.Mode)
	step.LocalURI = strings.TrimSpace(selected.LocalURI)
	step.crossCandidates = selected.crossCandidates
	step.crossURIKind, step.crossURIsKind, step.crossURIsCount = selected.crossURIKind, selected.crossURIsKind, selected.crossURIsCount
	step.localURIKind = selected.localURIKind
	q.logCrossURIShape(&selected)
	if (step.Mode == "redirect" || step.Mode == "proxy") && (step.CrossURI != "" || len(step.crossCandidates) > 0) {
		if err := q.resolveCrossURI(step); err != nil {
			return err
		}
	}
	return nil
}

// ensureRedirectURI 复刻官方 Wt：URL 路径包含 start_sync 且缺少 redirect_uri 时补参。
func ensureRedirectURI(raw, redirectURI string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return "", finalizeError("最终化地址无法解析")
	}
	if !strings.Contains(u.Path, "/accounts/web/dual_domain/start_sync") || u.Query().Has("redirect_uri") {
		return raw, nil
	}
	qry := u.Query()
	qry.Set("redirect_uri", redirectURI)
	u.RawQuery = qry.Encode()
	return u.String(), nil
}

// validateFinalizeURL 校验每次导航：精确区域主机、HTTPS、无 userinfo、默认端口、
// 无控制字符，并拒绝 IP、localhost、内网与保留地址。返回的错误不含 URL。
func validateFinalizeURL(u *url.URL, domain string) error {
	if u == nil || u.Scheme != "https" || u.User != nil || u.Port() != "" && u.Port() != "443" {
		return finalizeError("最终化地址 scheme、userinfo 或端口不合格")
	}
	if u.Hostname() == "" || strings.ContainsAny(u.Hostname(), "\x00\r\n\t /\\") || strings.Contains(u.Hostname(), ":") {
		return finalizeError("最终化地址主机不合格")
	}
	host := strings.ToLower(u.Hostname())
	if host != "accounts."+domain && host != "open-dev."+domain && host != "open."+domain {
		return finalizeError("最终化地址主机不在区域白名单")
	}
	if strings.ContainsAny(u.String(), "\x00\r\n") {
		return finalizeError("最终化地址含控制字符")
	}
	if addr, err := netip.ParseAddr(host); err == nil && (addr.IsPrivate() || addr.IsLoopback() || addr.IsLinkLocalUnicast() || addr.IsUnspecified() || addr.IsMulticast()) {
		return finalizeError("最终化地址指向保留网络")
	}
	if ip := net.ParseIP(host); ip != nil && (ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsUnspecified() || ip.IsMulticast()) {
		return finalizeError("最终化地址指向保留网络")
	}
	return nil
}

// followFinalizeHops 手动逐跳跟随 2xx/3xx 链，每跳重新校验 URL 并收集 Set-Cookie。
func (q *QrLogin) followFinalizeHops(ctx context.Context, raw string) error {
	base, err := url.Parse(q.region.AccountsOrigin())
	if err != nil {
		return finalizeError("最终化基地址无效")
	}
	initial, err := url.Parse(raw)
	if err != nil {
		return finalizeError("最终化地址无法解析")
	}
	uri := base.ResolveReference(initial).String()
	for {
		if q.finalizeHops >= qrFinalizeMaxRedirects {
			return finalizeError("最终化跳转超过上限")
		}
		u, err := url.Parse(uri)
		if err != nil {
			return finalizeError("最终化地址无法解析")
		}
		if err := validateFinalizeURL(u, q.region.Domain); err != nil {
			return err
		}
		key := u.Scheme + "://" + u.Host + u.EscapedPath()
		if u.RawQuery != "" {
			key += "?" + u.RawQuery
		}
		if q.finalizeSeen[key] {
			return finalizeError("最终化重定向循环")
		}
		q.finalizeSeen[key] = true
		q.finalizeHops++
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, uri, nil)
		if err != nil {
			return finalizeError("构造最终化请求失败")
		}
		q.applyFinalizeHeaders(req)
		q.sendJarCookies(req)
		resp, err := q.http.Do(req)
		if err != nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return ctxErr
			}
			return finalizeError("最终化请求失败")
		}
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, qrMaxJSONBytes))
		resp.Body.Close()
		q.collectCookies(resp, req.URL.Hostname())
		loginDebugf("最终化跳转 mode=导航 host=%s status=%d hop=%d", req.URL.Hostname(), resp.StatusCode, q.finalizeHops)
		if resp.StatusCode < 200 || resp.StatusCode >= 400 {
			return finalizeError(fmt.Sprintf("最终化 HTTP 状态 %d", resp.StatusCode))
		}
		if resp.StatusCode < 300 {
			return nil
		}
		loc := strings.TrimSpace(resp.Header.Get("Location"))
		if loc == "" {
			return finalizeError("最终化重定向缺少 Location")
		}
		next, err := url.Parse(loc)
		if err != nil {
			return finalizeError("最终化 Location 无法解析")
		}
		uri = req.URL.ResolveReference(next).String()
	}
}

// applyFinalizeHeaders 是最终化跳转请求头：浏览器导航形状（浏览器 UA +
// Accept），不携带 Origin/Referer/X-* 网页 API 头。
func (q *QrLogin) applyFinalizeHeaders(req *http.Request) {
	req.Header.Set("User-Agent", browserUserAgent)
	req.Header.Set("Accept", "application/json, text/plain, */*")
}

// sendJarCookies 把 jar 中已收集的 cookie 回发到本轮请求（requests.Session
// 语义）。参考实现的会话在 init 与每次轮询间自动累积并回发 cookie；真机上
// 服务器下发 session 的成功轮询之前，客户端已经回送过 init/前几轮下发的
// 设备绑定 cookie（passport_web_did 等），服务器据此把新会话与设备绑定。
// 匹配规则与浏览器一致：RFC 6265 域匹配 + 路径匹配，Secure cookie 只随
// https 发送，已过期条目不发；发送顺序按域名/路径/名称排序保证确定性。
func (q *QrLogin) sendJarCookies(req *http.Request) {
	if len(q.jar) == 0 {
		return
	}
	host := req.URL.Hostname()
	cookies := make([]model.StoredCookie, 0, len(q.jar))
	for _, c := range q.jar {
		if c.Value == "" || !CookieAppliesToHost(c.Domain, host) || !cookiePathMatches(c.Path, req.URL.Path) {
			continue
		}
		if c.Secure && req.URL.Scheme != "https" {
			continue
		}
		if !c.Expires.IsZero() && !c.Expires.After(q.now()) {
			continue
		}
		cookies = append(cookies, c)
	}
	sort.Slice(cookies, func(i, j int) bool {
		a, b := cookies[i], cookies[j]
		if a.Domain != b.Domain {
			return a.Domain < b.Domain
		}
		if a.Path != b.Path {
			return a.Path < b.Path
		}
		return a.Name < b.Name
	})
	for _, c := range dedupeCookiesByName(cookies) {
		req.AddCookie(&http.Cookie{Name: c.Name, Value: c.Value})
	}
}

// collectCookies 收集响应 Set-Cookie。真机的成功响应常以 host-only 形式
// （Set-Cookie 无 Domain 属性）下发 session；RFC 6265 规定此类 cookie 归属
// 请求主机，这里记录请求主机，否则会话 cookie 无法通过凭据形状校验，
// 登录窗口会在手机确认后停留在原阶段。
// cookie 域名统一按 cookieHost 归一化（去前导点、转小写）后再作为 jar 键与
// 存储值：真机上同一 cookie 可能先以 feishu.cn、后以 .feishu.cn 两种拼写
// 到达，二者语义相同，归一化后后者覆盖前者，避免近重复条目膨胀凭据体积。
func (q *QrLogin) collectCookies(resp *http.Response, host string) {
	if q.jar == nil {
		q.jar = map[string]model.StoredCookie{}
	}
	now := q.now()
	for _, c := range resp.Cookies() {
		name, value := strings.TrimSpace(c.Name), strings.TrimSpace(c.Value)
		if name == "" || value == "" {
			continue
		}
		domain := cookieHost(c.Domain)
		if domain == "" {
			domain = cookieHost(host)
		}
		if c.MaxAge < 0 || (!c.Expires.IsZero() && !c.Expires.After(now)) {
			delete(q.jar, name+"\x00"+domain+"\x00"+c.Path)
			continue
		}
		if !q.cookieDomainAllowed(domain, host) {
			loginDebugf("拒绝 cookie domain=%s host=%s", debugSafe(domain), debugSafe(cookieHost(host)))
			continue
		}
		expires := time.Time{}
		if c.Expires.After(now) {
			expires = c.Expires
		}
		q.jar[name+"\x00"+domain+"\x00"+c.Path] = model.StoredCookie{
			Name: name, Value: value, Domain: domain, Path: c.Path,
			Expires: expires, Secure: c.Secure, HTTPOnly: c.HttpOnly, SameSite: sameSiteText(c.SameSite),
		}
	}
}

// cookieDomainAllowed 只接受能作用于请求主机的本区域 cookie 域。Feishu
// 最终化另接受真机已证实的精确 larkoffice.com 伴随域；不扩大全局准入。
func (q *QrLogin) cookieDomainAllowed(domain, host string) bool {
	d, h := cookieHost(domain), cookieHost(host)
	if d == "" || h == "" || d == "com" || d == "cn" {
		return false
	}
	root := q.region.Domain
	if d != root && !strings.HasSuffix(d, "."+root) {
		return q.finalizing && root == "feishu.cn" && d == "larkoffice.com"
	}
	return CookieAppliesToHost(d, h)
}

func (q *QrLogin) hasSessionCookie() bool {
	for _, c := range q.jar {
		if c.Name == "session" && CookieBelongsToFeishu(c.Domain) && c.Value != "" {
			return true
		}
	}
	return false
}

func mustJSONString(s string) string {
	payload, err := json.Marshal(s)
	if err != nil {
		return `""` // 输入为普通字符串，实际不会到达
	}
	return string(payload)
}

// sameSiteText 把 http.SameSite 映射为存储字段文本；未知值保持为空。
func sameSiteText(s http.SameSite) string {
	switch s {
	case http.SameSiteLaxMode:
		return "Lax"
	case http.SameSiteStrictMode:
		return "Strict"
	case http.SameSiteNoneMode:
		return "None"
	default:
		return ""
	}
}
