// Package model contains the headless presentation controller shared by the
// native desktop shell and deterministic integration tests.
package model

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/billgone/feicraft/internal/feishu"
	"github.com/billgone/feicraft/internal/logging"
	coremodel "github.com/billgone/feicraft/internal/model"
	"github.com/billgone/feicraft/internal/proto"
	"github.com/billgone/feicraft/internal/store"
)

const (
	initialStatus     = "Restoring session…"
	initialIdentity   = "Not signed in"
	initialTranscript = "Chat messages will appear here."
)

// Authenticator is the auth.Service surface used by the controller.
type Authenticator interface {
	Restore(context.Context) (coremodel.SessionData, error)
	Login(context.Context) (coremodel.SessionData, error)
	SignOut(context.Context) error
}

// Client is the protocol surface used by the controller. feishu.Client directly
// satisfies it; keeping this boundary narrow makes UI tests independent of I/O.
type Client interface {
	Run(context.Context) error
	Disconnect() error
	SendText(context.Context, string, string) (string, error)
	Messages() <-chan coremodel.Message
	State() coremodel.ConnectionState
	// PullChats 经 cmd 64 拉会话详情，用于解析会话列表显示名。
	PullChats(context.Context, []string) ([]coremodel.ChatInfo, error)
}

// ReadStateClient 是可选的已读上报能力；基础 Client 不强制实现。
type ReadStateClient interface {
	MarkReadPosition(context.Context, string, int32, []string) error
}

// ReadReceiptClient 是可选的对端已读回执能力（iter-010 cmd 41）；基础
// Client 不强制实现。
type ReadReceiptClient interface {
	ReadReceipts() <-chan coremodel.ReadReceipt
}

// ReactionClient 是可选回应能力；feishu.Client 直接满足。
type ReactionClient interface {
	PutReaction(context.Context, string) (int32, error)
	DeleteReaction(context.Context, string) (int32, error)
	PullReactions(context.Context, string) (coremodel.ReactionBatch, error)
	ReactionEvents() <-chan coremodel.ReactionEvent
}

// ReactionTypeClient 是可选的任意表情键回应能力（iter-024 M1，表情键与
// reaction_type 同命名空间）；feishu.Client 直接满足。仅实现 ReactionClient
// 的旧客户端只支持 OK 键。
type ReactionTypeClient interface {
	PutReactionType(context.Context, string, string) (int32, error)
	DeleteReactionType(context.Context, string, string) (int32, error)
	PullReactions(context.Context, string) (coremodel.ReactionBatch, error)
}

// ReactionPullClient 是回应列表拉取的窄接口；两种回应能力客户端均满足。
type ReactionPullClient interface {
	PullReactions(context.Context, string) (coremodel.ReactionBatch, error)
}

// ForwardClient 是可选逐条转发能力。
type ForwardClient interface {
	ForwardMessage(context.Context, string, []string, bool, string) (map[string]string, error)
}

// GroupChatCreator 是可选的未命名建群能力（iter-043 创建群组并转发）；
// 官方建群允许不传群名，feishu.Client 直接满足。
type GroupChatCreator interface {
	CreateUnnamedGroupChat(ctx context.Context, userIDs []string) (string, error)
}

// GroupPickerCreator 支持官方建群选择器的 CHAT/DEPT pick_entities。
type GroupPickerCreator interface {
	CreateGroupWithPicks(ctx context.Context, userIDs, chatIDs, departmentIDs []string) (string, error)
}

// P2PChatCreator 是可选的单聊创建能力（iter-043 转发弹窗搜索命中联系人时
// 先建单聊再转发）；feishu.Client 直接满足。
type P2PChatCreator interface {
	CreateP2PChatID(ctx context.Context, userID string) (string, error)
}

// ChatSettingClient 是可选的会话设置能力（iter-020 M1 免打扰，cmd 60）；
// feishu.Client 直接满足，基础 Client 不强制实现。
type ChatSettingClient interface {
	PatchChatSetting(ctx context.Context, chatID string, remind bool) (bool, error)
}

