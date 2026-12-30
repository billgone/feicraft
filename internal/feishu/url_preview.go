package feishu

import (
	"context"
	"errors"
	"sort"
	"strings"

	"github.com/billgone/feicraft/internal/model"
	pbentities "github.com/billgone/feicraft/internal/pb/entities/entities"
	pblegacy "github.com/billgone/feicraft/internal/pb/messages"
	pburlpreview "github.com/billgone/feicraft/internal/pb/url_preview"
	goproto "google.golang.org/protobuf/proto"
)

// 迭代 023 链接预览（2026-12-28 真机 + pb_server 实证）：
// HTTP 网关命令空间 = improto.Command 枚举 + pb_server.desc 服务端 schema。
// 预览拉取走服务端旧命令：
//   - cmd 1310 PULL_MESSAGE_PREVIEWS：messages.PullMessagePreviewsRequest
//     {message_preview_map: {messageId: {preview_ids: [...]}}, locale}
//     → messages.PullMessagePreviewResponse{preview_entities: {messageId:
//       PreviewEntityPair{preview_entity: {previewId → entities.UrlPreviewEntity}}}}
//   - cmd 1329 GET_TEMP_PREVIEW_BY_BATCH：url_preview.GetTempPreviewByBatchRequest
//     {app_id, urls, locale, app_scene} → preview_entity_map{url → UrlPreviewEntity}
//     （旧链接消息无 preview_id，按 URL 查）。
// 服务端实体为 entities.UrlPreviewEntity（V1：locale_i18n_templates 标题、
// preview_body 组件树预览图/底行）。

const (
	gatewayPullMessagePreviews   int32 = 1310
	gatewayGetTempPreviewByBatch int32 = 1329
)

// previewRequestLocale 是预览请求的本地化上下文：proto locale 字段用
// zh_cn，HTTP 头用 zh-CN（真机实证：仅 HTTP locale 头生效，服务端据此把
// 预览组件 TEXT 本地化为"你可编辑"）。提交前统一走此常量。
const (
	previewProtoLocale   = "zh_cn"
	previewRequestLocale = "zh-CN"
)

// 官方 JS（module 952802）GetTempPreviewByBatchRequest 固定应用上下文：
// appId=7178057963972624403、appScene.type=2。
const (
	tempPreviewAppID    int64 = 7178057963972624403
	tempPreviewAppScene int64 = 2
)

