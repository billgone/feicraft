package feishu

import (
	"context"
	"errors"
	"fmt"
	"html"
	"regexp"
	"strings"
	"time"

	"github.com/billgone/feicraft/internal/clouddocs"
	pbentities "github.com/billgone/feicraft/internal/pb/basic/v1/entities"
	pbsearchbasic "github.com/billgone/feicraft/internal/pb/search/v2/basic"
	pbsearchcommon "github.com/billgone/feicraft/internal/pb/search/v2/common"
	pbsearchv2 "github.com/billgone/feicraft/internal/pb/search/v2/universal_search"
	goproto "google.golang.org/protobuf/proto"
)

const gatewaySearchCloudDocs int32 = 40102

var cloudDocHighlightTag = regexp.MustCompile(`(?i)</?h(?:\s[^>]*)?>`)

// SearchCloudDocs 使用 cmd 40102 搜索会话内的 DOC/WIKI，并保留服务端分页信息。
func (c *Client) SearchCloudDocs(ctx context.Context, request clouddocs.Request) (clouddocs.Page, error) {
	requestMessage, err := buildCloudDocsRequest(request)
	if err != nil {
		return clouddocs.Page{}, err
	}
	response := &pbsearchv2.UniversalSearchResponse{}
	if _, err := c.gatewayProto(ctx, gatewaySearchCloudDocs, requestMessage, response); err != nil {
		return clouddocs.Page{}, err
	}
	return projectCloudDocsPage(response)
}

// buildCloudDocsRequest 是纯请求构造函数，便于独立校验官方 scene 与实体选择器。
func buildCloudDocsRequest(request clouddocs.Request) (*pbsearchv2.UniversalSearchRequest, error) {
	chatID := strings.TrimSpace(request.ChatID)
	if chatID == "" {
		return nil, errors.New("云文档搜索缺少 chat_id")
	}
	session := strings.TrimSpace(request.SearchSession)
	if session == "" {
		return nil, errors.New("云文档搜索缺少 search_session")
	}
	if request.Sequence < 0 {
		return nil, errors.New("云文档搜索 session_seq_id 不能为负数")
	}
	query := strings.TrimSpace(request.Query)
	scene := "PULL_DOCS_WIKI_IN_CHAT_SCENE"
	if query != "" {
		scene = "SEARCH_DOCS_WIKI_IN_CHAT_SCENE"
	}
	return &pbsearchv2.UniversalSearchRequest{Header: &pbsearchcommon.SearchCommonRequestHeader{
		SearchSession:   goproto.String(session),
		SessionSeqId:    goproto.Int32(request.Sequence),
		Query:           goproto.String(query),
		PaginationToken: goproto.String(strings.TrimSpace(request.PaginationToken)),
		IsForce:         goproto.Bool(true),
		TitleLayout:     &pbsearchcommon.SearchCommonRequestHeader_Layout{Width: goproto.Int32(100)},
		SearchContext: &pbsearchbasic.BaseEntity_SearchContext{
			TagName:       goproto.String(scene),
			RequestSource: pbsearchbasic.BaseEntity_SearchContext_COMBINE_SERVER_AND_HOLD.Enum(),
			CommonFilter: &pbsearchbasic.UniversalFilters_CommonFilter{
				ChatId:             goproto.String(chatID),
				IncludeOuterTenant: goproto.Bool(true),
			},
			EntityItems: []*pbsearchbasic.BaseEntity_EntityItem{
				{
					Type: pbsearchbasic.SearchEntityType_DOC.Enum(),
					EntityFilter: &pbsearchbasic.BaseEntity_EntityFilter{TypedFilter: &pbsearchbasic.BaseEntity_EntityFilter_DocFilter{
						DocFilter: &pbsearchbasic.UniversalFilters_DocFilter{},
					}},
					EntitySelector: &pbsearchbasic.BaseEntity_EntitySelector{TypedSelector: &pbsearchbasic.BaseEntity_EntitySelector_DocSelector{
						DocSelector: &pbsearchbasic.UniversalSelectors_DocSelector{RelationTag: goproto.Bool(true)},
					}},
				},
				{
					Type: pbsearchbasic.SearchEntityType_WIKI.Enum(),
					EntityFilter: &pbsearchbasic.BaseEntity_EntityFilter{TypedFilter: &pbsearchbasic.BaseEntity_EntityFilter_WikiFilter{
						WikiFilter: &pbsearchbasic.UniversalFilters_WikiFilter{},
					}},
					EntitySelector: &pbsearchbasic.BaseEntity_EntitySelector{TypedSelector: &pbsearchbasic.BaseEntity_EntitySelector_WikiSelector{
						WikiSelector: &pbsearchbasic.UniversalSelectors_WikiSelector{RelationTag: goproto.Bool(true)},
					}},
				},
			},
		},
	}}, nil
}

