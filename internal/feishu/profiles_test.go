package feishu

import (
	"context"
	"reflect"
	"testing"

	pbchatters "github.com/billgone/feicraft/internal/pb/chatters"
	pbentities "github.com/billgone/feicraft/internal/pb/entities/entities"
	goproto "google.golang.org/protobuf/proto"
)

func TestPullChattersByIdsStringIDsAndProfiles(t *testing.T) {
	client := actionGateway(t, []actionExchange{{command: 46, validate: func(t *testing.T, payload []byte) {
		var request pbchatters.PullChattersByIdsRequest
		if err := goproto.Unmarshal(payload, &request); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(request.GetChatterIds(), []string{"ou_first", "ou_second"}) || !request.GetNeedBotInfo() {
			t.Fatalf("资料请求不符: %+v", &request)
		}
	}}}, []actionReply{{command: 46, message: &pbchatters.PullChattersByIdsResponse{Chatters: map[string]*pbentities.Chatter{
		"ou_first":  {Id: goproto.String("ou_first"), Name: goproto.String("张三"), Avatar: &pbentities.ImageSet{ImageKey: goproto.String("avatar_key")}, Department: []*pbentities.Department{{Id: goproto.String("dept"), Name: goproto.String("研发")}}, Type: pbentities.ChatterType_USER.Enum()},
		"ou_second": {Id: goproto.String("ou_second"), Name: goproto.String("机器人"), Type: pbentities.ChatterType_BOT.Enum()},
	}}}})
	profiles, err := client.PullChattersByIds(context.Background(), []string{" ou_first ", "ou_first", "", "ou_second"})
	if err != nil {
		t.Fatal(err)
	}
	if len(profiles) != 2 || profiles[0].ID != "ou_first" || profiles[0].Name != "张三" || profiles[0].AvatarKey != "avatar_key" || profiles[0].Departments[0].GetName() != "研发" || profiles[1].Type != pbentities.ChatterType_BOT {
		t.Fatalf("资料映射不符: %+v", profiles)
	}
}

// 真机证据（2026-12-19）：官方网关不回显请求命令；非回显命令 + 空响应
// 映射为回退 ID 的空资料列表。
func TestPullChattersByIdsEmptyAndCommandMismatch(t *testing.T) {
	client := actionGateway(t, nil, nil)
	if profiles, err := client.PullChattersByIds(context.Background(), nil); err != nil || len(profiles) != 0 {
		t.Fatalf("空输入不应请求网关: %+v, %v", profiles, err)
	}
	client = actionGateway(t, []actionExchange{{command: 46, validate: func(*testing.T, []byte) {}}}, []actionReply{{command: 1000, message: &pbchatters.PullChattersByIdsResponse{}}})
	profiles, err := client.PullChattersByIds(context.Background(), []string{"ou_first"})
	if err != nil || len(profiles) != 0 {
		t.Fatalf("非回显命令的成功响应不应被拒绝: %+v, %v", profiles, err)
	}
}
