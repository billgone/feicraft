package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	SearchEngineFTS5 = "fts5"
	SearchEngineLike = "like"

	searchMaxLimit   = 100
	searchMaxOffset  = 10000
	searchMaxQuery   = 256
	snippetMarkOpen  = "\x01"
	snippetMarkClose = "\x02"
)

// Highlight 是摘要中的显示层高亮范围，使用 Unicode 码点偏移，不修改原文。
type Highlight struct {
	Start int
	End   int
}

// SearchMessageQuery 限定账号和可选会话；Offset 从零开始。
type SearchMessageQuery struct {
	AccountID string
	ChatID    string
	Query     string
	Limit     int
	Offset    int
}

// SearchTextQuery 是联系人、会话本地搜索的共用分页参数。
type SearchTextQuery struct {
	AccountID string
	Query     string
	Limit     int
	Offset    int
}

type SearchMessage struct {
	Message    Message
	Snippet    string
	Highlights []Highlight
}

type SearchMessagePage struct {
	Items      []SearchMessage
	Total      int
	NextOffset int
	Engine     string
}

type SearchChat struct {
	Chat       Chat
	Highlights []Highlight
}

type SearchTextPage struct {
	Items      []SearchChat
	Total      int
	NextOffset int
}

type SearchContact struct {
	User       UserCache
	Highlights []Highlight
}

type SearchContactPage struct {
	Items      []SearchContact
	Total      int
	NextOffset int
}

// SearchStore 在消息存储上建立独立全文索引；FTS5 不可用时透明使用字面量 LIKE。
// 它不拥有 SQLiteStore，调用方关闭原存储即可。
type SearchStore struct {
	store *SQLiteStore
	fts   bool
}

// NewSearchStore 创建搜索索引并回填已有消息；不改变主 schema 版本。
func NewSearchStore(store *SQLiteStore) (*SearchStore, error) {
	return newSearchStore(store, true)
}

func newSearchStore(store *SQLiteStore, allowFTS bool) (*SearchStore, error) {
	if store == nil {
		return nil, errors.New("消息存储不能为空")
	}
	s := &SearchStore{store: store}
	store.mu.Lock()
	defer store.mu.Unlock()
	if store.closed {
		return nil, ErrClosed
	}
	ctx := context.Background()
	if allowFTS {
		err := s.ensureFTS(ctx)
		if err == nil {
			s.fts = true
			return s, nil
		}
	}
	// 索引只是加速结构，不能因为可选 FTS 模块缺失而阻断搜索。
	if _, err := store.db.ExecContext(ctx, `CREATE INDEX IF NOT EXISTS search_chats_name ON chats(account_id, name);
CREATE INDEX IF NOT EXISTS search_users_name ON user_cache(account_id, display_name)`); err != nil {
		return nil, fmt.Errorf("创建搜索降级索引失败: %w", err)
	}
	return s, nil
}

// MessageEngine 返回实际使用的消息搜索引擎。
func (s *SearchStore) MessageEngine() string {
	if s.fts {
		return SearchEngineFTS5
	}
	return SearchEngineLike
}

// MessageEngineFor 报告指定关键词实际采用的引擎；unicode61 不对中文分词，
// 短中文关键词使用字面量扫描，避免 FTS 返回误导性的空结果。
func (s *SearchStore) MessageEngineFor(query string) string {
	if s.fts && ftsCompatible(query) {
		return SearchEngineFTS5
	}
	return SearchEngineLike
}

func ftsCompatible(value string) bool {
	hasToken := false
	for _, r := range value {
		if r >= 0x3400 && r <= 0x9fff || r >= 0xf900 && r <= 0xfaff {
			return false
		}
		if r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' {
			hasToken = true
		}
	}
	return hasToken
}