// projectCloudDocsPage 是纯投影函数：保留服务端顺序、按实体 ID 去重，并对缺失字段显式报错。
func projectCloudDocsPage(response *pbsearchv2.UniversalSearchResponse) (clouddocs.Page, error) {
	if response == nil {
		return clouddocs.Page{}, errors.New("云文档搜索响应为空 (response)")
	}
	header := response.GetHeader()
	if header == nil {
		return clouddocs.Page{}, errors.New("云文档搜索响应缺少 header")
	}
	if header.GetErrorCode() != 0 {
		return clouddocs.Page{}, fmt.Errorf("云文档搜索返回错误: error_code=%d", header.GetErrorCode())
	}
	if notice := header.GetInvokeAbnormalNotice(); notice != pbsearchcommon.SearchCommonResponseHeader_DEFAULT {
		return clouddocs.Page{}, fmt.Errorf("云文档搜索状态异常: %s", notice.String())
	}
	if header.GetHasMore() && strings.TrimSpace(header.GetPaginationToken()) == "" {
		return clouddocs.Page{}, errors.New("云文档搜索 has_more=true 但缺少 pagination_token")
	}
	page := clouddocs.Page{
		Items:           make([]clouddocs.CloudDoc, 0, len(response.GetResults())),
		HasMore:         header.GetHasMore(),
		PaginationToken: header.GetPaginationToken(),
		Total:           header.GetTotal(),
	}
	seen := make(map[string]struct{}, len(response.GetResults()))
	for index, result := range response.GetResults() {
		if result == nil {
			return clouddocs.Page{}, fmt.Errorf("云文档搜索结果第 %d 项为空 (result)", index)
		}
		id := strings.TrimSpace(result.GetId())
		if id == "" {
			return clouddocs.Page{}, fmt.Errorf("云文档搜索结果第 %d 项缺少 id", index)
		}
		if _, duplicate := seen[id]; duplicate {
			continue
		}
		switch result.GetType() {
		case pbsearchbasic.SearchEntityType_DOC:
			doc, err := projectCloudDocResult(id, result)
			if err != nil {
				return clouddocs.Page{}, fmt.Errorf("云文档 DOC 结果 %q: %w", id, err)
			}
			page.Items = append(page.Items, doc)
		case pbsearchbasic.SearchEntityType_WIKI:
			doc, err := projectCloudWikiResult(id, result)
			if err != nil {
				return clouddocs.Page{}, fmt.Errorf("云文档 WIKI 结果 %q: %w", id, err)
			}
			page.Items = append(page.Items, doc)
		default:
			continue
		}
		seen[id] = struct{}{}
	}
	return page, nil
}

func projectCloudDocResult(id string, result *pbsearchcommon.SearchResult) (clouddocs.CloudDoc, error) {
	meta := result.GetResultMeta().GetDocMeta()
	if meta == nil {
		return clouddocs.CloudDoc{}, errors.New("缺少 doc_meta")
	}
	title, err := cloudDocResultTitle(result)
	if err != nil {
		return clouddocs.CloudDoc{}, err
	}
	if strings.TrimSpace(meta.GetUrl()) == "" {
		return clouddocs.CloudDoc{}, errors.New("缺少 doc_meta.url")
	}
	if strings.TrimSpace(meta.GetMessageSenderName()) == "" {
		return clouddocs.CloudDoc{}, errors.New("缺少 doc_meta.message_sender_name")
	}
	if meta.UpdateTime == nil {
		return clouddocs.CloudDoc{}, errors.New("缺少 doc_meta.update_time")
	}
	if err := validateCloudDocMessage(meta.GetChatId(), meta.GetMessageId(), meta.GetPosition()); err != nil {
		return clouddocs.CloudDoc{}, err
	}
	return clouddocs.CloudDoc{
		ID: id, Title: title, URL: meta.GetUrl(), Type: cloudDocType(meta.GetType()), SenderName: meta.GetMessageSenderName(),
		UpdatedAt: time.Unix(meta.GetUpdateTime(), 0), ChatID: meta.GetChatId(), MessageID: meta.GetMessageId(), Position: meta.GetPosition(),
	}, nil
}

