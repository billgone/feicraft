package feishumock

// Server 是统一 Mock 服务：单一 loopback HTTPS/WSS 入口按官方主机路由，
// 全部主机证书由内置 CA 按 SNI 动态签发；另有独立 loopback 控制面。

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"github.com/billgone/feicraft/internal/serverprofile"
)

// Mode 是 Mock 服务模式（迭代 021）：offline 有状态合成；record 转发真实
// 飞书并录制；replay 按 cassette 严格回放；passthrough 仅转发不落盘。
// record/replay/passthrough 由 M4 实现，当前仅 offline 可用。
type Mode string

const (
	ModeOffline     Mode = "offline"
	ModeRecord      Mode = "record"
	ModeReplay      Mode = "replay"
	ModePassthrough Mode = "passthrough"
)

// Options 是 Server 构造选项。
type Options struct {
	Mode Mode
	// Name 是 Profile 名（凭据键后缀），空则默认 "mock"。
	Name string
	// Now 注入时钟；nil 用真实时间。
	Now func() time.Time
	// CaptureDir 是 record 模式的录制输出目录（调用方显式选择的本机目录）。
	CaptureDir string
	// ReplayDir 是 replay 模式的 cassette 目录（capture.fcap）。
	ReplayDir string
	// UpstreamAddr 把官方主机拨到指定 host:port（测试伪上游）；生产留空走真实 DNS。
	UpstreamAddr map[string]string
	// UpstreamCA 信任伪上游 CA（测试）；生产留空用系统根。
	UpstreamCA *x509.CertPool
}

// Server 是 feishumock 服务实例。
type Server struct {
	ca    *CA
	mode  Mode
	name  string
	now   func() time.Time
	route *routeTable
	journ *journal
	state *scenario

	mu         sync.Mutex
	nativeLn   net.Listener
	controlLn  net.Listener
	proxyLn    net.Listener
	nativeSrv  *http.Server
	controlSrv *http.Server
	started    bool
	ws         *wsHub
	faults     map[int32]faultResponse

	// M4：record/passthrough/replay 运行态。
	upstream      *http.Transport
	upstreamWS    *websocket.Dialer
	upstreamQuery map[string]string
	upstreamCA    *x509.CertPool
	record        *recorder
	replay        *replayIndex
	wsRecorder    *recorder // 与 HTTP 共用 recorder；预留 WS 独立录制位

	// M3d：场景测试支撑（testsupport.go）。
	commandHooks   map[int32]func(payload []byte) ([]byte, error)
	commandCapture func(command int32, body []byte)
	onWSConnect    func()
	onWSClose      func()
}

// New 构造 Server（不监听）。offline 为默认；record/passthrough 需要上游
// 事实，replay 需要 cassette。
func New(opts Options) (*Server, error) {
	switch opts.Mode {
	case "", ModeOffline, ModeRecord, ModeReplay, ModePassthrough:
	default:
		return nil, fmt.Errorf("feishumock: 未知模式 %q", opts.Mode)
	}
	ca, err := NewCA()
	if err != nil {
		return nil, err
	}
	name := opts.Name
	if name == "" {
		name = "mock"
	}
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	s := &Server{
		ca: ca, mode: opts.Mode, name: name, now: now,
		route: newRouteTable(), journ: newJournal(2048), ws: newWSHub(),
		upstream:      upstreamTransport(opts.UpstreamAddr, opts.UpstreamCA),
		upstreamWS:    upstreamWSDialer(opts.UpstreamAddr, opts.UpstreamCA),
		upstreamQuery: opts.UpstreamAddr,
		upstreamCA:    opts.UpstreamCA,
	}
	s.state = newScenario(now)
	switch opts.Mode {
	case ModeRecord, ModePassthrough:
		if opts.Mode == ModeRecord && opts.CaptureDir == "" {
			return nil, fmt.Errorf("feishumock: record 模式必须显式指定录制目录")
		}
		if opts.Mode == ModeRecord {
			rec, err := openRecorder(opts.CaptureDir)
			if err != nil {
				return nil, err
			}
			s.record = rec
		}
	case ModeReplay:
		if opts.ReplayDir == "" {
			return nil, fmt.Errorf("feishumock: replay 模式必须显式指定 cassette 目录")
		}
		index, err := loadReplayIndex(opts.ReplayDir)
		if err != nil {
			return nil, err
		}
		s.replay = index
	}
	s.installRoutes()
	s.installControlRoutes()
	return s, nil
}

// installRoutes 注册全部官方主机路由；各面handler分文件实现。
func (s *Server) installRoutes() {
	s.installAuthRoutes()
	s.installGatewayRoutes()
	s.installWSRoutes()
	s.installContactCommands()
	s.installCalendarCommands()
	s.installMediaRoutes()
}

