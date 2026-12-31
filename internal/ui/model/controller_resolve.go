package model

import (
	"strings"

	"github.com/billgone/feicraft/internal/feishu"
	"github.com/billgone/feicraft/internal/logging"
	coremodel "github.com/billgone/feicraft/internal/model"
	pbentities "github.com/billgone/feicraft/internal/pb/entities/entities"
	"github.com/billgone/feicraft/internal/store"
)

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
