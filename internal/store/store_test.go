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
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

var fixedTime = time.Date(2026, 12, 18, 2, 0, 0, 0, time.UTC)

func testMessage(account, chat, id string, position int64) Message {
	return Message{
		AccountID: account, ChatID: chat, MessageID: id, SenderID: "sender-1",
		MessageType: 1, TextSummary: "合成消息 " + id, Position: position,
		Origin: OriginLive, CreatedAt: fixedTime.Add(time.Duration(position) * time.Second), ReceivedAt: fixedTime,
	}
}

func openTestStore(t *testing.T) (*SQLiteStore, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "nested", "messages.db")
	s, err := OpenSQLite(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Error(err)
		}
	})
	return s, path
}

func mustAppend(t *testing.T, s MessageStore, rows ...Message) []AppendResult {
	t.Helper()
	results, err := s.AppendBatch(context.Background(), rows)
	if err != nil {
		t.Fatal(err)
	}
	return results
}

func TestMessageBooleanFlagsRoundTrip(t *testing.T) {
	s, _ := openTestStore(t)
	row := testMessage("ou_self", "oc_a", "om_sent", 1)
	row.SenderID = "ou_self"
	row.Origin = OriginSent
	row.IsSelf = true
	row.AtMe = true
	row.Stale = true
	result, err := s.Append(context.Background(), row)
	if err != nil || result.Error != nil || !result.Inserted {
		t.Fatalf("追加 = %+v, %v", result, err)
	}
	got, ok, err := s.GetMessage(context.Background(), row.AccountID, row.ChatID, row.MessageID)
	if err != nil || !ok {
		t.Fatalf("读取存在性 = %v, %v", ok, err)
	}
	if !got.IsSelf || !got.AtMe || !got.Stale {
		t.Fatalf("布尔标记往返丢失: IsSelf=%v AtMe=%v Stale=%v", got.IsSelf, got.AtMe, got.Stale)
	}
}