func (s *SearchStore) ensureFTS(ctx context.Context) error {
	tx, err := s.store.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `CREATE VIRTUAL TABLE IF NOT EXISTS messages_fts USING fts5(
 text_summary, content='messages', content_rowid='rowid', tokenize='unicode61');
CREATE TRIGGER IF NOT EXISTS messages_fts_insert AFTER INSERT ON messages BEGIN
 INSERT INTO messages_fts(rowid, text_summary) VALUES(new.rowid, new.text_summary); END;
CREATE TRIGGER IF NOT EXISTS messages_fts_delete AFTER DELETE ON messages BEGIN
 INSERT INTO messages_fts(messages_fts, rowid, text_summary) VALUES('delete', old.rowid, old.text_summary); END;
CREATE TRIGGER IF NOT EXISTS messages_fts_update AFTER UPDATE OF text_summary ON messages BEGIN
 INSERT INTO messages_fts(messages_fts, rowid, text_summary) VALUES('delete', old.rowid, old.text_summary);
 INSERT INTO messages_fts(rowid, text_summary) VALUES(new.rowid, new.text_summary); END;
INSERT INTO messages_fts(messages_fts) VALUES('rebuild');`); err != nil {
		return err
	}
	return tx.Commit()
}

// SearchMessages 使用账号键过滤，按消息位置、会话与 ID 稳定倒序分页。
func (s *SearchStore) SearchMessages(ctx context.Context, query SearchMessageQuery) (SearchMessagePage, error) {
	query.Query = strings.TrimSpace(query.Query)
	if err := validateSearchTextQuery(query.AccountID, query.Query, query.Limit, query.Offset); err != nil {
		return SearchMessagePage{}, err
	}
	s.store.mu.Lock()
	defer s.store.mu.Unlock()
	if s.store.closed {
		return SearchMessagePage{}, ErrClosed
	}
	page := SearchMessagePage{Engine: s.MessageEngineFor(query.Query), Items: []SearchMessage{}}
	if err := ctx.Err(); err != nil {
		return SearchMessagePage{}, err
	}
	useFTS := s.MessageEngineFor(query.Query) == SearchEngineFTS5
	var total int
	var err error
	if useFTS {
		total, err = s.countFTS(ctx, query)
	} else {
		total, err = s.countLikeMessages(ctx, query)
	}
	if err != nil {
		return SearchMessagePage{}, fmt.Errorf("统计消息搜索结果失败: %w", err)
	}
	page.Total = total
	if total <= query.Offset {
		return page, nil
	}
	selectSQL := messageSelect
	args := []any{}
	where := " WHERE account_id=?"
	whereArgs := []any{query.AccountID}
	if query.ChatID != "" {
		where += " AND chat_id=?"
		whereArgs = append(whereArgs, query.ChatID)
	}
	matchSQL := ""
	if useFTS {
		selectSQL = `SELECT m.account_id, m.chat_id, m.message_id, m.sender_id, m.message_type, m.text_summary,
 snippet(messages_fts, 0, ?, ?, ' … ', 32), COALESCE(m.content_json,''), m.position,
 m.root_id, m.parent_id, m.thread_id, m.status, m.at_me, m.origin, m.stale, m.is_self,
 m.created_at, m.received_at, m.updated_at, COALESCE(m.media_json,'')
 FROM messages_fts JOIN messages AS m ON m.rowid=messages_fts.rowid`
		args = append(args, snippetMarkOpen, snippetMarkClose)
		matchSQL = " AND messages_fts MATCH ?"
		whereArgs = append(whereArgs, ftsExpression(query.Query))
	} else {
		selectSQL = strings.Replace(messageSelect, "text_summary, COALESCE", "text_summary, text_summary, COALESCE", 1)
		matchSQL = " AND instr(lower(text_summary), lower(?))>0"
		whereArgs = append(whereArgs, query.Query)
	}
	orderSQL := " ORDER BY position DESC, chat_id DESC, message_id DESC LIMIT ? OFFSET ?"
	args = append(args, whereArgs...)
	args = append(args, query.Limit, query.Offset)
	rows, err := s.store.db.QueryContext(ctx, selectSQL+where+matchSQL+orderSQL, args...)
	if err != nil {
		return SearchMessagePage{}, fmt.Errorf("搜索消息失败: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var item SearchMessage
		var snippet string
		var atMe, stale, isSelf boolScanner
		var content, created, received, updated, media sql.NullString
		scan := []any{&item.Message.AccountID, &item.Message.ChatID, &item.Message.MessageID, &item.Message.SenderID,
			&item.Message.MessageType, &item.Message.TextSummary, &snippet, &content, &item.Message.Position,
			&item.Message.RootID, &item.Message.ParentID, &item.Message.ThreadID, &item.Message.Status, &atMe,
			&item.Message.Origin, &stale, &item.Message.IsSelf, &created, &received, &updated, &media}
		if err := rows.Scan(scan...); err != nil {
			return SearchMessagePage{}, fmt.Errorf("读取搜索结果失败: %w", err)
		}
		item.Message.ContentJSON, item.Message.MediaJSON = content.String, media.String
		item.Message.AtMe, item.Message.Stale, item.Message.IsSelf = atMe.value, stale.value, isSelf.value
		item.Message.CreatedAt, _ = parseStoredTime(created.String)
		item.Message.ReceivedAt, _ = parseStoredTime(received.String)
		item.Message.UpdatedAt, _ = parseStoredTime(updated.String)
		if useFTS {
			item.Snippet, item.Highlights = decodeSnippet(snippet)
		} else {
			item.Snippet, item.Highlights = boundedSnippet(item.Message.TextSummary, query.Query)
		}
		page.Items = append(page.Items, item)
	}
	if err := rows.Err(); err != nil {
		return SearchMessagePage{}, fmt.Errorf("读取搜索结果失败: %w", err)
	}
	if query.Offset+len(page.Items) < total {
		page.NextOffset = query.Offset + len(page.Items)
	}
	return page, nil
}

func (s *SearchStore) countFTS(ctx context.Context, query SearchMessageQuery) (int, error) {
	sqlText := "SELECT COUNT(*) FROM messages_fts JOIN messages ON messages.rowid=messages_fts.rowid WHERE messages.account_id=?"
	args := []any{query.AccountID}
	if query.ChatID != "" {
		sqlText += " AND messages.chat_id=?"
		args = append(args, query.ChatID)
	}
	sqlText += " AND messages_fts MATCH ?"
	args = append(args, ftsExpression(query.Query))
	var total int
	err := s.store.db.QueryRowContext(ctx, sqlText, args...).Scan(&total)
	return total, err
}

func (s *SearchStore) countLikeMessages(ctx context.Context, query SearchMessageQuery) (int, error) {
	sqlText := "SELECT COUNT(*) FROM messages WHERE account_id=?"
	args := []any{query.AccountID}
	if query.ChatID != "" {
		sqlText += " AND chat_id=?"
		args = append(args, query.ChatID)
	}
	sqlText += " AND instr(lower(text_summary), lower(?))>0"
	args = append(args, query.Query)
	var total int
	err := s.store.db.QueryRowContext(ctx, sqlText, args...).Scan(&total)
	return total, err
}

// SearchChats 搜索会话名和会话 ID；结果为本地缓存来源。
func (s *SearchStore) SearchChats(ctx context.Context, query SearchTextQuery) (SearchTextPage, error) {
	query.Query = strings.TrimSpace(query.Query)
	if err := validateSearchTextQuery(query.AccountID, query.Query, query.Limit, query.Offset); err != nil {
		return SearchTextPage{}, err
	}
	s.store.mu.Lock()
	defer s.store.mu.Unlock()
	if s.store.closed {
		return SearchTextPage{}, ErrClosed
	}
	page, err := s.searchChatRows(ctx, `SELECT account_id, chat_id, chat_type, name, last_position, unread_count, active_at FROM chats
 WHERE account_id=? AND (instr(lower(name), lower(?))>0 OR instr(lower(chat_id), lower(?))>0)`, query, []any{query.AccountID, query.Query, query.Query},
		" ORDER BY active_at DESC, chat_id ASC")
	if err != nil {
		return SearchTextPage{}, err
	}
	return page, nil
}

// SearchContacts 搜索缓存姓名、用户 ID 和部门 ID；不发起网络请求。
func (s *SearchStore) SearchContacts(ctx context.Context, query SearchTextQuery) (SearchContactPage, error) {
	if err := validateSearchTextQuery(query.AccountID, query.Query, query.Limit, query.Offset); err != nil {
		return SearchContactPage{}, err
	}
	s.store.mu.Lock()
	defer s.store.mu.Unlock()
	if s.store.closed {
		return SearchContactPage{}, ErrClosed
	}
	rows, err := s.store.db.QueryContext(ctx, `SELECT account_id, user_id, display_name, avatar_key, avatar_url, user_type,
 COALESCE(department_ids_json,'[]'), fetched_at, expires_at FROM user_cache
 WHERE account_id=? AND (instr(lower(display_name), lower(?))>0 OR instr(lower(user_id), lower(?))>0 OR instr(lower(COALESCE(department_ids_json,'')), lower(?))>0)
 ORDER BY display_name ASC, user_id ASC LIMIT ? OFFSET ?`, query.AccountID, query.Query, query.Query, query.Query, query.Limit, query.Offset)
	if err != nil {
		return SearchContactPage{}, fmt.Errorf("搜索联系人失败: %w", err)
	}
	defer rows.Close()
	page := SearchContactPage{Items: []SearchContact{}}
	for rows.Next() {
		var item SearchContact
		var departments, fetched string
		var expires sql.NullString
		if err := rows.Scan(&item.User.AccountID, &item.User.UserID, &item.User.DisplayName, &item.User.AvatarKey, &item.User.AvatarURL,
			&item.User.UserType, &departments, &fetched, &expires); err != nil {
			return SearchContactPage{}, fmt.Errorf("读取联系人搜索结果失败: %w", err)
		}
		if err := unmarshalStrings(departments, &item.User.DepartmentIDs); err != nil {
			return SearchContactPage{}, err
		}
		item.User.FetchedAt, _ = parseStoredTime(fetched)
		if expires.Valid {
			at, _ := parseStoredTime(expires.String)
			item.User.ExpiresAt = &at
		}
		item.Highlights = locateHighlights(item.User.DisplayName, query.Query)
		if len(item.Highlights) == 0 {
			item.Highlights = locateHighlights(item.User.UserID, query.Query)
		}
		page.Items = append(page.Items, item)
	}
	if err := rows.Err(); err != nil {
		return SearchContactPage{}, fmt.Errorf("读取联系人搜索结果失败: %w", err)
	}
	var total int
	if err := s.store.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM user_cache WHERE account_id=?
 AND (instr(lower(display_name), lower(?))>0 OR instr(lower(user_id), lower(?))>0 OR instr(lower(COALESCE(department_ids_json,'')), lower(?))>0)`,
		query.AccountID, query.Query, query.Query, query.Query).Scan(&total); err != nil {
		return SearchContactPage{}, fmt.Errorf("统计联系人搜索结果失败: %w", err)
	}
	page.Total = total
	page.NextOffset = nextSearchOffset(query.Offset, len(page.Items), total)
	return page, nil
}

func (s *SearchStore) searchChatRows(ctx context.Context, sqlText string, query SearchTextQuery, args []any, order string) (SearchTextPage, error) {
	var total int
	if err := s.store.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM chats WHERE account_id=? AND (instr(lower(name), lower(?))>0 OR instr(lower(chat_id), lower(?))>0)`,
		query.AccountID, query.Query, query.Query).Scan(&total); err != nil {
		return SearchTextPage{}, fmt.Errorf("统计会话搜索结果失败: %w", err)
	}
	args = append(args, query.Limit, query.Offset)
	rows, err := s.store.db.QueryContext(ctx, sqlText+order+" LIMIT ? OFFSET ?", args...)
	if err != nil {
		return SearchTextPage{}, fmt.Errorf("搜索会话失败: %w", err)
	}
	defer rows.Close()
	page := SearchTextPage{Items: []SearchChat{}, Total: total}
	for rows.Next() {
		var item SearchChat
		var active sql.NullString
		if err := rows.Scan(&item.Chat.AccountID, &item.Chat.ChatID, &item.Chat.ChatType, &item.Chat.Name, &item.Chat.LastPosition,
			&item.Chat.UnreadCount, &active); err != nil {
			return SearchTextPage{}, fmt.Errorf("读取会话搜索结果失败: %w", err)
		}
		if active.Valid {
			at, _ := parseStoredTime(active.String)
			item.Chat.ActiveAt = &at
		}
		item.Highlights = locateHighlights(item.Chat.Name, query.Query)
		if len(item.Highlights) == 0 {
			item.Highlights = locateHighlights(item.Chat.ChatID, query.Query)
		}
		page.Items = append(page.Items, item)
	}
	if err := rows.Err(); err != nil {
		return SearchTextPage{}, fmt.Errorf("读取会话搜索结果失败: %w", err)
	}
	page.NextOffset = nextSearchOffset(query.Offset, len(page.Items), total)
	return page, nil
}

