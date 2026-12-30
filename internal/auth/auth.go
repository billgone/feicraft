// Package auth owns the QR-code Feishu login and its credential lifecycle.
// It has no dependency on a GUI toolkit; the desktop package supplies Vault.
// 登录已改为二维码扫码 + 轮询单一方案，WebView 登录路径已移除。
package auth

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/billgone/feicraft/internal/logging"
	"github.com/billgone/feicraft/internal/model"
)

const (
	CredentialKey = "feishu.web-session.v1"
	maxJSONBytes  = 2 << 20
	maxSecretSize = 2560 // mygo.Secrets.MaxSecretSize

	// qrPollInterval 是生产环境的轮询间隔；测试通过注入 Pacer 消除真实等待。
	qrPollInterval = 2 * time.Second
	// gatewaySettingsVersion 取自所检查官方资产 getLarkVersion()=7.65.2。
	gatewaySettingsVersion = "7.65.2"
	// maxGatewaySettingsBytes 覆盖实时采集约 1.8MB 的主 settings 响应。
	maxGatewaySettingsBytes = 4 << 20
	// loginTimeout 是无 session 时的轮询截止时间。
	loginTimeout = 180 * time.Second
)

// CredentialKeyForRegion 返回区域隔离的凭据库键。默认（feishu）区域沿用
// 历史键保证兼容；其他区域（lark）使用独立键，避免两区凭据互相覆盖。
func CredentialKeyForRegion(region Region) string {
	if region.Name == "" || region.Name == DefaultRegion().Name {
		return CredentialKey
	}
	return CredentialKey + "." + region.Name
}

var (
	ErrInvalidSession = errors.New("Feishu session is invalid or expired")
	ErrNoCredentials  = errors.New("no saved Feishu credentials")
	// ErrGatewayIdentity 表示信使页面未提供完整且匹配区域的网关身份。
	ErrGatewayIdentity = errors.New("gateway identity is unavailable")
)

// Vault stores one small JSON credential in the OS credential manager.
type Vault interface {
	Get(context.Context, string) ([]byte, error)
	Set(context.Context, string, []byte) error
	Delete(context.Context, string) error
}

// TicketProvider decouples the protocol client from login validation.
type TicketProvider interface {
	Ticket(context.Context, model.SessionData) (string, error)
}

// HTTPDoer permits deterministic tests without making network calls.
type HTTPDoer interface {
	Do(*http.Request) (*http.Response, error)
}

// LoginHooks 允许桌面适配器观察二维码登录进度（用于登录窗口状态迁移）。
// 二维码文本不含凭据，可直接编码为二维码图像。
type LoginHooks struct {
	// OnReady 在 Init 成功后回调一次，携带需要编码为二维码的文本。
	OnReady func(qrText string)
	// OnStatus 在每次轮询后回调当前状态。
	OnStatus func(QrPollStatus)
	// OnRefresh 在二维码过期重新 Init 成功后回调，携带新的二维码文本。
	OnRefresh func(qrText string)
}

// LoginRunOptions 允许调用方为一次登录注入状态回调与轮询等待。
type LoginRunOptions struct {
	// Hooks 观察二维码登录进度；可为 nil。
	Hooks *LoginHooks
	// Pace 覆盖两次轮询之间的等待；nil 使用服务默认等待（真实间隔）。
	Pace func(context.Context)
}

type Options struct {
	Vault Vault
	HTTP  HTTPDoer
	// Logger 可注入应用日志器；nil 使用默认 auth 组件日志。
	Logger *slog.Logger
	Now    func() time.Time
	// Region 决定登录与校验链路的域名；零值使用默认区域（feishu）。
	Region Region
	// LoginPacer 在两次轮询之间调用；nil 使用真实 2 秒等待（测试必须注入）。
	LoginPacer func(context.Context)
	// LoginTimeout 覆盖无 session 时的轮询截止时间；0 使用默认 180 秒。
	LoginTimeout time.Duration
}

type Service struct {
	vault        Vault
	http         HTTPDoer
	logger       *slog.Logger
	now          func() time.Time
	region       Region
	loginPacer   func(context.Context)
	loginTimeout time.Duration
}

