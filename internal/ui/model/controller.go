// Package model contains the headless presentation controller shared by the
// native desktop shell and deterministic integration tests.
package model

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"reflect"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/qiangyt/FeiCraft/internal/auth"
	"github.com/qiangyt/FeiCraft/internal/feishu"
	"github.com/qiangyt/FeiCraft/internal/logging"
	coremodel "github.com/qiangyt/FeiCraft/internal/model"
	pbentities "github.com/qiangyt/FeiCraft/internal/pb/entities/entities"
	"github.com/qiangyt/FeiCraft/internal/proto"
	"github.com/qiangyt/FeiCraft/internal/store"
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

// maxChatLogLines 限制每个会话保留的展示行与消息记录条数，避免长会话在
// 内存里无限增长。
const maxChatLogLines = 200

// inactiveChatLogLines 是非活动会话在内存中保留的消息条数：其余从 SQLite
// 按需重载（2026-12-30 内存优化，避免上百会话各常驻 200 条）。
const inactiveChatLogLines = 20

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
		return
	}
	rec.log = append([]coremodel.Message(nil), rec.log[len(rec.log)-limit:]...)
	rec.trimmed = true
	rec.hasEarlier = true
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
	chats            map[string]*chatRecord
	chatOrder        []string
	resolvedNames    map[string]string
	resolvedProfiles map[string]feishu.Profile
	resolving        map[string]bool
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
	reactionBusy         map[string]bool
	forwardBusy          map[string]bool
	muteBusy             map[string]bool
	muteAtAllBusy        map[string]bool
	reactionUpdateMu     sync.Mutex
	selfReactionVersions map[string]int64
	// emojiKeys 是 UI 注入的默认表情占位名→官方 EMOTION key 映射。
	// 控制器不依赖 app 的雪碧图资源，避免 model→app 反向依赖。
	emojiKeys map[string]string
	// flagCount/flaggedChats 是 cmd 2484 标记列表的内存投影（不落库，重启
	// 后连接时重拉）：条目总数与命中的会话 id 集。
	flagCount    int
	flaggedChats map[string]bool
	// urlPreviewAttempts/urlPreviewInFlight 是链接预览实体拉取（cmd 1310/1329，
	// iter-023 方案 C）的防重与在途标记：attempts 键 chatID/messageID/url，
	// 成功后登记（失败可重试）；in-flight 按会话防并发。不落库，重连后重拉。
	urlPreviewAttempts map[string]struct{}
	urlPreviewInFlight map[string]bool
	// drafts 是 per-chat 输入框草稿（iter-023，2026-12-29 官方
	// handleUpdatePostDraft 以 chatId 为键实证）：切出会话收起当前草稿，
	// 切入会话恢复其草稿，发送成功清空该会话草稿。仅内存（store schema
	// 禁改，跨重启草稿持久化留待 schema 变更时一并设计）。
	drafts map[string]string
	// replyDrafts/threadDrafts 分别按 chatID/messageID 与 chatID/rootID 隔离，
	// 不写入 store schema；重启后的持久化沿用主草稿的内存边界。
	replyDrafts  map[string]string
	threadDrafts map[string]string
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
			ActiveReactions: map[string][]ReactionView{}, ActionBusy: map[string]bool{}, ActiveReplyDrafts: map[string]bool{}},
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
		selfReactionVersions:    map[string]int64{},
		flaggedChats:            map[string]bool{},
		profileGen:              map[string]uint64{},
		stateRefreshGen:         map[string]uint64{},
		urlPreviewAttempts:      map[string]struct{}{},
		urlPreviewInFlight:      map[string]bool{},
		drafts:                  map[string]string{},
		replyDrafts:             map[string]string{},
		threadDrafts:            map[string]string{},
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

// NewServiceController constructs the completed auth and Feishu clients. HTTP,
// Dial, and other options are injection points for deterministic local gateways.
func NewServiceController(authOptions auth.Options, clientOptions feishu.Options) (*Controller, error) {
	service, err := auth.New(authOptions)
	if err != nil {
		return nil, err
	}
	if clientOptions.Tickets == nil {
		clientOptions.Tickets = service
	}
	if clientOptions.HTTP == nil {
		clientOptions.HTTP = authOptions.HTTP
	}
	var controller *Controller
	controller = NewController(ControllerConfig{
		Authenticator: service,
		NewClient: func(session coremodel.SessionData) (Client, error) {
			options := clientOptions
			options.Session = session
			var client *feishu.Client
			var err error
			options.OnConnected = func() { controller.ConnectionReady(client) }
			client, err = feishu.New(options)
			if err != nil {
				return nil, err
			}
			return client, nil
		},
	})
	return controller, nil
}

// State returns the current presentation snapshot.
func (c *Controller) State() State {
	c.mu.Lock()
	defer c.mu.Unlock()
	return cloneActionState(c.state)
}

