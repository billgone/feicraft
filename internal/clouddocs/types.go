// Package clouddocs 定义会话内云文档搜索的领域模型，不依赖具体传输协议。
package clouddocs

import "time"

// DocType 是云文档列表使用的基础类型分类。
type DocType string

const (
	DocTypeDoc      DocType = "doc"
	DocTypeSheet    DocType = "sheet"
	DocTypeBitable  DocType = "bitable"
	DocTypeMindnote DocType = "mindnote"
	DocTypeFile     DocType = "file"
	DocTypeSlide    DocType = "slide"
	DocTypeWiki     DocType = "wiki"
	DocTypeDocx     DocType = "docx"
	DocTypeFolder   DocType = "folder"
	DocTypeCatalog  DocType = "catalog"
	DocTypeSlides   DocType = "slides"
	DocTypeShortcut DocType = "shortcut"
	DocTypeUnknown  DocType = "unknown"
)

// Request 是一次会话内云文档搜索请求。
type Request struct {
	ChatID          string
	Query           string
	SearchSession   string
	Sequence        int32
	PaginationToken string
}

// Page 是一页云文档搜索结果。
type Page struct {
	Items           []CloudDoc
	HasMore         bool
	PaginationToken string
	Total           int32
}

// CloudDoc 是云文档列表的一行。
type CloudDoc struct {
	ID         string
	Title      string
	URL        string
	Type       DocType
	SenderName string
	UpdatedAt  time.Time
	ChatID     string
	MessageID  string
	Position   int32
}