// ChatMuteAtAllClient 是可选的群"@所有人的消息不提示"能力（iter-020 M2，
// cmd 60 的 IS_MUTE_AT_ALL 变体）；feishu.Client 直接满足，基础 Client 不强制实现。
type ChatMuteAtAllClient interface {
	PatchChatMuteAtAll(ctx context.Context, chatID string, mute bool) (bool, error)
}

// SendTextWithOptionsClient 是可选引用发送能力。
type SendTextWithOptionsClient interface {
	SendTextWithOptions(context.Context, string, string, feishu.SendTextOptions) (string, error)
}

// ThreadForwardClient 是可选的详情页合并转发能力；单消息 ForwardClient 行为不变。
type ThreadForwardClient interface {
	ForwardMessages(context.Context, []string, []string, bool, string) (map[string]string, error)
}

// RecentForwardClient 是官方最近转发/最近访问 V2 能力（cmd 2498/2499）。
type RecentForwardClient interface {
	GetRecentTransmitTargetsV2(context.Context, int32) ([]feishu.RecentForwardTarget, error)
	GetRecentVisitTargetsV2(context.Context, int32) ([]feishu.RecentForwardTarget, error)
}

// RepliesClient 是可选的 cmd 2016 详情回复拉取能力。
type RepliesClient interface {
	GetReplies(context.Context, string) ([]coremodel.Message, error)
}

// ThreadCountClient 是可选的 cmd 6 threads 回复计数推送能力。
type ThreadCountClient interface {
	ThreadCountUpdates() <-chan proto.ThreadCountUpdate
}

// ReplyReference 是 composer 的引用摘要。
type ReplyReference struct {
	MessageID  string
	RootID     string
	SenderName string
	Text       string
	ThreadID   string
}

// ReactionView 是消息回应的展示投影。
type ReactionView struct {
	Type    string
	Emoji   string
	Count   int32
	Names   []string
	UserIDs []string
	Self    bool
}

// HistoryClient 是可选的控制器级历史能力，隐藏 protobuf 实体细节。
type HistoryClient interface {
	PullHistoryMessages(context.Context, string, []int32) ([]coremodel.Message, error)
}

// MessageStateClient 是可选的消息状态刷新能力（撤回/修正在服务端变更后的
// 窗口刷新，cmd 43 复用）；生产 feishu.Client 实现，旧测试替身缺省跳过。
type MessageStateClient interface {
	RefreshMessageStates(context.Context, string, []int32) ([]coremodel.Message, error)
}

// CatchupClient 是协议补收能力；与实时消息通道独立，不阻塞 WS 读循环。
type CatchupClient interface {
	CatchUp(context.Context, feishu.CatchUpInput, feishu.CatchupOptions) (*feishu.CatchUpResult, error)
}

// ChattersClient 是可选的成员资料能力（cmd 46）；控制器在补收批量入库后
// 用它解析群消息发送者名（R3）。方法名与 feishu.Client 的
// PullChattersByIds 对齐，生产客户端无需适配；基础 Client 不强制实现。
type ChattersClient interface {
	PullChattersByIds(context.Context, []string) ([]feishu.Profile, error)
}

// FlagsClient 是可选的标记列表能力（cmd 2484 GET_FLAGS）；分组面板「标记」
// 计数与过滤的数据源。基础 Client 不强制实现（mock/旧客户端缺省 0）。
type FlagsClient interface {
	PullFlags(context.Context) (feishu.FlagSummary, error)
}

// ControllerConfig accepts explicit adapters. NewServiceController supplies the
// production auth and protocol clients used by the desktop application.
type ControllerConfig struct {
	Authenticator Authenticator
	NewClient     func(coremodel.SessionData) (Client, error)
	// Logger 可注入应用日志器；nil 使用默认 controller 组件日志。
	Logger   *slog.Logger
	OnChange func(State)
	// Store 为可选持久化边界；nil 保留原有的纯内存展示行为。
	Store store.MessageStore
	// OnNewMessage 只在实时消息成功提交且状态更新后调用；历史、补收与发送回显不触发。
	OnNewMessage func(coremodel.Message)
	// Catchup 控制断线补收预算；零值使用协议层默认值。
	Catchup feishu.CatchupOptions
}

