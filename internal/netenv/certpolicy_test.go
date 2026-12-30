package netenv_test

// 迭代 021 M5：WebView MITM 证书策略（只信 Profile CA + 登记域 + SAN 匹配）。

import (
	"path/filepath"
	"testing"

	"github.com/billgone/feicraft/internal/feishumock"
	"github.com/billgone/feicraft/internal/netenv"
	"github.com/billgone/feicraft/internal/serverprofile"
)

func TestVerifyMockCertificate(t *testing.T) {
	server, err := feishumock.New(feishumock.Options{Name: "cert"})
	if err != nil {
		t.Fatal(err)
	}
	if err := server.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = server.Close() })
	stateDir := t.TempDir()
	if _, err := server.WriteProfileFiles(stateDir); err != nil {
		t.Fatal(err)
	}
	profile, err := serverprofile.Load(filepath.Join(stateDir, "server-profile.json"))
	if err != nil {
		t.Fatal(err)
	}
	verify, err := netenv.VerifyMockCertificate(profile)
	if err != nil {
		t.Fatal(err)
	}
	leaf, err := server.CertificateFor("docs.feishu.cn")
	if err != nil {
		t.Fatal(err)
	}
	der := leaf.Certificate[0]
	if !verify("docs.feishu.cn", der) {
		t.Fatal("Mock CA 签发的登记域证书必须放行")
	}
	// 非 SAN 主机名不放行（防证书挪用）。
	if verify("base.feishu.cn", der) {
		t.Fatal("SAN 外主机不得放行")
	}
	// 登记域外主机不放行。
	if verify("evil.example.com", der) {
		t.Fatal("登记域外主机不得放行")
	}
	// 证书链不受信（另签一个自签证书）不放行。
	foreign, err := feishumock.New(feishumock.Options{Name: "foreign"})
	if err != nil {
		t.Fatal(err)
	}
	foreignLeaf, err := foreign.CertificateFor("docs.feishu.cn")
	if err != nil {
		t.Fatal(err)
	}
	if verify("docs.feishu.cn", foreignLeaf.Certificate[0]) {
		t.Fatal("非 Profile CA 签发的证书不得放行")
	}
}
