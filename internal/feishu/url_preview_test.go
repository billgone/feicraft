package feishu

import (
	"context"
	"testing"

	"github.com/qiangyt/FeiCraft/internal/model"
	"github.com/qiangyt/FeiCraft/internal/pb/basic/v1/basic"
	pbentities "github.com/qiangyt/FeiCraft/internal/pb/basic/v1/entities"
	urlv1 "github.com/qiangyt/FeiCraft/internal/pb/url/v1"
	"github.com/qiangyt/FeiCraft/internal/proto"
	goproto "google.golang.org/protobuf/proto"
)

// iter-023 链接预览方案 C 第二阶段（2026-12-28 官方命令号表实证）：
// cmd 3845 GET_PREVIEWS_BY_HANG_POINTS（url.v1.GetPreviewByHangPointsRequest
// → Response）按消息挂点拉取预览实体；preview_entity_map 以 preview_id 或
// url 为键（键规则真机样本未定，投影按两键兼容匹配）。标题取
// UrlPreviewEntity.locale_i18n_templates 的 zh_cn 模板（I18NTitleKey 键，
// 空则回退 "title"；locale key 归一化与 chatter.display_name 同规则：
// 小写下划线，真机 display_name.zh_cn 先例）。
func urlPreviewEntityFixture(previewID, url, title string) *pbentities.UrlPreviewEntity {
	return &pbentities.UrlPreviewEntity{
		PreviewId:   goproto.String(previewID),
		SourceId:    goproto.String(url),
		ServerTitle: goproto.String(title),
	}
}

// TestPullURLPreviewsProjectsTitles 钉住请求形状与标题投影：请求携带挂点
// （preview_id+url），响应 preview_entity_map 按 preview_id 匹配回填 Title。
func TestPullURLPreviewsProjectsTitles(t *testing.T) {
	client := actionGateway(t, []actionExchange{{command: 3845, validate: func(t *testing.T, payload []byte) {
		var request urlv1.GetPreviewByHangPointsRequest
		if err := goproto.Unmarshal(payload, &request); err != nil {
			t.Fatal(err)
		}
		if len(request.GetPreviewHangPoints()) != 2 {
			t.Fatalf("请求挂点数 = %d，want 2", len(request.GetPreviewHangPoints()))
		}
		first := request.GetPreviewHangPoints()[0]
		if first.GetPreviewId() != "pv_a" || first.GetUrl() != "https://a.example.test/" {
			t.Fatalf("挂点投影不符: %+v", first)
		}
		if request.GetNeedUploadLocalPreview() {
			t.Fatalf("本地无预览数据时不得声称 need_upload_local_preview")
		}
	}}}, []actionReply{{command: 3845, message: &urlv1.GetPreviewByHangPointsResponse{
		PreviewEntityMap: map[string]*pbentities.UrlPreviewEntity{
			"pv_a": urlPreviewEntityFixture("pv_a", "https://a.example.test/", "供应商签字确认单v1.0"),
			// 以 url 为键的样本形态（键规则兼容路径）。
			"https://b.example.test/x": urlPreviewEntityFixture("pv_b", "https://b.example.test/x", "评审表"),
		},
	}}})
	points := []model.URLPreview{
		{URL: "https://a.example.test/", PreviewID: "pv_a"},
		{URL: "https://b.example.test/x", PreviewID: "pv_b"},
	}
	updated, err := client.PullURLPreviews(context.Background(), "oc_1", points)
	if err != nil {
		t.Fatal(err)
	}
	if len(updated) != 2 {
		t.Fatalf("更新数量 = %d，want 2", len(updated))
	}
	if updated[0].URL != "https://a.example.test/" || updated[0].Title != "供应商签字确认单v1.0" {
		t.Fatalf("标题投影失败: %+v", updated[0])
	}
	if updated[1].URL != "https://b.example.test/x" || updated[1].Title != "评审表" || updated[1].PreviewID != "pv_b" {
		t.Fatalf("url 键匹配失败: %+v", updated[1])
	}
}