func New(opts Options) (*Service, error) {
	if opts.Vault == nil {
		return nil, errors.New("auth: vault is required")
	}
	if opts.HTTP == nil {
		// 不自动跟随重定向：登录最终化跳转链必须手动逐跳收集 Set-Cookie。
		opts.HTTP = &http.Client{
			Timeout: 15 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		}
	}
	if opts.Region.Name == "" {
		opts.Region = DefaultRegion()
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.LoginPacer == nil {
		opts.LoginPacer = defaultLoginPacer
	}
	if opts.Logger == nil {
		opts.Logger = logging.Component("auth")
	}
	if opts.LoginTimeout <= 0 {
		opts.LoginTimeout = loginTimeout
	}
	return &Service{
		vault: opts.Vault, http: opts.HTTP, logger: opts.Logger, now: opts.Now,
		region: opts.Region, loginPacer: opts.LoginPacer, loginTimeout: opts.LoginTimeout,
	}, nil
}

func defaultLoginPacer(ctx context.Context) {
	timer := time.NewTimer(qrPollInterval)
	defer timer.Stop()
	select {
	case <-ctx.Done():
	case <-timer.C:
	}
}

// Login 执行二维码扫码登录：Init → 轮询（过期自动重新 Init，最多 2 次）→
// 校验 ticket 与用户信息 → 写入凭据库。登录过程不依赖任何 WebView。
func (s *Service) Login(ctx context.Context) (model.SessionData, error) {
	return s.LoginWithHooks(ctx, LoginRunOptions{})
}

// LoginWithHooks 在 Login 的基础上向调用方（桌面登录窗口）暴露状态迁移，
// 并允许按次注入轮询等待（测试必须注入以消除真实间隔）。
func (s *Service) LoginWithHooks(ctx context.Context, opts LoginRunOptions) (model.SessionData, error) {
	flow, err := StartQrLogin(ctx, QrLoginOptions{Region: s.region, HTTP: s.http, Now: s.now})
	if err != nil {
		s.logger.Warn("二维码登录初始化失败", "error", logging.RedactText(err.Error()))
		return model.SessionData{}, WrapLoginFailure(err)
	}
	pacer := s.loginPacer
	if opts.Pace != nil {
		pacer = opts.Pace
	}
	runOpts := QrRunOptions{
		Deadline: s.now().Add(s.loginTimeout),
		Pacer:    pacer,
	}
	if hooks := opts.Hooks; hooks != nil {
		if hooks.OnReady != nil {
			hooks.OnReady(flow.QRText())
		}
		runOpts.OnStatus = hooks.OnStatus
		if hooks.OnRefresh != nil {
			runOpts.OnRefresh = func() { hooks.OnRefresh(flow.QRText()) }
		}
	}
	data, err := flow.Run(ctx, runOpts)
	if err != nil {
		s.logger.Warn("二维码登录轮询失败", "error", logging.RedactText(err.Error()))
		return model.SessionData{}, WrapLoginFailure(err)
	}
	if loginDebugEnabled() {
		loginDebugf("会话采纳 cookies=%d device_id=%v csrf=%v 明文=%d 字节", len(data.Cookies), data.DeviceID != "", data.CSRFToken != "", plainCredentialSize(data))
	}
	if strings.TrimSpace(data.DeviceID) == "" {
		// 二维码会话未下发设备 cookie 时生成随机本地设备标识（仅用于网关票据参数）。
		deviceID, err := randomDeviceID()
		if err != nil {
			return model.SessionData{}, WrapLoginFailure(fmt.Errorf("generate local device id: %w", err))
		}
		data.DeviceID = deviceID
	}
	// 二维码轮询不下发 swp_csrf_token（真机诊断 csrf=false）；网页端登录后
	// 会先经 /accounts/csrf 补取。缺失时尽力补取，失败不阻塞登录。
	s.refreshCSRF(ctx, &data)
	data, err = s.Validate(ctx, data)
	if err != nil {
		s.logger.Warn("登录凭据校验失败", "error", logging.RedactText(err.Error()))
		return model.SessionData{}, WrapLoginFailure(err)
	}
	if err := s.Save(ctx, data); err != nil {
		s.logger.Error("登录凭据保存失败", "error", logging.RedactText(err.Error()))
		return model.SessionData{}, WrapLoginFailure(err)
	}
	return data, nil
}

func randomDeviceID() (string, error) {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}

// refreshCSRF 在会话缺少 swp_csrf_token 时调用区域 csrf 端点补取（POST，
// 携带已采纳 cookie 与浏览器样 web 头）。token 与对应 cookie 记入会话，
// 使后续校验请求与保存后的凭据都具备网页端形状；端点失败、非 2xx 或响应
// 未下发 token 时静默跳过——参考实现的 ticket 请求不携带 X-Csrf-Token，
// csrf 对登录链路是非硬依赖，绝不能因补取失败而阻塞登录。
// 诊断只输出非秘密事实（token 长度），绝不输出 token 本身。
func (s *Service) refreshCSRF(ctx context.Context, data *model.SessionData) {
	if strings.TrimSpace(data.CSRFToken) != "" {
		return
	}
	u := s.region.CSRFURL() + "?" + url.Values{"_t": {fmt.Sprint(s.now().UnixMilli())}}.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, nil)
	if err != nil {
		return
	}
	s.applyWebHeaders(req, *data, s.region.WebOrigin()+"/")
	resp, err := s.http.Do(req)
	if err != nil {
		loginDebugf("csrf 补取跳过 error=请求失败")
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		loginDebugf("csrf 补取跳过 error=HTTP %d", resp.StatusCode)
		return
	}
	now := s.now()
	for _, c := range resp.Cookies() {
		if c.Name != "swp_csrf_token" || strings.TrimSpace(c.Value) == "" {
			continue
		}
		domain := cookieHost(c.Domain)
		if domain == "" {
			domain = cookieHost(req.URL.Hostname())
		}
		if !CookieBelongsToFeishu(domain) {
			continue
		}
		token := strings.TrimSpace(c.Value)
		expires := time.Time{}
		if c.Expires.After(now) {
			expires = c.Expires
		}
		data.CSRFToken = token
		data.Cookies = append(data.Cookies, model.StoredCookie{
			Name: c.Name, Value: token, Domain: domain, Path: c.Path,
			Expires: expires, Secure: c.Secure, HTTPOnly: c.HttpOnly, SameSite: sameSiteText(c.SameSite),
		})
		loginDebugf("csrf 补取成功 len=%d", len(token))
		return
	}
	loginDebugf("csrf 补取跳过 error=响应未下发 swp_csrf_token")
}

