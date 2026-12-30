package proto

// 迭代 015 S5（红）：SYSTEM 消息 CHATTER 可点击变量 → model.Mention 投影。
// 规则（设计 §3）：按生效模板（本地化优先，否则英文回退）中 {var} 出现
// 顺序生成；仅 CHATTER 且 is_clickable=true 且值可得的变量生成（UserID 取
// ids[0]，Text 为变量显示文本，无 "@" 前缀）；TEXT 变量与缺失变量不生成。

import (
	"testing"

	"github.com/billgone/feicraft/internal/model"
	pbentities "github.com/billgone/feicraft/internal/pb/entities/entities"
	goproto "google.golang.org/protobuf/proto"
)

// TestMessageFromMessageSystemChatterMentions 样本 A：本地化模板两个 CHATTER
// 变量按出现顺序生成 Mentions（from_user 在前、to_chatters 在后，UserID 取
// 各自 chatter ids[0]）。
func TestMessageFromMessageSystemChatterMentions(t *testing.T) {
	got, ok, err := MessageFromMessage("om_sys_m", systemEntityFixture(t, "om_sys_m", "oc_group", sampleInviteSystemContent()), false)
	if err != nil || !ok {
		t.Fatalf("MessageFromMessage ok=%v err=%v", ok, err)
	}
	if len(got.Mentions) != 2 {
		t.Fatalf("样本 A 应生成 2 个 Mention: %+v", got.Mentions)
	}
	if got.Mentions[0].UserID != "7532828886712909825" || got.Mentions[0].Text != "沈志凯" {
		t.Fatalf("from_user Mention = %+v", got.Mentions[0])
	}
	if got.Mentions[1].UserID != "7695704667660651522" || got.Mentions[1].Text != "王雨蓉" {
		t.Fatalf("to_chatters Mention = %+v", got.Mentions[1])
	}
	// 正文与提及可按序分段（渲染层 splitMentionSegments 契约）：正文以
	// 提及开头——[沈志凯] + " 邀请 " + [王雨蓉] + " 加入群组…" 共 4 段。
	if seg := splitCheck(got.Text, got.Mentions); seg != 4 {
		t.Fatalf("正文分段数 = %d, want 4（提及、文本、提及、文本）", seg)
	}
}

// splitCheck 复用渲染层同构逻辑验证提及文本可按序在正文定位（段计数）。
func splitCheck(text string, mentions []model.Mention) int {
	cursor, count := 0, 0
	for _, mention := range mentions {
		idx := indexOf(text[cursor:], mention.Text)
		if idx < 0 {
			return -1
		}
		if idx > 0 {
			count++
		}
		count++
		cursor += idx + len(mention.Text)
	}
	if cursor < len(text) {
		count++
	}
	return count
}

func indexOf(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}

// TestMessageFromMessageSystemTextValuesNoMentions 样本 C：TEXT 型变量不生成
// Mention；样本 B 无变量同样无 Mention。
func TestMessageFromMessageSystemTextValuesNoMentions(t *testing.T) {
	for name, content := range map[string]*pbentities.SystemContent{
		"样本 C TEXT 变量": sampleMeetingDurationSystemContent(),
		"样本 B 无变量":     sampleMeetingStartSystemContent(),
	} {
		t.Run(name, func(t *testing.T) {
			got, ok, err := MessageFromMessage("om_sys_t", systemEntityFixture(t, "om_sys_t", "oc_group", content), false)
			if err != nil || !ok {
				t.Fatalf("MessageFromMessage ok=%v err=%v", ok, err)
			}
			if len(got.Mentions) != 0 {
				t.Fatalf("TEXT/无变量样本不应生成 Mention: %+v", got.Mentions)
			}
		})
	}
}

// TestMessageFromMessageSystemUnclickableChatterNoMention CHATTER 但
// is_clickable=false 的变量不生成 Mention（协议字段决定可点性，非猜测）。
func TestMessageFromMessageSystemUnclickableChatterNoMention(t *testing.T) {
	content := sampleInviteSystemContent()
	content.NewContentValues["to_chatters"].IsClickable = goproto.Bool(false)
	got, ok, err := MessageFromMessage("om_sys_nc", systemEntityFixture(t, "om_sys_nc", "oc_group", content), false)
	if err != nil || !ok {
		t.Fatalf("MessageFromMessage ok=%v err=%v", ok, err)
	}
	if len(got.Mentions) != 1 || got.Mentions[0].UserID != "7532828886712909825" {
		t.Fatalf("仅不可点的 to_chatters 应被剔除: %+v", got.Mentions)
	}
}

// TestMessageFromMessageSystemEnglishFallbackMentions 未知 typeNum 走英文回退
// 模板时，其 CHATTER 可点击变量同样生成 Mention（回退文本也可点）。
func TestMessageFromMessageSystemEnglishFallbackMentions(t *testing.T) {
	content := &pbentities.SystemContent{
		MessageTemplate: goproto.String("{from_user} pinned this conversation"),
		Contents:        map[string]string{"from_user": "沈志凯"},
		TypeNum:         goproto.Int32(999),
		ContentValues: map[string]*pbentities.SystemContent_ContentValue{
			"from_user": {Type: pbentities.SystemContent_CHATTER.Enum(), Ids: []string{"7532828886712909825"}, IsClickable: goproto.Bool(true)},
		},
		ItemActions: map[int32]*pbentities.SystemMessageItemAction{},
	}
	got, ok, err := MessageFromMessage("om_sys_fb", systemEntityFixture(t, "om_sys_fb", "oc_group", content), false)
	if err != nil || !ok {
		t.Fatalf("MessageFromMessage ok=%v err=%v", ok, err)
	}
	if got.Text != "沈志凯 pinned this conversation" {
		t.Fatalf("英文回退文本 = %q", got.Text)
	}
	if len(got.Mentions) != 1 || got.Mentions[0].UserID != "7532828886712909825" || got.Mentions[0].Text != "沈志凯" {
		t.Fatalf("回退模板 Mention = %+v", got.Mentions)
	}
}

// TestMessageFromMessageSystemMissingVarNoMention 值缺失（Contents 与 Values
// 均无）的变量保留 {var} 原样，且不生成空 Mention。
func TestMessageFromMessageSystemMissingVarNoMention(t *testing.T) {
	content := sampleInviteSystemContent()
	delete(content.Contents, "to_chatters")
	delete(content.NewContentValues, "to_chatters")
	delete(content.ContentValues, "to_chatters")
	delete(content.SysContentValues, "to_chatters")
	got, ok, err := MessageFromMessage("om_sys_mv", systemEntityFixture(t, "om_sys_mv", "oc_group", content), false)
	if err != nil || !ok {
		t.Fatalf("MessageFromMessage ok=%v err=%v", ok, err)
	}
	if got.Text != "沈志凯 邀请 {to_chatters} 加入群组，新成员可查看全部历史消息" {
		t.Fatalf("缺变量文本 = %q", got.Text)
	}
	if len(got.Mentions) != 1 {
		t.Fatalf("缺失变量不应生成 Mention: %+v", got.Mentions)
	}
}
