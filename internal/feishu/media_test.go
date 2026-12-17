package feishu

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/qiangyt/FeiCraft/internal/model"
	pbentities "github.com/qiangyt/FeiCraft/internal/pb/entities/entities"
	goproto "google.golang.org/protobuf/proto"
)

func mediaMessage(t *testing.T, kind pbentities.Message_Type, content goproto.Message) *pbentities.Message {
	return &pbentities.Message{Id: goproto.String("msg"), ChatId: goproto.String("chat"), Type: kind.Enum(), Content: mustActionMarshal(t, content)}
}

func TestDecodeMediaMetadata(t *testing.T) {
	tests := []struct {
		name    string
		message *pbentities.Message
		key     string
		kind    string
		size    int64
		crypto  bool
	}{
		{"图片", mediaMessage(t, pbentities.Message_IMAGE, &pbentities.ImageContent{ImageV2: &pbentities.ImageSetV2{ImageKey: goproto.String("img"), Crypto: &pbentities.Crypto{Type: pbentities.Crypto_AES_256_GCM.Enum()}}}), "img", "image", 0, true},
		{"文件", mediaMessage(t, pbentities.Message_FILE, &pbentities.FileContent{Key: goproto.String("file"), Name: goproto.String("../a.txt"), Size: goproto.Int64(12), Mime: goproto.String("text/plain")}), "file", "file", 12, false},
		{"语音", mediaMessage(t, pbentities.Message_AUDIO, &pbentities.AudioContent{Key: goproto.String("audio"), Duration: goproto.Int32(5), Size: goproto.Int64(9)}), "audio", "audio", 9, false},
		{"视频", mediaMessage(t, pbentities.Message_MEDIA, &pbentities.MediaContent{Key: goproto.String("media"), Name: goproto.String("v.mp4"), Duration: goproto.Int32(8), Size: goproto.Int64(10)}), "media", "media", 10, false},
		{"卡片", mediaMessage(t, pbentities.Message_CARD, &pbentities.CardContent{Type: pbentities.CardContent_TEXT.Enum(), CardDesc: goproto.String("摘要"), CardHeader: &pbentities.CardContent_CardHeader{Title: goproto.String("卡片")}, JsonCard: goproto.String(`{"title":"卡片"}`), Richtext: &pbentities.RichText{InnerText: goproto.String(""), Elements: &pbentities.RichTextElements{}}}), "", "card", 0, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			metadata, err := DecodeMediaMetadata(tc.message)
			if err != nil {
				t.Fatal(err)
			}
			if metadata.Key != tc.key || metadata.Kind != tc.kind || metadata.Size != tc.size || metadata.Encrypted != tc.crypto {
				t.Fatalf("元数据不符: %+v", metadata)
			}
			if tc.kind == "card" && (metadata.Title != "卡片" || !strings.Contains(metadata.JSONCard, "卡片") || !strings.Contains(metadata.Text, "摘要")) {
				t.Fatalf("卡片元数据不符: %+v", metadata)
			}
		})
	}
	if _, err := DecodeMediaMetadata(&pbentities.Message{Type: pbentities.Message_TEXT.Enum()}); !errors.Is(err, ErrUnsupportedMedia) {
		t.Fatalf("文本应返回不支持媒体: %v", err)
	}
	if _, err := DecodeMediaMetadata(mediaMessage(t, pbentities.Message_IMAGE, &pbentities.ImageContent{})); err == nil {
		t.Fatal("空图片应被拒绝")
	}
}

func mediaDownloadClient(t *testing.T, body []byte, status int, check func(*http.Request)) *Client {
	t.Helper()
	oldValidator := validateMediaURL
	validateMediaURL = func(raw string) error {
		if strings.HasPrefix(raw, "http://127.0.0.1:") {
			return nil
		}
		return oldValidator(raw)
	}
	t.Cleanup(func() { validateMediaURL = oldValidator })
	client := actionGateway(t, nil, nil)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		check(r)
		w.WriteHeader(status)
		_, _ = w.Write(body)
	}))
	t.Cleanup(server.Close)
	client.gatewayURL = server.URL + "/im/gateway/"
	client.session.Cookies = []model.StoredCookie{
		{Name: "scoped", Value: "yes", Domain: "127.0.0.1", Path: "/download/", Secure: false},
		{Name: "wrongpath", Value: "no", Domain: "127.0.0.1", Path: "/im/"},
		{Name: "wronghost", Value: "no", Domain: "example.com", Path: "/"},
	}
	return client
}

