package feishu

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/url"
	"path"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/billgone/feicraft/internal/model"
	pbchats "github.com/billgone/feicraft/internal/pb/chats"
	pbentities "github.com/billgone/feicraft/internal/pb/entities/entities"
	pbmessages "github.com/billgone/feicraft/internal/pb/messages"
	pbpan "github.com/billgone/feicraft/internal/pb/pan/pan"
	"github.com/billgone/feicraft/internal/proto"
	goproto "google.golang.org/protobuf/proto"
)

const (
	gatewayDeleteMessage      int32 = 9
	gatewayPutChat            int32 = 13
	gatewayPutReadMessages    int32 = 40
	gatewayPullPositions      int32 = 43
	gatewayPutTransmitMessage int32 = 51
	gatewayPutMergeForward    int32 = 1201
	maxActionUploadBytes            = 100 * 1024 * 1024
	uploadPartSize                  = 4 * 1024 * 1024
	defaultUploadFileType           = pbpan.CompleteFileUploadRequest_FILE
)

// SendTextOptions 控制引用/话题回复、@ 提及、默认表情与 markdown POST 发送。
// Quote 为引用回复：rootId/parentId 指向原消息且不设置 isReplyInThread。
// ReplyInThread 可显式覆盖普通群与话题群的默认回复行为。
// EmojiKeys 是默认表情占位名（不带方括号）到官方 EMOTION key 的映射；
// 仅命中映射的 [占位] 拆成 EMOTION 元素，其余文本原样保留。
type SendTextOptions struct {
	RootID             string
	ParentID           string
	Quote              bool
	AtUserIDs          []int64
	Markdown           bool
	IsThreadGroupTopic bool
	ReplyInThread      *bool
	EmojiKeys          map[string]string
	Draft              *model.ComposerDraft
}

// HistoryPage 保存按 position 升序排列的生成消息实体与分页元数据。
type HistoryPage struct {
	Messages     []*pbentities.Message
	HasMore      bool
	NextPosition int32
}

// UploadFileRequest 是文件分块上传的输入；Data 由调用方提供，不读取本地路径。
type UploadFileRequest struct {
	FileName string
	Data     []byte
	Mime     string
}

// UploadFileResult 保留发送文件消息所需的 key 与文件元数据。
type UploadFileResult struct {
	Key         string
	Name        string
	Size        int64
	Mime        string
	CryptoToken string
}

