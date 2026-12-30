package feishu

import (
	"context"
	"testing"

	pbentities "github.com/billgone/feicraft/internal/pb/entities/entities"
	pbfeed "github.com/billgone/feicraft/internal/pb/feed"
	goproto "google.golang.org/protobuf/proto"
)

func TestPullFeedCardsPagingAndMapping(t *testing.T) {
	chat := &pbentities.Chat{Id: goproto.String("chat"), Name: goproto.String("会话"), LastMessagePosition: goproto.Int32(9)}
	message := &pbentities.Message{Id: goproto.String("message"), ChatId: goproto.String("chat"), Type: pbentities.Message_TEXT.Enum(), FromId: goproto.String("user"), Position: goproto.Int32(9), Content: []byte("text")}
	client := actionGateway(t, []actionExchange{
		{command: 1000, validate: func(t *testing.T, payload []byte) {
			var request pbfeed.PullFeedCardsRequest
			if err := goproto.Unmarshal(payload, &request); err != nil {
				t.Fatal(err)
			}
			if request.GetType() != pbentities.FeedType_INBOX || request.GetPullType() != pbfeed.PullType_REFRESH || request.GetCursor() != 0 || request.GetCount() != 30 || !request.GetWithMessageEntity() {
				t.Fatalf("首屏请求字段不符: %+v", &request)
			}
		}},
		{command: 1000, validate: func(t *testing.T, payload []byte) {
			var request pbfeed.PullFeedCardsRequest
			if err := goproto.Unmarshal(payload, &request); err != nil {
				t.Fatal(err)
			}
			if request.GetPullType() != pbfeed.PullType_LOAD_MORE || request.GetCursor() != 99 || request.GetCount() != 30 {
				t.Fatalf("翻页请求字段不符: %+v", &request)
			}
		}},
	}, []actionReply{
		{command: 1000, message: &pbfeed.PullFeedCardsResponse{Cards: []*pbentities.FeedCard{{Id: goproto.String("card"), Type: pbentities.FeedCard_CHAT.Enum(), UpdateTimeMs: goproto.Int64(11), ParentCardId: goproto.Int64(12), RankTime: goproto.Int64(777)}}, Chats: map[string]*pbentities.Chat{"chat": chat}, Messages: map[string]*pbentities.Message{"message": message}, NextCursor: goproto.Int64(99)}},
		{command: 1000, message: &pbfeed.PullFeedCardsResponse{NextCursor: goproto.Int64(100)}},
	})
	first, err := client.PullFeedCards(context.Background(), 0, 30)
	if err != nil {
		t.Fatal(err)
	}
	if first.NextCursor != 99 || len(first.Cards) != 1 || len(first.Chats) != 1 || len(first.Messages) != 1 || first.Cards[0].ParentCardID != 12 || first.Cards[0].RankTime != 777 {
		t.Fatalf("首屏映射不符: %+v", first)
	}
	if first.Chats[0].Name != "会话" || first.Chats[0].LastMessagePosition != 9 || first.Messages[0].FromID != "user" || first.Messages[0].Position != 9 || string(first.Messages[0].Content) != "text" {
		t.Fatalf("会话/消息 DTO 映射不符: %+v", first)
	}
	second, err := client.PullFeedCards(context.Background(), first.NextCursor, 30)
	if err != nil || second.NextCursor != 100 {
		t.Fatalf("翻页结果 = %+v, %v", second, err)
	}
}

func TestPullFeedCardsRejectsInvalidArgumentsAndToleratesCommandMismatch(t *testing.T) {
	client := actionGateway(t, nil, nil)
	if _, err := client.PullFeedCards(context.Background(), -1, 1); err == nil {
		t.Fatal("应拒绝负游标")
	}
	if _, err := client.PullFeedCards(context.Background(), 0, 0); err == nil {
		t.Fatal("应拒绝零数量")
	}
	// 真机证据（2026-12-19）：官方网关不回显请求命令；非回显命令 + 合法
	// 同类型载荷必须成功，成败只由 status 判定。
	client = actionGateway(t, []actionExchange{{command: 1000, validate: func(*testing.T, []byte) {}}}, []actionReply{{command: 46, message: &pbfeed.PullFeedCardsResponse{NextCursor: goproto.Int64(7)}}})
	if page, err := client.PullFeedCards(context.Background(), 0, 10); err != nil || page.NextCursor != 7 {
		t.Fatalf("非回显命令的成功响应不应被拒绝: %+v, %v", page, err)
	}
}