// installControlRoutes 预留控制面路由安装点（controlMux 已内联注册）。
func (s *Server) installControlRoutes() {}

// Start 绑定 loopback 入口并开始服务。native 为官方主机的 HTTPS/WSS 入口，
// control 为控制面（纯 HTTP）。重复调用报错。
func (s *Server) Start() error {
	s.mu.Lock()
	if s.started {
		s.mu.Unlock()
		return errors.New("feishumock: 服务已启动")
	}
	nativeLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		s.mu.Unlock()
		return fmt.Errorf("feishumock: 绑定原生入口失败: %w", err)
	}
	controlLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		_ = nativeLn.Close()
		s.mu.Unlock()
		return fmt.Errorf("feishumock: 绑定控制面失败: %w", err)
	}
	s.nativeLn, s.controlLn = nativeLn, controlLn
	s.started = true
	s.mu.Unlock()

	tlsCfg := &tls.Config{
		GetCertificate: s.ca.GetCertificate,
		MinVersion:     tls.VersionTLS12,
		NextProtos:     []string{"http/1.1"},
	}
	s.nativeSrv = &http.Server{
		Handler:   s.journaledHandler(s.route),
		TLSConfig: tlsCfg,
		// Mock 只服务 loopback；读取超时放宽以支持长轮询场景，空闲由 WS 层管理。
		ReadHeaderTimeout: 30 * time.Second,
	}
	go func() { _ = s.nativeSrv.ServeTLS(nativeLn, "", "") }()
	s.controlSrv = &http.Server{Handler: s.controlMux()}
	go func() { _ = s.controlSrv.Serve(controlLn) }()
	if err := s.startProxyListener(); err != nil {
		_ = s.Close()
		return err
	}
	return nil
}

// Close 停止服务并释放监听；record 模式落盘 manifest。
func (s *Server) Close() error {
	cloudDocServers.Delete(s)
	s.mu.Lock()
	if !s.started {
		s.mu.Unlock()
		return nil
	}
	s.started = false
	native, control, proxy := s.nativeLn, s.controlLn, s.proxyLn
	recorder := s.record
	s.mu.Unlock()
	if recorder != nil {
		_ = recorder.Close(s.mode)
	}
	if s.nativeSrv != nil {
		_ = s.nativeSrv.Close()
	}
	if s.controlSrv != nil {
		_ = s.controlSrv.Close()
	}
	var first error
	if native != nil {
		if err := native.Close(); err != nil && !errors.Is(err, net.ErrClosed) && first == nil {
			first = err
		}
	}
	if control != nil {
		if err := control.Close(); err != nil && !errors.Is(err, net.ErrClosed) && first == nil {
			first = err
		}
	}
	if proxy != nil {
		if err := proxy.Close(); err != nil && !errors.Is(err, net.ErrClosed) && first == nil {
			first = err
		}
	}
	return first
}

// NativeAddr 返回原生 HTTPS/WSS 入口地址；未启动为空串。
func (s *Server) NativeAddr() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.nativeLn == nil {
		return ""
	}
	return s.nativeLn.Addr().String()
}

// ProxyAddr 返回 CONNECT 代理入口地址；未启动为空串。
func (s *Server) ProxyAddr() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.proxyLn == nil {
		return ""
	}
	return s.proxyLn.Addr().String()
}

// ControlAddr 返回控制面地址；未启动为空串。
func (s *Server) ControlAddr() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.controlLn == nil {
		return ""
	}
	return s.controlLn.Addr().String()
}

// Profile 生成客户端切换用的 serverprofile.Profile（含状态目录）。
// stateDir 由调用方提供（生产为 feishumock 工作目录；测试用临时目录）。
func (s *Server) Profile(stateDir string) serverprofile.Profile {
	return serverprofile.Profile{
		Version:     1,
		Name:        s.name,
		NativeHTTPS: s.NativeAddr(),
		Proxy:       s.ProxyAddr(),
		CACertPath:  s.caCertPath(stateDir),
		StateDir:    stateDir,
	}
}

func (s *Server) caCertPath(stateDir string) string {
	return filepath.Join(stateDir, "ca.pem")
}

// CACertPEM 导出 CA 公钥证书。
func (s *Server) CACertPEM() []byte { return s.ca.CACertPEM() }

// Mode 返回当前模式。
func (s *Server) Mode() Mode { return s.mode }

// WriteProfileFiles 把 CA 证书与 server-profile.json 写入 stateDir。
func (s *Server) WriteProfileFiles(stateDir string) (serverprofile.Profile, error) {
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		return serverprofile.Profile{}, fmt.Errorf("feishumock: 创建状态目录失败: %w", err)
	}
	profile := s.Profile(stateDir)
	if err := os.WriteFile(profile.CACertPath, s.CACertPEM(), 0o600); err != nil {
		return serverprofile.Profile{}, fmt.Errorf("feishumock: 写入 CA 证书失败: %w", err)
	}
	body, err := json.MarshalIndent(profile, "", "  ")
	if err != nil {
		return serverprofile.Profile{}, err
	}
	path := filepath.Join(stateDir, "server-profile.json")
	if err := os.WriteFile(path, body, 0o600); err != nil {
		return serverprofile.Profile{}, fmt.Errorf("feishumock: 写入 Profile 失败: %w", err)
	}
	return profile, nil
}

