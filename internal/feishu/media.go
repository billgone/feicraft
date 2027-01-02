package feishu

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"strings"

	pbentities "github.com/billgone/feicraft/internal/pb/entities/entities"
	pbmessages "github.com/billgone/feicraft/internal/pb/messages"
	goproto "google.golang.org/protobuf/proto"
)

var (
	// ErrUnsupportedMedia 表示消息不是可下载媒体，或加密方式尚未支持。
	ErrUnsupportedMedia       = errors.New("feishu: unsupported media")
	defaultMediaBytes   int64 = 100 * 1024 * 1024
	validateMediaURL          = validateMediaDownloadURL
	// validatePreviewImageURL 校验链接预览缩略图地址（测试可替换）。
	validatePreviewImageURL = validatePreviewImageDownloadURL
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
	// 链接预览缩略图（Kind=="preview_image"）：服务端下发的加密缩略图
	// 地址与解密参数（DOC_IMAGE 组件；AES-CBC/GCM，见 decryptPreviewImage）。
	// 这些值只用于下载解密，不进入日志。
	SourceURL    string
	DecryptKey   string
	CipherType   int32
	DecryptNonce string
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
	if metadata.Kind == "preview_image" {
		return c.downloadPreviewImage(ctx, metadata, maxBytes)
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
	request.Header.Set("Origin", c.webOrigin)
	request.Header.Set("Referer", c.webOrigin+"/")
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

// SendImageOptions 控制图片消息的引用/话题回复字段。
type SendImageOptions struct {
	RootID             string
	ParentID           string
	Quote              bool
	IsThreadGroupTopic bool
	ReplyInThread      *bool
}

// SendImage 使用上传 key 发送 IMAGE 消息；imageKey 与 cryptoToken 必须一致。
func (c *Client) SendImage(ctx context.Context, chatID, imageKey string) (string, error) {
	return c.SendImageWithOptions(ctx, chatID, imageKey, SendImageOptions{})
}

// SendImageWithOptions 发送 IMAGE 消息，并按需附加引用/话题回复字段。
func (c *Client) SendImageWithOptions(ctx context.Context, chatID, imageKey string, opts SendImageOptions) (string, error) {
	chatID, imageKey = strings.TrimSpace(chatID), strings.TrimSpace(imageKey)
	if chatID == "" || !validUploadKey(imageKey) {
		return "", errors.New("valid chat ID and image key are required")
	}
	rootID, parentID := strings.TrimSpace(opts.RootID), strings.TrimSpace(opts.ParentID)
	if rootID == "" && parentID != "" {
		return "", errors.New("root ID is required with a parent ID")
	}
	if opts.Quote && rootID == "" {
		return "", errors.New("quote reply requires a root message ID")
	}
	if rootID != "" && parentID == "" {
		parentID = rootID
	}
	requestCID, err := randomID(32)
	if err != nil {
		return "", err
	}
	request := &pbmessages.PutMessageRequest{
		Type: pbentities.Message_IMAGE.Enum(),
		Content: &pbmessages.PutMessageRequest_Content{
			ImageKey: goproto.String(imageKey), CryptoToken: goproto.String(imageKey),
		},
		ChatId:             goproto.String(chatID),
		Cid:                goproto.String(requestCID),
		IsNotified:         goproto.Bool(true),
		Version:            goproto.Int32(1),
		IsThreadGroupTopic: goproto.Bool(opts.IsThreadGroupTopic),
	}
	if rootID != "" {
		request.RootId = goproto.String(rootID)
		request.ParentId = goproto.String(parentID)
		inThread := !opts.Quote && !opts.IsThreadGroupTopic
		if opts.ReplyInThread != nil {
			inThread = *opts.ReplyInThread
		}
		request.IsReplyInThread = goproto.Bool(inThread)
	}
	response, err := c.gatewayProto(ctx, 5, request, &pbmessages.PutMessageResponse{})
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

// downloadPreviewImage 下载并解密链接预览缩略图（DOC_IMAGE 组件）：官方
// JS module 858956 同流程——GET secret_url（带会话 Cookie、locale、
// use-new-default-thumbnail=true、request-id 头），按 cipher_type 解密后
// 返回图片字节。仅允许 HTTPS 飞书主机（validatePreviewImageURL）。
func (c *Client) downloadPreviewImage(ctx context.Context, metadata *MediaMetadata, maxBytes int64) (*MediaDownload, error) {
	if maxBytes <= 0 {
		maxBytes = defaultMediaBytes
	}
	if maxBytes > defaultMediaBytes {
		return nil, errors.New("media download limit exceeds 100 MiB")
	}
	if strings.TrimSpace(metadata.SourceURL) == "" {
		return nil, errors.New("Feishu preview image URL is required")
	}
	if err := validatePreviewImageURL(metadata.SourceURL); err != nil {
		return nil, err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, metadata.SourceURL, nil)
	if err != nil {
		return nil, errors.New("build Feishu preview image request failed")
	}
	request.Header.Set("Origin", c.webOrigin)
	request.Header.Set("Referer", c.webOrigin+"/")
	request.Header.Set("Accept", "*/*")
	request.Header.Set("locale", previewRequestLocale)
	request.Header.Set("use-new-default-thumbnail", "true")
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	requestID, err := randomID(24)
	if err != nil {
		requestID = "preview-thumbnail"
	}
	request.Header.Set("request-id", requestID)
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
		return nil, errors.New("Feishu preview image request failed")
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return nil, fmt.Errorf("Feishu preview image returned HTTP %d", response.StatusCode)
	}
	if response.ContentLength > maxBytes {
		return nil, errors.New("media download too large")
	}
	raw, err := io.ReadAll(io.LimitReader(response.Body, maxBytes+1))
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, errors.New("read Feishu preview image failed")
	}
	if int64(len(raw)) > maxBytes {
		return nil, errors.New("media download too large")
	}
	if contentType := strings.ToLower(strings.TrimSpace(response.Header.Get("Content-Type"))); strings.HasPrefix(contentType, "application/json") {
		return nil, errors.New("Feishu preview image response was JSON")
	}
	data, err := decryptPreviewImage(raw, metadata.CipherType, metadata.DecryptKey, metadata.DecryptNonce)
	if err != nil {
		return nil, err
	}
	mimeType, extension := previewImageMIME(data)
	return &MediaDownload{Data: data, FileName: metadata.Key + extension, MIME: mimeType}, nil
}

func decodePreviewBase64(value string) ([]byte, error) {
	value = strings.TrimSpace(value)
	if decoded, err := base64.StdEncoding.DecodeString(value); err == nil {
		return decoded, nil
	}
	return base64.RawStdEncoding.DecodeString(value)
}

// decryptPreviewImage 按官方 cipher_type 解密预览缩略图：0 明文；1 AES-GCM；
// 2 AES-CBC（PKCS#7）；3 SM4-GCM 暂不支持须显式报错。有 nonce 时 key/iv
// 为 Base64；无 nonce 时 key=SHA-256(decrypt_key 字符串)、iv=密文前 16 字节、
// 密文体为余下字节（与官方 JS module 858956 的 A() 一致）。
func decryptPreviewImage(raw []byte, cipherType int32, decryptKey, nonce string) ([]byte, error) {
	if cipherType == 0 {
		return raw, nil
	}
	var key, iv, data []byte
	if strings.TrimSpace(nonce) != "" {
		var err error
		key, err = decodePreviewBase64(decryptKey)
		if err != nil {
			return nil, errors.New("Feishu preview image key is invalid")
		}
		iv, err = decodePreviewBase64(nonce)
		if err != nil {
			return nil, errors.New("Feishu preview image nonce is invalid")
		}
		data = raw
	} else {
		if len(raw) <= aes.BlockSize {
			return nil, errors.New("Feishu preview image ciphertext is too short")
		}
		sum := sha256.Sum256([]byte(decryptKey))
		key = sum[:]
		iv = raw[:aes.BlockSize]
		data = raw[aes.BlockSize:]
	}
	switch cipherType {
	case 2:
		block, err := aes.NewCipher(key)
		if err != nil {
			return nil, errors.New("Feishu preview image key size is invalid")
		}
		if len(iv) != aes.BlockSize || len(data) == 0 || len(data)%aes.BlockSize != 0 {
			return nil, errors.New("Feishu preview image ciphertext is malformed")
		}
		plain := make([]byte, len(data))
		cipher.NewCBCDecrypter(block, iv).CryptBlocks(plain, data)
		pad := int(plain[len(plain)-1])
		if pad <= 0 || pad > aes.BlockSize || pad > len(plain) {
			return nil, errors.New("Feishu preview image padding is invalid")
		}
		for _, b := range plain[len(plain)-pad:] {
			if int(b) != pad {
				return nil, errors.New("Feishu preview image padding is invalid")
			}
		}
		return plain[:len(plain)-pad], nil
	case 1:
		block, err := aes.NewCipher(key)
		if err != nil {
			return nil, errors.New("Feishu preview image key size is invalid")
		}
		gcm, err := cipher.NewGCMWithNonceSize(block, len(iv))
		if err != nil {
			return nil, errors.New("Feishu preview image nonce size is invalid")
		}
		plain, err := gcm.Open(nil, iv, data, nil)
		if err != nil {
			return nil, errors.New("decrypt Feishu preview image failed")
		}
		return plain, nil
	default:
		return nil, fmt.Errorf("unsupported Feishu preview image cipher type %d", cipherType)
	}
}

func previewImageMIME(data []byte) (string, string) {
	switch {
	case len(data) >= 8 && data[0] == 0x89 && data[1] == 'P' && data[2] == 'N' && data[3] == 'G':
		return "image/png", ".png"
	case len(data) >= 3 && data[0] == 0xff && data[1] == 0xd8 && data[2] == 0xff:
		return "image/jpeg", ".jpg"
	case len(data) >= 6 && (string(data[:6]) == "GIF87a" || string(data[:6]) == "GIF89a"):
		return "image/gif", ".gif"
	case len(data) >= 12 && string(data[:4]) == "RIFF" && string(data[8:12]) == "WEBP":
		return "image/webp", ".webp"
	default:
		return "image/jpeg", ".jpg"
	}
}

// validatePreviewImageDownloadURL 只允许 HTTPS 飞书/Lark 域名的缩略图地址，
// 防止预览实体把客户端当作任意 URL 下载器（SSRF/凭据泄露防护）。
func validatePreviewImageDownloadURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil || u.Scheme != "https" {
		return errors.New("Feishu preview image must use HTTPS")
	}
	host := strings.ToLower(u.Hostname())
	allowed := host == "feishu.cn" || strings.HasSuffix(host, ".feishu.cn") ||
		host == "larksuite.com" || strings.HasSuffix(host, ".larksuite.com")
	if !allowed {
		return errors.New("invalid Feishu preview image host")
	}
	return nil
}
