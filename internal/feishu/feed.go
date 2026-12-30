package feishu

import (
	"context"
	"errors"
	"sort"

	pbentities "github.com/billgone/feicraft/internal/pb/entities/entities"
	pbfeed "github.com/billgone/feicraft/internal/pb/feed"
	goproto "google.golang.org/protobuf/proto"
)

const (
	gatewayPullFeedCards int32 = 1000
	maxFeedCount               = 200
)

// FeedCard 是收件箱卡片的协议无关展示数据。
type FeedCard struct {
	ID           string
	Type         pbentities.FeedCard_Type
	UpdateTime   int64
	UpdateTimeMs int64
	ParentCardID int64
	// RankTime 是服务端 feed 排序键（rank_time=6）：官方会话列表默认按
	// rankTime 降序排序（另有 onTopRankTime 置顶优先级，本拉取接口无该字段）。
	RankTime int64
}

// FeedChat 是补收流程需要的会话摘要。
type FeedChat struct {
	ID                  string
	Name                string
	Type                pbentities.Chat_Type
	AvatarKey           string
	LastMessagePosition int32
	ReadPosition        int32
	// RankTime 来自同页/同卡片 FeedCard.RankTime（卡片携带、Chat 实体不携带）。
	RankTime int64
}

// FeedMessage 保留消息元数据与原始 content，便于复用媒体解码器。
type FeedMessage struct {
	ID         string
	ChatID     string
	Type       pbentities.Message_Type
	FromID     string
	CreateTime int64
	Position   int32
	RootID     string
	ParentID   string
	ThreadID   string
	CID        string
	Content    []byte
}

// FeedPage 将会话与消息 map 按 ID 稳定映射为本包 DTO，卡片保持服务端次序。
type FeedPage struct {
	Cards      []FeedCard
	Chats      []FeedChat
	Messages   []FeedMessage
	NextCursor int64
}

// PullFeedCards 拉取一页收件箱卡片；cursor 为零表示刷新，非零表示加载更多。
func (c *Client) PullFeedCards(ctx context.Context, cursor int64, count int) (*FeedPage, error) {
	if ctx == nil {
		return nil, errors.New("feishu: nil context")
	}
	if cursor < 0 || count <= 0 || count > maxFeedCount {
		return nil, errors.New("feed cursor must be non-negative and count must be between 1 and 200")
	}
	pullType := pbfeed.PullType_REFRESH
	if cursor != 0 {
		pullType = pbfeed.PullType_LOAD_MORE
	}
	response, err := c.gatewayProto(ctx, gatewayPullFeedCards, &pbfeed.PullFeedCardsRequest{
		Type: pbentities.FeedType_INBOX.Enum(), PullType: pullType.Enum(),
		Cursor: goproto.Int64(cursor), Count: goproto.Int32(int32(count)), WithMessageEntity: goproto.Bool(true),
	}, &pbfeed.PullFeedCardsResponse{})
	if err != nil {
		return nil, err
	}
	feed := response.(*pbfeed.PullFeedCardsResponse)
	page := &FeedPage{NextCursor: feed.GetNextCursor()}
	for _, card := range feed.GetCards() {
		if card == nil {
			return nil, errors.New("Feishu feed response contains a nil card")
		}
		id := card.GetId()
		if id == "" {
			return nil, errors.New("Feishu feed response contains a card without ID")
		}
		page.Cards = append(page.Cards, FeedCard{ID: id, Type: card.GetType(), UpdateTime: card.GetUpdateTime(), UpdateTimeMs: card.GetUpdateTimeMs(), ParentCardID: card.GetParentCardId(), RankTime: card.GetRankTime()})
	}
	for _, id := range sortedEntityIDs(feed.GetChats()) {
		chat := feed.GetChats()[id]
		if chat == nil {
			return nil, errors.New("Feishu feed response contains a nil chat")
		}
		page.Chats = append(page.Chats, FeedChat{ID: id, Name: chat.GetName(), Type: chat.GetType(), LastMessagePosition: chat.GetLastMessagePosition(), ReadPosition: chat.GetReadPosition(), AvatarKey: avatarKey(chat.GetAvatar())})
	}
	for _, id := range sortedMessageIDs(feed.GetMessages()) {
		message := feed.GetMessages()[id]
		if message == nil {
			return nil, errors.New("Feishu feed response contains a nil message")
		}
		page.Messages = append(page.Messages, FeedMessage{ID: id, ChatID: message.GetChatId(), Type: message.GetType(), FromID: message.GetFromId(), CreateTime: message.GetCreateTime(), Position: message.GetPosition(), RootID: message.GetRootId(), ParentID: message.GetParentId(), ThreadID: message.GetThreadId(), CID: message.GetCid(), Content: append([]byte(nil), message.GetContent()...)})
	}
	return page, nil
}

func sortedEntityIDs(values map[string]*pbentities.Chat) []string {
	ids := make([]string, 0, len(values))
	for id := range values {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

func sortedMessageIDs(values map[string]*pbentities.Message) []string {
	ids := make([]string, 0, len(values))
	for id := range values {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

func avatarKey(image *pbentities.Image) string {
	if image == nil {
		return ""
	}
	return image.GetKey()
}
