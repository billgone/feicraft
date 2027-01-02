package model

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/billgone/feicraft/internal/feishu"
	coremodel "github.com/billgone/feicraft/internal/model"
)

// cloneActionState 深拷贝动作投影，避免 UI 与后台消费者共享 map/slice/指针。
func cloneActionState(state State) State {
	state.DraftModel = state.DraftModel.Clone()
	sourceFlagged := state.FlaggedMessages
	sourcePinned := state.PinnedMessages
	sourcePinInfos := state.PinInfos
	sourceSticky := state.StickyPins
	sourceTranslations := state.Translations
	sourceRemoved := state.RemovedMessages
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
		thread.DraftModel = thread.DraftModel.Clone()
		if thread.Root != nil {
			root := *thread.Root
			thread.Root = &root
		}
		thread.Replies = append([]coremodel.Message(nil), thread.Replies...)
		state.ActiveThread = &thread
	}
	state.FlaggedMessages = cloneMessageMenuBoolMap(sourceFlagged)
	state.PinnedMessages = cloneMessageMenuStringMap(sourcePinned)
	state.PinInfos = cloneMessageMenuPinInfos(sourcePinInfos)
	state.StickyPins = cloneMessageMenuBoolMap(sourceSticky)
	state.Translations = cloneMessageMenuTranslations(sourceTranslations)
	state.RemovedMessages = cloneMessageMenuBoolMap(sourceRemoved)
	return state
}

func (c *Controller) changed() {
	c.mu.Lock()
	listener := c.onChange
	if listener == nil {
		c.mu.Unlock()
		return
	}
	state := cloneActionState(c.state)
	c.mu.Unlock()
	listener(state)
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
	c.enforceAuxiliaryCacheLimitsLocked()
	accountID := c.accountID
	c.pruneRemovedMessagesLocked(accountID)
	c.projectMessageMenuStateLocked()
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
			LastActive: chatRecordLastActive(rec), MemberCount: rec.memberCount,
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
	if !last.CreatedAt.IsZero() {
		rec.lastActive = last.CreatedAt
	}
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
	c.inactiveWindowLRU = nil
	c.resolvedNameOrder = nil
	c.resolvedProfileOrder = nil
	c.memberAttemptOrder = nil
	c.profileFailureOrder = nil
	c.profileGenOrder = nil
	c.stateRefreshOrder = nil
	c.resolvedNames = map[string]string{}
	c.resolvedProfiles = map[string]feishu.Profile{}
	c.resolving = map[string]bool{}
	c.memberAttempts = map[string]struct{}{}
	c.mentionBackfillAttempts = map[string]struct{}{}
	c.state.Chats = nil
	c.state.ActiveReactions = map[string][]ReactionView{}
	c.state.ActionBusy = map[string]bool{}
	c.state.ActiveReply = nil
	c.threadViewGeneration++
	c.state.ActiveThread = nil
	c.state.ActiveReplyDrafts = map[string]bool{}
	c.selfReactionVersions = map[string]int64{}
	c.reactionBusy = map[string]bool{}
	c.forwardBusy = map[string]bool{}
	c.muteBusy = map[string]bool{}
	c.muteAtAllBusy = map[string]bool{}
	c.messageMenuBusy = map[string]bool{}
	c.flaggedMessages = map[string]bool{}
	c.pinnedMessages = map[string]string{}
	c.pinChats = map[string]string{}
	c.pinInfos = map[string]MessagePinInfo{}
	c.stickyPins = map[string]bool{}
	c.translations = map[string]MessageTranslation{}
	c.removedMessages = map[string]bool{}
	c.state.FlaggedMessages = map[string]bool{}
	c.state.PinnedMessages = map[string]string{}
	c.state.PinInfos = map[string]MessagePinInfo{}
	c.state.StickyPins = map[string]bool{}
	c.state.Translations = map[string]MessageTranslation{}
	c.state.RemovedMessages = map[string]bool{}
	c.flagCount = 0
	c.flaggedChats = map[string]bool{}
	c.profileGen = map[string]uint64{}
	c.stateRefreshGen = map[string]uint64{}
	c.messageRefreshInFlight = map[string]messageRefreshFlight{}
	c.drafts = map[string]string{}
	c.draftModels = map[string]coremodel.ComposerDraft{}
	c.replyDrafts = map[string]string{}
	c.replyDraftModels = map[string]coremodel.ComposerDraft{}
	c.threadDrafts = map[string]string{}
	c.threadDraftModels = map[string]coremodel.ComposerDraft{}
	c.state.DraftModel = coremodel.ComposerDraft{}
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

// messageIsSystem 判断消息是否为系统消息：判别器锚定模型层 Kind 字段
// （coremodel.MessageKindSystem，与会话列表 UI 的 isSystem 派生、预览
// 前缀豁免同一字段），不按 sender_id 硬编码系统发送者 id。
func messageIsSystem(message coremodel.Message) bool {
	return message.Kind == coremodel.MessageKindSystem
}
