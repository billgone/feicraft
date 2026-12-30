package model

import (
	"context"
	"strings"

	"github.com/billgone/feicraft/internal/logging"
	coremodel "github.com/billgone/feicraft/internal/model"
)

// 链接预览拉取（iter-023 方案 C 第三阶段，cmd 1310 PULL_MESSAGE_PREVIEWS，
// 2026-12-28 官方 JS 实证）：会话激活/连接就绪/补收完成后对窗口内"带挂点
// 且无标题"或"旧链接文本行"的消息，按 messageId → 挂点批量拉取预览实体，
// 更新内存行、转录并落库。服务端命令空间为 improto.Command + pb_server schema（message_preview_map +
// locale；HTTP locale 头控制组件文本本地化）。失败可重试（不登记防重）并留 Warn 日志
// （AGENTS.md #19 禁静默兜底）。

// URLPreviewClient 是可选的预览实体拉取能力；生产 feishu.Client 实现，
// 旧测试替身缺省跳过。requests 键为消息 id，值为该消息待拉取挂点；返回
// 同结构、回填标题/预览图/底行与 Matched 标记的挂点列表。
type URLPreviewClient interface {
	PullMessagePreviews(context.Context, string, map[string][]coremodel.URLPreview) (map[string][]coremodel.URLPreview, error)
}

// urlPreviewCandidatesLocked 收集会话窗口内待拉取的消息挂点（messageId →
// 挂点列表）：a) 已有挂点但无标题；b) 旧链接行（无挂点、文本含 http(s)
// URL，真机 2026-12-28 缺陷：本地旧行无挂点投影，链接消息永远渲染为蓝色
// 文本）以 URL-only 挂点直查。按消息内 URL 去重并跳过已尝试项。调用方必须
// 持有 c.mu。
func (c *Controller) urlPreviewCandidatesLocked(chatID string, rec *chatRecord) map[string][]coremodel.URLPreview {
	requests := make(map[string][]coremodel.URLPreview)
	for i := range rec.log {
		message := &rec.log[i]
		if message.ID == "" {
			continue
		}
		var points []coremodel.URLPreview
		seen := make(map[string]struct{})
		if len(message.URLPreviews) > 0 {
			for j := range message.URLPreviews {
				preview := message.URLPreviews[j]
				if preview.URL == "" {
					continue
				}
				// 旧库升级：标题/预览图已存在但 DOC_IMAGE 缺 aspect_ratio 时
				// 仍需重拉，否则会继续按自然比例显示长图。
				missingAspectRatio := preview.PreviewImageURL != "" && preview.PreviewImageAspectRatio <= 0
				if strings.TrimSpace(preview.Title) != "" && !missingAspectRatio {
					continue
				}
				if _, dup := seen[preview.URL]; dup {
					continue
				}
				if _, attempted := c.urlPreviewAttempts[chatID+"/"+message.ID+"/"+preview.URL]; attempted {
					continue
				}
				seen[preview.URL] = struct{}{}
				points = append(points, preview)
			}
		} else {
			for _, url := range coremodel.ExtractMessageURLs(message.Text) {
				if _, dup := seen[url]; dup {
					continue
				}
				if _, attempted := c.urlPreviewAttempts[chatID+"/"+message.ID+"/"+url]; attempted {
					continue
				}
				seen[url] = struct{}{}
				points = append(points, coremodel.URLPreview{URL: url})
			}
		}
		if len(points) > 0 {
			requests[message.ID] = points
		}
	}
	return requests
}

