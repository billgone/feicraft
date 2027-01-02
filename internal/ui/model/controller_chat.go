package model

import (
	"context"
	"errors"
	"strings"

	coremodel "github.com/billgone/feicraft/internal/model"
	"github.com/billgone/feicraft/internal/store"
)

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
	reload := c.prepareChatWindowReloadLocked(chatID)
	c.mu.Unlock()
	c.loadChatWindowReload(c.ctx, &reload)
	c.mu.Lock()
	if reload.needed && (reload.accountID != c.accountID || reload.generation != c.generation) {
		c.mu.Unlock()
		return context.Canceled
	}
	rec := c.chatLocked(chatID)
	c.applyChatWindowReloadLocked(chatID, reload)
	if name != "" {
		rec.name = name
	}
	rec.chatType = coremodel.ChatTypeP2P
	client, accountID, generation := c.client, c.accountID, c.generation
	c.scheduleChatResolveLocked(chatID, client, accountID, generation)
	// 草稿、引用与详情跟随会话；切出时按访问 LRU 裁剪/清空旧窗口。
	c.deactivateActiveChatLocked(chatID, c.accountID)
	c.restoreActiveComposerDraftLocked(chatID)
	c.state.ActiveChatID = chatID
	c.state.Transcript = transcriptOf(rec.lines)
	c.state.CanLoadEarlier = c.store != nil && rec.hasEarlier
	c.commitLocked()
	// 会话激活补拉（M4b）：对窗口消息收集发送者（含缓存命中用户）。
	var senderIDs []string
	chattersCapable := false
	if client != nil && client.State() == coremodel.Connected &&
		c.connectionCurrentLocked(client, accountID, generation) {
		if rec := c.chats[chatID]; rec != nil {
			if _, hasChatters := client.(ChattersClient); hasChatters {
				chattersCapable = true
				senderIDs = c.collectUnresolvedSendersLocked(rec.log, accountID, true)
			}
		}
		c.scheduleMessageStateRefreshLocked(chatID, client, accountID, generation)
	}
	c.mu.Unlock()
	c.changed()
	if chattersCapable && len(senderIDs) > 0 {
		go c.resolveMemberNames(client, accountID, generation, senderIDs, []string{chatID})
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
			delete(c.replyDraftModels, key)
		} else {
			c.replyDrafts[key] = c.state.Draft
			c.replyDraftModels[key] = c.state.DraftModel.Clone()
		}
		return
	}
	if c.state.Draft == "" {
		delete(c.drafts, chatID)
		delete(c.draftModels, chatID)
	} else {
		c.drafts[chatID] = c.state.Draft
		c.draftModels[chatID] = c.state.DraftModel.Clone()
	}
}

// restoreActiveComposerDraftLocked 恢复目标会话主草稿与回复草稿。
func (c *Controller) restoreActiveComposerDraftLocked(chatID string) {
	c.state.ActiveReply = c.replies[chatID]
	if reply := c.state.ActiveReply; reply != nil {
		key := chatID + "/" + reply.MessageID
		if draft, ok := c.replyDrafts[key]; ok {
			c.state.Draft = draft
			c.state.DraftModel = composerDraftOrPlain(c.replyDraftModels[key], draft)
			return
		}
	}
	c.state.Draft = c.drafts[chatID]
	c.state.DraftModel = composerDraftOrPlain(c.draftModels[chatID], c.state.Draft)
}

func composerDraftOrPlain(draft coremodel.ComposerDraft, text string) coremodel.ComposerDraft {
	if draft.Text != text {
		return coremodel.ComposerDraft{Text: text}
	}
	return draft.Clone()
}

// SelectChat 把会话切换为活动会话：清零未读（内存与持久化投影）并把消息区
// 渲染成该会话的记录。解锁后只使用锁内复制出的数据，不读取会话登记项。
func (c *Controller) SelectChat(chatID string) error {
	chatID = strings.TrimSpace(chatID)
	if chatID == "" {
		return errors.New("chat ID is required")
	}
	// 目标会话若因 LRU 清空或非活动裁剪，先在锁外从 SQLite 重载。
	c.mu.Lock()
	reload := c.prepareChatWindowReloadLocked(chatID)
	c.mu.Unlock()
	c.loadChatWindowReload(c.ctx, &reload)
	c.mu.Lock()
	rec, ok := c.chats[chatID]
	c.applyChatWindowReloadLocked(chatID, reload)
	var last coremodel.Message
	hasLast := false
	if ok {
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
	// 草稿、引用与详情跟随会话；切出时按访问 LRU 裁剪/清空旧窗口。
	c.deactivateActiveChatLocked(chatID, c.accountID)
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
	if client != nil && client.State() == coremodel.Connected &&
		c.connectionCurrentLocked(client, accountID, generation) {
		if _, hasChatters := client.(ChattersClient); hasChatters && ok {
			senderIDs = c.collectUnresolvedSendersLocked(rec.log, accountID, true)
		}
		// M4a：状态刷新与旧格式行回填由统一调度器合并为一次 cmd43。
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
	if len(merged) > maxChatWindowLines {
		merged = append([]coremodel.Message(nil), merged[len(merged)-maxChatWindowLines:]...)
	}
	rec.log = merged
	// 锚点增长窗口：加载更早必须可见，但驻留窗口受硬上限约束。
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
	c.scheduleMessageRefreshLocked(chatID, client, accountID, generation, false)
}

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