// SendTextWithOptions 发送一条 TEXT 或 markdown POST 富文本消息。
// 普通 SendText 保持原有行为；本方法只扩展请求字段，不改变旧发送路径。
func (c *Client) SendTextWithOptions(ctx context.Context, chatID, text string, opts SendTextOptions) (string, error) {
	chatID = strings.TrimSpace(chatID)
	if chatID == "" || text == "" {
		return "", errors.New("chat ID and text are required")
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
	messageType := pbentities.Message_TEXT
	var rich *pbentities.RichText
	if opts.Draft != nil {
		rich, err = composerDraftRichText(opts.Draft, opts.AtUserIDs, opts.EmojiKeys)
		messageType = composerRichTextMessageType(rich)
	} else if opts.Markdown {
		messageType = pbentities.Message_POST
		rich, err = markdownRichText(text, opts.AtUserIDs, opts.EmojiKeys)
	} else {
		elementID, idErr := randomID(10)
		if idErr != nil {
			return "", idErr
		}
		rich, err = plainRichText(text, elementID, opts.AtUserIDs, opts.EmojiKeys)
	}
	if err != nil {
		return "", err
	}
	request := &pbmessages.PutMessageRequest{
		Type: messageType.Enum(),
		Content: &pbmessages.PutMessageRequest_Content{
			RichText: rich,
		},
		ChatId:             goproto.String(chatID),
		Cid:                goproto.String(requestCID),
		IsNotified:         goproto.Bool(true),
		Version:            goproto.Int32(1),
		AtUserIdList:       append([]int64(nil), opts.AtUserIDs...),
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
	response, err := c.gatewayProto(ctx, proto.CommandPutMessage, request, &pbmessages.PutMessageResponse{})
	if err != nil {
		return "", err
	}
	return confirmedMessageID(response.(*pbmessages.PutMessageResponse).GetMessage())
}

// RecallMessage 按 cmd 9 撤回消息，并校验响应信封与必填响应字段。
func (c *Client) RecallMessage(ctx context.Context, messageID string) error {
	messageID = strings.TrimSpace(messageID)
	if messageID == "" {
		return errors.New("message ID is required")
	}
	_, err := c.gatewayProto(ctx, gatewayDeleteMessage,
		&pbmessages.DeleteMessageRequest{Id: goproto.String(messageID)}, &pbmessages.DeleteMessageResponse{})
	return err
}

// ForwardMessage 按消息 ID 转发到多个会话。merge=false 使用 cmd 51 逐条
// 转发，merge=true 使用 cmd 1201 合并转发；返回每个目标会话的新消息 ID。
func (c *Client) ForwardMessage(ctx context.Context, messageID string, chatIDs []string, merge bool, locale string) (map[string]string, error) {
	return c.ForwardMessages(ctx, []string{messageID}, chatIDs, merge, locale)
}

// ForwardMessages 转发一条或多条消息。详情页将根消息与回复按 position 顺序
// 传入并一次 cmd 1201 合并转发；单消息工具条仍可走 cmd 51 逐条转发。
func (c *Client) ForwardMessages(ctx context.Context, messageIDs []string, chatIDs []string, merge bool, locale string) (map[string]string, error) {
	ids := normalizeActionIDs(messageIDs)
	targets := normalizeActionIDs(chatIDs)
	if len(ids) == 0 || len(targets) == 0 {
		return nil, errors.New("message IDs and target chat IDs are required")
	}
	if !merge && len(ids) != 1 {
		return nil, errors.New("non-merge forwarding requires exactly one message ID")
	}
	cids := make(map[string]string, len(targets))
	for _, chatID := range targets {
		cid, err := randomID(10)
		if err != nil {
			return nil, err
		}
		cids[chatID] = cid
	}
	if merge {
		response := &pbmessages.PutMergeForwardMessageResponse{}
		if _, err := c.gatewayProto(ctx, gatewayPutMergeForward, &pbmessages.PutMergeForwardMessageRequest{
			MessageIds: ids, ToChatIds: targets, Cids: cids,
			Type: pbmessages.PutMergeForwardMessageRequest_MESSAGE.Enum(), Locale: goproto.String(strings.TrimSpace(locale)),
		}, response); err != nil {
			return nil, err
		}
		return forwardMessageIDs(targets, response.GetMessages(), response.GetThreadMessages())
	}
	response := &pbmessages.PutTransmitMessageResponse{}
	if _, err := c.gatewayProto(ctx, gatewayPutTransmitMessage, &pbmessages.PutTransmitMessageRequest{
		MessageId: goproto.String(ids[0]), ChatIds: targets, Cids: cids,
	}, response); err != nil {
		return nil, err
	}
	return forwardMessageIDs(targets, response.GetMessages(), response.GetThreadMessages())
}

// MarkRead 按 cmd 40 上报会话已读位置。maxPosition 使用会话内从 1 开始的
// position；messageIds 是同一批已读消息的可选补充标识。
func (c *Client) MarkRead(ctx context.Context, chatID string, maxPosition int32, messageIDs []string) (*pbmessages.PutReadMessagesResponse, error) {
	chatID = strings.TrimSpace(chatID)
	if chatID == "" {
		return nil, errors.New("chat ID is required")
	}
	if maxPosition < 0 {
		return nil, errors.New("read position must not be negative")
	}
	ids := normalizeActionIDs(messageIDs)
	response := &pbmessages.PutReadMessagesResponse{}
	if _, err := c.gatewayProto(ctx, gatewayPutReadMessages, &pbmessages.PutReadMessagesRequest{
		ChatId: goproto.String(chatID), MessageIds: ids, MaxPosition: goproto.Int32(maxPosition),
	}, response); err != nil {
		return nil, err
	}
	return response, nil
}

// MarkReadPosition 是控制器使用的轻量已读能力，错误由调用方决定是否展示。
func (c *Client) MarkReadPosition(ctx context.Context, chatID string, maxPosition int32, messageIDs []string) error {
	_, err := c.MarkRead(ctx, chatID, maxPosition, messageIDs)
	return err
}

// PullHistoryMessages 把生成实体历史转换为控制器消息记录，单条解码失败
// 不阻断其余消息；转换规则与接收推送保持一致。
func (c *Client) PullHistoryMessages(ctx context.Context, chatID string, positions []int32) ([]model.Message, error) {
	page, err := c.PullHistory(ctx, chatID, positions, true)
	if err != nil {
		return nil, err
	}
	messages := make([]model.Message, 0, len(page.Messages))
	for _, entity := range page.Messages {
		message, ok, err := proto.MessageFromMessage(entity.GetId(), entity, false)
		if err != nil || !ok {
			continue
		}
		messages = append(messages, message)
	}
	return messages, nil
}

// PullHistory 按 position 集合经 cmd 43 补拉历史。position 去重后升序，
// 每批最多 50 个；返回值按 position 升序，并保留最后一页的分页元数据。
func (c *Client) PullHistory(ctx context.Context, chatID string, positions []int32, needNextPosition bool) (*HistoryPage, error) {
	chatID = strings.TrimSpace(chatID)
	if chatID == "" {
		return nil, errors.New("chat ID is required")
	}
	unique := make(map[int32]struct{}, len(positions))
	for _, position := range positions {
		if position <= 0 {
			return nil, errors.New("history positions must be positive")
		}
		unique[position] = struct{}{}
	}
	if len(unique) == 0 {
		return &HistoryPage{}, nil
	}
	ordered := make([]int32, 0, len(unique))
	for position := range unique {
		ordered = append(ordered, position)
	}
	sort.Slice(ordered, func(i, j int) bool { return ordered[i] < ordered[j] })
	page := &HistoryPage{}
	for start := 0; start < len(ordered); start += 50 {
		end := start + 50
		if end > len(ordered) {
			end = len(ordered)
		}
		response := &pbmessages.PullMessagesByPositionsResponse{}
		if _, err := c.gatewayProto(ctx, gatewayPullPositions, &pbmessages.PullMessagesByPositionsRequest{
			ChatId: goproto.String(chatID), Positions: ordered[start:end], NeedNextPosition: goproto.Bool(needNextPosition),
		}, response); err != nil {
			return nil, err
		}
		for position, message := range response.GetMessages() {
			if message == nil {
				continue
			}
			clone := goproto.Clone(message).(*pbentities.Message)
			clone.Position = goproto.Int32(position)
			page.Messages = append(page.Messages, clone)
		}
		page.HasMore = response.GetHasMore()
		page.NextPosition = response.GetNextPosition()
	}
	sort.SliceStable(page.Messages, func(i, j int) bool {
		left, right := page.Messages[i].GetPosition(), page.Messages[j].GetPosition()
		if left != right {
			return left < right
		}
		return page.Messages[i].GetId() < page.Messages[j].GetId()
	})
	return page, nil
}

// CreateP2PChat 按 cmd 13 创建单聊，chatterIds 使用 open_id。
func (c *Client) CreateP2PChat(ctx context.Context, userID string) (*pbentities.Chat, error) {
	userID = strings.TrimSpace(userID)
	if userID == "" {
		return nil, errors.New("user ID is required")
	}
	return c.createChat(ctx, pbentities.Chat_P2P, "", []string{userID})
}

// CreateGroupChat 按 cmd 13 创建群聊，userIds 使用 open_id。
func (c *Client) CreateGroupChat(ctx context.Context, name string, userIDs []string) (*pbentities.Chat, error) {
	name = strings.TrimSpace(name)
	ids := normalizeActionIDs(userIDs)
	if name == "" || len(ids) == 0 {
		return nil, errors.New("group name and user IDs are required")
	}
	return c.createChat(ctx, pbentities.Chat_GROUP, name, ids)
}

// CreateP2PChatID 按 cmd 13 创建单聊并仅返回会话 id（open_id 入参）。
// iter-043 转发弹窗搜索命中联系人时先建单聊再转发。
func (c *Client) CreateP2PChatID(ctx context.Context, userID string) (string, error) {
	userID = strings.TrimSpace(userID)
	if userID == "" {
		return "", errors.New("user ID is required")
	}
	chat, err := c.createChat(ctx, pbentities.Chat_P2P, "", []string{userID})
	if err != nil {
		return "", err
	}
	return chat.GetId(), nil
}

// CreateUnnamedGroupChat 按 cmd 13 创建未命名群聊并仅返回会话 id。
// 官方「创建群组并转发」不传 group_name（官方 createNewAndTransmitModal
// 直接建未命名群）；ids 为空仍拒绝。
func (c *Client) CreateUnnamedGroupChat(ctx context.Context, userIDs []string) (string, error) {
	ids := normalizeActionIDs(userIDs)
	if len(ids) == 0 {
		return "", errors.New("user IDs are required")
	}
	chat, err := c.createChat(ctx, pbentities.Chat_GROUP, "", ids)
	if err != nil {
		return "", err
	}
	return chat.GetId(), nil
}

// CreateGroupWithPicks 按官方 PutChatRequest.pick_entities 创建未命名群：
// user_ids 为成员，chat_ids 为纳入的群，department_ids 为部门（PickType
// CHAT=2 / DEPT=3）。三类至少一项，全部走 cmd 13。
func (c *Client) CreateGroupWithPicks(ctx context.Context, userIDs, chatIDs, departmentIDs []string) (string, error) {
	users := normalizeActionIDs(userIDs)
	chats := normalizeActionIDs(chatIDs)
	departments := normalizeActionIDs(departmentIDs)
	if len(users)+len(chats)+len(departments) == 0 {
		return "", errors.New("group members are required")
	}
	cid, err := randomID(10)
	if err != nil {
		return "", err
	}
	request := &pbchats.PutChatRequest{Type: pbentities.Chat_GROUP.Enum(), Cid: goproto.String(cid), UserIds: users}
	if len(chats) > 0 {
		request.PickEntities = append(request.PickEntities, &pbchats.PickEntities{PickType: pbchats.PickType_CHAT.Enum(), PickIds: chats})
	}
	if len(departments) > 0 {
		request.PickEntities = append(request.PickEntities, &pbchats.PickEntities{PickType: pbchats.PickType_DEPT.Enum(), PickIds: departments})
	}
	response := &pbchats.PutChatResponse{}
	if _, err := c.gatewayProto(ctx, gatewayPutChat, request, response); err != nil {
		return "", err
	}
	chat := response.GetChat()
	if chat == nil || strings.TrimSpace(chat.GetId()) == "" {
		return "", errors.New("Feishu did not confirm chat creation")
	}
	return chat.GetId(), nil
}

func (c *Client) createChat(ctx context.Context, chatType pbentities.Chat_Type, name string, userIDs []string) (*pbentities.Chat, error) {
	cid, err := randomID(10)
	if err != nil {
		return nil, err
	}
	request := &pbchats.PutChatRequest{Type: chatType.Enum(), Cid: goproto.String(cid)}
	if chatType == pbentities.Chat_P2P {
		request.ChatterIds = userIDs
	} else {
		request.GroupName = goproto.String(name)
		request.UserIds = userIDs
	}
	response := &pbchats.PutChatResponse{}
	if _, err := c.gatewayProto(ctx, gatewayPutChat, request, response); err != nil {
		return nil, err
	}
	chat := response.GetChat()
	if chat == nil || strings.TrimSpace(chat.GetId()) == "" {
		return nil, errors.New("Feishu did not confirm chat creation")
	}
	return chat, nil
}

// GetChatsByIds 是 cmd 64 的唯一底层入口，返回原始生成 Chat 实体。
// PullChats 复用它并映射为 model.ChatInfo；全空列表不发请求。
func (c *Client) GetChatsByIds(ctx context.Context, chatIDs []string) (map[string]*pbentities.Chat, error) {
	ids := normalizeActionIDs(chatIDs)
	sort.Strings(ids)
	if len(ids) == 0 {
		return nil, nil
	}
	response := &pbchats.PullChatsByIdsResponse{}
	if _, err := c.gatewayProto(ctx, proto.CommandPullChatsByIds,
		&pbchats.PullChatsByIdsRequest{ChatIds: ids}, response); err != nil {
		return nil, err
	}
	return response.GetChats(), nil
}

// UploadImage 经文件主机 /api/image 上传图片，返回发送图片消息所需的 key。
func (c *Client) UploadImage(ctx context.Context, data []byte, fileName string) (string, error) {
	if len(data) == 0 || len(data) > maxActionUploadBytes {
		return "", errors.New("image must contain between 1 byte and 100 MiB")
	}
	fileName = cleanUploadFileName(fileName)
	if fileName == "" {
		return "", errors.New("image file name is required")
	}
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	part, err := writer.CreateFormFile("image", fileName)
	if err != nil {
		return "", errors.New("encode image upload failed")
	}
	if _, err := part.Write(data); err != nil {
		return "", errors.New("encode image upload failed")
	}
	if err := writer.Close(); err != nil {
		return "", errors.New("encode image upload failed")
	}
	responseBody, err := c.uploadPost(ctx, "/api/image", &body, writer.FormDataContentType())
	if err != nil {
		return "", err
	}
	response := &pbpan.PutFileResponse{}
	if err := goproto.Unmarshal(responseBody, response); err != nil || !validUploadKey(response.GetKey()) {
		return "", errors.New("Feishu image upload did not return a valid key")
	}
	return response.GetKey(), nil
}

// UploadFile 经 /upload/create、/upload/part、/upload/complete 分块上传，
// 每块 4 MiB，并校验 partId 与 CRC32；返回发送文件消息所需的 key。
func (c *Client) UploadFile(ctx context.Context, request UploadFileRequest) (*UploadFileResult, error) {
	name := cleanUploadFileName(request.FileName)
	if name == "" || len(request.Data) == 0 || len(request.Data) > maxActionUploadBytes {
		return nil, errors.New("file name is required and file size must be between 1 byte and 100 MiB")
	}
	mimeType := strings.TrimSpace(request.Mime)
	if mimeType == "" {
		mimeType = mime.TypeByExtension(path.Ext(name))
	}
	createBody, err := marshalActionPayload(&pbpan.CreateFileUploadRequest{
		FileType: defaultUploadFileType.Enum(), FileName: goproto.String(name), FileSize: goproto.Int64(int64(len(request.Data))),
	})
	if err != nil {
		return nil, fmt.Errorf("encode Feishu upload create request: %w", err)
	}
	responseBody, err := c.uploadPost(ctx, "/upload/create", bytes.NewReader(createBody), "application/x-protobuf")
	if err != nil {
		return nil, err
	}
	created := &pbpan.CreateFileUploadResponse{}
	if err := goproto.Unmarshal(responseBody, created); err != nil || !validUploadKey(created.GetUploadId()) {
		return nil, errors.New("Feishu file upload did not return a valid upload ID")
	}
	uploadID := created.GetUploadId()
	complete := &pbpan.CompleteFileUploadRequest{
		UploadId: goproto.String(uploadID), FileType: defaultUploadFileType.Enum(),
		FileName: goproto.String(name), Mime: goproto.String(mimeType), PartToCrc32: map[uint32]uint32{},
	}
	for partID, start := 1, 0; start < len(request.Data); partID++ {
		end := start + uploadPartSize
		if end > len(request.Data) {
			end = len(request.Data)
		}
		chunk := request.Data[start:end]
		endpoint := "/upload/part?upload_id=" + url.QueryEscape(uploadID) + "&part_id=" + strconv.Itoa(partID)
		responseBody, err = c.uploadPost(ctx, endpoint, bytes.NewReader(chunk), "application/octet-stream")
		if err != nil {
			return nil, err
		}
		part := &pbpan.UploadFilePartResponse{}
		checksum := crc32.ChecksumIEEE(chunk)
		if err := goproto.Unmarshal(responseBody, part); err != nil || part.GetPartId() != uint32(partID) || part.GetCrc32() != checksum {
			return nil, fmt.Errorf("Feishu file upload part %d checksum validation failed", partID)
		}
		complete.PartToCrc32[uint32(partID)] = checksum
		start = end
	}
	completeBody, err := marshalActionPayload(complete)
	if err != nil {
		return nil, fmt.Errorf("encode Feishu upload complete request: %w", err)
	}
	responseBody, err = c.uploadPost(ctx, "/upload/complete", bytes.NewReader(completeBody), "application/x-protobuf")
	if err != nil {
		return nil, err
	}
	completed := &pbpan.CompleteFileUploadResponse{}
	if err := goproto.Unmarshal(responseBody, completed); err != nil || completed.GetCode() != pbpan.CompleteFileUploadResponse_SUCCESS {
		return nil, errors.New("Feishu file upload completion failed")
	}
	return &UploadFileResult{Key: uploadID, Name: name, Size: int64(len(request.Data)), Mime: mimeType, CryptoToken: completed.GetCryptoToken()}, nil
}

// gatewayProto 统一校验 HTTP 状态、Packet.status、protobuf 解码及
// proto2 required 字段，避免每个 action 重复实现响应验证。
// 真机证据（2026-12-19，cmd 1000 响应 command=1 status=0 载荷 125,608 字节）：
// 官方网关不回显请求命令，成败只以 status 判定；参照官方行为参照
// refer/LarkAgentX/larkx/client.py 对响应不做命令回显校验。
func (c *Client) gatewayProto(ctx context.Context, command int32, request, response goproto.Message) (goproto.Message, error) {
	return c.gatewayProtoWithHeaders(ctx, command, request, response, nil)
}

func (c *Client) gatewayProtoWithHeaders(ctx context.Context, command int32, request, response goproto.Message, headers map[string]string) (goproto.Message, error) {
	payload, err := marshalActionPayload(request)
	if err != nil {
		return nil, fmt.Errorf("encode Feishu action request: %w", err)
	}
	body, err := c.gatewayPostWithHeaders(ctx, command, payload, headers)
	if err != nil {
		return nil, err
	}
	packet, err := proto.ParsePacket(body)
	if err != nil {
		return nil, errors.New("decode Feishu action response failed")
	}
	if packet.Status != 0 {
		// 观测值仅含数字命令/状态码与长度，便于真机协议对齐；不含任何消息内容或凭据。
		return nil, fmt.Errorf("Feishu action response command or status is invalid (expect_cmd=%d got_cmd=%d status=%d payload_len=%d)", command, packet.Command, packet.Status, len(packet.Payload))
	}
	if err := goproto.Unmarshal(packet.Payload, response); err != nil {
		return nil, errors.New("decode Feishu action response failed")
	}
	return response, nil
}

func (c *Client) uploadPost(ctx context.Context, endpoint string, body io.Reader, contentType string) ([]byte, error) {
	base, err := url.Parse(c.gatewayURL)
	if err != nil {
		return nil, errors.New("invalid upload base URL")
	}
	base.Host = strings.Replace(base.Host, "internal-api-lark-api.", "internal-api-lark-file.", 1)
	base.Path, base.RawQuery, base.Fragment = endpoint, "", ""
	if strings.Contains(endpoint, "?") {
		base.Path, base.RawQuery, _ = strings.Cut(endpoint, "?")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base.String(), body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", contentType)
	req.Header.Set("Origin", c.webOrigin)
	req.Header.Set("Referer", c.webOrigin+"/")
	for _, cookie := range c.session.Cookies {
		if cookieApplies(cookie, req, c.now()) {
			req.AddCookie(&http.Cookie{Name: cookie.Name, Value: cookie.Value})
		}
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, errors.New("Feishu upload request failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("Feishu upload returned HTTP %d", resp.StatusCode)
	}
	responseBody, err := io.ReadAll(io.LimitReader(resp.Body, maxFrameBytes+1))
	if err != nil {
		return nil, errors.New("read Feishu upload response failed")
	}
	if len(responseBody) > maxFrameBytes {
		return nil, errors.New("Feishu upload response too large")
	}
	return responseBody, nil
}

func confirmedMessageID(message *pbentities.Message) (string, error) {
	if message == nil {
		return "", errors.New("Feishu did not confirm message delivery")
	}
	id := strings.TrimSpace(message.GetId())
	if id == "" || strings.HasPrefix(id, "-") {
		return "", errors.New("Feishu did not confirm message delivery")
	}
	return id, nil
}

func forwardMessageIDs(targets []string, messages map[string]*pbentities.Message, threads map[string]*pbmessages.ForwardResponseInfo) (map[string]string, error) {
	result := make(map[string]string, len(targets))
	for _, chatID := range targets {
		message := messages[chatID]
		if message == nil && threads[chatID] != nil && !threads[chatID].GetFailed() {
			message = threads[chatID].GetMessage()
		}
		id, err := confirmedMessageID(message)
		if err != nil {
			return nil, fmt.Errorf("forward to chat %s was not confirmed", chatID)
		}
		result[chatID] = id
	}
	return result, nil
}

func normalizeActionIDs(ids []string) []string {
	seen := make(map[string]struct{}, len(ids))
	result := make([]string, 0, len(ids))
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		if _, exists := seen[id]; exists {
			continue
		}
		seen[id] = struct{}{}
		result = append(result, id)
	}
	return result
}

// marshalActionPayload 编码动作请求载荷。官方请求消息含 proto2 required
// 字段，缺失时 Marshal 会失败：失败必须以错误返回给调用方降级，禁止在
// 后台 goroutine 里 panic 拖垮进程。
func marshalActionPayload(message goproto.Message) ([]byte, error) {
	return goproto.Marshal(message)
}

func validUploadKey(key string) bool {
	if key == "" || len(key) > 200 {
		return false
	}
	for _, r := range key {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '-' || r == '.') {
			return false
		}
	}
	return true
}

func cleanUploadFileName(name string) string {
	return strings.TrimSpace(path.Base(strings.ReplaceAll(name, "\\", "/")))
}

func plainRichText(text, elementID string, atUserIDs []int64, emojiKeys map[string]string) (*pbentities.RichText, error) {
	rich := &pbentities.RichText{
		InnerText: goproto.String(text),
		Elements:  &pbentities.RichTextElements{Dictionary: map[string]*pbentities.RichTextElement{}},
	}
	// 官方默认表情不是 STICKER 图片贴纸，而是 TEXT 富文本中的 EMOTION(10)
	// 元素。把已收录的 [占位] 拆成 EMOTION，普通文本（包括未收录方括号）
	// 仍按 TextProperty 原样发送；inner_text 始终保留完整草稿。
	type inlinePart struct {
		text       string
		emotionKey string
	}
	parts := make([]inlinePart, 0, 1)
	start := 0
	for i := 0; i < len(text); {
		if text[i] == '[' {
			if j := strings.IndexByte(text[i:], ']'); j > 1 {
				if key := emojiKeys[text[i+1:i+j]]; key != "" {
					if i > start {
						parts = append(parts, inlinePart{text: text[start:i]})
					}
					parts = append(parts, inlinePart{emotionKey: key})
					i += j + 1
					start = i
					continue
				}
			}
		}
		i++
	}
	if start < len(text) || len(parts) == 0 {
		parts = append(parts, inlinePart{text: text[start:]})
	}
	for index, part := range parts {
		id := elementID
		if index > 0 {
			var err error
			id, err = randomID(10)
			if err != nil {
				return nil, err
			}
		}
		element := &pbentities.RichTextElement{}
		var err error
		if part.emotionKey != "" {
			element.Tag = pbentities.RichTextElement_EMOTION.Enum()
			element.Property, err = goproto.Marshal(&pbentities.RichTextElement_EmotionProperty{Key: goproto.String(part.emotionKey)})
		} else {
			element.Tag = pbentities.RichTextElement_TEXT.Enum()
			element.Property, err = goproto.Marshal(&pbentities.RichTextElement_TextProperty{Content: goproto.String(part.text)})
		}
		if err != nil {
			return nil, err
		}
		rich.ElementIds = append(rich.ElementIds, id)
		rich.Elements.Dictionary[id] = element
	}
	for _, userID := range atUserIDs {
		if userID <= 0 {
			return nil, errors.New("mention user IDs must be positive")
		}
		atID, err := randomID(10)
		if err != nil {
			return nil, err
		}
		property, err := goproto.Marshal(&pbentities.RichTextElement_AtProperty{
			UserId: goproto.String(strconv.FormatInt(userID, 10)), Content: goproto.String("@" + strconv.FormatInt(userID, 10)),
		})
		if err != nil {
			return nil, err
		}
		rich.ElementIds = append(rich.ElementIds, atID)
		rich.AtIds = append(rich.AtIds, atID)
		rich.Elements.Dictionary[atID] = &pbentities.RichTextElement{Tag: pbentities.RichTextElement_AT.Enum(), Property: property}
	}
	return rich, nil
}

// markdownRichText 将常用 Markdown 块与行内语法转换为官方 RichText 树。
// 当前支持标题、段落、无序/有序列表、引用、围栏代码、粗体、斜体、下划线、
// 删除线、行内代码、链接与默认表情；不支持的语法保留为文本，不静默丢弃正文。
func markdownRichText(text string, atUserIDs []int64, emojiKeys map[string]string) (*pbentities.RichText, error) {
	builder := &richTextBuilder{
		elements:   map[string]*pbentities.RichTextElement{},
		emojiKeys:  emojiKeys,
		styleRefs:  map[string]*pbentities.RichTextElements_RichTextElementStyleRefs{},
		styleIndex: map[string]int32{},
	}
	root := builder.add(pbentities.RichTextElement_DOCS, "", []byte{})
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	for index := 0; index < len(lines); {
		line := lines[index]
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "```") {
			index++
			var code strings.Builder
			for index < len(lines) && !strings.HasPrefix(strings.TrimSpace(lines[index]), "```") {
				code.WriteString(lines[index])
				code.WriteByte('\n')
				index++
			}
			if index < len(lines) {
				index++
			}
			property, err := goproto.Marshal(&pbentities.RichTextElement_CodeBlockProperty{Content: goproto.String(code.String())})
			if err != nil {
				return nil, err
			}
			builder.add(pbentities.RichTextElement_CODE_BLOCK, root, property)
			continue
		}
		if trimmed == "" {
			index++
			continue
		}
		if strings.HasPrefix(trimmed, "> ") {
			quote := builder.add(pbentities.RichTextElement_QUOTE, root, nil)
			builder.addInlineChildren(quote, strings.TrimSpace(strings.TrimPrefix(trimmed, "> ")))
			index++
			continue
		}
		if strings.HasPrefix(trimmed, "- ") || strings.HasPrefix(trimmed, "* ") {
			property, err := goproto.Marshal(&pbentities.RichTextElement_ULProperty{Type: pbentities.RichTextElement_ULProperty_DISC.Enum()})
			if err != nil {
				return nil, err
			}
			list := builder.add(pbentities.RichTextElement_UL, root, property)
			for index < len(lines) {
				item := strings.TrimSpace(lines[index])
				if !strings.HasPrefix(item, "- ") && !strings.HasPrefix(item, "* ") {
					break
				}
				li := builder.add(pbentities.RichTextElement_LI, list, nil)
				builder.addInlineChildren(li, strings.TrimSpace(item[2:]))
				index++
			}
			continue
		}
		if _, ok := orderedListStart(trimmed); ok {
			start, _ := orderedListStart(trimmed)
			property, err := goproto.Marshal(&pbentities.RichTextElement_OLProperty{
				Type: pbentities.RichTextElement_OLProperty_NUMBER.Enum(), Start: goproto.Int32(int32(start)),
			})
			if err != nil {
				return nil, err
			}
			list := builder.add(pbentities.RichTextElement_OL, root, property)
			for index < len(lines) {
				item := strings.TrimSpace(lines[index])
				if _, ok := orderedListStart(item); !ok {
					break
				}
				li := builder.add(pbentities.RichTextElement_LI, list, nil)
				builder.addInlineChildren(li, orderedListContent(item))
				index++
			}
			continue
		}
		tag := pbentities.RichTextElement_P
		if strings.HasPrefix(trimmed, "### ") {
			tag = pbentities.RichTextElement_H3
			trimmed = strings.TrimSpace(strings.TrimPrefix(trimmed, "### "))
		} else if strings.HasPrefix(trimmed, "## ") {
			tag = pbentities.RichTextElement_H2
			trimmed = strings.TrimSpace(strings.TrimPrefix(trimmed, "## "))
		} else if strings.HasPrefix(trimmed, "# ") {
			tag = pbentities.RichTextElement_H1
			trimmed = strings.TrimSpace(strings.TrimPrefix(trimmed, "# "))
		}
		paragraph := builder.add(tag, root, nil)
		builder.addInlineChildren(paragraph, trimmed)
		index++
	}
	rich := &pbentities.RichText{
		ElementIds: []string{root}, InnerText: goproto.String(text),
		Elements: &pbentities.RichTextElements{
			Dictionary: builder.elements, StyleRefs: builder.styleRefs, Styles: builder.styles,
		},
		Version: goproto.Int32(1),
	}
	for _, userID := range atUserIDs {
		if userID <= 0 {
			return nil, errors.New("mention user IDs must be positive")
		}
		atID, err := randomID(10)
		if err != nil {
			return nil, err
		}
		property, err := goproto.Marshal(&pbentities.RichTextElement_AtProperty{
			UserId: goproto.String(strconv.FormatInt(userID, 10)), Content: goproto.String("@" + strconv.FormatInt(userID, 10)),
		})
		if err != nil {
			return nil, err
		}
		builder.elements[atID] = &pbentities.RichTextElement{Tag: pbentities.RichTextElement_AT.Enum(), Property: property}
		rich.ElementIds = append(rich.ElementIds, atID)
		rich.AtIds = append(rich.AtIds, atID)
	}
	return rich, nil
}

type richTextBuilder struct {
	nextID     int
	elements   map[string]*pbentities.RichTextElement
	emojiKeys  map[string]string
	styles     []*pbentities.RichTextElements_RichTextStyle
	styleRefs  map[string]*pbentities.RichTextElements_RichTextElementStyleRefs
	styleIndex map[string]int32
}

func (b *richTextBuilder) add(tag pbentities.RichTextElement_Tag, parent string, property []byte) string {
	if b.elements == nil {
		b.elements = map[string]*pbentities.RichTextElement{}
	}
	b.nextID++
	id := "md_" + strconv.Itoa(b.nextID)
	if property == nil {
		property = []byte{}
	}
	b.elements[id] = &pbentities.RichTextElement{Tag: tag.Enum(), Property: property}
	if parent != "" {
		b.elements[parent].ChildIds = append(b.elements[parent].ChildIds, id)
	}
	return id
}

// wrap 用样式标签包住已有子元素，并保持父节点 child_ids 中只有一个位置。
func (b *richTextBuilder) wrap(childID string, tag pbentities.RichTextElement_Tag, parent string) string {
	wrapperID := b.add(tag, "", nil)
	b.elements[wrapperID].ChildIds = []string{childID}
	for index, id := range b.elements[parent].ChildIds {
		if id == childID {
			b.elements[parent].ChildIds[index] = wrapperID
			break
		}
	}
	return wrapperID
}

func (b *richTextBuilder) setStyle(elementID, name, value string) {
	element := b.elements[elementID]
	if element.Style[name] == value {
		return
	}
	if element.Style == nil {
		element.Style = map[string]string{}
	}
	element.Style[name] = value
	if b.styleRefs == nil {
		b.styleRefs = map[string]*pbentities.RichTextElements_RichTextElementStyleRefs{}
	}
	if b.styleIndex == nil {
		b.styleIndex = map[string]int32{}
	}
	key := name + "\x00" + value
	index, ok := b.styleIndex[key]
	if !ok {
		index = int32(len(b.styles))
		b.styles = append(b.styles, &pbentities.RichTextElements_RichTextStyle{Name: goproto.String(name), Value: goproto.String(value)})
		b.styleIndex[key] = index
	}
	refs := b.styleRefs[name]
	if refs == nil {
		refs = &pbentities.RichTextElements_RichTextElementStyleRefs{}
		b.styleRefs[name] = refs
	}
	refs.StyleIds = append(refs.StyleIds, index)
}

func (b *richTextBuilder) addInlineChildren(parent, text string) {
	for _, token := range inlineMarkdownTokens(text) {
		b.addInlineToken(parent, token)
	}
}

func (b *richTextBuilder) addInlineToken(parent string, token markdownToken) {
	if token.text == "" {
		return
	}
	if token.code {
		property, _ := goproto.Marshal(&pbentities.RichTextElement_TextProperty{Content: goproto.String(token.text)})
		element := b.add(pbentities.RichTextElement_CODE, parent, property)
		b.elements[element].Style = map[string]string{"code": "true"}
		return
	}
	if token.link != "" {
		linkProperty, _ := goproto.Marshal(&pbentities.RichTextElement_AnchorProperty{Href: goproto.String(token.link)})
		b.add(pbentities.RichTextElement_A, parent, linkProperty)
		return
	}
	for _, part := range splitMarkdownEmojiParts(token.text, b.emojiKeys) {
		if part.emotionKey != "" {
			property, _ := goproto.Marshal(&pbentities.RichTextElement_EmotionProperty{Key: goproto.String(part.emotionKey)})
			b.add(pbentities.RichTextElement_EMOTION, parent, property)
			continue
		}
		property, _ := goproto.Marshal(&pbentities.RichTextElement_TextProperty{Content: goproto.String(part.text)})
		element := b.add(pbentities.RichTextElement_TEXT, parent, property)
		if token.strikethrough {
			b.setStyle(element, "-lark-textDecoration", "lineThrough")
		}
		if token.underline {
			element = b.wrap(element, pbentities.RichTextElement_U, parent)
		}
		if token.italic {
			element = b.wrap(element, pbentities.RichTextElement_I, parent)
		}
		if token.bold {
			element = b.wrap(element, pbentities.RichTextElement_B, parent)
		}
	}
}

type markdownEmojiPart struct {
	text       string
	emotionKey string
}

func splitMarkdownEmojiParts(text string, keys map[string]string) []markdownEmojiPart {
	if len(keys) == 0 {
		return []markdownEmojiPart{{text: text}}
	}
	parts := make([]markdownEmojiPart, 0, 1)
	start := 0
	for i := 0; i < len(text); {
		if text[i] == '[' {
			if end := strings.IndexByte(text[i:], ']'); end > 1 {
				if key := keys[text[i+1:i+end]]; key != "" {
					if i > start {
						parts = append(parts, markdownEmojiPart{text: text[start:i]})
					}
					parts = append(parts, markdownEmojiPart{emotionKey: key})
					i += end + 1
					start = i
					continue
				}
			}
		}
		i++
	}
	if start < len(text) || len(parts) == 0 {
		parts = append(parts, markdownEmojiPart{text: text[start:]})
	}
	return parts
}

type markdownToken struct {
	text          string
	bold          bool
	italic        bool
	underline     bool
	strikethrough bool
	code          bool
	link          string
}

// inlineMarkdownTokens 以确定性扫描替代完整 CommonMark 实现；未闭合的
// 标记按普通文本保留，避免内容丢失或无限循环。样式标记可递归组合。
func inlineMarkdownTokens(text string) []markdownToken {
	return scanInlineMarkdown(text, markdownToken{})
}

func scanInlineMarkdown(text string, base markdownToken) []markdownToken {
	var tokens []markdownToken
	for len(text) > 0 {
		candidates := []struct {
			marker string
			close  string
			kind   string
		}{
			{"**", "**", "bold"}, {"__", "__", "bold"}, {"~~", "~~", "strike"},
			{"<u>", "</u>", "underline"}, {"*", "*", "italic"}, {"_", "_", "italic"},
			{"`", "`", "code"}, {"[", "](", "link"},
		}
		matched := false
		for _, candidate := range candidates {
			if !strings.HasPrefix(text, candidate.marker) {
				continue
			}
			remainder := text[len(candidate.marker):]
			if candidate.kind == "link" {
				end := strings.Index(remainder, "](")
				if end < 0 {
					continue
				}
				close := strings.Index(remainder[end+2:], ")")
				if close < 0 {
					continue
				}
				token := base
				token.text = remainder[:end]
				token.link = remainder[end+2 : end+2+close]
				tokens = append(tokens, token)
				text = remainder[end+2+close+1:]
				matched = true
				break
			}
			end := strings.Index(remainder, candidate.close)
			if end <= 0 {
				continue
			}
			inner := remainder[:end]
			token := base
			token.text = inner
			switch candidate.kind {
			case "bold":
				token.bold = true
			case "italic":
				token.italic = true
			case "underline":
				token.underline = true
			case "strike":
				token.strikethrough = true
			case "code":
				token.code = true
				tokens = append(tokens, token)
				text = remainder[end+len(candidate.close):]
				matched = true
				continue
			}
			tokens = append(tokens, scanInlineMarkdown(inner, token)...)
			text = remainder[end+len(candidate.close):]
			matched = true
			break
		}
		if matched {
			continue
		}
		if text[0] == '[' {
			if end := strings.IndexByte(text, ']'); end > 0 {
				token := base
				token.text = text[:end+1]
				tokens = append(tokens, token)
				text = text[end+1:]
				continue
			}
		}
		_, size := utf8.DecodeRuneInString(text)
		token := base
		token.text = text[:size]
		tokens = append(tokens, token)
		text = text[size:]
	}
	return tokens
}

func orderedListStart(line string) (int, bool) {
	line = strings.TrimSpace(line)
	index := 0
	for index < len(line) && line[index] >= '0' && line[index] <= '9' {
		index++
	}
	if index == 0 || index+1 >= len(line) || line[index] != '.' && line[index] != ')' ||
		line[index+1] != ' ' && line[index+1] != '\t' {
		return 0, false
	}
	number, err := strconv.Atoi(line[:index])
	if err != nil || number < 1 || number > 999999999 {
		return 0, false
	}
	return number, true
}

func orderedListContent(line string) string {
	line = strings.TrimSpace(line)
	index := 0
	for index < len(line) && line[index] >= '0' && line[index] <= '9' {
		index++
	}
	if index+1 >= len(line) {
		return line
	}
	return strings.TrimSpace(line[index+1:])
}

// HasMarkdownSyntax 判断草稿是否应走 POST 富文本发送。检测范围与本地
// markdownRichText 支持的交集一致，避免把普通文本误升级为 POST。
func HasMarkdownSyntax(text string) bool {
	if strings.Contains(text, "```") || strings.Contains(text, "](") {
		return true
	}
	for _, pair := range [][2]string{{"**", "**"}, {"__", "__"}, {"~~", "~~"}, {"<u>", "</u>"}, {"`", "`"}} {
		if strings.Contains(text, pair[0]) && strings.Contains(text, pair[1]) {
			return true
		}
	}
	if hasItalicMarkdown(text) {
		return true
	}
	for _, line := range strings.Split(text, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "> ") || strings.HasPrefix(trimmed, "- ") ||
			strings.HasPrefix(trimmed, "* ") || strings.HasPrefix(trimmed, "+ ") ||
			strings.HasPrefix(trimmed, "# ") || strings.HasPrefix(trimmed, "## ") || strings.HasPrefix(trimmed, "### ") {
			return true
		}
		if _, ok := orderedListStart(trimmed); ok {
			return true
		}
	}
	return false
}

func hasItalicMarkdown(text string) bool {
	for offset := 0; offset < len(text); {
		index := strings.IndexByte(text[offset:], '*')
		if index < 0 {
			return false
		}
		index += offset
		if index+1 >= len(text) || text[index+1] == '*' || text[index+1] == ' ' || text[index+1] == '\t' {
			offset = index + 1
			continue
		}
		close := strings.IndexByte(text[index+1:], '*')
		if close < 0 {
			return false
		}
		close += index + 1
		if close > index+1 && text[close-1] != ' ' && text[close-1] != '\t' && text[close-1] != '*' {
			return true
		}
		offset = close + 1
	}
	return false
}