func validateSearchTextQuery(accountID, query string, limit, offset int) error {
	if strings.TrimSpace(accountID) == "" {
		return errors.New("搜索账号不能为空")
	}
	query = strings.TrimSpace(query)
	if query == "" || utf8.RuneCountInString(query) > searchMaxQuery || utf8.ValidString(query) == false {
		return errors.New("搜索关键词无效或超过长度上限")
	}
	if limit <= 0 || limit > searchMaxLimit || offset < 0 || offset > searchMaxOffset {
		return errors.New("搜索分页参数无效")
	}
	return nil
}

func nextSearchOffset(offset, count, total int) int {
	if offset+count < total {
		return offset + count
	}
	return 0
}

func ftsExpression(query string) string {
	parts := strings.Fields(query)
	for i := range parts {
		parts[i] = `"` + strings.ReplaceAll(parts[i], `"`, `""`) + `"`
	}
	return strings.Join(parts, " AND ")
}

func decodeSnippet(snippet string) (string, []Highlight) {
	var text strings.Builder
	highlights := []Highlight{}
	start := -1
	for _, r := range snippet {
		switch r {
		case rune(snippetMarkOpen[0]):
			start = utf8.RuneCountInString(text.String())
		case rune(snippetMarkClose[0]):
			if start >= 0 {
				highlights = append(highlights, Highlight{Start: start, End: utf8.RuneCountInString(text.String())})
				start = -1
			}
		default:
			text.WriteRune(r)
		}
	}
	return text.String(), highlights
}