// Journal 返回通信记录快照。
func (s *Server) Journal() []JournalEntry { return s.journ.snapshot() }

// Reset 场景复位（保留 CA 与端口，不清空 journal 外的通信记录配置）。
func (s *Server) Reset() {
	cloudDocServers.Delete(s)
	s.state.reset()
	s.journ.reset()
}

// ResetJournal 清空通信记录。
func (s *Server) ResetJournal() { s.journ.reset() }

// routeTable 按 host+path 分派请求；host 支持后缀通配（如 .feishucdn.com），
// path 支持前缀匹配（下载路径含动态段）。
type routeTable struct {
	mu     sync.RWMutex
	routes []route
}

type route struct {
	host    string // 精确主机或后缀通配（".feishucdn.com" 形式）
	path    string // 精确路径或前缀（prefix=true）
	method  string // 空为任意
	prefix  bool   // path 按前缀匹配
	handler http.HandlerFunc
}

func newRouteTable() *routeTable { return &routeTable{} }

func (t *routeTable) add(host, path, method string, handler http.HandlerFunc) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.routes = append(t.routes, route{host: trimLower(host), path: normalizePath(path), method: strings.ToUpper(method), handler: handler})
}

func (t *routeTable) addPrefix(host, prefix, method string, handler http.HandlerFunc) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.routes = append(t.routes, route{host: trimLower(host), path: prefix, method: strings.ToUpper(method), prefix: true, handler: handler})
}

// ServeHTTP 按官方主机与路径分派；未注册路由显式失败（禁静默兜底）。
// 命中优先级：精确主机+精确路径 > 精确主机+前缀 > 通配主机。
func (t *routeTable) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	host := requestHost(r)
	path := normalizePath(r.URL.Path)
	t.mu.RLock()
	var best *route
	bestScore := 0
	for i := range t.routes {
		rt := &t.routes[i]
		if !hostMatches(rt.host, host) {
			continue
		}
		if rt.prefix {
			if !strings.HasPrefix(path, rt.path) {
				continue
			}
		} else if rt.path != path {
			continue
		}
		if rt.method != "" && rt.method != r.Method {
			continue
		}
		score := 1
		if rt.host != "" && !strings.HasPrefix(rt.host, ".") {
			score += 2
		}
		if !rt.prefix {
			score += 1
		}
		if score > bestScore {
			best, bestScore = rt, score
		}
	}
	t.mu.RUnlock()
	if best == nil {
		http.Error(w, "feishumock: 未注册路由 "+host+path, http.StatusNotFound)
		return
	}
	best.handler(w, r)
}

func requestHost(r *http.Request) string {
	return trimLower(strings.Split(r.Host, ":")[0])
}

func normalizePath(p string) string {
	if p == "" {
		return "/"
	}
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	return p
}

func hostMatches(pattern, host string) bool {
	if pattern == "" || pattern == host {
		return true
	}
	if strings.HasPrefix(pattern, ".") {
		return strings.HasSuffix(host, pattern)
	}
	return false
}

// ServeUntil 以 context 控制 Start/Close 生命周期（cmd/feishumock 用）。
func (s *Server) ServeUntil(ctx context.Context) error {
	if err := s.Start(); err != nil {
		return err
	}
	<-ctx.Done()
	return s.Close()
}

// journaledHandler 包装路由表：非 offline 模式先走模式处理器（回放/直通），
// 否则进入有状态路由；随后把协议事实写入 journal（不含 cookie/query/正文）。
func (s *Server) journaledHandler(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var inner http.Handler = next
		if s.mode == ModeReplay || s.mode == ModeRecord || s.mode == ModePassthrough {
			inner = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				s.serveModeHTTP(w, r)
			})
		}
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		inner.ServeHTTP(rec, r)
		s.journ.add(JournalEntry{
			Kind: KindHTTP, Dir: "in",
			Host: requestHost(r), Path: r.URL.Path,
			Command: r.Header.Get("X-Command"),
			Status:  rec.status, Bytes: rec.bytes,
		})
	})
}

// serveModeHTTP 按 replay/record/passthrough 服务一个 HTTP 请求。
// WS 升级请求交回路由表（WS 处理器自行区分模式：直通/回放/离线）。
func (s *Server) serveModeHTTP(w http.ResponseWriter, r *http.Request) {
	if strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
		s.route.ServeHTTP(w, r)
		return
	}
	if s.mode == ModeReplay {
		s.serveReplayHTTP(w, r)
		return
	}
	s.serveUpstreamHTTP(w, r)
}

