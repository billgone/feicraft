package feishumock

import (
	"errors"
	"fmt"
	"strings"
	"sync"

	pbentities "github.com/billgone/feicraft/internal/pb/basic/v1/entities"
	pbsearchbasic "github.com/billgone/feicraft/internal/pb/search/v2/basic"
	pbsearchcommon "github.com/billgone/feicraft/internal/pb/search/v2/common"
	pbsearchmeta "github.com/billgone/feicraft/internal/pb/search/v2/meta_maps"
	pbsearchv2 "github.com/billgone/feicraft/internal/pb/search/v2/universal_search"
	"github.com/billgone/feicraft/internal/proto"
	goproto "google.golang.org/protobuf/proto"
)

const (
	cloudDocSearchScene  = "SEARCH_DOCS_WIKI_IN_CHAT_SCENE"
	cloudDocPullScene    = "PULL_DOCS_WIKI_IN_CHAT_SCENE"
	cloudDocMockPageSize = 2
)

// cloudDocServers 把云文档搜索会话挂在 Mock Server 上；使用独立映射是为了
// 不修改其他会话正在改动的 scenario/state 文件。键由 Server 生命周期拥有。
var cloudDocServers sync.Map // map[*Server]*cloudDocServerState

type cloudDocServerState struct {
	mu       sync.Mutex
	sessions map[string]*cloudDocSearchSession
}

type cloudDocSearchSession struct {
	chatID    string
	query     string
	scene     string
	items     []cloudDocFixture
	offset    int
	nextToken string
	lastSeqID int32
}

type cloudDocFixture struct {
	id        string
	title     string
	url       string
	docURL    string
	sender    string
	chatID    string
	messageID string
	position  int32
	updatedAt int64
	docType   pbentities.Doc_Type
	entity    pbsearchbasic.SearchEntityType
}

var cloudDocFixtures = []cloudDocFixture{
	{id: "mock-cloud-doc-1", title: "迭代 048 需求", url: "https://example.test/doc/iter-048", sender: "Mock 同事", chatID: groupChatID, messageID: "740000000000000201", position: 3, updatedAt: 1767225600, docType: pbentities.Doc_DOC, entity: pbsearchbasic.SearchEntityType_DOC},
	{id: "mock-cloud-wiki-1", title: "接口协议评审", docURL: "https://example.test/wiki/interface-review", sender: "Mock 设计", chatID: groupChatID, messageID: "740000000000000202", position: 4, updatedAt: 1767225601, docType: pbentities.Doc_DOCX, entity: pbsearchbasic.SearchEntityType_WIKI},
	{id: "mock-cloud-doc-2", title: "发布检查清单", url: "https://example.test/sheet/release", sender: "Mock 机器人", chatID: groupChatID, messageID: "740000000000000203", position: 5, updatedAt: 1767225602, docType: pbentities.Doc_SHEET, entity: pbsearchbasic.SearchEntityType_DOC},
	{id: "mock-cloud-wiki-2", title: "会话云文档设计", url: "https://example.test/wiki/chat-doc-design", sender: "Mock 同事", chatID: groupChatID, messageID: "740000000000000204", position: 6, updatedAt: 1767225603, docType: pbentities.Doc_DOCX, entity: pbsearchbasic.SearchEntityType_WIKI},
}

func cloudDocStateFor(s *Server) *cloudDocServerState {
	state, _ := cloudDocServers.LoadOrStore(s, &cloudDocServerState{sessions: map[string]*cloudDocSearchSession{}})
	return state.(*cloudDocServerState)
}

// isLegacyUniversalSearchV2Request 识别联系人模块仍在使用的 40102 SMART_SEARCH。
// 云文档请求走严格有状态处理器；旧联系人请求保留既有空响应语义，避免同命令回归。
func isLegacyUniversalSearchV2Request(payload []byte) bool {
	var request pbsearchv2.UniversalSearchRequest
	if err := goproto.Unmarshal(payload, &request); err != nil {
		return false
	}
	return request.GetHeader().GetSearchContext().GetTagName() == "SMART_SEARCH"
}

