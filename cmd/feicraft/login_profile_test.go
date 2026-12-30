package main

// 迭代 021：login 子命令的 Mock Profile 装配测试。

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/billgone/feicraft/internal/auth"
	"github.com/billgone/feicraft/internal/serverprofile"
)

func writeLoginProfile(t *testing.T) *serverprofile.Profile {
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
	body := `{"version":1,"name":"logintest","native_https":"127.0.0.1:18443","ca_cert":"` + filepath.ToSlash(caPath) + `","state_dir":"` + filepath.ToSlash(filepath.Join(dir, "state")) + `"}`
	path := filepath.Join(dir, "server-profile.json")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	profile, err := serverprofile.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	return &profile
}

// 显式注入 Profile 时：凭据库带后缀隔离，HTTP 换成本地 Mock 的不跟随重定向客户端。
func TestLoginAuthDepsWithProfile(t *testing.T) {
	profile := writeLoginProfile(t)
	vault, httpDoer, got, err := loginAuthDeps(loginDeps{profile: profile})
	if err != nil {
		t.Fatal(err)
	}
	if !got.Active() || got.Name != "logintest" {
		t.Fatalf("Profile 解析错误: %+v", got)
	}
	keyed, ok := vault.(serverprofile.KeyedVault)
	if !ok {
		t.Fatalf("凭据库未隔离: %T", vault)
	}
	if keyed.Suffix != ".logintest" {
		t.Fatalf("键后缀错误: %q", keyed.Suffix)
	}
	client, ok := httpDoer.(*http.Client)
	if !ok || client == nil {
		t.Fatalf("HTTP 客户端未替换: %T", httpDoer)
	}
	if client.CheckRedirect == nil {
		t.Fatal("Mock auth 客户端必须保持不跟随重定向")
	}
}

// 未激活 Profile 时保持生产原样：vault/HTTP 原样透传。
func TestLoginAuthDepsWithoutProfile(t *testing.T) {
	fakeVault := &cliVault{}
	fakeGateway := &fakeLoginGateway{}
	vault, httpDoer, profile, err := loginAuthDeps(loginDeps{vault: fakeVault, http: fakeGateway})
	if err != nil {
		t.Fatal(err)
	}
	if profile.Active() {
		t.Fatal("未设置 Profile 不得激活")
	}
	if vault != auth.Vault(fakeVault) || httpDoer != auth.HTTPDoer(fakeGateway) {
		t.Fatal("无 Profile 时注入依赖必须原样透传")
	}
}
