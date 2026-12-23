// Package serverprofile 加载飞书 Mock 服务器 Profile：生产与测试共用的唯一
// Mock 切换点（迭代 021）。
//
// 生产通过环境变量 FEICRAFT_FEISHU_PROFILE 指向 server-profile.json；未设置
// 时返回零值 Profile，生产装配路径与真实网络行为保持逐字节一致。Profile 同
// 时承担运行状态隔离：凭据键后缀、SQLite/媒体/持久化目录都派生自 state_dir，
// 保证 Mock 登录不覆盖真实凭据、合成消息不写入真实消息库。
//
// 安全边界：Profile 只允许携带 CA 公钥证书；发现私钥块立即拒绝。入口地址
// 只允许 loopback——Mock 永不监听外部接口。任何非法输入 fail closed，禁止
// 静默回落真实网络（AGENTS.md #19）。
package serverprofile

import (
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// EnvVar 是生产读取 Profile 路径的环境变量。
const EnvVar = "FEICRAFT_FEISHU_PROFILE"

// Profile 描述一次 Mock 会话所需的全部事实。零值表示未激活（走真实网络）。
type Profile struct {
	// Version 是 Profile 格式版本，当前固定 1。
	Version int `json:"version"`
	// Name 是 Profile 名（凭据键后缀与日志标识），只允许 [a-z0-9-]。
	Name string `json:"name"`
	// NativeHTTPS 是 Mock 原生 HTTPS/WSS 入口（host:port，loopback）。
	NativeHTTPS string `json:"native_https"`
	// Proxy 是 Mock CONNECT 代理入口（host:port，loopback）；可为空。
	Proxy string `json:"proxy"`
	// CACertPath 是 Mock CA 公钥证书文件路径。
	CACertPath string `json:"ca_cert"`
	// StateDir 是本 Profile 的隔离运行状态目录（SQLite/媒体/持久化设置）。
	StateDir string `json:"state_dir"`
}

// Active 报告 Profile 是否激活。
func (p Profile) Active() bool { return p.Name != "" }

// VaultKeySuffix 返回凭据库键后缀（含前导点）；未激活时为空串。
func (p Profile) VaultKeySuffix() string {
	if !p.Active() {
		return ""
	}
	return "." + p.Name
}

var namePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)

// FromEnv 按环境变量加载 Profile；未设置时返回未激活零值。
func FromEnv(getenv func(string) string) (Profile, error) {
	path := strings.TrimSpace(getenv(EnvVar))
	if path == "" {
		return Profile{}, nil
	}
	return Load(path)
}

// Load 读取并校验 Profile 文件；成功时创建 state 目录（0700）。
func Load(path string) (Profile, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return Profile{}, fmt.Errorf("读取飞书 Mock Profile 失败: %w", err)
	}
	p, err := parse(raw)
	if err != nil {
		return Profile{}, fmt.Errorf("解析飞书 Mock Profile %s 失败: %w", path, err)
	}
	if err := os.MkdirAll(p.StateDir, 0o700); err != nil {
		return Profile{}, fmt.Errorf("创建 Mock 状态目录失败: %w", err)
	}
	return p, nil
}

func parse(raw []byte) (Profile, error) {
	var p Profile
	if err := json.Unmarshal(raw, &p); err != nil {
		return Profile{}, err
	}
	if p.Version != 1 {
		return Profile{}, fmt.Errorf("不支持的 Profile 版本 %d（当前仅支持 1）", p.Version)
	}
	if !namePattern.MatchString(p.Name) {
		return Profile{}, errors.New("Profile 名称非法（只允许小写字母、数字与连字符）")
	}
	if !loopbackHostPort(p.NativeHTTPS) {
		return Profile{}, fmt.Errorf("native_https 必须是 loopback host:port，实际 %q", p.NativeHTTPS)
	}
	if p.Proxy != "" && !loopbackHostPort(p.Proxy) {
		return Profile{}, fmt.Errorf("proxy 必须是 loopback host:port，实际 %q", p.Proxy)
	}
	if strings.TrimSpace(p.CACertPath) == "" {
		return Profile{}, errors.New("缺少 ca_cert")
	}
	if !filepath.IsAbs(p.StateDir) {
		return Profile{}, errors.New("state_dir 必须是绝对路径")
	}
	if _, err := p.CACertPool(); err != nil {
		return Profile{}, err
	}
	return p, nil
}

// CACertPool 读取 CA 证书并构建证书池。文件含私钥块、非证书块或解析失败
// 一律拒绝。
func (p Profile) CACertPool() (*x509.CertPool, error) {
	raw, err := os.ReadFile(p.CACertPath)
	if err != nil {
		return nil, fmt.Errorf("读取 Mock CA 证书失败: %w", err)
	}
	pool := x509.NewCertPool()
	sawCert := false
	rest := raw
	for {
		var block *pem.Block
		block, rest = pem.Decode(rest)
		if block == nil {
			break
		}
		if block.Type != "CERTIFICATE" {
			return nil, fmt.Errorf("CA 文件含非法块 %q（只允许证书，禁止私钥）", block.Type)
		}
		if _, err := x509.ParseCertificate(block.Bytes); err != nil {
			return nil, fmt.Errorf("CA 证书解析失败: %w", err)
		}
		pool.AddCert(mustCert(block.Bytes))
		sawCert = true
	}
	if !sawCert {
		return nil, errors.New("CA 文件不含任何证书")
	}
	return pool, nil
}

// loopbackHostPort 校验 host:port 的主机部分是 loopback。
func loopbackHostPort(raw string) bool {
	host, _, err := net.SplitHostPort(raw)
	if err != nil {
		return false
	}
	host = strings.Trim(host, "[]")
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// mustCert 解析 DER 证书；调用前已校验可解析。
func mustCert(der []byte) *x509.Certificate {
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		return &x509.Certificate{Raw: der}
	}
	return cert
}