// cmdSearchCloudDocs 处理 cmd 40102 的会话云文档搜索，校验官方请求形状并维护分页会话。
func (s *Server) cmdSearchCloudDocs(req *proto.Packet) (goproto.Message, error) {
	var request pbsearchv2.UniversalSearchRequest
	if err := goproto.Unmarshal(req.Payload, &request); err != nil {
		return nil, fmt.Errorf("解析 40102 云文档请求失败: %w", err)
	}
	header := request.GetHeader()
	if header == nil {
		return nil, errors.New("40102 缺少 header")
	}
	if header.SearchSession == nil || strings.TrimSpace(header.GetSearchSession()) == "" {
		return nil, errors.New("40102 缺少 search_session")
	}
	if header.SessionSeqId == nil || header.GetSessionSeqId() < 0 {
		return nil, errors.New("40102 缺少有效 session_seq_id")
	}
	if header.Query == nil {
		return nil, errors.New("40102 缺少 query")
	}
	if header.IsForce == nil || !header.GetIsForce() {
		return nil, errors.New("40102 缺少 is_force=true")
	}
	if header.TitleLayout == nil || header.TitleLayout.Width == nil || header.GetTitleLayout().GetWidth() != 100 {
		return nil, errors.New("40102 缺少 title_layout.width=100")
	}
	searchContext := header.GetSearchContext()
	if searchContext == nil {
		return nil, errors.New("40102 缺少 search_context")
	}
	query := strings.TrimSpace(header.GetQuery())
	scene := cloudDocPullScene
	if query != "" {
		scene = cloudDocSearchScene
	}
	if searchContext.TagName == nil || searchContext.GetTagName() != scene {
		return nil, fmt.Errorf("40102 scene 必须为 %s", scene)
	}
	if searchContext.RequestSource == nil || searchContext.GetRequestSource() != pbsearchbasic.BaseEntity_SearchContext_COMBINE_SERVER_AND_HOLD {
		return nil, errors.New("40102 request_source 必须为 COMBINE_SERVER_AND_HOLD")
	}
	commonFilter := searchContext.GetCommonFilter()
	if commonFilter == nil || commonFilter.ChatId == nil || strings.TrimSpace(commonFilter.GetChatId()) == "" {
		return nil, errors.New("40102 缺少 common_filter.chat_id")
	}
	if commonFilter.IncludeOuterTenant == nil || !commonFilter.GetIncludeOuterTenant() {
		return nil, errors.New("40102 缺少 include_outer_tenant=true")
	}
	chatID := commonFilter.GetChatId()
	if _, err := s.requireChat(chatID); err != nil {
		return nil, err
	}
	if err := validateCloudDocEntities(searchContext.GetEntityItems()); err != nil {
		return nil, err
	}

	state := cloudDocStateFor(s)
	state.mu.Lock()
	defer state.mu.Unlock()
	sessionID := header.GetSearchSession()
	token := strings.TrimSpace(header.GetPaginationToken())
	session, exists := state.sessions[sessionID]
	if exists {
		if token == "" {
			return nil, errors.New("40102 search_session 已存在；新查询必须使用新 search_session")
		}
		if token != session.nextToken {
			return nil, errors.New("40102 pagination_token 与 search_session 不匹配或已过期")
		}
		if session.chatID != chatID || session.query != query || session.scene != scene {
			return nil, errors.New("40102 翻页请求的 chat_id/query/scene 与原 search_session 不一致")
		}
	} else {
		if token != "" {
			return nil, errors.New("40102 pagination_token 没有对应的 search_session")
		}
		session = &cloudDocSearchSession{chatID: chatID, query: query, scene: scene, items: filterCloudDocFixtures(chatID, query)}
		state.sessions[sessionID] = session
	}
	session.lastSeqID = header.GetSessionSeqId()

	start := session.offset
	end := start + cloudDocMockPageSize
	if end > len(session.items) {
		end = len(session.items)
	}
	hasMore := end < len(session.items)
	session.offset = end
	session.nextToken = ""
	if hasMore {
		session.nextToken = fmt.Sprintf("cloud-doc-%s-page-%d", sessionID, end)
	}
	response := &pbsearchv2.UniversalSearchResponse{
		Header: &pbsearchcommon.SearchCommonResponseHeader{
			SearchSession:   goproto.String(sessionID),
			SessionSeqId:    goproto.Int32(session.lastSeqID),
			Total:           goproto.Int32(int32(len(session.items))),
			HasMore:         goproto.Bool(hasMore),
			PaginationToken: goproto.String(session.nextToken),
		},
		Results: make([]*pbsearchcommon.SearchResult, 0, end-start),
	}
	for _, fixture := range session.items[start:end] {
		response.Results = append(response.Results, cloudDocFixtureResult(fixture, query))
	}
	return response, nil
}

