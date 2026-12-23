package feishumock

// CONNECT 代理（迭代 021 M5）：为复杂模块 WebView 提供真实流量的统一入口。
// 只监听 loopback，只允许登记的飞书/Lark/CDN 域；TLS 层按 SNI 动态签发
// Profile CA 证书，解密后的请求进入同一路由/回放/录制核心。

import (
	"bufio"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

// proxyAllowedSuffixes 是 CONNECT 允许的主机后缀（含根域）。
var proxyAllowedSuffixes = []string{
	".feishu.cn", ".larksuite.com",
	".feishucdn.com", ".larksuitecdn.com",
}

// proxyAllowedHost 判断 CONNECT 目标是否在登记域内。
func proxyAllowedHost(host string) bool {
	host = trimLower(strings.TrimSuffix(trimLower(host), "."))
	if host == "" {
		return false
	}
	for _, suffix := range proxyAllowedSuffixes {
		if host == strings.TrimPrefix(suffix, ".") || strings.HasSuffix(host, suffix) {
			return true
		}
	}
	return false
}

// startProxyListener 绑定 CONNECT 代理入口。
func (s *Server) startProxyListener() error {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return fmt.Errorf("feishumock: 绑定 CONNECT 代理失败: %w", err)
	}
	s.mu.Lock()
	s.proxyLn = ln
	s.mu.Unlock()
	go s.serveProxy(ln)
	return nil
}

// serveProxy 接受 CONNECT 隧道；白名单外显式拒绝（禁开放代理）。
func (s *Server) serveProxy(ln net.Listener) {
	for {
		conn, err := ln.Accept()
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return
			}
			continue
		}
		go s.handleProxyConn(conn)
	}
}

// handleProxyConn 读取 CONNECT 请求、建立 MITM TLS 并把解密后连接交给
// 统一 HTTP 处理链（与原生入口同一条 journaledHandler）。
func (s *Server) handleProxyConn(conn net.Conn) {
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(30 * time.Second))
	br := bufio.NewReader(conn)
	req, err := http.ReadRequest(br)
	if err != nil {
		return
	}
	if req.Method != http.MethodConnect {
		_, _ = io.WriteString(conn, "HTTP/1.1 405 Method Not Allowed\r\n\r\n")
		return
	}
	host := strings.Split(req.Host, ":")[0]
	if !proxyAllowedHost(host) {
		s.journ.add(JournalEntry{Kind: KindHTTP, Dir: "in", Host: host, Path: "<connect>",
			Unmatched: "非白名单 CONNECT 目标"})
		_, _ = io.WriteString(conn, "HTTP/1.1 403 Forbidden\r\n\r\n")
		return
	}
	if _, err := io.WriteString(conn, "HTTP/1.1 200 Connection Established\r\n\r\n"); err != nil {
		return
	}
	s.journ.add(JournalEntry{Kind: KindHTTP, Dir: "in", Host: host, Path: "<connect>"})
	conn.SetDeadline(time.Time{})
	tlsConn := tls.Server(conn, &tls.Config{GetCertificate: s.ca.GetCertificate, MinVersion: tls.VersionTLS12})
	if err := tlsConn.Handshake(); err != nil {
		s.journ.add(JournalEntry{Kind: KindHTTP, Dir: "in", Host: host, Path: "<connect>",
			Unmatched: "MITM 握手失败: " + err.Error()})
		return
	}
	s.journ.add(JournalEntry{Kind: KindHTTP, Dir: "in", Host: host, Path: "<mitm-up>"})
	// 复用原生入口同一处理链（含 record/passthrough/replay 模式语义）。
	server := &http.Server{
		Handler:           s.journaledHandler(s.route),
		ReadHeaderTimeout: 30 * time.Second,
	}
	serveErr := server.Serve(&singleListener{conn: tlsConn})
	if serveErr != nil && !errors.Is(serveErr, net.ErrClosed) && serveErr != http.ErrServerClosed {
		s.journ.add(JournalEntry{Kind: KindHTTP, Dir: "in", Host: host, Path: "<serve>",
			Unmatched: "代理 serve 失败: " + serveErr.Error()})
	}
}

// singleListener 把一条已建立连接包装为 Listener（http.Server.Serve 用）。
// 首次 Accept 返回连接；之后必须永久阻塞直到 Close——否则 Serve 在连接
// 仍在服务时就返回，外层 defer 关闭底层连接会掐死活动请求。
type singleListener struct {
	conn    net.Conn
	mu      sync.Mutex
	taken   bool
	closed  bool
	closeCh chan struct{}
}

func newSingleListener(conn net.Conn) *singleListener {
	return &singleListener{conn: conn, closeCh: make(chan struct{})}
}

func (l *singleListener) Accept() (net.Conn, error) {
	l.mu.Lock()
	if !l.taken && !l.closed {
		l.taken = true
		l.mu.Unlock()
		return l.conn, nil
	}
	l.mu.Unlock()
	<-l.closeCh
	return nil, net.ErrClosed
}

func (l *singleListener) Close() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		return nil
	}
	l.closed = true
	close(l.closeCh)
	return l.conn.Close()
}

func (l *singleListener) Addr() net.Addr { return l.conn.RemoteAddr() }