// State is an immutable, safe-to-display snapshot. It never contains cookies,
// tickets, endpoint URLs, or other credentials.
type State struct {
	Status        string
	Identity      string
	SelfAvatarURL string
	SelfAvatarKey string
	Transcript    string
	Draft         string
	DraftModel    coremodel.ComposerDraft
	Busy          bool
	SignedIn      bool
	Connection    coremodel.ConnectionState
	ActiveChatID  string
	// CanLoadEarlier 表示活动会话缓存中存在更早 position 可供加载。
	CanLoadEarlier bool
	// ActivePeerReadPosition 是活动会话的对端已读水位（iter-010，cmd 41
	// 回执推进）；ActivePeerReadKnown=false 表示无回执证据（无游标也无
	// 回执），渲染层保守按已读处理（离线/未同步不回退）。
	ActivePeerReadPosition int32
	ActivePeerReadKnown    bool
	// Chats 是会话列表快照（按最近活动排序），供原生聊天列表栏渲染。
	Chats []ChatEntry
	// FlagCount 是服务端标记（收藏/旗标，cmd 2484 GET_FLAGS）条目总数，
	// 供分组面板「标记」计数渲染（iter-023）。
	FlagCount int
	// ActiveReactions 按消息 ID 派生回应 pill；ActionStatus/ActionBusy 反馈动作结果。
	ActiveReactions map[string][]ReactionView
	ActionStatus    string
	ActionBusy      map[string]bool
	// FlaggedMessages/PinnedMessages/PinInfos/StickyPins/Translations/RemovedMessages
	// 是 iter-044 消息菜单动作的只读投影；键均为消息 ID。
	FlaggedMessages map[string]bool
	PinnedMessages  map[string]string
	PinInfos        map[string]MessagePinInfo
	StickyPins      map[string]bool
	Translations    map[string]MessageTranslation
	RemovedMessages map[string]bool
	ActiveReply     *ReplyReference
	// ActiveReplyDrafts 按消息 ID 标记存在非空回复草稿，供工具条 badge。
	ActiveReplyDrafts map[string]bool
	// ActiveThread 是右侧回复详情页快照（iter-025）；nil 表示未打开。
	ActiveThread *ThreadDetailState
}

// ChatEntry 是会话列表里一行会话的展示快照。Name 未解析前回退显示会话 id。
type ChatEntry struct {
	ID          string
	Name        string
	LastMessage string
	Unread      int
	Active      bool
	// AtMe 表示最后一条消息是否 @ 我（供列表 @ 徽标）。
	AtMe bool
	// LastActive 是最近一条已知消息的时间（派生展示字段，供列表右上时间）。
	LastActive time.Time
	// MemberCount 是群成员数（派生展示字段，cmd 64 解析后填充；0 表示未知）。
	MemberCount int32
	// ChatType 是会话形态投影（iter-017：0 未知/1 单聊/2 群组/3 话题群），
	// 取自登记项的权威 rec.chatType（cmd 64 修正链路），供分组面板按形态过滤。
	ChatType int32
	// Muted/Bot/AllMembers 是行徽标的派生展示字段（iter-009 M5 已接线）：
	// Muted 来自 cmd 64 IsRemind=false（缺省 true=非静音）；Bot 仅 P2P 机器人
	// 单聊置位（官方群聊行即使含机器人成员也不显示机器人徽标，2026-12-26
	// 官方窗口对照）；AllMembers 按固化形状取 cmd 64 GroupType[TENANT]。
	Muted      bool
	Bot        bool
	AllMembers bool
	// MuteAtAll 是群"@所有人的消息不提示"开关的列表投影（iter-020 M2）：
	// 内存派生（chatRecord.muteAtAll，不落库），默认 false，重启不恢复。
	MuteAtAll bool
	// PreviewSender 是预览发送者前缀（iter-009 #3，AC-4）；空表示不加前缀
	// （P2P、系统消息、无发送者）。LastMessage 保持原文，前缀由渲染层拼装。
	PreviewSender string
	// PreviewSelfSent 表示尾条为自己发送（iter-009 #4，AC-5 绿勾显示条件）。
	// 渲染层按它在预览行首绘勾。
	PreviewSelfSent bool
	// Flagged 表示该会话被服务端标记（cmd 2484 的 feed 级标记或会话内
	// 消息级标记命中），供分组面板「标记」过滤（iter-023）。
	Flagged bool
	// PreviewRead 是已读态派生槽位（iter-010 判据）：P2P 下取"未知水位保守
	// 已读，或尾条自己 position ≤ 对端已读水位（cursors kind=peer_read）"；
	// 非 P2P 保持恒已读现状。槽位结构沿用 iter-009，判据修正依据
	// docs/research/iter-010-read-receipt-protocol.md §3（chat.read_position
	// 是我方水位，不能作对端回执判据）。
	PreviewRead bool
}