// Restore loads and revalidates saved credentials. Missing credentials are a
// normal state; invalid or unreachable sessions are reported to the caller.
func (s *Service) Restore(ctx context.Context) (model.SessionData, error) {
	raw, err := s.vault.Get(ctx, s.credentialKey())
	if err != nil {
		if errors.Is(err, ErrNoCredentials) {
			s.logger.Debug("没有已保存凭据", "region", s.region.Name)
		} else {
			s.logger.Warn("读取凭据失败", "error", logging.RedactText(err.Error()))
		}
		return model.SessionData{}, fmt.Errorf("%w: %v", ErrNoCredentials, err)
	}
	data, err := DecodeCredentials(raw)
	if err != nil {
		s.logger.Warn("保存的凭据无法解码", "error", logging.RedactText(err.Error()))
		return model.SessionData{}, err
	}
	return s.Validate(ctx, data)
}

// Validate performs a fresh ticket check followed by the web user-info check.
func (s *Service) Validate(ctx context.Context, data model.SessionData) (model.SessionData, error) {
	var err error
	data, err = sanitizeSession(data, s.now())
	if err != nil {
		return data, err
	}
	if deviceID := cookieValueForPath(data.Cookies, "passport_web_did", s.webHost(), "/messenger/"); deviceID != "" {
		data.DeviceID = deviceID
	}
	if csrfToken := cookieValueForPath(data.Cookies, "swp_csrf_token", s.webHost(), "/messenger/"); csrfToken != "" {
		data.CSRFToken = csrfToken
	}
	if strings.TrimSpace(data.DeviceID) == "" {
		return data, fmt.Errorf("%w: missing device identity", ErrInvalidSession)
	}
	if _, err := s.Ticket(ctx, data); err != nil {
		loginDebugf("ticket 校验失败 error=%v", err)
		return data, err
	}
	loginDebugf("ticket 校验成功")
	user, err := s.UserInfo(ctx, data)
	if err != nil {
		loginDebugf("用户信息校验失败 error=%v", err)
		return data, err
	}
	loginDebugf("用户信息校验成功 user_id_len=%d", len(user.ID))
	data.User = user
	appKey, webAppID, err := s.gatewayIdentity(ctx, data)
	if err != nil {
		loginDebugf("网关身份校验失败 error=%s", err)
		return data, err
	}
	if strings.TrimSpace(data.User.ID) == "" || strings.TrimSpace(data.DeviceID) == "" || strings.TrimSpace(appKey) == "" || strings.TrimSpace(webAppID) == "" {
		return data, fmt.Errorf("%w: %w", ErrInvalidSession, ErrGatewayIdentity)
	}
	data.AppKey, data.WebAppID = appKey, webAppID
	data.SavedAt = s.now()
	return data, nil
}

