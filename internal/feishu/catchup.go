package feishu

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"sort"
	"time"

	"github.com/billgone/feicraft/internal/model"
	pbentities "github.com/billgone/feicraft/internal/pb/entities/entities"
	pbfeed "github.com/billgone/feicraft/internal/pb/feed"
	"github.com/billgone/feicraft/internal/proto"
	goproto "google.golang.org/protobuf/proto"
)

const (
	defaultCatchupPerChat        = 200
	defaultCatchupTotal          = 500
	defaultCatchupHistoryBatch   = 50
	defaultCatchupChatBatch      = 20
	defaultCatchupFeedCount      = 100
	defaultCatchupFeedMaxPages   = 10
	defaultCatchupClockSlack     = 300 * time.Second
	defaultCatchupReconcile      = 900 * time.Second
	defaultCatchupAttempts       = 3
	defaultCatchupInitialBackoff = 200 * time.Millisecond
	defaultCatchupMaxBackoff     = 5 * time.Second
)

// CatchupOptions 控制补收范围、分页与失败退避。零值使用研究文档中的默认值；
// Sleep 与 Jitter 可注入虚拟调度，确保测试不依赖真实等待。
type CatchupOptions struct {
	MaxPerChat             int
	MaxTotal               int
	HistoryBatchSize       int
	ChatBatchSize          int
	FeedCount              int
	FeedMaxPages           int
	ClockSlack             time.Duration
	ReconciliationInterval time.Duration
	MaxAttempts            int
	InitialBackoff         time.Duration
	MaxBackoff             time.Duration
	Sleep                  func(context.Context, time.Duration) error
	Jitter                 func(float64) float64
	retryStats             *CatchUpStats
}

// DefaultCatchupOptions 返回协议研究 §6 的默认预算与周期。
func DefaultCatchupOptions() CatchupOptions {
	return CatchupOptions{
		MaxPerChat: defaultCatchupPerChat, MaxTotal: defaultCatchupTotal,
		HistoryBatchSize: defaultCatchupHistoryBatch, ChatBatchSize: defaultCatchupChatBatch,
		FeedCount: defaultCatchupFeedCount, FeedMaxPages: defaultCatchupFeedMaxPages,
		ClockSlack: defaultCatchupClockSlack, ReconciliationInterval: defaultCatchupReconcile,
		MaxAttempts: defaultCatchupAttempts, InitialBackoff: defaultCatchupInitialBackoff,
		MaxBackoff: defaultCatchupMaxBackoff,
	}
}

// CatchUpInput 的 LocalMaxPositions 是本地已持久化的每会话最大 position；
// DownAt 是本次断线开始时刻，Cursor 可续传上次未读完的 feed 游标。
type CatchUpInput struct {
	LocalMaxPositions map[string]int32
	DownAt            time.Time
	Cursor            int64
}

// CatchUpChat 是补收发现的会话与服务端最新 position。
type CatchUpChat struct {
	ID                  string
	Name                string
	Type                pbentities.Chat_Type
	LastMessagePosition int32
	// RankTime 是服务端 feed 排序键（FeedCard.rank_time）；控制器按它复刻
	// 官方会话列表默认排序（rankTime 降序）。
	RankTime int64
}

// CatchUpMessage 显式标记来源与 stale；控制器可据此跳过 cmd 40 和通知。
type CatchUpMessage struct {
	model.Message
	Stale  bool
	Origin string
}

// CatchUpStats 记录实际拉取规模与仍未补齐的 position 数量。
type CatchUpStats struct {
	FeedPages           int
	ChatsDiscovered     int
	ChatsQueried        int
	MessagesRequested   int
	MessagesReturned    int
	UnresolvedPositions int
	Retries             int
}

// CatchUpResult 只返回补收结果，不写消息通道、不发通知，也不改变已读状态。
type CatchUpResult struct {
	DiscoveredChats  []CatchUpChat
	UpdatedChats     map[string]int32
	MissingMessages  []CatchUpMessage
	MissingPositions map[string][]int32
	NextCursor       int64
	Stats            CatchUpStats
	// FeedRanks 是本次 feed 翻页中观察到的全部会话卡片排序键（chat id →
	// rank_time，含早于补收截止时间、无需补洞的会话）；控制器据此为已登记
	// 会话写入 rankTime，使会话列表排序与官方 feed 顺序一致。
	FeedRanks map[string]int64
}