func TestDownloadMediaCookieHostPathAndSafeName(t *testing.T) {
	client := mediaDownloadClient(t, []byte("data"), http.StatusOK, func(r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/download/messages/msg/keys/img%20key" || r.URL.Query().Get("chat_id") != "chat" {
			t.Errorf("下载路径或查询不符: %s %s", r.Method, r.URL.String())
		}
		if cookie, err := r.Cookie("scoped"); err != nil || cookie.Value != "yes" {
			t.Errorf("缺少作用域 cookie: %v", err)
		}
		for _, name := range []string{"wrongpath", "wronghost"} {
			if _, err := r.Cookie(name); err == nil {
				t.Errorf("泄露了无关 cookie %s", name)
			}
		}
	})
	metadata, err := DecodeMediaMetadata(mediaMessage(t, pbentities.Message_FILE, &pbentities.FileContent{Key: goproto.String("img key"), Name: goproto.String(`..\..\evil?.txt`), Mime: goproto.String("text/plain")}))
	if err != nil {
		t.Fatal(err)
	}
	download, err := client.DownloadMedia(context.Background(), metadata, 5)
	if err != nil || string(download.Data) != "data" || download.FileName != "evil_.txt" {
		t.Fatalf("下载结果不符: %+v, %v", download, err)
	}
	if _, err := client.DownloadMedia(context.Background(), metadata, 3); err == nil || !strings.Contains(err.Error(), "too large") {
		t.Fatalf("应拒绝超限内容: %v", err)
	}
}

type cancelHTTPDoer struct{ called atomic.Bool }

func (d *cancelHTTPDoer) Do(r *http.Request) (*http.Response, error) {
	d.called.Store(true)
	<-r.Context().Done()
	return nil, r.Context().Err()
}

func TestDownloadMediaCancellationAndHTTPS(t *testing.T) {
	client := actionGateway(t, nil, nil)
	client.gatewayURL = "https://internal-api-lark-api.feishu.cn/im/gateway/"
	doer := &cancelHTTPDoer{}
	client.http = doer
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	metadata := &MediaMetadata{Kind: "file", MessageID: "msg", Key: "key", ChatID: "chat"}
	if _, err := client.DownloadMedia(ctx, metadata, 10); !errors.Is(err, context.Canceled) {
		t.Fatalf("取消应返回 context.Canceled: %v", err)
	}
	if !doer.called.Load() {
		t.Fatal("应把取消上下文传递给 HTTP 客户端")
	}
	if err := validateMediaDownloadURL("http://example.com/download/messages/msg/keys/key"); err == nil {
		t.Fatal("非 HTTPS 下载地址应被拒绝")
	}
	if err := validateMediaDownloadURL("https://evil.example/download/messages/msg/keys/key"); err == nil {
		t.Fatal("非文件主机地址应被拒绝")
	}
	metadata.Key = "../secret"
	if _, err := client.DownloadMedia(context.Background(), metadata, 10); err == nil {
		t.Fatal("路径穿越 key 应被拒绝")
	}
}

func sealedImage(plain []byte) (key, nonce, sealed []byte) {
	key = []byte("0123456789abcdef0123456789abcdef")
	nonce = []byte("0123456789ab")
	block, _ := aes.NewCipher(key)
	gcm, _ := cipher.NewGCM(block)
	return key, nonce, gcm.Seal(nil, nonce, plain, nil)
}

func TestDownloadImageV2AESGCM(t *testing.T) {
	key, nonce, sealed := sealedImage([]byte("image-data"))
	client := mediaDownloadClient(t, sealed, http.StatusOK, func(r *http.Request) {})
	client.session.Cookies[0].Secure = false
	metadata, err := DecodeMediaMetadata(mediaMessage(t, pbentities.Message_IMAGE, &pbentities.ImageContent{ImageV2: &pbentities.ImageSetV2{ImageKey: goproto.String("img"), Crypto: &pbentities.Crypto{Type: pbentities.Crypto_AES_256_GCM.Enum(), Cipher: &pbentities.Cipher{Secret: key, Nonce: nonce}}}}))
	if err != nil {
		t.Fatal(err)
	}
	download, err := client.DownloadMedia(context.Background(), metadata, 100)
	if err != nil || !bytes.Equal(download.Data, []byte("image-data")) {
		t.Fatalf("解密结果不符: %q, %v", download.Data, err)
	}
	metadata.Encryption = &pbentities.Crypto{Type: pbentities.Crypto_AES_CTR.Enum()}
	if _, err := client.DownloadMedia(context.Background(), metadata, 100); !errors.Is(err, ErrUnsupportedMedia) {
		t.Fatalf("不支持的加密应明确返回错误: %v", err)
	}
	metadata.Encryption = &pbentities.Crypto{Type: pbentities.Crypto_AES_256_GCM.Enum(), Cipher: &pbentities.Cipher{Secret: key, Nonce: nonce}}
	sealed[len(sealed)-1] ^= 1
	if _, err := client.DownloadMedia(context.Background(), metadata, 100); err == nil || !strings.Contains(err.Error(), "decrypt") {
		t.Fatalf("认证失败应返回解密错误: %v", err)
	}
}

func TestDownloadMediaReadErrorAndCanceledBody(t *testing.T) {
	oldValidator := validateMediaURL
	validateMediaURL = func(string) error { return nil }
	defer func() { validateMediaURL = oldValidator }()
	client := actionGateway(t, nil, nil)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	defer server.Close()
	client.gatewayURL = server.URL + "/im/gateway/"
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	_, err := client.DownloadMedia(ctx, &MediaMetadata{Kind: "file", MessageID: "msg", Key: "key", ChatID: "chat"}, 100)
	if err == nil || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("读取取消应返回下载错误: %v", err)
	}
}
