package desktop

import (
	"context"

	"github.com/billgone/feicraft/internal/clouddocs"
)

// desktopCloudDocsGateway 始终委托当前账号的活动协议客户端，避免重连后
// 云文档搜索继续使用旧 WS 客户端。
type desktopCloudDocsGateway struct {
	inner *desktopContactsGateway
}

func (g *desktopCloudDocsGateway) SearchCloudDocs(ctx context.Context, request clouddocs.Request) (clouddocs.Page, error) {
	client, _, err := g.inner.active()
	if err != nil {
		return clouddocs.Page{}, err
	}
	return client.SearchCloudDocs(ctx, request)
}