// credentialKey 返回本服务区域的凭据库键。
func (s *Service) credentialKey() string { return CredentialKeyForRegion(s.region) }

func (s *Service) webHost() string {
	u, err := url.Parse(s.region.WebOrigin())
	if err != nil {
		return ""
	}
	return u.Hostname()
}

// Ticket returns a short-lived gateway ticket. It is never persisted or logged.
// 信封契约以官方网页客户端为主（extracted JS 539ba521c1.js 的 E 函数：
// `{device_id,ticket}=await response.json()`，无 code 检查、无 data 包装）：
// 2xx + JSON 中存在非空 ticket（顶层优先，data 包装同样接受）即成功；
// 顶层 code 缺失或为 null 不再拒绝（真机 0a695e8 的官方形状响应没有 code）；
// LarkAgentX 风格 {code,ticket} 保留为兼容形状。仅当 2xx 但任何位置都没有
// 非空 ticket、顶层 code 明确拒绝（非 0/200）或响应非 JSON 时失败。
func (s *Service) Ticket(ctx context.Context, data model.SessionData) (string, error) {
	deviceID := strings.TrimSpace(data.DeviceID)
	if deviceID == "" {
		return "", fmt.Errorf("%w: missing device identity", ErrInvalidSession)
	}
	u := s.region.TicketURL() + "?" + url.Values{"local_device_id": {deviceID}}.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return "", err
	}
	s.applyTicketHeaders(req, data)
	vr, err := s.fetchValidated(req)
	if loginDebugEnabled() && vr.status != 0 {
		loginDebugf("ticket 响应 status=%d content_type=%s body_len=%d", vr.status, debugSafe(vr.contentType), len(vr.body))
	}
	if err != nil {
		return "", err
	}
	var out struct {
		Code    *int   `json:"code"`
		Ticket  string `json:"ticket"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal(vr.body, &out); err != nil {
		// 非 JSON 体（HTML 错误页等）保持严格失败；诊断只记录
		// Content-Type、体长与固定的脱敏占位，绝不输出认证响应正文。
		if loginDebugEnabled() {
			// 不记录认证响应正文，避免短 cookie 全局替换破坏诊断或残留秘密。
			loginDebugf("ticket 响应非 JSON content_type=%s body_len=%d 形状=[已脱敏]", debugSafe(vr.contentType), len(vr.body))
		}
		return "", fmt.Errorf("decode Feishu validation response: %w", err)
	}
	// data 包装形状（{"data":{"ticket":...}}）一并解析：信封位置不影响语义，
	// 顶层优先。官方响应只有顶层 {ticket, device_id}，包装形状是防御分支。
	var wrapped struct {
		Data struct {
			Ticket string `json:"ticket"`
		} `json:"data"`
	}
	_ = json.Unmarshal(vr.body, &wrapped)
	// 顶层 code 明确拒绝（非 0/200）按服务端拒绝处理；缺失或 0/200 均放行
	// （官方客户端不做 code 检查）。服务端拒绝的 code/message 写入脱敏诊断
	// （官方协议返回字段，不含凭据；控制字符剔除并截断，防止伪造日志行）。
	if out.Code != nil && *out.Code != 0 && *out.Code != 200 {
		loginDebugf("ticket 拒绝 code=%d message=%s", *out.Code, truncateDebugText(out.Message, 200))
		return "", fmt.Errorf("%w: %w", ErrInvalidSession, ErrTicketRejected)
	}
	if ticket := strings.TrimSpace(out.Ticket); ticket != "" {
		return ticket, nil
	}
	if ticket := strings.TrimSpace(wrapped.Data.Ticket); ticket != "" {
		return ticket, nil
	}
	// 2xx 但任何位置都没有非空 ticket：键名（含一层子键）与体长写入诊断，
	// 定位信封差异；绝不输出键值。
	loginDebugf("ticket 拒绝 error=响应缺少 ticket keys=[%s] body_len=%d", debugJSONKeySummary(vr.body), len(vr.body))
	// 双重 %w：errors.Is 对 ErrInvalidSession 与 ErrTicketRejected 均成立，
	// 文本与历史链路完全一致。
	return "", fmt.Errorf("%w: %w", ErrInvalidSession, ErrTicketRejected)
}

// applyTicketHeaders 是 frontier_ticket 的请求头：官方客户端仅
// x-request-id + 会话 cookie（参考实现零自定义头也成功），保留浏览器样 UA；
// 网页 API 头（Origin/Referer/X-App-Id/X-Api-Version/X-Lgw-*/X-Csrf-Token）
// 一律省略，cookie 走与网页端一致的同名去重规则（只发域级一份）。
func (s *Service) applyTicketHeaders(req *http.Request, data model.SessionData) {
	req.Header.Set("User-Agent", browserUserAgent)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("X-Request-Id", randomRequestID())
	s.appendSessionCookies(req, data)
}

// randomRequestID 生成 32 位十六进制请求标识（x-request-id）。
func randomRequestID() string {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return ""
	}
	return hex.EncodeToString(buf)
}

// truncateDebugText 截断并剔除控制字符，用于把服务端声明的 code/message 或
// 响应体形状写入脱敏诊断；只用于协议返回文本，绝不用于任何凭据。
func truncateDebugText(s string, limit int) string {
	s = debugSafe(s)
	runes := []rune(s)
	if len(runes) > limit {
		return string(runes[:limit])
	}
	return s
}

func (s *Service) UserInfo(ctx context.Context, data model.SessionData) (model.User, error) {
	u := s.region.UserInfoURL() + "?" + url.Values{"app_id": {"12"}, "_t": {fmt.Sprint(s.now().UnixMilli())}}.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return model.User{}, err
	}
	s.applyWebHeaders(req, data, s.region.WebOrigin()+"/")
	var out struct {
		Code *int `json:"code"`
		Data struct {
			User model.User `json:"user"`
		} `json:"data"`
	}
	if err := s.doJSON(req, &out); err != nil {
		return model.User{}, err
	}
	if out.Code == nil || (*out.Code != 0 && *out.Code != 200) {
		return model.User{}, fmt.Errorf("%w: %w", ErrInvalidSession, ErrUserInfoRejected)
	}
	if strings.TrimSpace(out.Data.User.ID) == "" {
		return model.User{}, fmt.Errorf("%w: user-info missing identity", ErrInvalidSession)
	}
	out.Data.User.ID = strings.TrimSpace(out.Data.User.ID)
	return out.Data.User, nil
}

// gatewayIdentity 从官方 settings/v3 读取公共客户端 appKey；appId 由品牌配置。
// 不访问 messenger、不发送 cookie/ticket/用户标识、不使用默认 appKey。
func (s *Service) gatewayIdentity(ctx context.Context, data model.SessionData) (string, string, error) {
	appKeyRE := regexp.MustCompile(`^[A-Za-z0-9_-]+$`)
	if strings.TrimSpace(data.AppKey) != "" && strings.TrimSpace(data.WebAppID) != "" {
		appKey, webAppID := strings.TrimSpace(data.AppKey), strings.TrimSpace(data.WebAppID)
		if webAppID != s.region.WebAppID || !appKeyRE.MatchString(appKey) {
			loginDebugf("网关身份校验失败 app_key=%t app_key_len=%d web_app_id_match=%t", appKey != "", len(appKey), webAppID == s.region.WebAppID)
			return "", "", fmt.Errorf("%w: %w", ErrInvalidSession, ErrGatewayIdentity)
		}
		return appKey, webAppID, nil
	}
	query := url.Values{
		"version": {gatewaySettingsVersion}, "app_id": {s.region.WebAppID}, "app": {"lark"}, "platform": {"web"},
		"action": {"startup"}, "locale": {s.region.Locale}, "app_channel": {"saas"},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.region.APIOrigin()+"/settings/v3/?"+query.Encode(), nil)
	if err != nil {
		return "", "", fmt.Errorf("%w: %w", ErrInvalidSession, ErrGatewayIdentity)
	}
	req.Header.Set("User-Agent", browserUserAgent)
	req.Header.Set("Accept", "application/json, text/plain, */*")
	req.Header.Set("X-LS-Caller-Type", "web-core")
	resp, err := s.http.Do(req)
	if err != nil {
		loginDebugf("网关配置 status=0 content_type=missing body_len=0 app_key=false app_key_len=0")
		return "", "", fmt.Errorf("%w: %w", ErrInvalidSession, ErrGatewayIdentity)
	}
	defer resp.Body.Close()
	contentType, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	body, readErr := io.ReadAll(io.LimitReader(resp.Body, maxGatewaySettingsBytes+1))
	loginDebugf("网关配置 status=%d content_type=%s body_len=%d app_key=false app_key_len=0", resp.StatusCode, debugSafe(contentType), len(body))
	if readErr != nil || resp.StatusCode != http.StatusOK || len(body) > maxGatewaySettingsBytes {
		return "", "", fmt.Errorf("%w: %w", ErrInvalidSession, ErrGatewayIdentity)
	}
	var out struct {
		Meta struct {
			Complete *bool `json:"complete"`
		} `json:"meta"`
		Data struct {
			ClientFrontierConfig struct {
				LarkFrontierAppKey string `json:"lark_frontier_app_key"`
			} `json:"client_frontier_config"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		return "", "", fmt.Errorf("%w: %w", ErrInvalidSession, ErrGatewayIdentity)
	}
	appKey := strings.TrimSpace(out.Data.ClientFrontierConfig.LarkFrontierAppKey)
	complete := out.Meta.Complete != nil && *out.Meta.Complete
	valid := complete && appKey != "" && appKeyRE.MatchString(appKey)
	loginDebugf("网关配置形状 meta_complete=%t app_key=%t app_key_len=%d web_app_id=%t", complete, valid, len(appKey), s.region.WebAppID != "")
	if !valid {
		return "", "", fmt.Errorf("%w: %w", ErrInvalidSession, ErrGatewayIdentity)
	}
	return appKey, s.region.WebAppID, nil
}

