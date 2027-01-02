package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"modernc.org/sqlite"
)

const (
	busyTimeoutMS = 5000
	schemaVersion = 5
	maxTextBytes  = 1 << 20
)

type migration struct {
	version int
	name    string
	sql     string
}

// 已应用迁移不可修改；schema 变化必须追加新版本。
var migrations = []migration{
	{1, "消息会话用户基线", `
CREATE TABLE chats (
 account_id TEXT NOT NULL, chat_id TEXT NOT NULL, chat_type INTEGER NOT NULL DEFAULT 2,
 name TEXT NOT NULL DEFAULT '', last_position INTEGER NOT NULL DEFAULT 0,
 unread_count INTEGER NOT NULL DEFAULT 0, active_at TEXT, created_at TEXT NOT NULL, updated_at TEXT NOT NULL,
 PRIMARY KEY (account_id, chat_id)
);
CREATE TABLE messages (
 account_id TEXT NOT NULL, chat_id TEXT NOT NULL, message_id TEXT NOT NULL,
 sender_id TEXT NOT NULL DEFAULT '', message_type INTEGER NOT NULL DEFAULT 0,
 text_summary TEXT NOT NULL DEFAULT '', content_json TEXT,
 position INTEGER NOT NULL DEFAULT 0, root_id TEXT NOT NULL DEFAULT '', parent_id TEXT NOT NULL DEFAULT '',
 thread_id TEXT NOT NULL DEFAULT '', status INTEGER NOT NULL DEFAULT 0, at_me INTEGER NOT NULL DEFAULT 0,
 origin TEXT NOT NULL, stale INTEGER NOT NULL DEFAULT 0, is_self INTEGER NOT NULL DEFAULT 0,
 created_at TEXT NOT NULL, received_at TEXT NOT NULL, updated_at TEXT NOT NULL, media_json TEXT,
 PRIMARY KEY (account_id, chat_id, message_id),
 UNIQUE (account_id, message_id)
);
CREATE UNIQUE INDEX messages_position_unique ON messages(account_id, chat_id, position) WHERE position > 0;
CREATE INDEX messages_window_desc ON messages(account_id, chat_id, position DESC, message_id DESC);
CREATE INDEX messages_window_asc ON messages(account_id, chat_id, position ASC, message_id ASC);
CREATE INDEX messages_created ON messages(account_id, chat_id, created_at, message_id);
CREATE INDEX messages_sender ON messages(account_id, sender_id);
CREATE INDEX messages_origin ON messages(account_id, origin, stale);
CREATE INDEX chats_recent ON chats(account_id, active_at DESC, chat_id);
CREATE TABLE user_cache (
 account_id TEXT NOT NULL, user_id TEXT NOT NULL, display_name TEXT NOT NULL DEFAULT '',
 avatar_key TEXT NOT NULL DEFAULT '', avatar_url TEXT NOT NULL DEFAULT '', user_type INTEGER NOT NULL DEFAULT 0,
 department_ids_json TEXT, fetched_at TEXT NOT NULL, expires_at TEXT,
 PRIMARY KEY (account_id, user_id)
);`},
	{2, "补收与已读游标", `
CREATE TABLE cursors (
 account_id TEXT NOT NULL, chat_id TEXT NOT NULL, kind TEXT NOT NULL,
 position INTEGER NOT NULL DEFAULT 0, updated_at TEXT NOT NULL,
 PRIMARY KEY (account_id, chat_id, kind),
 CHECK (kind IN ('read', 'catchup', 'active')),
 CHECK (position >= 0)
);`},
	// 存储规范 3.3：position 不得用唯一约束替代 message_id 去重。v2 的唯一
	// 索引会把与发送合成位置碰撞的对端消息静默判成重复丢弃，必须解除。
	{3, "解除 position 唯一约束", `
DROP INDEX IF EXISTS messages_position_unique;`},
	// iter-010：对端已读水位游标 kind=peer_read。v2 的 CHECK 白名单不含
	// 该 kind（设计"零 schema 改动"前提不成立），按工程规则追加新版本：
	// 重建 cursors 表扩展 CHECK，旧行原样复制，列与主键不变。
	{4, "对端已读水位游标", `
CREATE TABLE cursors_peer_read (
 account_id TEXT NOT NULL, chat_id TEXT NOT NULL, kind TEXT NOT NULL,
 position INTEGER NOT NULL DEFAULT 0, updated_at TEXT NOT NULL,
 PRIMARY KEY (account_id, chat_id, kind),
 CHECK (kind IN ('read', 'catchup', 'active', 'peer_read')),
 CHECK (position >= 0)
);
INSERT INTO cursors_peer_read(account_id, chat_id, kind, position, updated_at)
 SELECT account_id, chat_id, kind, position, updated_at FROM cursors;
DROP TABLE cursors;
ALTER TABLE cursors_peer_read RENAME TO cursors;`},
	// iter-044：cmd 1200 只从当前用户记录移除。tombstone 与 messages 分离，
	// 不复用 status（撤回占位），并在追加路径拦截历史/补收/实时复活。
	{5, "本地消息删除 tombstone", `
CREATE TABLE removed_messages (
 account_id TEXT NOT NULL, chat_id TEXT NOT NULL, message_id TEXT NOT NULL,
 removed_at TEXT NOT NULL,
 PRIMARY KEY (account_id, chat_id, message_id)
);
CREATE INDEX removed_messages_account ON removed_messages(account_id, message_id);`},
}

