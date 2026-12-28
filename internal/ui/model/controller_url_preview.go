package model

import (
	"context"
	"strings"

	"github.com/qiangyt/FeiCraft/internal/logging"
	coremodel "github.com/qiangyt/FeiCraft/internal/model"
)

// 链接预览标题拉取（iter-023 方案 C 第二阶段，cmd 3845）：会话激活时对
// 窗口内"带挂点且无标题"的消息批量拉取预览实体，更新内存行、转录并落库。
// 官方命令号与结构见 internal/feishu/url_preview.go；失败可重试（不登记
// 防重，与历史回填失败语义一致，AGENTS.md #19 禁静默兜底）。

// URLPreviewClient 是可选的预览实体拉取能力；生产 feishu.Client 实现，
// 旧测试替身缺省跳过。chatID 用于客户端侧日志与未来校验，协议请求不携带。
type URLPreviewClient interface {
	PullURLPreviews(context.Context, string, []coremodel.URLPreview) ([]coremodel.URLPreview, error)
}

// scheduleURLPreviewRefresh 非锁版批量触发：连接就绪/补收完成后对相关会
// 话安排预览拉取（恢复态的活动会话不经 SelectChat，真机 2026-12-28 实证
// 3845 从未发出——标题永远缺失）。对 candidates 为空的会话内部自动跳过。
func (c *Controller) scheduleURLPreviewRefresh(client Client, accountID string, generation uint64, chatIDs []string) {
	c.mu.Lock()
	for _, chatID := range chatIDs {
		c.scheduleURLPreviewRefreshLocked(chatID, client, accountID, generation)
	}
	c.mu.Unlock()
}

// chatIDsNeedingURLPreviewLocked 收集登记表中需要预览刷新的会话（任一消息
// 带挂点无标题，或为无挂点的链接文本行）。调用方必须持有 c.mu。
func (c *Controller) chatIDsNeedingURLPreviewLocked() []string {
	var out []string
	for chatID, rec := range c.chats {
		if rec == nil {
			continue
		}
		for i := range rec.log {
			message := &rec.log[i]
			if len(message.URLPreviews) > 0 {
				for j := range message.URLPreviews {
					if strings.TrimSpace(message.URLPreviews[j].Title) == "" && message.URLPreviews[j].URL != "" {
						out = append(out, chatID)
						break
					}
				}
			} else if message.ID != "" && len(coremodel.ExtractMessageURLs(message.Text)) > 0 {
				out = append(out, chatID)
			}
			if len(out) > 0 && out[len(out)-1] == chatID {
				break
			}
		}
	}
	return out
}

// urlPreviewCandidatesLocked 收集会话窗口内待拉取的预览挂点：a) 已有挂点
// 但无标题（cmd 3845 回填标题）；b) 旧链接行（无挂点、文本含 http(s) URL，
// 真机 2026-12-28 缺陷：本地旧行无挂点投影，链接消息永远渲染为蓝色文本）
// 以 URL-only 挂点直查。按 URL 全局去重，返回去重挂点与需要刷新的消息 ID。
// 调用方必须持有 c.mu。
func (c *Controller) urlPreviewCandidatesLocked(chatID string, rec *chatRecord) ([]coremodel.URLPreview, []string) {
	var points []coremodel.URLPreview
	seen := make(map[string]struct{})
	var messageIDs []string
	for i := range rec.log {
		message := &rec.log[i]
		if message.ID == "" {
			continue
		}
		needs := false
		for j := range message.URLPreviews {
			preview := &message.URLPreviews[j]
			if strings.TrimSpace(preview.Title) != "" || preview.URL == "" {
				continue
			}
			key := chatID + "/" + message.ID + "/" + preview.URL
			if _, attempted := c.urlPreviewAttempts[key]; attempted {
				continue
			}
			if _, dup := seen[preview.URL]; !dup {
				seen[preview.URL] = struct{}{}
				points = append(points, *preview)
			}
			needs = true
		}
		if len(message.URLPreviews) == 0 {
			for _, url := range coremodel.ExtractMessageURLs(message.Text) {
				key := chatID + "/" + message.ID + "/" + url
				if _, attempted := c.urlPreviewAttempts[key]; attempted {
					continue
				}
				if _, dup := seen[url]; !dup {
					seen[url] = struct{}{}
					points = append(points, coremodel.URLPreview{URL: url})
				}
				needs = true
			}
		}
		if needs {
			messageIDs = append(messageIDs, message.ID)
		}
	}
	return points, messageIDs
}

