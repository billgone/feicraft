package feishu

import (
	"context"
	"reflect"
	"testing"

	pbentities "github.com/billgone/feicraft/internal/pb/entities/entities"
	pbmessages "github.com/billgone/feicraft/internal/pb/messages"
	goproto "google.golang.org/protobuf/proto"
)

// TestForwardMessagesMergePreservesThreadOrder 钉住详情页转发：根消息与回复
// 按 position 顺序作为多条消息一次 cmd 1201 合并转发，不退化为逐条转发。
func TestForwardMessagesMergePreservesThreadOrder(t *testing.T) {
	client := actionGateway(t, []actionExchange{{command: gatewayPutMergeForward, validate: func(t *testing.T, payload []byte) {
		var request pbmessages.PutMergeForwardMessageRequest
		if err := goproto.Unmarshal(payload, &request); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(request.GetMessageIds(), []string{"om_root", "om_reply_1", "om_reply_2"}) {
			t.Fatalf("message_ids = %v", request.GetMessageIds())
		}
		if !reflect.DeepEqual(request.GetToChatIds(), []string{"oc_target"}) || request.GetType() != pbmessages.PutMergeForwardMessageRequest_MESSAGE {
			t.Fatalf("合并转发请求 = %v", &request)
		}
	}}}, []actionReply{{command: gatewayPutMergeForward, message: &pbmessages.PutMergeForwardMessageResponse{
		Messages: map[string]*pbentities.Message{"oc_target": {Id: goproto.String("om_forwarded")}},
	}}})
	got, err := client.ForwardMessages(context.Background(), []string{"om_root", "om_reply_1", "om_reply_2"}, []string{"oc_target"}, true, "zh-CN")
	if err != nil {
		t.Fatal(err)
	}
	if got["oc_target"] != "om_forwarded" {
		t.Fatalf("转发结果 = %v", got)
	}
}

func TestForwardMessagesRejectsEmptyThread(t *testing.T) {
	client := actionGateway(t, nil, nil)
	if _, err := client.ForwardMessages(context.Background(), nil, []string{"oc_target"}, true, "zh-CN"); err == nil {
		t.Fatal("空线程不得发起转发")
	}
}