// maxChatLogLines 限制每个会话默认保留的展示行与消息记录条数，避免长会话在
// 内存里无限增长。
const maxChatLogLines = 200

// maxChatWindowLines 是用户加载更早消息后的驻留硬上限；即使本地库很大，
// 单个活动会话也不得无限扩大内存窗口。
const maxChatWindowLines = 1000

// inactiveChatLogLines 是非活动会话在内存中保留的消息条数：其余从 SQLite
// 按需重载（2026-12-30 内存优化，避免上百会话各常驻 200 条）。
const inactiveChatLogLines = 20

// maxInactiveChatWindows 是最近访问并保留 20 条窗口的非活动会话数量；
// 更老会话仍保留列表元数据，但清空 log/lines，选中时从 SQLite 重载。
const maxInactiveChatWindows = 5

// cursorKindPeerRead 是对端已读水位的持久化游标 kind（iter-010）：复用
// cursors 表（零 schema 改动），只前进不回退；对端已读证据见
// docs/research/iter-010-read-receipt-protocol.md §3。
const cursorKindPeerRead = "peer_read"

// chatRecord 是一个会话在控制器内的登记项：展示名（未解析前回退会话 id）、
// 展示行、收到的消息记录（含元数据）、未读数与末条 @我 标记。
type chatRecord struct {
	chatID      string
	name        string
	lines       []string
	log         []coremodel.Message
	lastMessage string
	unread      int
	atMe        bool
	chatType    coremodel.ChatType
	// tailSenderID/tailSenderName/tailKind 是尾条消息的预览派生输入
	// （#3 前缀 / #4 绿勾），由 noteChatTailLocked 在 lastMessage 赋值点
	// 统一记录，chatPreview 按当前解析缓存派生；不落库。
	tailSenderID   string
	tailSenderName string
	tailKind       coremodel.MessageKind
	// tailSelfPosition 是尾条为自己发送时该消息的 position（iter-010 预览
	// 已读判据输入）；尾条非自己发送时保持 0。同样由 noteChatTailLocked
	// 统一记录，不落库。
	tailSelfPosition int32
	// peerRead/peerReadKnown 是对端已读水位（iter-010，单调不减）：cmd 41
	// 回执前移，会话登记时从 cursors(kind=peer_read) 恢复；Known=false 表示
	// 从未收到回执且无游标，渲染保守按已读。随会话注册表重置清空。
	peerRead      int32
	peerReadKnown bool
	// memberCount 是 cmd 64 解析出的群成员数（派生展示字段）。
	memberCount int32
	// rankTime 是服务端 feed 排序键（iter-023 会话列表排序，官方
	// sortListItem 按 rankTime 降序；补收发现的会话从 FeedCard.rank_time
	// 写入）。0 表示本代尚未取得 rankTime，排序回退尾条时间。
	rankTime int64
	// bot/allMembers/muted 是行徽标的协议接线状态（iter-009 M5）：bot 由
	// cmd 46 资料 Type==BOT 派生（成员入库与 P2P 对端链路时单向置位）；
	// allMembers/muted 由 cmd 64 会话概要透传（GroupType[TENANT] 固化形状 /
	// IsRemind=false）。派生字段不落库，会话注册表重置时随项清空。
	bot        bool
	allMembers bool
	muted      bool
	// muteAtAll 是群"@所有人的消息不提示"开关（iter-020 M2，cmd 60
	// is_mute_at_all）：内存派生，不落库，会话注册表重置时随项清空，
	// 重启不恢复（权威恢复依赖后续 cmd 62 会话设置拉取，本轮默认 false）。
	muteAtAll bool
	// badgesGen 记录已应用 cmd 64 概要/徽标的 generation（D1 修复）：重启后
	// 持久化名预填 resolvedNames 时，名字“已解析”不再豁免本轮 cmd 64——
	// resolveChatNamesBatch 的 pending 判定以“badgesGen >= generation”为准，
	// 保证连接补收完成后对全部注册会话补跑一次概要拉取，徽标派生与观察日志
	// 不因名字已解析而被跳过。随会话注册表重置清空。
	badgesGen uint64
	// hasEarlier 表示数据库中存在当前显示窗口之前的游标。
	hasEarlier bool
	// historyBefore 是独立于展示窗口的数据库分页游标，避免满 200 条时重复取同一页。
	historyBefore int64
	// windowLimit 是本会话的显示窗口上限。默认 200；用户加载更早消息后
	// 向上增长（锚点在最新一端），实时消息按该上限滑动裁剪。
	windowLimit int
	// lastActive 独立保存尾条时间，清空 log/lines 后仍用于会话列表排序。
	lastActive time.Time
	// trimmed 表示内存窗口已裁剪为 inactiveChatLogLines，激活时需从
	// SQLite 重载完整显示窗口（2026-12-30 内存优化）。
	trimmed bool
	// sentIDs 在无存储兼容模式下抑制发送回显。
	sentIDs map[string]struct{}
}