func (s *Service) applyWebHeaders(req *http.Request, data model.SessionData, referer string) {
	req.Header.Set("User-Agent", browserUserAgent)
	req.Header.Set("Accept", "application/json, text/plain, */*")
	req.Header.Set("Origin", s.region.WebOrigin())
	req.Header.Set("Referer", referer)
	req.Header.Set("X-App-Id", "12")
	req.Header.Set("X-Api-Version", "1.0.8")
	req.Header.Set("X-Device-Info", "platform=websdk")
	req.Header.Set("X-Lgw-Os-Type", "1")
	req.Header.Set("X-Lgw-Terminal-Type", "2")
	if data.CSRFToken != "" {
		req.Header.Set("X-Csrf-Token", data.CSRFToken)
	}
	s.appendSessionCookies(req, data)
}

// appendSessionCookies 按网页端 cookie 规则把会话 cookie 附加到请求：
// RFC 域匹配或同根域共享 + 路径匹配 + Secure/过期过滤；同名 cookie
// （host-only 部分会话与域级最终会话并存）只发更通用域（域级）的一份。
func (s *Service) appendSessionCookies(req *http.Request, data model.SessionData) {
	u, err := url.Parse(req.URL.String())
	if err != nil {
		return
	}
	now := s.now()
	matched := make([]model.StoredCookie, 0, len(data.Cookies))
	for _, c := range data.Cookies {
		if strings.TrimSpace(c.Name) == "" || strings.TrimSpace(c.Value) == "" || (!c.Expires.IsZero() && !c.Expires.After(now)) {
			continue
		}
		if !CookieAppliesToWebHost(c.Domain, u.Hostname()) || !cookiePathMatches(c.Path, u.Path) {
			continue
		}
		if c.Secure && u.Scheme != "https" {
			continue
		}
		matched = append(matched, c)
	}
	for _, c := range dedupeCookiesByName(matched) {
		req.AddCookie(&http.Cookie{Name: c.Name, Value: c.Value})
	}
}