func TestMigrationsWALAndReopen(t *testing.T) {
	s, path := openTestStore(t)
	if got := s.SchemaVersion(); got != schemaVersion {
		t.Fatalf("版本 = %d, 期望 %d", got, schemaVersion)
	}
	var mode string
	if err := s.db.QueryRowContext(context.Background(), "PRAGMA journal_mode").Scan(&mode); err != nil {
		t.Fatal(err)
	}
	if mode != "wal" {
		t.Fatalf("journal_mode = %q", mode)
	}
	var timeout int
	if err := s.db.QueryRowContext(context.Background(), "PRAGMA busy_timeout").Scan(&timeout); err != nil || timeout != busyTimeoutMS {
		t.Fatalf("busy_timeout = %d, err = %v", timeout, err)
	}
	row := testMessage("acc", "chat", "m1", 1)
	if got := mustAppend(t, s, row)[0]; !got.Inserted {
		t.Fatal("首次写入未新增")
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := OpenSQLite(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	got, ok, err := reopened.GetMessage(context.Background(), "acc", "chat", "m1")
	if err != nil || !ok || got.TextSummary != row.TextSummary {
		t.Fatalf("重启恢复 = %+v, %v, %v", got, ok, err)
	}
	if err := reopened.Migrate(context.Background()); err != nil {
		t.Fatalf("重复迁移: %v", err)
	}
}

func TestMigrationUpgradeAndDowngradeRefusal(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`CREATE TABLE schema_migrations(version INTEGER PRIMARY KEY, name TEXT NOT NULL, applied_at TEXT NOT NULL);
		INSERT INTO schema_migrations VALUES(1, 'baseline', '2026-01-01T00:00:00Z');
		` + migrations[0].sql)
	db.Close()
	if err != nil {
		t.Fatal(err)
	}
	s, err := OpenSQLite(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := s.RecentChats(context.Background(), "acc", 10); err != nil {
		t.Fatal(err)
	}
	if _, err := dbExec(path, `INSERT INTO schema_migrations VALUES(999, 'future', '2026-01-01T00:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	if newer, err := OpenSQLite(path); err == nil {
		newer.Close()
		t.Fatal("应拒绝未来版本数据库")
	}
}

func TestMigrationFailureRollsBack(t *testing.T) {
	path := filepath.Join(t.TempDir(), "bad.db")
	db, _ := sql.Open("sqlite", path)
	_, err := db.Exec(`CREATE TABLE schema_migrations(version INTEGER PRIMARY KEY, name TEXT NOT NULL, applied_at TEXT NOT NULL);
		CREATE TABLE chats(account_id TEXT NOT NULL);`)
	db.Close()
	if err != nil {
		t.Fatal(err)
	}
	if s, err := OpenSQLite(path); err == nil {
		s.Close()
		t.Fatal("损坏/不兼容 schema 应拒绝打开")
	}
	var version int
	_ = sqliteQueryOne(path, &version, "SELECT COUNT(*) FROM schema_migrations")
	if version != 0 {
		t.Fatalf("失败迁移留下 %d 条版本记录", version)
	}
}

func TestDedupAndAccountIsolation(t *testing.T) {
	s, _ := openTestStore(t)
	row := testMessage("a", "chat", "same", 7)
	first := mustAppend(t, s, row)[0]
	second := mustAppend(t, s, row)[0]
	if !first.Inserted || second.Inserted {
		t.Fatalf("去重结果 = %v / %v", first.Inserted, second.Inserted)
	}
	if second.DuplicateOf != row.MessageID {
		t.Fatalf("DuplicateOf = %q", second.DuplicateOf)
	}
	rows, err := s.Messages(context.Background(), "a", "chat", 0, 10)
	if err != nil || len(rows) != 1 {
		t.Fatalf("消息数 = %d, err = %v", len(rows), err)
	}
	other := row
	other.AccountID = "b"
	if !mustAppend(t, s, other)[0].Inserted {
		t.Fatal("不同账号同 ID 应独立新增")
	}
	if rows, _ = s.Messages(context.Background(), "b", "chat", 0, 10); len(rows) != 1 {
		t.Fatalf("账号 b 消息数 = %d", len(rows))
	}
	if _, ok, _ := s.GetMessage(context.Background(), "c", "chat", "same"); ok {
		t.Fatal("跨账号读取泄露")
	}
	conflict := row
	conflict.ChatID = "other"
	if _, err := s.Append(context.Background(), conflict); err == nil || !strings.Contains(err.Error(), "写入消息失败") {
		t.Fatalf("账号内 message_id 冲突应拒绝: %v", err)
	}
}

// 位置冲突不得丢弃不同 message_id 的消息（存储规范 3.3：position 唯一约束
// 不得替代 message_id 去重）。发送合成 position 与对端消息碰撞时两条都必须入库。
func TestPositionCollisionKeepsDistinctMessagesAndZeroPositionFallback(t *testing.T) {
	s, _ := openTestStore(t)
	a := testMessage("a", "c", "a", 10)
	b := testMessage("a", "c", "b", 10)
	results := mustAppend(t, s, a, b)
	if !results[0].Inserted || !results[1].Inserted || results[1].Error != nil {
		t.Fatalf("同 position 不同 message_id 必须都入库: %+v", results)
	}
	z1 := testMessage("a", "c", "z1", 0)
	z2 := testMessage("a", "c", "z2", 0)
	mustAppend(t, s, z1, z2)
	rows, err := s.Messages(context.Background(), "a", "c", 0, 10)
	if err != nil || len(rows) != 4 {
		t.Fatalf("position=0 回退行数 = %d, %v", len(rows), err)
	}
	if rows[0].MessageID != "z1" || rows[1].MessageID != "z2" || rows[2].MessageID != "a" || rows[3].MessageID != "b" {
		t.Fatalf("稳定排序 = %+v", rows)
	}
}

// 旧版本数据库（v2，带 position 唯一索引）升级后必须解除 position 唯一约束，
// 使发送合成位置与对端消息碰撞时两条消息都能入库。
func TestMigrationRemovesPositionUniqueIndex(t *testing.T) {
	path := filepath.Join(t.TempDir(), "v2.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`CREATE TABLE schema_migrations(version INTEGER PRIMARY KEY, name TEXT NOT NULL, applied_at TEXT NOT NULL);
		INSERT INTO schema_migrations VALUES(1, 'baseline', '2026-01-01T00:00:00Z');` + migrations[0].sql)
	if err != nil {
		t.Fatal(err)
	}
	db.Close()
	s, err := OpenSQLite(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if got := s.SchemaVersion(); got != schemaVersion {
		t.Fatalf("升级后版本 = %d, 期望 %d", got, schemaVersion)
	}
	results := mustAppend(t, s, testMessage("a", "c", "a", 10), testMessage("a", "c", "b", 10))
	if !results[0].Inserted || !results[1].Inserted {
		t.Fatalf("升级后 position 冲突仍丢消息: %+v", results)
	}
}

func TestPaginationRetainsMoreThanWindow(t *testing.T) {
	s, _ := openTestStore(t)
	rows := make([]Message, 260)
	for i := range rows {
		rows[i] = testMessage("a", "c", fmt.Sprintf("m%03d", i), int64(i+1))
	}
	mustAppend(t, s, rows...)
	latest, err := s.Messages(context.Background(), "a", "c", 0, 200)
	if err != nil || len(latest) != 200 || latest[0].Position != 61 {
		t.Fatalf("最新窗口 = %d, err = %v", len(latest), err)
	}
	earlier, err := s.Messages(context.Background(), "a", "c", latest[0].Position, 50)
	if err != nil || len(earlier) != 50 || earlier[49].Position != 60 {
		t.Fatalf("更早分页 = %d, err = %v", len(earlier), err)
	}
	all, err := s.Messages(context.Background(), "a", "c", 0, 1000)
	if err != nil || len(all) != 260 {
		t.Fatalf("数据库被窗口裁剪: %d, %v", len(all), err)
	}
}

func TestRecentChatsUsersCursorsAndClose(t *testing.T) {
	s, _ := openTestStore(t)
	old := testMessage("a", "old", "m1", 1)
	newest := testMessage("a", "new", "m2", 2)
	other := testMessage("b", "other", "m3", 3)
	mustAppend(t, s, old, newest, other)
	chats, err := s.RecentChats(context.Background(), "a", 1)
	if err != nil || len(chats) != 1 || chats[0].ChatID != "new" || chats[0].LastPosition != 2 {
		t.Fatalf("最近会话 = %+v, %v", chats, err)
	}
	if err := s.UpsertChat(context.Background(), "a", "named", "合成会话", 2); err != nil {
		t.Fatal(err)
	}
	chats, _ = s.RecentChats(context.Background(), "a", 10)
	foundNamed := false
	for _, chat := range chats {
		if chat.ChatID == "named" {
			foundNamed = chat.Name == "合成会话"
		}
	}
	if !foundNamed {
		t.Fatalf("会话 upsert = %+v", chats)
	}
	user := UserCache{AccountID: "a", UserID: "u1", DisplayName: "合成用户", AvatarKey: "avatar", DepartmentIDs: []string{"d1"}, FetchedAt: fixedTime}
	if err := s.UpsertUser(context.Background(), user); err != nil {
		t.Fatal(err)
	}
	user.DisplayName = "更新后的合成用户"
	if err := s.UpsertUser(context.Background(), user); err != nil {
		t.Fatal(err)
	}
	got, ok, err := s.GetUser(context.Background(), "a", "u1")
	if err != nil || !ok || got.DisplayName != user.DisplayName || len(got.DepartmentIDs) != 1 {
		t.Fatalf("用户缓存 = %+v, %v, %v", got, ok, err)
	}
	if _, ok, _ := s.GetUser(context.Background(), "b", "u1"); ok {
		t.Fatal("用户缓存未隔离")
	}
	if err := s.SetCursor(context.Background(), "a", "new", CursorRead, 2); err != nil {
		t.Fatal(err)
	}
	if err := s.SetCursor(context.Background(), "a", "new", CursorCatchup, 1); err != nil {
		t.Fatal(err)
	}
	if pos, err := s.Cursor(context.Background(), "a", "new", CursorRead); err != nil || pos != 2 {
		t.Fatalf("读游标 = %d, %v", pos, err)
	}
	if pos, _ := s.Cursor(context.Background(), "b", "new", CursorRead); pos != 0 {
		t.Fatal("游标未隔离")
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Append(context.Background(), old); !errors.Is(err, ErrClosed) {
		t.Fatalf("关闭后写入 = %v", err)
	}
}

// MarkChatRead 必须清零会话未读投影并记录已读游标；已读游标只前进不回退。
func TestMarkChatReadClearsUnreadAndPersistsCursor(t *testing.T) {
	s, _ := openTestStore(t)
	mustAppend(t, s, testMessage("a", "c", "m1", 1), testMessage("a", "c", "m2", 2))
	chats, err := s.RecentChats(context.Background(), "a", 10)
	if err != nil || len(chats) != 1 || chats[0].UnreadCount != 2 {
		t.Fatalf("未读投影应累计为 2: %+v, %v", chats, err)
	}
	if err := s.MarkChatRead(context.Background(), "a", "c", 2); err != nil {
		t.Fatal(err)
	}
	chats, err = s.RecentChats(context.Background(), "a", 10)
	if err != nil || len(chats) != 1 || chats[0].UnreadCount != 0 {
		t.Fatalf("已读后未读投影应清零: %+v, %v", chats, err)
	}
	if pos, err := s.Cursor(context.Background(), "a", "c", CursorRead); err != nil || pos != 2 {
		t.Fatalf("已读游标 = %d, %v", pos, err)
	}
	// 新消息再次累计未读；已读游标回退写入不生效（只前进），未读再次清零。
	mustAppend(t, s, testMessage("a", "c", "m3", 3))
	chats, _ = s.RecentChats(context.Background(), "a", 10)
	if len(chats) != 1 || chats[0].UnreadCount != 1 {
		t.Fatalf("新消息未读投影应累计: %+v", chats)
	}
	if err := s.MarkChatRead(context.Background(), "a", "c", 1); err != nil {
		t.Fatal(err)
	}
	if pos, _ := s.Cursor(context.Background(), "a", "c", CursorRead); pos != 2 {
		t.Fatalf("已读游标不得回退: %d", pos)
	}
	chats, _ = s.RecentChats(context.Background(), "a", 10)
	if len(chats) != 1 || chats[0].UnreadCount != 0 {
		t.Fatalf("再次已读后未读投影应清零: %+v", chats)
	}
}

// 历史/补收消息入库不得把会话 active_at 拉到入库时刻：最近活动排序必须
// 保留原消息时间戳，否则补收一个久远的会话会把它顶到列表最前。
func TestHistoryAndCatchupKeepMessageTimeOrdering(t *testing.T) {
	s, _ := openTestStore(t)
	history := testMessage("a", "old_history", "h1", 1)
	history.Origin = OriginHistory
	catchup := testMessage("a", "old_catchup", "c1", 2)
	catchup.Origin = OriginCatchup
	catchup.CreatedAt = fixedTime.Add(2 * time.Second)
	live := testMessage("a", "live_chat", "l1", 1)
	mustAppend(t, s, history, catchup, live)

	start := time.Now().UTC().Add(-time.Minute)
	chats, err := s.RecentChats(context.Background(), "a", 10)
	if err != nil || len(chats) != 3 {
		t.Fatalf("会话列表 = %+v, %v", chats, err)
	}
	activeAt := map[string]*time.Time{}
	for _, chat := range chats {
		activeAt[chat.ChatID] = chat.ActiveAt
	}
	if got := activeAt["old_history"]; got == nil || !got.Equal(fixedTime.Add(time.Second)) {
		t.Fatalf("历史消息应保留原时间戳: %v", got)
	}
	if got := activeAt["old_catchup"]; got == nil || !got.Equal(fixedTime.Add(2*time.Second)) {
		t.Fatalf("补收消息应保留原时间戳: %v", got)
	}
	if got := activeAt["live_chat"]; got == nil || got.Before(start) {
		t.Fatalf("实时消息应以入库时刻为活动时间: %v", got)
	}
	// 排序按消息时间：实时会话最新，补收次之，历史最早。
	if chats[0].ChatID != "live_chat" || chats[1].ChatID != "old_catchup" || chats[2].ChatID != "old_history" {
		t.Fatalf("最近活动排序错误: %+v", chats)
	}
}

func TestBatchPartialFailureAndAtomicChatProjection(t *testing.T) {
	s, _ := openTestStore(t)
	ctx := context.Background()
	if _, err := s.db.ExecContext(ctx, `CREATE TRIGGER reject_bad BEFORE INSERT ON messages WHEN NEW.message_id = 'bad' BEGIN SELECT RAISE(ABORT, 'injected failure'); END;`); err != nil {
		t.Fatal(err)
	}
	results, err := s.AppendBatch(ctx, []Message{testMessage("a", "c", "good", 1), testMessage("a", "c", "bad", 2)})
	if err != nil {
		t.Fatal(err)
	}
	if !results[0].Inserted || results[1].Error == nil || !strings.Contains(results[1].Error.Error(), "写入消息失败") || strings.Contains(results[1].Error.Error(), "injected") {
		t.Fatalf("部分失败结果 = %+v", results)
	}
	rows, _ := s.Messages(ctx, "a", "c", 0, 10)
	if len(rows) != 1 {
		t.Fatalf("失败条目副作用 = %d", len(rows))
	}
	chats, _ := s.RecentChats(ctx, "a", 10)
	if len(chats) != 1 || chats[0].LastPosition != 1 || chats[0].UnreadCount != 1 {
		t.Fatalf("会话投影 = %+v", chats)
	}
	if _, err := s.Append(ctx, testMessage("a", "c", "bad", 3)); err == nil {
		t.Fatal("单条写入失败应返回错误")
	}
}

func TestProjectionFailureRollsBackMessageAndDuplicateUnread(t *testing.T) {
	s, _ := openTestStore(t)
	ctx := context.Background()
	row := testMessage("a", "c", "m1", 1)
	mustAppend(t, s, row)
	mustAppend(t, s, row)
	chats, _ := s.RecentChats(ctx, "a", 10)
	if len(chats) != 1 || chats[0].UnreadCount != 1 {
		t.Fatalf("重复消息增加未读: %+v", chats)
	}
	if _, err := s.db.ExecContext(ctx, `CREATE TRIGGER reject_projection BEFORE UPDATE ON chats BEGIN SELECT RAISE(ABORT, 'secret projection failure'); END;`); err != nil {
		t.Fatal(err)
	}
	result, err := s.Append(ctx, testMessage("a", "c", "m2", 2))
	if err == nil || result.Error == nil || result.Inserted || strings.Contains(result.Error.Error(), "secret") {
		t.Fatalf("投影失败结果 = %+v, %v", result, err)
	}
	rows, _ := s.Messages(ctx, "a", "c", 0, 10)
	if len(rows) != 1 {
		t.Fatalf("投影失败未回滚消息: %d", len(rows))
	}
}

func TestUpdateMessageAndValidation(t *testing.T) {
	s, _ := openTestStore(t)
	ctx := context.Background()
	row := testMessage("a", "c", "m1", 1)
	mustAppend(t, s, row)
	row.Status = 1
	row.TextSummary = "已撤回"
	row.ContentJSON = `{"text":"已撤回"}`
	if err := s.UpdateMessage(ctx, row); err != nil {
		t.Fatal(err)
	}
	got, ok, err := s.GetMessage(ctx, "a", "c", "m1")
	if err != nil || !ok || got.Status != 1 || got.ContentJSON != row.ContentJSON {
		t.Fatalf("更新消息 = %+v, %v", got, err)
	}
	bad := row
	bad.ContentJSON = "不是 JSON"
	if _, err := s.Append(ctx, bad); err == nil {
		t.Fatal("无效 JSON 应拒绝")
	}
	bad = row
	bad.Origin = "unknown"
	if _, err := s.Append(ctx, bad); err == nil {
		t.Fatal("未知来源应拒绝")
	}
	if err := s.SetCursor(ctx, "a", "c", "unknown", 1); err == nil {
		t.Fatal("未知游标应拒绝")
	}
}

func TestConcurrentDuplicateAndCancellation(t *testing.T) {
	s, _ := openTestStore(t)
	const writers = 8
	var wg sync.WaitGroup
	start := make(chan struct{})
	inserted := make(chan bool, writers)
	for i := 0; i < writers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			result, err := s.Append(context.Background(), testMessage("a", "c", "same", 1))
			if err != nil {
				t.Errorf("并发写入: %v", err)
				return
			}
			inserted <- result.Inserted
		}()
	}
	close(start)
	wg.Wait()
	close(inserted)
	count := 0
	for value := range inserted {
		if value {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("并发新增次数 = %d", count)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := s.Append(ctx, testMessage("a", "c", "canceled", 2)); !errors.Is(err, context.Canceled) {
		t.Fatalf("取消错误 = %v", err)
	}
}

func TestInvalidInputAndCorruptionPreserved(t *testing.T) {
	s, path := openTestStore(t)
	if _, err := s.Append(context.Background(), Message{AccountID: "a", ChatID: "c"}); err == nil {
		t.Fatal("空消息 ID 应拒绝")
	}
	if _, err := s.Messages(context.Background(), "", "c", 0, 10); err == nil {
		t.Fatal("空账号应拒绝")
	}
	s.Close()
	if err := os.WriteFile(path, []byte("不是 SQLite 数据库"), 0600); err != nil {
		t.Fatal(err)
	}
	if corrupted, err := OpenSQLite(path); err == nil {
		corrupted.Close()
		t.Fatal("损坏数据库应拒绝打开")
	}
	data, _ := os.ReadFile(path)
	if string(data) != "不是 SQLite 数据库" {
		t.Fatal("损坏数据库被覆盖")
	}
}

func TestDefaultDatabasePath(t *testing.T) {
	got := DefaultDatabasePath("base")
	if filepath.ToSlash(got) != filepath.ToSlash(filepath.Join("base", "feicraft", "messages.db")) {
		t.Fatalf("默认路径 = %q", got)
	}
	data, err := json.Marshal(got)
	if err != nil || !json.Valid(data) {
		t.Fatal("默认路径不可序列化")
	}
}

func dbExec(path, query string) (sql.Result, error) {
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	return db.Exec(query)
}

func sqliteQueryOne(path string, dest any, query string) error {
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return err
	}
	defer db.Close()
	return db.QueryRow(query).Scan(dest)
}