// TestPullURLPreviewsEmptyAndFailure 覆盖空挂点、错误状态与缺失网关
// （禁静默兜底：非零 status 必须显式报错）。
func TestPullURLPreviewsEmptyAndFailure(t *testing.T) {
	if _, err := actionGateway(t, nil, nil).PullURLPreviews(nil, "oc_1", nil); err == nil {
		t.Fatal("nil context 应报错")
	}
	if out, err := actionGateway(t, nil, nil).PullURLPreviews(context.Background(), "oc_1", nil); err != nil || len(out) != 0 {
		t.Fatalf("空挂点应零值返回: %+v, %v", out, err)
	}
	empty := actionGateway(t, []actionExchange{{command: 3845, validate: func(*testing.T, []byte) {}}},
		[]actionReply{{command: 3845, message: &urlv1.GetPreviewByHangPointsResponse{}}})
	out, err := empty.PullURLPreviews(context.Background(), "oc_1", []model.URLPreview{{URL: "https://x", PreviewID: "pv_x"}})
	if err != nil || len(out) != 1 || out[0].Title != "" {
		t.Fatalf("响应无实体时保持原样: %+v, %v", out, err)
	}
	bad := rawPacketGateway(t, proto.Packet{Command: 3845, Status: 1})
	if _, err := bad.PullURLPreviews(context.Background(), "oc_1", []model.URLPreview{{URL: "https://x"}}); err == nil {
		t.Fatal("非零 status 必须显式报错")
	}
}

// TestURLPreviewTitleFallbacks 表驱动标题提取（basic.v1 V2 实体）：
// ServerTitle 服务端权威优先、SdkTitle 回退、均缺失为空（UI 回退 URL）。
func TestURLPreviewTitleFallbacks(t *testing.T) {
	cases := []struct {
		name   string
		entity *pbentities.UrlPreviewEntity
		want   string
	}{
		{"ServerTitle 优先", &pbentities.UrlPreviewEntity{
			ServerTitle: goproto.String("供应商签字确认单v1.0"), SdkTitle: goproto.String("fallback"),
		}, "供应商签字确认单v1.0"},
		{"SdkTitle 回退", &pbentities.UrlPreviewEntity{SdkTitle: goproto.String("在线表格")}, "在线表格"},
		{"缺失回退空", &pbentities.UrlPreviewEntity{}, ""},
		{"nil 实体", nil, ""},
	}
	for _, tc := range cases {
		if got := urlPreviewTitle(tc.entity); got != tc.want {
			t.Errorf("%s: urlPreviewTitle = %q，want %q", tc.name, got, tc.want)
		}
	}
}

// TestPullURLPreviewsProjectsBodyParts 钉住 previewBody 组件树投影：第一个
// Image 组件取 ImageSet.key（预览图，media 管线）、第一个 Text 组件取底行
// 文本（官方样本 "你可编辑"）；无 previewBody 时保持空（UI 分层缺省渲染）。
func TestPullURLPreviewsProjectsBodyParts(t *testing.T) {
	imageComponent := &pbentities.URLPreviewComponent{
		Type: pbentities.URLPreviewComponent_IMAGE.Enum(),
		URLPreviewComponentProperty: &pbentities.URLPreviewComponent_Image{
			Image: &pbentities.URLPreviewComponent_ImageProperty{
				Image: &basic.ImageSet{Key: goproto.String("v2_04bb8075_-png")},
			},
		},
	}
	textComponent := &pbentities.URLPreviewComponent{
		Type: pbentities.URLPreviewComponent_TEXT.Enum(),
		URLPreviewComponentProperty: &pbentities.URLPreviewComponent_Text{
			Text: &pbentities.URLPreviewComponent_TextProperty{
				Text: goproto.String("你可编辑"),
			},
		},
	}
	container := &pbentities.URLPreviewComponent{
		Type:     pbentities.URLPreviewComponent_LINEAR_LAYOUT.Enum(),
		ChildIds: []string{"img", "txt"},
	}
	client := actionGateway(t, []actionExchange{{command: 3845, validate: func(*testing.T, []byte) {}}},
		[]actionReply{{command: 3845, message: &urlv1.GetPreviewByHangPointsResponse{
			PreviewEntityMap: map[string]*pbentities.UrlPreviewEntity{
				"pv_c": {
					SourceId:    goproto.String("https://c.example.test/sheet"),
					PreviewId:   goproto.String("pv_c"),
					ServerTitle: goproto.String("附件3：供应商签字确认单v1.0"),
					PreviewBody: &pbentities.URLPreviewBody{Components: &pbentities.URLPreviewComponents{
						RootIds:  []string{"root"},
						Elements: map[string]*pbentities.URLPreviewComponent{"root": container, "img": imageComponent, "txt": textComponent},
					}},
				},
			},
		}}})
	updated, err := client.PullURLPreviews(context.Background(), "oc_1",
		[]model.URLPreview{{URL: "https://c.example.test/sheet", PreviewID: "pv_c"}})
	if err != nil {
		t.Fatal(err)
	}
	if updated[0].PreviewImageKey != "v2_04bb8075_-png" {
		t.Fatalf("预览图 key 投影失败: %+v", updated[0])
	}
	if updated[0].FooterText != "你可编辑" {
		t.Fatalf("底行文本投影失败: %+v", updated[0])
	}
}