// validatedResponse 保存一次校验类 HTTP 交互的非秘密形状事实（诊断用）。
// body 仅在内存中用于解码与键名/脱敏形状诊断，绝不进入日志原文。
type validatedResponse struct {
	status      int
	contentType string
	body        []byte
}

// fetchValidated 执行校验类请求：非 2xx 返回错误但保留形状事实；传输错误
// 保持既有非秘密错误文本（不得暴露含设备标识的完整 URL）。
func (s *Service) fetchValidated(req *http.Request) (validatedResponse, error) {
	vr := validatedResponse{}
	resp, err := s.http.Do(req)
	if err != nil {
		if ctxErr := req.Context().Err(); ctxErr != nil {
			return vr, ctxErr
		}
		if errors.Is(err, context.Canceled) {
			return vr, context.Canceled
		}
		if errors.Is(err, context.DeadlineExceeded) {
			return vr, context.DeadlineExceeded
		}
		// net/http transport errors include the full request URL. The ticket URL
		// contains a device identifier, so retain only a non-secret failure.
		return vr, errors.New("Feishu validation request failed")
	}
	defer resp.Body.Close()
	vr.status = resp.StatusCode
	vr.contentType = resp.Header.Get("Content-Type")
	body, readErr := io.ReadAll(io.LimitReader(resp.Body, maxJSONBytes))
	vr.body = body
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return vr, fmt.Errorf("Feishu validation returned HTTP %d", resp.StatusCode)
	}
	if readErr != nil {
		return vr, fmt.Errorf("read Feishu validation response: %w", readErr)
	}
	return vr, nil
}