// scheduleURLPreviewRefreshLocked 为会话窗口安排一次预览拉取（会话级
// in-flight 防并发；新代际/重连后由 resetChatsLocked 清空）。调用方必须
// 持有 c.mu。
func (c *Controller) scheduleURLPreviewRefreshLocked(chatID string, client Client, accountID string, generation uint64) {
	if client == nil || client.State() != coremodel.Connected || !c.connectionCurrentLocked(client, accountID, generation) {
		return
	}
	if _, ok := client.(URLPreviewClient); !ok {
		return
	}
	if c.urlPreviewInFlight[chatID] {
		return
	}
	rec := c.chats[chatID]
	if rec == nil {
		return
	}
	points, messageIDs := c.urlPreviewCandidatesLocked(chatID, rec)
	if len(points) == 0 {
		return
	}
	c.urlPreviewInFlight[chatID] = true
	c.logger.Info("链接预览拉取开始", "chat_id", chatID, "points", len(points), "messages", len(messageIDs))
	go c.refreshURLPreviewTitles(client, accountID, generation, chatID, points, messageIDs)
}

// refreshURLPreviewTitles 执行 cmd 3845 拉取并合并：已有挂点更新标题/图/
// 底行；旧链接行（无挂点、文本含 URL 且服务端返回该 URL 实体）构造挂点
// （URL/PreviewID/标题/图/底行）。拉取成功即登记 attempts（服务端无数据
// 也是权威答案，防止每次激活重复拉取）；失败不登记（下次激活重试）并留
// Warn 日志（AGENTS.md #19）。
func (c *Controller) refreshURLPreviewTitles(client Client, accountID string, generation uint64, chatID string, points []coremodel.URLPreview, messageIDs []string) {
	defer func() {
		c.mu.Lock()
		delete(c.urlPreviewInFlight, chatID)
		c.mu.Unlock()
	}()
	previewClient, ok := client.(URLPreviewClient)
	if !ok {
		return
	}
	updated, err := previewClient.PullURLPreviews(c.ctx, chatID, points)
	if err != nil {
		if c.ctx.Err() == nil {
			c.logger.Warn("链接预览标题拉取失败", "chat_id", chatID, "count", len(points),
				"error", logging.RedactText(err.Error()))
		}
		return
	}
	byURL := make(map[string]coremodel.URLPreview, len(updated))
	byPreviewID := make(map[string]coremodel.URLPreview, len(updated))
	for _, point := range updated {
		if point.URL != "" {
			byURL[point.URL] = point
		}
		if point.PreviewID != "" {
			byPreviewID[point.PreviewID] = point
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
	idSet := make(map[string]struct{}, len(messageIDs))
	for _, id := range messageIDs {
		idSet[id] = struct{}{}
	}
	var updatedMessages []coremodel.Message
	registerAttempt := func(messageID, url string) {
		c.urlPreviewAttempts[chatID+"/"+messageID+"/"+url] = struct{}{}
	}
	for i := range rec.log {
		message := &rec.log[i]
		if _, ok := idSet[message.ID]; !ok {
			continue
		}
		changed := false
		for j := range message.URLPreviews {
			preview := &message.URLPreviews[j]
			server, found := byURL[preview.URL]
			if !found {
				server, found = byPreviewID[preview.PreviewID]
			}
			if !found {
				continue
			}
			registerAttempt(message.ID, preview.URL)
			if server.Title != "" && server.Title != preview.Title {
				preview.Title = server.Title
				changed = true
			}
			if server.PreviewImageKey != "" && server.PreviewImageKey != preview.PreviewImageKey {
				preview.PreviewImageKey = server.PreviewImageKey
				changed = true
			}
			if server.FooterText != "" && server.FooterText != preview.FooterText {
				preview.FooterText = server.FooterText
				changed = true
			}
			if preview.PreviewID == "" && server.PreviewID != "" {
				preview.PreviewID = server.PreviewID
				changed = true
			}
		}
		// 旧链接行：文本含 URL 但无挂点——服务端返回该 URL 实体时构造挂点。
		for _, url := range coremodel.ExtractMessageURLs(message.Text) {
			existing := false
			for j := range message.URLPreviews {
				if message.URLPreviews[j].URL == url {
					existing = true
					break
				}
			}
			if existing {
				continue
			}
			server, found := byURL[url]
			if !found {
				continue
			}
			message.URLPreviews = append(message.URLPreviews, coremodel.URLPreview{
				URL: url, PreviewID: server.PreviewID, Title: server.Title,
				PreviewImageKey: server.PreviewImageKey, FooterText: server.FooterText,
			})
			registerAttempt(message.ID, url)
			changed = true
		}
		if changed {
			updatedMessages = append(updatedMessages, *message)
		}
	}
	c.logger.Info("链接预览拉取完成", "chat_id", chatID, "points", len(points), "matched", len(byURL)+len(byPreviewID), "updated_messages", len(updatedMessages))
	if len(updatedMessages) == 0 {
		c.mu.Unlock()
		return
	}
	if c.state.ActiveChatID == chatID {
		c.state.Transcript = transcriptOf(rec.lines)
	}
	c.commitLocked()
	c.mu.Unlock()
	c.changed()
	if c.store != nil {
		for _, message := range updatedMessages {
			if c.ctx.Err() != nil {
				return
			}
			c.updateStoredMessage(c.ctx, accountID, message)
		}
	}
}
