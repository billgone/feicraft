// Package model contains shared, non-secret-bearing public application types.
package model

import (
	"context"
	"time"
)

// User is the identity returned by Feishu's web user endpoint.
type User struct {
	ID   string `json:"id"`
	Name string `json:"name,omitempty"`
}

// StoredCookie is one cookie of the signed-in web session (QR sign-in or
// restored credentials). It deliberately has no String or GoString method:
// credentials must never be logged.
type StoredCookie struct {
	Name     string    `json:"name"`
	Value    string    `json:"value"`
	Domain   string    `json:"domain"`
	Path     string    `json:"path"`
	Expires  time.Time `json:"expires,omitempty"`
	Secure   bool      `json:"secure"`
	HTTPOnly bool      `json:"http_only"`
	SameSite string    `json:"same_site,omitempty"`
}

// SessionData is the JSON payload persisted in the operating system's secret store.
type SessionData struct {
	Cookies   []StoredCookie    `json:"cookies"`
	Storage   map[string]string `json:"local_storage,omitempty"`
	DeviceID  string            `json:"device_id,omitempty"`
	CSRFToken string            `json:"csrf_token,omitempty"`
	AppKey    string            `json:"app_key,omitempty"`
	WebAppID  string            `json:"web_app_id,omitempty"`
	User      User              `json:"user"`
	SavedAt   time.Time         `json:"saved_at"`
}

// ChatType 对应 entities.Message.chat_type 与 entities.Chat.type 的会话形态
// （0 未知 / 1 单聊 / 2 群聊 / 3 话题群）。模型层只保留普通整数，避免依赖
// 生成的 protobuf 枚举。
type ChatType int32

const (
	ChatTypeUnknown    ChatType = 0
	ChatTypeP2P        ChatType = 1
	ChatTypeGroup      ChatType = 2
	ChatTypeTopicGroup ChatType = 3
)

// MessageStatus 对应 entities.Message.status（0 未知 / 1 正常 / 2 已删除 /
// 3 已修改），供历史与撤回检测层后续使用。
type MessageStatus int32

const (
	MessageStatusUnknown  MessageStatus = 0
	MessageStatusNormal   MessageStatus = 1
	MessageStatusDeleted  MessageStatus = 2
	MessageStatusModified MessageStatus = 3
)

// MessageKind 是结构化消息的展示类型；空值保留给旧文本消息。
type MessageKind string

const (
	MessageKindText   MessageKind = "text"
	MessageKindPost   MessageKind = "post"
	MessageKindImage  MessageKind = "image"
	MessageKindFile   MessageKind = "file"
	MessageKindAudio  MessageKind = "audio"
	MessageKindVideo  MessageKind = "video"
	MessageKindMedia  MessageKind = "media"
	MessageKindCard   MessageKind = "card"
	MessageKindSystem MessageKind = "system"
)

// Message is one received message with the display text (decoded text or a
// non-text placeholder) plus the metadata the UI/history/mark-read layers
// need. 字段号依据 docs/research/feishu-gateway-protocol.md §3.1。
type Message struct {
	ID        string    `json:"id"`
	ChatID    string    `json:"chat_id"`
	SenderID  string    `json:"sender_id"`
	Text      string    `json:"text"`
	CreatedAt time.Time `json:"created_at"`
	P2P       bool      `json:"p2p"`
	// ChatType 是会话形态；P2P 是它的便捷派生（ChatType==ChatTypeP2P）。
	ChatType ChatType `json:"chat_type"`
	// Position 是会话内递增序号（entities.Message.position=13），已读与
	// 历史补拉以它为键。
	Position int32 `json:"position"`
	// Status 来自 entities.Message.status=6；删除/修改检测由后续层使用。
	Status MessageStatus `json:"status"`
	// RootID/ParentID/ThreadID 描述话题归属（root_id=8/parent_id=9/
	// thread_id=20）。话题群里无 rootId 的非系统消息以自身 id 作为话题锚点。
	RootID   string `json:"root_id,omitempty"`
	ParentID string `json:"parent_id,omitempty"`
	ThreadID string `json:"thread_id,omitempty"`
	// AtMe 来自 PushMessagesRequest.messagesAtMe=9：本条消息是否 @ 我。
	AtMe bool `json:"at_me"`
	// Kind 区分文本与富媒体占位；旧消息保持空值并按文本兼容展示。
	Kind MessageKind `json:"kind,omitempty"`
	// 媒体元数据只描述展示所需信息，不包含下载凭据或完整秘密 URL。
	ImageKey    string        `json:"image_key,omitempty"`
	ImageURL    string        `json:"image_url,omitempty"`
	FileName    string        `json:"file_name,omitempty"`
	FileSize    int64         `json:"file_size,omitempty"`
	FileMIME    string        `json:"file_mime,omitempty"`
	Duration    time.Duration `json:"duration,omitempty"`
	CardSummary string        `json:"card_summary,omitempty"`
	// SenderName/SenderAvatar 是可选的发送者展示快照，缺失时回退 SenderID。
	SenderName   string `json:"sender_name,omitempty"`
	SenderAvatar string `json:"sender_avatar,omitempty"`
	// Reactions/SelfReactionTypes 是轻量回应快照；仅保存在 content_json。
	// ReactionsKnown 区分“尚未拉取”与“已确认没有回应”。
	Reactions         []MessageReaction `json:"reactions,omitempty"`
	SelfReactionTypes []string          `json:"self_reaction_types,omitempty"`
	ReactionsKnown    bool              `json:"reaction_known,omitempty"`
	// Mentions 是富文本 @提及段的轻量投影（迭代 014）：AT 元素展开为一段，
	// 携带 AtProperty.UserId 与显示文本（属性 Content，含 "@"）。随消息
	// content_json 持久化；旧消息无该字段时回退空。
	Mentions []Mention `json:"mentions,omitempty"`
}

