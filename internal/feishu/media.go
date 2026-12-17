package feishu

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"strings"

	pbentities "github.com/qiangyt/FeiCraft/internal/pb/entities/entities"
	pbmessages "github.com/qiangyt/FeiCraft/internal/pb/messages"
	goproto "google.golang.org/protobuf/proto"
)

var (
	// ErrUnsupportedMedia 表示消息不是可下载媒体，或加密方式尚未支持。
	ErrUnsupportedMedia       = errors.New("feishu: unsupported media")
	defaultMediaBytes   int64 = 100 * 1024 * 1024
	validateMediaURL          = validateMediaDownloadURL
)

// MediaMetadata 是图片、文件、语音、视频和卡片的下载元数据。
type MediaMetadata struct {
	MessageID  string
	ChatID     string
	Kind       string
	Key        string
	FileName   string
	MIME       string
	Size       int64
	Duration   int32
	Text       string
	Title      string
	JSONCard   string
	Encrypted  bool
	Encryption *pbentities.Crypto
}

// MediaDownload 是已经读取并完成解密的媒体内容。
type MediaDownload struct {
	Data     []byte
	FileName string
	MIME     string
}

// DecodeMediaMetadata 根据 Message.type 解包官方 entities 内容消息。
func DecodeMediaMetadata(message *pbentities.Message) (*MediaMetadata, error) {
	if message == nil || message.GetType() == pbentities.Message_TEXT {
		return nil, ErrUnsupportedMedia
	}
	metadata := &MediaMetadata{MessageID: message.GetId(), ChatID: message.GetChatId()}
	var content goproto.Message
	switch message.GetType() {
	case pbentities.Message_IMAGE:
		metadata.Kind = "image"
		content = &pbentities.ImageContent{}
	case pbentities.Message_FILE:
		metadata.Kind = "file"
		content = &pbentities.FileContent{}
	case pbentities.Message_AUDIO:
		metadata.Kind = "audio"
		content = &pbentities.AudioContent{}
	case pbentities.Message_MEDIA:
		metadata.Kind = "media"
		content = &pbentities.MediaContent{}
	case pbentities.Message_CARD:
		metadata.Kind = "card"
		content = &pbentities.CardContent{}
	default:
		return nil, fmt.Errorf("%w: message type %d", ErrUnsupportedMedia, message.GetType())
	}
	if err := goproto.Unmarshal(message.GetContent(), content); err != nil {
		return nil, errors.New("decode Feishu media content failed")
	}
	switch value := content.(type) {
	case *pbentities.ImageContent:
		metadata.MIME = "image/*"
		if image := value.GetImageV2(); image != nil {
			metadata.Key = image.GetImageKey()
			metadata.Encryption = image.GetCrypto()
			metadata.Encrypted = metadata.Encryption != nil
		} else if image := value.GetImage(); image != nil {
			metadata.Key = image.GetImageKey()
			if metadata.Key == "" {
				metadata.Key = image.GetKey()
			}
		}
	case *pbentities.FileContent:
		metadata.Key, metadata.FileName, metadata.MIME, metadata.Size = value.GetKey(), value.GetName(), value.GetMime(), value.GetSize()
	case *pbentities.AudioContent:
		metadata.Key, metadata.Duration, metadata.Size = value.GetKey(), value.GetDuration(), value.GetSize()
		metadata.FileName = metadata.Key + ".audio"
	case *pbentities.MediaContent:
		metadata.Key, metadata.FileName, metadata.MIME, metadata.Size, metadata.Duration = value.GetKey(), value.GetName(), value.GetMime(), value.GetSize(), value.GetDuration()
	case *pbentities.CardContent:
		metadata.Text, metadata.Title, metadata.JSONCard = value.GetCardDesc(), cardTitle(value.GetCardHeader()), value.GetJsonCard()
	}
	if metadata.Kind != "card" && (metadata.MessageID == "" || metadata.ChatID == "" || metadata.Key == "" || len(metadata.Key) > 200) {
		return nil, errors.New("Feishu media metadata is missing message, chat or key")
	}
	return metadata, nil
}

func cardTitle(header *pbentities.CardContent_CardHeader) string {
	if header == nil {
		return ""
	}
	if header.GetMainTitle() != "" {
		return header.GetMainTitle()
	}
	return header.GetTitle()
}

