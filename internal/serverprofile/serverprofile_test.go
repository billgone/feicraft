package serverprofile

// 迭代 021：Profile 解析与校验测试。Profile 是生产与测试共用的唯一 Mock
// 切换点；任何非法输入必须 fail closed（禁静默兜底）。

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// writeTestCA 生成自签 CA 证书（仅证书，无私钥）写入临时文件。
func writeTestCA(t *testing.T, dir string) string {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "FeiCraft Test Mock CA"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		IsCA:                  true,
		KeyUsage:              x509.KeyUsageCertSign,
		BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "ca.pem")
	if err := os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func validProfileJSON(caCert, stateDir string) string {
	return `{
  "version": 1,
  "name": "iter021",
  "native_https": "127.0.0.1:18443",
  "proxy": "127.0.0.1:18443",
  "ca_cert": "` + filepath.ToSlash(caCert) + `",
  "state_dir": "` + filepath.ToSlash(stateDir) + `"
}`
}

// writeProfile 写一份合法 Profile 并返回其路径与解析结果。
func writeProfile(t *testing.T) (string, Profile) {
	t.Helper()
	dir := t.TempDir()
	ca := writeTestCA(t, dir)
	path := filepath.Join(dir, "server-profile.json")
	body := validProfileJSON(ca, filepath.Join(dir, "state"))
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	profile, err := Load(path)
	if err != nil {
		t.Fatalf("Load 合法 Profile 失败: %v", err)
	}
	return path, profile
}

// Load 必须解析合法 Profile、创建 state 目录并报告激活状态。
func TestLoadParsesProfileAndCreatesStateDir(t *testing.T) {
	_, profile := writeProfile(t)
	if !profile.Active() {
		t.Fatal("解析成功后必须处于激活态")
	}
	if profile.Name != "iter021" || profile.NativeHTTPS != "127.0.0.1:18443" || profile.Proxy != "127.0.0.1:18443" {
		t.Fatalf("字段解析错误: %+v", profile)
	}
	info, err := os.Stat(profile.StateDir)
	if err != nil || !info.IsDir() {
		t.Fatalf("state 目录未创建: %v", err)
	}
}

// 合法 Profile 的 CA 必须能装入证书池，且文件不含私钥。
func TestCACertPoolAcceptsCertificateOnly(t *testing.T) {
	_, profile := writeProfile(t)
	pool, err := profile.CACertPool()
	if err != nil {
		t.Fatalf("CACertPool 失败: %v", err)
	}
	if pool == nil {
		t.Fatal("证书池为空")
	}
}

// 非法输入全部 fail closed。
func TestLoadRejectsInvalidProfiles(t *testing.T) {
	dir := t.TempDir()
	ca := writeTestCA(t, dir)
	cases := []struct {
		name string
		body string
	}{
		{name: "未知版本", body: `{"version":99,"name":"x","native_https":"127.0.0.1:1","ca_cert":"` + filepath.ToSlash(ca) + `","state_dir":"` + filepath.ToSlash(dir) + `"}`},
		{name: "空名称", body: `{"version":1,"name":"","native_https":"127.0.0.1:1","ca_cert":"` + filepath.ToSlash(ca) + `","state_dir":"` + filepath.ToSlash(dir) + `"}`},
		{name: "名称含非法字符", body: `{"version":1,"name":"Bad_Name","native_https":"127.0.0.1:1","ca_cert":"` + filepath.ToSlash(ca) + `","state_dir":"` + filepath.ToSlash(dir) + `"}`},
		{name: "非 loopback 入口", body: `{"version":1,"name":"x","native_https":"10.1.2.3:8443","ca_cert":"` + filepath.ToSlash(ca) + `","state_dir":"` + filepath.ToSlash(dir) + `"}`},
		{name: "缺 CA 路径", body: `{"version":1,"name":"x","native_https":"127.0.0.1:1","state_dir":"` + filepath.ToSlash(dir) + `"}`},
		{name: "CA 文件缺失", body: `{"version":1,"name":"x","native_https":"127.0.0.1:1","ca_cert":"` + filepath.ToSlash(filepath.Join(dir, "missing.pem")) + `","state_dir":"` + filepath.ToSlash(dir) + `"}`},
		{name: "state 目录相对路径", body: `{"version":1,"name":"x","native_https":"127.0.0.1:1","ca_cert":"` + filepath.ToSlash(ca) + `","state_dir":"rel/state"}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(dir, "profile.json")
			if err := os.WriteFile(path, []byte(tc.body), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := Load(path); err == nil {
				t.Fatalf("%s 必须被拒绝", tc.name)
			}
		})
	}
}

// CA 文件含私钥必须拒绝：Profile 只允许公钥证书，私钥属于 Mock 进程。
func TestLoadRejectsCAPrivateKey(t *testing.T) {
	dir := t.TempDir()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	caPath := filepath.Join(dir, "leaked.pem")
	if err := os.WriteFile(caPath, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: der}), 0o600); err != nil {
		t.Fatal(err)
	}
	body := `{"version":1,"name":"x","native_https":"127.0.0.1:1","ca_cert":"` + filepath.ToSlash(caPath) + `","state_dir":"` + filepath.ToSlash(dir) + `"}`
	path := filepath.Join(dir, "profile.json")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err == nil {
		t.Fatal("含私钥的 CA 文件必须被拒绝")
	}
}

// FromEnv 未设置环境变量时必须返回未激活零值且不产生副作用。
func TestFromEnvUnsetReturnsInactive(t *testing.T) {
	profile, err := FromEnv(func(string) string { return "" })
	if err != nil {
		t.Fatalf("未设置 Profile 必须不报错: %v", err)
	}
	if profile.Active() {
		t.Fatal("未设置环境变量时不得激活")
	}
	if profile.Name != "" || profile.StateDir != "" {
		t.Fatalf("未激活 Profile 必须为零值: %+v", profile)
	}
}

// FromEnv 设置环境变量时加载对应 Profile。
func TestFromEnvLoadsProfile(t *testing.T) {
	path, want := writeProfile(t)
	profile, err := FromEnv(func(name string) string {
		if name == EnvVar {
			return path
		}
		return ""
	})
	if err != nil {
		t.Fatal(err)
	}
	if !profile.Active() || profile.Name != want.Name {
		t.Fatalf("FromEnv 加载失败: %+v", profile)
	}
}

// FromEnv 指向坏文件必须报错，禁止静默回落真实网络。
func TestFromEnvRejectsBrokenProfile(t *testing.T) {
	if _, err := FromEnv(func(name string) string { return filepath.Join(t.TempDir(), "missing.json") }); err == nil {
		t.Fatal("环境变量指向缺失文件必须报错")
	}
}

// 凭据键后缀必须稳定且只含安全字符（与 vault 键拼接）。
func TestVaultKeySuffix(t *testing.T) {
	_, profile := writeProfile(t)
	if got := profile.VaultKeySuffix(); got != ".iter021" {
		t.Fatalf("VaultKeySuffix = %q, want %q", got, ".iter021")
	}
	var zero Profile
	if zero.VaultKeySuffix() != "" {
		t.Fatal("未激活 Profile 不得产生键后缀")
	}
}
