package store

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
)

// iter-010：对端已读水位游标（cursors kind=peer_read）持久化能力。
// v2 迁移给 cursors 表加了 CHECK (kind IN ('read','catchup','active'))，
// "零 schema 改动复用 cursors 表新 kind"的设计前提不成立；本组测试钉住
// 追加迁移（v4，表结构按工程规则以新版本追加，不改已应用迁移）后的行为：
// peer_read 可写可读、既有游标行升级后原样保留、未知 kind 依旧拒绝。

// TestPeerReadCursorRoundTrip peer_read 游标写读往返与账号隔离。
func TestPeerReadCursorRoundTrip(t *testing.T) {
	s, _ := openTestStore(t)
	if err := s.SetCursor(context.Background(), "a", "c", CursorPeerRead, 5); err != nil {
		t.Fatalf("写入 peer_read 游标失败: %v", err)
	}
	if pos, err := s.Cursor(context.Background(), "a", "c", CursorPeerRead); err != nil || pos != 5 {
		t.Fatalf("读 peer_read 游标 = %d, %v, want 5", pos, err)
	}
	if pos, _ := s.Cursor(context.Background(), "b", "c", CursorPeerRead); pos != 0 {
		t.Fatal("peer_read 游标未按账号隔离")
	}
}

// TestMigrationPreservesCursorRowsAndEnablesPeerRead 既有 v3 库升级到当前
// 版本后：旧游标行必须原样保留，peer_read 变为可写。
func TestMigrationPreservesCursorRowsAndEnablesPeerRead(t *testing.T) {
	path := filepath.Join(t.TempDir(), "v3.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`CREATE TABLE schema_migrations(version INTEGER PRIMARY KEY, name TEXT NOT NULL, applied_at TEXT NOT NULL);
		INSERT INTO schema_migrations VALUES(1, 'baseline', '2026-01-01T00:00:00Z');
		INSERT INTO schema_migrations VALUES(2, '补收与已读游标', '2026-01-01T00:00:00Z');
		INSERT INTO schema_migrations VALUES(3, '解除 position 唯一约束', '2026-01-01T00:00:00Z');` +
		migrations[0].sql + ";" + migrations[1].sql + ";" + migrations[2].sql)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO cursors(account_id,chat_id,kind,position,updated_at)
		VALUES('a','c','read',7,'2026-01-01T00:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	s, err := OpenSQLite(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	if got := s.SchemaVersion(); got != schemaVersion {
		t.Fatalf("升级后版本 = %d, 期望 %d", got, schemaVersion)
	}
	// 旧 read 游标行必须在重建 cursors 表后原样保留。
	if pos, err := s.Cursor(context.Background(), "a", "c", CursorRead); err != nil || pos != 7 {
		t.Fatalf("升级后旧 read 游标 = %d, %v, want 7", pos, err)
	}
	// 升级后 peer_read 可写。
	if err := s.SetCursor(context.Background(), "a", "c", CursorPeerRead, 3); err != nil {
		t.Fatalf("升级后写 peer_read 游标失败: %v", err)
	}
	if pos, err := s.Cursor(context.Background(), "a", "c", CursorPeerRead); err != nil || pos != 3 {
		t.Fatalf("升级后读 peer_read 游标 = %d, %v, want 3", pos, err)
	}
}

// TestCursorRejectsUnknownKind 未知 kind 依旧拒绝（白名单只扩 peer_read）。
func TestCursorRejectsUnknownKind(t *testing.T) {
	s, _ := openTestStore(t)
	if err := s.SetCursor(context.Background(), "a", "c", "bogus", 1); err == nil {
		t.Fatal("未知游标类型不应写入成功")
	}
	if _, err := s.Cursor(context.Background(), "a", "c", "bogus"); err == nil {
		t.Fatal("未知游标类型不应读取成功")
	}
	// position 不得为负（既有约束保持）。
	if err := s.SetCursor(context.Background(), "a", "c", CursorPeerRead, -1); err == nil {
		t.Fatal("负 position 不应写入成功")
	}
}
