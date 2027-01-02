package feishumock

// 会话/消息/资料状态（M3b）：一份跨接口共享的状态——发送后历史/补收可见、
// 已读/回应/免打扰写入后查询可见。ID 采用确定性计数器，避免测试依赖随机。

import (
	"fmt"
	"sort"
	"sync"
)

const (
	selfUserID = "ou_self"
	peerUserID = "ou_mock_peer"
	botUserID  = "ou_mock_bot"
)

const (
	p2pChatID   = "750000000000000001"
	groupChatID = "750000000000000002"
)

type chat struct {
	ID           string
	Type         int32 // entities.Chat：1 P2P 2 GROUP 3 TOPIC_GROUP
	Name         string
	PeerID       string
	OwnerID      string
	MemberIDs    []string
	MemberCount  int32
	LastPosition int32
	ReadPosition int32 // 我方 chat.read_position
	IsRemind     bool  // true=提醒开启（非免打扰）
	MuteAtAll    bool
	ChatMode     int32 // 1 DEFAULT 2 THREAD 3 THREAD_V2
	LastActiveMs int64
}

type message struct {
	ID           string
	ChatID       string
	SenderID     string
	Type         int32 // entities.Message_TEXT=4
	Text         string
	Position     int32
	CreateTimeMs int64
	RootID       string
	ParentID     string
	ThreadID     string
	Deleted      bool
	AtUserIDs    []int64
	// reactions: 类型 → {userID: 更新时间ns}
	Reactions map[string]map[string]int64
}

type chatter struct {
	ID        string
	NumericID int64
	Name      string
	AvatarURL string
	IsBot     bool
	External  bool
	Resigned  bool
}

type chatApplication struct {
	ID         int64
	UserID     string
	UserName   string
	AvatarKey  string
	TenantName string
	Message    string
	ApplyTime  int64
	Status     int32
	IsRead     bool
}

func (c *chat) clone() chat { return *c }

func (m *message) clone() message { c := *m; return c }

// imState 持有 IM 场景状态。
type imState struct {
	mu sync.Mutex

	chats           map[string]*chat
	messages        map[string]*message
	chatters        map[string]*chatter
	applications    map[int64]*chatApplication
	focusChatterIDs []int64

	msgSeq  int64
	sidSeq  int64
	chatSeq int64
	// pendingSids: sid → Packet payload（cmd 12001 补拉来源）。
	pendingSids map[string][]byte
}

func newIMState() *imState {
	s := &imState{
		chats:        map[string]*chat{},
		messages:     map[string]*message{},
		chatters:     map[string]*chatter{},
		applications: map[int64]*chatApplication{},
		pendingSids:  map[string][]byte{},
	}
	s.seed()
	return s
}

// seed 内置默认场景：自身 + 同事 P2P + 项目群，若干文本消息。
func (s *imState) seed() {
	now := int64(1766500000000) // 固定基准毫秒，保证默认场景确定性
	s.chatters[selfUserID] = &chatter{ID: selfUserID, NumericID: 1000, Name: "Mock 用户"}
	s.chatters[peerUserID] = &chatter{ID: peerUserID, NumericID: 1001, Name: "Mock 同事"}
	s.chatters[botUserID] = &chatter{ID: botUserID, NumericID: 1002, Name: "Mock 机器人", IsBot: true}
	s.chatters["ou_mock_external"] = &chatter{ID: "ou_mock_external", NumericID: 1003, Name: "Mock 外部联系人", External: true}
	s.focusChatterIDs = []int64{1001}
	s.applications[1] = &chatApplication{ID: 1, UserID: "ou_mock_external", UserName: "Mock 外部联系人", AvatarKey: "mock_external_avatar", TenantName: "Mock 外部租户", Message: "你好，请通过申请", ApplyTime: now, Status: 1}

	s.chats[p2pChatID] = &chat{
		ID: p2pChatID, Type: 1, Name: "Mock 同事", PeerID: peerUserID,
		MemberIDs: []string{selfUserID, peerUserID}, MemberCount: 2,
		LastPosition: 2, ReadPosition: 2, IsRemind: true,
		LastActiveMs: now + 2000,
	}
	s.chats[groupChatID] = &chat{
		ID: groupChatID, Type: 2, Name: "Mock 项目群", OwnerID: selfUserID,
		MemberIDs: []string{selfUserID, peerUserID, botUserID}, MemberCount: 3,
		LastPosition: 2, ReadPosition: 1, IsRemind: true,
		LastActiveMs: now + 1000,
	}
	s.putMessage(message{ID: "740000000000000101", ChatID: p2pChatID, SenderID: peerUserID, Text: "同事：上午的评审文档我发你了", Position: 1, CreateTimeMs: now})
	s.putMessage(message{ID: "740000000000000114", ChatID: p2pChatID, SenderID: selfUserID, Text: "收到，下午给你反馈", Position: 2, CreateTimeMs: now + 2000})
	s.putMessage(message{ID: "740000000000000127", ChatID: groupChatID, SenderID: peerUserID, Text: "项目群：本周四发布", Position: 1, CreateTimeMs: now + 500})
	s.putMessage(message{ID: "740000000000000140", ChatID: groupChatID, SenderID: botUserID, Text: "机器人：构建已完成", Position: 2, CreateTimeMs: now + 1000})
}

// putMessage 直接写入（seed 与命令路径共用）。
func (s *imState) putMessage(m message) {
	stored := m.clone()
	stored.Reactions = map[string]map[string]int64{}
	for t, users := range m.Reactions {
		stored.Reactions[t] = map[string]int64{}
		for u, ts := range users {
			stored.Reactions[t][u] = ts
		}
	}
	s.messages[stored.ID] = &stored
}

func (s *imState) reset() {
	s.chats = map[string]*chat{}
	s.messages = map[string]*message{}
	s.chatters = map[string]*chatter{}
	s.applications = map[int64]*chatApplication{}
	s.focusChatterIDs = nil
	s.pendingSids = map[string][]byte{}
	s.msgSeq, s.sidSeq, s.chatSeq = 0, 0, 0
	s.seed()
}

// nextMessageID 返回官方形态的数字串消息 ID（cmd 134 等推送按 int64 携带）。
func (s *imState) nextMessageID() string {
	s.msgSeq++
	return fmt.Sprint(740000000000000000 + s.msgSeq*13)
}

func (s *imState) nextChatID() string {
	s.chatSeq++
	return fmt.Sprint(750000000000000100 + s.chatSeq)
}

// chatOrdered 返回按最近活跃时间降序的会话快照（feed 顺序）。
func (s *imState) chatOrdered() []*chat {
	out := make([]*chat, 0, len(s.chats))
	for _, c := range s.chats {
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].LastActiveMs != out[j].LastActiveMs {
			return out[i].LastActiveMs > out[j].LastActiveMs
		}
		return out[i].ID < out[j].ID
	})
	return out
}
