// Package feishumock 提供完备的飞书服务器 Mock（迭代 021）：单一 HTTPS/WSS
// 入口按官方主机路由，携带 QR 登录、网关命令、WS 推送、媒体与头像的有状态
// 场景；支持 offline/record/replay/passthrough 四种模式（record/replay 见
// 迭代 021 M4）。生产与测试经 serverprofile.Profile 无缝切换。
//
// 安全边界：只监听 loopback；未注册路由显式失败；CA 私钥只在 Mock 进程内。
package feishumock

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"fmt"
	"math/big"
	"net"
	"sync"
	"time"
)

// CA 是 Mock 的证书签发机构：为任一官方主机名按需签发叶证书。
type CA struct {
	mu     sync.Mutex
	cert   *x509.Certificate
	key    *ecdsa.PrivateKey
	leaves map[string]tls.Certificate
	serial int64
}

// NewCA 生成自签 CA。
func NewCA() (*CA, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, fmt.Errorf("feishumock: 生成 CA 私钥失败: %w", err)
	}
	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "FeiCraft Mock CA"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(24 * 365 * time.Hour),
		IsCA:                  true,
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature,
		BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return nil, fmt.Errorf("feishumock: 生成 CA 证书失败: %w", err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		return nil, fmt.Errorf("feishumock: 解析 CA 证书失败: %w", err)
	}
	return &CA{cert: cert, key: key, leaves: map[string]tls.Certificate{}}, nil
}

// CACertPEM 返回 CA 公钥证书 PEM（写入 Profile 供客户端信任）。
func (c *CA) CACertPEM() []byte {
	return pemEncode("CERTIFICATE", c.cert.Raw)
}

// CertificateFor 返回 host 的叶证书（缓存复用）。Mock 只服务官方相关主机；
// 任意主机名的证书仅在 loopback Mock 内有效，不构成对外签发能力。
func (c *CA) CertificateFor(host string) (tls.Certificate, error) {
	host = normalizeHost(host)
	if host == "" {
		return tls.Certificate{}, fmt.Errorf("feishumock: 空 SNI 无法签发证书")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if leaf, ok := c.leaves[host]; ok {
		return leaf, nil
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return tls.Certificate{}, err
	}
	c.serial++
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(c.serial + 1),
		Subject:      pkix.Name{CommonName: host},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(24 * 365 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	if ip := net.ParseIP(host); ip != nil {
		tmpl.IPAddresses = []net.IP{ip}
	} else {
		tmpl.DNSNames = []string{host}
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, c.cert, &key.PublicKey, c.key)
	if err != nil {
		return tls.Certificate{}, fmt.Errorf("feishumock: 为 %s 签发证书失败: %w", host, err)
	}
	leaf := tls.Certificate{
		Certificate: [][]byte{der, c.cert.Raw},
		PrivateKey:  key,
	}
	c.leaves[host] = leaf
	return leaf, nil
}

// GetCertificate 实现 tls.Config.GetCertificate：按 ClientHello 的 SNI 签发。
func (c *CA) GetCertificate(hello *tls.ClientHelloInfo) (*tls.Certificate, error) {
	leaf, err := c.CertificateFor(hello.ServerName)
	if err != nil {
		return nil, err
	}
	return &leaf, nil
}

func normalizeHost(host string) string {
	host = trimLower(host)
	host = trimSuffixDot(host)
	return host
}

// CertificateFor 导出按主机签发叶证书（诊断与测试支撑）。
func (s *Server) CertificateFor(host string) (tls.Certificate, error) {
	return s.ca.CertificateFor(host)
}
