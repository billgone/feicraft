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
	// ReplyCount 来自 entities.Message.reply_count；随 content_json 持久化。
	// 旧 schema 为十进制字符串，im.v1/basic.v1 为 int32，两路投影统一为此类型。
	ReplyCount int32 `json:"reply_count,omitempty"`
	// ReplyCountKnown 区分服务端显式 0 与字段缺席，供合并与持久化保留语义。
	ReplyCountKnown bool `json:"reply_count_known,omitempty"`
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
	// SystemEvent 是 SYSTEM 消息 SystemContent 九字段投影（迭代 015）：
	// 仅 type=SYSTEM 的消息携带；随 content_json 持久化，旧消息回退空。
	SystemEvent *SystemEvent `json:"system_event,omitempty"`
	// URLPreviews 是链接预览挂点投影（entities.Message.
	// url_preview_hang_point_map=55，iter-023 方案 C）：URL→PreviewID 占位，
	// 按 URL 升序稳定排序。预览内容实体（UrlPreviewEntityV2：标题/图标/
	// previewBody）待拉取命令号真机确认后接入；当前 UI 以 URL 本身渲染
	// 占位链接卡，不伪造标题。
	URLPreviews []URLPreview `json:"url_previews,omitempty"`
	// Card 是 CARD 消息 CardContent 的三段渲染投影（迭代 016 Phase A）：
	// 横幅 header + 正文段 + 按钮 actions。解析失败回退 "[卡片]" 占位
	// （既有行为）并经 proto.CardDecodeFailed 上报；随 content_json 持久化，
	// 旧消息回退空。
	Card *CardView `json:"card,omitempty"`
	// ComposerDraft 保留本地发送的 WYSIWYG 属性，供回显与气泡渲染。
	ComposerDraft *ComposerDraft `json:"composer_draft,omitempty"`
}

// URLPreview 是一个链接预览挂点（entities.UrlPreviewHangPoint：url=1、
// preview_id=2、need_local_preview=3、is_lazy_load=4）及其预览实体投影。
// Title 来自 cmd 1310 PULL_MESSAGE_PREVIEWS 预览实体 locale_i18n_templates
// 标题模板（服务端按 HTTP locale 头本地化），空表示尚未拉取/服务端无标题，
// UI 回退显示 URL。
type URLPreview struct {
	URL       string `json:"url"`
	PreviewID string `json:"preview_id,omitempty"`
	Title     string `json:"title,omitempty"`
	// PreviewImageKey 是普通 IMAGE 组件（previewBody Image 组件的
	// ImageSetV2.image_key，与聊天图片同体系）；空表示未下发。
	PreviewImageKey string `json:"preview_image_key,omitempty"`
	// PreviewImageURL/SecretKey/SecretType/SecretNonce 是 DOC_IMAGE 组件
	// （云文档缩略图）的加密缩略图凭据：URL 为服务端缩略图地址（需登录
	// Cookie 与 locale/use-new-default-thumbnail 请求头），SecretType=2 为
	// AES-CBC（无 nonce 时 IV 取密文前 16 字节、密钥为 SHA-256(SecretKey)），
	// 0 为明文，1 为 AES-GCM。仅在本地持久化用于重渲染，不进入日志。
	PreviewImageURL         string `json:"preview_image_url,omitempty"`
	PreviewImageSecretKey   string `json:"preview_image_secret_key,omitempty"`
	PreviewImageSecretType  int32  `json:"preview_image_secret_type,omitempty"`
	PreviewImageSecretNonce string `json:"preview_image_secret_nonce,omitempty"`
	// PreviewImageAspectRatio 是 DOC_IMAGE 组件 style.aspect_ratio 的宽高比
	// （服务端百分数，178 → 1.78）；0 表示未下发。UI 按该比例显示固定
	// 预览窗并从顶部裁剪，避免云文档长图把消息流拉高。
	PreviewImageAspectRatio float32 `json:"preview_image_aspect_ratio,omitempty"`
	// FooterText 是卡片底行文本（previewBody Text 组件，服务端按 locale
	// 本地化，中文样本"你可编辑"）；空表示服务端未下发，底行不渲染。
	FooterText string `json:"footer_text,omitempty"`
	// Matched 仅内存使用（不持久化）：本次预览拉取是否命中服务端实体，
	// 供控制器决定是否登记防重（命中才登记，未命中留待下次重试）。
	Matched bool `json:"-"`
}

// Mention 是一个 @提及段：UserID 来自 AtProperty.UserId（用于成员资料查询
// 与资料卡打开），Text 是显示文本（"@名字"）。系统消息（迭代 015）复用该
// 结构承载可点击 CHATTER 变量：UserID 取 chatter ids[0]，Text 为变量显示
// 文本（无 "@" 前缀）。
type Mention struct {
	UserID string `json:"user_id"`
	Text   string `json:"text"`
}

