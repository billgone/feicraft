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

	"github.com/billgone/feicraft/internal/model"
	pbentities "github.com/billgone/feicraft/internal/pb/entities/entities"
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

// ---- 以下为覆盖率补齐新增测试：断言解码回退、下载边界与发送错误透传 ----

// 未知消息类型与坏内容字节都必须显式报错；旧版 ImageSet 优先 image_key、
// 再回退 key；卡片标题优先 main_title；无头卡片标题为空不报错。
func TestDecodeMediaMetadataFallbacksAndErrors(t *testing.T) {
	if _, err := DecodeMediaMetadata(mediaMessage(t, pbentities.Message_Type(99), &pbentities.TextContent{})); err == nil || !strings.Contains(err.Error(), "unsupported media") {
		t.Fatalf("未知类型应报不支持: %v", err)
	}
	bad := mediaMessage(t, pbentities.Message_FILE, &pbentities.FileContent{Key: goproto.String("k")})
	bad.Content = []byte{0xff, 0xff, 0xff}
	if _, err := DecodeMediaMetadata(bad); err == nil || !strings.Contains(err.Error(), "decode Feishu media content failed") {
		t.Fatalf("坏内容字节应报解码失败: %v", err)
	}
	legacy, err := DecodeMediaMetadata(mediaMessage(t, pbentities.Message_IMAGE, &pbentities.ImageContent{Image: &pbentities.ImageSet{ImageKey: goproto.String("ik")}}))
	if err != nil || legacy.Key != "ik" {
		t.Fatalf("旧版图片应取 image_key: %+v, %v", legacy, err)
	}
	legacyKey, err := DecodeMediaMetadata(mediaMessage(t, pbentities.Message_IMAGE, &pbentities.ImageContent{Image: &pbentities.ImageSet{Key: goproto.String("k2")}}))
	if err != nil || legacyKey.Key != "k2" {
		t.Fatalf("旧版图片缺 image_key 应回退 key: %+v, %v", legacyKey, err)
	}
	rich := &pbentities.RichText{InnerText: goproto.String(""), Elements: &pbentities.RichTextElements{}}
	main, err := DecodeMediaMetadata(mediaMessage(t, pbentities.Message_CARD, &pbentities.CardContent{Type: pbentities.CardContent_TEXT.Enum(), CardHeader: &pbentities.CardContent_CardHeader{MainTitle: goproto.String("主"), Title: goproto.String("副")}, Richtext: rich}))
	if err != nil || main.Title != "主" {
		t.Fatalf("卡片标题应优先 main_title: %+v, %v", main, err)
	}
	none, err := DecodeMediaMetadata(mediaMessage(t, pbentities.Message_CARD, &pbentities.CardContent{Type: pbentities.CardContent_TEXT.Enum(), Richtext: rich}))
	if err != nil || none.Title != "" {
		t.Fatalf("无头卡片标题应为空且不报错: %+v, %v", none, err)
	}
}

// 下载的输入校验边界：nil 上下文、零/负上限回落默认、超过 100MiB 硬顶、
// 声明大小超限、非法网关基址都必须显式报错。
func TestDownloadMediaGuards(t *testing.T) {
	client := actionGateway(t, nil, nil)
	metadata := &MediaMetadata{Kind: "file", MessageID: "msg", Key: "key", ChatID: "chat"}
	if _, err := client.DownloadMedia(nil, metadata, 10); err == nil {
		t.Fatal("nil 上下文应报错")
	}
	client.gatewayURL = "/relative/no-host/"
	if _, err := client.DownloadMedia(context.Background(), metadata, 10); err == nil || !strings.Contains(err.Error(), "invalid media download base URL") {
		t.Fatalf("非法基址应报错: %v", err)
	}
	client.gatewayURL = "https://internal-api-lark-api.feishu.cn/im/gateway/"
	if _, err := client.DownloadMedia(context.Background(), metadata, 200<<20); err == nil || !strings.Contains(err.Error(), "100 MiB") {
		t.Fatalf("超过 100MiB 上限应报错: %v", err)
	}
	// 零上限回落默认后必须能完成一次真实下载。
	serving := mediaDownloadClient(t, []byte("data"), http.StatusOK, func(*http.Request) {})
	small := &MediaMetadata{Kind: "file", MessageID: "msg", Key: "key", ChatID: "chat", Size: 4}
	if got, err := serving.DownloadMedia(context.Background(), small, 0); err != nil || string(got.Data) != "data" {
		t.Fatalf("零上限应回落默认并完成下载: %+v, %v", got, err)
	}
	big := *small
	big.Size = 101 << 20
	if _, err := serving.DownloadMedia(context.Background(), &big, 0); err == nil || !strings.Contains(err.Error(), "too large") {
		t.Fatalf("声明大小超限应报错: %v", err)
	}
}

// 无 Content-Length 的超限响应必须在读满上限后拒绝，不能依赖声明长度。
func TestDownloadMediaRejectsUndeclaredOversize(t *testing.T) {
	// 直接构造 chunked（无 Content-Length）响应服务器。
	oldValidator := validateMediaURL
	validateMediaURL = func(raw string) error {
		if strings.HasPrefix(raw, "http://127.0.0.1:") {
			return nil
		}
		return oldValidator(raw)
	}
	t.Cleanup(func() { validateMediaURL = oldValidator })
	fresh := actionGateway(t, nil, nil)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush()
		_, _ = w.Write([]byte("abcde"))
	}))
	defer server.Close()
	fresh.gatewayURL = server.URL + "/im/gateway/"
	if _, err := fresh.DownloadMedia(context.Background(), &MediaMetadata{Kind: "file", MessageID: "msg", Key: "key", ChatID: "chat"}, 2); err == nil || !strings.Contains(err.Error(), "too large") {
		t.Fatalf("无声明长度的超限内容应报错: %v", err)
	}
}

