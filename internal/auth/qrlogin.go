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
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/qiangyt/FeiCraft/internal/model"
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
	// enterUserID/enterFlowType 是成功轮询 data 携带的进应用参数
	// （官方登录页 POST /accounts/app 的请求体来源）。
	enterUserID   string
	enterFlowType string
	// pollCarried* 记录最近一次轮询响应 data 是否携带进应用参数与最终化
	// 地址（脱敏诊断：只记布尔，绝不记值）。真机 0a695e8 的进应用 4401
	// 候选根因是成功轮询未携带这些字段。
	pollCarriedUserID   bool
	pollCarriedFlowType bool
	pollCarriedLocalURI bool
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

// Poll 执行一次轮询：带上 X-Flow-Key 与已收集 cookie，返回当前状态。
// 成功判据：轮询会话中出现 session cookie，或 step_info.status==0。
// 真机确认成功的那次响应同时跳出 next_step；session cookie 缺失时按协议
// 异常处理（与网页端行为一致），避免把流程结束误判成继续等待。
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
	raw, err := io.ReadAll(io.LimitReader(resp.Body, qrMaxJSONBytes))
	if err != nil {
		return 0, fmt.Errorf("read QR polling response: %w", err)
	}
	q.collectCookies(resp, req.URL.Hostname())
	var out struct {
		Code *int   `json:"code"`
		Msg  string `json:"msg"`
		Data struct {
			NextStep      string `json:"next_step"`
			UserID        string `json:"user_id"`
			FlowType      string `json:"flow_type"`
			LocalLoginURI string `json:"local_login_uri"`
			StepInfo      struct {
				Status   *int   `json:"status"`
				UserID   string `json:"user_id"`
				FlowType string `json:"flow_type"`
			} `json:"step_info"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return 0, fmt.Errorf("decode QR polling response: %w", err)
	}
	if out.Code == nil || *out.Code != 0 {
		return 0, ErrQrPollingRejected
	}
	// 记录进应用参数：官方登录页用成功步骤 data 的 user_id/flow_type
	// 构造 POST /accounts/app 请求体；data 根或 step_info 均可能出现。
	if v := strings.TrimSpace(out.Data.UserID); v != "" {
		q.enterUserID = v
	} else if v := strings.TrimSpace(out.Data.StepInfo.UserID); v != "" {
		q.enterUserID = v
	}
	if v := strings.TrimSpace(out.Data.FlowType); v != "" {
		q.enterFlowType = v
	} else if v := strings.TrimSpace(out.Data.StepInfo.FlowType); v != "" {
		q.enterFlowType = v
	}
	// 诊断：记录本次轮询响应是否携带进应用参数与最终化地址（布尔，不含值）。
	q.pollCarriedUserID = strings.TrimSpace(out.Data.UserID) != "" || strings.TrimSpace(out.Data.StepInfo.UserID) != ""
	q.pollCarriedFlowType = strings.TrimSpace(out.Data.FlowType) != "" || strings.TrimSpace(out.Data.StepInfo.FlowType) != ""
	q.pollCarriedLocalURI = strings.TrimSpace(out.Data.LocalLoginURI) != ""
	if q.hasSessionCookie() {
		return QrStatusSuccess, nil
	}
	if out.Data.NextStep != "" && out.Data.NextStep != "qr_login_polling" {
		// 流程跳出了轮询步骤却没有下发 session：按协议异常处理。
		return QrStatusError, nil
	}
	if out.Data.StepInfo.Status == nil {
		return QrStatusWaiting, nil
	}
	status := QrPollStatus(*out.Data.StepInfo.Status)
	switch status {
	case QrStatusSuccess, QrStatusWaiting, QrStatusScanned, QrStatusCanceled, QrStatusError, QrStatusExpired:
		return status, nil
	default:
		// 未知状态按等待处理，保持与网页端行为一致。
		return QrStatusWaiting, nil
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

// jarSecrets 收集 jar 中全部 cookie 值（≥8 字符），供响应体形状诊断脱敏。
func (q *QrLogin) jarSecrets() []string {
	secrets := make([]string, 0, len(q.jar))
	for _, c := range q.jar {
		if len(c.Value) >= 8 {
			secrets = append(secrets, c.Value)
		}
	}
	return secrets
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
			if loginDebugEnabled() {
				cookies := q.jarCookies()
				loginDebugf("轮询成功 cookies=%d [%s]", len(cookies), cookieDebugSummary(cookies))
				loginDebugf("轮询数据 user_id=%t flow_type=%t local_login_uri=%t", q.pollCarriedUserID, q.pollCarriedFlowType, q.pollCarriedLocalURI)
			}
			// 官方网页端在轮询成功后还有"进应用"最终化：POST /accounts/app 并
			// 逐跳跟随 local_login_uri（start_sync）收集升级后的全量会话 cookie。
			// 跳过该步骤会拿着部分会话去请求 ticket，真机表现为 ticket rejected。
			q.finalize(ctx)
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

// finalize 在轮询成功后执行官方登录页的"进应用"步骤（extracted JS
// 58eca31a06.js：enterApp="app" 端点）：
//  1. POST {accounts}/accounts/app，body 携带成功轮询 data 的 user_id/flow_type；
//  2. 响应 data.mode ∈ {redirect,proxy,dual_domain_sync}，data.local_login_uri
//     指向会话最终化地址；
//  3. 手动逐跳 GET（HTTPDoer 不自动跟随 302），每跳收集 Set-Cookie——
//     这一步把轮询下发的部分会话升级为跨子域全量 cookie（含 swp_csrf_token）。
//
// 真机 0a695e8：进应用可能被服务端拒绝（如 code=4401）。任何进应用失败都不
// 阻塞登录，但必须改走官方 dual_domain_sync 兜底（GET start_sync 并逐跳收集
// Set-Cookie，startSyncFallback）尽力升级会话——否则 ticket 会拿着部分会话
// 被拒；校验链路仍是最终裁决者。诊断只输出非秘密事实（字段有无/状态/服务端
// code/message/键名），绝不输出 cookie 值或带参数完整 URL。
func (q *QrLogin) finalize(ctx context.Context) {
	if loginDebugEnabled() {
		loginDebugf("进应用请求 user_id=%t flow_type=%t", q.enterUserID != "", q.enterFlowType != "")
	}
	body := `{"user_id":` + mustJSONString(q.enterUserID) + `,"flow_type":` + mustJSONString(q.enterFlowType) + `}`
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, q.region.AccountsOrigin()+"/accounts/app", strings.NewReader(body))
	if err != nil {
		loginDebugf("进应用跳过 error=构造请求失败")
		q.startSyncFallback(ctx)
		return
	}
	q.applyQrHeaders(req, q.flowKey)
	q.sendJarCookies(req)
	resp, err := q.http.Do(req)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return
		}
		loginDebugf("进应用跳过 error=请求失败")
		q.startSyncFallback(ctx)
		return
	}
	defer resp.Body.Close()
	contentType := resp.Header.Get("Content-Type")
	raw, err := io.ReadAll(io.LimitReader(resp.Body, qrMaxJSONBytes))
	if err != nil {
		loginDebugf("进应用跳过 error=读取响应失败 status=%d", resp.StatusCode)
		q.startSyncFallback(ctx)
		return
	}
	q.collectCookies(resp, req.URL.Hostname())
	var out struct {
		Code    *int   `json:"code"`
		Msg     string `json:"msg"`
		Message string `json:"message"`
		Data    struct {
			Mode          string `json:"mode"`
			LocalLoginURI string `json:"local_login_uri"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		if loginDebugEnabled() {
			loginDebugf("进应用跳过 error=响应非 JSON status=%d content_type=%s body_len=%d 形状=%s", resp.StatusCode, debugSafe(contentType), len(raw), debugRedactedPreview(string(raw), q.jarSecrets()))
		}
		q.startSyncFallback(ctx)
		return
	}
	// 服务端两种文本键都出现（msg/message）：取非空者写入诊断。
	serverMsg := out.Msg
	if strings.TrimSpace(serverMsg) == "" {
		serverMsg = out.Message
	}
	loginDebugf("进应用响应 status=%d code=%s msg=%s local_login_uri=%t", resp.StatusCode, debugOptionalInt(out.Code), debugMsg(serverMsg), out.Data.LocalLoginURI != "")
	if out.Code == nil || *out.Code != 0 {
		code := -1
		if out.Code != nil {
			code = *out.Code
		}
		loginDebugf("进应用跳过 error=code %d", code)
		q.startSyncFallback(ctx)
		return
	}
	uri := strings.TrimSpace(out.Data.LocalLoginURI)
	if uri == "" {
		loginDebugf("进应用未返回 local_login_uri，改用 start_sync 兜底 mode=%s", debugSafe(out.Data.Mode))
		q.startSyncFallback(ctx)
		return
	}
	q.followFinalizeHops(ctx, uri)
}

