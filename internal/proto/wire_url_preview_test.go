package proto

import (
	"testing"

	pbentities "github.com/billgone/feicraft/internal/pb/entities/entities"
	goproto "google.golang.org/protobuf/proto"
)

// iter-023 方案 C：链接预览挂点投影。官方 TEXT 消息经
// entities.Message.url_preview_hang_point_map=55 携带 URL→PreviewID 挂点，
// 预览内容实体（标题/图标/previewBody）在另一实体链路（拉取命令号待真机
// 确认）。本层只投影挂点本身：按 URL 升序稳定排序、PreviewID 原样保留；
// 无挂点的消息不得产生投影。业务键以 URL 为准（挂点 map 键与值内 url 同源）。
func TestMessageFromMessageProjectsURLPreviewHangPoints(t *testing.T) {
	message := &pbentities.Message{
		Id:       goproto.String("om_link"),
		ChatId:   goproto.String("oc_1"),
		FromId:   goproto.String("ou_a"),
		Type:     pbentities.Message_TEXT.Enum(),
		ChatType: pbentities.Message_GROUP.Enum(),
		Content:  []byte{},
		UrlPreviewHangPointMap: map[string]*pbentities.UrlPreviewHangPoint{
			"https://b.example.test/x": {Url: goproto.String("https://b.example.test/x"), PreviewId: goproto.String("pv_b")},
			"https://a.example.test/":  {Url: goproto.String("https://a.example.test/"), PreviewId: goproto.String("pv_a")},
			"":                         {Url: goproto.String(""), PreviewId: goproto.String("pv_empty")},
		},
	}
	decoded, ok, err := MessageFromMessage("om_link", message, false)
	if err != nil || !ok {
		t.Fatalf("解码失败: ok=%v err=%v", ok, err)
	}
	if len(decoded.URLPreviews) != 2 {
		t.Fatalf("空键挂点不得投影，数量 = %d: %+v", len(decoded.URLPreviews), decoded.URLPreviews)
	}
	// 按 URL 升序稳定排序。
	if decoded.URLPreviews[0].URL != "https://a.example.test/" || decoded.URLPreviews[0].PreviewID != "pv_a" {
		t.Fatalf("第一条投影不符: %+v", decoded.URLPreviews[0])
	}
	if decoded.URLPreviews[1].URL != "https://b.example.test/x" || decoded.URLPreviews[1].PreviewID != "pv_b" {
		t.Fatalf("第二条投影不符: %+v", decoded.URLPreviews[1])
	}

	plain, ok, err := MessageFromMessage("om_plain", &pbentities.Message{
		Id: goproto.String("om_plain"), ChatId: goproto.String("oc_1"),
		ChatType: pbentities.Message_GROUP.Enum(),
		Type:     pbentities.Message_TEXT.Enum(), Content: []byte{},
	}, false)
	if err != nil || !ok {
		t.Fatalf("无挂点解码失败: ok=%v err=%v", ok, err)
	}
	if len(plain.URLPreviews) != 0 {
		t.Fatalf("无挂点消息不应产生投影: %+v", plain.URLPreviews)
	}
}