// CatchUp 执行 feed → 会话最新 position → 按 position 补洞。网络重试在调用方
// goroutine 内完成，与 WS 读循环并行；ctx 可随时取消整轮补收。
func (c *Client) CatchUp(ctx context.Context, input CatchUpInput, opts CatchupOptions) (*CatchUpResult, error) {
	if ctx == nil {
		return nil, errors.New("feishu: nil context")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	normalized, err := normalizeCatchupOptions(opts)
	if err != nil {
		return nil, err
	}
	if input.Cursor < 0 {
		return nil, errors.New("catch-up cursor must not be negative")
	}
	result := &CatchUpResult{UpdatedChats: map[string]int32{}, MissingPositions: map[string][]int32{}, FeedRanks: map[string]int64{}}
	normalized.retryStats = &result.Stats
	cutoff := input.DownAt.Add(-normalized.ClockSlack)
	discovered, cursor, err := c.discoverCatchupChats(ctx, input.Cursor, cutoff, normalized, result)
	if err != nil {
		return result, err
	}
	result.NextCursor = cursor
	if len(discovered) == 0 {
		return result, nil
	}
	ids := make([]string, 0, len(discovered))
	for id := range discovered {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	result.DiscoveredChats = make([]CatchUpChat, 0, len(ids))
	for _, id := range ids {
		chat := discovered[id]
		result.DiscoveredChats = append(result.DiscoveredChats, CatchUpChat{ID: id, Name: chat.Name, Type: chat.Type, LastMessagePosition: chat.LastMessagePosition, RankTime: chat.RankTime})
	}
	for start := 0; start < len(ids); start += normalized.ChatBatchSize {
		end := min(start+normalized.ChatBatchSize, len(ids))
		latest, err := c.catchupRetry(ctx, normalized, func() (map[string]*pbentities.Chat, error) {
			return c.GetChatsByIds(ctx, ids[start:end])
		})
		if err != nil {
			return result, fmt.Errorf("catch-up chat positions: %w", err)
		}
		result.Stats.ChatsQueried += len(ids[start:end])
		for _, id := range ids[start:end] {
			position := discovered[id].LastMessagePosition
			if chat := latest[id]; chat != nil {
				position = chat.GetLastMessagePosition()
				info := discovered[id]
				info.Type = chat.GetType()
				if chat.GetName() != "" {
					info.Name = chat.GetName()
				}
				discovered[id] = info
			}
			result.UpdatedChats[id] = position
		}
	}
	type gap struct {
		chatID   string
		position int32
	}
	var gaps []gap
	for _, id := range ids {
		server := result.UpdatedChats[id]
		local := input.LocalMaxPositions[id]
		start := int64(local) + 1
		if local <= 0 && server > 0 {
			start = int64(server) - 19 // 新会话默认只补最近 20 条。
		}
		start = max(start, int64(server)-int64(normalized.MaxPerChat)+1)
		start = max(start, 1)
		for p := start; p <= int64(server); p++ {
			gaps = append(gaps, gap{chatID: id, position: int32(p)})
		}
	}
	// 缺量少的会话优先；同量按 chatID 稳定排序。
	counts := map[string]int{}
	for _, g := range gaps {
		counts[g.chatID]++
	}
	sort.SliceStable(gaps, func(i, j int) bool {
		left, right := gaps[i], gaps[j]
		if left.chatID != right.chatID {
			if counts[left.chatID] != counts[right.chatID] {
				return counts[left.chatID] < counts[right.chatID]
			}
			return left.chatID < right.chatID
		}
		return left.position < right.position
	})
	if len(gaps) > normalized.MaxTotal {
		gaps = gaps[:normalized.MaxTotal]
	}
	returned := map[string]map[int32]bool{}
	for start := 0; start < len(gaps); {
		end := start + 1
		// 同一 cmd 43 只能属于一个会话，批次不能跨越 chatID。
		for end < len(gaps) && end-start < normalized.HistoryBatchSize && gaps[end].chatID == gaps[start].chatID {
			end++
		}
		batch := gaps[start:end]
		positions := make([]int32, len(batch))
		for i, g := range batch {
			positions[i] = g.position
		}
		result.Stats.MessagesRequested += len(batch)
		page, err := c.catchupRetry(ctx, normalized, func() (*HistoryPage, error) {
			return c.PullHistory(ctx, batch[0].chatID, positions, true)
		})
		if err != nil {
			return result, fmt.Errorf("catch-up history %s: %w", batch[0].chatID, err)
		}
		for _, entity := range page.Messages {
			// position 是请求作用域内的权威归属；补齐响应中省略的会话字段。
			clone := goproto.Clone(entity).(*pbentities.Message)
			clone.ChatId = goproto.String(batch[0].chatID)
			if clone.GetChatType() == pbentities.Message_UNKNOWN_CHAT_TYPE {
				clone.ChatType = catchupMessageChatType(discovered[batch[0].chatID].Type).Enum()
			}
			msg, ok, err := proto.MessageFromMessage(clone.GetId(), clone, false)
			if err != nil || !ok || msg.ChatID != batch[0].chatID {
				continue
			}
			if returned[msg.ChatID] == nil {
				returned[msg.ChatID] = map[int32]bool{}
			}
			if returned[msg.ChatID][msg.Position] {
				continue
			}
			returned[msg.ChatID][msg.Position] = true
			result.MissingMessages = append(result.MissingMessages, CatchUpMessage{Message: msg, Stale: true, Origin: "catchup"})
		}
		start = end
	}
	for _, g := range gaps {
		if !returned[g.chatID][g.position] {
			result.MissingPositions[g.chatID] = append(result.MissingPositions[g.chatID], g.position)
		}
	}
	sort.SliceStable(result.MissingMessages, func(i, j int) bool {
		left, right := result.MissingMessages[i], result.MissingMessages[j]
		if left.ChatID != right.ChatID {
			return left.ChatID < right.ChatID
		}
		if left.Position != right.Position {
			return left.Position < right.Position
		}
		return left.ID < right.ID
	})
	result.Stats.ChatsDiscovered = len(ids)
	result.Stats.MessagesReturned = len(result.MissingMessages)
	for _, positions := range result.MissingPositions {
		result.Stats.UnresolvedPositions += len(positions)
	}
	return result, nil
}

func normalizeCatchupOptions(opts CatchupOptions) (CatchupOptions, error) {
	defaults := DefaultCatchupOptions()
	if opts.MaxPerChat == 0 {
		opts.MaxPerChat = defaults.MaxPerChat
	}
	if opts.MaxTotal == 0 {
		opts.MaxTotal = defaults.MaxTotal
	}
	if opts.HistoryBatchSize == 0 {
		opts.HistoryBatchSize = defaults.HistoryBatchSize
	}
	if opts.ChatBatchSize == 0 {
		opts.ChatBatchSize = defaults.ChatBatchSize
	}
	if opts.FeedCount == 0 {
		opts.FeedCount = defaults.FeedCount
	}
	if opts.FeedMaxPages == 0 {
		opts.FeedMaxPages = defaults.FeedMaxPages
	}
	if opts.ClockSlack == 0 {
		opts.ClockSlack = defaults.ClockSlack
	}
	if opts.ReconciliationInterval == 0 {
		opts.ReconciliationInterval = defaults.ReconciliationInterval
	}
	if opts.MaxAttempts == 0 {
		opts.MaxAttempts = defaults.MaxAttempts
	}
	if opts.InitialBackoff == 0 {
		opts.InitialBackoff = defaults.InitialBackoff
	}
	if opts.MaxBackoff == 0 {
		opts.MaxBackoff = defaults.MaxBackoff
	}
	if opts.MaxPerChat < 0 || opts.MaxTotal < 0 || opts.HistoryBatchSize < 0 || opts.ChatBatchSize < 0 || opts.FeedCount < 0 || opts.FeedCount > maxFeedCount || opts.FeedMaxPages < 0 || opts.ClockSlack < 0 || opts.ReconciliationInterval < 0 || opts.MaxAttempts < 0 || opts.InitialBackoff < 0 || opts.MaxBackoff < 0 {
		return CatchupOptions{}, errors.New("feishu: invalid catch-up options")
	}
	if opts.MaxBackoff < opts.InitialBackoff {
		return CatchupOptions{}, errors.New("feishu: catch-up max backoff is below initial backoff")
	}
	if opts.Sleep == nil {
		opts.Sleep = func(ctx context.Context, d time.Duration) error {
			timer := time.NewTimer(d)
			defer timer.Stop()
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-timer.C:
				return nil
			}
		}
	}
	if opts.Jitter == nil {
		opts.Jitter = func(ratio float64) float64 { return 1 - ratio/2 + rand.Float64()*ratio }
	}
	return opts, nil
}

func (c *Client) discoverCatchupChats(ctx context.Context, cursor int64, cutoff time.Time, opts CatchupOptions, result *CatchUpResult) (map[string]FeedChat, int64, error) {
	discovered := map[string]FeedChat{}
	// 队列元素为父卡片 id；零表示首页，非零表示展开 BOX。
	boxes := []int64{0}
	pages := 0
	for len(boxes) > 0 && pages < opts.FeedMaxPages {
		parent := boxes[0]
		boxes = boxes[1:]
		pageCursor := int64(0)
		if parent == 0 {
			pageCursor = cursor
		}
		for {
			if pages >= opts.FeedMaxPages {
				return discovered, cursor, nil
			}
			page, err := c.catchupRetry(ctx, opts, func() (*FeedPage, error) {
				return c.pullCatchupFeed(ctx, parent, pageCursor, opts.FeedCount)
			})
			if err != nil {
				return discovered, cursor, fmt.Errorf("catch-up feed: %w", err)
			}
			pages++
			result.Stats.FeedPages++
			oldest := true
			for _, card := range page.Cards {
				updated := card.UpdateTime
				if updated == 0 {
					updated = card.UpdateTimeMs / 1000
				}
				// 排序键观察不依赖补收截止时间：旧卡片也要记下 rank_time。
				if card.Type == pbentities.FeedCard_CHAT && card.RankTime > 0 {
					result.FeedRanks[card.ID] = card.RankTime
				}
				if updated < cutoff.Unix() {
					continue
				}
				oldest = false
				if card.Type == pbentities.FeedCard_CHAT {
					discovered[card.ID] = FeedChat{ID: card.ID, RankTime: card.RankTime}
				}
				if card.Type == pbentities.FeedCard_BOX {
					boxes = append(boxes, parseCatchupCardID(card.ID))
				}
			}
			for _, chat := range page.Chats {
				if _, ok := discovered[chat.ID]; ok || (parent != 0 && chat.ID != "") {
					found := false
					for _, card := range page.Cards {
						if card.ID == chat.ID {
							found = true
							break
						}
					}
					if !found {
						continue
					}
				}
				if prior, ok := discovered[chat.ID]; ok && chat.RankTime == 0 {
					chat.RankTime = prior.RankTime
				}
				discovered[chat.ID] = chat
			}
			cursor = page.NextCursor
			result.NextCursor = cursor
			if oldest || page.NextCursor == 0 || page.NextCursor == pageCursor {
				break
			}
			pageCursor = page.NextCursor
		}
	}
	return discovered, cursor, nil
}

func catchupMessageChatType(chatType pbentities.Chat_Type) pbentities.Message_ChatType {
	switch chatType {
	case pbentities.Chat_P2P:
		return pbentities.Message_P2P
	case pbentities.Chat_GROUP:
		return pbentities.Message_GROUP
	case pbentities.Chat_TOPIC_GROUP:
		return pbentities.Message_TOPIC_GROUP
	default:
		return pbentities.Message_UNKNOWN_CHAT_TYPE
	}
}

func parseCatchupCardID(id string) int64 {
	var value int64
	_, _ = fmt.Sscanf(id, "%d", &value)
	return value
}

func (c *Client) pullCatchupFeed(ctx context.Context, parent, cursor int64, count int) (*FeedPage, error) {
	if parent == 0 {
		return c.PullFeedCards(ctx, cursor, count)
	}
	pullType := pbfeed.PullType_REFRESH
	if cursor != 0 {
		pullType = pbfeed.PullType_LOAD_MORE
	}
	response, err := c.gatewayProto(ctx, gatewayPullFeedCards, &pbfeed.PullFeedCardsRequest{
		Type: pbentities.FeedType_INBOX.Enum(), PullType: pullType.Enum(), Cursor: goproto.Int64(cursor),
		Count: goproto.Int32(int32(count)), ParentCardId: goproto.Int64(parent), WithMessageEntity: goproto.Bool(true),
	}, &pbfeed.PullFeedCardsResponse{})
	if err != nil {
		return nil, err
	}
	page := &FeedPage{NextCursor: response.(*pbfeed.PullFeedCardsResponse).GetNextCursor()}
	feed := response.(*pbfeed.PullFeedCardsResponse)
	for _, card := range feed.GetCards() {
		page.Cards = append(page.Cards, FeedCard{ID: card.GetId(), Type: card.GetType(), UpdateTime: card.GetUpdateTime(), UpdateTimeMs: card.GetUpdateTimeMs(), ParentCardID: card.GetParentCardId(), RankTime: card.GetRankTime()})
	}
	for id, chat := range feed.GetChats() {
		page.Chats = append(page.Chats, FeedChat{ID: id, Name: chat.GetName(), Type: chat.GetType(), LastMessagePosition: chat.GetLastMessagePosition()})
	}
	return page, nil
}

func (c *Client) catchupRetry[T any](ctx context.Context, opts CatchupOptions, call func() (T, error)) (T, error) {
	var zero T
	delay := opts.InitialBackoff
	for attempt := 1; attempt <= opts.MaxAttempts; attempt++ {
		if err := ctx.Err(); err != nil {
			return zero, err
		}
		value, err := call()
		if err == nil {
			return value, nil
		}
		if attempt == opts.MaxAttempts || ctx.Err() != nil {
			return zero, err
		}
		wait := time.Duration(float64(delay) * opts.Jitter(0.2))
		if opts.retryStats != nil {
			opts.retryStats.Retries++
		}
		if wait < 0 {
			wait = 0
		}
		if err := opts.Sleep(ctx, wait); err != nil {
			return zero, err
		}
		delay = min(delay*2, opts.MaxBackoff)
	}
	return zero, errors.New("feishu: catch-up retry budget exhausted")
}