// SQLiteStore 将写入串行化，并限制为单个连接，避免同进程连接间锁竞争。
type SQLiteStore struct {
	db     *sql.DB
	mu     sync.Mutex
	closed bool
}

var _ MessageStore = (*SQLiteStore)(nil)
var _ MessageRemover = (*SQLiteStore)(nil)
var _ MessageRemovalLister = (*SQLiteStore)(nil)

// DefaultDatabasePath 只负责路径拼接，不导入 MyGo；调用方传入 mygo.App.Path(mygo.PathUserData)。
func DefaultDatabasePath(userDataDir string) string {
	return filepath.Join(userDataDir, "feicraft", "messages.db")
}

// OpenSQLite 创建父目录、迁移并验证数据库；失败时不会删除或覆盖原文件。
func OpenSQLite(path string) (*SQLiteStore, error) {
	if strings.TrimSpace(path) == "" {
		return nil, errors.New("数据库路径不能为空")
	}
	if path != ":memory:" {
		if err := ensureParent(path); err != nil {
			return nil, err
		}
	}
	dsn := path + "?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)&_txlock=immediate"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("打开消息存储失败: %w", err)
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	s := &SQLiteStore{db: db}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := s.migrate(ctx); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

func ensureParent(path string) error {
	parent := filepath.Dir(path)
	if parent == "." {
		return nil
	}
	if err := osMkdirAll(parent); err != nil {
		return fmt.Errorf("创建消息存储目录失败: %w", err)
	}
	return nil
}

func (s *SQLiteStore) Migrate(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ErrClosed
	}
	return s.migrate(ctx)
}

