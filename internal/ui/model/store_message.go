package model

import (
	"encoding/json"
	"fmt"
	"time"

	coremodel "github.com/billgone/feicraft/internal/model"
	"github.com/billgone/feicraft/internal/store"
)

// storedMessageContent 保存核心消息模型没有独立数据库列的展示字段。
type storedMessageContent struct {
	// ReplyCount 是回复计数（iter-025）；显式零也写入，缺席字段旧行读为零。
	ReplyCount        int32                       `json:"reply_count"`
	ReplyCountKnown   bool                        `json:"reply_count_known,omitempty"`
	Kind              coremodel.MessageKind       `json:"kind,omitempty"`
	ChatType          coremodel.ChatType          `json:"chat_type,omitempty"`
	P2P               bool                        `json:"p2p,omitempty"`
	SenderName        string                      `json:"sender_name,omitempty"`
	SenderAvatar      string                      `json:"sender_avatar,omitempty"`
	Reactions         []coremodel.MessageReaction `json:"reactions,omitempty"`
	SelfReactionTypes []string                    `json:"self_reaction_types,omitempty"`
	ReactionsKnown    bool                        `json:"reactions_known,omitempty"`
	// Mentions 是富文本 @提及段（迭代 014 M1）；旧消息无该字段回退空。
	Mentions []coremodel.Mention `json:"mentions,omitempty"`
	// SystemEvent 是 SYSTEM 消息九字段投影（迭代 015）；旧消息无该字段
	// 回退空。
	SystemEvent *coremodel.SystemEvent `json:"system_event,omitempty"`
	// Card 是 CARD 消息三段渲染投影（迭代 016）；旧消息无该字段回退空
	// （渲染层回退 "[卡片]" 占位既有行为）。
	Card *coremodel.CardView `json:"card,omitempty"`
	// URLPreviews 是链接预览挂点投影（iter-023 方案 C）；旧消息回退空。
	URLPreviews []coremodel.URLPreview `json:"url_previews,omitempty"`
	ComposerDraft *coremodel.ComposerDraft `json:"composer_draft,omitempty"`
}

// storedMessageMedia 只保存非秘密媒体展示元数据；下载凭据不得进入此结构。
type storedMessageMedia struct {
	ImageKey    string        `json:"image_key,omitempty"`
	ImageURL    string        `json:"image_url,omitempty"`
	FileName    string        `json:"file_name,omitempty"`
	FileSize    int64         `json:"file_size,omitempty"`
	FileMIME    string        `json:"file_mime,omitempty"`
	Duration    time.Duration `json:"duration,omitempty"`
	CardSummary string        `json:"card_summary,omitempty"`
}

// storedMessageContentBytes 序列化消息展示内容（content_json 列）。消息追加
// 与提及回填重写（迭代 014 M4a）共用同一形状，保证读写对称。
func storedMessageContentBytes(message coremodel.Message) ([]byte, error) {
	return json.Marshal(storedMessageContent{
		ReplyCount: message.ReplyCount, ReplyCountKnown: message.ReplyCountKnown, Kind: message.Kind, ChatType: message.ChatType, P2P: message.P2P,
		SenderName: message.SenderName, SenderAvatar: message.SenderAvatar,
		Reactions: message.Reactions, SelfReactionTypes: message.SelfReactionTypes, ReactionsKnown: message.ReactionsKnown,
		Mentions: message.Mentions, SystemEvent: message.SystemEvent, Card: message.Card,
		URLPreviews: message.URLPreviews, ComposerDraft: message.ComposerDraft,
	})
}

// storedMessageMediaBytes 序列化媒体展示元数据（media_json 列）。消息追加
// 与历史回填写库（迭代 022）共用同一形状，保证读写对称。
func storedMessageMediaBytes(message coremodel.Message) ([]byte, error) {
	return json.Marshal(storedMessageMedia{
		ImageKey: message.ImageKey, ImageURL: message.ImageURL, FileName: message.FileName,
		FileSize: message.FileSize, FileMIME: message.FileMIME, Duration: message.Duration, CardSummary: message.CardSummary,
	})
}

func messageToStore(accountID string, message coremodel.Message, origin string, stale bool, receivedAt time.Time) (store.Message, error) {
	content, err := storedMessageContentBytes(message)
	if err != nil {
		return store.Message{}, fmt.Errorf("编码消息内容失败: %w", err)
	}
	media, err := storedMessageMediaBytes(message)
	if err != nil {
		return store.Message{}, fmt.Errorf("编码媒体元数据失败: %w", err)
	}
	if receivedAt.IsZero() {
		receivedAt = time.Now().UTC()
	}
	return store.Message{
		AccountID: accountID, ChatID: message.ChatID, MessageID: message.ID, SenderID: message.SenderID,
		TextSummary: message.Text, ContentJSON: string(content), Position: int64(message.Position),
		RootID: message.RootID, ParentID: message.ParentID, ThreadID: message.ThreadID,
		Status: int(message.Status), AtMe: message.AtMe, Origin: origin, Stale: stale,
		IsSelf: message.SenderID == accountID, CreatedAt: message.CreatedAt, ReceivedAt: receivedAt, UpdatedAt: receivedAt,
		MediaJSON: string(media),
	}, nil
}

func messageFromStore(row store.Message) (coremodel.Message, error) {
	message := coremodel.Message{
		ID: row.MessageID, ChatID: row.ChatID, SenderID: row.SenderID, Text: row.TextSummary,
		CreatedAt: row.CreatedAt, Position: int32(row.Position), Status: coremodel.MessageStatus(row.Status),
		RootID: row.RootID, ParentID: row.ParentID, ThreadID: row.ThreadID, AtMe: row.AtMe,
	}
	if row.ContentJSON != "" {
		var content storedMessageContent
		if err := json.Unmarshal([]byte(row.ContentJSON), &content); err != nil {
			return coremodel.Message{}, fmt.Errorf("解码消息内容失败: %w", err)
		}
		message.ReplyCount = content.ReplyCount
		message.ReplyCountKnown = content.ReplyCountKnown
		message.Kind = content.Kind
		message.ChatType = content.ChatType
		message.P2P = content.P2P
		message.SenderName = content.SenderName
		message.SenderAvatar = content.SenderAvatar
		message.Reactions = content.Reactions
		message.SelfReactionTypes = content.SelfReactionTypes
		message.ReactionsKnown = content.ReactionsKnown
		message.Mentions = content.Mentions
		message.SystemEvent = content.SystemEvent
		message.Card = content.Card
		message.URLPreviews = content.URLPreviews
		message.ComposerDraft = content.ComposerDraft
	}
	if row.MediaJSON != "" {
		var media storedMessageMedia
		if err := json.Unmarshal([]byte(row.MediaJSON), &media); err != nil {
			return coremodel.Message{}, fmt.Errorf("解码媒体元数据失败: %w", err)
		}
		message.ImageKey = media.ImageKey
		message.ImageURL = media.ImageURL
		message.FileName = media.FileName
		message.FileSize = media.FileSize
		message.FileMIME = media.FileMIME
		message.Duration = media.Duration
		message.CardSummary = media.CardSummary
	}
	return message, nil
}
