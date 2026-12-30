package desktop

// 迭代 021：Mock Profile 装配测试——激活时传输指向本地 Mock、状态目录与凭据
// 键全部隔离；未设置 Profile 时保持生产行为不变。

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"math/big"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/billgone/feicraft/internal/auth"
	"github.com/billgone/feicraft/internal/serverprofile"
)

// writeMockProfileFiles 生成 CA 证书与 server-profile.json，返回 Profile 路径。
func writeMockProfileFiles(t *testing.T) string {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "FeiCraft Mock CA"},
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
	dir := t.TempDir()
	caPath := filepath.Join(dir, "ca.pem")
	if err := os.WriteFile(caPath, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600); err != nil {
		t.Fatal(err)
	}
	body := `{"version":1,"name":"ittest","native_https":"127.0.0.1:18443","ca_cert":"` + filepath.ToSlash(caPath) + `","state_dir":"` + filepath.ToSlash(filepath.Join(dir, "state")) + `"}`
	path := filepath.Join(dir, "server-profile.json")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

type keyRecordingVault struct {
	getKeys []string
}

func (v *keyRecordingVault) Get(_ context.Context, key string) ([]byte, error) {
	v.getKeys = append(v.getKeys, key)
	return nil, auth.ErrNoCredentials
}
func (v *keyRecordingVault) Set(_ context.Context, _ string, _ []byte) error { return nil }
func (v *keyRecordingVault) Delete(_ context.Context, _ string) error        { return errors.New("not set") }

// Profile 激活时：SQLite/持久化目录进入 state_dir，凭据键追加 Profile 后缀。
func TestProfileWiringIsolatesStateAndCredentials(t *testing.T) {
	path := writeMockProfileFiles(t)
	profile, err := serverprofile.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	vault := &keyRecordingVault{}
	a, err := New(Options{Profile: &profile, Vault: vault})
	if err != nil {
		t.Fatalf("Profile 装配失败: %v", err)
	}
	defer a.Close()
	if got := a.window.PersistenceDir(); got != profile.StateDir {
		t.Fatalf("持久化目录未隔离: %q", got)
	}
	dbPath := filepath.Join(profile.StateDir, "feicraft", "messages.db")
	if _, err := os.Stat(dbPath); err != nil {
		t.Fatalf("消息库未写入 Profile 状态目录: %v", err)
	}
	// Restore 走凭据库读取：键必须带 Profile 后缀。
	if _, err := a.service.Restore(context.Background()); !errors.Is(err, auth.ErrNoCredentials) {
		t.Fatalf("Restore 错误 = %v", err)
	}
	if len(vault.getKeys) != 1 || vault.getKeys[0] != auth.CredentialKey+".ittest" {
		t.Fatalf("凭据键未隔离: %v", vault.getKeys)
	}
}

// 环境变量路径与显式注入等价。
func TestProfileFromEnvWiring(t *testing.T) {
	path := writeMockProfileFiles(t)
	t.Setenv(serverprofile.EnvVar, path)
	vault := &keyRecordingVault{}
	a, err := New(Options{Vault: vault})
	if err != nil {
		t.Fatalf("环境变量 Profile 装配失败: %v", err)
	}
	defer a.Close()
	if a.window.PersistenceDir() == "" {
		t.Fatal("环境变量激活 Profile 后持久化目录未隔离")
	}
	if len(vault.getKeys) != 0 {
		t.Fatalf("构造阶段不应读取凭据库: %v", vault.getKeys)
	}
}

// 未激活 Profile 时行为保持不变：凭据键无后缀。
func TestWithoutProfileVaultKeysUnchanged(t *testing.T) {
	vault := &keyRecordingVault{}
	a, err := New(Options{Vault: vault, HTTP: gatewayHTTP{}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.service.Restore(context.Background()); !errors.Is(err, auth.ErrNoCredentials) {
		t.Fatalf("Restore 错误 = %v", err)
	}
	if len(vault.getKeys) != 1 || vault.getKeys[0] != auth.CredentialKey {
		t.Fatalf("无 Profile 时凭据键被改动: %v", vault.getKeys)
	}
}
