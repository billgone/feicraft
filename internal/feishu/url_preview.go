package feishu

import (
	"context"
	"errors"
	"strings"

	"github.com/qiangyt/FeiCraft/internal/model"
	pbentities "github.com/qiangyt/FeiCraft/internal/pb/basic/v1/entities"
	urlv1 "github.com/qiangyt/FeiCraft/internal/pb/url/v1"
	goproto "google.golang.org/protobuf/proto"
)

// 迭代 023 链接预览方案 C 第二阶段：预览实体拉取。官方网关命令 3845
// GET_PREVIEWS_BY_HANG_POINTS（url.v1.GetPreviewByHangPointsRequest →
// Response；命令号见官方脚本常量表，2026-12-28 实证），按消息挂点
// （url+preview_id）拉取 UrlPreviewEntity；卡片显示名取
// locale_i18n_templates 的 zh_cn 模板（I18NTitleKey 键，空回退 "title"）。

const (
	gatewayGetPreviewByHangPoints int32 = 3845
	urlPreviewMaxBatch                  = 20
)

// urlPreviewTitle 从 UrlPreviewEntity（basic.v1 V2 形态，pb.desc 实证）提取
// 卡片标题：ServerTitle（服务端权威标题）优先，回退 SdkTitle（SDK/网页抓取
// 侧标题）。均缺失返回空串（UI 回退显示 URL，不伪造标题）。
func urlPreviewTitle(entity *pbentities.UrlPreviewEntity) string {
	if entity == nil {
		return ""
	}
	if title := strings.TrimSpace(entity.GetServerTitle()); title != "" {
		return title
	}
	return strings.TrimSpace(entity.GetSdkTitle())
}

// PullURLPreviews 按挂点批量拉取预览实体（单批上限 urlPreviewMaxBatch），
// 以 preview_id 或 url 匹配响应 preview_entity_map（键规则真机样本未定，
// 两键兼容匹配，由测试钉住），回填标题后返回更新后的挂点列表；未命中的
// 条目保持原样返回。
func (c *Client) PullURLPreviews(ctx context.Context, chatID string, points []model.URLPreview) ([]model.URLPreview, error) {
	if ctx == nil {
		return nil, errors.New("feishu: nil context")
	}
	if len(points) == 0 {
		return []model.URLPreview{}, nil
	}
	_ = strings.TrimSpace(chatID) // 请求不含 chat_id；参数保留供日志/校验扩展。
	batch := points
	if len(batch) > urlPreviewMaxBatch {
		batch = batch[:urlPreviewMaxBatch]
	}
	hangPoints := make([]*pbentities.PreviewHangPoint, 0, len(batch))
	for _, point := range batch {
		hangPoints = append(hangPoints, &pbentities.PreviewHangPoint{
			PreviewId: goproto.String(point.PreviewID),
			Url:       goproto.String(point.URL),
		})
	}
	response, err := c.gatewayProto(ctx, gatewayGetPreviewByHangPoints, &urlv1.GetPreviewByHangPointsRequest{
		PreviewHangPoints:      hangPoints,
		NeedUploadLocalPreview: goproto.Bool(false),
	}, &urlv1.GetPreviewByHangPointsResponse{})
	if err != nil {
		return nil, err
	}
	entities := response.(*urlv1.GetPreviewByHangPointsResponse).GetPreviewEntityMap()
	// 诊断（真机投影校准，2026-12-28：卡片 URL 回退生效但标题/图/底行全空，
	// 需要真实响应字段定位）：记录映射键与实体关键字段形态（布尔/长度/键名，
	// 不落正文内容）。校准完成后可降级。
	for key, entity := range entities {
		if entity == nil {
			c.logger.Info("URL预览实体诊断", "key", key, "entity", false)
			continue
		}
		body := entity.GetPreviewBody()
		components := body.GetComponents()
		hasText, hasImage, textKey, imageKey := "no", "no", "", ""
		for id, element := range components.GetElements() {
			switch {
			case element.GetText() != nil:
				if hasText == "no" {
					hasText, textKey = "yes", id
				} else {
					hasText = "multiple"
				}
			case element.GetImage() != nil:
				if hasImage == "no" {
					hasImage, imageKey = "yes", id
				} else {
					hasImage = "multiple"
				}
			}
		}
		var textPreview, imageSetKey, imageUrl string
		for _, element := range components.GetElements() {
			if tp := element.GetText(); tp != nil && textPreview == "" {
				textPreview = tp.GetText()
			}
			if ip := element.GetImage(); ip != nil && imageSetKey == "" {
				if ip.GetImage() != nil {
					imageSetKey = ip.GetImage().GetKey()
				}
				imageUrl = ip.GetImageUrl()
			}
		}
		states := body.GetStates()
		c.logger.Info("URL预览实体诊断",
			"key", key,
			"preview_id", entity.GetPreviewId(),
			"source_id_len", len(entity.GetSourceId()),
			"server_title", entity.GetServerTitle() != "",
			"server_title_len", len(entity.GetServerTitle()),
			"sdk_title", entity.GetSdkTitle() != "",
			"body", body != nil,
			"root_ids", len(components.GetRootIds()),
			"elements", len(components.GetElements()),
			"states", len(states),
			"has_text", hasText,
			"has_image", hasImage,
			"text_component_id", textKey,
			"image_component_id", imageKey,
			"image_set_key", imageSetKey != "",
			"image_url", imageUrl != "",
			"text_preview", textPreview != "",
			"text_len", len(textPreview))
	}
	updated := make([]model.URLPreview, len(batch))
	copy(updated, batch)
	for i := range updated {
		entity := entities[updated[i].PreviewID]
		if entity == nil {
			entity = entities[updated[i].URL]
		}
		if title := urlPreviewTitle(entity); title != "" {
			updated[i].Title = title
		}
		imageKey, footer := urlPreviewBodyParts(entity)
		if imageKey != "" {
			updated[i].PreviewImageKey = imageKey
		}
		if footer != "" {
			updated[i].FooterText = footer
		}
	}
	return updated, nil
}

// urlPreviewBodyParts 从 PreviewBody 组件树提取卡片部件：第一个 Image 组件
// 的 ImageSet.key（预览图，与聊天图片 image_key 同体系，走 media 下载管线；
// ImageUrl HTTP 回退本阶段不启用，仅记入结构）与第一个 Text 组件文本（官方
// 样本底行 "你可编辑"）。组件树按 root_ids 深度优先遍历（elements 引用
// child_ids）；无 previewBody/未命中返回空值（UI 分层缺省渲染）。
func urlPreviewBodyParts(entity *pbentities.UrlPreviewEntity) (imageKey, footerText string) {
	if entity == nil || entity.GetPreviewBody() == nil {
		return "", ""
	}
	components := entity.GetPreviewBody().GetComponents()
	if components == nil {
		return "", ""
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
			if imageProperty := element.GetImage(); imageProperty != nil && imageProperty.GetImage() != nil && imageKey == "" {
				imageKey = imageProperty.GetImage().GetKey()
			}
			if textProperty := element.GetText(); textProperty != nil && footerText == "" {
				footerText = strings.TrimSpace(textProperty.GetText())
			}
			if len(element.GetChildIds()) > 0 {
				walk(element.GetChildIds())
			}
		}
	}
	walk(components.GetRootIds())
	return imageKey, footerText
}