func (s *SQLiteStore) migrate(ctx context.Context) error {
	var tableCount int
	if err := s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='schema_migrations'").Scan(&tableCount); err != nil {
		return fmt.Errorf("读取迁移版本失败: %w", err)
	}
	var version int
	if tableCount > 0 {
		if err := s.db.QueryRowContext(ctx, "SELECT COALESCE(MAX(version), 0) FROM schema_migrations").Scan(&version); err != nil {
			return fmt.Errorf("读取迁移版本失败: %w", err)
		}
	}
	if version > schemaVersion {
		return fmt.Errorf("数据库版本 %d 高于支持版本 %d，拒绝降级写入", version, schemaVersion)
	}
	for _, m := range migrations {
		if m.version <= version {
			continue
		}
		tx, err := s.db.BeginTx(ctx, nil)
		if err != nil {
			return fmt.Errorf("开始迁移失败: %w", err)
		}
		defer tx.Rollback()
		if _, err := tx.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (
version INTEGER PRIMARY KEY, name TEXT NOT NULL, applied_at TEXT NOT NULL)`); err != nil {
			return fmt.Errorf("创建迁移表失败: %w", err)
		}
		if _, err := tx.ExecContext(ctx, m.sql); err != nil {
			return fmt.Errorf("迁移 %d %s 失败: %w", m.version, m.name, err)
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO schema_migrations(version, name, applied_at) VALUES(?, ?, ?)", m.version, m.name, time.Now().UTC().Format(time.RFC3339Nano)); err != nil {
			return fmt.Errorf("记录迁移版本失败: %w", err)
		}
		if err := tx.Commit(); err != nil {
			return fmt.Errorf("提交迁移失败: %w", err)
		}
	}
	return nil
}

func (s *SQLiteStore) SchemaVersion() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return 0
	}
	var version int
	_ = s.db.QueryRow("SELECT COALESCE(MAX(version), 0) FROM schema_migrations").Scan(&version)
	return version
}

func (s *SQLiteStore) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	s.closed = true
	if err := s.db.Close(); err != nil {
		return fmt.Errorf("关闭消息存储失败: %w", err)
	}
	return nil
}

func (s *SQLiteStore) Append(ctx context.Context, row Message) (AppendResult, error) {
	results, err := s.AppendBatch(ctx, []Message{row})
	if err != nil {
		return AppendResult{}, err
	}
	if len(results) != 1 {
		return AppendResult{}, errors.New("写入消息失败: 结果数量异常")
	}
	return results[0], results[0].Error
}

// AppendBatch 每行使用 SAVEPOINT，允许部分成功；每条结果仅在其提交后有效。
func (s *SQLiteStore) AppendBatch(ctx context.Context, rows []Message) ([]AppendResult, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, ErrClosed
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("开始消息写入失败: %w", err)
	}
	defer tx.Rollback()
	results := make([]AppendResult, len(rows))
	for i, input := range rows {
		result, err := s.appendOne(ctx, tx, input)
		if err != nil {
			result.Inserted = false
			result.Error = fmt.Errorf("写入消息失败: %w", sanitizeWriteError(err))
		}
		results[i] = result
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("提交消息写入失败: %w", err)
	}
	return results, nil
}

func (s *SQLiteStore) appendOne(ctx context.Context, tx *sql.Tx, input Message) (result AppendResult, err error) {
	result = AppendResult{Message: input}
	if err := validateMessage(input); err != nil {
		return result, err
	}
	now := time.Now().UTC()
	if input.ReceivedAt.IsZero() {
		input.ReceivedAt = now
	}
	if input.UpdatedAt.IsZero() {
		input.UpdatedAt = now
	}
	result.Message = input
	removed, err := messageRemoved(ctx, tx, input.AccountID, input.ChatID, input.MessageID)
	if err != nil {
		return result, err
	}
	if removed {
		// 历史重载、补收与迟到实时推送共用 Append；tombstone 命中必须按
		// 重复记录忽略，不能重新插入并触发会话/未读/通知副作用。
		result.Inserted = false
		result.DuplicateOf = input.MessageID
		return result, nil
	}
	savepoint := fmt.Sprintf("feicraft_%d", time.Now().UnixNano())
	if _, err := tx.ExecContext(ctx, "SAVEPOINT "+savepoint); err != nil {
		return result, err
	}
	committed := false
	defer func() {
		committed = err == nil
		if committed {
			_, _ = tx.ExecContext(context.Background(), "RELEASE SAVEPOINT "+savepoint)
		} else {
			_, _ = tx.ExecContext(context.Background(), "ROLLBACK TO SAVEPOINT "+savepoint)
			_, _ = tx.ExecContext(context.Background(), "RELEASE SAVEPOINT "+savepoint)
		}
	}()
	res, err := tx.ExecContext(ctx, `INSERT INTO messages(
account_id, chat_id, message_id, sender_id, message_type, text_summary, content_json, position,
root_id, parent_id, thread_id, status, at_me, origin, stale, is_self, created_at, received_at, updated_at, media_json)
VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
ON CONFLICT(account_id, chat_id, message_id) DO NOTHING`,
		input.AccountID, input.ChatID, input.MessageID, input.SenderID, input.MessageType, input.TextSummary, nullableText(input.ContentJSON), input.Position,
		input.RootID, input.ParentID, input.ThreadID, input.Status, boolInt(input.AtMe), input.Origin, boolInt(input.Stale), boolInt(input.IsSelf),
		input.CreatedAt.UTC().Format(time.RFC3339Nano), input.ReceivedAt.UTC().Format(time.RFC3339Nano), input.UpdatedAt.UTC().Format(time.RFC3339Nano), nullableText(input.MediaJSON))
	if err != nil {
		if isUnique(err) {
			result.Inserted = false
			result.DuplicateOf, err = duplicateIdentity(ctx, tx, input)
			if err == nil {
				result.Message, _, err = scanMessage(tx.QueryRowContext(ctx, messageSelect+" WHERE account_id=? AND message_id=?", input.AccountID, result.DuplicateOf))
			}
			if err == nil && result.Message.ChatID != input.ChatID {
				err = errors.New("账号内消息 ID 已存在")
			}
			return result, err
		}
		return result, err
	}
	inserted, err := res.RowsAffected()
	if err != nil {
		return result, err
	}
	if inserted == 0 {
		result.Inserted = false
		result.DuplicateOf = input.MessageID
		result.Message, _, err = scanMessage(tx.QueryRowContext(ctx, messageSelect+" WHERE account_id=? AND chat_id=? AND message_id=?", input.AccountID, input.ChatID, input.MessageID))
		return result, err
	}
	result.Inserted = true
	if err := upsertChatProjection(ctx, tx, input, now); err != nil {
		return result, err
	}
	return result, nil
}

func sanitizeWriteError(err error) error {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	return errors.New("数据库拒绝写入")
}

func isUnique(err error) bool {
	var sqliteErr *sqlite.Error
	return errors.As(err, &sqliteErr) && (sqliteErr.Code() == 2067 || sqliteErr.Code() == 1555)
}

// duplicateIdentity 只按 message_id 归因重复：position 允许并列，
// 同 position 的不同消息各自入库，互不为重复。
func duplicateIdentity(ctx context.Context, tx *sql.Tx, input Message) (string, error) {
	var id string
	query := `SELECT message_id FROM messages WHERE account_id=? AND message_id=? AND chat_id<>?`
	if err := tx.QueryRowContext(ctx, query, input.AccountID, input.MessageID, input.ChatID).Scan(&id); err == nil {
		return id, nil
	} else if !errors.Is(err, sql.ErrNoRows) {
		return "", err
	}
	return input.MessageID, nil
}

func upsertChatProjection(ctx context.Context, tx *sql.Tx, row Message, now time.Time) error {
	// 最近活动时间保留原消息时间戳：历史/补收是补齐旧数据，不得把会话
	// 顶到列表最前；实时与发送以本地时间为准。
	active := row.CreatedAt
	switch row.Origin {
	case OriginHistory, OriginCatchup:
		if active.IsZero() {
			active = now
		}
	default:
		if active.IsZero() || now.After(active) {
			active = now
		}
	}
	stamp := active.UTC().Format(time.RFC3339Nano)
	unread := 0
	if !row.IsSelf && !row.Stale && row.Origin != OriginHistory && row.Origin != OriginCatchup {
		unread = 1
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO chats(account_id, chat_id, name, last_position, unread_count, active_at, created_at, updated_at)
VALUES(?,?, '', MAX(0,?),?,?,?,?)
ON CONFLICT(account_id, chat_id) DO UPDATE SET
last_position=MAX(chats.last_position, excluded.last_position),
unread_count=chats.unread_count+excluded.unread_count,
active_at=MAX(chats.active_at, excluded.active_at),
updated_at=excluded.updated_at`, row.AccountID, row.ChatID, row.Position, unread, stamp, stamp, stamp)
	return err
}