// limit 返回本会话当前生效的显示窗口上限；零值回退默认 200。
func (r *chatRecord) limit() int {
	if r.windowLimit <= 0 {
		return maxChatLogLines
	}
	if r.windowLimit > maxChatWindowLines {
		return maxChatWindowLines
	}
	return r.windowLimit
}

// activeWindowLimitLocked 返回会话在内存中应保留的窗口：活动会话用用户
// 窗口（默认 200），非活动会话在有存储时压到 inactiveChatLogLines。
func (c *Controller) activeWindowLimitLocked(rec *chatRecord, chatID string) int {
	limit := rec.limit()
	if c.store != nil && c.state.ActiveChatID != chatID && limit > inactiveChatLogLines {
		return inactiveChatLogLines
	}
	return limit
}

// trimInactiveChatLocked 把切出会话的内存窗口裁到 inactiveChatLogLines，
// 标记 trimmed 以便再次激活时从库重载。调用方持有 c.mu。
func (c *Controller) trimInactiveChatLocked(rec *chatRecord, accountID string) {
	if c.store == nil || rec == nil {
		return
	}
	limit := rec.limit()
	if limit > inactiveChatLogLines {
		limit = inactiveChatLogLines
	}
	if len(rec.log) <= limit {
		if rec.lastActive.IsZero() {
			rec.lastActive = chatLastActive(rec.log)
		}
		return
	}
	dropped := append([]coremodel.Message(nil), rec.log[:len(rec.log)-limit]...)
	rec.log = append([]coremodel.Message(nil), rec.log[len(rec.log)-limit:]...)
	rec.trimmed = true
	rec.hasEarlier = true
	if rec.lastActive.IsZero() {
		rec.lastActive = chatLastActive(rec.log)
	}
	for _, message := range dropped {
		c.dropMessageCachesLocked(rec.chatID, message.ID)
	}
	c.rebuildChatLinesLocked(rec, accountID)
}