// DownloadMedia 从文件主机下载媒体，按 cookie 域/路径/有效期作用域发送凭据。
// 最多读取 maxBytes 字节；ImageV2 的 AES_256_GCM 使用 Secret/Nonce 解密。
func (c *Client) DownloadMedia(ctx context.Context, metadata *MediaMetadata, maxBytes int64) (*MediaDownload, error) {
	if ctx == nil {
		return nil, errors.New("feishu: nil context")
	}
	if metadata == nil || metadata.Kind == "card" || !validMediaPathSegment(metadata.Key) || !validMediaPathSegment(metadata.MessageID) || metadata.ChatID == "" {
		return nil, ErrUnsupportedMedia
	}
	if metadata.Encrypted && metadata.Encryption.GetType() != pbentities.Crypto_AES_256_GCM {
		return nil, fmt.Errorf("%w: encrypted media type %d", ErrUnsupportedMedia, metadata.Encryption.GetType())
	}
	if maxBytes <= 0 {
		maxBytes = defaultMediaBytes
	}
	if maxBytes > defaultMediaBytes {
		return nil, errors.New("media download limit exceeds 100 MiB")
	}
	if metadata.Size > maxBytes {
		return nil, errors.New("media download too large")
	}
	rawURL, err := mediaDownloadURL(c.gatewayURL, metadata)
	if err != nil {
		return nil, err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, errors.New("build Feishu media download request failed")
	}
	request.Header.Set("Origin", "https://open-dev.feishu.cn")
	request.Header.Set("Referer", "https://open-dev.feishu.cn/")
	for _, cookie := range c.session.Cookies {
		if cookieApplies(cookie, request, c.now()) {
			request.AddCookie(&http.Cookie{Name: cookie.Name, Value: cookie.Value})
		}
	}
	response, err := c.http.Do(request)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, errors.New("Feishu media download request failed")
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return nil, fmt.Errorf("Feishu media download returned HTTP %d", response.StatusCode)
	}
	if response.ContentLength > maxBytes {
		return nil, errors.New("media download too large")
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, maxBytes+1))
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, errors.New("read Feishu media download failed")
	}
	if int64(len(data)) > maxBytes {
		return nil, errors.New("media download too large")
	}
	if metadata.Encrypted {
		data, err = decryptImageV2(data, metadata.Encryption.GetCipher())
		if err != nil {
			return nil, err
		}
	}
	return &MediaDownload{Data: data, FileName: safeMediaFileName(metadata.FileName, metadata.Kind, metadata.Key), MIME: metadata.MIME}, nil
}

func validMediaPathSegment(value string) bool {
	return value != "" && value != "." && value != ".." && !strings.ContainsAny(value, `/\\`) && !strings.ContainsAny(value, "\r\n\x00")
}

func mediaDownloadURL(gateway string, metadata *MediaMetadata) (string, error) {
	base, err := url.Parse(gateway)
	if err != nil || base.Host == "" || base.User != nil {
		return "", errors.New("invalid media download base URL")
	}
	base.Host = strings.Replace(base.Host, "internal-api-lark-api.", "internal-api-lark-file.", 1)
	base.Path = "/download/messages/" + url.PathEscape(metadata.MessageID) + "/keys/" + url.PathEscape(metadata.Key)
	base.RawPath, base.RawQuery, base.Fragment = "", url.Values{"chat_id": {metadata.ChatID}}.Encode(), ""
	rawURL := base.String()
	return rawURL, validateMediaURL(rawURL)
}

func validateMediaDownloadURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil || u.Scheme != "https" {
		return errors.New("Feishu media download must use HTTPS")
	}
	host := strings.ToLower(u.Hostname())
	if host != "internal-api-lark-file.feishu.cn" && host != "internal-api-lark-file.larksuite.com" {
		return errors.New("invalid Feishu media download host")
	}
	if !strings.HasPrefix(u.Path, "/download/messages/") || !strings.Contains(u.Path, "/keys/") || u.RawQuery == "" {
		return errors.New("invalid Feishu media download path")
	}
	return nil
}

