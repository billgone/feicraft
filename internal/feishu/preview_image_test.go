package feishu

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/sha256"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/billgone/feicraft/internal/model"
)

// 迭代 023 链接预览图（2026-12-28 真机 + 官方 JS module 858956 实证）：
// DOC_IMAGE 缩略图走 secret_url GET（带会话 Cookie 与 locale/
// use-new-default-thumbnail 头），secret_type=2 为 AES-CBC；无 nonce 时
// IV 取密文前 16 字节、密钥为 SHA-256(decrypt_key 字符串)，有 nonce 时
// key/nonce 均为 Base64。输出明文图片字节。

func previewTestCBC(t *testing.T, plain []byte, key string, iv []byte) []byte {
	t.Helper()
	sum := sha256.Sum256([]byte(key))
	block, err := aes.NewCipher(sum[:])
	if err != nil {
		t.Fatal(err)
	}
	pad := aes.BlockSize - len(plain)%aes.BlockSize
	padded := append(append([]byte(nil), plain...), bytes.Repeat([]byte{byte(pad)}, pad)...)
	out := make([]byte, len(padded))
	cipher.NewCBCEncrypter(block, iv).CryptBlocks(out, padded)
	return append(append([]byte(nil), iv...), out...)
}

func previewTestClient(t *testing.T, check func(*http.Request)) (*Client, string) {
	t.Helper()
	old := validatePreviewImageURL
	validatePreviewImageURL = func(raw string) error {
		if len(raw) > 8 && raw[:8] == "http://1" {
			return nil
		}
		return validatePreviewImageDownloadURL(raw)
	}
	t.Cleanup(func() { validatePreviewImageURL = old })
	client := actionGateway(t, nil, nil)
	client.session.Cookies = []model.StoredCookie{
		{Name: "scoped", Value: "yes", Domain: "127.0.0.1", Path: "/space/"},
		{Name: "wronghost", Value: "no", Domain: "example.com", Path: "/"},
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if check != nil {
			check(r)
		}
		plain := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 1, 2, 3, 4}
		data := previewTestCBC(t, plain, "decrypt-key-sample", []byte("0123456789abcdef"))
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write(data)
	}))
	t.Cleanup(server.Close)
	return client, server.URL
}

func TestDownloadPreviewImageDecryptsAESCBC(t *testing.T) {
	const thumbPath = "/space/api/file/thumbnail/f/cdp-sheet-x/"
	client, baseURL := previewTestClient(t, func(r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != thumbPath {
			t.Errorf("缩略图请求不符: %s %s", r.Method, r.URL.String())
		}
		for header, want := range map[string]string{
			"locale":                      "zh-CN",
			"use-new-default-thumbnail":   "true",
			"content-type":                "application/x-www-form-urlencoded",
			"request-id":                  "nonempty",
		} {
			got := r.Header.Get(header)
			if header == "request-id" {
				if got == "" {
					t.Errorf("缺少 request-id 头")
				}
				continue
			}
			if got != want {
				t.Errorf("请求头 %s = %q, want %q", header, got, want)
			}
		}
		if cookie, err := r.Cookie("scoped"); err != nil || cookie.Value != "yes" {
			t.Errorf("缺少作用域 cookie: %v", err)
		}
		if _, err := r.Cookie("wronghost"); err == nil {
			t.Errorf("泄露无关 cookie")
		}
	})
	metadata := &MediaMetadata{
		Kind: "preview_image", MessageID: "om_1", ChatID: "oc_1", Key: "pv_1",
		SourceURL: baseURL + thumbPath, DecryptKey: "decrypt-key-sample", CipherType: 2,
	}
	download, err := client.DownloadMedia(context.Background(), metadata, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	want := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 1, 2, 3, 4}
	if !bytes.Equal(download.Data, want) {
		t.Fatalf("解密结果不符: %x", download.Data)
	}
	if download.FileName == "" || download.MIME != "image/png" {
		t.Fatalf("下载元数据不符: %+v", download)
	}
}

func TestDownloadPreviewImageNonceBranchAndRejects(t *testing.T) {
	plain := []byte{0xff, 0xd8, 0xff, 0xe0, 9, 8, 7}
	key := bytes.Repeat([]byte{7}, 32)
	iv := []byte("abcdefghijklmnop")
	block, _ := aes.NewCipher(key)
	pad := aes.BlockSize - len(plain)%aes.BlockSize
	padded := append(append([]byte(nil), plain...), bytes.Repeat([]byte{byte(pad)}, pad)...)
	raw := make([]byte, len(padded))
	cipher.NewCBCEncrypter(block, iv).CryptBlocks(raw, padded)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(raw)
	}))
	defer server.Close()
	old := validatePreviewImageURL
	validatePreviewImageURL = func(string) error { return nil }
	t.Cleanup(func() { validatePreviewImageURL = old })
	client := actionGateway(t, nil, nil)
	metadata := &MediaMetadata{
		Kind: "preview_image", MessageID: "om_1", ChatID: "oc_1", Key: "pv_1",
		SourceURL: server.URL + "/thumb",
		DecryptKey: base64.StdEncoding.EncodeToString(key),
		DecryptNonce: base64.StdEncoding.EncodeToString(iv),
		CipherType: 2,
	}
	download, err := client.DownloadMedia(context.Background(), metadata, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(download.Data, plain) {
		t.Fatalf("nonce 分支解密结果不符: %x", download.Data)
	}
	// 不支持的类型必须显式报错（禁止静默兜底）。
	metadata.CipherType = 9
	if _, err := client.DownloadMedia(context.Background(), metadata, 1<<20); err == nil {
		t.Fatal("不支持的加密类型应报错")
	}
	if err := validatePreviewImageDownloadURL("http://example.com/thumb"); err == nil {
		t.Fatal("非 HTTPS 应被拒绝")
	}
	if err := validatePreviewImageDownloadURL("https://evil.example/thumb"); err == nil {
		t.Fatal("非飞书主机应被拒绝")
	}
	if err := validatePreviewImageDownloadURL("https://internal-api-space.feishu.cn/space/api/file/thumbnail/f/x"); err != nil {
		t.Fatalf("合法飞书缩略图地址被拒绝: %v", err)
	}
}