// cloneActionState 深拷贝动作投影，避免 UI 与后台消费者共享 map/slice/指针。
func cloneActionState(state State) State {
	sourceReactions := state.ActiveReactions
	state.ActiveReactions = make(map[string][]ReactionView, len(sourceReactions))
	for id, views := range sourceReactions {
		copied := make([]ReactionView, len(views))
		for i, view := range views {
			view.Names = append([]string(nil), view.Names...)
			view.UserIDs = append([]string(nil), view.UserIDs...)
			copied[i] = view
		}
		state.ActiveReactions[id] = copied
	}
	sourceActionBusy := state.ActionBusy
	state.ActionBusy = make(map[string]bool, len(sourceActionBusy))
	for key, busy := range sourceActionBusy {
		state.ActionBusy[key] = busy
	}
	if state.ActiveReply != nil {
		reply := *state.ActiveReply
		state.ActiveReply = &reply
	}
	sourceReplyDrafts := state.ActiveReplyDrafts
	state.ActiveReplyDrafts = make(map[string]bool, len(sourceReplyDrafts))
	for id, present := range sourceReplyDrafts {
		state.ActiveReplyDrafts[id] = present
	}
	if state.ActiveThread != nil {
		thread := *state.ActiveThread
		if thread.Root != nil {
			root := *thread.Root
			thread.Root = &root
		}
		thread.Replies = append([]coremodel.Message(nil), thread.Replies...)
		state.ActiveThread = &thread
	}
	return state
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

func (c *Controller) changed() {
	c.mu.Lock()
	state, listener := cloneActionState(c.state), c.onChange
	c.mu.Unlock()
	if listener != nil {
		listener(state)
	}
}

func (c *Controller) update(change func(*State)) {
	c.mu.Lock()
	change(&c.state)
	c.commitLocked()
	c.mu.Unlock()
	c.changed()
}

// commitLocked 把会话注册表投影进 State.Chats，并刷新活动会话的对端已读
// 水位快照（iter-010）。排序键统一为会话最近消息时间（R2）：最新在上；
// 无消息时间戳的会话保持注册表相对顺序（稳定排序），纯本地行为（选中、
// 已读）不改变顺序。
func (c *Controller) commitLocked() {
	accountID := c.accountID
	// iter-010：活动会话的对端已读水位随每次状态提交刷新；无登记或无活动
	// 会话时保持未知（渲染保守按已读）。
	if rec, ok := c.chats[c.state.ActiveChatID]; ok {
		c.state.ActivePeerReadPosition = rec.peerRead
		c.state.ActivePeerReadKnown = rec.peerReadKnown
	} else {
		c.state.ActivePeerReadPosition = 0
		c.state.ActivePeerReadKnown = false
	}
	c.state.ActiveReactions = map[string][]ReactionView{}
	c.state.ActiveReplyDrafts = map[string]bool{}
	for key, text := range c.replyDrafts {
		if text == "" {
			continue
		}
		chatID, messageID, ok := strings.Cut(key, "/")
		if ok && chatID == c.state.ActiveChatID && messageID != "" {
			c.state.ActiveReplyDrafts[messageID] = true
		}
	}
	c.syncActiveThreadLocked()
	if rec, ok := c.chats[c.state.ActiveChatID]; ok {
		for _, message := range rec.log {
			c.state.ActiveReactions[message.ID] = c.reactionViewsLocked(message)
		}
	}
	type rankedEntry struct {
		entry ChatEntry
		rank  int64
	}
	ranked := make([]rankedEntry, 0, len(c.chatOrder))
	for _, id := range c.chatOrder {
		rec, ok := c.chats[id]
		if !ok {
			continue
		}
		preview := c.chatPreview(rec, accountID)
		// 机器人徽标只属于机器人单聊（P2P）。官方群聊行即使含机器人成员
		// （如华瑞知识库poc 含智能纪要助手、方舟群含答疑助手）或旧系统
		// 发送者也不显示该徽标（2026-12-26 官方窗口对照）。
		entryBot := rec.bot && rec.chatType == coremodel.ChatTypeP2P
		ranked = append(ranked, rankedEntry{rank: rec.rankTime, entry: ChatEntry{ID: id, Name: rec.name, LastMessage: rec.lastMessage,
			Unread: rec.unread, Active: id == c.state.ActiveChatID, AtMe: rec.atMe,
			LastActive: chatLastActive(rec.log), MemberCount: rec.memberCount,
			ChatType: int32(rec.chatType), Flagged: c.flaggedChats[id],
			Bot: entryBot, AllMembers: rec.allMembers, Muted: rec.muted, MuteAtAll: rec.muteAtAll,
			PreviewSender: preview.sender, PreviewSelfSent: preview.selfSent, PreviewRead: preview.read}})
	}
	// 排序（iter-023 会话列表保真）：优先 rankTime 降序（官方 feed 默认
	// 消息过滤按 rankTime 排序），同 rank 或均未取得 rankTime 时回退尾条
	// 最近消息时间（保持既有行为与零时间戳稳定序）。
	sort.SliceStable(ranked, func(i, j int) bool {
		if ranked[i].rank != ranked[j].rank {
			return ranked[i].rank > ranked[j].rank
		}
		return ranked[i].entry.LastActive.After(ranked[j].entry.LastActive)
	})
	entries := make([]ChatEntry, 0, len(ranked))
	for _, item := range ranked {
		entries = append(entries, item.entry)
	}
	c.state.Chats = entries
	c.state.FlagCount = c.flagCount
}

// noteChatTailLocked 记录尾条消息及其预览派生输入。lastMessage 赋值的 4 处
// 路径（补收/实时/发送/持久化恢复）统一走它，避免四处重复规则；预览字段由
// commitLocked 统一派生，发送者名在尾条之后解析成功也随帧刷新。accountID
// 供尾条自己 position 派生（iter-010：tailSelfPosition，预览已读判据输入）。
// 调用方必须持有 c.mu。
func (c *Controller) noteChatTailLocked(rec *chatRecord, last coremodel.Message, accountID string) {
	rec.lastMessage = chatTailPreviewText(last)
	rec.tailSenderID = last.SenderID
	rec.tailSenderName = last.SenderName
	rec.tailKind = last.Kind
	rec.tailSelfPosition = 0
	if accountID != "" && last.SenderID == accountID {
		rec.tailSelfPosition = last.Position
	}
}

// bumpChatRankLocked 在收到实时新消息（或发送成功）后把会话 rankTime 提升
// 到当前最大 rankTime+1，复刻服务端随新消息下发新 rankTime 后会话置顶的
// 官方行为（rankTime 降序排序）。本代未取得 rankTime（<=0）时不做提升，
// 排序继续回退尾条时间。调用方必须持有 c.mu。
func (c *Controller) bumpChatRankLocked(rec *chatRecord) {
	if rec == nil || rec.rankTime <= 0 {
		return
	}
	var maxRank int64
	for _, other := range c.chats {
		if other.rankTime > maxRank {
			maxRank = other.rankTime
		}
	}
	rec.rankTime = maxRank + 1
}

// tailNeedsBackfill 判断尾条是否是旧占位形态（缺投影需经 cmd 43 回填）：
// 卡片占位且无 Card、文件占位且无文件名、系统/图片占位且 Kind 未投影。
// 用于连接补收后自动回填会话列表预览（官方列表直接显示卡片摘要/文件名）。
func tailNeedsBackfill(tail coremodel.Message) bool {
	if tail.Status == coremodel.MessageStatusDeleted {
		return false
	}
	switch tail.Text {
	case legacyCardPlaceholderText:
		return tail.Card == nil
	case legacyFilePlaceholderText:
		return strings.TrimSpace(tail.FileName) == ""
	case legacySystemPlaceholderText:
		return tail.Kind != coremodel.MessageKindSystem
	case legacyImagePlaceholderText:
		return tail.Kind != coremodel.MessageKindImage
	}
	return false
}

// chatTailPreviewText 返回会话列表尾条预览文本。官方会话列表对卡片消息
// 展示卡片标题/正文摘要（官方窗口：假勤"打卡周报(12/14-12/20)"、日历助手
// "一键记录…"），这里优先 CardSummary，再回退首段非空正文；两者皆缺保留
// "[卡片]" 占位（禁静默兜底）。其余消息沿用投影文本（表情占位由渲染层转
// 官方表情图）。
func chatTailPreviewText(last coremodel.Message) string {
	if last.Status == coremodel.MessageStatusDeleted {
		if name := strings.TrimSpace(last.SenderName); name != "" {
			return name + " 撤回了一条消息"
		}
		return "撤回了一条消息"
	}
	if last.Kind != coremodel.MessageKindCard {
		return last.Text
	}
	if summary := strings.TrimSpace(last.CardSummary); summary != "" {
		return summary
	}
	if last.Card != nil {
		for _, segment := range last.Card.Body {
			if text := strings.TrimSpace(segment.Text); text != "" {
				return text
			}
		}
	}
	return last.Text
}

// chatPreview 是会话列表预览标记的统一派生结果（iter-009 #3/#4，AC-4/AC-5；
// iter-010 已读判据接入）。
type chatPreview struct {
	// sender 是预览前缀发送者名；空表示不加前缀（P2P、系统消息、无发送者）。
	sender string
	// selfSent 表示尾条为自己发送（绿勾显示条件）。
	selfSent bool
	// read 是已读态槽位：P2P 下未知水位保守已读、已知水位按尾条自己
	// position ≤ 水位判定；非 P2P 保持恒已读现状。
	read bool
}

// chatPreview 按尾条派生输入与当前解析缓存统一派生预览标记（设计 §2.4）。
// 前缀按设计允许清单只加给群聊（GROUP/TOPIC_GROUP）普通消息：P2P 一律不加；
// 未知形态（如新装首启 cmd 64 解析前的持久化恢复行，可能是单聊）同样不加，
// 等 cmd 64 解析出群形态后随帧补上前缀。发送者名优先尾条快照，缺失回查
// 已解析名缓存，再缺失回退发送者 id（与消息流规则一致）；系统消息与空发送
// 者（名与 id 均缺）不加；自己发送的尾条同样加前缀（官方未提供反证，保持
// 统一规则，spec §6 注记）。已读判据（iter-010）：P2P 尾条在"水位未知
// （保守已读）或尾条自己 position ≤ 对端已读水位（cursors kind=peer_read）
// "时为已读；非 P2P 本轮不接回执，保持恒已读现状。判据依据
// docs/research/iter-010-read-receipt-protocol.md §3——chat.read_position
// 是我方水位，不能作对端回执对照（iter-009 预设已被推翻并在此勘误）。
// 调用方必须持有 c.mu。
func (c *Controller) chatPreview(rec *chatRecord, accountID string) chatPreview {
	p := chatPreview{}
	if accountID != "" && rec.tailSenderID != "" && rec.tailSenderID == accountID {
		p.selfSent = true
		switch {
		case rec.chatType != coremodel.ChatTypeP2P:
			// 非 P2P 本轮不接回执（研究 §4），保持恒已读现状。
			p.read = true
		case !rec.peerReadKnown:
			// 水位未知（无游标也无回执）：保守按已读，离线/未同步不回退。
			p.read = true
		default:
			// P2P 已知水位：尾条自己 position ≤ 水位 才算已读。
			p.read = rec.tailSelfPosition <= rec.peerRead
		}
	}
	if (rec.chatType != coremodel.ChatTypeGroup && rec.chatType != coremodel.ChatTypeTopicGroup) ||
		rec.tailKind == coremodel.MessageKindSystem {
		return p
	}
	name := strings.TrimSpace(rec.tailSenderName)
	if name == "" {
		name = strings.TrimSpace(c.resolvedNames[rec.tailSenderID])
	}
	if name == "" {
		if strings.TrimSpace(rec.tailSenderID) == "" {
			return p
		}
		name = rec.tailSenderID
	}
	p.sender = name
	return p
}

// chatLastActive 从会话记录尾部派生最近消息时间（派生展示字段，不改存储）。
func chatLastActive(log []coremodel.Message) time.Time {
	for i := len(log) - 1; i >= 0; i-- {
		if !log[i].CreatedAt.IsZero() {
			return log[i].CreatedAt
		}
	}
	return time.Time{}
}

// resetChatsLocked 清空会话注册表（新会话安装或退出登录时）。
func (c *Controller) resetChatsLocked() {
	c.chats = map[string]*chatRecord{}
	c.chatOrder = nil
	c.resolvedNames = map[string]string{}
	c.resolvedProfiles = map[string]feishu.Profile{}
	c.resolving = map[string]bool{}
	c.memberAttempts = map[string]struct{}{}
	c.mentionBackfillAttempts = map[string]struct{}{}
	c.state.Chats = nil
	c.state.ActiveReactions = map[string][]ReactionView{}
	c.state.ActionBusy = map[string]bool{}
	c.state.ActiveReply = nil
	c.state.ActiveThread = nil
	c.state.ActiveReplyDrafts = map[string]bool{}
	c.selfReactionVersions = map[string]int64{}
	c.reactionBusy = map[string]bool{}
	c.forwardBusy = map[string]bool{}
	c.muteBusy = map[string]bool{}
	c.muteAtAllBusy = map[string]bool{}
	c.flagCount = 0
	c.flaggedChats = map[string]bool{}
	c.profileGen = map[string]uint64{}
	c.stateRefreshGen = map[string]uint64{}
	c.drafts = map[string]string{}
	c.replyDrafts = map[string]string{}
	c.threadDrafts = map[string]string{}
	c.replies = map[string]*ReplyReference{}
	c.urlPreviewAttempts = map[string]struct{}{}
	c.urlPreviewInFlight = map[string]bool{}
	c.state.FlagCount = 0
	c.state.CanLoadEarlier = false
	c.state.SelfAvatarURL = ""
	c.state.SelfAvatarKey = ""
}

// chatLocked 取（或建）会话登记项；新登记项以已缓存名称（否则回退会话 id）
// 命名，并移到最近活动首位。新登记时加载持久化的对端已读水位（iter-010
// 登记时加载：注册点是唯一入口，覆盖补收/实时/发送/恢复全部路径）。
func (c *Controller) chatLocked(id string) *chatRecord {
	rec, ok := c.chats[id]
	if ok {
		return rec
	}
	name := id
	if cached, resolved := c.resolvedNames[id]; resolved && cached != "" {
		name = cached
	}
	rec = &chatRecord{name: name, chatID: id}
	c.chats[id] = rec
	c.loadPeerReadCursorLocked(rec, id)
	c.touchChatLocked(id)
	return rec
}

// loadPeerReadCursorLocked 在会话首次登记时恢复持久化的对端已读水位
// （cursors kind=peer_read，iter-010）：无记录或任何读取错误一律保持未知
// （渲染保守按已读），不报错不刷日志。调用方必须持有 c.mu。
func (c *Controller) loadPeerReadCursorLocked(rec *chatRecord, chatID string) {
	if c.store == nil || c.accountID == "" || rec.peerReadKnown {
		return
	}
	position, err := c.store.Cursor(c.ctx, c.accountID, chatID, cursorKindPeerRead)
	if err != nil || position <= 0 {
		return
	}
	rec.peerRead = int32(position)
	rec.peerReadKnown = true
}

// touchChatLocked 把会话移到最近活动首位。
func (c *Controller) touchChatLocked(id string) {
	for i, v := range c.chatOrder {
		if v == id {
			copy(c.chatOrder[1:i+1], c.chatOrder[:i])
			c.chatOrder[0] = id
			return
		}
	}
	c.chatOrder = append([]string{id}, c.chatOrder...)
}

// appendBounded 追加一行并裁剪到 limit。
func appendBounded(lines []string, line string, limit int) []string {
	lines = append(lines, line)
	if len(lines) > limit {
		lines = lines[len(lines)-limit:]
	}
	return lines
}

// transcriptOf 把会话展示行渲染为消息区文本；空会话显示占位文案。
func transcriptOf(lines []string) string {
	if len(lines) == 0 {
		return initialTranscript
	}
	return strings.Join(lines, "\n")
}

// messageLineLocked 渲染一行消息；发送者名缺失时回查 resolvedNames（F4）：
// 名字在别的会话解析出后，已加载消息行同样显示名字。调用方必须持有 c.mu。
func (c *Controller) messageLineLocked(accountID string, message coremodel.Message, sent bool) string {
	if sent || message.SenderID == accountID {
		return "You: " + message.Text
	}
	// 发送者名已解析（R3）时显示名字；消息元数据缺失则回查解析缓存（F4）；
	// 都没有回退显示 id。
	name := strings.TrimSpace(message.SenderName)
	if name == "" {
		name = strings.TrimSpace(c.resolvedNames[message.SenderID])
	}
	if name != "" {
		return name + ": " + message.Text
	}
	return message.SenderID + ": " + message.Text
}

// rebuildChatLinesLocked 按最新解析缓存重建会话展示行。调用方必须持有 c.mu。
func (c *Controller) rebuildChatLinesLocked(rec *chatRecord, accountID string) {
	c.backfillResolvedProfilesLocked(rec)
	rec.lines = make([]string, 0, len(rec.log))
	for _, message := range rec.log {
		rec.lines = append(rec.lines, c.messageLineLocked(accountID, message, false))
	}
}

func earliestPosition(messages []coremodel.Message) int32 {
	earliest := int32(0)
	for _, message := range messages {
		if message.Position > 0 && (earliest <= 0 || message.Position < earliest) {
			earliest = message.Position
		}
	}
	return earliest
}

// replyPreviewText 派生回复条摘要：卡片优先标题/正文摘要，文本按既有
// mention 显示名展开；保留完整文本，单行省略由 UI 按可用宽度处理。
func replyPreviewText(message coremodel.Message) string {
	text := strings.TrimSpace(message.Text)
	if message.Kind == coremodel.MessageKindCard {
		text = strings.TrimSpace(message.CardSummary)
		if text == "" && message.Card != nil {
			for _, segment := range message.Card.Body {
				if segment.Text = strings.TrimSpace(segment.Text); segment.Text != "" {
					text = segment.Text
					break
				}
			}
		}
		if text == "" {
			text = strings.TrimSpace(message.Text)
		}
	}
	for _, mention := range message.Mentions {
		name := strings.TrimSpace(mention.Text)
		if name == "" {
			continue
		}
		displayName := "@" + strings.TrimPrefix(name, "@")
		text = strings.ReplaceAll(text, name, displayName)
	}
	return strings.TrimSpace(text)
}

// mergeMessageMetadata 合并同 ID 快照：仅在 ReplyCountKnown 时采纳计数，
// 显式零可清旧值；V1/不完整实体不覆盖已有富信息。
func mergeMessageMetadata(local, incoming coremodel.Message) coremodel.Message {
	merged := incoming
	if !incoming.ReplyCountKnown {
		merged.ReplyCount = local.ReplyCount
		merged.ReplyCountKnown = local.ReplyCountKnown
	}
	if merged.ChatType == coremodel.ChatTypeUnknown {
		merged.ChatType = local.ChatType
		if local.Card != nil {
			merged.Kind = local.Kind
			merged.CardSummary = local.CardSummary
			if merged.Text == "" || merged.Text == legacyCardPlaceholderText {
				merged.Text = local.Text
			}
		}
	}
	if merged.Kind == "" {
		merged.Kind = local.Kind
	}
	if merged.Card == nil {
		merged.Card = local.Card
	}
	if merged.CardSummary == "" {
		merged.CardSummary = local.CardSummary
	}
	if merged.Text == "" {
		merged.Text = local.Text
	}
	if merged.SenderName == "" {
		merged.SenderName = local.SenderName
	}
	if merged.SenderAvatar == "" {
		merged.SenderAvatar = local.SenderAvatar
	}
	if merged.RootID == "" {
		merged.RootID = local.RootID
	}
	if merged.ParentID == "" {
		merged.ParentID = local.ParentID
	}
	if merged.ThreadID == "" {
		merged.ThreadID = local.ThreadID
	}
	return merged
}

// mergeMessages 合并去重并按 (position, message_id) 稳定排序；limit>0 时
// 只保留最新 limit 条，limit<=0 表示不裁剪（用于加载更早的窗口增长）。
func mergeMessages(limit int, batches ...[]coremodel.Message) []coremodel.Message {
	merged := make([]coremodel.Message, 0)
	indices := make(map[string]int)
	for _, batch := range batches {
		for _, message := range batch {
			key := message.ID
			if key == "" {
				key = fmt.Sprintf("position:%d", message.Position)
			}
			if index, ok := indices[key]; ok {
				merged[index] = mergeMessageMetadata(merged[index], message)
				continue
			}
			indices[key] = len(merged)
			merged = append(merged, message)
		}
	}
	sort.SliceStable(merged, func(i, j int) bool {
		if merged[i].Position == merged[j].Position {
			return merged[i].ID < merged[j].ID
		}
		return merged[i].Position < merged[j].Position
	})
	if limit > 0 && len(merged) > limit {
		merged = merged[len(merged)-limit:]
	}
	return merged
}

// scheduleChatResolveLocked 为未解析名称的会话安排一次 cmd 64 名称解析；
// 并发去重，解析结果（含空名）缓存避免重复请求。
func (c *Controller) scheduleChatResolveLocked(id string, client Client, accountID string, generation uint64) {
	if _, resolved := c.resolvedNames[id]; resolved || c.resolving[id] {
		return
	}
	c.resolving[id] = true
	go c.resolveChat(id, client, accountID, generation)
}

func (c *Controller) resolveChat(id string, client Client, accountID string, generation uint64) {
	if client == nil || c.ctx.Err() != nil {
		c.mu.Lock()
		delete(c.resolving, id)
		c.mu.Unlock()
		return
	}
	c.mu.Lock()
	rec := c.chats[id]
	chatType := coremodel.ChatTypeUnknown
	if rec != nil {
		chatType = rec.chatType
	}
	c.mu.Unlock()
	infos, err := client.PullChats(c.ctx, []string{id})
	name := ""
	var memberCount int32
	var resolved coremodel.ChatInfo
	hasResolved := false
	if err == nil {
		for _, info := range infos {
			if info.ID == id {
				name = strings.TrimSpace(info.Name)
				memberCount = info.MemberCount
				resolved, hasResolved = info, true
			}
		}
	}
	if err == nil && name != "" && c.store != nil {
		// 已解析名称写回存储，重启 hydrate 时无需再次请求 cmd 64。
		_ = c.store.UpsertChat(c.ctx, accountID, id, name, int(chatType))
	}
	c.mu.Lock()
	delete(c.resolving, id)
	current := c.client == client && c.generation == generation && c.accountID == accountID
	if err == nil && current {
		// 名称解析成功即缓存（空名也缓存，回退显示 id），避免重复拉取。
		c.resolvedNames[id] = name
		rec := c.chats[id]
		if rec != nil {
			if name != "" {
				rec.name = name
			}
			rec.memberCount = memberCount
		}
		// iter-009 M5：徽标派生字段（全员/静音）随概要入库；候选字段观察值
		// 记 Debug 日志留真机证据。
		if hasResolved {
			c.applyChatBadgesLocked(id, resolved, rec, generation)
		}
		c.commitLocked()
	}
	c.mu.Unlock()
	if err == nil && current && name != "" {
		c.changed()
	}
}

// maxNameBatchSize 是批量名字解析（cmd 64 会话名 / cmd 46 成员名）单批
// 请求的 id 数上限（R1/R3：≤100/批）。
const maxNameBatchSize = 100

// scheduleChatNamesBatchLocked 安排本轮连接的会话名批量解析（R1）：收集
// 未解析会话分批调 cmd 64。每个 generation 最多触发一轮，避免解析失败后
// 的重试风暴；与按需解析共用 resolvedNames/resolving 防重。
func (c *Controller) scheduleChatNamesBatchLocked(client Client, accountID string, generation uint64) {
	if c.namesBatchGeneration >= generation {
		return
	}
	c.namesBatchGeneration = generation
	go c.resolveChatNamesBatch(client, accountID, generation)
}

// chatNameUpdate 是一批解析成功后的待应用条目。
type chatNameUpdate struct {
	id          string
	name        string
	memberCount int32
	chatType    coremodel.ChatType
}

// resolveChatNamesBatch 对本轮注册表里所有未解析会话分批调 cmd 64（R1）。
// 失败静默（Debug 日志，行内回退显示 id，本轮不再重试）；成功的名字写
// resolvedNames 与存储并一次性刷新列表。
func (c *Controller) resolveChatNamesBatch(client Client, accountID string, generation uint64) {
	if client == nil || c.ctx.Err() != nil {
		return
	}
	c.mu.Lock()
	pending := make([]string, 0, len(c.chatOrder))
	for _, id := range c.chatOrder {
		if c.resolving[id] {
			continue
		}
		rec := c.chats[id]
		// 名字已解析只在本 generation 已应用过 cmd 64 概要/徽标时才豁免
		// （D1 修复）：重启后 hydrate 会把持久化名预填进 resolvedNames，
		// 旧判定“名字已解析即跳过”使补收后的批量解析整批为空，徽标派生
		// （applyChatBadgesLocked）与观察日志整条被跳过，真机表现为无全员
		// 徽标/静音铃、P2P 机器人会话无徽标。badgesGen 未达本 generation
		//（含 rec 为 nil，视为需要）时仍纳入本轮 cmd 64。
		if _, resolved := c.resolvedNames[id]; resolved && rec != nil && rec.badgesGen >= generation {
			continue
		}
		c.resolving[id] = true
		pending = append(pending, id)
	}
	c.mu.Unlock()
	updates := make([]chatNameUpdate, 0, len(pending))
	// allInfos 跨批累积全部 cmd 64 会话概要，最后整体交给 resolveP2PPeerNames；
	// 此前仅传最后一批（内层 := 遮蔽外层），>100 会话时前面批次的 owner_id
	// 丢失，对应单聊不参与补名。
	allInfos := make([]coremodel.ChatInfo, 0, len(pending))
	for start := 0; start < len(pending); start += maxNameBatchSize {
		end := start + maxNameBatchSize
		if end > len(pending) {
			end = len(pending)
		}
		batch := pending[start:end]
		infos, err := client.PullChats(c.ctx, batch)
		if err != nil {
			// 失败静默：本轮不重试；解除在解析标记，按需路径仍可后续解析。
			c.logger.Debug("批量会话名解析失败", "count", len(batch), "error", logging.RedactText(err.Error()))
		} else {
			allInfos = append(allInfos, infos...)
			byID := make(map[string]coremodel.ChatInfo, len(infos))
			for _, info := range infos {
				byID[info.ID] = info
			}
			c.mu.Lock()
			current := c.connectionCurrentLocked(client, accountID, generation)
			if current {
				for _, id := range batch {
					info := byID[id]
					name := ""
					chatType := coremodel.ChatTypeUnknown
					if info.ID == id {
						name = strings.TrimSpace(info.Name)
						chatType = chatTypeOfInfo(info)
					}
					// 空名也缓存（回退显示 id），避免对未知会话重复请求。
					c.resolvedNames[id] = name
					rec, hasRec := c.chats[id]
					if hasRec && name != "" {
						rec.name = name
					}
					if hasRec && info.ID == id {
						rec.memberCount = info.MemberCount
						// cmd 64 权威概要无条件覆盖本地 chatType：服务端数据
						// 权威于本地陈旧默认值。此前仅在 Unknown 时纠正，历史
						// 库把单聊写成 Group(2) 后自锁，单聊对端补名（cmd 46）
						// 永不触发，列表行只能显示数字 id。
						rec.chatType = chatType
						// iter-009 M5：徽标派生字段（全员/静音）随概要入库；
						// 候选字段观察值记 Debug 日志留真机证据。
						c.applyChatBadgesLocked(id, info, rec, generation)
					}
					if info.ID == id {
						// 空名会话也要把修正后的 chatType 落库（自愈历史坏数
						// 据）；新名为空时保留会话现有名，避免空名覆盖已有名。
						persistedName := name
						if persistedName == "" && hasRec {
							persistedName = rec.name
						}
						updates = append(updates, chatNameUpdate{id: id, name: persistedName, memberCount: info.MemberCount, chatType: chatType})
					}
				}
				c.commitLocked()
			}
			c.mu.Unlock()
		}
		if c.ctx.Err() != nil {
			break
		}
	}
	c.mu.Lock()
	for _, id := range pending {
		delete(c.resolving, id)
	}
	// iter-009 M5 适配：对端补名候选取注册表全部会话而非仅本批 pending——
	// 实时消息路径的按需解析（resolveChat）可能已把单聊空名缓存进
	// resolvedNames，pending 之外的单聊同样要走 owner→cmd 46 链路，否则其
	// 对端资料（名字与机器人徽标数据源）永不解析。resolveP2PPeerNames 内部
	// 按已解析名/会话形态/防重标记过滤，集合扩大不产生重复请求。
	registered := append([]string(nil), c.chatOrder...)
	c.mu.Unlock()
	if len(updates) > 0 && c.store != nil && c.ctx.Err() == nil {
		for _, update := range updates {
			_ = c.store.UpsertChat(c.ctx, accountID, update.id, update.name, int(update.chatType))
		}
	}
	if len(updates) > 0 {
		c.changed()
	}
	// R1/T8：cmd 64 对单聊返回的名字为空（单聊名在对端用户资料）。对空名
	// 单聊取对端用户 id 经 cmd 46 补名；仍拿不到保持显示 id。
	c.resolveP2PPeerNames(client, accountID, generation, allInfos, registered)
}

// chatTypeOfInfo 从 cmd 64 的会话概要派生会话形态；未知形态回退 P2P。
func chatTypeOfInfo(info coremodel.ChatInfo) coremodel.ChatType {
	switch {
	case info.TopicGroup:
		return coremodel.ChatTypeTopicGroup
	case info.Group:
		return coremodel.ChatTypeGroup
	default:
		return coremodel.ChatTypeP2P
	}
}

// entryIsBot 是机器人徽标的纯映射（iter-009 #1，AC-1，设计 §2.1）：cmd 46
// 资料 Chatter.Type==ChatterType_BOT(2) 视为机器人；USER/UNKNOWN/AI 等一律
// 非机器人。推断置信度：徽标行与 Type 的对应关系待真机复验。
func entryIsBot(profileType pbentities.ChatterType) bool {
	return profileType == pbentities.ChatterType_BOT
}

// applyChatBadgesLocked 把 cmd 64 会话概要的徽标派生字段写入会话登记项
// （iter-009 #2/#5，AC-2/AC-3）。全员徽标两个候选字段（GroupType[TENANT]/
// IsTenant）的观察值与派生结果记入 Debug 日志，为真机复验固化映射形状保留
// 证据（设计 §2.2）；静音按 IsRemind=false（缺省 true=非静音）。generation
// 置位 rec.badgesGen（D1 修复）：名字“已解析”只在概要已应用过时才豁免下轮
// 批量拉取。调用方必须持有 c.mu。
func (c *Controller) applyChatBadgesLocked(chatID string, info coremodel.ChatInfo, rec *chatRecord, generation uint64) {
	c.logger.Debug("会话徽标字段观察", "chat_id", chatID,
		"group_type_tenant", info.GroupTypeTenant, "is_tenant", info.IsTenant,
		"all_members", info.AllMembers, "muted", info.Muted)
	if rec == nil {
		return
	}
	rec.allMembers = info.AllMembers
	rec.muted = info.Muted
	rec.badgesGen = generation
}

// messageIsSystem 判断消息是否为系统消息：判别器锚定模型层 Kind 字段
// （coremodel.MessageKindSystem，与会话列表 UI 的 isSystem 派生、预览
// 前缀豁免同一字段），不按 sender_id 硬编码系统发送者 id。
func messageIsSystem(message coremodel.Message) bool {
	return message.Kind == coremodel.MessageKindSystem
}

// refreshChatBotLocked 按当前资料解析缓存重算会话的机器人发送者标记：
// 会话消息的任一发送者资料 Type==BOT 即置位（原始数据，供 P2P 单聊行徽标
// 使用；commitLocked 仅对 P2P 暴露 ChatEntry.Bot，群聊行不显示机器人徽标
// ——2026-12-26 官方窗口对照）。系统消息发送者豁免（D3 修复）：其缓存资料
// 可能 Type=BOT（真机 user_cache 里系统发送者 user_type=2），但它不代表
// 会话成员构成，按它置位会把真人会话整行误标机器人。置位单向：会话含
// 机器人成员后不回退。调用方必须持有 c.mu。
func (c *Controller) refreshChatBotLocked(rec *chatRecord) {
	if rec == nil || rec.bot {
		return
	}
	for i := range rec.log {
		if messageIsSystem(rec.log[i]) {
			continue
		}
		if profile, ok := c.resolvedProfiles[strings.TrimSpace(rec.log[i].SenderID)]; ok && entryIsBot(profile.Type) {
			rec.bot = true
			return
		}
	}
}

// Restore loads and validates persisted credentials without starting a session.
func (c *Controller) Restore(ctx context.Context) error {
	if c.auth == nil {
		c.update(func(s *State) {
			s.Busy = false
			s.Status = "Sign in to connect. Saved credentials are unavailable or expired."
		})
		return errors.New("authentication is unavailable")
	}
	c.update(func(s *State) { s.Busy = true; s.Status = "Restoring session…" })
	data, err := c.auth.Restore(ctx)
	if err != nil {
		if errors.Is(err, auth.ErrNoCredentials) {
			c.logger.Debug("没有可恢复的登录凭据")
		} else {
			c.logger.Warn("恢复登录凭据失败", "error", logging.RedactText(err.Error()))
		}
		c.update(func(s *State) {
			s.Busy = false
			s.SignedIn = false
			s.Identity = initialIdentity
			s.Status = "Sign in to connect. Saved credentials are unavailable or expired."
		})
		return err
	}
	return c.install(data)
}

// Login runs the QR sign-in flow and persists the validated session.
func (c *Controller) Login(ctx context.Context) error {
	if c.auth == nil {
		return errors.New("authentication is unavailable")
	}
	return c.LoginWith(ctx, c.auth.Login)
}

// LoginWith lets the desktop adapter supply the QR login flow while its
// dedicated native login window shows the QR code and status transitions.
func (c *Controller) LoginWith(ctx context.Context, login func(context.Context) (coremodel.SessionData, error)) error {
	if login == nil {
		return errors.New("login flow is unavailable")
	}
	c.update(func(s *State) { s.Busy = true; s.Status = "Scan the QR code in the login window to sign in." })
	data, err := login(ctx)
	if err != nil {
		c.logger.Warn("用户登录失败", "error", logging.RedactText(err.Error()))
		c.update(func(s *State) {
			s.Busy = false
			if ctx.Err() == nil {
				s.Status = loginFailureStatus(err)
			}
		})
		return err
	}
	return c.install(data)
}

// loginFailureStatus 优先显示认证层提供的脱敏失败原因（SafeMessage，
// 如“登录失败：ticket 校验被拒”），避免真实拒绝原因被折叠成泛化提示；
// 其余错误保持既有英文提示。脱敏文案由 auth 层固定常量生成，
// 绝不包含 cookie 值、ticket、token、设备标识或 URL。
func loginFailureStatus(err error) string {
	var safe interface{ SafeMessage() string }
	if errors.As(err, &safe) {
		if msg := strings.TrimSpace(safe.SafeMessage()); msg != "" {
			return msg
		}
	}
	return "Sign-in did not complete. Please try again."
}

type hydratedChat struct {
	id         string
	name       string
	chatType   coremodel.ChatType
	log        []coremodel.Message
	unread     int
	hasEarlier bool
}

// loadStorePage 查询最新一页，并在缺口导致不足一页时额外探测更早游标。
func (c *Controller) loadStorePage(ctx context.Context, accountID, chatID string, before int64, limit int) ([]coremodel.Message, bool, error) {
	rows, err := c.store.Messages(ctx, accountID, chatID, before, int64(limit+1))
	if err != nil {
		return nil, false, err
	}
	hasMore := len(rows) > limit
	messages := make([]coremodel.Message, 0, len(rows))
	for _, row := range rows {
		message, err := messageFromStore(row)
		if err != nil {
			return nil, false, err
		}
		messages = append(messages, message)
	}
	if !hasMore && len(messages) > 0 {
		oldest := int64(messages[0].Position)
		if oldest > 1 {
			older, err := c.store.Messages(ctx, accountID, chatID, oldest, 1)
			if err != nil {
				return nil, false, err
			}
			hasMore = len(older) > 0
		}
	}
	if len(messages) > limit {
		messages = messages[len(messages)-limit:]
	}
	return messages, hasMore, nil
}

func (c *Controller) hydrateStore(accountID string) ([]hydratedChat, bool) {
	if c.store == nil {
		return nil, false
	}
	chats, err := c.store.RecentChats(c.ctx, accountID, 100)
	if err != nil {
		return nil, true
	}
	result := make([]hydratedChat, 0, len(chats))
	failed := false
	for _, chat := range chats {
		// 非活动会话初始只加载最近 inactiveChatLogLines 条；选中时按需从
		// SQLite 重载完整显示窗口（2026-12-30 内存优化）。
		messages, hasEarlier, err := c.loadStorePage(c.ctx, accountID, chat.ChatID, 0, inactiveChatLogLines)
		if err != nil {
			failed = true
			continue
		}
		name := strings.TrimSpace(chat.Name)
		if name == "" {
			name = chat.ChatID
		}
		result = append(result, hydratedChat{
			id: chat.ChatID, name: name, chatType: coremodel.ChatType(chat.ChatType),
			log: messages, unread: chat.UnreadCount, hasEarlier: hasEarlier,
		})
	}
	return result, failed
}

// backfillCachedSenderNamesLocked 用 store 用户缓存预填会话消息的发送者资料：
// 对去重后的发送者逐个 GetUser（本地 SQLite，量级可控，小 map 防重复查询），
// 命中且名字或头像非空时写 resolvedNames/resolvedProfiles 并回填消息。
// 调用方必须持有 c.mu。离线（未连接）状态下转录与头像均可显示缓存资料。
func (c *Controller) backfillCachedSenderNamesLocked(rec *chatRecord, accountID string) {
	if c.store == nil || len(rec.log) == 0 {
		return
	}
	// 参与机器人徽标派生的发送者集合（D3 修复）：系统消息发送者豁免——其缓
	// 存资料可能 Type=BOT（真机 user_cache 里 sender '1' 的形状），但它不代
	// 表会话成员构成，按它置位会把真人会话整行误标机器人。集合与消息顺序无
	// 关：发送者出现在任一非系统消息里才参与；对端本身是 BOT（普通消息）的
	// 置位语义保持不变。
	badgeSenders := make(map[string]struct{}, len(rec.log))
	for i := range rec.log {
		if messageIsSystem(rec.log[i]) {
			continue
		}
		if sender := strings.TrimSpace(rec.log[i].SenderID); sender != "" {
			badgeSenders[sender] = struct{}{}
		}
	}
	queried := make(map[string]struct{}, len(rec.log))
	for i := range rec.log {
		sender := strings.TrimSpace(rec.log[i].SenderID)
		if sender == "" {
			continue
		}
		if _, done := queried[sender]; !done {
			queried[sender] = struct{}{}
			user, ok, err := c.store.GetUser(c.ctx, accountID, sender)
			if err == nil && ok {
				// Type 一并恢复（iter-009 M5）：离线 hydrate 也能按缓存资料
				// 置位机器人徽标，重启不必等连接后的 cmd 46。
				profile := feishu.Profile{ID: user.UserID, Name: user.DisplayName, AvatarKey: user.AvatarKey, AvatarURL: user.AvatarURL,
					Type: pbentities.ChatterType(user.UserType)}
				c.resolvedProfiles[sender] = profile
				if _, badges := badgeSenders[sender]; badges && entryIsBot(profile.Type) {
					rec.bot = true
				}
				if name := strings.TrimSpace(user.DisplayName); name != "" {
					c.resolvedNames[sender] = name
				}
			}
		}
		if profile, ok := c.resolvedProfiles[sender]; ok {
			if name := strings.TrimSpace(profile.Name); name != "" {
				rec.log[i].SenderName = name
			}
			if avatar := strings.TrimSpace(profile.AvatarURL); avatar != "" {
				rec.log[i].SenderAvatar = avatar
			}
		}
	}
}

// backfillCachedSelfProfileLocked 从用户缓存恢复本人头像，供离线账号栏与
// 自己消息使用；缓存缺失时保持空串并等待连接后的 cmd 46。
func (c *Controller) backfillCachedSelfProfileLocked(accountID string) {
	if c.store == nil || accountID == "" {
		return
	}
	user, ok, err := c.store.GetUser(c.ctx, accountID, accountID)
	if err != nil || !ok {
		return
	}
	profile := feishu.Profile{ID: user.UserID, Name: user.DisplayName, AvatarKey: user.AvatarKey, AvatarURL: user.AvatarURL}
	c.resolvedProfiles[accountID] = profile
	if name := strings.TrimSpace(profile.Name); name != "" {
		c.resolvedNames[accountID] = name
	}
	c.state.SelfAvatarURL = strings.TrimSpace(profile.AvatarURL)
	c.state.SelfAvatarKey = strings.TrimSpace(profile.AvatarKey)
}

// profileUserCache 把 cmd 46 资料转换为用户缓存，保留头像、类型与部门信息。
func profileUserCache(accountID string, profile feishu.Profile) store.UserCache {
	departments := make([]string, 0, len(profile.Departments))
	for _, department := range profile.Departments {
		if department != nil && strings.TrimSpace(department.GetId()) != "" {
			departments = append(departments, department.GetId())
		}
	}
	return store.UserCache{
		AccountID: accountID, UserID: profile.ID, DisplayName: strings.TrimSpace(profile.Name),
		AvatarKey: strings.TrimSpace(profile.AvatarKey), AvatarURL: strings.TrimSpace(profile.AvatarURL),
		UserType: int(profile.Type), DepartmentIDs: departments,
	}
}

// hasProfileCacheValue 判断资料是否包含值得持久化的展示字段；空资料不写缓存。
func hasProfileCacheValue(profile feishu.Profile) bool {
	return strings.TrimSpace(profile.Name) != "" || strings.TrimSpace(profile.AvatarKey) != "" ||
		strings.TrimSpace(profile.AvatarURL) != "" || profile.Type != 0 || len(profile.Departments) != 0
}

// backfillResolvedProfilesLocked 把已解析资料回填到会话消息，保证跨会话与
// 后续选中操作都能立即看到最新名字和头像。
func (c *Controller) backfillResolvedProfilesLocked(rec *chatRecord) {
	for i := range rec.log {
		profile, ok := c.resolvedProfiles[strings.TrimSpace(rec.log[i].SenderID)]
		if !ok {
			continue
		}
		if name := strings.TrimSpace(profile.MessageDisplayName()); name != "" {
			rec.log[i].SenderName = name
		} else if name := strings.TrimSpace(profile.Name); name != "" {
			rec.log[i].SenderName = name
		}
		if avatar := strings.TrimSpace(profile.AvatarURL); avatar != "" {
			rec.log[i].SenderAvatar = avatar
		}
	}
}

func (c *Controller) startConsumeLocked(client Client) {
	if _, active := c.consuming[client]; active {
		return
	}
	c.consuming[client] = struct{}{}
	go c.consume(client)
}

func (c *Controller) install(data coremodel.SessionData) error {
	accountID := strings.TrimSpace(data.User.ID)
	if accountID == "" || strings.TrimSpace(data.AppKey) == "" || strings.TrimSpace(data.WebAppID) == "" || strings.TrimSpace(data.DeviceID) == "" {
		c.update(func(s *State) { s.Busy = false; s.Status = "Session needs a fresh sign-in." })
		return fmt.Errorf("%w: incomplete validated session", auth.ErrInvalidSession)
	}
	client, err := c.newClient(data)
	if err != nil {
		c.logger.Error("创建飞书客户端失败", "error", logging.RedactText(err.Error()))
		c.update(func(s *State) { s.Busy = false; s.Status = "Session needs a fresh sign-in." })
		return err
	}
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		_ = client.Disconnect()
		return context.Canceled
	}
	c.generation++
	generation := c.generation
	oldClient := c.client
	c.stopCatchupLocked()
	c.downAt = time.Time{}
	if c.runCancel != nil {
		c.runCancel()
		c.runCancel = nil
	}
	c.session = data
	c.client = client
	c.accountID = accountID
	identity := strings.TrimSpace(data.User.Name)
	if identity == "" {
		identity = "Signed in"
	}
	c.state.SignedIn = true
	c.state.Identity = identity
	c.state.Busy = false
	c.state.Status = "Signed in. Connect when ready."
	c.state.Connection = coremodel.Disconnected
	c.state.ActiveChatID = ""
	c.state.Transcript = initialTranscript
	c.resetChatsLocked()
	c.mu.Unlock()
	if oldClient != nil && oldClient != client {
		_ = oldClient.Disconnect()
	}

	hydrated, hydrateFailed := c.hydrateStore(accountID)
	c.mu.Lock()
	current := c.client == client && c.generation == generation && c.accountID == accountID
	if current {
		c.backfillCachedSelfProfileLocked(accountID)
		for _, chat := range hydrated {
			rec := c.chatLocked(chat.id)
			rec.name = chat.name
			rec.chatType = chat.chatType
			rec.log = append([]coremodel.Message(nil), chat.log...)
			// F3：从用户缓存预填发送者名（distinct sender 去重 GetUser），
			// 再重建展示行；离线状态下转录即可显示缓存名字，重启不再回退
			// 数字 id。
			c.backfillCachedSenderNamesLocked(rec, accountID)
			c.rebuildChatLinesLocked(rec, accountID)
			rec.unread = chat.unread
			rec.hasEarlier = chat.hasEarlier
			rec.trimmed = len(rec.log) >= inactiveChatLogLines && chat.hasEarlier
			rec.historyBefore = int64(earliestPosition(rec.log))
			if len(rec.log) > 0 {
				last := rec.log[len(rec.log)-1]
				c.noteChatTailLocked(rec, last, accountID)
				rec.atMe = last.AtMe
			}
			if chat.name != chat.id {
				c.resolvedNames[chat.id] = chat.name
			}
		}
		c.chatOrder = c.chatOrder[:0]
		for _, chat := range hydrated {
			c.chatOrder = append(c.chatOrder, chat.id)
		}
		if hydrateFailed {
			c.state.Status = "Signed in. Local history could not be loaded."
		}
		c.commitLocked()
	}
	c.mu.Unlock()
	if !current {
		_ = client.Disconnect()
		return context.Canceled
	}
	c.changed()
	c.mu.Lock()
	if c.client == client && c.generation == generation {
		c.startConsumeLocked(client)
	}
	c.mu.Unlock()
	return nil
}