func projectCloudWikiResult(id string, result *pbsearchcommon.SearchResult) (clouddocs.CloudDoc, error) {
	meta := result.GetResultMeta().GetWikiMeta()
	if meta == nil {
		return clouddocs.CloudDoc{}, errors.New("缺少 wiki_meta")
	}
	title, err := cloudDocResultTitle(result)
	if err != nil {
		return clouddocs.CloudDoc{}, err
	}
	url := meta.GetUrl()
	if strings.TrimSpace(url) == "" {
		url = meta.GetDocUrl()
	}
	if strings.TrimSpace(url) == "" {
		return clouddocs.CloudDoc{}, errors.New("缺少 wiki_meta.url/doc_url")
	}
	if strings.TrimSpace(meta.GetMessageSenderName()) == "" {
		return clouddocs.CloudDoc{}, errors.New("缺少 wiki_meta.message_sender_name")
	}
	if meta.UpdateTime == nil {
		return clouddocs.CloudDoc{}, errors.New("缺少 wiki_meta.update_time")
	}
	if err := validateCloudDocMessage(meta.GetChatId(), meta.GetMessageId(), meta.GetPosition()); err != nil {
		return clouddocs.CloudDoc{}, err
	}
	return clouddocs.CloudDoc{
		ID: id, Title: title, URL: url, Type: cloudDocType(meta.GetType()), SenderName: meta.GetMessageSenderName(),
		UpdatedAt: time.Unix(meta.GetUpdateTime(), 0), ChatID: meta.GetChatId(), MessageID: meta.GetMessageId(), Position: meta.GetPosition(),
	}, nil
}

func validateCloudDocMessage(chatID, messageID string, position int32) error {
	if strings.TrimSpace(chatID) == "" {
		return errors.New("缺少 chat_id")
	}
	if strings.TrimSpace(messageID) == "" {
		return errors.New("缺少 message_id")
	}
	if position <= 0 {
		return errors.New("缺少有效 position")
	}
	return nil
}

func cloudDocResultTitle(result *pbsearchcommon.SearchResult) (string, error) {
	title := result.GetRawTitleHighlighted()
	if strings.TrimSpace(title) == "" {
		title = result.GetTitleHighlighted()
	}
	title = strings.TrimSpace(html.UnescapeString(cloudDocHighlightTag.ReplaceAllString(title, "")))
	if title == "" {
		return "", errors.New("缺少 title_highlighted/raw_title_highlighted")
	}
	return title, nil
}

func cloudDocType(docType pbentities.Doc_Type) clouddocs.DocType {
	switch docType {
	case pbentities.Doc_DOC:
		return clouddocs.DocTypeDoc
	case pbentities.Doc_SHEET:
		return clouddocs.DocTypeSheet
	case pbentities.Doc_BITABLE:
		return clouddocs.DocTypeBitable
	case pbentities.Doc_MINDNOTE:
		return clouddocs.DocTypeMindnote
	case pbentities.Doc_FILE:
		return clouddocs.DocTypeFile
	case pbentities.Doc_SLIDE:
		return clouddocs.DocTypeSlide
	case pbentities.Doc_WIKI:
		return clouddocs.DocTypeWiki
	case pbentities.Doc_DOCX:
		return clouddocs.DocTypeDocx
	case pbentities.Doc_FOLDER:
		return clouddocs.DocTypeFolder
	case pbentities.Doc_CATALOG:
		return clouddocs.DocTypeCatalog
	case pbentities.Doc_SLIDES:
		return clouddocs.DocTypeSlides
	case pbentities.Doc_SHORTCUT:
		return clouddocs.DocTypeShortcut
	default:
		return clouddocs.DocTypeUnknown
	}
}