// Mention 是一个 @提及段：UserID 来自 AtProperty.UserId（用于成员资料查询
// 与资料卡打开），Text 是显示文本（"@名字"）。
type Mention struct {
	UserID string `json:"user_id"`
	Text   string `json:"text"`
}

// Segment 是富文本解码的有序段：普通文本段（Mention=nil）或 AT 段。
// decodeRichText 拼接全部段文本，与旧纯文本提取行为一致。
type Segment struct {
	Text    string
	Mention *Mention
}

// Reaction 是单个回应类型的轻量投影；本轮 UI 仅把 OK 映射为 👍。
type Reaction struct {
	Type            string           `json:"type"`
	Count           int32            `json:"count"`
	UserIDs         []string         `json:"user_ids,omitempty"`
	ChatterIDs      []string         `json:"chatter_ids,omitempty"`
	UpdateTimes     map[string]int64 `json:"update_times,omitempty"`
	NanoUpdateTimes map[string]int64 `json:"nano_update_times,omitempty"`
	NanoUpdateTime  int64            `json:"nano_update_time,omitempty"`
}

// MessageReaction 是一条消息的回应快照，可随消息 content_json 持久化。
type MessageReaction struct {
	MessageID      string     `json:"message_id"`
	Reactions      []Reaction `json:"reactions,omitempty"`
	UpdateTime     int64      `json:"update_time,omitempty"`
	NanoUpdateTime int64      `json:"nano_update_time,omitempty"`
}

// ReactionStatus 是 cmd 24 返回的本人回应状态。
type ReactionStatus struct {
	UserID         string `json:"user_id"`
	MessageID      string `json:"message_id"`
	ReactionType   string `json:"reaction_type"`
	IsCancelled    bool   `json:"is_cancelled"`
	NanoUpdateTime int64  `json:"nano_update_time,omitempty"`
}

// ReactionBatch 是 cmd 24 的列表与本人状态投影。
type ReactionBatch struct {
	MessageReactions   []MessageReaction `json:"message_reactions"`
	SelfReactionStatus []ReactionStatus  `json:"self_reaction_status"`
}

// ReactionEvent 是 cmd 27 的单条消息事件；事件不携带本人状态。
type ReactionEvent struct {
	MessageID      string     `json:"message_id"`
	Reactions      []Reaction `json:"reactions,omitempty"`
	UpdateTime     int64      `json:"update_time,omitempty"`
	NanoUpdateTime int64      `json:"nano_update_time,omitempty"`
}

// ChatInfo is one conversation summary resolved via cmd 64
// (chats.PullChatsByIdsRequest)。会话列表用它显示名称与形态。
type ChatInfo struct {
	ID          string
	Name        string
	Group       bool // type 为 GROUP/TOPIC_GROUP
	TopicGroup  bool // chatMode 为 THREAD/THREAD_V2 或 type 为 TOPIC_GROUP
	MemberCount int32
	// OwnerID 是 cmd 64 返回的 chat owner_id；单聊（P2P）场景为对端用户
	// id，供会话名空缺时经 cmd 46 用户解析补名。
	OwnerID string
	// GroupTypeTenant/IsTenant 是 iter-009 #2 全员群两个候选字段的原始观察
	// 值（group_type field 138 的 TENANT=6 键 / is_tenant field 42），由控制
	// 器记入 Debug 日志为真机复验保留证据；两者语义未经真机证实。
	GroupTypeTenant bool
	IsTenant        bool
	// AllMembers 是"租户全员群"徽标派生（iter-009 #2 固化形状：取
	// GroupTypeTenant；仅 IsTenant=true 不派生，待真机复验后固化）。
	AllMembers bool
	// Muted 是免打扰徽标派生（iter-009 #5：is_remind field 27 缺省 true，
	// false=免打扰；待真机复验）。
	Muted bool
}

// ReadReceipt 是对端已读回执事件（iter-010）：cmd 41
// PushMessageReadCountNotice.Pair 的投影，(ChatID, MessageID) 定位一条消息，
// ReadCount 为该消息已读人数（P2P 语义 ReadCount>=1 即被对端读）。
type ReadReceipt struct {
	ChatID    string
	MessageID string
	ReadCount int32
}

// ConnectionState is safe to display; it contains no endpoint query or credentials.
type ConnectionState string

const (
	Disconnected ConnectionState = "disconnected"
	Connecting   ConnectionState = "connecting"
	Connected    ConnectionState = "connected"
)

// ChatService is the UI-facing contract, kept small to make protocol and UI tests easy.
type ChatService interface {
	Restore(ctx context.Context) error
	Connect(ctx context.Context) error
	Disconnect() error
	SendText(ctx context.Context, chatID, text string) (string, error)
	Messages() <-chan Message
	State() ConnectionState
}