// 服务端返回非 2xx 与传输中断（非取消）都必须显式报错。
func TestDownloadMediaHTTPStatusAndTransportFailure(t *testing.T) {
	notFound := mediaDownloadClient(t, nil, http.StatusNotFound, func(r *http.Request) {})
	if _, err := notFound.DownloadMedia(context.Background(), &MediaMetadata{Kind: "file", MessageID: "msg", Key: "key", ChatID: "chat"}, 10); err == nil || !strings.Contains(err.Error(), "HTTP 404") {
		t.Fatalf("非 2xx 应报错: %v", err)
	}
	oldValidator := validateMediaURL
	validateMediaURL = func(string) error { return nil }
	t.Cleanup(func() { validateMediaURL = oldValidator })
	client := actionGateway(t, nil, nil)
	client.http = roundTripFunc(func(*http.Request) (*http.Response, error) { return nil, errors.New("连接被重置") })
	_, err := client.DownloadMedia(context.Background(), &MediaMetadata{Kind: "file", MessageID: "msg", Key: "key", ChatID: "chat"}, 10)
	if err == nil || !strings.Contains(err.Error(), "media download request failed") {
		t.Fatalf("传输中断应报错: %v", err)
	}
}

// 下载地址必须落在官方文件主机、/download/messages/ 路径并携带查询。
func TestValidateMediaDownloadURLPathRules(t *testing.T) {
	if err := validateMediaDownloadURL("https://internal-api-lark-file.feishu.cn/other/msg/keys/k?chat_id=c"); err == nil {
		t.Fatal("非下载路径应被拒绝")
	}
	if err := validateMediaDownloadURL("https://internal-api-lark-file.feishu.cn/download/messages/msg/keys/k"); err == nil {
		t.Fatal("缺查询应被拒绝")
	}
	if err := validateMediaDownloadURL("https://internal-api-lark-file.feishu.cn/download/messages/msg/keys/k?chat_id=c"); err != nil {
		t.Fatalf("合法下载地址不应报错: %v", err)
	}
}

// ImageV2 解密的密钥/Nonce 形状校验：缺失、长度不足、密文过短都报错。
func TestDecryptImageV2ShapeChecks(t *testing.T) {
	key := []byte("0123456789abcdef0123456789abcdef")
	nonce := []byte("0123456789ab")
	if _, err := decryptImageV2([]byte("data"), nil); err == nil {
		t.Fatal("缺解密参数应报错")
	}
	if _, err := decryptImageV2([]byte("data"), &pbentities.Cipher{Secret: key[:16], Nonce: nonce}); err == nil {
		t.Fatal("短密钥应报错")
	}
	if _, err := decryptImageV2([]byte("data"), &pbentities.Cipher{Secret: key, Nonce: nonce[:8]}); err == nil {
		t.Fatal("短 Nonce 应报错")
	}
	if _, err := decryptImageV2([]byte{1, 2, 3}, &pbentities.Cipher{Secret: key, Nonce: nonce}); err == nil {
		t.Fatal("密文短于 GCM 开销应报错")
	}
}

// safeMediaFileName 的截断与键名后缀规则：超长名按字节截到 180 并保留短
// 扩展名（多字节字符可能被截半个 rune，与 internal/media 的 rune 感知截断
// 不同，这里只钉字节长度与扩展名契约）；超长扩展名丢弃；无扩展名的非图片
// 名追加短 key，图片不追加。
func TestSafeMediaFileNameTruncationAndKeySuffix(t *testing.T) {
	longName := strings.Repeat("名", 120) + ".txt" // 240 字节 + .txt
	got := safeMediaFileName(longName, "file", "ignored")
	if len(got) != 180 || !strings.HasSuffix(got, ".txt") || !strings.HasPrefix(got, "名") {
		t.Fatalf("超长名应按字节截到 180 并保留扩展名: %d 字节 %q", len(got), got)
	}
	longExt := strings.Repeat("x", 170) + "." + strings.Repeat("e", 25)
	got = safeMediaFileName(longExt, "file", "k")
	if strings.Contains(got, strings.Repeat("e", 25)) || len(got) != 180 {
		t.Fatalf("超长扩展名应丢弃并截到 180: %d 字节", len(got))
	}
	if got := safeMediaFileName("noext", "file", "shortkey"); got != "noext_shortkey" {
		t.Fatalf("无扩展名文件应追加 key: %q", got)
	}
	if got := safeMediaFileName("noext", "image", "shortkey"); got != "noext" {
		t.Fatalf("图片名不追加 key: %q", got)
	}
	if got := safeMediaFileName("noext", "file", "a/very/long/key-beyond-32-characters----x"); got != "noext" {
		t.Fatalf("长或含分隔符的 key 不追加: %q", got)
	}
}

// 发送图片/文件在网关失败时必须透传错误；文件名与 MIME 缺失拒绝发送。
func TestSendImageAndFilePropagateGatewayError(t *testing.T) {
	if _, err := errorGateway(t).SendImage(context.Background(), "chat", "img_ok"); err == nil {
		t.Fatal("网关失败应透传")
	}
	good := actionGateway(t, nil, nil)
	if _, err := good.SendFile(context.Background(), "chat", &UploadFileResult{Key: "k", Name: "  ", Size: 1, Mime: "  "}); err == nil {
		t.Fatal("缺文件名/MIME 应拒绝")
	}
	if _, err := errorGateway(t).SendFile(context.Background(), "chat", &UploadFileResult{Key: "k", Name: "a.txt", Size: 1, Mime: "text/plain"}); err == nil {
		t.Fatal("网关失败应透传")
	}
}
