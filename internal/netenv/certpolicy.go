package netenv

// WebView 证书策略（迭代 021 M5）：Mock Profile 下复杂模块 WebView 的 MITM
// 证书只信任 Profile CA 签发且目标在登记域内的证书——fail closed，不扩大
// 系统信任（禁止自动改系统根证书）。

import (
	"crypto/x509"
	"strings"

	"github.com/billgone/feicraft/internal/serverprofile"
)

// allowedProxySuffixes 与 feishumock 的 CONNECT 白名单一致（登记域）。
var allowedProxySuffixes = []string{
	".feishu.cn", ".larksuite.com",
	".feishucdn.com", ".larksuitecdn.com",
}

// allowedProxyHost 判断 WebView 目标主机是否在登记域内。
func allowedProxyHost(host string) bool {
	host = strings.ToLower(strings.TrimSuffix(strings.ToLower(host), "."))
	if host == "" {
		return false
	}
	for _, suffix := range allowedProxySuffixes {
		if host == strings.TrimPrefix(suffix, ".") || strings.HasSuffix(host, suffix) {
			return true
		}
	}
	return false
}

// VerifyMockCertificate 返回 WebView 证书错误策略：host 在登记域内且证书链
// 能以 Profile CA 验证（叶证书由 Mock CA 签发）才放行。
func VerifyMockCertificate(profile serverprofile.Profile) (func(host string, der []byte) bool, error) {
	pool, err := profile.CACertPool()
	if err != nil {
		return nil, err
	}
	return func(host string, der []byte) bool {
		if !allowedProxyHost(host) {
			return false
		}
		certificate, err := x509.ParseCertificate(der)
		if err != nil {
			return false
		}
		chains, err := certificate.Verify(x509.VerifyOptions{Roots: pool})
		if err != nil || len(chains) == 0 {
			return false
		}
		// 主机名必须出现在叶证书的 SAN 中（防止把任意受信证书挂到官方域）。
		hostname := strings.ToLower(strings.TrimSuffix(strings.ToLower(host), "."))
		for _, name := range certificate.DNSNames {
			if strings.EqualFold(name, hostname) {
				return true
			}
		}
		for _, ip := range certificate.IPAddresses {
			if ip.String() == hostname {
				return true
			}
		}
		return false
	}, nil
}
