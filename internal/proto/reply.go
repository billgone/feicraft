package proto

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/billgone/feicraft/internal/model"
	pbbasicentities "github.com/billgone/feicraft/internal/pb/basic/v1/entities"
	pbentities "github.com/billgone/feicraft/internal/pb/entities/entities"
	pbim "github.com/billgone/feicraft/internal/pb/im/v1/messages"
	pbmessages "github.com/billgone/feicraft/internal/pb/messages"
	goproto "google.golang.org/protobuf/proto"
)

// ThreadCountUpdate 是 cmd 6 threads 的计数快照。NoReplyCount 是未回复数，
// 不能替代 ReplyCount。Has* 区分“未下发”与显式 0，供控制器校正时保留旧值。
type ThreadCountUpdate struct {
	RootID          string
	ReplyCount      int32
	NoReplyCount    int32
	UpdateTime      int64
	LatestReplyTime int64
	HasReplyCount   bool
	HasNoReplyCount bool
}

// ParseThreadCountUpdates 解 cmd 6 PushMessagesRequest.threads（字段 2）。
// 坏映射条目、空根消息 ID 均显式失败，不能把损坏计数当成 0。
func ParseThreadCountUpdates(payload []byte) ([]ThreadCountUpdate, error) {
	if err := validateProtoMapField(payload, 2); err != nil {
		return nil, fmt.Errorf("threads: %w", err)
	}
	var push pbmessages.PushMessagesRequest
	if err := goproto.Unmarshal(payload, &push); err != nil {
		return nil, fmt.Errorf("%w: %v", errWire, err)
	}
	keys := make([]string, 0, len(push.GetThreads()))
	for key := range push.GetThreads() {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	updates := make([]ThreadCountUpdate, 0, len(keys))
	for _, key := range keys {
		thread := push.GetThreads()[key]
		if thread == nil {
			return nil, fmt.Errorf("thread %q: nil entity", key)
		}
		rootID := thread.GetRootMessageId()
		if rootID == "" {
			return nil, fmt.Errorf("thread %q: missing root_message_id", key)
		}
		if thread.GetReplyCount() < 0 || thread.GetNoReplyCount() < 0 {
			return nil, fmt.Errorf("thread %q: negative reply count", key)
		}
		updates = append(updates, ThreadCountUpdate{
			RootID: rootID, ReplyCount: thread.GetReplyCount(), NoReplyCount: thread.GetNoReplyCount(),
			UpdateTime: thread.GetUpdateTime(), LatestReplyTime: thread.GetLatestReplyTime(),
			HasReplyCount: thread.ReplyCount != nil, HasNoReplyCount: thread.NoReplyCount != nil,
		})
	}
	sort.SliceStable(updates, func(i, j int) bool { return updates[i].RootID < updates[j].RootID })
	return updates, nil
}

// ParseGetRepliesResponse 仅解渲染层 cmd 2016 静态证据，按 child_ids 取实体并稳定排序。
// 2016 不是生产 HTTP 网关命令（真机 400 command not found）；生产回复链路使用
// cmd 23 + cmd 8，不调用本解析器。根/子实体缺失、ID 不匹配、根不匹配或坏 Packet
// 均 fail closed。
func ParseGetRepliesResponse(packetBytes []byte, rootID string) ([]model.Message, error) {
	if rootID == "" {
		return nil, fmt.Errorf("GetReplies: root ID is required")
	}
	packet, err := ParsePacket(packetBytes)
	if err != nil {
		return nil, fmt.Errorf("GetReplies: %w", err)
	}
	// 渲染层成功响应可不回显编号；状态由渲染层调用方校验，本解析器不强制命令回显。
	var response pbim.GetRepliesResponse
	if err := goproto.Unmarshal(packet.Payload, &response); err != nil {
		return nil, fmt.Errorf("GetReplies: %w: %v", errWire, err)
	}
	return ParseGetRepliesPayload(&response, rootID)
}

// ParseGetRepliesPayload 校验渲染层 cmd 2016 已解码响应并投影回复，仅供静态证据使用。
// 生产 GetReplies 不调用本函数。
func ParseGetRepliesPayload(response *pbim.GetRepliesResponse, rootID string) ([]model.Message, error) {
	if rootID == "" {
		return nil, fmt.Errorf("GetReplies: root ID is required")
	}
	if response == nil {
		return nil, fmt.Errorf("GetReplies: nil response")
	}
	if response.GetRootId() != rootID {
		return nil, fmt.Errorf("GetReplies: response root_id %q != requested %q", response.GetRootId(), rootID)
	}
	if response.GetEntity() == nil {
		return nil, fmt.Errorf("GetReplies: missing entity")
	}
	root, ok := response.GetEntity().GetMessages()[rootID]
	if !ok || root == nil {
		return nil, fmt.Errorf("GetReplies: missing root entity %q", rootID)
	}
	if root.GetId() != rootID {
		return nil, fmt.Errorf("GetReplies: root entity ID %q != %q", root.GetId(), rootID)
	}
	rootMessage, err := messageFromV1Entity(rootID, root)
	if err != nil {
		return nil, fmt.Errorf("GetReplies root: %w", err)
	}
	replies := []model.Message{rootMessage}
	for _, childID := range response.GetChildIds() {
		entity, ok := response.GetEntity().GetMessages()[childID]
		if !ok || entity == nil {
			return nil, fmt.Errorf("GetReplies: missing child entity %q", childID)
		}
		if entity.GetId() != childID {
			return nil, fmt.Errorf("GetReplies: child entity ID %q != %q", entity.GetId(), childID)
		}
		if entity.GetRootId() != rootID {
			return nil, fmt.Errorf("GetReplies: child %q root_id %q != %q", childID, entity.GetRootId(), rootID)
		}
		msg, err := messageFromV1Entity(childID, entity)
		if err != nil {
			return nil, fmt.Errorf("GetReplies child %q: %w", childID, err)
		}
		replies = append(replies, msg)
	}
	sort.SliceStable(replies, func(i, j int) bool {
		if replies[i].Position != replies[j].Position {
			return replies[i].Position < replies[j].Position
		}
		return replies[i].ID < replies[j].ID
	})
	return replies, nil
}

// parseMessageReplyCount 严格解析旧 entities.Message.reply_count 字符串。
// 空串/缺席按 0；任何非十进制、负数或 int32 溢出的非空值都显式报错。
func parseMessageReplyCount(raw string) (int32, error) {
	if raw == "" {
		return 0, nil
	}
	if strings.TrimSpace(raw) != raw {
		return 0, fmt.Errorf("invalid reply_count %q", raw)
	}
	for _, r := range raw {
		if r < '0' || r > '9' {
			return 0, fmt.Errorf("invalid reply_count %q", raw)
		}
	}
	value, err := strconv.ParseInt(raw, 10, 32)
	if err != nil {
		return 0, fmt.Errorf("invalid reply_count %q: %w", raw, err)
	}
	return int32(value), nil
}

// messageFromV1Entity 投影 im.v1/basic.v1 Entity.Message。该 schema 与 cmd 6
// 旧 entities.Message 字段号/类型不同（reply_count 由字符串变为 int32），
// 禁止二进制强转；富文本按 basic.v1 元素树直接解码，旧解码路径不变。
// Entity 不携带 chat_type，故 ChatType 保持 Unknown，由控制器合并缓存元数据。
func messageFromV1Entity(idHint string, m *pbbasicentities.Message) (model.Message, error) {
	if m == nil || m.GetContent() == nil {
		return model.Message{}, fmt.Errorf("missing message content")
	}
	id := m.GetId()
	if id == "" {
		id = idHint
	}
	if m.GetReplyCount() < 0 {
		return model.Message{}, fmt.Errorf("negative reply_count %d", m.GetReplyCount())
	}
	out := model.Message{ID: id, ChatID: m.GetChatId(), SenderID: m.GetFromId(),
		CreatedAt: time.Unix(m.GetCreateTime(), 0), Position: m.GetPosition(), ReplyCount: m.GetReplyCount(),
		ReplyCountKnown: m.ReplyCount != nil,
		RootID:          m.GetRootId(), ParentID: m.GetParentId(), ThreadID: m.GetThreadId(), AtMe: m.GetIsAtMe()}
	out.Status = model.MessageStatusNormal
	if m.GetIsRecalled() || m.GetIsDeleted() {
		out.Status = model.MessageStatusDeleted
	} else if m.GetIsEdited() {
		out.Status = model.MessageStatusModified
	}
	content := m.GetContent()
	switch m.GetType() {
	case pbbasicentities.Message_TEXT:
		if content.GetText() == "" && content.GetRichText() == nil {
			return model.Message{}, fmt.Errorf("TEXT missing text and rich text")
		}
		out.Text = content.GetText()
		if rich := content.GetRichText(); rich != nil {
			segments := decodeV1RichTextSegments(rich)
			out.Text = joinSegments(segments)
			if out.Text == "" && content.GetText() == "" {
				return model.Message{}, fmt.Errorf("TEXT rich text has no decodable content")
			}
			out.Mentions = decodeRichTextMentions(segments)
		}
	case pbbasicentities.Message_POST:
		out.Kind = model.MessageKindPost
		segments := decodeV1RichTextSegments(content.GetRichText())
		body := joinSegments(segments)
		out.Text = strings.TrimSpace(content.GetTitle() + " " + body)
		if out.Text == "" {
			return model.Message{}, fmt.Errorf("POST missing title and rich text")
		}
		out.Mentions = decodeRichTextMentions(segments)
	case pbbasicentities.Message_IMAGE:
		if content.GetImage() == nil || content.GetImage().GetKey() == "" {
			return model.Message{}, fmt.Errorf("IMAGE missing image key")
		}
		out.Kind = model.MessageKindImage
		out.Text = placeholderImage
		out.ImageKey = content.GetImage().GetKey()
	case pbbasicentities.Message_CARD:
		if content.GetCardContent() == nil {
			return model.Message{}, fmt.Errorf("CARD missing card content")
		}
		legacy, err := legacyCardContentFromV1(content.GetCardContent())
		if err != nil {
			return model.Message{}, err
		}
		raw, err := goproto.Marshal(legacy)
		if err != nil {
			return model.Message{}, fmt.Errorf("CARD encode: %w", err)
		}
		card, err := decodeCardView(id, raw)
		if err != nil {
			return model.Message{}, fmt.Errorf("CARD: %w", err)
		}
		out.Kind = model.MessageKindCard
		out.Card = card
		out.CardSummary = card.Header.Title
		out.Text = placeholderCard
	case pbbasicentities.Message_FILE, pbbasicentities.Message_FOLDER:
		file, err := v1FileMetadata(content)
		if err != nil {
			return model.Message{}, err
		}
		if strings.TrimSpace(file.GetName()) == "" || file.GetSize() < 0 {
			return model.Message{}, fmt.Errorf("FILE missing name or negative size")
		}
		out.Kind = model.MessageKindFile
		out.FileName, out.FileSize, out.FileMIME = file.GetName(), file.GetSize(), file.GetMime()
		out.Text = placeholderFile + out.FileName
	case pbbasicentities.Message_AUDIO, pbbasicentities.Message_MEDIA:
		if content.GetDuration() < 0 {
			return model.Message{}, fmt.Errorf("%s negative duration %d", m.GetType(), content.GetDuration())
		}
		out.Duration = time.Duration(content.GetDuration()) * time.Millisecond
		if m.GetType() == pbbasicentities.Message_AUDIO {
			out.Kind, out.Text = model.MessageKindAudio, placeholderAudio
		} else {
			out.Kind, out.Text = model.MessageKindMedia, placeholderMedia
		}
	case pbbasicentities.Message_STICKER:
		if content.GetKey() == "" {
			return model.Message{}, fmt.Errorf("STICKER missing key")
		}
		out.Kind, out.ImageKey, out.Text = model.MessageKindImage, content.GetKey(), placeholderImage
	case pbbasicentities.Message_SYSTEM:
		event, err := v1SystemEvent(content)
		if err != nil {
			return model.Message{}, err
		}
		out.Kind, out.SystemEvent = model.MessageKindSystem, event
		text, missing := systemEventText(event)
		out.Text = text
		out.Mentions = decodeSystemMentions(event)
		if len(missing) > 0 && SystemTemplateVarsMissing != nil {
			SystemTemplateVarsMissing(event.Template, missing)
		}
	default:
		return model.Message{}, fmt.Errorf("unsupported V1 message type %s", m.GetType())
	}
	return out, nil
}

func v1FileMetadata(content *pbbasicentities.Content) (*pbbasicentities.File, error) {
	for _, file := range content.GetAttachments() {
		if file == nil {
			return nil, fmt.Errorf("FILE nil attachment")
		}
	}
	if content.GetName() != "" || len(content.GetAttachments()) == 0 {
		return &pbbasicentities.File{Name: content.Name, Size: content.Size, Mime: content.Mime}, nil
	}
	file := content.GetAttachments()[0]
	return &pbbasicentities.File{Name: file.Name, Size: file.Size, Mime: file.Mime}, nil
}

func v1SystemEvent(content *pbbasicentities.Content) (*model.SystemEvent, error) {
	values, err := v1SystemValues(content)
	if err != nil {
		return nil, err
	}
	actions := make(map[int32]model.SystemItemAction, len(content.GetItemActions()))
	for key, action := range content.GetItemActions() {
		if action == nil {
			return nil, fmt.Errorf("SYSTEM nil item action %d", key)
		}
		projected := model.SystemItemAction{}
		switch action.GetAction().(type) {
		case *pbbasicentities.SystemMessageItemAction_InviteAtChatters_:
			projected.Kind = "invite_at_chatters"
		case *pbbasicentities.SystemMessageItemAction_Url_:
			projected.Kind = "url"
		case *pbbasicentities.SystemMessageItemAction_LarkCommand_:
			projected.Kind = "lark_command"
		case *pbbasicentities.SystemMessageItemAction_ChatterTooltip_:
			projected.Kind = "chatter_tooltip"
		}
		raw, err := goproto.Marshal(action)
		if err != nil {
			return nil, fmt.Errorf("SYSTEM action %d: %w", key, err)
		}
		projected.Raw = raw
		actions[key] = projected
	}
	return &model.SystemEvent{Template: content.GetTemplate(), Type: content.GetSystemType().String(),
		TypeNum: content.GetSystemTypeValue(), Contents: content.GetValues(), Values: values, Actions: actions}, nil
}

func v1SystemValues(content *pbbasicentities.Content) (map[string]model.SystemValue, error) {
	if len(content.GetContentValues()) > 0 {
		values := make(map[string]model.SystemValue, len(content.GetContentValues()))
		for key, value := range content.GetContentValues() {
			if value == nil {
				return nil, fmt.Errorf("SYSTEM nil content value %q", key)
			}
			values[key] = model.SystemValue{Kind: value.GetType().String(), IDs: append([]string(nil), value.GetIds()...), Text: value.GetText()}
		}
		return values, nil
	}
	if len(content.GetSystemContentValues()) == 0 {
		return nil, nil
	}
	values := make(map[string]model.SystemValue, len(content.GetSystemContentValues()))
	for key, value := range content.GetSystemContentValues() {
		if value == nil || len(value.GetContentValues()) == 0 {
			return nil, fmt.Errorf("SYSTEM empty content value %q", key)
		}
		texts := make([]string, 0, len(value.GetContentValues()))
		for _, item := range value.GetContentValues() {
			if item == nil {
				return nil, fmt.Errorf("SYSTEM nil nested value %q", key)
			}
			texts = append(texts, item.GetValue())
		}
		first := value.GetContentValues()[0]
		values[key] = model.SystemValue{Kind: value.GetType().String(), Text: strings.Join(texts, ""),
			IDs: []string{first.GetId()}, Clickable: first.GetIsClickable()}
	}
	return values, nil
}

func joinSegments(segments []model.Segment) string {
	var text strings.Builder
	for _, segment := range segments {
		text.WriteString(segment.Text)
	}
	return text.String()
}

// legacyCardContentFromV1 将 V1 卡片适配为既有 CardView 解码器输入，复用
// header/body/actions 的既有语义与异常上报，不另造一套渲染规则。
func legacyCardContentFromV1(content *pbbasicentities.CardContent) (*pbentities.CardContent, error) {
	rich, err := legacyRichTextFromV1(content.GetRichtext())
	if err != nil {
		return nil, err
	}
	legacy := &pbentities.CardContent{
		Type: pbentities.CardContent_Type(content.GetType()).Enum(), Richtext: rich,
		CardVersion: content.CardVersion, WideScreenMode: content.WideScreenMode,
		EnableForward: content.EnableForward, CompactWidth: content.CompactWidth,
		Actions: map[string]*pbentities.CardAction{},
	}
	if header := content.GetCardHeader(); header != nil {
		legacy.CardHeader = &pbentities.CardContent_CardHeader{Title: header.Title, MainTitle: header.MainTitle,
			Theme: header.Theme, Style: header.Style}
	}
	for key, action := range content.GetActions() {
		if action == nil {
			return nil, fmt.Errorf("nil card action %q", key)
		}
		legacyAction := &pbentities.CardAction{Url: goproto.String(action.GetUrl()),
			Method: pbentities.CardAction_Method(action.GetMethod()).Enum()}
		if open := action.GetOpenUrl(); open != nil {
			legacyAction.OpenUrl = &pbentities.CardAction_Url{Url: open.Url, PcUrl: open.PcUrl, IosUrl: open.IosUrl, AndroidUrl: open.AndroidUrl}
		}
		legacy.Actions[key] = legacyAction
	}
	return legacy, nil
}

func legacyRichTextFromV1(rich *pbbasicentities.RichText) (*pbentities.RichText, error) {
	if rich == nil {
		return nil, fmt.Errorf("missing card rich text")
	}
	legacy := &pbentities.RichText{InnerText: rich.InnerText, ElementIds: append([]string(nil), rich.ElementIds...),
		Elements: &pbentities.RichTextElements{Dictionary: map[string]*pbentities.RichTextElement{}}}
	for id, element := range rich.GetElements() {
		if element == nil {
			return nil, fmt.Errorf("nil rich text element %q", id)
		}
		tag := pbentities.RichTextElement_Tag(element.GetTag())
		if element.GetTag() == pbbasicentities.RichTextElement_P {
			tag = pbentities.RichTextElement_TEXT
		}
		converted := &pbentities.RichTextElement{Tag: tag.Enum(), ChildIds: append([]string(nil), element.GetChildIds()...)}
		property := element.GetProperty()
		var value goproto.Message
		switch element.GetTag() {
		case pbbasicentities.RichTextElement_TEXT, pbbasicentities.RichTextElement_P:
			value = &pbentities.RichTextElement_TextProperty{Content: property.GetText().Content}
		case pbbasicentities.RichTextElement_AT:
			at := property.GetAt()
			value = &pbentities.RichTextElement_AtProperty{UserId: at.UserId, Content: at.Content}
		case pbbasicentities.RichTextElement_A:
			anchor := property.GetAnchor()
			value = &pbentities.RichTextElement_AnchorProperty{Href: anchor.Href, Content: anchor.Content}
		case pbbasicentities.RichTextElement_BUTTON:
			button := property.GetButton()
			value = &pbentities.RichTextElement_ButtonProperty{ActionId: button.ActionId, Mode: button.Mode}
		}
		if value != nil {
			raw, err := goproto.Marshal(value)
			if err != nil {
				return nil, fmt.Errorf("rich text element %q: %w", id, err)
			}
			converted.Property = raw
		}
		legacy.Elements.Dictionary[id] = converted
	}
	return legacy, nil
}

// decodeRichTextMentions 从既有段投影提取 @提及，与 MessageFromMessage 保持一致。
func decodeRichTextMentions(segments []model.Segment) []model.Mention {
	var mentions []model.Mention
	for _, segment := range segments {
		if segment.Mention != nil {
			mentions = append(mentions, *segment.Mention)
		}
	}
	return mentions
}

// decodeV1RichTextSegments 按 basic.v1 元素树解码 TEXT/P/AT/A；旧实现无法
// 直接消费 PropertySet，故只在此适配，Cmd 6/43 的旧解码路径保持不变。
func decodeV1RichTextSegments(rich *pbbasicentities.RichText) []model.Segment {
	dict := rich.GetElements()
	var segments []model.Segment
	seen := map[string]bool{}
	var visit func(string)
	visit = func(id string) {
		if seen[id] {
			return
		}
		seen[id] = true
		e := dict[id]
		if e == nil {
			return
		}
		if len(e.GetChildIds()) == 0 {
			property := e.GetProperty()
			switch e.GetTag() {
			case pbbasicentities.RichTextElement_TEXT, pbbasicentities.RichTextElement_P:
				segments = append(segments, model.Segment{Text: property.GetText().GetContent()})
			case pbbasicentities.RichTextElement_AT:
				at := property.GetAt()
				segments = append(segments, model.Segment{Text: at.GetContent(), Mention: &model.Mention{UserID: at.GetUserId(), Text: at.GetContent()}})
			case pbbasicentities.RichTextElement_A:
				segments = append(segments, model.Segment{Text: property.GetAnchor().GetContent()})
			}
		}
		for _, child := range e.GetChildIds() {
			visit(child)
		}
	}
	for _, id := range rich.GetElementIds() {
		visit(id)
	}
	return segments
}
