package feishu

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	pbchats "github.com/billgone/feicraft/internal/pb/chats"
	pbentities "github.com/billgone/feicraft/internal/pb/entities/entities"
	pbfeed "github.com/billgone/feicraft/internal/pb/feed"
	pbmessages "github.com/billgone/feicraft/internal/pb/messages"
	"github.com/billgone/feicraft/internal/proto"
	goproto "google.golang.org/protobuf/proto"
)

func TestCatchupDefaults(t *testing.T) {
	o := DefaultCatchupOptions()
	if o.MaxPerChat != 200 || o.MaxTotal != 500 || o.HistoryBatchSize != 50 || o.ChatBatchSize != 20 || o.FeedCount != 100 || o.FeedMaxPages != 10 || o.ClockSlack != 300*time.Second || o.ReconciliationInterval != 900*time.Second {
		t.Fatalf("默认补收参数不符: %+v", o)
	}
	if o.MaxAttempts < 2 || o.InitialBackoff <= 0 || o.MaxBackoff < o.InitialBackoff {
		t.Fatalf("默认退避参数不符: %+v", o)
	}
}

func TestCatchupDiscoversBoxChatsAndFillsGapsInOrder(t *testing.T) {
	downAt := time.Unix(1700000000, 0)
	var exchanges []actionExchange
	var replies []actionReply
	// 首页包含一个会话卡片和一个 BOX；BOX 展开后还要翻一页。
	for i := range []int64{0, 50, 60} {
		exchanges = append(exchanges, actionExchange{command: 1000, validate: func(t *testing.T, payload []byte) {
			var req pbfeed.PullFeedCardsRequest
			if err := goproto.Unmarshal(payload, &req); err != nil {
				t.Fatal(err)
			}
			if req.GetType() != pbentities.FeedType_INBOX || req.GetCount() != 100 {
				t.Fatalf("feed 请求字段不符: %+v", &req)
			}
		}})
		resp := &pbfeed.PullFeedCardsResponse{NextCursor: goproto.Int64(60)}
		switch i {
		case 0:
			resp.Cards = []*pbentities.FeedCard{
				{Id: goproto.String("oc_a"), Type: pbentities.FeedCard_CHAT.Enum(), UpdateTime: goproto.Int64(downAt.Add(-time.Minute).Unix()), RankTime: goproto.Int64(300)},
				{Id: goproto.String("box"), Type: pbentities.FeedCard_BOX.Enum(), UpdateTime: goproto.Int64(downAt.Unix())},
			}
			resp.Chats = map[string]*pbentities.Chat{"oc_a": {Id: goproto.String("oc_a"), Name: goproto.String("甲")}}
		case 1:
			resp.Cards = []*pbentities.FeedCard{{Id: goproto.String("oc_b"), Type: pbentities.FeedCard_CHAT.Enum(), UpdateTimeMs: goproto.Int64(downAt.Add(-time.Minute).UnixMilli()), RankTime: goproto.Int64(200)}}
		case 2:
			resp.Cards = []*pbentities.FeedCard{{Id: goproto.String("oc_c"), Type: pbentities.FeedCard_CHAT.Enum(), UpdateTime: goproto.Int64(downAt.Add(-time.Minute).Unix()), RankTime: goproto.Int64(100)}}
		}
		replies = append(replies, actionReply{command: 1000, message: resp})
	}
	exchanges = append(exchanges, actionExchange{command: 64, validate: func(t *testing.T, payload []byte) {
		var req pbchats.PullChatsByIdsRequest
		if err := goproto.Unmarshal(payload, &req); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(req.GetChatIds(), []string{"oc_a", "oc_b", "oc_c"}) {
			t.Fatalf("cmd 64 chatIds = %v", req.GetChatIds())
		}
	}})
	replies = append(replies, actionReply{command: 64, message: &pbchats.PullChatsByIdsResponse{Chats: map[string]*pbentities.Chat{
		"oc_a": {Id: goproto.String("oc_a"), LastMessagePosition: goproto.Int32(3)},
		"oc_b": {Id: goproto.String("oc_b"), LastMessagePosition: goproto.Int32(2)},
		"oc_c": {Id: goproto.String("oc_c"), LastMessagePosition: goproto.Int32(0)},
	}}})
	for _, tc := range []struct {
		chat      string
		positions []int32
	}{{"oc_a", []int32{2, 3}}, {"oc_b", []int32{1, 2}}} {
		positions := tc.positions
		exchanges = append(exchanges, actionExchange{command: 43, validate: func(t *testing.T, payload []byte) {
			var req pbmessages.PullMessagesByPositionsRequest
			if err := goproto.Unmarshal(payload, &req); err != nil {
				t.Fatal(err)
			}
			if req.GetChatId() != tc.chat || !reflect.DeepEqual(req.GetPositions(), positions) {
				t.Fatalf("历史请求 = %s %v, 期望 %s %v", req.GetChatId(), req.GetPositions(), tc.chat, positions)
			}
		}})
		response := &pbmessages.PullMessagesByPositionsResponse{Messages: map[int32]*pbentities.Message{}}
		for _, p := range positions {
			response.Messages[p] = batchCopyMessageFixture(t, fmt.Sprintf("om_%s_%d", tc.chat, p), fmt.Sprintf("消息%d", p), p)
		}
		replies = append(replies, actionReply{command: 43, message: response})
	}
	client := actionGateway(t, exchanges, replies)
	result, err := client.CatchUp(context.Background(), CatchUpInput{
		DownAt: downAt, LocalMaxPositions: map[string]int32{"oc_a": 1},
	}, DefaultCatchupOptions())
	if err != nil {
		t.Fatal(err)
	}
	if len(result.DiscoveredChats) != 3 || len(result.UpdatedChats) != 3 || result.NextCursor != 60 {
		t.Fatalf("会话/游标结果不符: %+v", result)
	}
	// 服务端 feed 排序键 rank_time 必须透传到发现会话（官方会话列表按
	// rankTime 降序；oc_a 的 Chat 实体覆盖不能丢失卡片上的 rankTime）。
	wantRank := map[string]int64{"oc_a": 300, "oc_b": 200, "oc_c": 100}
	for _, discovered := range result.DiscoveredChats {
		if got := discovered.RankTime; got != wantRank[discovered.ID] {
			t.Fatalf("%s RankTime = %d，want %d（完整发现列表 %+v）", discovered.ID, got, wantRank[discovered.ID], result.DiscoveredChats)
		}
	}
	if len(result.MissingMessages) != 4 {
		t.Fatalf("补收消息 = %+v", result.MissingMessages)
	}
	for i, want := range []struct {
		chat string
		pos  int32
	}{{"oc_a", 2}, {"oc_a", 3}, {"oc_b", 1}, {"oc_b", 2}} {
		msg := result.MissingMessages[i]
		if msg.ChatID != want.chat || msg.Position != want.pos || !msg.Stale || msg.Origin != "catchup" {
			t.Fatalf("第 %d 条补收消息 = %+v", i, msg)
		}
	}
	if result.Stats.FeedPages != 3 || result.Stats.MessagesRequested != 4 || result.Stats.MessagesReturned != 4 {
		t.Fatalf("补收统计 = %+v", result.Stats)
	}
}