// Controller serializes session and presentation transitions. Network work runs
// outside its mutex, and notifications are delivered after state is committed.
type Controller struct {
	auth         Authenticator
	factory      func(coremodel.SessionData) (Client, error)
	logger       *slog.Logger
	onChange     func(State)
	store        store.MessageStore
	onNewMessage func(coremodel.Message)
	catchup      feishu.CatchupOptions

	ctx       context.Context
	cancel    context.CancelFunc
	runCtx    context.Context
	runCancel context.CancelFunc

	catchupCancel context.CancelFunc
	catchupClient Client
	catchupWG     sync.WaitGroup
	downAt        time.Time

	mu         sync.Mutex
	state      State
	session    coremodel.SessionData
	client     Client
	closed     bool
	connecting bool
	accountID  string
	generation uint64
	// chats 是会话注册表；chatOrder 按最近活动排序（索引 0 最新）。
	chats             map[string]*chatRecord
	chatOrder         []string
	inactiveWindowLRU []string
	resolvedNames     map[string]string
	resolvedProfiles  map[string]feishu.Profile
	resolving         map[string]bool
	// namesBatchGeneration 记录已完成批量名解析触发的 generation，保证每轮
	// 连接（R1）最多触发一轮批量解析。
	namesBatchGeneration uint64
	// memberAttempts 记录已成功尝试过 cmd 46 的成员 id（含空名缓存：注销
	// 或不可见用户），避免重复请求；失败批次由 resolveMemberNames 移除，
	// 允许下一个触发点（再次选中、下一轮补收）重试（F1）。随会话注册表
	// 重置清空。
	memberAttempts map[string]struct{}
	// mentionBackfillAttempts 记录本代内已完成提及回填尝试的消息（M4a，
	// key: chatID+"/"+messageID），语义同 memberAttempts：cmd 43 失败不登记，
	// 保留下次触发重试；随会话注册表重置清空。
	mentionBackfillAttempts map[string]struct{}
	// profileFailures 记录资料卡显式失败态（迭代 014 M1）：EnsureProfile
	// 解析失败或无解析能力时置位，ProfileFailure 供资料卡渲染可见错误态。
	// 禁止静默兜底（AGENTS.md #19）：解析失败不得伪装成"查不到资料"。
	profileFailures map[string]bool
	consuming       map[Client]struct{}
	// reactionBusy/forwardBusy/muteBusy/muteAtAllBusy 按消息或会话 ID 共享
	// 单飞；reactionUpdateMu 串行化落库与提交。muteBusy 是免打扰切换单飞
	// （iter-020 M1）；muteAtAllBusy 是"@所有人"免打扰切换单飞（iter-020 M2）。
	reactionBusy  map[string]bool
	forwardBusy   map[string]bool
	muteBusy      map[string]bool
	muteAtAllBusy map[string]bool
	// messageMenuBusy 与 State.ActionBusy 使用同一 action:<id> 键，覆盖
	// flag/pin/stickyPin/copyLink/translate/delete/deriveToDoc/pinInfo。
	messageMenuBusy      map[string]bool
	reactionUpdateMu     sync.Mutex
	selfReactionVersions map[string]int64
	// emojiKeys 是 UI 注入的默认表情占位名→官方 EMOTION key 映射。
	// 控制器不依赖 app 的雪碧图资源，避免 model→app 反向依赖。
	emojiKeys map[string]string
	// flagCount/flaggedChats 是 cmd 2484 标记列表的内存投影（不落库，重启
	// 后连接时重拉）：条目总数与命中的会话 id 集。
	flagCount    int
	flaggedChats map[string]bool
	// 消息菜单动作投影（iter-044）。除 RemovedMessages 由 SQLite tombstone
	// 持久化外，其余为当前账号会话内的内存状态，切账号时清空。
	flaggedMessages map[string]bool
	pinnedMessages  map[string]string
	pinChats        map[string]string
	pinInfos        map[string]MessagePinInfo
	stickyPins      map[string]bool
	translations    map[string]MessageTranslation
	removedMessages map[string]bool
	// urlPreviewAttempts/urlPreviewInFlight 是链接预览实体拉取（cmd 1310/1329，
	// iter-023 方案 C）的防重与在途标记：attempts 键 chatID/messageID/url，
	// 成功后登记（失败可重试）；in-flight 按会话防并发。不落库，重连后重拉。
	urlPreviewAttempts map[string]struct{}
	urlPreviewInFlight map[string]bool
	// drafts 是 per-chat 可见文本草稿；draftModels 等保存 WYSIWYG 属性。
	// 切出会话收起、切入恢复、发送成功清空；仅内存，不改 store schema。
	drafts            map[string]string
	draftModels       map[string]coremodel.ComposerDraft
	replyDrafts       map[string]string
	replyDraftModels  map[string]coremodel.ComposerDraft
	threadDrafts      map[string]string
	threadDraftModels map[string]coremodel.ComposerDraft
	draftRevision     uint64
	// imageDrafts 按完整 composer source 隔离内存图片草稿；imageRevision
	// 防止发送中的旧结果清掉用户刚插入的新图片。
	imageDrafts   map[string]coremodel.ComposerImage
	imageRevision uint64
	// replies 是 per-chat 引用回复条（2026-12-29 用户指令，与草稿同一
	// 模式）：引用/取消/发送只作用于活动会话，切换时随会话收起与恢复。
	replies map[string]*ReplyReference
	// profileGen 记录每个用户资料最近一次经 cmd 46 拉取的 generation。
	// hydrate 预填的缓存资料未含 alias/another_name 等显示名字段，连接后
	// 每代对单聊对端补拉一次 cmd 46 以按官方优先级刷新会话名（iter-023）。
	profileGen map[string]uint64
	// stateRefreshGen 记录会话窗口消息状态刷新最近完成的 generation，
	// 避免每次点开会话重复拉取；新代际/重连后在 resetChatsLocked 清空。
	stateRefreshGen map[string]uint64
	// messageRefreshInFlight 按会话合并状态刷新与提及/卡片回填，避免生产
	// Client 同时实现两个接口时重复拉取同一批 cmd43 positions。
	messageRefreshInFlight map[string]messageRefreshFlight
	// threadViewGeneration 隔离打开/关闭/重试详情后的迟到响应。
	threadViewGeneration uint64
	// 辅助缓存 FIFO 顺序用于硬上限淘汰；批次内同时到达的键无先后意义。
	resolvedNameOrder    []string
	resolvedProfileOrder []string
	memberAttemptOrder   []string
	profileFailureOrder  []string
	profileGenOrder      []string
	stateRefreshOrder    []string
}