func validateCloudDocEntities(items []*pbsearchbasic.BaseEntity_EntityItem) error {
	if len(items) != 2 {
		return errors.New("40102 必须且只能包含 DOC 与 WIKI 两个 entity item")
	}
	var docCount, wikiCount int
	for _, item := range items {
		if item == nil {
			return errors.New("40102 entity item 为空")
		}
		switch item.GetType() {
		case pbsearchbasic.SearchEntityType_DOC:
			docCount++
			if item.GetEntitySelector().GetDocSelector().GetRelationTag() != true {
				return errors.New("40102 DOC entity 缺少 selector.relation_tag=true")
			}
		case pbsearchbasic.SearchEntityType_WIKI:
			wikiCount++
			if item.GetEntitySelector().GetWikiSelector().GetRelationTag() != true {
				return errors.New("40102 WIKI entity 缺少 selector.relation_tag=true")
			}
		default:
			return errors.New("40102 entity item 必须仅包含 DOC 与 WIKI")
		}
	}
	if docCount != 1 || wikiCount != 1 {
		return errors.New("40102 必须且只能包含 DOC 与 WIKI 两个 entity item")
	}
	return nil
}

func filterCloudDocFixtures(chatID, query string) []cloudDocFixture {
	items := make([]cloudDocFixture, 0, len(cloudDocFixtures))
	for _, fixture := range cloudDocFixtures {
		if fixture.chatID != chatID {
			continue
		}
		if query != "" && !strings.Contains(strings.ToLower(fixture.title), strings.ToLower(query)) {
			continue
		}
		items = append(items, fixture)
	}
	return items
}

func cloudDocFixtureResult(fixture cloudDocFixture, query string) *pbsearchcommon.SearchResult {
	highlighted := fixture.title
	if query != "" {
		if index := strings.Index(strings.ToLower(fixture.title), strings.ToLower(query)); index >= 0 {
			highlighted = fixture.title[:index] + "<h>" + fixture.title[index:index+len(query)] + "</h>" + fixture.title[index+len(query):]
		}
	}
	result := &pbsearchcommon.SearchResult{
		Id:               goproto.String(fixture.id),
		SourceType:       pbsearchcommon.ResultSourceType_DEFAULT.Enum(),
		Type:             fixture.entity.Enum(),
		TitleHighlighted: goproto.String(highlighted),
	}
	if fixture.entity == pbsearchbasic.SearchEntityType_DOC {
		result.RawTitleHighlighted = goproto.String(fixture.title)
		result.ResultMeta = &pbsearchcommon.SearchResult_ResultMeta{TypedMeta: &pbsearchcommon.SearchResult_ResultMeta_DocMeta{DocMeta: &pbsearchmeta.DocMeta{
			Id: goproto.String(fixture.id), Type: fixture.docType.Enum(), UpdateTime: goproto.Int64(fixture.updatedAt), Url: goproto.String(fixture.url),
			MessageSenderName: goproto.String(fixture.sender), ChatId: goproto.String(fixture.chatID), MessageId: goproto.String(fixture.messageID), Position: goproto.Int32(fixture.position),
		}}}
	} else {
		result.ResultMeta = &pbsearchcommon.SearchResult_ResultMeta{TypedMeta: &pbsearchcommon.SearchResult_ResultMeta_WikiMeta{WikiMeta: &pbsearchmeta.WikiMeta{
			Id: goproto.String(fixture.id), Type: fixture.docType.Enum(), UpdateTime: goproto.Int64(fixture.updatedAt), Url: goproto.String(fixture.url), DocUrl: goproto.String(fixture.docURL),
			MessageSenderName: goproto.String(fixture.sender), ChatId: goproto.String(fixture.chatID), MessageId: goproto.String(fixture.messageID), Position: goproto.Int32(fixture.position),
		}}}
	}
	return result
}
