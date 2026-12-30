package feishu

import (
	"context"
	"testing"

	pbchatters "github.com/billgone/feicraft/internal/pb/chatters"
	pbentities "github.com/billgone/feicraft/internal/pb/entities/entities"
	goproto "google.golang.org/protobuf/proto"
)

// 迭代 014 M1：cmd 46 资料投影扩展（Alias/Email/EnterpriseEmail/Description/
// LeaderName）。直属上级取 Department[].DeptLeaders[] 中直属（LeaderType 判
// 定）且内嵌 Leader 的姓名。
func TestPullChattersByIdsProjectsProfileCardFields(t *testing.T) {
	client := actionGateway(t, []actionExchange{{command: 46, validate: func(*testing.T, []byte) {}}}, []actionReply{{command: 46, message: &pbchatters.PullChattersByIdsResponse{Chatters: map[string]*pbentities.Chatter{
		"ou_full": {Id: goproto.String("ou_full"), Name: goproto.String("余强"),
			Alias:           goproto.String("yuqiang"),
			AnotherName:     goproto.String("阿强"),
			DisplayName:     &pbentities.I18NVal{DefaultVal: goproto.String("余强强"), I18NVals: map[string]string{"zh_cn": "余强(京)"}},
			Email:           goproto.String("yuqiang@example.com"),
			EnterpriseEmail: goproto.String("yuqiang@corp.example.com"),
			Description:     goproto.String("平台研发"),
			Department: []*pbentities.Department{{Id: goproto.String("dept"), Name: goproto.String("研发"), DeptLeaders: []*pbentities.DepartmentLeader{{
				LeaderType: pbentities.LeaderType_MainLeader.Enum(), LeaderID: goproto.Int64(7),
				Leader: &pbentities.Chatter{Id: goproto.String("ou_leader"), Name: goproto.String("王总监")},
			}}}},
		},
		"ou_noemail": {Id: goproto.String("ou_noemail"), Name: goproto.String("无名"),
			Department: []*pbentities.Department{{Id: goproto.String("dept2"), DeptLeaders: []*pbentities.DepartmentLeader{{
				// 有直属记录但无内嵌 Leader：LeaderName 必须留空。
				LeaderType: pbentities.LeaderType_MainLeader.Enum(), LeaderID: goproto.Int64(8),
			}}}},
		},
	}}}})
	profiles, err := client.PullChattersByIds(context.Background(), []string{"ou_full", "ou_noemail"})
	if err != nil {
		t.Fatal(err)
	}
	if len(profiles) != 2 {
		t.Fatalf("资料数量 = %d, want 2", len(profiles))
	}
	full := profiles[0]
	if full.Alias != "yuqiang" || full.AnotherName != "阿强" || full.LocalizedName != "余强(京)" || full.Email != "yuqiang@example.com" ||
		full.EnterpriseEmail != "yuqiang@corp.example.com" || full.Description != "平台研发" {
		t.Fatalf("资料卡字段投影缺失: %+v", full)
	}
	if full.LeaderName != "王总监" {
		t.Fatalf("直属上级姓名 = %q, want %q", full.LeaderName, "王总监")
	}
	// 无内嵌 Leader：直属上级留空（协议明确可为空，不算静默兜底）。
	if profiles[1].LeaderName != "" {
		t.Fatalf("无内嵌 Leader 时直属上级应留空: %q", profiles[1].LeaderName)
	}
}

// TestProfilePreferredNamePriority 钉住官方显示名优先级（messenger.asar
// getDisplayName：alias → nameWithAnotherName → localizedName；组合规则
// 模块 864441：alias 非空直接 alias，否则 name(anotherName)）。
func TestProfilePreferredNamePriority(t *testing.T) {
	cases := []struct {
		name    string
		profile Profile
		want    string
	}{
		{"alias 优先", Profile{Name: "于先生", Alias: "于禹洋"}, "于禹洋"},
		{"alias 优先于 anotherName", Profile{Name: "于先生", Alias: "于禹洋", AnotherName: "阿宇"}, "于禹洋"},
		{"无 alias 组合 name(anotherName)", Profile{Name: "于先生", AnotherName: "于禹洋"}, "于先生(于禹洋)"},
		{"无 alias/anotherName 取 localizedName", Profile{Name: "于先生", LocalizedName: "于禹洋"}, "于禹洋"},
		{"localizedName 优先于 name", Profile{Name: "季老师", LocalizedName: "季明"}, "季明"},
		{"仅 anotherName", Profile{AnotherName: "于禹洋"}, "于禹洋"},
		{"仅 name", Profile{Name: "于先生"}, "于先生"},
		{"空白回退空串", Profile{}, ""},
	}
	for _, tc := range cases {
		if got := tc.profile.PreferredName(); got != tc.want {
			t.Errorf("%s: PreferredName = %q，want %q", tc.name, got, tc.want)
		}
	}
}

// TestChatterLocalizedNameAcceptsRealServerLocaleKeys 钉住真机 cmd 46
// 响应里的 I18NVal key 是小写下划线（zh_cn/en_us/ja_jp，见 2026-12-26 诊断
// 日志：name=于先生, default_val=于先生, zh_cn=于禹洋），并兼容 zh-CN/zh_CN
// 与缺失时回退 default_val。
func TestChatterLocalizedNameAcceptsRealServerLocaleKeys(t *testing.T) {
	cases := []struct {
		name string
		dn   *pbentities.I18NVal
		want string
	}{
		{"真实 zh_cn", &pbentities.I18NVal{DefaultVal: goproto.String("于先生"), I18NVals: map[string]string{"en_us": "", "ja_jp": "", "zh_cn": "于禹洋"}}, "于禹洋"},
		{"带连字符 zh-CN", &pbentities.I18NVal{I18NVals: map[string]string{"zh-CN": "余强(京)"}}, "余强(京)"},
		{"下划线 zh_CN", &pbentities.I18NVal{I18NVals: map[string]string{"zh_CN": "余强(沪)"}}, "余强(沪)"},
		{"缺失回落 default_val", &pbentities.I18NVal{DefaultVal: goproto.String("余强强")}, "余强强"},
		{"nil display_name", nil, ""},
	}
	for _, tc := range cases {
		got := chatterLocalizedName(&pbentities.Chatter{DisplayName: tc.dn})
		if got != tc.want {
			t.Errorf("%s: chatterLocalizedName = %q，want %q", tc.name, got, tc.want)
		}
	}
}