func TestCatchupSkipsChatsWithoutGapsAndCapsBudgets(t *testing.T) {
	client := actionGateway(t, []actionExchange{
		{command: 1000, validate: func(*testing.T, []byte) {}},
		{command: 64, validate: func(t *testing.T, payload []byte) {
			var req pbchats.PullChatsByIdsRequest
			_ = goproto.Unmarshal(payload, &req)
			if !reflect.DeepEqual(req.GetChatIds(), []string{"oc_a", "oc_b"}) {
				t.Fatalf("chatIds = %v", req.GetChatIds())
			}
		}},
		{command: 43, validate: func(t *testing.T, payload []byte) {
			var req pbmessages.PullMessagesByPositionsRequest
			_ = goproto.Unmarshal(payload, &req)
			if req.GetChatId() != "oc_b" || req.GetPositions()[0] != 5 || req.GetPositions()[1] != 6 {
				t.Fatalf("预算内历史请求 = %+v", &req)
			}
		}},
	}, []actionReply{
		{command: 1000, message: &pbfeed.PullFeedCardsResponse{Cards: []*pbentities.FeedCard{
			{Id: goproto.String("oc_a"), Type: pbentities.FeedCard_CHAT.Enum()}, {Id: goproto.String("oc_b"), Type: pbentities.FeedCard_CHAT.Enum()},
		}}},
		{command: 64, message: &pbchats.PullChatsByIdsResponse{Chats: map[string]*pbentities.Chat{
			"oc_a": {Id: goproto.String("oc_a"), LastMessagePosition: goproto.Int32(5)},
			"oc_b": {Id: goproto.String("oc_b"), LastMessagePosition: goproto.Int32(6)},
		}}},
		{command: 43, message: &pbmessages.PullMessagesByPositionsResponse{Messages: map[int32]*pbentities.Message{
			5: batchCopyMessageFixture(t, "om_b5", "五", 5), 6: batchCopyMessageFixture(t, "om_b6", "六", 6),
		}}},
	})
	opts := DefaultCatchupOptions()
	opts.MaxPerChat, opts.MaxTotal, opts.HistoryBatchSize = 2, 2, 2
	result, err := client.CatchUp(context.Background(), CatchUpInput{LocalMaxPositions: map[string]int32{"oc_a": 5}}, opts)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.MissingMessages) != 2 || result.Stats.MessagesRequested != 2 {
		t.Fatalf("预算结果 = %+v", result)
	}
}

