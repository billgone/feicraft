package model

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"time"

	"github.com/billgone/feicraft/internal/logging"
	coremodel "github.com/billgone/feicraft/internal/model"
)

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