func boundedSnippet(text, query string) (string, []Highlight) {
	runes := []rune(text)
	if len(runes) <= 240 {
		return text, locateHighlights(text, query)
	}
	index := strings.Index(strings.ToLower(text), strings.ToLower(query))
	if index < 0 {
		return string(runes[:160]) + " …", []Highlight{}
	}
	matchStart := utf8.RuneCountInString(text[:index])
	matchEnd := matchStart + utf8.RuneCountInString(query)
	start := matchStart - 60
	if start < 0 {
		start = 0
	}
	end := matchEnd + 120
	if end > len(runes) {
		end = len(runes)
	}
	snippet := string(runes[start:end])
	if start > 0 {
		snippet = "…" + snippet
	}
	if end < len(runes) {
		snippet += " …"
	}
	prefix := 0
	if start > 0 {
		prefix = 1
	}
	return snippet, []Highlight{{Start: matchStart - start + prefix, End: matchEnd - start + prefix}}
}

func locateHighlights(text, query string) []Highlight {
	index := strings.Index(strings.ToLower(text), strings.ToLower(query))
	if index < 0 {
		return []Highlight{}
	}
	start := utf8.RuneCountInString(text[:index])
	return []Highlight{{Start: start, End: start + utf8.RuneCountInString(query)}}
}

func parseStoredTime(value string) (time.Time, error) {
	return time.Parse(time.RFC3339Nano, value)
}

func unmarshalStrings(value string, destination *[]string) error {
	if err := json.Unmarshal([]byte(value), destination); err != nil {
		return fmt.Errorf("读取部门缓存失败: %w", err)
	}
	return nil
}