// chatIDsNeedingURLPreviewLocked 返回连接就绪时需要预览刷新的会话：仅活动
// 会话（恢复态直接展示的对话），其余会话在 SelectChat 时按需拉取。真机
// 2026-12-28 实证：启动即对全部登记会话并发 1329 会触发服务端
// "limit is not allow" 限流；官方同样只对可见会话懒加载预览。
// 调用方必须持有 c.mu。
func (c *Controller) chatIDsNeedingURLPreviewLocked() []string {
	active := c.state.ActiveChatID
	if active == "" {
		return nil
	}
	rec := c.chats[active]
	if rec == nil {
		return nil
	}
	if len(c.urlPreviewCandidatesLocked(active, rec)) == 0 {
		return nil
	}
	return []string{active}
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
	requests := c.urlPreviewCandidatesLocked(chatID, rec)
	if len(requests) == 0 {
		return
	}
	c.urlPreviewInFlight[chatID] = true
	c.logger.Info("链接预览拉取开始", "chat_id", chatID, "messages", len(requests))
	go c.refreshURLPreviewTitles(client, accountID, generation, chatID, requests)
}

// scheduleURLPreviewRefresh 非锁版批量触发：连接就绪/补收完成后对相关会话
// 安排预览拉取（恢复态的活动会话不经 SelectChat，真机 2026-12-28 实证
// 连接就绪触发缺失——标题永远缺失）。对无候选会话内部自动跳过。
func (c *Controller) scheduleURLPreviewRefresh(client Client, accountID string, generation uint64, chatIDs []string) {
	c.mu.Lock()
	for _, chatID := range chatIDs {
		c.scheduleURLPreviewRefreshLocked(chatID, client, accountID, generation)
	}
	c.mu.Unlock()
}

// refreshURLPreviewTitles 执行 cmd 1310/1329 拉取并合并：已有挂点更新标题/图/
// 底行；旧链接行（无挂点、文本含 URL 且服务端返回该 URL 实体）构造挂点
// （URL/PreviewID/标题/图/底行）。命中（Matched）登记 attempts 防重（服务
// 端无实体不算权威答案，保留重试资格）；失败留 Warn 日志。
func (c *Controller) refreshURLPreviewTitles(client Client, accountID string, generation uint64, chatID string, requests map[string][]coremodel.URLPreview) {
	defer func() {
		c.mu.Lock()
		delete(c.urlPreviewInFlight, chatID)
		c.mu.Unlock()
	}()
	previewClient, ok := client.(URLPreviewClient)
	if !ok {
		return
	}
	updated, err := previewClient.PullMessagePreviews(c.ctx, chatID, requests)
	if err != nil {
		if c.ctx.Err() == nil {
			c.logger.Warn("链接预览拉取失败", "chat_id", chatID, "messages", len(requests),
				"error", logging.RedactText(err.Error()))
		}
		return
	}
	// 按消息与 URL 索引响应（客户端契约：返回结构同请求，回填字段）。
	byMessage := make(map[string]map[string]coremodel.URLPreview, len(updated))
	for messageID, points := range updated {
		byURL := make(map[string]coremodel.URLPreview, len(points))
		for _, point := range points {
			if point.URL != "" {
				byURL[point.URL] = point
			}
		}
		byMessage[messageID] = byURL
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
	matchedCount := 0
	for i := range rec.log {
		message := &rec.log[i]
		byURL, ok := byMessage[message.ID]
		if !ok {
			continue
		}
		changed := false
		for url, server := range byURL {
			if !server.Matched {
				continue
			}
			matchedCount++
			c.urlPreviewAttempts[chatID+"/"+message.ID+"/"+url] = struct{}{}
			index := -1
			for j := range message.URLPreviews {
				if message.URLPreviews[j].URL == url {
					index = j
					break
				}
			}
			if index < 0 {
				// 旧链接行：服务端返回该 URL 实体时构造挂点。
				message.URLPreviews = append(message.URLPreviews, coremodel.URLPreview{
					URL: url, PreviewID: server.PreviewID, Title: server.Title,
					PreviewImageKey: server.PreviewImageKey, FooterText: server.FooterText,
					PreviewImageURL: server.PreviewImageURL, PreviewImageSecretKey: server.PreviewImageSecretKey,
					PreviewImageSecretType: server.PreviewImageSecretType, PreviewImageSecretNonce: server.PreviewImageSecretNonce,
					PreviewImageAspectRatio: server.PreviewImageAspectRatio,
				})
				changed = true
				continue
			}
			preview := &message.URLPreviews[index]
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
			if server.PreviewImageURL != "" && server.PreviewImageURL != preview.PreviewImageURL {
				preview.PreviewImageURL = server.PreviewImageURL
				preview.PreviewImageSecretKey = server.PreviewImageSecretKey
				preview.PreviewImageSecretType = server.PreviewImageSecretType
				preview.PreviewImageSecretNonce = server.PreviewImageSecretNonce
				changed = true
			}
			if server.PreviewImageAspectRatio > 0 && server.PreviewImageAspectRatio != preview.PreviewImageAspectRatio {
				preview.PreviewImageAspectRatio = server.PreviewImageAspectRatio
				changed = true
			}
			if preview.PreviewID == "" && server.PreviewID != "" {
				preview.PreviewID = server.PreviewID
				changed = true
			}
		}
		if changed {
			updatedMessages = append(updatedMessages, *message)
		}
	}
	c.logger.Info("链接预览拉取完成", "chat_id", chatID, "messages", len(requests), "matched", matchedCount, "updated_messages", len(updatedMessages))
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

// urlPreviewsEqual 比较消息链接预览挂点列表（长度 + 逐项关键字段）：状态
// 刷新据此判断服务端是否带来新的挂点信息（preview_id/标题/图/底行）。
func urlPreviewsEqual(a, b []coremodel.URLPreview) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if !urlPreviewEqual(a[i], b[i]) {
			return false
		}
	}
	return true
}

