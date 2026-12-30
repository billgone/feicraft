// Package netenv 在保留官方 URL/Host/TLS 语义的前提下，把飞书官方域名的
// HTTP 与 WebSocket 传输重定向到本地 Mock 服务器（迭代 021）。
//
// 约束：
//   - HTTP Host、TLS SNI、Cookie、Origin、Referer 全部保持官方值，只有
//     TCP 拨号目标换成 Mock 入口——登录 Cookie 域、QR 最终化 URL 白名单、
//     媒体/头像 host 校验等生产安全语义不受影响。
//   - TLS 证书校验始终开启（ServerName=官方主机，RootCAs=Profile CA），
//     禁止 InsecureSkipVerify。
//   - 只监听/只拨号 loopback；Mock 模式下禁用环境代理，直连本地入口。
package netenv

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/gorilla/websocket"
	"github.com/billgone/feicraft/internal/feishu"
	"github.com/billgone/feicraft/internal/serverprofile"
)

// requestTimeout 与生产 auth/feishu 客户端的 15 秒超时一致。
const requestTimeout = 15 * time.Second

// Redirection 持有把官方域名拨号到 Mock 的最小事实。
type Redirection struct {
	// MockAddr 是 Mock 原生 HTTPS/WSS 入口（loopback host:port）。
	MockAddr string
	// RootCAs 是信任 Mock 证书的证书池（来自 Profile CA）。
	RootCAs *x509.CertPool
}

// NewRedirection 从激活的 Profile 构建重定向事实。
func NewRedirection(profile serverprofile.Profile) (Redirection, error) {
	if !profile.Active() {
		return Redirection{}, errors.New("netenv: Profile 未激活")
	}
	pool, err := profile.CACertPool()
	if err != nil {
		return Redirection{}, err
	}
	return Redirection{MockAddr: profile.NativeHTTPS, RootCAs: pool}, nil
}

// DialTLS 建立"拨到 Mock、SNI 为官方主机"的 TLS 连接。loopback 地址直连
// （Mock 控制面与测试服务）。http.Transport 与 gorilla WebSocket 共用：
// 两者都接受已握手的 TLS 连接。
func (r Redirection) DialTLS(ctx context.Context, network, addr string) (net.Conn, error) {
	if network != "tcp" {
		return nil, fmt.Errorf("netenv: 不支持的网络 %q", network)
	}
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, fmt.Errorf("netenv: 非法地址 %q", addr)
	}
	target := addr
	if !isLoopbackHost(host) {
		target = r.MockAddr
	}
	conn, err := (&net.Dialer{Timeout: requestTimeout, KeepAlive: 30 * time.Second}).DialContext(ctx, "tcp", target)
	if err != nil {
		return nil, err
	}
	tlsConn := tls.Client(conn, &tls.Config{
		ServerName: host,
		RootCAs:    r.RootCAs,
		MinVersion: tls.VersionTLS12,
	})
	if err := tlsConn.HandshakeContext(ctx); err != nil {
		_ = conn.Close()
		return nil, err
	}
	return tlsConn, nil
}

// HTTPTransport 构建共享 Transport：禁用环境代理（Mock 流量直连本地入口），
// TLS 拨号走 DialTLS。
func (r Redirection) HTTPTransport() *http.Transport {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	transport.DialTLSContext = r.DialTLS
	return transport
}

// AuthHTTPClient 构建 auth 用的客户端：15 秒超时且不自动跟随重定向
// （QR 最终化必须逐跳收集 Set-Cookie，与 auth.New 的默认行为一致）。
func (r Redirection) AuthHTTPClient() *http.Client {
	return &http.Client{
		Timeout:   requestTimeout,
		Transport: r.HTTPTransport(),
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

// GatewayHTTPClient 构建网关/媒体用的客户端：15 秒超时，跟随重定向
// （与 feishu.New 的默认客户端语义一致）。
func (r Redirection) GatewayHTTPClient() *http.Client {
	return &http.Client{Timeout: requestTimeout, Transport: r.HTTPTransport()}
}

// WSDialer 构建 feishu.Dialer 实现：重定向到 Mock 并携带区域网页来源。
// origin 由调用方传 Region.WebOrigin()。
func (r Redirection) WSDialer(origin string) WSDialer {
	return WSDialer{redirection: r, origin: origin}
}

// WSDialer 实现 feishu.Dialer；生产默认拨号器之外唯一的 Mock 拨号路径。
type WSDialer struct {
	redirection Redirection
	origin      string
}

// Dial 连接官方 WS URL（重定向到 Mock），错误保持与生产一致的脱敏文案。
func (d WSDialer) Dial(ctx context.Context, raw string) (feishu.WebSocketConn, error) {
	if _, err := parseWSS(raw); err != nil {
		return nil, err
	}
	dialer := websocket.Dialer{
		NetDialTLSContext: d.redirection.DialTLS,
		HandshakeTimeout:  requestTimeout,
	}
	conn, resp, err := dialer.DialContext(ctx, raw, http.Header{"Origin": []string{d.origin}})
	if resp != nil && resp.Body != nil {
		_ = resp.Body.Close()
	}
	if err != nil {
		// Gateway query 含 ticket，绝不进入错误/日志（与生产 defaultDialer 一致）。
		return nil, errors.New("connect to Feishu gateway failed")
	}
	return conn, nil
}

func parseWSS(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "wss" || u.Host == "" || u.User != nil {
		return nil, errors.New("invalid gateway URL")
	}
	return u, nil
}

func isLoopbackHost(host string) bool {
	host = strings.ToLower(strings.Trim(host, "[]"))
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