func NewController(cfg ControllerConfig) *Controller {
	ctx, cancel := context.WithCancel(context.Background())
	if cfg.Logger == nil {
		cfg.Logger = logging.Component("controller")
	}
	c := &Controller{
		auth: cfg.Authenticator, factory: cfg.NewClient, logger: cfg.Logger, onChange: cfg.OnChange,
		store: cfg.Store, onNewMessage: cfg.OnNewMessage, catchup: cfg.Catchup,
		ctx: ctx, cancel: cancel,
		state: State{Status: initialStatus, Identity: initialIdentity, Transcript: initialTranscript, Connection: coremodel.Disconnected,
			ActiveReactions: map[string][]ReactionView{}, ActionBusy: map[string]bool{}, ActiveReplyDrafts: map[string]bool{},
			FlaggedMessages: map[string]bool{}, PinnedMessages: map[string]string{}, PinInfos: map[string]MessagePinInfo{}, StickyPins: map[string]bool{},
			Translations: map[string]MessageTranslation{}, RemovedMessages: map[string]bool{}},
		chats:                   map[string]*chatRecord{},
		resolvedNames:           map[string]string{},
		resolvedProfiles:        map[string]feishu.Profile{},
		resolving:               map[string]bool{},
		memberAttempts:          map[string]struct{}{},
		mentionBackfillAttempts: map[string]struct{}{},
		profileFailures:         map[string]bool{},
		consuming:               map[Client]struct{}{},
		reactionBusy:            map[string]bool{},
		forwardBusy:             map[string]bool{},
		muteBusy:                map[string]bool{},
		muteAtAllBusy:           map[string]bool{},
		messageMenuBusy:         map[string]bool{},
		selfReactionVersions:    map[string]int64{},
		flaggedChats:            map[string]bool{},
		flaggedMessages:         map[string]bool{},
		pinnedMessages:          map[string]string{},
		pinChats:                map[string]string{},
		pinInfos:                map[string]MessagePinInfo{},
		stickyPins:              map[string]bool{},
		translations:            map[string]MessageTranslation{},
		removedMessages:         map[string]bool{},
		profileGen:              map[string]uint64{},
		stateRefreshGen:         map[string]uint64{},
		messageRefreshInFlight:  map[string]messageRefreshFlight{},
		urlPreviewAttempts:      map[string]struct{}{},
		urlPreviewInFlight:      map[string]bool{},
		drafts:                  map[string]string{},
		draftModels:             map[string]coremodel.ComposerDraft{},
		replyDrafts:             map[string]string{},
		replyDraftModels:        map[string]coremodel.ComposerDraft{},
		threadDrafts:            map[string]string{},
		threadDraftModels:       map[string]coremodel.ComposerDraft{},
		imageDrafts:             map[string]coremodel.ComposerImage{},
		replies:                 map[string]*ReplyReference{},
	}
	// 迭代 014 M5：inner_text 与元素树拼接不一致时上报 Error 日志（树权威，
	// 禁止静默取一，AGENTS.md 第 19 条）。真实报文两者必并存（proto2 双
	// required），该分歧是协议观察信号而非正常路径。
	proto.RichTextDivergence = func(inner, tree string) {
		c.logger.Error("富文本 inner_text 与元素树拼接不一致", "inner_text", inner, "tree", tree)
	}
	// 迭代 015：系统消息模板变量缺失（Contents 与 Values 均无该变量）时
	// {var} 原样保留并记 Error 日志（AGENTS.md #19，禁静默兜底）。
	proto.SystemTemplateVarsMissing = func(template string, missing []string) {
		c.logger.Error("系统消息模板变量缺失", "template", template, "missing_vars", strings.Join(missing, ","))
	}
	return c
}