// serveReplayHTTP 严格匹配 cassette 并回放；miss 显式失败。
func (s *Server) serveReplayHTTP(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxGatewayBodyBytes))
	if err != nil {
		http.Error(w, "feishumock: 读取回放请求失败", http.StatusBadRequest)
		return
	}
	key := httpMatchKey(r.Method, requestHost(r), r.URL.Path, r.Header.Get("X-Command"), body, r.Header.Get("Content-Type"))
	event, err := s.replay.matchHTTP(key)
	if err != nil {
		s.journ.add(JournalEntry{Kind: KindHTTP, Dir: "in", Host: requestHost(r), Path: r.URL.Path,
			Command: r.Header.Get("X-Command"), Unmatched: "回放未命中"})
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	respBody, err := s.replay.readBlob(event.RespBodyRef)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	for name, values := range event.RespHeaders {
		for _, v := range values {
			if text, ok := v.(string); ok {
				w.Header().Add(name, text)
			}
		}
	}
	if w.Header().Get("Content-Type") == "" {
		if event.Command != "" || event.Path == "/im/gateway/" {
			w.Header().Set("Content-Type", "application/x-protobuf")
		} else {
			w.Header().Set("Content-Type", "application/json")
		}
	}
	status := event.Status
	if status == 0 {
		status = http.StatusOK
	}
	w.WriteHeader(status)
	_, _ = w.Write(respBody)
}

// serveUpstreamHTTP 把请求按原 URL 转发真实上游，回写响应；record 模式落盘。
func (s *Server) serveUpstreamHTTP(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxGatewayBodyBytes))
	if err != nil {
		http.Error(w, "feishumock: 读取请求失败", http.StatusBadRequest)
		return
	}
	upstreamURL := "https://" + r.Host + r.RequestURI
	upstreamReq, err := http.NewRequestWithContext(r.Context(), r.Method, upstreamURL, bytes.NewReader(body))
	if err != nil {
		http.Error(w, "feishumock: 构建上游请求失败", http.StatusBadGateway)
		return
	}
	upstreamReq.Header = r.Header.Clone()
	start := time.Now()
	resp, err := s.upstream.RoundTrip(upstreamReq)
	duration := time.Since(start)
	if err != nil {
		if s.record != nil {
			s.record.RecordHTTP(&HTTPEvent{
				Method: r.Method, Host: requestHost(r), Path: r.URL.Path,
				Command: r.Header.Get("X-Command"), Error: err.Error(), DurationMS: duration.Milliseconds(),
			}, body, nil)
		}
		http.Error(w, "feishumock: 上游请求失败（record 模式不伪造成功）", http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()
	respBody, err := io.ReadAll(io.LimitReader(resp.Body, maxGatewayBodyBytes))
	if err != nil {
		http.Error(w, "feishumock: 读上游响应失败", http.StatusBadGateway)
		return
	}
	if s.record != nil {
		s.record.RecordHTTP(&HTTPEvent{
			Method: r.Method, Host: requestHost(r), Path: r.URL.Path,
			Command: r.Header.Get("X-Command"), Status: resp.StatusCode,
			DurationMS:  duration.Milliseconds(),
			RespHeaders: recordedResponseHeaders(resp.Header),
			MatchKey:    httpMatchKey(r.Method, requestHost(r), r.URL.Path, r.Header.Get("X-Command"), body, r.Header.Get("Content-Type")),
		}, body, respBody)
	}
	for _, name := range []string{"Content-Type", "Set-Cookie", "X-Flow-Key", "Location"} {
		if values := resp.Header.Values(name); len(values) > 0 {
			for _, v := range values {
				w.Header().Add(name, v)
			}
		}
	}
	w.WriteHeader(resp.StatusCode)
	_, _ = w.Write(respBody)
}

// statusRecorder 捕获响应状态与字节数；必须转发 Hijacker/Flusher，
// 否则 WS 升级（gorilla Hijack）与流式响应会失败。
type statusRecorder struct {
	http.ResponseWriter
	status int
	bytes  int
}

func (r *statusRecorder) WriteHeader(code int) {
	if r.status == http.StatusOK {
		r.status = code
	}
	r.ResponseWriter.WriteHeader(code)
}

func (r *statusRecorder) Write(p []byte) (int, error) {
	n, err := r.ResponseWriter.Write(p)
	r.bytes += n
	return n, err
}

func (r *statusRecorder) Flush() {
	if f, ok := r.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (r *statusRecorder) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	h, ok := r.ResponseWriter.(http.Hijacker)
	if !ok {
		return nil, nil, errors.New("feishumock: 底层连接不支持 Hijack")
	}
	return h.Hijack()
}