// PullMessagePreviews 按 messageId → 挂点批量拉取预览实体。requests 键为
// 消息 id，值为该消息待拉取的挂点；返回同结构、回填 Title/PreviewImageKey/
// FooterText/PreviewID 的挂点列表（未命中的条目保持原样返回）。
func (c *Client) PullMessagePreviews(ctx context.Context, chatID string, requests map[string][]model.URLPreview) (map[string][]model.URLPreview, error) {
	if ctx == nil {
		return nil, errors.New("feishu: nil context")
	}
	if len(requests) == 0 {
		return map[string][]model.URLPreview{}, nil
	}
	_ = strings.TrimSpace(chatID)
	updated := make(map[string][]model.URLPreview, len(requests))
	messagePreviewMap := make(map[string]*pblegacy.PullMessagePreviewsRequest_PreviewPair)
	urlOnly := make(map[string]struct{})
	previewEntityByMessage := make(map[string]map[string]*pbentities.UrlPreviewEntity)
	for messageID, points := range requests {
		updated[messageID] = make([]model.URLPreview, len(points))
		copy(updated[messageID], points)
		var ids []string
		for _, point := range points {
			if point.PreviewID != "" {
				ids = append(ids, point.PreviewID)
			} else if point.URL != "" {
				urlOnly[point.URL] = struct{}{}
			}
		}
		if len(ids) > 0 {
			messagePreviewMap[messageID] = &pblegacy.PullMessagePreviewsRequest_PreviewPair{PreviewIds: ids}
		}
	}
	// 路径 A：有 preview_id 的挂点走 cmd 1310 PULL_MESSAGE_PREVIEWS。
	if len(messagePreviewMap) > 0 {
		response := &pblegacy.PullMessagePreviewResponse{}
		if _, err := c.gatewayProtoWithHeaders(ctx, gatewayPullMessagePreviews, &pblegacy.PullMessagePreviewsRequest{
			MessagePreviewMap: messagePreviewMap,
			Locale:            goproto.String(previewProtoLocale),
		}, response, map[string]string{"locale": previewRequestLocale}); err != nil {
			return nil, err
		}
		for messageID, pair := range response.GetPreviewEntities() {
			if pair == nil {
				continue
			}
			previewEntityByMessage[messageID] = pair.GetPreviewEntity()
		}
		c.logger.Info("消息预览响应诊断", "request_messages", len(messagePreviewMap), "response_messages", len(previewEntityByMessage))
	}
	// 路径 B：旧链接消息（无 preview_id 的 URL-only 挂点）走 cmd 1329。
	urlEntities := make(map[string]*pbentities.UrlPreviewEntity, len(urlOnly))
	if len(urlOnly) > 0 {
		urls := make([]string, 0, len(urlOnly))
		for url := range urlOnly {
			urls = append(urls, url)
		}
		response := &pburlpreview.GetTempPreviewByBatchResponse{}
		if _, err := c.gatewayProtoWithHeaders(ctx, gatewayGetTempPreviewByBatch, &pburlpreview.GetTempPreviewByBatchRequest{
			AppId:    goproto.Int64(tempPreviewAppID),
			Urls:     urls,
			Locale:   goproto.String(previewProtoLocale),
			AppScene: &pburlpreview.AppScene{Type: goproto.Int64(tempPreviewAppScene)},
		}, response, map[string]string{"locale": previewRequestLocale}); err != nil {
			if ctx.Err() == nil {
				c.logger.Warn("临时 URL 预览拉取失败", "urls", len(urls), "error", err.Error())
			}
		} else {
			entities := response.GetPreviewEntityMap()
			c.logger.Info("临时 URL 预览响应诊断", "request_urls", len(urls), "response_entities", len(entities))
			for key, entity := range entities {
				if entity == nil {
					continue
				}
				url := key
				if entityURL(entity) != "" {
					url = entityURL(entity)
				}
				if _, wanted := urlOnly[url]; !wanted {
					url = key
				}
				if _, wanted := urlOnly[url]; !wanted {
					continue
				}
				urlEntities[url] = entity
			}
		}
	}
	// 回填。
	for messageID, points := range updated {
		byPreviewID := previewEntityByMessage[messageID]
		for i := range points {
			preview := &points[i]
			var entity *pbentities.UrlPreviewEntity
			if preview.PreviewID != "" {
				entity = byPreviewID[preview.PreviewID]
			} else {
				entity = urlEntities[preview.URL]
			}
			if entity == nil {
				continue
			}
			preview.Matched = true
			if title := urlPreviewTitle(entity); title != "" {
				preview.Title = title
			}
			if preview.PreviewID == "" && entity.GetPreviewId() != "" {
				preview.PreviewID = entity.GetPreviewId()
			}
			parts := urlPreviewBodyParts(entity)
			if parts.imageKey != "" {
				preview.PreviewImageKey = parts.imageKey
			}
			if parts.imageURL != "" {
				preview.PreviewImageURL = parts.imageURL
				preview.PreviewImageSecretKey = parts.secretKey
				preview.PreviewImageSecretType = parts.secretType
				preview.PreviewImageSecretNonce = parts.secretNonce
				preview.PreviewImageAspectRatio = parts.aspectRatio
			}
			if parts.footerText != "" {
				preview.FooterText = parts.footerText
			}
		}
	}
	return updated, nil
}

// entityURL 返回实体携带的链接 URL（URL 结构的 pc/url/web 优先，缺失回退
// source_id）。
func entityURL(entity *pbentities.UrlPreviewEntity) string {
	if entity == nil {
		return ""
	}
	if u := entity.GetUrl(); u != nil {
		for _, candidate := range []string{u.GetPc(), u.GetUrl(), u.GetWeb()} {
			if candidate != "" {
				return candidate
			}
		}
	}
	return entity.GetSourceId()
}