// startSyncFallback 是进应用失败（被拒、非 JSON、请求/读取失败）或未返回
// 最终化地址时的官方 dual_domain_sync 兜底：GET
// /accounts/web/dual_domain/start_sync?redirect_uri=<登录跳转地址>（区域感知）
// 并逐跳跟随 302 收集 Set-Cookie，尽力把部分会话升级为跨子域全量 cookie。
// 失败只输出脱敏诊断，不阻塞登录。
func (q *QrLogin) startSyncFallback(ctx context.Context) {
	before := len(q.jar)
	beforeKeys := jarEntryKeys(q.jar)
	uri := q.region.AccountsOrigin() + "/accounts/web/dual_domain/start_sync?redirect_uri=" + url.QueryEscape(q.region.QrRedirectURI())
	loginDebugf("进应用失败改用 start_sync 兜底")
	q.followFinalizeHops(ctx, uri)
	added := jarAddedEntries(q.jar, beforeKeys)
	if len(added) > 0 {
		loginDebugf("start_sync 兜底收集 cookies=%d→%d 新增=[%s]", before, len(q.jar), strings.Join(added, ","))
	} else {
		loginDebugf("start_sync 兜底未新增 cookies=%d", before)
	}
}

// jarEntryKeys 记录 jar 当前的条目键集合（name+domain+path）。
func jarEntryKeys(jar map[string]model.StoredCookie) map[string]struct{} {
	keys := make(map[string]struct{}, len(jar))
	for _, c := range jar {
		keys[c.Name+"\x00"+c.Domain+"\x00"+c.Path] = struct{}{}
	}
	return keys
}