const messageSelect = `SELECT account_id, chat_id, message_id, sender_id, message_type, text_summary, COALESCE(content_json,''),
position, root_id, parent_id, thread_id, status, at_me, origin, stale, is_self, created_at, received_at, updated_at, COALESCE(media_json,'') FROM messages`

type scanner interface{ Scan(...any) error }

func scanMessage(sc scanner) (Message, bool, error) {
	var row Message
	var content, created, received, updated, media sql.NullString
	var atMe, stale, isSelf boolScanner
	err := sc.Scan(&row.AccountID, &row.ChatID, &row.MessageID, &row.SenderID, &row.MessageType, &row.TextSummary, &content,
		&row.Position, &row.RootID, &row.ParentID, &row.ThreadID, &row.Status, &atMe, &row.Origin, &stale, &isSelf, &created, &received, &updated, &media)
	if errors.Is(err, sql.ErrNoRows) {
		return Message{}, false, nil
	}
	if err != nil {
		return Message{}, false, err
	}
	row.ContentJSON, row.MediaJSON = content.String, media.String
	row.AtMe, row.Stale, row.IsSelf = atMe.value, stale.value, isSelf.value
	row.CreatedAt, _ = time.Parse(time.RFC3339Nano, created.String)
	row.ReceivedAt, _ = time.Parse(time.RFC3339Nano, received.String)
	row.UpdatedAt, _ = time.Parse(time.RFC3339Nano, updated.String)
	return row, true, nil
}

