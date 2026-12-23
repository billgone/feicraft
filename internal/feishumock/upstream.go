package feishumock

// 上游直通通道（迭代 021 M4）：record/passthrough 模式按原 Host 连接真实
// 飞书并双向转发。UpstreamAddr 允许测试把"真实上游"指向本地伪上游；生产
// record 模式留空即走真实 DNS/TLS。

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"net"
	"net/http"
	"time"

	"github.com/gorilla/websocket"
)

const upstreamTimeout = 20 * time.Second

// upstreamTransport 构建"按原 URL 直连真实上游"的 Transport；override 把
// 官方主机拨到指定 host:port（本地伪上游测试），upstreamCA 信任伪上游 CA。
func upstreamTransport(override map[string]string, upstreamCA *x509.CertPool) *http.Transport {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	transport.ResponseHeaderTimeout = upstreamTimeout
	if override != nil || upstreamCA != nil {
		transport.DialTLSContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, _, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, err
			}
			target := addr
			if override != nil {
				if mapped, ok := override[host]; ok {
					target = mapped
				}
			}
			conn, err := (&net.Dialer{Timeout: upstreamTimeout}).DialContext(ctx, "tcp", target)
			if err != nil {
				return nil, err
			}
			tlsConn := tls.Client(conn, &tls.Config{
				ServerName: host,
				RootCAs:    upstreamCA,
				MinVersion: tls.VersionTLS12,
			})
			if err := tlsConn.HandshakeContext(ctx); err != nil {
				_ = conn.Close()
				return nil, err
			}
			return tlsConn, nil
		}
	}
	return transport
}

// upstreamWSDialer 构建 WS 上游拨号器（保留原 query，SNI 为官方主机）。
func upstreamWSDialer(override map[string]string, upstreamCA *x509.CertPool) *websocket.Dialer {
	return &websocket.Dialer{
		HandshakeTimeout: upstreamTimeout,
		TLSClientConfig: &tls.Config{
			RootCAs:    upstreamCA,
			MinVersion: tls.VersionTLS12,
		},
		NetDialTLSContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, _, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, err
			}
			target := addr
			if override != nil {
				if mapped, ok := override[host]; ok {
					target = mapped
				}
			}
			conn, err := (&net.Dialer{Timeout: upstreamTimeout}).DialContext(ctx, "tcp", target)
			if err != nil {
				return nil, err
			}
			tlsConn := tls.Client(conn, &tls.Config{
				ServerName: host,
				RootCAs:    upstreamCA,
				MinVersion: tls.VersionTLS12,
			})
			if err := tlsConn.HandshakeContext(ctx); err != nil {
				_ = conn.Close()
				return nil, err
			}
			return tlsConn, nil
		},
	}
}