func TestCatchupDefaultPerChatLimitAndFiftyBatch(t *testing.T) {
	var exchanges []actionExchange
	var replies []actionReply
	exchanges = append(exchanges,
		actionExchange{command: 1000, validate: func(*testing.T, []byte) {}},
		actionExchange{command: 64, validate: func(*testing.T, []byte) {}},
	)
	replies = append(replies,
		actionReply{command: 1000, message: &pbfeed.PullFeedCardsResponse{Cards: []*pbentities.FeedCard{{Id: goproto.String("oc_a"), Type: pbentities.FeedCard_CHAT.Enum()}}}},
		actionReply{command: 64, message: &pbchats.PullChatsByIdsResponse{Chats: map[string]*pbentities.Chat{"oc_a": {LastMessagePosition: goproto.Int32(250)}}}},
	)
	for start := int32(51); start <= 250; start += 50 {
		end := min(start+50, 251)
		batch := make([]int32, 0, end-start)
		response := &pbmessages.PullMessagesByPositionsResponse{Messages: map[int32]*pbentities.Message{}}
		for p := start; p < end; p++ {
			batch = append(batch, p)
			response.Messages[p] = batchCopyMessageFixture(t, fmt.Sprintf("om_%d", p), "消息", p)
		}
		positions := append([]int32(nil), batch...)
		exchanges = append(exchanges, actionExchange{command: 43, validate: func(t *testing.T, payload []byte) {
			var req pbmessages.PullMessagesByPositionsRequest
			if err := goproto.Unmarshal(payload, &req); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(req.GetPositions(), positions) {
				t.Fatalf("默认批次 = %v, 期望 %v", req.GetPositions(), positions)
			}
		}})
		replies = append(replies, actionReply{command: 43, message: response})
	}
	client := actionGateway(t, exchanges, replies)
	result, err := client.CatchUp(context.Background(), CatchUpInput{LocalMaxPositions: map[string]int32{"oc_a": 1}}, CatchupOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.MissingMessages) != 200 || result.MissingMessages[0].Position != 51 || result.MissingMessages[199].Position != 250 {
		t.Fatalf("默认每会话上限结果 = %+v", result.Stats)
	}
}

