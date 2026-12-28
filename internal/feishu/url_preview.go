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
	}
	return updated, nil
}
