package model

import (
	"context"
	"errors"
	"sort"
	"strings"

	"github.com/billgone/feicraft/internal/logging"
	coremodel "github.com/billgone/feicraft/internal/model"
)

// ForwardTargetView 是转发弹窗“最近对话”的官方最近转发+最近访问投影。
type ForwardTargetView struct {
	ID          string
	Name        string
	Kind        int // 1=会话，2=用户/机器人
	CrossTenant bool
	Crypto      bool
	Timestamp   int64
	MemberCount int32
	Bot         bool
}

// RecentForwardTargets 并行读取官方 cmd 2498/2499，按 timestamp 降序去重，
// 形成截图中的单一“最近对话”分组。能力缺失或请求失败显式报错。
func (c *Controller) RecentForwardTargets(ctx context.Context) ([]ForwardTargetView, error) {
	c.mu.Lock()
	client := c.client
	recent, capable := client.(RecentForwardClient)
	connected := client != nil && client.State() == coremodel.Connected
	c.mu.Unlock()
	if !capable || !connected {
		return nil, errors.New("连接不可用或当前客户端不支持最近转发")
	}
	transmitted, transmitErr := recent.GetRecentTransmitTargetsV2(ctx, 30)
	visited, visitErr := recent.GetRecentVisitTargetsV2(ctx, 30)
	if transmitErr != nil {
		return nil, errors.New("最近转发加载失败")
	}
	if visitErr != nil {
		return nil, errors.New("最近访问加载失败")
	}
	combined := append(transmitted, visited...)
	// HTTP 最近目标可能只返回 id；按 id 批量补查 cmd 64 会话资料，避免弹窗
	// 出现空白名行。补查失败显式记录，未解析目标在下方过滤。
	missing := make([]string, 0)
	seenMissing := map[string]bool{}
	for _, item := range combined {
		if item.Kind == 1 && strings.TrimSpace(item.Name) == "" && item.ID != "" && !seenMissing[item.ID] {
			seenMissing[item.ID] = true
			missing = append(missing, item.ID)
		}
	}
	if len(missing) > 0 {
		infos, err := client.PullChats(ctx, missing)
		if err != nil {
			c.logger.Warn("最近目标会话资料补全失败", "component", "controller", "error", logging.RedactText(err.Error()))
		} else {
			byID := make(map[string]coremodel.ChatInfo, len(infos))
			for _, info := range infos {
				byID[info.ID] = info
			}
			for i := range combined {
				if info, ok := byID[combined[i].ID]; ok {
					combined[i].Name = info.Name
					combined[i].MemberCount = info.MemberCount
				}
			}
		}
	}
	sort.SliceStable(combined, func(i, j int) bool { return combined[i].Timestamp > combined[j].Timestamp })
	seen := map[string]bool{}
	out := make([]ForwardTargetView, 0, len(combined))
	for _, item := range combined {
		if item.ID == "" || seen[item.ID] || strings.TrimSpace(item.Name) == "" {
			continue
		}
		seen[item.ID] = true
		out = append(out, ForwardTargetView{ID: item.ID, Name: item.Name, Kind: item.Kind, CrossTenant: item.CrossTenant, Crypto: item.Crypto, Timestamp: item.Timestamp, MemberCount: item.MemberCount, Bot: item.Bot})
	}
	return out, nil
}

// CurrentGroupUnselectableUserIDs 返回官方建群选择器明确禁选的当前用户与
// 当前单聊对端（不是全体群成员）。
func (c *Controller) CurrentGroupUnselectableUserIDs() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := []string{}
	if c.accountID != "" {
		out = append(out, c.accountID)
	}
	rec := c.chats[c.state.ActiveChatID]
	if rec == nil || rec.chatType != coremodel.ChatTypeP2P {
		return out
	}
	for _, message := range rec.log {
		if message.SenderID != "" && message.SenderID != c.accountID {
			out = append(out, message.SenderID)
			break
		}
	}
	return out
}