func TestCatchupKeepsUnreturnedPositionsForRetry(t *testing.T) {
	client := actionGateway(t, []actionExchange{{command: 1000, validate: func(*testing.T, []byte) {}}, {command: 64, validate: func(*testing.T, []byte) {}}, {command: 43, validate: func(*testing.T, []byte) {}}}, []actionReply{
		{command: 1000, message: &pbfeed.PullFeedCardsResponse{Cards: []*pbentities.FeedCard{{Id: goproto.String("oc_a"), Type: pbentities.FeedCard_CHAT.Enum()}}}},
		{command: 64, message: &pbchats.PullChatsByIdsResponse{Chats: map[string]*pbentities.Chat{"oc_a": {LastMessagePosition: goproto.Int32(3)}}}},
		{command: 43, message: &pbmessages.PullMessagesByPositionsResponse{Messages: map[int32]*pbentities.Message{1: batchCopyMessageFixture(t, "om_1", "一", 1)}}},
	})
	result, err := client.CatchUp(context.Background(), CatchUpInput{}, DefaultCatchupOptions())
	if err != nil {
		t.Fatal(err)
	}
	if len(result.MissingMessages) != 1 || !reflect.DeepEqual(result.MissingPositions["oc_a"], []int32{2, 3}) || result.Stats.UnresolvedPositions != 2 {
		t.Fatalf("未返回 position 未保留: %+v", result)
	}
}

func TestCatchupRetriesBackoffAndCancellation(t *testing.T) {
	var calls atomic.Int32
	var sleeps []time.Duration
	client, err := New(Options{Session: testSession(), Tickets: fakeTickets{}, GatewayURL: "http://127.0.0.1/im/gateway/", HTTP: roundTripFunc(func(*http.Request) (*http.Response, error) {
		if calls.Add(1) < 3 {
			return &http.Response{StatusCode: http.StatusServiceUnavailable, Header: make(http.Header), Body: io.NopCloser(strings.NewReader("busy"))}, nil
		}
		payload, _ := goproto.Marshal(&pbfeed.PullFeedCardsResponse{})
		return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(string(proto.MarshalPacket(proto.Packet{Command: 1000, Payload: payload}))))}, nil
	})})
	if err != nil {
		t.Fatal(err)
	}
	opts := DefaultCatchupOptions()
	opts.Sleep = func(_ context.Context, d time.Duration) error { sleeps = append(sleeps, d); return nil }
	opts.Jitter = func(float64) float64 { return 1 }
	result, err := client.CatchUp(context.Background(), CatchUpInput{}, opts)
	if err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 3 || !reflect.DeepEqual(sleeps, []time.Duration{opts.InitialBackoff, opts.InitialBackoff * 2}) {
		t.Fatalf("退避调用=%d 等待=%v", calls.Load(), sleeps)
	}
	if result.Stats.Retries != 2 {
		t.Fatalf("重试统计 = %+v", result.Stats)
	}

	calls.Store(0)
	ctx, cancel := context.WithCancel(context.Background())
	opts.Sleep = func(context.Context, time.Duration) error { cancel(); return context.Canceled }
	if _, err := client.CatchUp(ctx, CatchUpInput{}, opts); !errors.Is(err, context.Canceled) || calls.Load() != 1 {
		t.Fatalf("取消失败: err=%v calls=%d", err, calls.Load())
	}
}

