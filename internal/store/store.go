// Package store 提供独立于 UI 与协议层的本地持久化边界。
package store

import (
	"context"
	"errors"
	"time"
)

const (
	OriginLive    = "live"
	OriginHistory = "history"
	OriginCatchup = "catchup"
	OriginSent    = "sent"
)

const (
	CursorRead    = "read"
	CursorCatchup = "catchup"
	CursorActive  = "active"
	// CursorPeerRead 是对端已读水位游标（iter-010）：cmd 41 回执推进的
	// 每会话水位，复用 cursors 表（v4 迁移扩展 CHECK 白名单），只前进不回退。
	CursorPeerRead  = "peer_read"
	cursorSeparator = "\x00"
)

// ErrClosed 表示存储已关闭，调用方不得把它当作写入成功。
var ErrClosed = errors.New("消息存储已关闭")

// Message 是可持久化消息行；账号键必须由本地非秘密身份派生。
type Message struct {
	AccountID   string
	ChatID      string
	MessageID   string
	SenderID    string
	MessageType int
	TextSummary string
	ContentJSON string
	Position    int64
	RootID      string
	ParentID    string
	ThreadID    string
	Status      int
	AtMe        bool
	Origin      string
	Stale       bool
	IsSelf      bool
	CreatedAt   time.Time
	ReceivedAt  time.Time
	UpdatedAt   time.Time
	MediaJSON   string
}

// AppendResult 只在对应事务提交成功后有效；Error 非 nil 时不得发布事件。
type AppendResult struct {
	Message     Message
	Inserted    bool
	DuplicateOf string
	Error       error
}

type Chat struct {
	AccountID    string
	ChatID       string
	ChatType     int
	Name         string
	LastPosition int64
	UnreadCount  int
	ActiveAt     *time.Time
}

type UserCache struct {
	AccountID     string
	UserID        string
	DisplayName   string
	AvatarKey     string
	AvatarURL     string
	UserType      int
	DepartmentIDs []string
	FetchedAt     time.Time
	ExpiresAt     *time.Time
}

// MessageRemover 是可选的本地删除能力（iter-044 cmd 1200）。实现必须在
// 同一事务内写入 tombstone 并移除原消息，且后续 Append 不得让该消息复活。
// 独立成接口避免破坏仅实现旧 MessageStore 的测试替身。
type MessageRemover interface {
	RemoveMessages(ctx context.Context, accountID, chatID string, messageIDs []string) error
}

// MessageRemovalLister 是可选的 tombstone 枚举能力，用于账号恢复时显式校验
// 本地删除集；基础 MessageRemover 不强制实现。
type MessageRemovalLister interface {
	ListRemovedMessages(ctx context.Context, accountID, chatID string) ([]string, error)
}

// MessageStore 是控制器唯一可见的持久化接口；实现必须按账号隔离。
type MessageStore interface {
	Append(ctx context.Context, row Message) (AppendResult, error)
	AppendBatch(ctx context.Context, rows []Message) ([]AppendResult, error)
	Messages(ctx context.Context, accountID, chatID string, before, limit int64) ([]Message, error)
	GetMessage(ctx context.Context, accountID, chatID, messageID string) (Message, bool, error)
	MaxPosition(ctx context.Context, accountID, chatID string) (int64, error)
	RecentChats(ctx context.Context, accountID string, limit int) ([]Chat, error)
	UpsertChat(ctx context.Context, accountID, chatID, name string, chatType int) error
	UpsertUser(ctx context.Context, user UserCache) error
	GetUser(ctx context.Context, accountID, userID string) (UserCache, bool, error)
	Cursor(ctx context.Context, accountID, chatID, kind string) (int64, error)
	SetCursor(ctx context.Context, accountID, chatID, kind string, position int64) error
	// MarkChatRead 清零会话未读投影并把已读游标推进到 position（只前进）；
	// 已读状态必须持久化，重启后不得回弹。
	MarkChatRead(ctx context.Context, accountID, chatID string, position int64) error
	UpdateMessage(ctx context.Context, row Message) error
	Migrate(ctx context.Context) error
	SchemaVersion() int
	Close() error
}
