package feishumock

// Server 是统一 Mock 服务：单一 loopback HTTPS/WSS 入口按官方主机路由，
// 全部主机证书由内置 CA 按 SNI 动态签发；另有独立 loopback 控制面。

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/qiangyt/FeiCraft/internal/serverprofile"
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
	nativeSrv  *http.Server
	controlSrv *http.Server
	started    bool
	ws         *wsHub
	faults     map[int32]int
}

// New 构造 Server（不监听）。当前仅支持 offline 模式。
func New(opts Options) (*Server, error) {
	switch opts.Mode {
	case "", ModeOffline:
		opts.Mode = ModeOffline
	default:
		return nil, fmt.Errorf("feishumock: 模式 %q 尚未实现（当前仅 offline）", opts.Mode)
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
	}
	s.state = newScenario(now)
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
	return nil
}

// Close 停止服务并释放监听。
func (s *Server) Close() error {
	s.mu.Lock()
	if !s.started {
		s.mu.Unlock()
		return nil
	}
	s.started = false
	native, control := s.nativeLn, s.controlLn
	s.mu.Unlock()
	if s.nativeSrv != nil {
		_ = s.nativeSrv.Close()
	}
	if s.controlSrv != nil {
		_ = s.controlSrv.Close()
	}
	var first error
	if native != nil {
		if err := native.Close(); err != nil && first == nil {
			first = err
		}
	}
	if control != nil {
		if err := control.Close(); err != nil && first == nil {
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
		Proxy:       s.NativeAddr(), // CONNECT 代理入口由 M5 独立监听；当前复用原生入口地址占位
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

// journaledHandler 包装路由表：把每个请求的协议事实写入 journal（不含
// cookie/query/正文）。
func (s *Server) journaledHandler(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r)
		s.journ.add(JournalEntry{
			Kind: KindHTTP, Dir: "in",
			Host: requestHost(r), Path: r.URL.Path,
			Command: r.Header.Get("X-Command"),
			Status:  rec.status, Bytes: rec.bytes,
		})
	})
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
