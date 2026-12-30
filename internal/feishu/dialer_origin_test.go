package feishu

// 迭代 021 缺陷钉住（铁律）：New 在 nil Dialer 时先赋 defaultDialer{}（无
// Origin），后续 origin 感知赋值不可达，生产默认握手 Origin 为空。修复前
// 本测试必须红灯。

import (
	"testing"

	"github.com/billgone/feicraft/internal/auth"
)

func TestNewDefaultDialerCarriesRegionOrigin(t *testing.T) {
	lark, err := auth.RegionByName("lark")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name   string
		region auth.Region
		want   string
	}{
		{name: "默认区域", region: auth.Region{}, want: "https://open-dev.feishu.cn"},
		{name: "Lark 区域", region: lark, want: "https://open-dev.larksuite.com"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client, err := New(Options{Session: testSession(), Tickets: fakeTickets{}, Region: tc.region})
			if err != nil {
				t.Fatal(err)
			}
			dialer, ok := client.dial.(defaultDialer)
			if !ok {
				t.Fatalf("默认 dialer 类型错误: %T", client.dial)
			}
			if dialer.origin != tc.want {
				t.Fatalf("默认 dialer Origin = %q, want %q（缺 Origin 会使官方网关拒绝握手）", dialer.origin, tc.want)
			}
		})
	}
}