func (s *Service) doJSON(req *http.Request, out any) error {
	vr, err := s.fetchValidated(req)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(vr.body, out); err != nil {
		return fmt.Errorf("decode Feishu validation response: %w", err)
	}
	return nil
}

func (s *Service) Save(ctx context.Context, data model.SessionData) error {
	if err := validateCredentialShape(data); err != nil {
		return err
	}
	data, err := sanitizeSession(data, s.now())
	if err != nil {
		return err
	}
	if loginDebugEnabled() {
		loginDebugf("凭据保存开始 cookies=%d 明文=%d 字节", len(data.Cookies), plainCredentialSize(data))
	}
	raw, err := EncodeCredentials(data)
	if err != nil {
		return err
	}
	if len(raw) > maxSecretSize {
		loginDebugf("凭据保存失败 error=压缩后仍超限 stored=%d 上限=%d", len(raw), maxSecretSize)
		return fmt.Errorf("飞书凭据压缩后仍超过安全存储上限 %d 字节，已放弃保存且未截断任何数据", maxSecretSize)
	}
	if err := s.vault.Set(ctx, s.credentialKey(), raw); err != nil {
		loginDebugf("凭据保存失败 error=凭据库写入被拒绝 stored=%d", len(raw))
		return fmt.Errorf("store Feishu credentials: %w", err)
	}
	if loginDebugEnabled() {
		loginDebugf("凭据保存成功 stored=%d 字节", len(raw))
	}
	return nil
}

// SignOut 只清理凭据库；二维码登录流程不存在任何浏览器会话或 WebView 窗口。
func (s *Service) SignOut(ctx context.Context) error {
	return s.vault.Delete(ctx, s.credentialKey())
}

// EncodeCredentials and DecodeCredentials are separate so tests never need a vault.

// credentialEnvelopePrefix 标识 gzip+base64 压缩信封；无前缀的字节按旧版
// 纯 JSON 凭据解码，保证信封引入前已保存的凭据继续可用。
const credentialEnvelopePrefix = "gz1:"

// EncodeCredentials 把会话数据编码为压缩信封 "gz1:" + base64(gzip(json))。
// 真机二维码登录会下发十余个 cookie（session 为 400+ 字符 JWT 形态），
// 明文 JSON 普遍超过 OS 凭据管理器的 2560 字节上限（mygo.MaxSecretSize）；
// cookie JSON 高度可压缩，压缩后远低于上限。
func EncodeCredentials(data model.SessionData) ([]byte, error) {
	plain, err := json.Marshal(data)
	if err != nil {
		return nil, err
	}
	return compressCredentialPayload(plain)
}