type boolScanner struct{ value bool }

func (b *boolScanner) Scan(src any) error {
	switch v := src.(type) {
	case int64:
		b.value = v != 0
	case bool:
		b.value = v
	default:
		return fmt.Errorf("无效布尔值")
	}
	return nil
}

func (s *SQLiteStore) Messages(ctx context.Context, accountID, chatID string, before, limit int64) ([]Message, error) {
	if accountID == "" || chatID == "" || before < 0 || limit <= 0 {
		return nil, errors.New("消息查询参数无效")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, ErrClosed
	}
	query := messageSelect + " WHERE account_id=? AND chat_id=?"
	args := []any{accountID, chatID}
	query += ` AND NOT EXISTS (
SELECT 1 FROM removed_messages r
WHERE r.account_id=messages.account_id AND r.chat_id=messages.chat_id AND r.message_id=messages.message_id)`
	if before > 0 {
		query += " AND position<?"
		args = append(args, before)
	}
	query += " ORDER BY position DESC, message_id DESC LIMIT ?"
	args = append(args, limit)
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("查询消息失败: %w", err)
	}
	defer rows.Close()
	result := make([]Message, 0)
	for rows.Next() {
		row, ok, err := scanMessage(rows)
		if err != nil {
			return nil, fmt.Errorf("读取消息失败: %w", err)
		}
		if ok {
			result = append(result, row)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("读取消息失败: %w", err)
	}
	for i, j := 0, len(result)-1; i < j; i, j = i+1, j-1 {
		result[i], result[j] = result[j], result[i]
	}
	return result, nil
}

func (s *SQLiteStore) GetMessage(ctx context.Context, accountID, chatID, messageID string) (Message, bool, error) {
	if accountID == "" || chatID == "" || messageID == "" {
		return Message{}, false, errors.New("消息查询参数无效")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return Message{}, false, ErrClosed
	}
	row, ok, err := scanMessage(s.db.QueryRowContext(ctx, messageSelect+` WHERE account_id=? AND chat_id=? AND message_id=?
AND NOT EXISTS (
SELECT 1 FROM removed_messages r
WHERE r.account_id=messages.account_id AND r.chat_id=messages.chat_id AND r.message_id=messages.message_id)`, accountID, chatID, messageID))
	if err != nil {
		return Message{}, false, fmt.Errorf("读取消息失败: %w", err)
	}
	return row, ok, nil
}

func (s *SQLiteStore) MaxPosition(ctx context.Context, accountID, chatID string) (int64, error) {
	if accountID == "" || chatID == "" {
		return 0, errors.New("会话参数无效")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return 0, ErrClosed
	}
	var position int64
	err := s.db.QueryRowContext(ctx, `SELECT COALESCE(MAX(position),0) FROM messages
WHERE account_id=? AND chat_id=? AND NOT EXISTS (
SELECT 1 FROM removed_messages r
WHERE r.account_id=messages.account_id AND r.chat_id=messages.chat_id AND r.message_id=messages.message_id)`, accountID, chatID).Scan(&position)
	if err != nil {
		return 0, fmt.Errorf("读取会话位置失败: %w", err)
	}
	return position, nil
}

func (s *SQLiteStore) RecentChats(ctx context.Context, accountID string, limit int) ([]Chat, error) {
	if accountID == "" || limit <= 0 {
		return nil, errors.New("会话查询参数无效")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, ErrClosed
	}
	rows, err := s.db.QueryContext(ctx, `SELECT account_id, chat_id, chat_type, name, last_position, unread_count, active_at FROM chats WHERE account_id=? ORDER BY active_at DESC, chat_id LIMIT ?`, accountID, limit)
	if err != nil {
		return nil, fmt.Errorf("查询会话失败: %w", err)
	}
	defer rows.Close()
	result := make([]Chat, 0)
	for rows.Next() {
		var chat Chat
		var active sql.NullString
		if err := rows.Scan(&chat.AccountID, &chat.ChatID, &chat.ChatType, &chat.Name, &chat.LastPosition, &chat.UnreadCount, &active); err != nil {
			return nil, fmt.Errorf("读取会话失败: %w", err)
		}
		if active.Valid {
			at, _ := time.Parse(time.RFC3339Nano, active.String)
			chat.ActiveAt = &at
		}
		result = append(result, chat)
	}
	return result, rows.Err()
}