func (c *Controller) newClient(data coremodel.SessionData) (Client, error) {
	if c.factory == nil {
		return nil, errors.New("message client is unavailable")
	}
	client, err := c.factory(data)
	if err != nil {
		return nil, err
	}
	if client == nil {
		return nil, errors.New("message client is unavailable")
	}
	return client, nil
}

// markRead 异步上报活动会话最新已读位置；失败只被忽略，不阻断接收流程。
func (c *Controller) markRead(client Client, chatID string, message coremodel.Message) {
	reader, ok := client.(ReadStateClient)
	if !ok || message.Position <= 0 {
		return
	}
	go func() {
		_ = reader.MarkReadPosition(c.ctx, chatID, message.Position, []string{message.ID})
	}()
}

func (c *Controller) connectionCurrentLocked(client Client, accountID string, generation uint64) bool {
	return c.client == client && c.accountID == accountID && c.generation == generation
}

func (c *Controller) stopCatchupLocked() {
	if c.catchupCancel != nil {
		c.catchupCancel()
		c.catchupCancel = nil
	}
	c.catchupClient = nil
}

// ConnectionReady 由协议 OnConnected 钩子调用；每次 Connected 转换取消上一轮
// 并启动独立补收。方法不执行网络请求，也不阻塞实时读循环。
func (c *Controller) ConnectionReady(client Client) {
	if client == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed || c.client != client || client.State() != coremodel.Connected {
		return
	}
	if c.catchupClient == client && c.catchupCancel != nil {
		return
	}
	c.stopCatchupLocked()
	parent := c.runCtx
	if parent == nil {
		parent = c.ctx
	}
	ctx, cancel := context.WithCancel(parent)
	c.catchupCancel = cancel
	c.catchupClient = client
	accountID, generation, downAt := c.accountID, c.generation, c.downAt
	c.catchupWG.Add(1)
	go c.coordinateCatchup(ctx, client, accountID, generation, downAt)
	// 标记列表（cmd 2484）与会话数据独立，连接就绪即并行拉取。
	c.catchupWG.Add(1)
	go c.refreshFlags(ctx, client, accountID, generation)
	// 链接预览（cmd 1310）：恢复态活动会话不经 SelectChat，连接就绪后对
	// 活动会话触发一次（真机 2026-12-28 实证连接就绪触发缺失；其余会话
	// 在 SelectChat 按需拉取，避免并发限流）。
	if chatIDs := c.chatIDsNeedingURLPreviewLocked(); len(chatIDs) > 0 {
		c.catchupWG.Add(1)
		chatIDs := chatIDs
		go func() {
			defer c.catchupWG.Done()
			c.scheduleURLPreviewRefresh(client, accountID, generation, chatIDs)
		}()
	}
}

// refreshFlags 拉取服务端标记列表（cmd 2484 GET_FLAGS）并更新分组面板
// 「标记」计数与会话过滤命中集；失败可见（Warn），不阻塞会话主流程。
func (c *Controller) refreshFlags(ctx context.Context, client Client, accountID string, generation uint64) {
	defer c.catchupWG.Done()
	flagsClient, ok := client.(FlagsClient)
	if !ok {
		return
	}
	summary, err := flagsClient.PullFlags(ctx)
	if err != nil {
		if ctx.Err() == nil {
			c.logger.Warn("标记列表拉取失败", "error", logging.RedactText(err.Error()))
		}
		return
	}
	c.mu.Lock()
	if !c.catchupCurrentLocked(client, accountID, generation) {
		c.mu.Unlock()
		return
	}
	c.applyFlagSummaryLocked(summary)
	c.commitLocked()
	c.mu.Unlock()
	c.changed()
}

// applyFlagSummaryLocked 把标记摘要映射为会话命中集：feed 级标记按会话 id
// 直接命中；消息级标记按消息 id（十进制字符串）匹配已登记会话消息。
// 调用方必须持有 c.mu。
func (c *Controller) applyFlagSummaryLocked(summary feishu.FlagSummary) {
	flagged := make(map[string]bool, len(summary.FeedIDs)+len(summary.MessageIDs))
	for _, feedID := range summary.FeedIDs {
		if _, ok := c.chats[feedID]; ok {
			flagged[feedID] = true
		}
	}
	if len(summary.MessageIDs) > 0 {
		ids := make(map[string]bool, len(summary.MessageIDs))
		for _, id := range summary.MessageIDs {
			ids[id] = true
		}
		for chatID, rec := range c.chats {
			for i := range rec.log {
				if ids[rec.log[i].ID] {
					flagged[chatID] = true
					break
				}
			}
		}
	}
	c.flagCount = summary.Count
	c.flaggedChats = flagged
}

func (c *Controller) catchupCurrentLocked(client Client, accountID string, generation uint64) bool {
	return c.catchupClient == client && c.connectionCurrentLocked(client, accountID, generation)
}

func (c *Controller) coordinateCatchup(ctx context.Context, client Client, accountID string, generation uint64, downAt time.Time) {
	defer c.catchupWG.Done()
	catchup, ok := client.(CatchupClient)
	if !ok || c.store == nil {
		// 无补收能力（或无存储）：连接就绪即触发一轮批量会话名解析（R1），
		// 同时补齐本人资料，供账号栏与自己消息显示头像。
		c.mu.Lock()
		if c.catchupCurrentLocked(client, accountID, generation) {
			c.scheduleChatNamesBatchLocked(client, accountID, generation)
			c.scheduleSelfProfileLocked(client, accountID, generation)
		}
		c.mu.Unlock()
		return
	}
	opts := c.catchup
	if opts.MaxAttempts == 0 {
		opts.MaxAttempts = 3
	}
	if opts.InitialBackoff == 0 {
		opts.InitialBackoff = 200 * time.Millisecond
	}
	if opts.MaxBackoff == 0 {
		opts.MaxBackoff = 5 * time.Second
	}
	delay := opts.InitialBackoff
	for attempt := 0; attempt < 3; attempt++ {
		input := feishu.CatchUpInput{LocalMaxPositions: map[string]int32{}, DownAt: downAt}
		chats, err := c.store.RecentChats(ctx, accountID, 100)
		if err == nil {
			for _, chat := range chats {
				position, positionErr := c.store.MaxPosition(ctx, accountID, chat.ChatID)
				if positionErr != nil {
					err = positionErr
					break
				}
				input.LocalMaxPositions[chat.ChatID] = int32(position)
			}
		}
		var result *feishu.CatchUpResult
		if err == nil && ctx.Err() == nil {
			result, err = catchup.CatchUp(ctx, input, opts)
		}
		c.mu.Lock()
		current := err == nil && c.catchupCurrentLocked(client, accountID, generation)
		c.mu.Unlock()
		if current {
			// 诊断：补收结果可观测，区分"发现 0 会话"与"请求失败"；数值
			// 与游标不含消息内容或凭据。
			c.logger.Info("补收完成", "discovered", len(result.DiscoveredChats), "missing", len(result.MissingMessages), "updated", len(result.UpdatedChats), "next_cursor", result.NextCursor)
			c.applyCatchup(ctx, client, accountID, generation, result)
			return
		}
		if ctx.Err() != nil {
			return
		}
		c.mu.Lock()
		current = c.catchupCurrentLocked(client, accountID, generation)
		if current {
			c.state.Status = "Catch-up pending. Live messages remain available."
		}
		c.mu.Unlock()
		if current {
			// 诊断：补收失败必须可见，否则真机空会话列表无从排查；错误
			// 文本已由协议层脱敏（仅命令/状态码观测值）。
			c.logger.Warn("补收尝试失败", "attempt", attempt+1, "error", err)
			c.changed()
		}
		if attempt == 2 {
			// 补收最终失败也必须补齐本人资料；防重标记保证与成员批次不重复。
			c.mu.Lock()
			if c.catchupCurrentLocked(client, accountID, generation) {
				c.scheduleSelfProfileLocked(client, accountID, generation)
			}
			c.mu.Unlock()
			return
		}
		if opts.Sleep == nil {
			timer := time.NewTimer(delay)
			select {
			case <-ctx.Done():
				timer.Stop()
				return
			case <-timer.C:
			}
		} else if err := opts.Sleep(ctx, delay); err != nil {
			return
		}
		// 注入的退避实现可能在取消后仍返回 nil；每轮重新检查，不能继续存储查询或补收。
		if ctx.Err() != nil {
			return
		}
		delay = min(delay*2, opts.MaxBackoff)
	}
}