func TestCatchupValidatesOptionsAndNilContext(t *testing.T) {
	client := actionGateway(t, nil, nil)
	if _, err := client.CatchUp(nil, CatchUpInput{}, DefaultCatchupOptions()); err == nil {
		t.Fatal("应拒绝 nil context")
	}
	for _, mutate := range []func(*CatchupOptions){
		func(o *CatchupOptions) { o.MaxPerChat = -1 },
		func(o *CatchupOptions) { o.MaxTotal = -1 },
		func(o *CatchupOptions) { o.HistoryBatchSize = -1 },
		func(o *CatchupOptions) { o.MaxAttempts = -1 },
	} {
		o := DefaultCatchupOptions()
		mutate(&o)
		if _, err := client.CatchUp(context.Background(), CatchUpInput{}, o); err == nil {
			t.Fatalf("应拒绝参数: %+v", o)
		}
	}
}

func TestConnectedHookRunsOnInitialAndReconnectWithoutBlockingReads(t *testing.T) {
	push := proto.WrapFrame(proto.Packet{SID: "sid_hook", PayloadType: proto.PayloadPB, Command: proto.CommandPush, Payload: syntheticPush()}, time.Unix(1700000000, 0))
	var connections atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		up := websocket.Upgrader{}
		ws, err := up.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer ws.Close()
		n := connections.Add(1)
		if err := ws.WriteMessage(websocket.BinaryMessage, push); err != nil {
			return
		}
		if n == 1 {
			return
		}
		_, _, _ = ws.ReadMessage()
	}))
	defer server.Close()
	wsURL := "ws" + strings.TrimPrefix(server.URL, "http")
	entered := make(chan struct{}, 2)
	release := make(chan struct{})
	var calls atomic.Int32
	client, err := New(Options{Session: testSession(), Tickets: fakeTickets{},
		Dial: dialFunc(func(ctx context.Context, _ string) (WebSocketConn, error) {
			d := websocket.Dialer{}
			conn, _, err := d.DialContext(ctx, wsURL, nil)
			return conn, err
		}), ReconnectDelay: time.Millisecond, MaxReconnectDelay: time.Millisecond,
		OnConnected: func() {
			calls.Add(1)
			entered <- struct{}{}
			<-release
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- client.Run(ctx) }()
	// 钩子被阻塞时仍必须处理两次推送，证明读循环没有被阻塞。
	for i := 0; i < 2; i++ {
		select {
		case msg := <-client.Messages():
			if msg.ID != "om_synthetic" {
				t.Fatalf("推送消息 = %+v", msg)
			}
		case <-ctx.Done():
			t.Fatal("连接钩子阻塞了 WS 读循环")
		}
	}
	for i := 0; i < 2; i++ {
		select {
		case <-entered:
		case <-ctx.Done():
			t.Fatal("初始连接或重连未触发钩子")
		}
	}
	if calls.Load() != 2 || connections.Load() != 2 {
		t.Fatalf("钩子调用=%d 连接数=%d", calls.Load(), connections.Load())
	}
	close(release)
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Run 未退出")
	}
}