// State returns the current presentation snapshot.
func (c *Controller) State() State {
	c.mu.Lock()
	defer c.mu.Unlock()
	return cloneActionState(c.state)
}

// SetNewMessageHandler 追加实时事件观察者，保留构造时配置的回调。
func (c *Controller) SetNewMessageHandler(handler func(coremodel.Message)) {
	if handler == nil {
		return
	}
	c.mu.Lock()
	previous := c.onNewMessage
	c.onNewMessage = func(message coremodel.Message) {
		handler(message)
		if previous != nil {
			previous(message)
		}
	}
	c.mu.Unlock()
}

// AccountID 返回当前本地非秘密账号键，供通知与资料缓存隔离使用。
func (c *Controller) AccountID() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.accountID
}

// SetChangeListener installs the native shell's notification callback.
func (c *Controller) SetChangeListener(listener func(State)) {
	c.mu.Lock()
	c.onChange = listener
	c.mu.Unlock()
}

// SmokeTest validates the controller without authentication or network access.
func (c *Controller) SmokeTest() error {
	if c == nil {
		return fmt.Errorf("application state is not initialized")
	}
	c.update(func(s *State) {
		prefix := ""
		if s.Transcript != initialTranscript {
			prefix = s.Transcript + "\n"
		}
		s.Transcript = prefix + "You: smoke"
		s.Draft = ""
		s.DraftModel = coremodel.ComposerDraft{}
	})
	return nil
}