// insertedChatIDs 收集补收结果涉及的全部会话 id（去重）：补洞消息所属
// 会话 + UpdatedChats（cmd 64 观察到 position 前进的会话，其最新消息可能
// 已带挂点/链接文本，需要补拉预览标题）。
func insertedChatIDs(result *feishu.CatchUpResult) []string {
	if result == nil {
		return nil
	}
	seen := make(map[string]struct{})
	var out []string
	add := func(id string) {
		if id == "" {
			return
		}
		if _, dup := seen[id]; dup {
			return
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	for _, item := range result.MissingMessages {
		add(item.Message.ChatID)
	}
	for chatID := range result.UpdatedChats {
		add(chatID)
	}
	return out
}

func (c *Controller) applyCatchup(ctx context.Context, client Client, accountID string, generation uint64, result *feishu.CatchUpResult) {
	if result == nil {
		return
	}
	inserted := make([]coremodel.Message, 0, len(result.MissingMessages))
	for _, item := range result.MissingMessages {
		stored, ok, err := c.persistMessage(ctx, accountID, item.Message, store.OriginCatchup, item.Stale)
		if err != nil || !ok {
			continue
		}
		inserted = append(inserted, stored)
	}
	c.mu.Lock()
	if !c.catchupCurrentLocked(client, accountID, generation) {
		c.mu.Unlock()
		return
	}
	for _, message := range inserted {
		rec := c.chatLocked(message.ChatID)
		// R2：补收入库与实时路径一致，必须把会话置顶（最近活动首位）。
		c.touchChatLocked(message.ChatID)
		if message.ChatType != coremodel.ChatTypeUnknown {
			rec.chatType = message.ChatType
		}
		window := c.activeWindowLimitLocked(rec, message.ChatID)
		before := len(rec.log)
		rec.log = mergeMessages(window, rec.log, []coremodel.Message{message})
		if window < rec.limit() && (len(rec.log) < before || len(rec.log) >= window) {
			rec.trimmed = true
		}
		c.rebuildChatLinesLocked(rec, accountID)
		c.noteChatTailLocked(rec, message, accountID)
		rec.atMe = message.AtMe
		if c.state.ActiveChatID == "" || c.state.ActiveChatID == message.ChatID {
			c.state.ActiveChatID = message.ChatID
			c.state.Transcript = transcriptOf(rec.lines)
		}
	}
	for _, chat := range result.DiscoveredChats {
		rec := c.chats[chat.ID]
		if rec == nil {
			continue
		}
		if strings.TrimSpace(chat.Name) != "" {
			rec.name = chat.Name
		}
		if chat.RankTime > 0 {
			rec.rankTime = chat.RankTime
		}
	}
	// feed 翻页观察到的全部会话排序键（含早于截止时间的旧会话）写入已登记
	// 会话，保证 hydrate 的会话列表整体按官方 feed rank 排序。
	for chatID, rankTime := range result.FeedRanks {
		if rec := c.chats[chatID]; rec != nil && rankTime > 0 {
			rec.rankTime = rankTime
		}
	}
	c.commitLocked()
	// R3：收集本批消息的去重发送者 id（含本人，用于补齐本人头像）并登记
	// resolving 防重；登记受影响会话用于解析后重建消息行。无 cmd 46 能力的
	// 客户端不收集，避免 resolving 防重标记滞留。
	_, hasChatters := client.(ChattersClient)
	var senderIDs []string
	chatIDs := make([]string, 0, len(inserted))
	seenChats := make(map[string]struct{}, len(inserted))
	if hasChatters {
		// 补收路径保持原有跳过条件（缓存齐全的用户由会话激活路径补拉，M4b）。
		senderIDs = c.collectUnresolvedSendersLocked(inserted, accountID, false)
		for _, message := range inserted {
			if _, ok := seenChats[message.ChatID]; !ok && message.ChatID != "" {
				seenChats[message.ChatID] = struct{}{}
				chatIDs = append(chatIDs, message.ChatID)
			}
		}
		// F2：补收完成后若已有活动会话（先开会话后连接，或上一轮解析失败
		// 本轮重试），对其消息补一轮未解析发送者收集；已解析与在途 id 由
		// resolvedNames/resolving 防重跳过，活动会话纳入名字回填范围。
		if active := c.state.ActiveChatID; active != "" {
			if rec := c.chats[active]; rec != nil {
				senderIDs = append(senderIDs, c.collectUnresolvedSendersLocked(rec.log, accountID, false)...)
				if _, ok := seenChats[active]; !ok {
					seenChats[active] = struct{}{}
					chatIDs = append(chatIDs, active)
				}
			}
		}
	}
	// 会话列表尾条仍是占位文本（"[卡片]"/"[文件]"/"[系统消息]"/"[图片]" 且无
	// 投影）的会话，连接补收后自动重拉 cmd 43 恢复内容与预览（官方列表直接
	// 显示卡片标题/文件名，无需用户逐个点开会话）。
	var placeholderChats []string
	for _, id := range c.chatOrder {
		rec := c.chats[id]
		if rec != nil && len(rec.log) > 0 && tailNeedsBackfill(rec.log[len(rec.log)-1]) {
			placeholderChats = append(placeholderChats, id)
		}
	}
	c.mu.Unlock()
	c.changed()
	// 链接预览（cmd 1310/1329）：补收重拉的消息实体可能携带挂点/URL 文本，补收
	// 完成后对涉及会话触发一次预览拉取（异步，内部有 in-flight 防重）。
	go c.scheduleURLPreviewRefresh(client, accountID, generation, insertedChatIDs(result))
	// R1：补收完成后触发本轮唯一的批量会话名解析（generation 防重入）。
	c.mu.Lock()
	if c.catchupCurrentLocked(client, accountID, generation) {
		c.scheduleChatNamesBatchLocked(client, accountID, generation)
	}
	c.mu.Unlock()
	if len(placeholderChats) > 0 && ctx.Err() == nil {
		c.catchupWG.Add(1)
		go func() {
			defer c.catchupWG.Done()
			for _, chatID := range placeholderChats {
				if ctx.Err() != nil {
					return
				}
				c.ensureMentionBackfill(client, accountID, generation, chatID)
			}
		}()
	}
	// R3：发送者名解析异步进行；失败可观测（Warn）且行内回退显示 id，
	// 失败批次解除黑名单后由下一个触发点重试。
	c.mu.Lock()
	current := c.connectionCurrentLocked(client, accountID, generation)
	c.mu.Unlock()
	if len(senderIDs) > 0 && current && hasChatters {
		go c.resolveMemberNames(client, accountID, generation, senderIDs, chatIDs)
	}
}

// resolveMemberNames 对补收消息的发送者 id 分批调 cmd 46（R3）。成功的名字
// 写 resolvedNames 并回填消息 SenderName，重建受影响会话的消息行；失败可
// 观测（Warn）且解除本批黑名单，行内回退显示 id，由下一个触发点重试。

func (c *Controller) resolveMemberNames(client Client, accountID string, generation uint64, senderIDs, chatIDs []string) {
	// 无论成功失败都解除 resolving 防重标记（成功者已进 resolvedNames）。
	defer func() {
		c.mu.Lock()
		for _, id := range senderIDs {
			delete(c.resolving, id)
		}
		c.mu.Unlock()
	}()
	chatters, ok := client.(ChattersClient)
	if !ok {
		return
	}
	for start := 0; start < len(senderIDs); start += maxNameBatchSize {
		end := start + maxNameBatchSize
		if end > len(senderIDs) {
			end = len(senderIDs)
		}
		batch := senderIDs[start:end]
		profiles, err := chatters.PullChattersByIds(c.ctx, batch)
		if err != nil {
			// F1：失败必须可观测（Warn，默认 INFO 级别可见），并解除本批
			// memberAttempts 黑名单，允许下一个触发点（再次选中、下一轮补
			// 收）以同批 id 重试；无自动重试循环，频率由触发点天然限流。
			// 成功（含空名缓存）仍保留黑名单，避免对注销或不可见用户重复请求。
			c.mu.Lock()
			for _, id := range batch {
				delete(c.memberAttempts, id)
			}
			c.mu.Unlock()
			c.logger.Warn("批量成员名解析失败", "count", len(batch), "error", logging.RedactText(err.Error()))
			continue
		}
		c.mu.Lock()
		current := c.connectionCurrentLocked(client, accountID, generation)
		var userUpserts []store.UserCache
		if current {
			names := make(map[string]string, len(profiles))
			preferred := make(map[string]string, len(profiles))
			messageNames := make(map[string]string, len(profiles))
			profilesByID := make(map[string]feishu.Profile, len(profiles))
			for _, profile := range profiles {
				names[profile.ID] = strings.TrimSpace(profile.Name)
				preferred[profile.ID] = profile.PreferredName()
				messageNames[profile.ID] = strings.TrimSpace(profile.MessageDisplayName())
				profilesByID[profile.ID] = profile
			}
			// 资料展示字段完整写入用户缓存；空资料不写，避免覆盖已有头像。
			if c.store != nil {
				for _, profile := range profiles {
					if hasProfileCacheValue(profile) {
						userUpserts = append(userUpserts, profileUserCache(accountID, profile))
					}
				}
			}
			for _, id := range batch {
				// 空名也缓存（注销或不可见用户），避免重复请求。
				c.resolvedNames[id] = names[id]
				if profile, ok := profilesByID[id]; ok {
					c.resolvedProfiles[id] = profile
					c.profileGen[id] = generation
					if id == accountID {
						c.state.SelfAvatarURL = strings.TrimSpace(profile.AvatarURL)
						c.state.SelfAvatarKey = strings.TrimSpace(profile.AvatarKey)
					}
				}
			}
			if _, selfResolved := profilesByID[accountID]; selfResolved {
				for _, rec := range c.chats {
					c.rebuildChatLinesLocked(rec, accountID)
				}
			}
			var renamed []chatNameUpdate
			for _, chatID := range chatIDs {
				rec := c.chats[chatID]
				if rec == nil {
					continue
				}
				// iter-009 M5（AC-1）：本会话任一已解析成员是机器人即置位
				// 行徽标（含此前轮次解析出的资料，按缓存重算）。
				c.refreshChatBotLocked(rec)
				for i := range rec.log {
					senderID := rec.log[i].SenderID
					name := messageNames[senderID]
					if name == "" {
						name = names[senderID]
					}
					if name != "" {
						rec.log[i].SenderName = name
						if senderID == rec.tailSenderID {
							rec.tailSenderName = name
						}
					}
				}
				c.rebuildChatLinesLocked(rec, accountID)
				// R1/T8：单聊（P2P）会话名空缺时，对端发送者名即会话名；
				// 直接补名（对端名与发送者名共用 resolvedNames）。iter-023：
				// 单聊行显示名取官方优先级 PreferredName（alias 优先），已有
				// 持久化旧名时也在拿到含 alias 的资料后刷新。
				if rec.chatType == coremodel.ChatTypeP2P {
					if peer := p2pPeerIDForChat(coremodel.ChatInfo{}, rec.log, accountID); peer != "" {
						peerName := preferred[peer]
						if peerName == "" {
							peerName = c.resolvedNames[peer]
						}
						if peerName != "" && (c.resolvedNames[chatID] == "" || peerName != rec.name) {
							if c.resolvedNames[chatID] == "" || preferred[peer] != "" {
								c.resolvedNames[chatID] = peerName
								rec.name = peerName
								renamed = append(renamed, chatNameUpdate{id: chatID, name: peerName, chatType: rec.chatType})
							}
						}
					}
				}
			}
			if active := c.state.ActiveChatID; active != "" {
				if rec := c.chats[active]; rec != nil {
					c.state.Transcript = transcriptOf(rec.lines)
				}
			}
			c.commitLocked()
			if len(renamed) > 0 && c.store != nil {
				for _, update := range renamed {
					_ = c.store.UpsertChat(c.ctx, accountID, update.id, update.name, int(update.chatType))
				}
			}
		}
		c.mu.Unlock()
		// F3：用户缓存落库（解锁后执行，失败只忽略，不影响展示）。
		if current && len(userUpserts) > 0 && c.store != nil && c.ctx.Err() == nil {
			for _, user := range userUpserts {
				_ = c.store.UpsertUser(c.ctx, user)
			}
		}
		if current {
			c.changed()
		}
		if c.ctx.Err() != nil {
			return
		}
	}
}

// collectUnresolvedSendersLocked 从消息列表收集需要刷新资料的发送者 id，
// 并始终纳入本人 accountID。只有“名字已解析且已有非空 AvatarURL”才跳过；
// 旧缓存有名字无头像时仍进入 cmd 46。memberAttempts 保证成功刷新后本代不重复，
// resolving 防止在途重复；失败由 resolveMemberNames 按 F1 移除 memberAttempts。
//
// aliasRefresh 为会话激活路径（迭代 014 M4b）开启：缓存已有名字+头像的非本人
// 发送者不再豁免——别名（Chatter.alias=19）只能经 cmd 46 获得，缓存命中的
// 用户也必须本代拉一次；memberAttempts/resolving 防重保证本代每个用户至多
// 一次，Alias 空即官方语义“无别名”的权威答案，不再重拉。本人保持原豁免
// （本人资料由补收/连接路径专门覆盖，既有回归测试钉住该语义）。
func (c *Controller) collectUnresolvedSendersLocked(messages []coremodel.Message, accountID string, aliasRefresh bool) []string {
	ids := make([]string, 0, len(messages)+1)
	seen := make(map[string]struct{}, len(messages)+1)
	add := func(sender string) {
		if sender == "" {
			return
		}
		if c.resolving[sender] {
			return
		}
		if _, attempted := c.memberAttempts[sender]; attempted {
			return
		}
		profile, hasProfile := c.resolvedProfiles[sender]
		_, nameResolved := c.resolvedNames[sender]
		fullyCached := nameResolved && hasProfile && strings.TrimSpace(profile.AvatarURL) != ""
		if fullyCached && !(aliasRefresh && sender != accountID) {
			return
		}
		if _, ok := seen[sender]; ok {
			return
		}
		seen[sender] = struct{}{}
		c.resolving[sender] = true
		c.memberAttempts[sender] = struct{}{}
		ids = append(ids, sender)
	}
	add(accountID)
	for _, message := range messages {
		add(strings.TrimSpace(message.SenderID))
	}
	return ids
}

// scheduleSelfProfileLocked 在无补收/存储路径补齐本人资料，复用成员解析
// 的防重标记与批处理实现。调用方必须持有 c.mu。
func (c *Controller) scheduleSelfProfileLocked(client Client, accountID string, generation uint64) {
	if _, ok := client.(ChattersClient); !ok {
		return
	}
	ids := c.collectUnresolvedSendersLocked(nil, accountID, false)
	if len(ids) == 0 {
		return
	}
	go c.resolveMemberNames(client, accountID, generation, ids, nil)
}

// ProfileOf 返回跨会话资料缓存中的成员资料（迭代 014 M1，资料卡数据源）。
// 未命中返回 ok=false；解析失败不在这里伪装——失败态由 ProfileFailure 单独
// 表达，避免"查不到"掩盖真实错误。
func (c *Controller) ProfileOf(userID string) (feishu.Profile, bool) {
	id := strings.TrimSpace(userID)
	if id == "" {
		return feishu.Profile{}, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	profile, ok := c.resolvedProfiles[id]
	return profile, ok
}

// ProfileFailure 返回成员资料解析是否处于显式失败态（迭代 014 M1）。
// 资料卡据此渲染可见的"资料加载失败"错误态；禁止静默降级为"无资料"。
func (c *Controller) ProfileFailure(userID string) bool {
	id := strings.TrimSpace(userID)
	if id == "" {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.profileFailures[id]
}

// EnsureProfile 异步解析单个成员资料（迭代 014 M1，资料卡打开时调用一次）：
// 复用 resolveMemberNames 的 cmd 46 批处理与防重标记；解析完成或失败后记录
// 终态并触发变更回调。解析失败或当前无解析能力（未连接/客户端无 cmd 46）
// 时置位显式失败态并记 Error 日志，由资料卡渲染可见错误态（AGENTS.md #19
// 禁止静默兜底）。在途重复调用直接忽略（resolving 防重）。
func (c *Controller) EnsureProfile(userID string) {
	id := strings.TrimSpace(userID)
	if id == "" {
		return
	}
	c.mu.Lock()
	client, generation, accountID := c.client, c.generation, c.accountID
	_, inFlight := c.resolving[id]
	// nil 接口类型断言安全返回 ok=false，无需特判 client == nil。
	_, hasChatters := client.(ChattersClient)
	c.mu.Unlock()
	if client == nil || !hasChatters || inFlight || c.ctx.Err() != nil {
		c.recordProfileFailure(id, "无可用解析通道")
		return
	}
	c.mu.Lock()
	_, attempted := c.memberAttempts[id]
	c.resolving[id] = true
	c.mu.Unlock()
	go func() {
		// resolving 防重标记无论成败都解除（resolveMemberNames 的 defer 也会
		// 清理同批 id，这里兜住提前返回路径）。
		defer func() {
			c.mu.Lock()
			delete(c.resolving, id)
			c.mu.Unlock()
		}()
		// memberAttempts 已登记（此前批量解析成功覆盖）但资料仍缺失：
		// cmd 46 未返回该成员（注销/不可见），直接记失败不再重复请求。
		if attempted {
			c.recordProfileFailure(id, "成员不可见或已注销")
			return
		}
		c.resolveMemberNames(client, accountID, generation, []string{id}, nil)
		if _, ok := c.ProfileOf(id); ok {
			c.mu.Lock()
			delete(c.profileFailures, id)
			c.mu.Unlock()
			c.changed()
			return
		}
		c.recordProfileFailure(id, "cmd 46 未返回该成员")
	}()
}

// recordProfileFailure 置位显式失败态并记 Error 日志（快速暴露，禁止静默）。
func (c *Controller) recordProfileFailure(id, reason string) {
	c.mu.Lock()
	c.profileFailures[id] = true
	c.mu.Unlock()
	c.logger.Error("资料卡成员解析失败", "user_id", logging.RedactText(id), "reason", reason)
	c.changed()
}

// p2pPeerIDForChat 返回单聊的对端用户 id：优先 cmd 64 的 owner_id，缺失时
// 回退消息记录里最近的非本人发送者；都没有返回空串。
func p2pPeerIDForChat(info coremodel.ChatInfo, log []coremodel.Message, accountID string) string {
	if peer := strings.TrimSpace(info.OwnerID); peer != "" && peer != accountID {
		return peer
	}
	for i := len(log) - 1; i >= 0; i-- {
		if sender := strings.TrimSpace(log[i].SenderID); sender != "" && sender != accountID {
			return sender
		}
	}
	return ""
}

// resolveP2PPeerNames 对名字为空的单聊（P2P）按对端用户 id 批量解析名字
// （R1/T8：cmd 64 对单聊返回的名字为空，单聊名在对端用户资料）。成功写
// resolvedNames（会话与对端共用一张表）与 rec.name 并落库；失败静默，行内
// 保持显示 id。名字已解析的单聊不再补名，但对端资料缺类型（缺失或
// UNKNOWN_CHATTER）时仍纳入批次补类型（D1 修复：机器人徽标数据源）。
// 对端名已在别处（如成员解析）解析出的直接复用，不重复请求；
// peer 为空或已在解析中的会话跳过。
func (c *Controller) resolveP2PPeerNames(client Client, accountID string, generation uint64, chats []coremodel.ChatInfo, chatIDs []string) {
	chatters, ok := client.(ChattersClient)
	if !ok || len(chatIDs) == 0 || c.ctx.Err() != nil {
		return
	}
	infos := make(map[string]coremodel.ChatInfo, len(chats))
	for _, info := range chats {
		infos[info.ID] = info
	}
	// updates 汇总两条应用路径（复用已有对端名 / 本轮 cmd 46 解析）的补名，
	// 统一落库与刷新。
	var updates []chatNameUpdate
	c.mu.Lock()
	current := c.connectionCurrentLocked(client, accountID, generation)
	peers := make([]string, 0, len(chatIDs))
	peerToChat := make(map[string]string, len(chatIDs))
	if current {
		for _, chatID := range chatIDs {
			rec := c.chats[chatID]
			if rec == nil || rec.chatType != coremodel.ChatTypeP2P {
				continue
			}
			peer := p2pPeerIDForChat(infos[chatID], rec.log, accountID)
			if c.resolvedNames[chatID] != "" {
				// 名字已解析（含重启后的持久化名，D1 修复）：补名不再是目标，
				// 但对端类型仍是机器人徽标的数据源——旧判定直接 continue，无
				// profile 无类型的对端（真机：假勤/ops 等不在 user_cache）永远
				// 取不到 BOT 标记。仅当对端资料已存在且类型非 UNKNOWN 时跳过；
				// 否则与未解析会话共用下方批次登记（memberAttempts/resolving
				// 防重语义不变）。
				if peer == "" {
					continue
				}
				if profile, ok := c.resolvedProfiles[peer]; ok && profile.Type != pbentities.ChatterType_UNKNOWN_CHATTER && c.profileGen[peer] >= generation {
					continue
				}
			} else {
				// 对端名已在别处（如成员解析轮）解析出：直接复用补名，不再请求。
				// 该检查必须先于 resolving 判断——成员轮可能在解锁后、防重标记释
				// 放前完成名字缓存，此时不能因"在途"跳过，否则单聊会话名永久停
				// 留数字 id（并发窗口回归，见 TestP2PPeerNameReusedWhileResolving）。
				if name := c.resolvedNames[peer]; name != "" {
					// 本代已 cmd 46 拉取过（profileGen 达标）或成员解析轮在途
					// 已写名字（resolving）时直接复用：hydrate 缓存不含 alias
					// （store schema 限制），每代仍需补拉一次以按官方显示名
					// 优先级刷新（iter-023）。
					profile, hasProfile := c.resolvedProfiles[peer]
					if (hasProfile && c.profileGen[peer] >= generation) || c.resolving[peer] {
						if hasProfile && c.profileGen[peer] >= generation {
							if preferred := profile.PreferredName(); preferred != "" {
								name = preferred
							}
						}
						c.resolvedNames[chatID] = name
						rec.name = name
						// iter-009 M5（AC-1）：复用的对端资料是机器人时同样置位徽标。
						if hasProfile && entryIsBot(profile.Type) {
							rec.bot = true
						}
						updates = append(updates, chatNameUpdate{id: chatID, name: name, chatType: rec.chatType})
						continue
					}
				}
			}
			if peer == "" || c.resolving[peer] {
				continue
			}
			if _, attempted := c.memberAttempts[peer]; attempted {
				continue // 本 generation 已尝试过 cmd 46，失败不重试。
			}
			c.resolving[peer] = true
			c.memberAttempts[peer] = struct{}{}
			peers = append(peers, peer)
			peerToChat[peer] = chatID
		}
		c.commitLocked()
	}
	c.mu.Unlock()
	if !current {
		return
	}
	for start := 0; start < len(peers); start += maxNameBatchSize {
		end := start + maxNameBatchSize
		if end > len(peers) {
			end = len(peers)
		}
		batch := peers[start:end]
		profiles, err := chatters.PullChattersByIds(c.ctx, batch)
		if err != nil {
			c.logger.Debug("批量单聊对端名解析失败", "count", len(batch), "error", logging.RedactText(err.Error()))
			continue
		}
		names := make(map[string]string, len(profiles))
		profilesByID := make(map[string]feishu.Profile, len(profiles))
		for _, profile := range profiles {
			names[profile.ID] = strings.TrimSpace(profile.Name)
			profilesByID[profile.ID] = profile
		}
		c.mu.Lock()
		current := c.connectionCurrentLocked(client, accountID, generation)
		if current {
			for _, peer := range batch {
				profile, found := profilesByID[peer]
				if !found {
					// cmd 46 未返回（注销/不可见）：保留既有缓存名与资料，
					// 避免把已显示的名字清空；本代已尝试由 memberAttempts 收口。
					continue
				}
				c.profileGen[peer] = generation
				name := strings.TrimSpace(profile.Name)
				// 单聊会话行名取官方显示名优先级（alias 优先，官方 getDisplayName
				// 按 alias→nameWithAnotherName→localizedName，2026-12-26 REA）。
				if preferred := profile.PreferredName(); preferred != "" {
					name = preferred
				}
				// 空名也缓存（注销或不可见用户），避免重复请求。
				c.resolvedNames[peer] = strings.TrimSpace(profile.Name)
				c.resolvedProfiles[peer] = profile
				// iter-009 M5（AC-1）：P2P 对端资料 Type=BOT → 该单聊行
				// 置位机器人徽标（owner→cmd 46 链路的数据落地）。
				if rec, ok := c.chats[peerToChat[peer]]; ok && entryIsBot(profile.Type) {
					rec.bot = true
				}
				chatID := peerToChat[peer]
				if rec, ok := c.chats[chatID]; ok {
					// 头像或名字任一可用时都重建消息行，活动转录同步刷新。
					c.rebuildChatLinesLocked(rec, accountID)
					if c.state.ActiveChatID == chatID {
						c.state.Transcript = transcriptOf(rec.lines)
					}
				}
				if name != "" {
					c.resolvedNames[chatID] = name
					chatType := coremodel.ChatTypeP2P
					if rec, ok := c.chats[chatID]; ok {
						rec.name = name
						chatType = rec.chatType
					}
					updates = append(updates, chatNameUpdate{id: chatID, name: name, chatType: chatType})
				}
			}
			c.commitLocked()
		}
		c.mu.Unlock()
		// 对端资料持久化到用户缓存（含头像、类型与部门），重启 hydrate 预填；
		// 解锁后执行，失败只忽略。
		if current && c.store != nil && c.ctx.Err() == nil {
			for _, profile := range profiles {
				if hasProfileCacheValue(profile) {
					_ = c.store.UpsertUser(c.ctx, profileUserCache(accountID, profile))
				}
			}
		}
		if c.ctx.Err() != nil {
			break
		}
	}
	c.mu.Lock()
	for _, peer := range peers {
		delete(c.resolving, peer)
	}
	c.mu.Unlock()
	if len(updates) > 0 && c.store != nil && c.ctx.Err() == nil {
		for _, update := range updates {
			_ = c.store.UpsertChat(c.ctx, accountID, update.id, update.name, int(update.chatType))
		}
	}
	if len(updates) > 0 {
		c.changed()
	}
}

// applyMessageStateUpdate 处理同 ID 重复推送携带的状态变更（撤回/修改）与
// ReplyCount 元数据：去重路径不能丢弃这些更新，合并后刷新内存、详情快照、
// 转录和预览并落库。普通消息插入仍走 consume 的新增分支。
func (c *Controller) applyMessageStateUpdate(client Client, accountID string, generation uint64, incoming coremodel.Message) {
	if incoming.ID == "" || incoming.ChatID == "" {
		return
	}
	stateChange := incoming.Status == coremodel.MessageStatusDeleted || incoming.Status == coremodel.MessageStatusModified
	if !stateChange && !incoming.ReplyCountKnown {
		return
	}
	c.mu.Lock()
	if !c.connectionCurrentLocked(client, accountID, generation) {
		c.mu.Unlock()
		return
	}
	rec := c.chats[incoming.ChatID]
	if rec == nil {
		c.mu.Unlock()
		return
	}
	idx := -1
	for i := range rec.log {
		if rec.log[i].ID == incoming.ID {
			idx = i
			break
		}
	}
	if idx < 0 {
		c.mu.Unlock()
		return
	}
	local := rec.log[idx]
	var merged coremodel.Message
	if stateChange {
		merged = c.mergeMentionBackfillMessage(local, incoming)
	} else {
		// 普通同 ID 推送在此仅携带计数元数据，其余字段全部保留本地快照。
		merged = local
		if incoming.ReplyCountKnown {
			merged.ReplyCount = incoming.ReplyCount
			merged.ReplyCountKnown = true
		}
		merged.Status = local.Status
	}
	statusChanged := local.Status != incoming.Status
	modifiedText := incoming.Status == coremodel.MessageStatusModified && incoming.Text != "" && incoming.Text != local.Text
	if !statusChanged && !modifiedText && merged.ReplyCount == local.ReplyCount && merged.ReplyCountKnown == local.ReplyCountKnown {
		c.mu.Unlock()
		return
	}
	if incoming.Status == coremodel.MessageStatusModified && incoming.Text == "" {
		merged.Text = local.Text
		merged.Mentions = local.Mentions
	}
	rec.log[idx] = merged
	if idx == len(rec.log)-1 {
		c.noteChatTailLocked(rec, merged, accountID)
	}
	c.rebuildChatLinesLocked(rec, accountID)
	if c.state.ActiveChatID == incoming.ChatID {
		c.state.Transcript = transcriptOf(rec.lines)
	}
	c.commitLocked()
	c.mu.Unlock()
	c.changed()
	if c.store != nil && c.ctx.Err() == nil {
		c.updateStoredMessage(c.ctx, accountID, merged)
	}
}

// updateStoredMessage 把合并后的消息投影写回既有存储行（保留原 origin/
// stale/received_at 语义）；失败记 Warn 不阻塞展示。
func (c *Controller) updateStoredMessage(ctx context.Context, accountID string, updated coremodel.Message) {
	if c.store == nil || updated.ID == "" || updated.ChatID == "" {
		return
	}
	existing, ok, err := c.store.GetMessage(ctx, accountID, updated.ChatID, updated.ID)
	if err != nil {
		c.logger.Warn("消息状态更新读取失败", "chat_id", updated.ChatID, "message_id", updated.ID,
			"error", logging.RedactText(err.Error()))
		return
	}
	if !ok {
		return
	}
	row, err := messageToStore(accountID, updated, existing.Origin, existing.Stale, existing.ReceivedAt)
	if err != nil {
		c.logger.Warn("消息状态更新编码失败", "chat_id", updated.ChatID, "message_id", updated.ID,
			"error", logging.RedactText(err.Error()))
		return
	}
	if err := c.store.UpdateMessage(ctx, row); err != nil {
		c.logger.Warn("消息状态更新写库失败", "chat_id", updated.ChatID, "message_id", updated.ID,
			"error", logging.RedactText(err.Error()))
	}
}

// scheduleMessageStateRefreshLocked 为会话窗口内最近 50 条已加载消息安排
// 一次服务端状态刷新（撤回/修改校正），每会话每代最多一次；仅对实现了
// MessageStateClient 的客户端生效（旧测试替身缺省跳过）。调用方持有 c.mu。
func (c *Controller) scheduleMessageStateRefreshLocked(chatID string, client Client, accountID string, generation uint64) {
	if client == nil || client.State() != coremodel.Connected || !c.connectionCurrentLocked(client, accountID, generation) {
		return
	}
	if _, ok := client.(MessageStateClient); !ok {
		return
	}
	if gen, done := c.stateRefreshGen[chatID]; done && gen >= generation {
		return
	}
	rec := c.chats[chatID]
	if rec == nil || len(rec.log) == 0 {
		return
	}
	positions := make([]int32, 0, 50)
	for i := len(rec.log) - 1; i >= 0 && len(positions) < 50; i-- {
		if rec.log[i].Position > 0 {
			positions = append(positions, rec.log[i].Position)
		}
	}
	if len(positions) == 0 {
		return
	}
	c.stateRefreshGen[chatID] = generation
	go c.refreshChatMessageStates(client, accountID, generation, chatID, positions)
}

// refreshChatMessageStates 用服务端最新投影刷新窗口消息状态/内容：撤回
// （DELETED）与修改（MODIFIED）由服务端权威字段覆盖本地行，经 cmd 43 复用
// 拉取；合并逻辑与历史回填一致（保留本地媒体/回应/发送者名）。
func (c *Controller) refreshChatMessageStates(client Client, accountID string, generation uint64, chatID string, positions []int32) {
	refresher, ok := client.(MessageStateClient)
	if !ok || len(positions) == 0 {
		return
	}
	messages, err := refresher.RefreshMessageStates(c.ctx, chatID, positions)
	if err != nil {
		if c.ctx.Err() == nil {
			c.logger.Warn("刷新消息状态失败", "chat_id", chatID, "count", len(positions),
				"error", logging.RedactText(err.Error()))
		}
		c.mu.Lock()
		if c.stateRefreshGen[chatID] == generation {
			delete(c.stateRefreshGen, chatID)
		}
		c.mu.Unlock()
		return
	}
	byID := make(map[string]coremodel.Message, len(messages))
	for _, message := range messages {
		if message.ID != "" {
			byID[message.ID] = message
		}
	}
	c.mu.Lock()
	if !c.connectionCurrentLocked(client, accountID, generation) {
		c.mu.Unlock()
		return
	}
	rec := c.chats[chatID]
	if rec == nil {
		c.mu.Unlock()
		return
	}
	var updatedRows []coremodel.Message
	for i := range rec.log {
		server, found := byID[rec.log[i].ID]
		if !found {
			continue
		}
		local := rec.log[i]
		merged := c.mergeMentionBackfillMessage(local, server)
		if merged.Status == local.Status && merged.Text == local.Text &&
			merged.ReplyCount == local.ReplyCount &&
			merged.ReplyCountKnown == local.ReplyCountKnown &&
			len(merged.Mentions) == len(local.Mentions) &&
			urlPreviewsEqual(merged.URLPreviews, local.URLPreviews) &&
			reflect.DeepEqual(merged.Card, local.Card) && merged.CardSummary == local.CardSummary {
			continue
		}
		rec.log[i] = merged
		updatedRows = append(updatedRows, merged)
		if i == len(rec.log)-1 {
			c.noteChatTailLocked(rec, merged, accountID)
		}
	}
	if len(updatedRows) == 0 {
		c.mu.Unlock()
		return
	}
	c.rebuildChatLinesLocked(rec, accountID)
	if c.state.ActiveChatID == chatID {
		c.state.Transcript = transcriptOf(rec.lines)
	}
	c.commitLocked()
	c.mu.Unlock()
	c.changed()
	if c.store != nil {
		for _, message := range updatedRows {
			if c.ctx.Err() != nil {
				return
			}
			c.updateStoredMessage(c.ctx, accountID, message)
		}
	}
}

func (c *Controller) reportStoreFailure(client Client, accountID string, generation uint64) {
	c.mu.Lock()
	current := c.connectionCurrentLocked(client, accountID, generation)
	if current {
		c.state.Status = "Message could not be saved. Please retry."
	}
	c.mu.Unlock()
	if current {
		c.changed()
	}
}

func (c *Controller) persistMessage(ctx context.Context, accountID string, message coremodel.Message, origin string, stale bool) (coremodel.Message, bool, error) {
	if c.store == nil {
		return message, true, nil
	}
	row, err := messageToStore(accountID, message, origin, stale, time.Now().UTC())
	if err != nil {
		return coremodel.Message{}, false, err
	}
	result, err := c.store.Append(ctx, row)
	if err != nil {
		return coremodel.Message{}, false, err
	}
	if result.Error != nil {
		return coremodel.Message{}, false, result.Error
	}
	if !result.Inserted {
		return coremodel.Message{}, false, nil
	}
	stored, err := messageFromStore(result.Message)
	if err != nil {
		return coremodel.Message{}, false, err
	}
	return stored, true, nil
}

// consume 先落盘去重，再更新展示；重复或写失败不改变会话状态。客户端实现
// 可选 ReadReceiptClient 能力时，同一循环并行消费对端已读回执通道。
func (c *Controller) consume(client Client) {
	defer func() {
		c.mu.Lock()
		delete(c.consuming, client)
		c.mu.Unlock()
	}()
	// iter-010：创建消费者时按可选能力断言缓存回执通道；nil 通道的 select
	// 分支永久阻塞，等价于能力不可用。
	var receipts <-chan coremodel.ReadReceipt
	if capability, ok := client.(ReadReceiptClient); ok {
		receipts = capability.ReadReceipts()
	}
	var reactions <-chan coremodel.ReactionEvent
	if capability, ok := client.(ReactionClient); ok {
		reactions = capability.ReactionEvents()
	}
	var threadCounts <-chan proto.ThreadCountUpdate
	if capability, ok := client.(ThreadCountClient); ok {
		threadCounts = capability.ThreadCountUpdates()
	}
	for {
		select {
		case <-c.ctx.Done():
			return
		case rc, ok := <-receipts:
			if !ok {
				// 回执通道关闭：与既有可选能力同等降级——置 nil 让本分支永久
				// 阻塞，不中断主消息循环（feishu.Client 的通道从不关闭；关闭
				// 只见于测试替身）。
				receipts = nil
				continue
			}
			if c.handleReadReceipt(client, rc) {
				c.changed()
			}
		case event, ok := <-reactions:
			if !ok {
				reactions = nil
				continue
			}
			if c.handleReactionEvent(client, event) {
				c.changed()
			}
		case update, ok := <-threadCounts:
			if !ok {
				threadCounts = nil
				continue
			}
			c.mu.Lock()
			accountID, generation := c.accountID, c.generation
			c.mu.Unlock()
			if c.handleThreadCountUpdate(client, accountID, generation, update) {
				c.changed()
			}
		case msg, ok := <-client.Messages():
			if !ok {
				return
			}
			c.mu.Lock()
			if c.client != client {
				c.mu.Unlock()
				continue
			}
			accountID, generation := c.accountID, c.generation
			duplicate := false
			if c.store == nil && msg.ID != "" {
				if rec := c.chats[msg.ChatID]; rec != nil {
					if _, sent := rec.sentIDs[msg.ID]; sent {
						c.mu.Unlock()
						continue
					}
					for _, cached := range rec.log {
						if cached.ID == msg.ID {
							duplicate = true
							break
						}
					}
				}
			}
			c.mu.Unlock()
			if duplicate {
				c.applyMessageStateUpdate(client, accountID, generation, msg)
				continue
			}

			stored, inserted, err := c.persistMessage(c.ctx, accountID, msg, store.OriginLive, false)
			if err != nil {
				c.reportStoreFailure(client, accountID, generation)
				continue
			}
			if !inserted {
				// 重复消息若携带撤回/修改状态（同 ID 的更新推送），刷新原行。
				c.applyMessageStateUpdate(client, accountID, generation, msg)
				continue
			}

			c.mu.Lock()
			if !c.connectionCurrentLocked(client, accountID, generation) {
				c.mu.Unlock()
				continue
			}
			state := client.State()
			markLocalRead := false
			if stored.ChatID != "" {
				rec := c.chatLocked(stored.ChatID)
				if stored.ChatType != coremodel.ChatTypeUnknown {
					rec.chatType = stored.ChatType
				}
				rec.log = append(rec.log, stored)
				window := c.activeWindowLimitLocked(rec, stored.ChatID)
				if len(rec.log) > window {
					rec.log = rec.log[len(rec.log)-window:]
					if window < rec.limit() {
						rec.trimmed = true
					}
				}
				rec.lines = appendBounded(rec.lines, c.messageLineLocked(accountID, stored, false), window)
				c.noteChatTailLocked(rec, stored, accountID)
				c.bumpChatRankLocked(rec)
				rec.atMe = stored.AtMe
				c.touchChatLocked(stored.ChatID)
				// 首条消息或当前会话的新消息：跟随为活动会话并渲染；其余
				// 会话只计未读，不打断当前视图。
				if c.state.ActiveChatID == "" || c.state.ActiveChatID == stored.ChatID {
					c.state.ActiveChatID = stored.ChatID
					c.state.Transcript = transcriptOf(rec.lines)
					c.state.CanLoadEarlier = c.store != nil && rec.hasEarlier
					c.markRead(client, stored.ChatID, stored)
					markLocalRead = c.store != nil
				} else {
					rec.unread++
				}
				c.scheduleChatResolveLocked(stored.ChatID, client, accountID, generation)
			}
			c.state.Connection = state
			c.commitLocked()
			c.mu.Unlock()
			c.changed()
			if stored.ChatID != "" && stored.SenderID != accountID && c.onNewMessage != nil {
				c.mu.Lock()
				current := c.connectionCurrentLocked(client, accountID, generation)
				c.mu.Unlock()
				if current {
					c.onNewMessage(stored)
				}
			}
			if markLocalRead {
				// 活动会话消息已即时可读：清零持久化未读投影，避免重启回弹。
				// 放在实时事件发布之后，保持“提交→通知→善后”的顺序。
				_ = c.store.MarkChatRead(c.ctx, accountID, stored.ChatID, int64(stored.Position))
			}
		}
	}
}

// handleReadReceipt 处理一条对端已读回执（iter-010，cmd 41 投影）：仅
// "自己发送 + P2P + 可定位 position"的回执生效，水位单调前进并持久化
// cursors(kind=peer_read)；其余情况 Debug 忽略，不影响水位与连接。返回
// 是否前进（前进才需要通知变更刷新预览与详情）。镜像其他 handler 的锁
// 纪律：内部持 c.mu 完成全部判定与提交。
func (c *Controller) handleReadReceipt(client Client, rc coremodel.ReadReceipt) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.client != client {
		return false // 旧 client 的迟到回执直接丢弃。
	}
	rec := c.chats[rc.ChatID]
	if rec == nil {
		c.logger.Debug("回执会话未登记，忽略", "chat_id", rc.ChatID)
		return false
	}
	position, senderID, found := c.lookupReceiptPositionLocked(rec, rc.ChatID, rc.MessageID)
	if !found {
		c.logger.Debug("回执消息无法定位，忽略", "chat_id", rc.ChatID, "message_id", rc.MessageID)
		return false
	}
	if senderID != c.accountID {
		c.logger.Debug("回执消息非自己发送，忽略", "chat_id", rc.ChatID, "message_id", rc.MessageID)
		return false
	}
	if rec.chatType != coremodel.ChatTypeP2P {
		c.logger.Debug("回执会话非单聊，忽略", "chat_id", rc.ChatID)
		return false
	}
	if position <= 0 {
		// position 非正（理论不可达）不能作为水位，否则会把已知位翻真并把
		// 水位钉在 0，令全部自己消息误判未读。
		return false
	}
	if rec.peerReadKnown && position <= rec.peerRead {
		return false // 乱序/重复回执：水位不回退，无副作用。
	}
	rec.peerRead = position
	rec.peerReadKnown = true
	if c.store != nil {
		// 前进即持久化；失败仅 Warn 不阻断（下一轮回执会再次尝试推进）。
		if err := c.store.SetCursor(c.ctx, c.accountID, rc.ChatID, cursorKindPeerRead, int64(position)); err != nil {
			c.logger.Warn("对端已读水位写入失败", "chat_id", rc.ChatID, "error", logging.RedactText(err.Error()))
		}
	}
	c.commitLocked()
	return true
}

// lookupReceiptPositionLocked 反查回执消息的 position 与发送者：先在会话
// 消息记录尾部线性反查（maxChatLogLines 界内，从尾向头）；未命中且存储可用
// 时回查 GetMessage（本地 SQLite 单条查询）。都未命中返回 found=false。
// 调用方必须持有 c.mu。
func (c *Controller) lookupReceiptPositionLocked(rec *chatRecord, chatID, messageID string) (position int32, senderID string, found bool) {
	if messageID != "" {
		for i := len(rec.log) - 1; i >= 0; i-- {
			if rec.log[i].ID == messageID {
				return rec.log[i].Position, rec.log[i].SenderID, true
			}
		}
	}
	if c.store != nil && messageID != "" {
		row, ok, err := c.store.GetMessage(c.ctx, c.accountID, chatID, messageID)
		if err != nil {
			c.logger.Debug("回执消息存储反查失败", "chat_id", chatID, "error", logging.RedactText(err.Error()))
			return 0, "", false
		}
		if ok {
			return int32(row.Position), row.SenderID, true
		}
	}
	return 0, "", false
}

// OpenChat 打开通讯录创建的 P2P 会话，并异步刷新官方会话详情；会话激活时
// 对当前窗口消息触发一轮别名资料补拉与历史提及回填（M4a/M4b，与 SelectChat
// 同一写法：连接与代际校验，异步执行）。
func (c *Controller) OpenChat(chatID, name string) error {
	chatID = strings.TrimSpace(chatID)
	if chatID == "" {
		return errors.New("chat ID is required")
	}
	name = strings.TrimSpace(name)
	c.mu.Lock()
	rec := c.chatLocked(chatID)
	if name != "" {
		rec.name = name
	}
	rec.chatType = coremodel.ChatTypeP2P
	client, accountID, generation := c.client, c.accountID, c.generation
	c.scheduleChatResolveLocked(chatID, client, accountID, generation)
	// 草稿与引用条跟随会话（与 SelectChat 同规则）。
	if prev := c.state.ActiveChatID; prev != "" {
		c.saveActiveComposerDraftLocked()
		c.replies[prev] = c.state.ActiveReply
	}
	c.restoreActiveComposerDraftLocked(chatID)
	c.state.ActiveChatID = chatID
	c.state.Transcript = transcriptOf(rec.lines)
	c.state.CanLoadEarlier = c.store != nil && rec.hasEarlier
	c.commitLocked()
	// 会话激活补拉（M4b）：对窗口消息收集发送者（含缓存命中用户）。
	var senderIDs []string
	chattersCapable, historyCapable := false, false
	if client != nil && client.State() == coremodel.Connected &&
		c.connectionCurrentLocked(client, accountID, generation) {
		if rec := c.chats[chatID]; rec != nil {
			if _, hasChatters := client.(ChattersClient); hasChatters {
				chattersCapable = true
				senderIDs = c.collectUnresolvedSendersLocked(rec.log, accountID, true)
			}
		}
		_, historyCapable = client.(HistoryClient)
		c.scheduleMessageStateRefreshLocked(chatID, client, accountID, generation)
	}
	c.mu.Unlock()
	c.changed()
	if chattersCapable && len(senderIDs) > 0 {
		go c.resolveMemberNames(client, accountID, generation, senderIDs, []string{chatID})
	}
	if historyCapable {
		go c.ensureMentionBackfill(client, accountID, generation, chatID)
	}
	return nil
}

// saveActiveComposerDraftLocked 按当前是否回复态保存草稿，避免切会话时把
// 回复草稿覆盖到主草稿。调用方必须持有 c.mu。
func (c *Controller) saveActiveComposerDraftLocked() {
	chatID := c.state.ActiveChatID
	if chatID == "" {
		return
	}
	if reply := c.state.ActiveReply; reply != nil {
		key := chatID + "/" + reply.MessageID
		if c.state.Draft == "" {
			delete(c.replyDrafts, key)
		} else {
			c.replyDrafts[key] = c.state.Draft
		}
		return
	}
	c.drafts[chatID] = c.state.Draft
}

// restoreActiveComposerDraftLocked 恢复目标会话主草稿与回复草稿。
func (c *Controller) restoreActiveComposerDraftLocked(chatID string) {
	c.state.Draft = c.drafts[chatID]
	c.state.ActiveReply = c.replies[chatID]
	if reply := c.state.ActiveReply; reply != nil {
		if draft, ok := c.replyDrafts[chatID+"/"+reply.MessageID]; ok {
			c.state.Draft = draft
		}
	}
}

// SelectChat 把会话切换为活动会话：清零未读（内存与持久化投影）并把消息区
// 渲染成该会话的记录。解锁后只使用锁内复制出的数据，不读取会话登记项。
func (c *Controller) SelectChat(chatID string) error {
	chatID = strings.TrimSpace(chatID)
	if chatID == "" {
		return errors.New("chat ID is required")
	}
	// 目标会话若因非活动被裁剪，先在锁外从 SQLite 重载完整显示窗口
	// （2026-12-30 内存优化）。
	c.mu.Lock()
	needReload := false
	reloadLimit := maxChatLogLines
	accountID := c.accountID
	if rec, ok := c.chats[chatID]; ok && rec.trimmed && c.store != nil {
		needReload = true
		reloadLimit = rec.limit()
	}
	c.mu.Unlock()
	var reloaded []coremodel.Message
	var reloadedHasEarlier bool
	reloadOK := false
	if needReload {
		messages, hasEarlier, err := c.loadStorePage(c.ctx, accountID, chatID, 0, reloadLimit)
		if err != nil {
			c.logger.Error("会话窗口重载失败", "chat_id", chatID, "error", logging.RedactText(err.Error()))
		} else {
			reloaded, reloadedHasEarlier, reloadOK = messages, hasEarlier, true
		}
	}
	c.mu.Lock()
	rec, ok := c.chats[chatID]
	var last coremodel.Message
	hasLast := false
	if ok {
		if reloadOK && rec.trimmed {
			rec.log = reloaded
			rec.hasEarlier = reloadedHasEarlier
			rec.trimmed = false
			rec.historyBefore = int64(earliestPosition(rec.log))
			c.backfillCachedSenderNamesLocked(rec, accountID)
		}
		rec.unread = 0
		// F4：选中时按最新解析缓存重建消息行，其他会话解析出的发送者名
		// 立即反映到本会话转录。
		c.rebuildChatLinesLocked(rec, c.accountID)
		c.state.Transcript = transcriptOf(rec.lines)
		if n := len(rec.log); n > 0 {
			last = rec.log[n-1]
			hasLast = true
		}
	}
	// 草稿与引用条跟随会话（官方 handleUpdatePostDraft 以 chatId 为键）：
	// 切出会话收起当前草稿/引用，切入会话恢复其草稿/引用（无则空），互不
	// 串扰。切出会话同时裁剪其内存窗口（2026-12-30 内存优化）。
	if prev := c.state.ActiveChatID; prev != "" {
		if prev != chatID {
			if prevRec, ok := c.chats[prev]; ok {
				c.trimInactiveChatLocked(prevRec, c.accountID)
			}
		}
		c.saveActiveComposerDraftLocked()
		c.replies[prev] = c.state.ActiveReply
	}
	c.restoreActiveComposerDraftLocked(chatID)
	c.state.ActiveChatID = chatID
	if c.store != nil {
		c.state.CanLoadEarlier = ok && rec.hasEarlier
	} else {
		c.state.CanLoadEarlier = hasEarlierMessages(rec)
	}
	c.commitLocked()
	client, accountID, generation := c.client, c.accountID, c.generation
	// R3/T8：选中会话后对历史消息中未解析的发送者触发一轮成员名解析；
	// 未连接或无 cmd 46 能力时跳过。防重标记与按需单聊解析共用（resolving），
	// 解析函数统一解除；resolvedNames 缓存保证重复选中不再请求。
	// M4b：会话激活路径开启 aliasRefresh——缓存已有名字+头像的非本人发送者
	// 也纳入本轮 cmd 46（别名只能经 cmd 46 获得），memberAttempts 保证本代
	// 每个用户至多一次。
	var senderIDs []string
	historyCapable := false
	if client != nil && client.State() == coremodel.Connected &&
		c.connectionCurrentLocked(client, accountID, generation) {
		if _, hasChatters := client.(ChattersClient); hasChatters && ok {
			senderIDs = c.collectUnresolvedSendersLocked(rec.log, accountID, true)
		}
		// M4a：会话激活对窗口内旧格式行（文本含 @ 且无 mentions）触发历史
		// 提及回填；候选收集与连接/代际校验在 ensureMentionBackfill 内复核。
		_, historyCapable = client.(HistoryClient)
		c.scheduleMessageStateRefreshLocked(chatID, client, accountID, generation)
		// 链接预览实体（cmd 1310，方案 C）：窗口内带挂点且无标题/旧链接消息。
		c.scheduleURLPreviewRefreshLocked(chatID, client, accountID, generation)
	}
	c.mu.Unlock()
	if ok && c.store != nil {
		position := int64(0)
		if hasLast {
			position = int64(last.Position)
		}
		_ = c.store.MarkChatRead(c.ctx, accountID, chatID, position)
	}
	if ok && hasLast {
		c.markRead(client, chatID, last)
	}
	c.changed()
	if len(senderIDs) > 0 {
		go c.resolveMemberNames(client, accountID, generation, senderIDs, []string{chatID})
	}
	if ok && historyCapable {
		go c.ensureMentionBackfill(client, accountID, generation, chatID)
	}
	return nil
}

func hasEarlierMessages(rec *chatRecord) bool {
	if rec == nil || len(rec.log) == 0 {
		return false
	}
	earliest := rec.log[0].Position
	for _, message := range rec.log {
		if message.Position > 0 && (earliest <= 0 || message.Position < earliest) {
			earliest = message.Position
		}
	}
	return earliest > 1
}

// LoadEarlierMessages 优先查询数据库游标，仅对缺口请求网络历史；合并不去重
// 之外的未读、通知或名称解析副作用。
func (c *Controller) LoadEarlierMessages(ctx context.Context) error {
	c.mu.Lock()
	client := c.client
	chatID := c.state.ActiveChatID
	rec := c.chats[chatID]
	accountID, generation := c.accountID, c.generation
	if client == nil || rec == nil || len(rec.log) == 0 {
		c.mu.Unlock()
		return errors.New("select a conversation with cached messages first")
	}
	earliest := earliestPosition(rec.log)
	before := rec.historyBefore
	if before <= 0 {
		before = int64(earliest)
	}
	if c.store != nil && !rec.hasEarlier {
		c.mu.Unlock()
		return nil
	}
	if earliest <= 1 {
		c.mu.Unlock()
		return nil
	}
	history, hasHistory := client.(HistoryClient)
	if c.store == nil && !hasHistory {
		c.mu.Unlock()
		return errors.New("history loading is unavailable")
	}
	c.mu.Unlock()

	var dbMessages []coremodel.Message
	var hasMore bool
	if c.store != nil {
		messages, more, err := c.loadStorePage(ctx, accountID, chatID, before, 50)
		if err != nil {
			return err
		}
		dbMessages, hasMore = messages, more
	}

	positions := make([]int32, 0, 50)
	if c.store != nil {
		present := make(map[int32]struct{}, len(dbMessages))
		for _, message := range dbMessages {
			present[message.Position] = struct{}{}
		}
		start := before - 1
		if start > 50 {
			start = 50
		}
		for i := int64(0); i < start; i++ {
			position := int32(before - 1 - i)
			if _, ok := present[position]; !ok {
				positions = append(positions, position)
			}
		}
		if len(positions) > 0 && !hasHistory {
			return errors.New("history loading is unavailable")
		}
	} else {
		start := earliest - 1
		if start > 50 {
			start = 50
		}
		positions = make([]int32, start)
		for i := range positions {
			positions[i] = earliest - 1 - int32(i)
		}
	}

	var networkMessages []coremodel.Message
	var saveErr error
	if len(positions) > 0 {
		messages, err := history.PullHistoryMessages(ctx, chatID, positions)
		if err != nil {
			return err
		}
		for _, message := range messages {
			if c.store == nil {
				networkMessages = append(networkMessages, message)
				continue
			}
			stored, inserted, err := c.persistMessage(ctx, accountID, message, store.OriginHistory, false)
			if err != nil {
				if saveErr == nil {
					saveErr = errors.New("message history could not be saved")
				}
				continue
			}
			if inserted {
				networkMessages = append(networkMessages, stored)
			}
		}
	}

	c.mu.Lock()
	if !c.connectionCurrentLocked(client, accountID, generation) {
		c.mu.Unlock()
		return context.Canceled
	}
	rec = c.chats[chatID]
	if rec == nil {
		c.mu.Unlock()
		return context.Canceled
	}
	merged := mergeMessages(0, dbMessages, networkMessages, rec.log)
	rec.log = merged
	// 锚点增长窗口：加载更早必须可见，窗口上限随合并结果向上扩大；
	// 实时消息此后按新上限滑动裁剪，内存仍受本地库内容约束。
	rec.windowLimit = len(merged)
	c.rebuildChatLinesLocked(rec, accountID)
	if c.store != nil {
		rec.hasEarlier = hasMore
		if saveErr == nil {
			if before > 50 {
				rec.historyBefore = before - 50
			} else {
				rec.historyBefore = 1
			}
		}
	}
	if c.state.ActiveChatID == chatID {
		c.state.Transcript = transcriptOf(rec.lines)
		if c.store != nil {
			c.state.CanLoadEarlier = rec.hasEarlier
		} else {
			c.state.CanLoadEarlier = hasEarlierMessages(rec)
		}
	}
	c.commitLocked()
	c.mu.Unlock()
	c.changed()
	// M4a：更早消息合并完成后，对新窗口内的旧格式行（文本含 @ 且无 mentions）
	// 触发一次历史提及回填；连接与代际校验在 ensureMentionBackfill 内复核。
	if saveErr == nil && history != nil && client.State() == coremodel.Connected && c.ctx.Err() == nil {
		go c.ensureMentionBackfill(client, accountID, generation, chatID)
	}
	return saveErr
}

// maxMentionBackfillBatch 与 PullHistory 单批上限一致：每次触发最多回填
// 50 条候选，剩余候选由后续会话激活触发点继续。
const maxMentionBackfillBatch = 50

// mentionBackfillCandidatesLocked 收集会话窗口内的重拉候选：提及回填（迭代
// 014 M4a）、系统消息占位回填（迭代 015）、卡片占位回填（迭代 016）。提及
// 候选=文本型（Kind 为空或 text/post——AT 元素只存在于文本/富文本正文，协
// 议事实）且文本含 "@" 且 Mentions 为空；协议上 AT 元素的显示文本必以 "@"
// 开头，无 "@" 文本不可能有 mention——这是推导不是兜底。系统候选=文本恰好
// 是"[系统消息]"占位且 Kind 非 system（015 解码前 SYSTEM 消息以该占位入库，
// 真机库实证）。卡片候选=文本恰好是"[卡片]"且无 Card 投影（016 解码前
// CARD 消息以该占位入库，真机库实证；016 后正常投影行 Text 同为该占位，
// 故必须叠加 Card==nil 判定；解码失败回退行 Kind 已是 card 且 Card 空，
// 保留候选资格以在解码器修复后经重拉重建投影）。候选排除
// mentionBackfillAttempts 已尝试项，上限 50 条。调用方必须持有 c.mu。
func (c *Controller) mentionBackfillCandidatesLocked(rec *chatRecord) []coremodel.Message {
	candidates := make([]coremodel.Message, 0, maxMentionBackfillBatch)
	for i := range rec.log {
		message := rec.log[i]
		key := rec.chatID + "/" + message.ID
		if _, attempted := c.mentionBackfillAttempts[key]; attempted {
			continue
		}
		// 卡片候选须在 Kind 守卫前判定：解码失败回退行的 Kind 已是 card，
		// 会被下方守卫跳过（迭代 016）。
		if message.Text == legacyCardPlaceholderText && message.Card == nil {
			candidates = append(candidates, message)
			if len(candidates) >= maxMentionBackfillBatch {
				break
			}
			continue
		}
		// 旧文件占位行（真机库实证：text_summary="[文件]"、无文件名、
		// content_json 仅 chat_type；官方会话列表显示 "[文件]文件名"）：
		// 重拉服务端投影以恢复文件名。置于 Kind 守卫前，兼容未来 Kind=file
		// 但无文件名的旧行。
		if message.Text == legacyFilePlaceholderText && strings.TrimSpace(message.FileName) == "" {
			candidates = append(candidates, message)
			if len(candidates) >= maxMentionBackfillBatch {
				break
			}
			continue
		}
		if message.Kind != coremodel.MessageKind("") && message.Kind != coremodel.MessageKindText && message.Kind != coremodel.MessageKindPost {
			continue
		}
		// 015 前入库的 SYSTEM 消息占位行：占位文本 + 空 Kind（真机库实证形态）。
		// 022 前入库的 IMAGE 消息占位行同理（"[图片]" + 空 Kind）。
		systemPlaceholder := message.Text == legacySystemPlaceholderText && message.Kind != coremodel.MessageKindSystem
		imagePlaceholder := message.Text == legacyImagePlaceholderText && message.Kind != coremodel.MessageKindImage
		// 表情贴纸旧占位（迭代 023）：STICKER 旧解码走 default 分支但部分样本
		// text_summary 为空（position 131 实证），空文本+空 Kind 也是候选。
		stickerPlaceholder := message.Text == "" && message.Kind == coremodel.MessageKind("")
		if (!strings.Contains(message.Text, "@") || len(message.Mentions) != 0) && !systemPlaceholder && !imagePlaceholder && !stickerPlaceholder {
			continue
		}
		candidates = append(candidates, message)
		if len(candidates) >= maxMentionBackfillBatch {
			break
		}
	}
	return candidates
}

// legacySystemPlaceholderText 是 015 解码前 SYSTEM 消息的入库占位文本
// （真机库实证 23 条 text_summary='[系统消息]'、content_json 无 kind）。
const legacySystemPlaceholderText = "[系统消息]"

// legacyCardPlaceholderText 是 016 解码前 CARD 消息的入库占位文本（真机库
// 实证）；016 后正常投影行 Text 同为该值，候选判定必须叠加 Card==nil。
const legacyCardPlaceholderText = "[卡片]"

// legacyImagePlaceholderText 是 022 解码前 IMAGE 消息的入库占位文本（真机
// 库实证）；022 后正常投影行 Text 同为该值，候选判定叠加 Kind!=image。
const legacyImagePlaceholderText = "[图片]"

// legacyFilePlaceholderText 是旧 FILE 消息的入库占位文本（真机库实证：
// 2026-12-18 入库文件尾条 text_summary="[文件]"、无文件名）。
const legacyFilePlaceholderText = "[文件]"

// mergeMentionBackfillMessage 以服务端投影为事实源合并内存行（M4a）：Text/
// Mentions/Position/Status/RootID 等服务端解码字段取回拉结果；reactions 三
// 字段保留内存现值（实时 cmd 27 维护的快照比历史拉取新鲜）；AtMe 推送标记、
// Kind 与媒体字段是本地投影/推送信息，历史实体不携带，保留现值；发送者展示
// 名/头像优先当前解析缓存补齐，缓存未命中保留现值（禁止清空已解析展示）。
func (c *Controller) mergeMentionBackfillMessage(local, server coremodel.Message) coremodel.Message {
	merged := server
	merged.Reactions = local.Reactions
	merged.SelfReactionTypes = local.SelfReactionTypes
	merged.ReactionsKnown = local.ReactionsKnown
	merged.AtMe = local.AtMe
	merged.Kind = local.Kind
	if !server.ReplyCountKnown {
		merged.ReplyCount = local.ReplyCount
		merged.ReplyCountKnown = local.ReplyCountKnown
	}
	if server.ChatType == coremodel.ChatTypeUnknown {
		merged.ChatType = local.ChatType
	}
	if server.Card == nil {
		merged.Card = local.Card
	}
	// 系统消息占位行回填（迭代 015）：旧行 Kind 为空、服务端投影携带
	// system Kind 与 SystemEvent，服务端是事实源；AtMe/媒体等保留逻辑对
	// 系统行无影响（占位行本就无这些信息）。
	if server.Kind == coremodel.MessageKindSystem {
		merged.Kind = server.Kind
	}
	merged.ImageKey, merged.ImageURL, merged.FileName = local.ImageKey, local.ImageURL, local.FileName
	merged.FileSize, merged.FileMIME, merged.Duration, merged.CardSummary = local.FileSize, local.FileMIME, local.Duration, local.CardSummary
	// 卡片占位行回填（迭代 016）：服务端投影重建 CardView 时采纳服务端
	// Kind 与 CardSummary（Card 本体经 merged := server 基座携带），置于
	// 媒体保留行之后（CardSummary 是卡片的服务端投影，非本地较新快照）；
	// 仅在投影真正到达时采纳——重拉解码再失败则保持旧行形态（占位气泡
	// 可见，错误态不被掩盖）。
	if server.Kind == coremodel.MessageKindCard && server.Card != nil {
		merged.Kind = server.Kind
		merged.CardSummary = server.CardSummary
	}
	// 图片占位行回填（迭代 022）：服务端投影携带 image Kind 与 ImageKey 时
	// 采纳（置于媒体保留行后，ImageKey 是服务端投影非本地快照）；服务端
	// key 缺失（撤回/销毁）保持旧行占位形态，attempts 已收口不重试。
	if server.Kind == coremodel.MessageKindImage && server.ImageKey != "" {
		merged.Kind = server.Kind
		merged.ImageKey = server.ImageKey
	}
	merged.SenderName, merged.SenderAvatar = local.SenderName, local.SenderAvatar
	// 链接预览挂点：cmd 43 实体携带挂点时以服务端挂点列表为准，但同 URL
	// 的本地预览实体内容（cmd 1310 标题/底行/预览图凭据与 URL-only 直查
	// 产物）合并保留，不得被仅含 URL/PreviewID 的挂点投影清空。
	merged.URLPreviews = mergeURLPreviews(merged.URLPreviews, local.URLPreviews)
	if profile, ok := c.resolvedProfiles[merged.SenderID]; ok {
		if name := strings.TrimSpace(profile.MessageDisplayName()); name != "" {
			merged.SenderName = name
		} else if name := strings.TrimSpace(profile.Name); name != "" {
			merged.SenderName = name
		}
		if avatar := strings.TrimSpace(profile.AvatarURL); avatar != "" {
			merged.SenderAvatar = avatar
		}
	}
	return merged
}

// ensureMentionBackfill 对会话窗口内的旧格式行（文本含 @ 且无 mentions）按
// position 经 cmd 43 重拉（迭代 014 M4a）：以服务端投影更新内存行并经
// store.UpdateMessage 重写 content_json；reactions 三字段保留内存现值。
// cmd 43 失败记 Error 日志且不写 attempts（保留下次会话激活重试资格），
// 禁止静默降级（AGENTS.md #19）；拉取成功后为本批候选登记 attempts 防重。
func (c *Controller) ensureMentionBackfill(client Client, accountID string, generation uint64, chatID string) {
	if c.ctx.Err() != nil {
		return
	}
	history, ok := client.(HistoryClient)
	if !ok {
		return
	}
	c.mu.Lock()
	rec := c.chats[chatID]
	if rec == nil {
		c.mu.Unlock()
		return
	}
	candidates := c.mentionBackfillCandidatesLocked(rec)
	positions := make([]int32, 0, len(candidates))
	for _, message := range candidates {
		if message.Position > 0 {
			positions = append(positions, message.Position)
		}
	}
	c.mu.Unlock()
	if len(positions) == 0 {
		return
	}
	messages, err := history.PullHistoryMessages(c.ctx, chatID, positions)
	if err != nil {
		c.logger.Error("历史消息提及回填失败", "chat_id", chatID, "count", len(positions), "error", logging.RedactText(err.Error()))
		return
	}
	c.mu.Lock()
	// 代际校验：拉取期间断开/重连/换号则放弃本轮合并，attempts 不登记。
	if !c.connectionCurrentLocked(client, accountID, generation) {
		c.mu.Unlock()
		return
	}
	rec = c.chats[chatID]
	if rec == nil {
		c.mu.Unlock()
		return
	}
	byID := make(map[string]coremodel.Message, len(messages))
	for _, message := range messages {
		if message.ID != "" {
			byID[message.ID] = message
		}
	}
	var updated []coremodel.Message
	for _, candidate := range candidates {
		// 拉取成功即登记 attempts：服务端该位置无消息（如已删除）时同样
		// 收口，避免每次会话激活反复空拉。
		c.mentionBackfillAttempts[chatID+"/"+candidate.ID] = struct{}{}
		server, found := byID[candidate.ID]
		if !found {
			continue
		}
		merged := c.mergeMentionBackfillMessage(candidate, server)
		for i := range rec.log {
			if rec.log[i].ID == candidate.ID {
				rec.log[i] = merged
				break
			}
		}
		updated = append(updated, merged)
	}
	if len(updated) == 0 {
		c.mu.Unlock()
		return
	}
	// 尾条被回填（卡片/文件/系统占位行）后刷新会话列表尾条预览与派生输入，
	// 否则会话列表仍停留在旧占位文本（"[卡片]"/"[文件]"）。
	if len(rec.log) > 0 {
		c.noteChatTailLocked(rec, rec.log[len(rec.log)-1], accountID)
	}
	c.rebuildChatLinesLocked(rec, accountID)
	if c.state.ActiveChatID == chatID {
		c.state.Transcript = transcriptOf(rec.lines)
	}
	c.commitLocked()
	c.mu.Unlock()
	c.changed()
	if c.store == nil {
		// 无存储兼容模式：内存即唯一事实源，没有可重写的持久化行。
		return
	}
	// 落库在解锁后执行：以合并结果重写 content_json/text_summary，其余列以
	// 既有行为准（origin/stale 从既有行保留，不做猜测性覆盖）。
	for _, message := range updated {
		if c.ctx.Err() != nil {
			return
		}
		existing, ok, err := c.store.GetMessage(c.ctx, accountID, chatID, message.ID)
		if err != nil {
			c.logger.Error("历史消息提及回填写库前读取失败", "chat_id", chatID, "message_id", message.ID,
				"error", logging.RedactText(err.Error()))
			continue
		}
		if !ok {
			c.logger.Error("历史消息提及回填缺少既有存储行", "chat_id", chatID, "message_id", message.ID)
			continue
		}
		content, err := storedMessageContentBytes(message)
		if err != nil {
			c.logger.Error("历史消息提及回填内容编码失败", "chat_id", chatID, "message_id", message.ID,
				"error", logging.RedactText(err.Error()))
			continue
		}
		existing.TextSummary = message.Text
		existing.ContentJSON = string(content)
		// 媒体元数据同步重写（迭代 022）：图片回填的 ImageKey 存 media_json
		// 列，只重写 content_json 会让 imageCard 拿不到下载目标。
		if media, err := storedMessageMediaBytes(message); err == nil {
			existing.MediaJSON = string(media)
		}
		if err := c.store.UpdateMessage(c.ctx, existing); err != nil {
			c.logger.Error("历史消息提及回填写库失败", "chat_id", chatID, "message_id", message.ID,
				"error", logging.RedactText(err.Error()))
		}
	}
}

// ChatMessages 返回一个会话收到的消息记录副本（含元数据），供历史与
// 话题展示层使用。
func (c *Controller) ChatMessages(chatID string) []coremodel.Message {
	c.mu.Lock()
	defer c.mu.Unlock()
	rec, ok := c.chats[chatID]
	if !ok {
		return nil
	}
	out := make([]coremodel.Message, len(rec.log))
	copy(out, rec.log)
	return out
}

// Connect creates a fresh protocol client because Disconnect is terminal for a
// feishu.Client. Run remains active until disconnect, sign-out, or application exit.
func (c *Controller) Connect(ctx context.Context) error {
	c.mu.Lock()
	if !c.state.SignedIn || c.client == nil {
		c.mu.Unlock()
		return errors.New("sign in first")
	}
	if c.state.Connection == coremodel.Connected || c.state.Connection == coremodel.Connecting {
		c.mu.Unlock()
		return nil
	}
	session := c.session
	generation := c.generation
	c.mu.Unlock()
	client, err := c.newClient(session)
	if err != nil {
		c.logger.Error("重连时创建飞书客户端失败", "error", logging.RedactText(err.Error()))
		c.update(func(s *State) { s.Busy = false; s.Status = "Session needs a fresh sign-in." })
		return err
	}
	c.mu.Lock()
	if c.closed || c.generation != generation {
		c.mu.Unlock()
		_ = client.Disconnect()
		return context.Canceled
	}
	if c.client != nil && c.client != client {
		_ = c.client.Disconnect()
	}
	if c.runCancel != nil {
		c.runCancel()
	}
	runCtx, cancel := context.WithCancel(c.ctx)
	c.runCancel = cancel
	c.runCtx = runCtx
	if c.downAt.IsZero() {
		c.downAt = time.Now().UTC()
	}
	c.client = client
	c.state.Busy = true
	c.state.Status = "Connecting to Feishu…"
	c.state.Connection = coremodel.Connecting
	c.connecting = true
	c.mu.Unlock()
	c.changed()
	c.mu.Lock()
	if c.client == client {
		c.startConsumeLocked(client)
	}
	c.mu.Unlock()
	go c.monitor(runCtx, client)

	go func() {
		err := client.Run(runCtx)
		cancel()
		if runCtx.Err() != nil {
			return
		}
		c.mu.Lock()
		current := c.client == client
		if current {
			c.connecting = false
			c.state.Busy = false
			c.state.Connection = coremodel.Disconnected
			c.state.Status = "Disconnected. You can reconnect."
		}
		c.mu.Unlock()
		if current {
			c.changed()
		}
		if err != nil {
			c.logger.Warn("飞书连接循环结束", "error", logging.RedactText(err.Error()))
		}
	}()
	return nil
}

// monitor reflects protocol connection transitions even when no message arrives.
func (c *Controller) monitor(ctx context.Context, client Client) {
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			state := client.State()
			c.mu.Lock()
			current := c.client == client
			changed := current && (c.state.Connection != state || (state == coremodel.Connected && c.connecting))
			ready := false
			if changed {
				c.state.Connection = state
				if state == coremodel.Connected {
					c.connecting = false
					c.state.Busy = false
					c.state.Status = "Connected."
					ready = true
				} else {
					c.stopCatchupLocked()
					if c.downAt.IsZero() {
						c.downAt = time.Now().UTC()
					}
				}
			}
			c.mu.Unlock()
			if changed {
				c.changed()
			}
			if ready {
				c.ConnectionReady(client)
			}
		}
	}
}

// SetDraft updates the native composer.
func (c *Controller) SetDraft(text string) error {
	c.mu.Lock()
	c.state.Draft = text
	chatID := c.state.ActiveChatID
	if reply := c.state.ActiveReply; reply != nil && chatID != "" {
		key := chatID + "/" + reply.MessageID
		if text == "" {
			delete(c.replyDrafts, key)
		} else {
			c.replyDrafts[key] = text
		}
	} else if chatID != "" {
		// 草稿跟随会话：写入活动会话（无活动会话时仅更新全局投影）。
		c.drafts[chatID] = text
	}
	c.commitLocked()
	c.mu.Unlock()
	c.changed()
	return nil
}

// SetEmojiKeyMap 注入默认表情占位名→官方 EMOTION key 映射。输入 map 会被
// 复制，调用方后续修改不会影响发送；空 map 表示不支持默认表情元素。
func (c *Controller) SetEmojiKeyMap(keys map[string]string) {
	cloned := make(map[string]string, len(keys))
	for placeholder, key := range keys {
		if placeholder != "" && key != "" {
			cloned[placeholder] = key
		}
	}
	c.mu.Lock()
	c.emojiKeys = cloned
	c.mu.Unlock()
}

// containsEmojiPlaceholder 判断草稿是否含已收录的 [默认表情占位]。
func containsEmojiPlaceholder(text string, keys map[string]string) bool {
	for placeholder := range keys {
		if strings.Contains(text, "["+placeholder+"]") {
			return true
		}
	}
	return false
}

// Send transmits the trimmed draft to the active P2P conversation.
func (c *Controller) Send(ctx context.Context) error {
	c.mu.Lock()
	client := c.client
	chatID := c.state.ActiveChatID
	accountID, generation := c.accountID, c.generation
	text := strings.TrimSpace(c.state.Draft)
	reply := c.state.ActiveReply
	emojiKeys := c.emojiKeys
	connected := client != nil && client.State() == coremodel.Connected && chatID != ""
	c.mu.Unlock()
	if !connected {
		return errors.New("connect and select a P2P conversation before sending")
	}
	if text == "" {
		return errors.New("message text is required")
	}
	hasEmoji := containsEmojiPlaceholder(text, emojiKeys)
	if reply != nil || hasEmoji {
		if _, capable := client.(SendTextWithOptionsClient); !capable {
			if hasEmoji {
				return errors.New("当前客户端不支持默认表情消息")
			}
			return errors.New("当前客户端不支持引用回复")
		}
	}
	c.mu.Lock()
	if c.state.Busy {
		c.mu.Unlock()
		return errors.New("another operation is in progress")
	}
	c.state.Busy = true
	c.state.Status = "Sending…"
	c.mu.Unlock()
	c.changed()
	var confirmedID string
	var err error
	if reply != nil || hasEmoji {
		opts := feishu.SendTextOptions{EmojiKeys: emojiKeys}
		if reply != nil {
			opts.Quote = true
			opts.RootID = reply.RootID
			if opts.RootID == "" {
				opts.RootID = reply.MessageID
			}
			opts.ParentID = reply.MessageID
		}
		confirmedID, err = client.(SendTextWithOptionsClient).SendTextWithOptions(ctx, chatID, text, opts)
	} else {
		confirmedID, err = client.SendText(ctx, chatID, text)
	}
	if err != nil {
		c.logger.Warn("消息发送失败", "error", logging.RedactText(err.Error()))
		c.mu.Lock()
		current := c.connectionCurrentLocked(client, accountID, generation)
		if current {
			c.state.Busy = false
			c.state.Status = "Message was not sent."
		}
		c.mu.Unlock()
		if current {
			c.changed()
		}
		return errors.New("message was not sent")
	}
	confirmedID = strings.TrimSpace(confirmedID)
	c.mu.Lock()
	if !c.connectionCurrentLocked(client, accountID, generation) {
		c.mu.Unlock()
		return context.Canceled
	}
	rec := c.chats[chatID]
	chatType := coremodel.ChatTypeP2P
	if rec != nil {
		chatType = rec.chatType
	}
	position := int32(0)
	if rec != nil {
		position = earliestPosition(rec.log)
		for _, message := range rec.log {
			if message.Position > position {
				position = message.Position
			}
		}
		if position > 0 {
			position++
		}
	}
	c.mu.Unlock()

	outgoing := coremodel.Message{
		ID: confirmedID, ChatID: chatID, SenderID: accountID, SenderName: "You", Text: text, CreatedAt: time.Now().UTC(),
		ChatType: chatType, Position: position, Status: coremodel.MessageStatusNormal, Kind: coremodel.MessageKindText,
	}
	if outgoing.ChatType == coremodel.ChatTypeP2P {
		outgoing.P2P = true
	}
	if reply != nil {
		outgoing.RootID = reply.RootID
		if outgoing.RootID == "" {
			outgoing.RootID = reply.MessageID
		}
		outgoing.ParentID = reply.MessageID
		outgoing.ThreadID = reply.ThreadID
	}
	stored, inserted, err := c.persistMessage(c.ctx, accountID, outgoing, store.OriginSent, false)
	if err == nil && !inserted && c.store != nil {
		// 回显可能先于合成记录提交；使用已落盘的同一确认 ID，不再新增一行。
		var row store.Message
		var ok bool
		row, ok, err = c.store.GetMessage(c.ctx, accountID, chatID, confirmedID)
		if err == nil && ok {
			row.Origin = store.OriginSent
			row.IsSelf = true
			row.UpdatedAt = time.Now().UTC()
			err = c.store.UpdateMessage(c.ctx, row)
			if err == nil {
				stored, err = messageFromStore(row)
			}
		} else if err == nil {
			err = errors.New("confirmed message is unavailable")
		}
	}
	if err != nil {
		c.logger.Error("消息已发送但持久化失败", "error", logging.RedactText(err.Error()))
		c.mu.Lock()
		current := c.connectionCurrentLocked(client, accountID, generation)
		if current {
			c.state.Busy = false
			c.state.Status = "Message was sent, but could not be saved."
		}
		c.mu.Unlock()
		if current {
			c.changed()
		}
		return errors.New("message was sent but could not be saved")
	}

	var rootToPersist *coremodel.Message
	c.mu.Lock()
	if !c.connectionCurrentLocked(client, accountID, generation) {
		c.mu.Unlock()
		return context.Canceled
	}
	rec = c.chatLocked(chatID)
	if rec.chatType == coremodel.ChatTypeUnknown {
		rec.chatType = stored.ChatType
	}
	if rec.sentIDs == nil {
		rec.sentIDs = map[string]struct{}{}
	}
	if stored.ID != "" {
		rec.sentIDs[stored.ID] = struct{}{}
	}
	found := false
	for _, message := range rec.log {
		if stored.ID != "" && message.ID == stored.ID {
			found = true
			break
		}
	}
	if !found {
		rec.log = append(rec.log, stored)
		window := c.activeWindowLimitLocked(rec, chatID)
		if len(rec.log) > window {
			rec.log = rec.log[len(rec.log)-window:]
			if window < rec.limit() {
				rec.trimmed = true
			}
		}
		rec.lines = appendBounded(rec.lines, c.messageLineLocked(accountID, stored, true), window)
	}
	c.noteChatTailLocked(rec, stored, accountID)
	c.bumpChatRankLocked(rec)
	rec.atMe = false
	c.touchChatLocked(chatID)
	c.state.Transcript = transcriptOf(rec.lines)
	if reply != nil {
		rootToPersist, _ = c.bumpRootReplyCountLocked(chatID, outgoing.RootID, 1)
		// 仅清理本次发送目标；发送期间用户已切换到另一目标时不破坏新草稿。
		delete(c.replyDrafts, chatID+"/"+reply.MessageID)
	}
	c.state.Draft = ""
	delete(c.drafts, chatID)
	if reply != nil && c.state.ActiveReply != nil && c.state.ActiveReply.MessageID == reply.MessageID {
		c.state.ActiveReply = nil
		delete(c.replies, chatID)
		c.state.Draft = c.drafts[chatID]
	}
	c.state.Busy = false
	c.state.Status = "Message sent."
	c.commitLocked()
	c.mu.Unlock()
	if rootToPersist != nil && c.store != nil {
		c.updateStoredMessage(c.ctx, accountID, *rootToPersist)
	}
	c.changed()
	return nil
}

// reactionFirstTime 返回回应类型的首次回应时间（纳秒）：取各成员
// nano_update_times（缺失取 update_times 秒转纳秒）最小值，再回退
// reaction.NanoUpdateTime；无任何时间证据返回 0。官方客户端按该时间升序
// 排列回应 pill（2026-12-30 官方截图：CANDIEDHAWS→WINK→SALUTE→
// StickyRiceBalls→SMILE→CheckMark→GeneralBusinessTrip 恰为首次回应时间
// 升序，而非服务端返回数组顺序或协议键字母序）。
func reactionFirstTime(reaction coremodel.Reaction) int64 {
	first := int64(0)
	consider := func(t int64) {
		if t > 0 && (first == 0 || t < first) {
			first = t
		}
	}
	for _, t := range reaction.NanoUpdateTimes {
		consider(t)
	}
	if first == 0 {
		consider(reaction.NanoUpdateTime)
	}
	if first == 0 {
		for _, t := range reaction.UpdateTimes {
			if t > 0 {
				consider(t * int64(time.Second))
			}
		}
	}
	return first
}

// reactionViewsLocked 从消息快照派生稳定、去重的回应展示。调用方持有 c.mu。
func (c *Controller) reactionViewsLocked(message coremodel.Message) []ReactionView {
	byType := map[string]ReactionView{}
	order := make([]string, 0, 4)
	orderTime := map[string]int64{}
	for _, snapshot := range message.Reactions {
		for _, reaction := range snapshot.Reactions {
			view, ok := byType[reaction.Type]
			if !ok {
				order = append(order, reaction.Type)
				view = ReactionView{Type: reaction.Type}
				if reaction.Type == "OK" {
					view.Emoji = "👍"
				}
			}
			if at := reactionFirstTime(reaction); at > 0 {
				if prev := orderTime[reaction.Type]; prev == 0 || at < prev {
					orderTime[reaction.Type] = at
				}
			}
			seen := map[string]bool{}
			for _, id := range append(append([]string(nil), reaction.UserIDs...), reaction.ChatterIDs...) {
				if id == "" || seen[id] {
					continue
				}
				seen[id] = true
				view.UserIDs = append(view.UserIDs, id)
				name := strings.TrimSpace(c.resolvedNames[id])
				if name == "" {
					name = id
				}
				view.Names = append(view.Names, name)
			}
			if reaction.Count < int32(len(view.UserIDs)) {
				view.Count = int32(len(view.UserIDs))
			} else {
				view.Count = reaction.Count
			}
			byType[reaction.Type] = view
		}
	}
	// 官方排序：首次回应时间升序；缺时间证据的排在已知时间之后并按类型名
	// 兜底，保证服务端返回顺序不稳定时展示仍确定性一致。
	sort.SliceStable(order, func(i, j int) bool {
		a, b := orderTime[order[i]], orderTime[order[j]]
		switch {
		case a > 0 && b > 0:
			if a != b {
				return a < b
			}
		case a > 0:
			return true
		case b > 0:
			return false
		}
		return order[i] < order[j]
	})
	views := make([]ReactionView, 0, len(order))
	for _, reactionType := range order {
		view := byType[reactionType]
		for _, selfType := range message.SelfReactionTypes {
			if selfType == reactionType {
				view.Self = true
			}
		}
		for _, id := range view.UserIDs {
			if id == c.accountID {
				view.Self = true
			}
		}
		views = append(views, view)
	}
	return views
}

func reactionSnapshotVersion(message coremodel.Message) int64 {
	var version int64
	for _, snapshot := range message.Reactions {
		if snapshot.NanoUpdateTime > version {
			version = snapshot.NanoUpdateTime
		}
	}
	return version
}

// hasSelfOKReaction 统一按钮与点击方向：本人状态或成员 ID 命中均视为已回应。
func hasSelfOKReaction(message coremodel.Message, accountID string) bool {
	for _, reactionType := range message.SelfReactionTypes {
		if reactionType == "OK" {
			return true
		}
	}
	for _, snapshot := range message.Reactions {
		for _, reaction := range snapshot.Reactions {
			if reaction.Type != "OK" {
				continue
			}
			for _, id := range append(append([]string(nil), reaction.UserIDs...), reaction.ChatterIDs...) {
				if accountID != "" && id == accountID {
					return true
				}
			}
		}
	}
	return false
}

// hasSelfReactionType 判定本人是否已有指定表情键回应：本人状态集合或快照
// 成员 ID 命中均视为已有（hasSelfOKReaction 的任意键版本）。
func hasSelfReactionType(message coremodel.Message, accountID, reactionType string) bool {
	for _, selfType := range message.SelfReactionTypes {
		if selfType == reactionType {
			return true
		}
	}
	for _, snapshot := range message.Reactions {
		for _, reaction := range snapshot.Reactions {
			if reaction.Type != reactionType {
				continue
			}
			for _, id := range append(append([]string(nil), reaction.UserIDs...), reaction.ChatterIDs...) {
				if accountID != "" && id == accountID {
					return true
				}
			}
		}
	}
	return false
}

func copyReactions(input []coremodel.MessageReaction) []coremodel.MessageReaction {
	output := make([]coremodel.MessageReaction, len(input))
	for i, snapshot := range input {
		output[i] = snapshot
		output[i].Reactions = make([]coremodel.Reaction, len(snapshot.Reactions))
		for j, reaction := range snapshot.Reactions {
			reaction.UserIDs = append([]string(nil), reaction.UserIDs...)
			reaction.ChatterIDs = append([]string(nil), reaction.ChatterIDs...)
			output[i].Reactions[j] = reaction
		}
	}
	return output
}

func (c *Controller) lookupActionMessageLocked(messageID string) (*chatRecord, int, coremodel.Message, bool) {
	for _, rec := range c.chats {
		for i := range rec.log {
			if rec.log[i].ID == messageID {
				return rec, i, rec.log[i], true
			}
		}
	}
	return nil, 0, coremodel.Message{}, false
}

// persistReactionSnapshot 只更新 content_json 中的回应字段，保留其余展示字段。
func (c *Controller) persistReactionSnapshot(ctx context.Context, accountID, chatID, messageID string, reactions []coremodel.MessageReaction, selfTypes []string) error {
	if c.store == nil {
		return nil
	}
	row, ok, err := c.store.GetMessage(ctx, accountID, chatID, messageID)
	if err != nil {
		return err
	}
	if !ok {
		return errors.New("message is unavailable in local storage")
	}
	var content storedMessageContent
	if row.ContentJSON != "" {
		if err := json.Unmarshal([]byte(row.ContentJSON), &content); err != nil {
			return err
		}
	}
	content.Reactions = reactions
	content.SelfReactionTypes = selfTypes
	content.ReactionsKnown = true
	encoded, err := json.Marshal(content)
	if err != nil {
		return err
	}
	row.ContentJSON = string(encoded)
	row.UpdatedAt = time.Now().UTC()
	return c.store.UpdateMessage(ctx, row)
}

// applyReactionSnapshotLocked 在持久化成功后发布内存快照。调用方持有 c.mu。
func (c *Controller) applyReactionSnapshotLocked(rec *chatRecord, index int, reactions []coremodel.MessageReaction, selfTypes []string) {
	rec.log[index].Reactions = copyReactions(reactions)
	rec.log[index].SelfReactionTypes = append([]string(nil), selfTypes...)
	rec.log[index].ReactionsKnown = true
	c.commitLocked()
}

func (c *Controller) reactionActionBusy(messageID string, busy bool) {
	c.mu.Lock()
	key := "reaction:" + messageID
	if busy {
		c.state.ActionBusy[key] = true
		c.state.ActionStatus = "回应处理中…"
	} else {
		delete(c.state.ActionBusy, key)
	}
	c.mu.Unlock()
	c.changed()
}

func (c *Controller) setActionStatus(status string) {
	c.mu.Lock()
	c.state.ActionStatus = status
	c.mu.Unlock()
	c.changed()
}

// ReactToMessage 根据本人 OK 状态新增或撤销；ReactToMessageWith 的 OK 薄封装。
func (c *Controller) ReactToMessage(ctx context.Context, messageID string) error {
	return c.ReactToMessageWith(ctx, messageID, "OK")
}

// ReactToMessageWith 根据本人对该表情键的状态新增或撤销；未知状态先拉取，
// 同一 messageID 与 OK 切换共享单飞。仅实现旧 OK 接口（ReactionClient）的
// 客户端只支持 OK 键并沿用旧通道。
func (c *Controller) ReactToMessageWith(ctx context.Context, messageID, reactionType string) error {
	messageID = strings.TrimSpace(messageID)
	reactionType = strings.TrimSpace(reactionType)
	if reactionType == "" {
		return errors.New("回应类型不能为空")
	}
	c.mu.Lock()
	client := c.client
	typeClient, typeCapable := client.(ReactionTypeClient)
	legacyClient, legacyCapable := client.(ReactionClient)
	rec, index, message, found := c.lookupActionMessageLocked(messageID)
	accountID, generation := c.accountID, c.generation
	connected := client != nil && client.State() == coremodel.Connected
	if !found {
		c.mu.Unlock()
		return errors.New("消息不存在，无法表态")
	}
	if (!typeCapable && !legacyCapable) || !connected {
		c.mu.Unlock()
		return errors.New("连接不可用或当前客户端不支持表态")
	}
	if !typeCapable && reactionType != "OK" {
		c.mu.Unlock()
		return errors.New("当前客户端不支持该表情回应")
	}
	if c.reactionBusy[messageID] {
		c.mu.Unlock()
		return errors.New("回应正在处理中，请稍候")
	}
	c.reactionBusy[messageID] = true
	c.state.ActionBusy["reaction:"+messageID] = true
	c.state.ActionStatus = "回应处理中…"
	c.mu.Unlock()
	c.changed()
	defer func() {
		c.mu.Lock()
		if c.generation == generation {
			delete(c.reactionBusy, messageID)
			delete(c.state.ActionBusy, "reaction:"+messageID)
		}
		c.mu.Unlock()
		c.changed()
	}()
	var pullClient ReactionPullClient
	if typeCapable {
		pullClient = typeClient
	} else {
		pullClient = legacyClient
	}
	if !message.ReactionsKnown {
		if err := c.pullAndApplyReactions(ctx, pullClient, client, accountID, generation, rec.chatID, messageID); err != nil {
			return err
		}
	}
	c.mu.Lock()
	if !c.connectionCurrentLocked(client, accountID, generation) {
		c.mu.Unlock()
		return context.Canceled
	}
	_, _, message, found = c.lookupActionMessageLocked(messageID)
	c.mu.Unlock()
	if !found {
		return errors.New("消息不存在，无法表态")
	}
	self := hasSelfReactionType(message, accountID, reactionType)
	var count int32
	var err error
	if !typeCapable {
		// 仅旧 OK 接口可用时沿用旧通道（此处 reactionType 必为 OK，见守卫）。
		if self {
			count, err = legacyClient.DeleteReaction(ctx, messageID)
		} else {
			count, err = legacyClient.PutReaction(ctx, messageID)
		}
	} else if self {
		count, err = typeClient.DeleteReactionType(ctx, messageID, reactionType)
	} else {
		count, err = typeClient.PutReactionType(ctx, messageID, reactionType)
	}
	if err != nil {
		c.logger.Warn("回应动作失败", "error", logging.RedactText(err.Error()))
		c.setActionStatus("回应操作失败，请重试")
		return errors.New("回应操作失败，请重试")
	}
	_ = count // 数量以随后持久化的列表快照为准。
	c.reactionUpdateMu.Lock()
	defer c.reactionUpdateMu.Unlock()
	c.mu.Lock()
	if !c.connectionCurrentLocked(client, accountID, generation) {
		c.mu.Unlock()
		return context.Canceled
	}
	rec, index, message, found = c.lookupActionMessageLocked(messageID)
	if !found {
		c.mu.Unlock()
		return errors.New("消息不存在，无法表态")
	}
	snapshots := copyReactions(message.Reactions)
	if len(snapshots) == 0 {
		snapshots = []coremodel.MessageReaction{{MessageID: messageID}}
	}
	snapshot := &snapshots[0]
	version := reactionSnapshotVersion(message)
	if local := c.selfReactionVersions[messageID]; local > version {
		version = local
	}
	version++
	snapshot.NanoUpdateTime = version
	c.selfReactionVersions[messageID] = version
	foundReaction := false
	for i := range snapshot.Reactions {
		reaction := &snapshot.Reactions[i]
		if reaction.Type != reactionType {
			continue
		}
		foundReaction = true
		ids := make([]string, 0, len(reaction.UserIDs)+len(reaction.ChatterIDs)+1)
		seen := map[string]bool{}
		hadSelf := false
		for _, id := range append(append([]string(nil), reaction.UserIDs...), reaction.ChatterIDs...) {
			if id == accountID && id != "" {
				hadSelf = true
			}
			if id != accountID && id != "" && !seen[id] {
				seen[id] = true
				ids = append(ids, id)
			}
		}
		// 幂等落定：若在途服务端增量事件已先反映本人增删，不得再次递增
		// 计数或重复扣减（2026-12-29 真机增量事件修复配套）。
		if !self {
			ids = append(ids, accountID)
			if !hadSelf {
				reaction.Count++
			}
		} else if hadSelf && reaction.Count > 0 {
			reaction.Count--
		}
		reaction.UserIDs = ids
		reaction.ChatterIDs = nil
		reaction.NanoUpdateTime = version
	}
	if !foundReaction && !self {
		snapshot.Reactions = append(snapshot.Reactions, coremodel.Reaction{Type: reactionType, Count: 1, UserIDs: []string{accountID}, NanoUpdateTime: version})
	}
	selfTypes := make([]string, 0, len(message.SelfReactionTypes)+1)
	for _, selfReactionType := range message.SelfReactionTypes {
		if selfReactionType != reactionType {
			selfTypes = append(selfTypes, selfReactionType)
		}
	}
	if !self {
		selfTypes = append(selfTypes, reactionType)
	}
	if err := c.persistReactionSnapshot(c.ctx, accountID, rec.chatID, messageID, snapshots, selfTypes); err != nil {
		c.mu.Unlock()
		c.logger.Warn("回应状态保存失败", "error", logging.RedactText(err.Error()))
		c.setActionStatus("回应状态保存失败，请重试")
		return errors.New("回应状态保存失败，请重试")
	}
	c.applyReactionSnapshotLocked(rec, index, snapshots, selfTypes)
	c.state.ActionStatus = "已撤销回应 " + reactionType
	if !self {
		c.state.ActionStatus = "已添加回应 " + reactionType
	}
	c.mu.Unlock()
	c.changed()
	return nil
}

// RefreshReactions 拉取列表与本人状态并按版本合并，失败不改变本地快照。
func (c *Controller) RefreshReactions(ctx context.Context, messageID string) error {
	messageID = strings.TrimSpace(messageID)
	c.mu.Lock()
	client := c.client
	reactionClient, capable := client.(ReactionClient)
	rec, _, _, found := c.lookupActionMessageLocked(messageID)
	accountID, generation := c.accountID, c.generation
	if !found {
		c.mu.Unlock()
		return errors.New("消息不存在，无法刷新回应")
	}
	if !capable || client == nil || client.State() != coremodel.Connected {
		c.mu.Unlock()
		return errors.New("连接不可用或当前客户端不支持回应")
	}
	if c.reactionBusy[messageID] {
		c.mu.Unlock()
		return errors.New("回应正在处理中，请稍候")
	}
	c.reactionBusy[messageID] = true
	chatID := rec.chatID
	c.mu.Unlock()
	c.reactionActionBusy(messageID, true)
	defer func() {
		c.mu.Lock()
		if c.generation == generation {
			delete(c.reactionBusy, messageID)
			delete(c.state.ActionBusy, "reaction:"+messageID)
		}
		c.mu.Unlock()
		c.changed()
	}()
	if err := c.pullAndApplyReactions(ctx, reactionClient, client, accountID, generation, chatID, messageID); err != nil {
		return err
	}
	c.setActionStatus("回应已刷新")
	return nil
}

func (c *Controller) pullAndApplyReactions(ctx context.Context, reactionClient ReactionPullClient, client Client, accountID string, generation uint64, chatID, messageID string) error {
	batch, err := reactionClient.PullReactions(ctx, messageID)
	if err != nil {
		c.logger.Warn("拉取回应失败", "error", logging.RedactText(err.Error()))
		c.setActionStatus("拉取回应失败，请重试")
		return errors.New("拉取回应失败，请重试")
	}
	c.reactionUpdateMu.Lock()
	defer c.reactionUpdateMu.Unlock()
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.connectionCurrentLocked(client, accountID, generation) {
		return context.Canceled
	}
	rec, index, message, found := c.lookupActionMessageLocked(messageID)
	if !found {
		return errors.New("消息不存在，无法刷新回应")
	}
	snapshots := copyReactions(message.Reactions)
	version := reactionSnapshotVersion(message)
	for _, incoming := range batch.MessageReactions {
		if incoming.MessageID == "" {
			incoming.MessageID = messageID
		}
		if incoming.MessageID != messageID {
			continue
		}
		replaced := false
		for i := range snapshots {
			if snapshots[i].MessageID == messageID {
				if !message.ReactionsKnown || incoming.NanoUpdateTime >= snapshots[i].NanoUpdateTime {
					snapshots[i] = incoming
				}
				replaced = true
				break
			}
		}
		if !replaced {
			snapshots = append(snapshots, incoming)
		}
		if incoming.NanoUpdateTime > version {
			version = incoming.NanoUpdateTime
		}
	}
	selfTypes := append([]string(nil), message.SelfReactionTypes...)
	hasOKStatus := false
	for _, status := range batch.SelfReactionStatus {
		statusMessageID := status.MessageID
		if statusMessageID == "" {
			statusMessageID = messageID
		}
		if statusMessageID != messageID || status.ReactionType != "OK" {
			continue
		}
		if status.NanoUpdateTime < c.selfReactionVersions[messageID] {
			continue
		}
		hasOKStatus = true
		c.selfReactionVersions[messageID] = status.NanoUpdateTime
		selfTypes = nil
		if !status.IsCancelled {
			selfTypes = append(selfTypes, "OK")
		}
	}
	if !hasOKStatus && message.ReactionsKnown {
		// 列表未给状态时仅从成员列表确认本人，避免清掉本地成功确认。
		selfTypes = nil
		for _, snapshot := range snapshots {
			for _, reaction := range snapshot.Reactions {
				if reaction.Type != "OK" {
					continue
				}
				for _, id := range append(append([]string(nil), reaction.UserIDs...), reaction.ChatterIDs...) {
					if id == accountID {
						selfTypes = []string{"OK"}
					}
				}
			}
		}
	}
	if snapshots == nil {
		snapshots = []coremodel.MessageReaction{}
	}
	if err := c.persistReactionSnapshot(c.ctx, accountID, chatID, messageID, snapshots, selfTypes); err != nil {
		c.logger.Warn("回应状态保存失败", "error", logging.RedactText(err.Error()))
		c.state.ActionStatus = "回应状态保存失败，请重试"
		return errors.New("回应状态保存失败，请重试")
	}
	c.applyReactionSnapshotLocked(rec, index, snapshots, selfTypes)
	return nil
}

// handleReactionEvent 仅更新回应快照；不追加消息、不增加未读、不上报已读。
func (c *Controller) handleReactionEvent(client Client, event coremodel.ReactionEvent) bool {
	if event.MessageID == "" {
		return false
	}
	c.reactionUpdateMu.Lock()
	defer c.reactionUpdateMu.Unlock()
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.client != client {
		return false
	}
	rec, index, message, found := c.lookupActionMessageLocked(event.MessageID)
	if !found {
		return false
	}
	version := reactionSnapshotVersion(message)
	if event.NanoUpdateTime <= version && message.ReactionsKnown && version != 0 {
		return false
	}
	snapshots := copyReactions(message.Reactions)
	snapshotIndex := -1
	for i := range snapshots {
		if snapshots[i].MessageID == event.MessageID {
			snapshotIndex = i
			break
		}
	}
	if snapshotIndex < 0 {
		snapshots = append(snapshots, coremodel.MessageReaction{MessageID: event.MessageID})
		snapshotIndex = len(snapshots) - 1
	}
	snapshot := &snapshots[snapshotIndex]
	// cmd 27 增量事件（2026-12-29 真机实测）：服务端只携带本次变更的回应
	// 类型，不得整表替换本地快照（否则后加的表情会覆盖先前表情，本地始终
	// 只剩一个）。按类型合并：已存在则更新，新类型追加；Count<=0 且无成员
	// 表示该类型已清空，仅移除该类型，其余类型保持不动。
	changedTypes := make([]string, 0, len(event.Reactions))
	for _, incomingReaction := range event.Reactions {
		incomingReaction.Type = strings.TrimSpace(incomingReaction.Type)
		if incomingReaction.Type == "" {
			continue
		}
		changedTypes = append(changedTypes, incomingReaction.Type)
		if incomingReaction.NanoUpdateTime == 0 {
			incomingReaction.NanoUpdateTime = event.NanoUpdateTime
		}
		position := -1
		for i := range snapshot.Reactions {
			if snapshot.Reactions[i].Type == incomingReaction.Type {
				position = i
				break
			}
		}
		cleared := incomingReaction.Count <= 0 && len(incomingReaction.UserIDs) == 0 && len(incomingReaction.ChatterIDs) == 0
		if cleared {
			if position >= 0 {
				snapshot.Reactions = append(snapshot.Reactions[:position], snapshot.Reactions[position+1:]...)
			}
			continue
		}
		if position >= 0 {
			snapshot.Reactions[position] = incomingReaction
		} else {
			snapshot.Reactions = append(snapshot.Reactions, incomingReaction)
		}
	}
	snapshot.UpdateTime = event.UpdateTime
	snapshot.NanoUpdateTime = event.NanoUpdateTime
	// 本人状态只按事件涉及的类型重算（事件无 self_reaction_status，成员 ID
	// 即权威），未涉及类型保持本地已确认集合。
	selfTypes := make([]string, 0, len(message.SelfReactionTypes)+len(changedTypes))
	seenSelf := map[string]bool{}
	for _, reactionType := range message.SelfReactionTypes {
		if seenSelf[reactionType] {
			continue
		}
		seenSelf[reactionType] = true
		selfTypes = append(selfTypes, reactionType)
	}
	for _, changedType := range changedTypes {
		hasSelf := false
		for _, reaction := range snapshot.Reactions {
			if reaction.Type != changedType {
				continue
			}
			for _, id := range append(append([]string(nil), reaction.UserIDs...), reaction.ChatterIDs...) {
				if c.accountID != "" && id == c.accountID {
					hasSelf = true
				}
			}
			break
		}
		if hasSelf {
			if !seenSelf[changedType] {
				seenSelf[changedType] = true
				selfTypes = append(selfTypes, changedType)
			}
			continue
		}
		filtered := selfTypes[:0]
		for _, reactionType := range selfTypes {
			if reactionType != changedType {
				filtered = append(filtered, reactionType)
			}
		}
		selfTypes = filtered
		delete(seenSelf, changedType)
	}
	if err := c.persistReactionSnapshot(c.ctx, c.accountID, rec.chatID, event.MessageID, snapshots, selfTypes); err != nil {
		c.logger.Warn("回应事件保存失败", "error", logging.RedactText(err.Error()))
		c.state.ActionStatus = "回应状态保存失败，请重试"
		return true
	}
	c.applyReactionSnapshotLocked(rec, index, snapshots, selfTypes)
	return true
}

// BeginReply 从活动会话缓存或本地存储建立引用摘要，不触发网络查询。
func (c *Controller) BeginReply(messageID string) error {
	messageID = strings.TrimSpace(messageID)
	c.mu.Lock()
	if c.state.ActiveReply != nil && c.state.ActiveReply.MessageID == messageID {
		c.mu.Unlock()
		return nil
	}
	rec := c.chats[c.state.ActiveChatID]
	if rec == nil {
		c.mu.Unlock()
		return errors.New("请先选择消息所在会话")
	}
	var message coremodel.Message
	found := false
	for _, cached := range rec.log {
		if cached.ID == messageID {
			message, found = cached, true
			break
		}
	}
	if !found && c.store != nil {
		row, ok, err := c.store.GetMessage(c.ctx, c.accountID, rec.chatID, messageID)
		if err == nil && ok {
			message, err = messageFromStore(row)
			found = err == nil
		}
	}
	if !found {
		c.mu.Unlock()
		return errors.New("消息不存在，无法引用")
	}
	name := strings.TrimSpace(message.SenderName)
	if message.SenderID == c.accountID {
		name = "你"
	} else if name == "" {
		name = strings.TrimSpace(c.resolvedNames[message.SenderID])
	}
	if name == "" {
		name = message.SenderID
	}
	text := replyPreviewText(message)
	rootID := message.RootID
	if rootID == "" {
		rootID = message.ID
	}
	if previous := c.state.ActiveReply; previous != nil {
		key := rec.chatID + "/" + previous.MessageID
		if c.state.Draft == "" {
			delete(c.replyDrafts, key)
		} else {
			c.replyDrafts[key] = c.state.Draft
		}
	}
	c.state.ActiveReply = &ReplyReference{MessageID: messageID, RootID: rootID, SenderName: name, Text: text, ThreadID: message.ThreadID}
	c.replies[rec.chatID] = c.state.ActiveReply
	key := rec.chatID + "/" + messageID
	if draft, ok := c.replyDrafts[key]; ok {
		c.state.Draft = draft
	}
	c.commitLocked()
	c.mu.Unlock()
	c.changed()
	return nil
}

// CancelReply 保存当前目标回复草稿并恢复主草稿（仅活动会话）。
func (c *Controller) CancelReply() {
	c.mu.Lock()
	chatID := c.state.ActiveChatID
	if reply := c.state.ActiveReply; reply != nil && chatID != "" {
		key := chatID + "/" + reply.MessageID
		if c.state.Draft == "" {
			delete(c.replyDrafts, key)
		} else {
			c.replyDrafts[key] = c.state.Draft
		}
	}
	c.state.ActiveReply = nil
	if chatID != "" {
		delete(c.replies, chatID)
		c.state.Draft = c.drafts[chatID]
	}
	c.commitLocked()
	c.mu.Unlock()
	c.changed()
}

// ForwardMessage 转发到已登记会话；失败不创建任何目标消息。
func (c *Controller) ForwardMessage(ctx context.Context, messageID, targetChatID string) error {
	messageID, targetChatID = strings.TrimSpace(messageID), strings.TrimSpace(targetChatID)
	c.mu.Lock()
	client := c.client
	forwardClient, capable := client.(ForwardClient)
	_, _, _, found := c.lookupActionMessageLocked(messageID)
	_, targetFound := c.chats[targetChatID]
	accountID, generation := c.accountID, c.generation
	if !found {
		c.mu.Unlock()
		return errors.New("消息不存在，无法转发")
	}
	if !targetFound {
		c.mu.Unlock()
		return errors.New("请选择已登记的转发会话")
	}
	if !capable || client == nil || client.State() != coremodel.Connected {
		c.mu.Unlock()
		return errors.New("连接不可用或当前客户端不支持转发")
	}
	if c.forwardBusy[messageID] {
		c.mu.Unlock()
		return errors.New("转发正在处理中，请稍候")
	}
	c.forwardBusy[messageID] = true
	key := "forward:" + messageID
	c.state.ActionBusy[key] = true
	c.state.ActionStatus = "转发处理中…"
	c.mu.Unlock()
	c.changed()
	defer func() {
		c.mu.Lock()
		if c.generation == generation {
			delete(c.forwardBusy, messageID)
			delete(c.state.ActionBusy, key)
		}
		c.mu.Unlock()
		c.changed()
	}()
	result, err := forwardClient.ForwardMessage(ctx, messageID, []string{targetChatID}, false, "zh-CN")
	if err == nil {
		resultID := strings.TrimSpace(result[targetChatID])
		if resultID == "" || strings.HasPrefix(resultID, "-") {
			err = errors.New("转发结果未确认")
		}
	}
	if err != nil {
		c.logger.Warn("消息转发失败", "error", logging.RedactText(err.Error()))
		c.setActionStatus("转发失败，请重试")
		return errors.New("转发失败，请重试")
	}
	c.mu.Lock()
	current := c.connectionCurrentLocked(client, accountID, generation)
	if current {
		targetName := targetChatID
		if target := c.chats[targetChatID]; target != nil && strings.TrimSpace(target.name) != "" {
			targetName = target.name
		}
		c.state.ActionStatus = "已转发到 " + targetName
	}
	c.mu.Unlock()
	if !current {
		return context.Canceled
	}
	c.changed()
	return nil
}

// Disconnect closes the active websocket and records the terminal UI state.
func (c *Controller) Disconnect() error {
	c.mu.Lock()
	client := c.client
	cancel := c.runCancel
	c.runCancel = nil
	c.runCtx = nil
	c.stopCatchupLocked()
	c.downAt = time.Now().UTC()
	c.connecting = false
	c.state.Busy = false
	c.state.Connection = coremodel.Disconnected
	c.state.Status = "Disconnected."
	c.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	var err error
	if client != nil {
		err = client.Disconnect()
	}
	c.changed()
	return err
}

// SignOut disconnects, clears persisted credentials, and resets presentation.
func (c *Controller) SignOut(ctx context.Context) error {
	if err := c.Disconnect(); err != nil {
		return err
	}
	if c.auth == nil {
		return errors.New("authentication is unavailable")
	}
	if err := c.auth.SignOut(ctx); err != nil {
		c.update(func(s *State) { s.Status = "Could not clear saved credentials." })
		return err
	}
	c.mu.Lock()
	c.generation++
	c.client = nil
	c.session = coremodel.SessionData{}
	c.accountID = ""
	c.state.SignedIn = false
	c.state.Identity = initialIdentity
	c.state.Transcript = initialTranscript
	c.state.Draft = ""
	c.state.ActiveChatID = ""
	c.resetChatsLocked()
	c.state.Status = "Signed out."
	c.mu.Unlock()
	c.changed()
	return nil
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
	})
	return nil
}