func urlPreviewEqual(a, b coremodel.URLPreview) bool {
	return a.URL == b.URL && a.PreviewID == b.PreviewID &&
		a.Title == b.Title && a.PreviewImageKey == b.PreviewImageKey &&
		a.FooterText == b.FooterText &&
		a.PreviewImageURL == b.PreviewImageURL &&
		a.PreviewImageSecretKey == b.PreviewImageSecretKey &&
		a.PreviewImageSecretType == b.PreviewImageSecretType &&
		a.PreviewImageSecretNonce == b.PreviewImageSecretNonce &&
		a.PreviewImageAspectRatio == b.PreviewImageAspectRatio
}

// mergeURLPreviews 合并服务端挂点与本地已回填的预览实体：服务端挂点列表
// 为准，但同 URL 的本地预览实体内容（标题/底行/预览图凭据）不得被 cmd 43
// 仅含 URL/PreviewID 的挂点投影清空（2026-12-28 真机缺陷：状态刷新把
// 已拉取标题清回空）。服务端为空时整体保留本地。
func mergeURLPreviews(server, local []coremodel.URLPreview) []coremodel.URLPreview {
	if len(server) == 0 {
		return local
	}
	out := make([]coremodel.URLPreview, len(server))
	copy(out, server)
	for i := range out {
		for _, existing := range local {
			if existing.URL != out[i].URL {
				continue
			}
			if out[i].PreviewID == "" {
				out[i].PreviewID = existing.PreviewID
			}
			if out[i].Title == "" {
				out[i].Title = existing.Title
			}
			if out[i].PreviewImageKey == "" {
				out[i].PreviewImageKey = existing.PreviewImageKey
			}
			if out[i].FooterText == "" {
				out[i].FooterText = existing.FooterText
			}
			if out[i].PreviewImageURL == "" {
				out[i].PreviewImageURL = existing.PreviewImageURL
				out[i].PreviewImageSecretKey = existing.PreviewImageSecretKey
				out[i].PreviewImageSecretType = existing.PreviewImageSecretType
				out[i].PreviewImageSecretNonce = existing.PreviewImageSecretNonce
				out[i].PreviewImageAspectRatio = existing.PreviewImageAspectRatio
			}
			break
		}
	}
	return out
}
