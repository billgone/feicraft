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

// urlPreviewCandidatesLocked 收集会话窗口内待拉取的挂点（Title 为空）：
// 按 URL 去重（同一 URL 只发一次），返回去重后的挂点列表与消息定位表
// （messageID → 该消息中的挂点下标）。调用方必须持有 c.mu。
func (c *Controller) urlPreviewCandidatesLocked(chatID string, rec *chatRecord) ([]coremodel.URLPreview, map[string][]int) {
	var points []coremodel.URLPreview
	byMessage := make(map[string][]int)
	seen := make(map[string]struct{})
	for i := range rec.log {
		message := &rec.log[i]
		for j := range message.URLPreviews {
			preview := &message.URLPreviews[j]
			if strings.TrimSpace(preview.Title) != "" {
				continue
			}
			if message.ID == "" || preview.URL == "" {
				continue
			}
			key := chatID + "/" + message.ID + "/" + preview.URL
			if _, attempted := c.urlPreviewAttempts[key]; attempted {
				continue
			}
			if _, dup := seen[preview.URL]; dup {
				continue
			}
			seen[preview.URL] = struct{}{}
			points = append(points, *preview)
			byMessage[message.ID] = append(byMessage[message.ID], j)
		}
	}
	return points, byMessage
}

// scheduleURLPreviewRefreshLocked 为会话窗口安排一次预览标题拉取（会话级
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
	points, byMessage := c.urlPreviewCandidatesLocked(chatID, rec)
	if len(points) == 0 {
		return
	}
	c.urlPreviewInFlight[chatID] = true
	go c.refreshURLPreviewTitles(client, accountID, generation, chatID, points, byMessage)
}

// refreshURLPreviewTitles 执行 cmd 3845 拉取并把标题合并进内存行与存储行：
// 响应按 preview_id/url 匹配回填（客户端契约）；成功登记 attempts 防重，
// 失败解除 in-flight 允许下次激活重试并留 Warn 日志。
func (c *Controller) refreshURLPreviewTitles(client Client, accountID string, generation uint64, chatID string, points []coremodel.URLPreview, byMessage map[string][]int) {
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
			c.mu.Lock()
			for _, point := range points {
				rec := c.chats[chatID]
				if rec == nil {
					break
				}
				for i := range rec.log {
					if rec.log[i].ID == "" {
						continue
					}
					for j := range rec.log[i].URLPreviews {
						if rec.log[i].URLPreviews[j].URL == point.URL {
							delete(c.urlPreviewAttempts, chatID+"/"+rec.log[i].ID+"/"+point.URL)
						}
					}
				}
			}
			c.mu.Unlock()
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
	var updatedMessages []coremodel.Message
	for i := range rec.log {
		messageID := rec.log[i].ID
		indexes, ok := byMessage[messageID]
		if !ok {
			continue
		}
		changed := false
		for _, j := range indexes {
			preview := rec.log[i].URLPreviews[j]
			server, found := byURL[preview.URL]
			if !found {
				server, found = byPreviewID[preview.PreviewID]
			}
			if !found || server.Title == "" || server.Title == preview.Title {
				continue
			}
			rec.log[i].URLPreviews[j].Title = server.Title
			changed = true
		}
		if changed {
			updatedMessages = append(updatedMessages, rec.log[i])
		}
	}
	if len(updatedMessages) == 0 {
		c.mu.Unlock()
		return
	}
	// 成功后登记 attempts（发起时不登记：失败可重试）。
	for i := range rec.log {
		for j := range rec.log[i].URLPreviews {
			if rec.log[i].URLPreviews[j].Title != "" {
				c.urlPreviewAttempts[chatID+"/"+rec.log[i].ID+"/"+rec.log[i].URLPreviews[j].URL] = struct{}{}
			}
		}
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