func (s *SQLiteStore) UpsertChat(ctx context.Context, accountID, chatID, name string, chatType int) error {
	if accountID == "" || chatID == "" || len(name) > maxTextBytes {
		return errors.New("会话写入参数无效")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ErrClosed
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	_, err := s.db.ExecContext(ctx, `INSERT INTO chats(account_id,chat_id,chat_type,name,active_at,created_at,updated_at) VALUES(?,?,?,?,?,?,?)
ON CONFLICT(account_id,chat_id) DO UPDATE SET name=excluded.name, chat_type=excluded.chat_type, active_at=excluded.active_at, updated_at=excluded.updated_at`, accountID, chatID, chatType, name, now, now, now)
	if err != nil {
		return fmt.Errorf("写入会话失败: %w", err)
	}
	return nil
}

func (s *SQLiteStore) UpsertUser(ctx context.Context, user UserCache) error {
	if user.AccountID == "" || user.UserID == "" || len(user.DisplayName) > maxTextBytes || len(user.AvatarURL) > maxTextBytes {
		return errors.New("用户缓存参数无效")
	}
	if user.FetchedAt.IsZero() {
		user.FetchedAt = time.Now().UTC()
	}
	departments, err := json.Marshal(user.DepartmentIDs)
	if err != nil {
		return errors.New("用户部门编码失败")
	}
	var expires any
	if user.ExpiresAt != nil {
		expires = user.ExpiresAt.UTC().Format(time.RFC3339Nano)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ErrClosed
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO user_cache(account_id,user_id,display_name,avatar_key,avatar_url,user_type,department_ids_json,fetched_at,expires_at)
VALUES(?,?,?,?,?,?,?,?,?) ON CONFLICT(account_id,user_id) DO UPDATE SET display_name=excluded.display_name,
avatar_key=excluded.avatar_key, avatar_url=excluded.avatar_url, user_type=excluded.user_type,
department_ids_json=excluded.department_ids_json, fetched_at=excluded.fetched_at, expires_at=excluded.expires_at`,
		user.AccountID, user.UserID, user.DisplayName, user.AvatarKey, user.AvatarURL, user.UserType, string(departments), user.FetchedAt.UTC().Format(time.RFC3339Nano), expires)
	if err != nil {
		return fmt.Errorf("写入用户缓存失败: %w", err)
	}
	return nil
}

func (s *SQLiteStore) GetUser(ctx context.Context, accountID, userID string) (UserCache, bool, error) {
	if accountID == "" || userID == "" {
		return UserCache{}, false, errors.New("用户查询参数无效")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return UserCache{}, false, ErrClosed
	}
	var user UserCache
	var departments string
	var fetched string
	var expires sql.NullString
	err := s.db.QueryRowContext(ctx, `SELECT account_id,user_id,display_name,avatar_key,avatar_url,user_type,COALESCE(department_ids_json,'[]'),fetched_at,expires_at FROM user_cache WHERE account_id=? AND user_id=?`, accountID, userID).Scan(
		&user.AccountID, &user.UserID, &user.DisplayName, &user.AvatarKey, &user.AvatarURL, &user.UserType, &departments, &fetched, &expires)
	if errors.Is(err, sql.ErrNoRows) {
		return UserCache{}, false, nil
	}
	if err != nil {
		return UserCache{}, false, fmt.Errorf("读取用户缓存失败: %w", err)
	}
	if err := json.Unmarshal([]byte(departments), &user.DepartmentIDs); err != nil {
		return UserCache{}, false, errors.New("用户部门缓存格式无效")
	}
	user.FetchedAt, _ = time.Parse(time.RFC3339Nano, fetched)
	if expires.Valid {
		at, _ := time.Parse(time.RFC3339Nano, expires.String)
		user.ExpiresAt = &at
	}
	return user, true, nil
}

func (s *SQLiteStore) Cursor(ctx context.Context, accountID, chatID, kind string) (int64, error) {
	if err := validateCursor(accountID, chatID, kind, 0); err != nil {
		return 0, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return 0, ErrClosed
	}
	var position int64
	err := s.db.QueryRowContext(ctx, "SELECT position FROM cursors WHERE account_id=? AND chat_id=? AND kind=?", accountID, chatID, kind).Scan(&position)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return position, err
}

func (s *SQLiteStore) SetCursor(ctx context.Context, accountID, chatID, kind string, position int64) error {
	if err := validateCursor(accountID, chatID, kind, position); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ErrClosed
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO cursors(account_id,chat_id,kind,position,updated_at) VALUES(?,?,?,?,?)
ON CONFLICT(account_id,chat_id,kind) DO UPDATE SET position=excluded.position, updated_at=excluded.updated_at`, accountID, chatID, kind, position, time.Now().UTC().Format(time.RFC3339Nano))
	if err != nil {
		return fmt.Errorf("写入游标失败: %w", err)
	}
	return nil
}

// MarkChatRead 在一个事务里清零会话未读投影并推进已读游标（只前进）。
func (s *SQLiteStore) MarkChatRead(ctx context.Context, accountID, chatID string, position int64) error {
	if accountID == "" || chatID == "" || position < 0 {
		return errors.New("已读参数无效")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ErrClosed
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("开始已读写入失败: %w", err)
	}
	defer tx.Rollback()
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if _, err := tx.ExecContext(ctx, `UPDATE chats SET unread_count=0, updated_at=? WHERE account_id=? AND chat_id=?`, now, accountID, chatID); err != nil {
		return fmt.Errorf("清除会话未读失败: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO cursors(account_id,chat_id,kind,position,updated_at) VALUES(?,?,?,?,?)
ON CONFLICT(account_id,chat_id,kind) DO UPDATE SET position=MAX(position, excluded.position), updated_at=excluded.updated_at`, accountID, chatID, CursorRead, position, now); err != nil {
		return fmt.Errorf("写入已读游标失败: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("提交已读写入失败: %w", err)
	}
	return nil
}

func messageRemoved(ctx context.Context, tx *sql.Tx, accountID, chatID, messageID string) (bool, error) {
	var removed int
	err := tx.QueryRowContext(ctx, `SELECT 1 FROM removed_messages
WHERE account_id=? AND chat_id=? AND message_id=?`, accountID, chatID, messageID).Scan(&removed)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("读取消息 tombstone 失败: %w", err)
	}
	return true, nil
}

// RemoveMessages 在一个事务内写 tombstone 并物理删除原行。删除是当前账号
// 的本地语义，不修改消息 status，也不产生撤回占位。
func (s *SQLiteStore) RemoveMessages(ctx context.Context, accountID, chatID string, messageIDs []string) error {
	if accountID == "" || chatID == "" || len(messageIDs) == 0 {
		return errors.New("本地删除参数无效")
	}
	seen := make(map[string]struct{}, len(messageIDs))
	ids := make([]string, 0, len(messageIDs))
	for _, messageID := range messageIDs {
		messageID = strings.TrimSpace(messageID)
		if messageID == "" {
			return errors.New("本地删除消息 ID 不能为空")
		}
		if _, ok := seen[messageID]; ok {
			continue
		}
		seen[messageID] = struct{}{}
		ids = append(ids, messageID)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ErrClosed
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("开始本地删除失败: %w", err)
	}
	defer tx.Rollback()
	now := time.Now().UTC().Format(time.RFC3339Nano)
	for _, messageID := range ids {
		if _, err := tx.ExecContext(ctx, `INSERT INTO removed_messages(account_id,chat_id,message_id,removed_at)
VALUES(?,?,?,?) ON CONFLICT(account_id,chat_id,message_id) DO NOTHING`, accountID, chatID, messageID, now); err != nil {
			return fmt.Errorf("写入消息 tombstone 失败: %w", err)
		}
		var unread int
		err := tx.QueryRowContext(ctx, `SELECT CASE WHEN is_self=0 AND stale=0
AND origin NOT IN ('history','catchup')
AND position > COALESCE((SELECT position FROM cursors
WHERE account_id=messages.account_id AND chat_id=messages.chat_id AND kind='read'),0)
THEN 1 ELSE 0 END FROM messages
WHERE account_id=? AND chat_id=? AND message_id=?`, accountID, chatID, messageID).Scan(&unread)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("读取本地删除未读状态失败: %w", err)
		}
		if unread > 0 {
			if _, err := tx.ExecContext(ctx, `UPDATE chats SET unread_count=MAX(0,unread_count-1),updated_at=?
WHERE account_id=? AND chat_id=?`, now, accountID, chatID); err != nil {
				return fmt.Errorf("更新本地删除未读失败: %w", err)
			}
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM messages WHERE account_id=? AND chat_id=? AND message_id=?`, accountID, chatID, messageID); err != nil {
			return fmt.Errorf("删除本地消息失败: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("提交本地删除失败: %w", err)
	}
	return nil
}

// ListRemovedMessages 返回指定会话在当前账号下的 tombstone，供恢复层显式
// 校验；空切片表示已确认没有记录。
func (s *SQLiteStore) ListRemovedMessages(ctx context.Context, accountID, chatID string) ([]string, error) {
	if accountID == "" || chatID == "" {
		return nil, errors.New("本地删除查询参数无效")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, ErrClosed
	}
	rows, err := s.db.QueryContext(ctx, `SELECT message_id FROM removed_messages
WHERE account_id=? AND chat_id=? ORDER BY message_id`, accountID, chatID)
	if err != nil {
		return nil, fmt.Errorf("查询消息 tombstone 失败: %w", err)
	}
	defer rows.Close()
	ids := make([]string, 0)
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("读取消息 tombstone 失败: %w", err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("读取消息 tombstone 失败: %w", err)
	}
	return ids, nil
}

func (s *SQLiteStore) UpdateMessage(ctx context.Context, row Message) error {
	if err := validateMessage(row); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ErrClosed
	}
	res, err := s.db.ExecContext(ctx, `UPDATE messages SET sender_id=?, message_type=?, text_summary=?, content_json=?,
root_id=?, parent_id=?, thread_id=?, status=?, at_me=?, origin=?, stale=?, is_self=?, updated_at=?, media_json=?
WHERE account_id=? AND chat_id=? AND message_id=?`, row.SenderID, row.MessageType, row.TextSummary, nullableText(row.ContentJSON),
		row.RootID, row.ParentID, row.ThreadID, row.Status, boolInt(row.AtMe), row.Origin, boolInt(row.Stale), boolInt(row.IsSelf),
		time.Now().UTC().Format(time.RFC3339Nano), nullableText(row.MediaJSON), row.AccountID, row.ChatID, row.MessageID)
	if err != nil {
		return fmt.Errorf("更新消息失败: %w", err)
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

func validateMessage(row Message) error {
	if row.AccountID == "" || row.ChatID == "" || row.MessageID == "" || row.Position < 0 {
		return errors.New("消息标识或位置无效")
	}
	if len(row.TextSummary) > maxTextBytes || len(row.ContentJSON) > maxTextBytes || len(row.MediaJSON) > maxTextBytes {
		return errors.New("消息内容超过大小上限")
	}
	if row.ContentJSON != "" && !json.Valid([]byte(row.ContentJSON)) {
		return errors.New("消息内容 JSON 无效")
	}
	if row.MediaJSON != "" && !json.Valid([]byte(row.MediaJSON)) {
		return errors.New("媒体元数据 JSON 无效")
	}
	switch row.Origin {
	case OriginLive, OriginHistory, OriginCatchup, OriginSent:
		return nil
	default:
		return errors.New("消息来源无效")
	}
}

func validateCursor(accountID, chatID, kind string, position int64) error {
	if accountID == "" || chatID == "" || position < 0 {
		return errors.New("游标参数无效")
	}
	switch kind {
	case CursorRead, CursorCatchup, CursorActive, CursorPeerRead:
		return nil
	default:
		return errors.New("游标类型无效")
	}
}

func nullableText(value string) any {
	if value == "" {
		return nil
	}
	return value
}

func boolInt(value bool) int {
	if value {
		return 1
	}
	return 0
}

// 避免生产代码依赖 MyGo，同时便于测试替换目录创建。
var osMkdirAll = func(path string) error { return os.MkdirAll(path, 0700) }