func decryptImageV2(data []byte, cipherInfo *pbentities.Cipher) ([]byte, error) {
	if cipherInfo == nil || len(cipherInfo.GetSecret()) != 32 || len(cipherInfo.GetNonce()) != 12 {
		return nil, errors.New("invalid ImageV2 AES-GCM key or nonce")
	}
	block, err := aes.NewCipher(cipherInfo.GetSecret())
	if err != nil {
		return nil, errors.New("decrypt ImageV2 media failed")
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil || len(data) < gcm.Overhead() {
		return nil, errors.New("decrypt ImageV2 media failed")
	}
	plain, err := gcm.Open(nil, cipherInfo.GetNonce(), data, cipherInfo.GetAdditionalData())
	if err != nil {
		return nil, errors.New("decrypt ImageV2 media failed")
	}
	return plain, nil
}

func safeMediaFileName(name, kind, key string) string {
	name = strings.ReplaceAll(name, "\\", "/")
	name = path.Base(name)
	name = strings.TrimSpace(name)
	for _, r := range name {
		if r < 0x20 || strings.ContainsRune(`<>:"/\\|?*`, r) {
			name = strings.ReplaceAll(name, string(r), "_")
		}
	}
	name = strings.Trim(name, " .")
	if len(name) > 180 {
		extension := path.Ext(name)
		if len(extension) > 20 {
			extension = ""
		}
		name = name[:180-len(extension)] + extension
	}
	if name == "" || name == "." || name == ".." {
		name = "media"
	}
	if path.Ext(name) == "" && kind != "image" && key != "" {
		if len(key) <= 32 && !strings.ContainsAny(key, `/\\`) {
			name += "_" + key
		}
	}
	return name
}

// SendImage 使用上传 key 发送 IMAGE 消息；imageKey 与 cryptoToken 必须一致。
func (c *Client) SendImage(ctx context.Context, chatID, imageKey string) (string, error) {
	chatID, imageKey = strings.TrimSpace(chatID), strings.TrimSpace(imageKey)
	if chatID == "" || !validUploadKey(imageKey) {
		return "", errors.New("valid chat ID and image key are required")
	}
	requestCID, err := randomID(32)
	if err != nil {
		return "", err
	}
	response, err := c.gatewayProto(ctx, 5, &pbmessages.PutMessageRequest{
		Type: pbentities.Message_IMAGE.Enum(),
		Content: &pbmessages.PutMessageRequest_Content{
			ImageKey: goproto.String(imageKey), CryptoToken: goproto.String(imageKey),
		},
		ChatId: goproto.String(chatID), Cid: goproto.String(requestCID), IsNotified: goproto.Bool(true), Version: goproto.Int32(1),
	}, &pbmessages.PutMessageResponse{})
	if err != nil {
		return "", err
	}
	return confirmedMessageID(response.(*pbmessages.PutMessageResponse).GetMessage())
}

// SendFile 使用分块上传结果发送 FILE 消息及文件名、大小和 MIME。
func (c *Client) SendFile(ctx context.Context, chatID string, file *UploadFileResult) (string, error) {
	if strings.TrimSpace(chatID) == "" || file == nil || !validUploadKey(file.Key) || file.Size <= 0 || file.Size > maxActionUploadBytes {
		return "", errors.New("valid chat ID and upload result are required")
	}
	name := cleanUploadFileName(file.Name)
	mimeType := strings.TrimSpace(file.Mime)
	if name == "" || mimeType == "" {
		return "", errors.New("uploaded file name and MIME are required")
	}
	requestCID, err := randomID(32)
	if err != nil {
		return "", err
	}
	response, err := c.gatewayProto(ctx, 5, &pbmessages.PutMessageRequest{
		Type: pbentities.Message_FILE.Enum(),
		Content: &pbmessages.PutMessageRequest_Content{
			FileKey: goproto.String(file.Key), FileName: goproto.String(name), FileSize: goproto.Int64(file.Size), FileMime: goproto.String(mimeType),
		},
		ChatId: goproto.String(strings.TrimSpace(chatID)), Cid: goproto.String(requestCID), IsNotified: goproto.Bool(true), Version: goproto.Int32(1),
	}, &pbmessages.PutMessageResponse{})
	if err != nil {
		return "", err
	}
	return confirmedMessageID(response.(*pbmessages.PutMessageResponse).GetMessage())
}
