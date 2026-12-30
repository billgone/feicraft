package feishu

import (
	"context"
	"testing"

	"github.com/billgone/feicraft/internal/calendar"
	pbshare "github.com/billgone/feicraft/internal/pb/calendars"
	goproto "google.golang.org/protobuf/proto"
)

func TestCalendarShareCommands(t *testing.T) {
	client := actionGateway(t, []actionExchange{
		{command: 1000082, validate: func(t *testing.T, payload []byte) {
			var request pbshare.ShareCalendarV2Request
			if err := goproto.Unmarshal(payload, &request); err != nil {
				t.Fatal(err)
			}
			if request.GetCalendarId() != "cal_1" || len(request.GetShareMembers()) != 1 || request.GetShareMembers()[0].GetUser().GetUserId() != "ou_2" {
				t.Fatalf("分享请求不符: %+v", &request)
			}
		}},
		{command: 1000081, validate: func(t *testing.T, payload []byte) {
			var request pbshare.GetCalendarShareInfoRequest
			if err := goproto.Unmarshal(payload, &request); err != nil {
				t.Fatal(err)
			}
			if request.GetCalendarId() != "cal_1" {
				t.Fatalf("分享信息日历 ID = %q", request.GetCalendarId())
			}
		}},
	}, []actionReply{
		{command: 1000082, message: &pbshare.ShareCalendarV2Response{}},
		{command: 1000081, message: &pbshare.GetCalendarShareInfoResponse{Summary: goproto.String("工作"), ShareUrl: goproto.String("https://calendar.feishu.cn/share/1"), SubscriberNum: goproto.Int32(3)}},
	})
	if err := client.ShareCalendar(context.Background(), "cal_1", []calendar.CalendarShareMember{{ID: "ou_2", Kind: "USER", AccessRole: "READER"}}); err != nil {
		t.Fatal(err)
	}
	info, err := client.CalendarShareInfo(context.Background(), "cal_1")
	if err != nil {
		t.Fatal(err)
	}
	if info.Summary != "工作" || info.ShareURL != "https://calendar.feishu.cn/share/1" || info.SubscriberCount != 3 {
		t.Fatalf("分享信息不符: %+v", info)
	}
}

func TestCalendarShareRejectsUnknownRole(t *testing.T) {
	client := actionGateway(t, nil, nil)
	if err := client.ShareCalendar(context.Background(), "cal_1", []calendar.CalendarShareMember{{ID: "ou_2", Kind: "USER", AccessRole: "BAD"}}); err == nil {
		t.Fatal("expected invalid role error")
	}
}
