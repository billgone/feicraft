package feishu

import (
	"context"
	"net/http"
	"testing"

	"github.com/billgone/feicraft/internal/model"
	pbentities "github.com/billgone/feicraft/internal/pb/entities/entities"
	pblegacy "github.com/billgone/feicraft/internal/pb/messages"
	pburlpreview "github.com/billgone/feicraft/internal/pb/url_preview"
	"github.com/billgone/feicraft/internal/proto"
	goproto "google.golang.org/protobuf/proto"
)

// 迭代 023 链接预览（2026-12-28 真机 + pb_server 实证）：HTTP 网关命令空间
// = improto.Command 枚举，预览拉取走服务端旧命令：
//   - cmd 1310 PULL_MESSAGE_PREVIEWS：messages.PullMessagePreviewsRequest
//     {message_preview_map:{messageId:{preview_ids:[...]}}, locale} →
//     messages.PullMessagePreviewResponse{preview_entities:{messageId:
//     PreviewEntityPair{preview_entity:{previewId → entities.UrlPreviewEntity}}}}
//   - cmd 1329 GET_TEMP_PREVIEW_BY_BATCH：url_preview.GetTempPreviewByBatchRequest
//     {app_id, urls, locale, app_scene} → preview_entity_map{url → entity}
// 服务端实体：标题在 locale_i18n_templates[title_key=i18n_title_key] 的
// i18n_templates[locale]；DOC_IMAGE 组件携带预览图 secret_url/secret_key/
// secret_type/secret_nonce；TEXT 组件为底行（"你可编辑"）。

func previewServerEntityFixture(title, footer string) *pbentities.UrlPreviewEntity {
	return &pbentities.UrlPreviewEntity{
		SourceId:     goproto.String("om_a"),
		PreviewId:    goproto.String("pv_a"),
		Locale:       goproto.String("zh_cn"),
		I18NTitleKey: goproto.String("title"),
		I18NIconKey:  goproto.String("icon"),
		LocaleI18NTemplates: map[string]*pbentities.I18NTemplates{
			"title": {I18NTemplates: map[string]string{"zh_cn": title}},
			"icon":  {I18NTemplates: map[string]string{"zh_cn": "img_v2_icon"}},
		},
		Url: &pbentities.URL{Url: goproto.String("https://a.example.test/")},
		PreviewBody: &pbentities.URLPreviewBody{Components: &pbentities.URLPreviewComponents{
			RootIds: []string{"root"},
			Elements: map[string]*pbentities.URLPreviewComponent{
				"root": {Type: pbentities.URLPreviewComponent_LINEAR_LAYOUT.Enum(), ChildIds: []string{"img", "txt"}},
				"img": {
					Type:  pbentities.URLPreviewComponent_DOC_IMAGE.Enum(),
					Style: &pbentities.URLPreviewComponent_Style{AspectRatio: goproto.Int32(178)},
					URLPreviewComponentProperty: &pbentities.URLPreviewComponent_DocImage{
						DocImage: &pbentities.URLPreviewComponent_DocImageProperty{
							DocType:     pbentities.DocType_SHEET.Enum(),
							SecretUrl:   goproto.String("https://internal-api-space.feishu.cn/space/api/file/thumbnail/f/cdp-sheet-x/?previewToken=pv_a"),
							SecretKey:   goproto.String("c3ludGhldGljLWRlY3J5cHQta2V5"),
							SecretType:  goproto.Int32(2),
							SecretNonce: goproto.String(""),
						},
					},
				},
				"txt": {
					Type: pbentities.URLPreviewComponent_TEXT.Enum(),
					URLPreviewComponentProperty: &pbentities.URLPreviewComponent_Text{
						Text: &pbentities.URLPreviewComponent_TextProperty{Text: goproto.String(footer)},
					},
				},
			},
		}},
	}
}