// Close releases background work. It is safe to call more than once.
func (c *Controller) Close() error {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil
	}
	c.closed = true
	client := c.client
	cancel := c.runCancel
	c.runCancel = nil
	c.runCtx = nil
	c.stopCatchupLocked()
	c.mu.Unlock()
	c.cancel()
	if cancel != nil {
		cancel()
	}
	if client != nil {
		return client.Disconnect()
	}
	return nil
}

// toggleChatMuteRequest 在锁外发起 cmd 60 会话设置请求（iter-020 M1）；
// 能力断言失败按不支持返回错误，不在守卫外悄悄降级。
func (c *Controller) toggleChatMuteRequest(ctx context.Context, client Client, chatID string, remind bool) (bool, error) {
	settingClient, capable := client.(ChatSettingClient)
	if !capable {
		return false, errors.New("当前客户端不支持免打扰切换")
	}
	return settingClient.PatchChatSetting(ctx, chatID, remind)
}

// ToggleChatMute 切换会话免打扰（iter-020 M1，cmd 60 PATCH_CHAT_SETTING）：
// 目标 remind = rec.muted（当前免打扰 true ⇒ 请求开启提醒 is_remind=true），
// 成功以响应权威 is_remind 回写 rec.muted（!confirmed）并提交列表投影；
// 失败仅 Warn 脱敏日志与中文反馈，不改本地状态（禁静默兜底）。
// 守卫与单飞沿用既有动作模式：连接可用、会话已登记、muteBusy 单飞，
// defer 清理带 generation 保护（镜像 forwardBusy）。
func (c *Controller) ToggleChatMute(ctx context.Context, chatID string) error {
	chatID = strings.TrimSpace(chatID)
	c.mu.Lock()
	client := c.client
	rec, registered := c.chats[chatID]
	accountID, generation := c.accountID, c.generation
	connected := client != nil && client.State() == coremodel.Connected
	if !connected {
		c.mu.Unlock()
		return errors.New("连接不可用，无法切换免打扰")
	}
	if !registered || rec == nil {
		c.mu.Unlock()
		return errors.New("请选择已登记的会话，无法切换免打扰")
	}
	if c.muteBusy[chatID] {
		c.mu.Unlock()
		return errors.New("免打扰切换正在处理中，请稍候")
	}
	c.muteBusy[chatID] = true
	key := "mute:" + chatID
	c.state.ActionBusy[key] = true
	c.state.ActionStatus = "免打扰切换处理中…"
	c.mu.Unlock()
	c.changed()
	defer func() {
		c.mu.Lock()
		if c.generation == generation {
			delete(c.muteBusy, chatID)
			delete(c.state.ActionBusy, key)
		}
		c.mu.Unlock()
		c.changed()
	}()
	remind := rec.muted
	confirmed, err := c.toggleChatMuteRequest(ctx, client, chatID, remind)
	if err != nil {
		c.logger.Warn("免打扰切换失败", "error", logging.RedactText(err.Error()))
		c.setActionStatus("免打扰切换失败，请重试")
		return errors.New("免打扰切换失败，请重试")
	}
	c.mu.Lock()
	current := c.connectionCurrentLocked(client, accountID, generation)
	if current {
		if rec := c.chats[chatID]; rec != nil {
			rec.muted = !confirmed
		}
		if confirmed {
			c.state.ActionStatus = "已开启提醒"
		} else {
			c.state.ActionStatus = "已开启免打扰"
		}
		c.commitLocked()
	}
	c.mu.Unlock()
	if !current {
		return context.Canceled
	}
	c.changed()
	return nil
}