func TestCatchupAndLiveReconnectRace(t *testing.T) {
	// 真实 WS 与 HTTP 补收并发：首条连接关闭后重连，重连期间补收仍可完成。
	push := proto.WrapFrame(proto.Packet{SID: "sid_race", PayloadType: proto.PayloadPB, Command: proto.CommandPush, Payload: syntheticPush()}, time.Unix(1700000000, 0))
	var connections atomic.Int32
	feedRelease := make(chan struct{})
	serverCtx, stopServer := context.WithCancel(context.Background())
	defer stopServer()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/ws" {
			up := websocket.Upgrader{}
			ws, err := up.Upgrade(w, r, nil)
			if err != nil {
				return
			}
			defer ws.Close()
			n := connections.Add(1)
			if err := ws.WriteMessage(websocket.BinaryMessage, push); err != nil {
				return
			}
			if n == 1 {
				return
			}
			// 第二次及后续连接保持打开，直到测试取消并关闭服务器，不能读一帧就重连。
			<-serverCtx.Done()
		}
		if r.Header.Get("X-Command") == "40" {
			t.Error("补收不得调用 cmd 40")
			http.Error(w, "unexpected mark-read", http.StatusBadRequest)
			return
		}
		<-feedRelease
		payload, _ := goproto.Marshal(&pbfeed.PullFeedCardsResponse{})
		_, _ = w.Write(proto.MarshalPacket(proto.Packet{Command: 1000, Payload: payload}))
	}))
	defer server.Close()
	wsURL := "ws" + strings.TrimPrefix(server.URL, "http") + "/ws"
	client, err := New(Options{Session: testSession(), Tickets: fakeTickets{}, GatewayURL: server.URL + "/im/gateway/",
		Dial: dialFunc(func(ctx context.Context, _ string) (WebSocketConn, error) {
			d := websocket.Dialer{}
			conn, _, err := d.DialContext(ctx, wsURL, nil)
			return conn, err
		}), ReconnectDelay: time.Millisecond, MaxReconnectDelay: time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- client.Run(ctx) }()
	for i := 0; i < 2; i++ {
		select {
		case msg := <-client.Messages():
			if msg.ID != "om_synthetic" {
				t.Fatalf("实时消息 = %+v", msg)
			}
		case <-ctx.Done():
			t.Fatal("重连推送未送达")
		}
	}
	catchupDone := make(chan error, 1)
	go func() {
		_, err := client.CatchUp(ctx, CatchUpInput{}, DefaultCatchupOptions())
		catchupDone <- err
	}()
	close(feedRelease)
	select {
	case err := <-catchupDone:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal("补收未完成")
	}
	if connections.Load() != 2 {
		t.Fatalf("连接数 = %d", connections.Load())
	}
	cancel()
	stopServer() // 先关闭测试 WS，解除生产读循环阻塞，再等待 Run 退出。
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Run 未退出")
	}
}

// TestCatchupCapturesFeedRankForOldCards 钉住排序键观察：早于补收截止时间、
// 无需补洞的旧会话卡片仍要记录 rank_time（FeedRanks），供控制器让会话列表
// 按官方 feed rank 排序；它们不进入 DiscoveredChats。
func TestCatchupCapturesFeedRankForOldCards(t *testing.T) {
	downAt := time.Unix(1700000000, 0)
	client := actionGateway(t, []actionExchange{
		{command: 1000, validate: func(*testing.T, []byte) {}},
		{command: 64, validate: func(*testing.T, []byte) {}},
	}, []actionReply{
		{command: 1000, message: &pbfeed.PullFeedCardsResponse{Cards: []*pbentities.FeedCard{
			{Id: goproto.String("oc_recent"), Type: pbentities.FeedCard_CHAT.Enum(), UpdateTime: goproto.Int64(downAt.Add(time.Minute).Unix()), RankTime: goproto.Int64(900)},
			{Id: goproto.String("oc_old"), Type: pbentities.FeedCard_CHAT.Enum(), UpdateTime: goproto.Int64(downAt.Add(-48 * time.Hour).Unix()), RankTime: goproto.Int64(100)},
		}}},
		{command: 64, message: &pbchats.PullChatsByIdsResponse{Chats: map[string]*pbentities.Chat{
			"oc_recent": {Id: goproto.String("oc_recent"), LastMessagePosition: goproto.Int32(0)},
		}}},
	})
	result, err := client.CatchUp(context.Background(), CatchUpInput{
		DownAt: downAt, LocalMaxPositions: map[string]int32{"oc_old": 5},
	}, DefaultCatchupOptions())
	if err != nil {
		t.Fatal(err)
	}
	if len(result.DiscoveredChats) != 1 || result.DiscoveredChats[0].ID != "oc_recent" {
		t.Fatalf("DiscoveredChats = %+v，旧卡片不应进入补收发现", result.DiscoveredChats)
	}
	if result.FeedRanks["oc_old"] != 100 || result.FeedRanks["oc_recent"] != 900 {
		t.Fatalf("FeedRanks = %v，应含新旧全部会话 rank_time", result.FeedRanks)
	}
}