// TestPullMessagePreviewsProjectsTitleAndBody 钉住 cmd 1310 请求形状（服务端
// schema：message_preview_map + locale 头）与标题/底行/预览图凭据投影。
func TestPullMessagePreviewsProjectsTitleAndBody(t *testing.T) {
	client := actionGateway(t, []actionExchange{{
		command: 1310,
		validate: func(t *testing.T, payload []byte) {
			var request pblegacy.PullMessagePreviewsRequest
			if err := goproto.Unmarshal(payload, &request); err != nil {
				t.Fatal(err)
			}
			pair := request.GetMessagePreviewMap()["om_a"]
			if pair == nil || len(pair.GetPreviewIds()) != 1 || pair.GetPreviewIds()[0] != "pv_a" {
				t.Fatalf("message_preview_map 不符: %+v", request.GetMessagePreviewMap())
			}
			if request.GetLocale() != "zh_cn" {
				t.Fatalf("locale = %q，want zh_cn", request.GetLocale())
			}
		},
		checkRequest: func(t *testing.T, r *http.Request) {
			if got := r.Header.Get("locale"); got != "zh-CN" {
				t.Fatalf("HTTP locale 头 = %q，want zh-CN（服务端按此头本地化底行文本）", got)
			}
		},
	}}, []actionReply{{command: 1310, message: &pblegacy.PullMessagePreviewResponse{
		PreviewEntities: map[string]*pblegacy.PreviewEntityPair{
			"om_a": {PreviewEntity: map[string]*pbentities.UrlPreviewEntity{
				"pv_a": previewServerEntityFixture("测试文档标题", "你可编辑"),
			}},
		},
	}}})
	updated, err := client.PullMessagePreviews(context.Background(), "oc_1", map[string][]model.URLPreview{
		"om_a": {{URL: "https://a.example.test/", PreviewID: "pv_a"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	preview := updated["om_a"][0]
	if preview.Title != "测试文档标题" || preview.FooterText != "你可编辑" {
		t.Fatalf("标题/底行投影失败: %+v", preview)
	}
	if preview.PreviewImageURL == "" || preview.PreviewImageSecretKey == "" || preview.PreviewImageSecretType != 2 || !preview.Matched {
		t.Fatalf("预览图凭据投影失败: %+v", preview)
	}
	if preview.PreviewImageAspectRatio != 1.78 {
		t.Fatalf("官方 aspect_ratio=178 应投影为 1.78，got %v", preview.PreviewImageAspectRatio)
	}
}

// TestPullMessagePreviewsURLOnlyUsesTempBatch 钉住旧链接消息（无 preview_id
// 的 URL-only 挂点）走 cmd 1329（服务端 schema：app_scene 在字段 4 +
// preview_entity_map 响应），按 URL 回填标题。
func TestPullMessagePreviewsURLOnlyUsesTempBatch(t *testing.T) {
	client := actionGateway(t, []actionExchange{{
		command: 1329,
		validate: func(t *testing.T, payload []byte) {
			var request pburlpreview.GetTempPreviewByBatchRequest
			if err := goproto.Unmarshal(payload, &request); err != nil {
				t.Fatal(err)
			}
			if request.GetAppId() != tempPreviewAppID || request.GetAppScene().GetType() != tempPreviewAppScene {
				t.Fatalf("app 上下文不符: appId=%d scene=%+v", request.GetAppId(), request.GetAppScene())
			}
			if request.GetLocale() != "zh_cn" {
				t.Fatalf("locale = %q", request.GetLocale())
			}
			if len(request.GetUrls()) != 1 || request.GetUrls()[0] != "https://legacy.example.test/sheet" {
				t.Fatalf("urls = %v", request.GetUrls())
			}
		},
		checkRequest: func(t *testing.T, r *http.Request) {
			if got := r.Header.Get("locale"); got != "zh-CN" {
				t.Fatalf("HTTP locale 头 = %q", got)
			}
		},
	}}, []actionReply{{command: 1329, message: &pburlpreview.GetTempPreviewByBatchResponse{
		PreviewEntityMap: map[string]*pbentities.UrlPreviewEntity{
			"https://legacy.example.test/sheet": {
				SourceId:     goproto.String("om_legacy"),
				PreviewId:    goproto.String("pv_legacy"),
				Locale:       goproto.String("zh_cn"),
				I18NTitleKey: goproto.String("title"),
				LocaleI18NTemplates: map[string]*pbentities.I18NTemplates{
					"title": {I18NTemplates: map[string]string{"zh_cn": "旧链接标题"}},
				},
			},
		},
	}}})
	updated, err := client.PullMessagePreviews(context.Background(), "oc_1", map[string][]model.URLPreview{
		"om_legacy": {{URL: "https://legacy.example.test/sheet"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !updated["om_legacy"][0].Matched || updated["om_legacy"][0].Title != "旧链接标题" {
		t.Fatalf("1329 投影失败: %+v", updated["om_legacy"][0])
	}
}

// TestPullMessagePreviewsEmptyAndFailure 覆盖空请求、空响应、错误状态。
func TestPullMessagePreviewsEmptyAndFailure(t *testing.T) {
	if _, err := actionGateway(t, nil, nil).PullMessagePreviews(nil, "oc_1", nil); err == nil {
		t.Fatal("nil context 应报错")
	}
	if out, err := actionGateway(t, nil, nil).PullMessagePreviews(context.Background(), "oc_1", nil); err != nil || len(out) != 0 {
		t.Fatalf("空请求应零值返回: %+v, %v", out, err)
	}
	empty := actionGateway(t, []actionExchange{{command: 1310, validate: func(*testing.T, []byte) {}}},
		[]actionReply{{command: 1310, message: &pblegacy.PullMessagePreviewResponse{}}})
	out, err := empty.PullMessagePreviews(context.Background(), "oc_1", map[string][]model.URLPreview{
		"om_x": {{URL: "https://x", PreviewID: "pv_x"}},
	})
	if err != nil || len(out["om_x"]) != 1 || out["om_x"][0].Title != "" {
		t.Fatalf("响应无实体时保持原样: %+v, %v", out, err)
	}
	bad := rawPacketGateway(t, proto.Packet{Command: 1310, Status: 1})
	if _, err := bad.PullMessagePreviews(context.Background(), "oc_1", map[string][]model.URLPreview{
		"om_x": {{URL: "https://x", PreviewID: "pv_x"}},
	}); err == nil {
		t.Fatal("非零 status 必须显式报错")
	}
}

// TestURLPreviewTitleFallbacks 标题提取：i18n_title_key 模板中 zh_cn 优先，
// 回退实体 locale / en_us / default；均缺失为空串（UI 回退 URL）。
func TestURLPreviewTitleFallbacks(t *testing.T) {
	mk := func(templates map[string]*pbentities.I18NTemplates, locale string) *pbentities.UrlPreviewEntity {
		entity := &pbentities.UrlPreviewEntity{I18NTitleKey: goproto.String("title"), LocaleI18NTemplates: templates}
		if locale != "" {
			entity.Locale = goproto.String(locale)
		}
		return entity
	}
	cases := []struct {
		name   string
		entity *pbentities.UrlPreviewEntity
		want   string
	}{
		{"zh_cn 优先", mk(map[string]*pbentities.I18NTemplates{
			"title": {I18NTemplates: map[string]string{"en_us": "English", "zh_cn": "中文标题"}},
		}, "zh_cn"), "中文标题"},
		{"实体 locale 回退", mk(map[string]*pbentities.I18NTemplates{
			"title": {I18NTemplates: map[string]string{"en_us": "English"}},
		}, "en_us"), "English"},
		{"default 回退", mk(map[string]*pbentities.I18NTemplates{
			"title": {I18NTemplates: map[string]string{"default": "Default"}},
		}, ""), "Default"},
		{"缺失为空", &pbentities.UrlPreviewEntity{}, ""},
		{"nil 实体", nil, ""},
	}
	for _, tc := range cases {
		if got := urlPreviewTitle(tc.entity); got != tc.want {
			t.Errorf("%s: urlPreviewTitle = %q，want %q", tc.name, got, tc.want)
		}
	}
}