// toggleChatMuteAtAllRequest 在锁外发起 cmd 60 会话设置请求（iter-020 M2，
// IS_MUTE_AT_ALL 变体）；能力断言失败按不支持返回错误，不在守卫外悄悄降级。
func (c *Controller) toggleChatMuteAtAllRequest(ctx context.Context, client Client, chatID string, mute bool) (bool, error) {
	atAllClient, capable := client.(ChatMuteAtAllClient)
	if !capable {
		return false, errors.New("当前客户端不支持@所有人免打扰切换")
	}
	return atAllClient.PatchChatMuteAtAll(ctx, chatID, mute)
}

// ToggleChatMuteAtAll 切换群"@所有人的消息不提示"（iter-020 M2，cmd 60
// PATCH_CHAT_SETTING 的 IS_MUTE_AT_ALL 变体）：仅群聊（群组/话题群）支持，
// 非群返回"仅群聊支持"类错误；请求值取目标态 = 当前 rec.muteAtAll 取反
// （is_mute_at_all 即开关本身，与 M1 的 is_remind 双名语义不同），成功以
// 响应权威 is_mute_at_all 回写 rec.muteAtAll 并提交列表投影；失败仅 Warn
// 脱敏日志与中文反馈，不改本地状态（禁静默兜底）。守卫与单飞沿用既有
// 动作模式：连接可用、会话已登记、muteAtAllBusy 单飞，defer 清理带
// generation 保护（镜像 muteBusy）。rec.muteAtAll 为内存派生（不落库，
// 重启不恢复，默认 false；权威恢复依赖后续 cmd 62 会话设置拉取）。
func (c *Controller) ToggleChatMuteAtAll(ctx context.Context, chatID string) error {
	chatID = strings.TrimSpace(chatID)
	c.mu.Lock()
	client := c.client
	rec, registered := c.chats[chatID]
	accountID, generation := c.accountID, c.generation
	connected := client != nil && client.State() == coremodel.Connected
	if !connected {
		c.mu.Unlock()
		return errors.New("连接不可用，无法切换@所有人免打扰")
	}
	if !registered || rec == nil {
		c.mu.Unlock()
		return errors.New("请选择已登记的会话，无法切换@所有人免打扰")
	}
	if rec.chatType != coremodel.ChatTypeGroup && rec.chatType != coremodel.ChatTypeTopicGroup {
		c.mu.Unlock()
		return errors.New("仅群聊支持@所有人的消息不提示")
	}
	if c.muteAtAllBusy[chatID] {
		c.mu.Unlock()
		return errors.New("@所有人免打扰切换正在处理中，请稍候")
	}
	c.muteAtAllBusy[chatID] = true
	key := "muteAtAll:" + chatID
	c.state.ActionBusy[key] = true
	c.state.ActionStatus = "@所有人免打扰切换处理中…"
	c.mu.Unlock()
	c.changed()
	defer func() {
		c.mu.Lock()
		if c.generation == generation {
			delete(c.muteAtAllBusy, chatID)
			delete(c.state.ActionBusy, key)
		}
		c.mu.Unlock()
		c.changed()
	}()
	mute := !rec.muteAtAll
	confirmed, err := c.toggleChatMuteAtAllRequest(ctx, client, chatID, mute)
	if err != nil {
		c.logger.Warn("@所有人免打扰切换失败", "error", logging.RedactText(err.Error()))
		c.setActionStatus("@所有人免打扰切换失败，请重试")
		return errors.New("@所有人免打扰切换失败，请重试")
	}
	c.mu.Lock()
	current := c.connectionCurrentLocked(client, accountID, generation)
	if current {
		if rec := c.chats[chatID]; rec != nil {
			rec.muteAtAll = confirmed
		}
		if confirmed {
			c.state.ActionStatus = "已不提示@所有人的消息"
		} else {
			c.state.ActionStatus = "已恢复@所有人的消息提醒"
		}
		c.commitLocked()
	}
	c.mu.Unlock()
	if !current {
		return context.Canceled
	}
	c.changed()
	return nil
}
