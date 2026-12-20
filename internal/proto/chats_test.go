package proto

// cmd 64（chats.PullChatsByIdsRequest → PullChatsByIdsResponse）响应解析
// 测试：会话列表用它解析会话名称与形态。字段号依据研究文档 §3（chatIds=1，
// chats=1 map<chatId, entities.Chat>；Chat.name=4/type=2/chat_mode=39/
// member_count=12）与 pb-desc-arbitration.md §3。

import (
	"testing"

	"github.com/qiangyt/FeiCraft/internal/model"
	pbchats "github.com/qiangyt/FeiCraft/internal/pb/chats"
	pbentities "github.com/qiangyt/FeiCraft/internal/pb/entities/entities"
	goproto "google.golang.org/protobuf/proto"
)

func TestChatInfosFromChatsUsesMapKeyFallback(t *testing.T) {
	infos := ChatInfosFromChats(map[string]*pbentities.Chat{
		"oc_b": {Name: goproto.String("乙")},
		"oc_a": {Id: goproto.String("oc_a"), Name: goproto.String("甲")},
	})
	if len(infos) != 2 || infos[0].ID != "oc_a" || infos[1].ID != "oc_b" {
		t.Fatalf("会话概要顺序或映射键回退错误: %#v", infos)
	}
}

func TestParsePullChatsByIdsResponseMapsChatInfo(t *testing.T) {
	resp := &pbchats.PullChatsByIdsResponse{
		Chats: map[string]*pbentities.Chat{
			"oc_group": {
				Id:          goproto.String("oc_group"),
				Name:        goproto.String("研发群"),
				Type:        pbentities.Chat_GROUP.Enum(),
				ChatMode:    pbentities.Chat_DEFAULT.Enum(),
				MemberCount: goproto.Int32(12),
			},
			"oc_topic": {
				Id:       goproto.String("oc_topic"),
				Name:     goproto.String("话题群"),
				Type:     pbentities.Chat_TOPIC_GROUP.Enum(),
				ChatMode: pbentities.Chat_THREAD.Enum(),
			},
			"oc_thread_v2": {
				Id:       goproto.String("oc_thread_v2"),
				Name:     goproto.String("线程群"),
				Type:     pbentities.Chat_GROUP.Enum(),
				ChatMode: pbentities.Chat_THREAD_V2.Enum(),
			},
			"oc_p2p": {
				Id:   goproto.String("oc_p2p"),
				Type: pbentities.Chat_P2P.Enum(),
			},
		},
	}
	payload, err := goproto.Marshal(resp)
	if err != nil {
		t.Fatal(err)
	}
	raw := MarshalPacket(Packet{PayloadType: PayloadPB, Command: CommandPullChatsByIds, Payload: payload})
	infos, err := ParsePullChatsByIdsResponse(raw)
	if err != nil {
		t.Fatal(err)
	}
	if len(infos) != 4 {
		t.Fatalf("chats = %d, want 4", len(infos))
	}
	// 输出按会话 ID 字典序排列，保证确定性。
	ids := []string{}
	byID := map[string]model.ChatInfo{}
	for _, info := range infos {
		ids = append(ids, info.ID)
		byID[info.ID] = info
	}
	want := []string{"oc_group", "oc_p2p", "oc_thread_v2", "oc_topic"}
	for i := range want {
		if ids[i] != want[i] {
			t.Fatalf("chat 顺序 = %v, want %v", ids, want)
		}
	}
	g := byID["oc_group"]
	if g.Name != "研发群" || !g.Group || g.TopicGroup || g.MemberCount != 12 {
		t.Fatalf("群聊 info = %+v", g)
	}
	tp := byID["oc_topic"]
	if !tp.Group || !tp.TopicGroup {
		t.Fatalf("话题群 info = %+v", tp)
	}
	v2 := byID["oc_thread_v2"]
	if !v2.Group || !v2.TopicGroup {
		t.Fatalf("THREAD_V2 chat_mode 应判为话题群: %+v", v2)
	}
	p := byID["oc_p2p"]
	if p.Group || p.TopicGroup || p.Name != "" {
		t.Fatalf("单聊 info = %+v", p)
	}
}

func TestParsePullChatsByIdsResponseRejectsWrongCommand(t *testing.T) {
	raw := MarshalPacket(Packet{PayloadType: PayloadPB, Command: CommandPush})
	if _, err := ParsePullChatsByIdsResponse(raw); err == nil {
		t.Fatal("非 cmd 64 的包不应被当作会话详情响应")
	}
}

// R1/T8：cmd 64 概要必须携带 owner_id（单聊对端用户 id），供控制器在单聊
// 名字为空时经 cmd 46 用户解析补名。
func TestChatInfosFromChatsCarriesOwnerID(t *testing.T) {
	infos := ChatInfosFromChats(map[string]*pbentities.Chat{
		"oc_p2p": {Id: goproto.String("oc_p2p"), OwnerId: goproto.String("ou_peer")},
	})
	if len(infos) != 1 || infos[0].OwnerID != "ou_peer" {
		t.Fatalf("owner_id 未映射进会话概要: %#v", infos)
	}
}