// SystemEvent 是 SystemContent 九字段的完整投影（迭代 015，REA 实证）：
// message_template/contents/type/type_num/event/item_actions 逐字段透传，
// content_values/new_content_values/sys_content_values 三层按
// new_content_values > content_values > sys_content_values 取第一个非空层
// 合并进 Values（实证三层同构并存、内容一致；优先级是稳定规则非猜测，
// 三层不同时以更"新"字段名优先）。event 与 item_actions 语义未知不解释，
// 只透传保证不丢信息。
type SystemEvent struct {
	Template string                     `json:"template,omitempty"` // message_template=1（英文原文）
	Type     string                     `json:"type,omitempty"`     // type=3 枚举名（如 USER_INVITE_OTHERS_JOIN）
	TypeNum  int32                      `json:"type_num,omitempty"` // type_num=6（本地化主键）
	Contents map[string]string          `json:"contents,omitempty"` // contents=2 变量文本
	Event    []byte                     `json:"event,omitempty"`    // event=4 原始字节（透传不解释）
	Values   map[string]SystemValue     `json:"values,omitempty"`   // 三 values 层的合并视图
	Actions  map[int32]SystemItemAction `json:"actions,omitempty"`  // item_actions=9（样本为空，透传投影）
}

// SystemValue 是系统消息模板变量的结构化值：CHATTER 型携带 chatter id 列表
// 且实证 is_clickable=true，TEXT 型携带显示文本；USER 型（typeNum=208
// USER_LEAVE_CIRCLE 实证）携带用户 id 但无 is_clickable，不可点。
type SystemValue struct {
	Kind      string   `json:"kind,omitempty"` // CHATTER | TEXT | USER（枚举名）
	IDs       []string `json:"ids,omitempty"`  // CHATTER/USER 的 id 列表
	Text      string   `json:"text,omitempty"` // TEXT 的文本
	Clickable bool     `json:"clickable,omitempty"`
}

// SystemItemAction 是 item_actions 值的透传投影：实证样本为空 map，语义未知
// 不解释——只记录 oneof 分支名与原始编码字节，供后续真机复验。
type SystemItemAction struct {
	Kind string `json:"kind,omitempty"` // oneof 分支名（invite_at_chatters 等）
	Raw  []byte `json:"raw,omitempty"`  // 原始编码字节
}

// CardView 是 CARD 消息 CardContent 的三段渲染投影（迭代 016 C1，样本为
// captures/ui-iter015/carddump-full.txt 假勤机器人 20 条真实卡片）。颜色为
// 十六进制字符串直存（#RRGGBB；样式键缺失按缺失处理存空串，渲染层按
// theme 语义回退，不发明值）。json_card 在全部 20 条实证样本中均为空，卡片
// 内容实际承载于 card_header + richtext + actions，故不投影 json_card；
// 中文版需服务端 i18n 拉取（i18n_key 透传保留），本迭代渲染线上英文原文。
type CardView struct {
	Header  CardHeader   `json:"header"`
	Body    []Segment    `json:"body,omitempty"`
	Actions []CardAction `json:"actions,omitempty"`
	// I18NKey 来自 json_card_i18n_info.i18n_key（中文版服务端拉取键，透传
	// 保留）；LOCAL_I18N 样本无该字段，存空串。
	I18NKey string `json:"i18n_key,omitempty"`
	// CardVersion 来自 card_version（实证样本恒为 2）。
	CardVersion int32 `json:"card_version,omitempty"`
}

// CardHeader 是卡片横幅投影：标题与主题语义名（blue/green，实证取值）及
// 渐变两端色（亮色/暗色变体）与标题色。
type CardHeader struct {
	Title          string `json:"title,omitempty"`
	Theme          string `json:"theme,omitempty"`
	StartColor     string `json:"start_color,omitempty"`
	EndColor       string `json:"end_color,omitempty"`
	StartColorDark string `json:"start_color_dark,omitempty"`
	EndColorDark   string `json:"end_color_dark,omitempty"`
	TitleColor     string `json:"title_color,omitempty"`
}

// CardAction 是一个卡片按钮投影：Method 为 CardAction_Method 枚举名
// （实证取值 OPEN_URL），URL 取 open_url.url、为空回退 pc_url（桌面语义，
// dump 实证该样本 url 字段为空），Label 取 BUTTON 子 TEXT 元素文本
// （不在卡片数据时为空，渲染层按 open_url 主机名显示并已在上报侧记
// Error），Mode 为 ButtonProperty.mode（primary/default，决定按钮款式）。
type CardAction struct {
	Method string `json:"method,omitempty"`
	URL    string `json:"url,omitempty"`
	Label  string `json:"label,omitempty"`
	Mode   string `json:"mode,omitempty"`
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
