package model

import (
	"context"
	"strings"
	"time"

	"github.com/billgone/feicraft/internal/feishu"
	"github.com/billgone/feicraft/internal/logging"
	coremodel "github.com/billgone/feicraft/internal/model"
	"github.com/billgone/feicraft/internal/store"
)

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