// urlPreviewTitle 从服务端 UrlPreviewEntity 提取卡片标题：标题模板位于
// locale_i18n_templates[i18n_title_key（缺省 title）].i18n_templates，
// 按 zh_cn → 实体 locale → en_us → default → 排序首个非空选取；缺失返回
// 空串（UI 回退显示 URL，不伪造标题）。
func urlPreviewTitle(entity *pbentities.UrlPreviewEntity) string {
	if entity == nil {
		return ""
	}
	templateKey := strings.TrimSpace(entity.GetI18NTitleKey())
	if templateKey == "" {
		templateKey = "title"
	}
	template := entity.GetLocaleI18NTemplates()[templateKey]
	if template == nil {
		return ""
	}
	values := template.GetI18NTemplates()
	preferred := []string{"zh_cn", "zh-CN", "zh_CN", strings.TrimSpace(entity.GetLocale()), "en_us", "default"}
	seen := make(map[string]struct{}, len(preferred))
	for _, locale := range preferred {
		if locale == "" {
			continue
		}
		if _, done := seen[locale]; done {
			continue
		}
		seen[locale] = struct{}{}
		if v := strings.TrimSpace(values[locale]); v != "" {
			return v
		}
	}
	// 确定性回退：按 locale 键排序取首个非空（避免 map 遍历随机）。
	locales := make([]string, 0, len(values))
	for locale := range values {
		locales = append(locales, locale)
	}
	sort.Strings(locales)
	for _, locale := range locales {
		if v := strings.TrimSpace(values[locale]); v != "" {
			return v
		}
	}
	return ""
}

// previewBodyParts 是 previewBody 组件树投影结果。
type previewBodyParts struct {
	imageKey    string
	imageURL    string
	secretKey   string
	secretType  int32
	secretNonce string
	aspectRatio float32
	footerText  string
}

// urlPreviewBodyParts 从 PreviewBody 组件树提取卡片部件：首个图片组件
// （DOC_IMAGE 的加密缩略图凭据或 IMAGE 的 ImageSetV2.image_key）与首个
// Text 组件文本（服务端按 locale 本地化，如"你可编辑"）。组件树按
// root_ids 深度优先遍历。
func urlPreviewBodyParts(entity *pbentities.UrlPreviewEntity) previewBodyParts {
	var parts previewBodyParts
	if entity == nil || entity.GetPreviewBody() == nil {
		return parts
	}
	components := entity.GetPreviewBody().GetComponents()
	if components == nil {
		return parts
	}
	visited := make(map[string]struct{}, len(components.GetElements()))
	var walk func(ids []string)
	walk = func(ids []string) {
		for _, id := range ids {
			if id == "" {
				continue
			}
			if _, done := visited[id]; done {
				continue
			}
			visited[id] = struct{}{}
			element := components.GetElements()[id]
			if element == nil {
				continue
			}
			if parts.imageKey == "" && parts.imageURL == "" {
				if doc := element.GetDocImage(); doc != nil && doc.GetSecretUrl() != "" {
					parts.imageURL = doc.GetSecretUrl()
					parts.secretKey = doc.GetSecretKey()
					parts.secretType = doc.GetSecretType()
					parts.secretNonce = doc.GetSecretNonce()
					if ratio := element.GetStyle().GetAspectRatio(); ratio > 0 {
						parts.aspectRatio = float32(ratio) / 100
					}
				} else if imageProperty := element.GetImage(); imageProperty != nil {
					if set := imageProperty.GetImage(); set != nil && set.GetImageKey() != "" {
						parts.imageKey = set.GetImageKey()
					}
				}
			}
			if textProperty := element.GetText(); textProperty != nil && parts.footerText == "" {
				parts.footerText = strings.TrimSpace(textProperty.GetText())
			}
			if len(element.GetChildIds()) > 0 {
				walk(element.GetChildIds())
			}
		}
	}
	walk(components.GetRootIds())
	return parts
}
