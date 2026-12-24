package feishumock

// 请求 journal：记录 Mock 收到的应用层通信摘要，供控制面查询与未匹配诊断。
// 只记录协议事实（主机/路径/命令/状态/字节数），禁止记录 cookie、ticket、
// token 或消息正文（测试规范 §9）。

import (
	"sync"
	"time"
)

// EntryKind 区分 HTTP 与 WebSocket 通道。
type EntryKind string

const (
	KindHTTP EntryKind = "http"
	KindWS   EntryKind = "ws"
)

// JournalEntry 是一条通信记录摘要。
type JournalEntry struct {
	Seq       int64     `json:"seq"`
	Time      time.Time `json:"time"`
	Kind      EntryKind `json:"kind"`
	Dir       string    `json:"dir"` // in | out
	Host      string    `json:"host"`
	Path      string    `json:"path"`
	Command   string    `json:"command,omitempty"`
	Status    int       `json:"status,omitempty"`
	Bytes     int       `json:"bytes,omitempty"`
	Unmatched string    `json:"unmatched,omitempty"`
}

type journal struct {
	mu      sync.Mutex
	seq     int64
	entries []JournalEntry
	limit   int
}

func newJournal(limit int) *journal {
	if limit <= 0 {
		limit = 2048
	}
	return &journal{limit: limit}
}

func (j *journal) add(e JournalEntry) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.seq++
	e.Seq = j.seq
	e.Time = time.Now()
	j.entries = append(j.entries, e)
	if len(j.entries) > j.limit {
		j.entries = j.entries[len(j.entries)-j.limit:]
	}
}

func (j *journal) snapshot() []JournalEntry {
	j.mu.Lock()
	defer j.mu.Unlock()
	out := make([]JournalEntry, len(j.entries))
	copy(out, j.entries)
	return out
}

func (j *journal) reset() {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.entries = nil
}