// compressCredentialPayload 压缩明文凭据 JSON 为带版本前缀的信封。
func compressCredentialPayload(plain []byte) ([]byte, error) {
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	if _, err := zw.Write(plain); err != nil {
		return nil, err
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	encoded := base64.StdEncoding.EncodeToString(buf.Bytes())
	out := make([]byte, 0, len(credentialEnvelopePrefix)+len(encoded))
	out = append(out, credentialEnvelopePrefix...)
	return append(out, encoded...), nil
}

// decodeCredentialPayload 识别 "gz1:" 压缩信封并解压；其余字节视为旧版
// 纯 JSON 凭据原样返回（向后兼容）。解压结果超过 maxJSONBytes 视为异常凭据。
func decodeCredentialPayload(raw []byte) ([]byte, error) {
	if !bytes.HasPrefix(raw, []byte(credentialEnvelopePrefix)) {
		return raw, nil
	}
	gz, err := base64.StdEncoding.DecodeString(string(raw[len(credentialEnvelopePrefix):]))
	if err != nil {
		return nil, fmt.Errorf("decode saved credentials: %w", err)
	}
	zr, err := gzip.NewReader(bytes.NewReader(gz))
	if err != nil {
		return nil, fmt.Errorf("decode saved credentials: %w", err)
	}
	defer zr.Close()
	plain, err := io.ReadAll(io.LimitReader(zr, maxJSONBytes+1))
	if err != nil {
		return nil, fmt.Errorf("decode saved credentials: %w", err)
	}
	if len(plain) > maxJSONBytes {
		return nil, fmt.Errorf("%w: credential payload too large", ErrInvalidSession)
	}
	return plain, nil
}

func DecodeCredentials(raw []byte) (model.SessionData, error) {
	var data model.SessionData
	if len(raw) == 0 || len(raw) > maxSecretSize {
		return data, fmt.Errorf("%w: invalid credential size", ErrInvalidSession)
	}
	plain, err := decodeCredentialPayload(raw)
	if err != nil {
		return data, err
	}
	if err := json.Unmarshal(plain, &data); err != nil {
		return data, fmt.Errorf("decode saved credentials: %w", err)
	}
	if err := validateCredentialShape(data); err != nil {
		return model.SessionData{}, err
	}
	data, err = sanitizeSession(data, time.Now())
	if err != nil {
		return model.SessionData{}, err
	}
	return data, nil
}

func validateCredentialShape(data model.SessionData) error {
	if len(data.Cookies) == 0 {
		return fmt.Errorf("%w: empty cookie set", ErrInvalidSession)
	}
	hasSession := false
	seen := make(map[string]struct{}, len(data.Cookies))
	for _, c := range data.Cookies {
		if !CookieBelongsToFeishu(c.Domain) {
			return fmt.Errorf("%w: non-Feishu cookie domain", ErrInvalidSession)
		}
		if strings.TrimSpace(c.Name) == "" || strings.TrimSpace(c.Value) == "" {
			return fmt.Errorf("%w: empty cookie name or value", ErrInvalidSession)
		}
		if c.Path != "" && !strings.HasPrefix(c.Path, "/") {
			return fmt.Errorf("%w: invalid cookie path", ErrInvalidSession)
		}
		key := c.Domain + "\x00" + c.Path + "\x00" + c.Name
		if _, ok := seen[key]; ok {
			return fmt.Errorf("%w: duplicate cookie", ErrInvalidSession)
		}
		seen[key] = struct{}{}
		// 二维码会话的 session cookie 通常是域级（.feishu.cn 或 .larksuite.com）、路径 /；
		// 只要域名属于飞书/Lark 且路径可应用到信使页即视为有效。
		if c.Name == "session" && cookiePathMatches(c.Path, "/messenger/") {
			hasSession = true
		}
	}
	if !hasSession {
		return fmt.Errorf("%w: missing web session cookie", ErrInvalidSession)
	}
	return nil
}

func sanitizeSession(data model.SessionData, now time.Time) (model.SessionData, error) {
	filtered := make([]model.StoredCookie, 0, len(data.Cookies))
	hasSession := false
	for _, c := range data.Cookies {
		if !CookieBelongsToFeishu(c.Domain) || strings.TrimSpace(c.Name) == "" || strings.TrimSpace(c.Value) == "" || (!c.Expires.IsZero() && !c.Expires.After(now)) {
			continue
		}
		if c.Path != "" && !strings.HasPrefix(c.Path, "/") {
			continue
		}
		filtered = append(filtered, c)
		if c.Name == "session" && cookiePathMatches(c.Path, "/messenger/") {
			hasSession = true
		}
	}
	if !hasSession {
		return model.SessionData{}, fmt.Errorf("%w: missing usable web session cookie", ErrInvalidSession)
	}
	sort.Slice(filtered, func(i, j int) bool {
		a, b := filtered[i], filtered[j]
		if a.Domain != b.Domain {
			return a.Domain < b.Domain
		}
		if a.Path != b.Path {
			return a.Path < b.Path
		}
		return a.Name < b.Name
	})
	data.Cookies = filtered
	return data, nil
}

func cookieValueForPath(cookies []model.StoredCookie, name, host, requestPath string) string {
	for _, c := range cookies {
		if c.Name == name && c.Value != "" && CookieAppliesToWebHost(c.Domain, host) && cookiePathMatches(c.Path, requestPath) {
			return c.Value
		}
	}
	return ""
}