// jarAddedEntries 返回 jar 中不在 before 集合里的新增条目（name@domain，
// 排序去重），供兜底收集诊断；无新增返回空。
func jarAddedEntries(jar map[string]model.StoredCookie, before map[string]struct{}) []string {
	seen := map[string]struct{}{}
	added := make([]string, 0)
	for _, c := range jar {
		key := c.Name + "\x00" + c.Domain + "\x00" + c.Path
		if _, existed := before[key]; existed {
			continue
		}
		entry := c.Name + "@" + c.Domain
		if _, dup := seen[entry]; dup {
			continue
		}
		seen[entry] = struct{}{}
		added = append(added, entry)
	}
	sort.Strings(added)
	return added
}

// ensureRedirectURI 对含 start_sync 的地址补齐 redirect_uri 参数（官方登录页
// Wt 函数行为：取本流程登录跳转地址）；非 start_sync 地址原样返回。
func ensureRedirectURI(raw, redirectURI string) string {
	if !strings.Contains(raw, "/accounts/web/dual_domain/start_sync") {
		return raw
	}
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	if u.Query().Get("redirect_uri") != "" {
		return raw
	}
	qry := u.Query()
	qry.Set("redirect_uri", redirectURI)
	u.RawQuery = qry.Encode()
	return u.String()
}

// followFinalizeHops 手动逐跳跟随最终化 302 链并逐跳收集 Set-Cookie。
// HTTPDoer 不自动跟随重定向（生产默认客户端已禁用自动跟随），跳转响应中的
// 域级全量会话 cookie 只有逐跳收集才能进入 jar。
func (q *QrLogin) followFinalizeHops(ctx context.Context, uri string) {
	uri = ensureRedirectURI(uri, q.region.QrRedirectURI())
	for hop := 0; hop < qrFinalizeMaxRedirects; hop++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, uri, nil)
		if err != nil {
			loginDebugf("最终化跳转中断 error=构造请求失败 hop=%d", hop)
			return
		}
		q.applyFinalizeHeaders(req)
		q.sendJarCookies(req)
		resp, err := q.http.Do(req)
		if err != nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return
			}
			loginDebugf("最终化跳转中断 error=请求失败 hop=%d", hop)
			return
		}
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, qrMaxJSONBytes))
		resp.Body.Close()
		q.collectCookies(resp, req.URL.Hostname())
		if resp.StatusCode < 300 || resp.StatusCode >= 400 {
			loginDebugf("最终化完成 hops=%d status=%d", hop+1, resp.StatusCode)
			return
		}
		loc := strings.TrimSpace(resp.Header.Get("Location"))
		if loc == "" {
			loginDebugf("最终化跳转中断 error=缺少 Location hop=%d", hop)
			return
		}
		next, err := url.Parse(loc)
		if err != nil {
			loginDebugf("最终化跳转中断 error=Location 无法解析 hop=%d", hop)
			return
		}
		uri = req.URL.ResolveReference(next).String()
	}
	loginDebugf("最终化跳转超过上限 hops=%d", qrFinalizeMaxRedirects)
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
