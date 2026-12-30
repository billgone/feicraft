package proto

// 迭代 015 S3（红）：systemEventText 本地化模板、英文回退、缺变量保留与
// 空模板显式占位。夹具按 REA 探针 dump 的真实样本（样本 A/B/C）构造。

import (
	"testing"

	"github.com/billgone/feicraft/internal/model"
	pbentities "github.com/billgone/feicraft/internal/pb/entities/entities"
	goproto "google.golang.org/protobuf/proto"
)

// TestSystemEventTextLocalizedTemplates 三条已实证 typeNum 的中文本地化文本
// 精确断言（设计 §2 模板表；真机复验由主控校准文案）。
func TestSystemEventTextLocalizedTemplates(t *testing.T) {
	cases := []struct {
		name string
		ev   *model.SystemEvent
		want string
	}{
		{"样本 A typeNum=7 邀请", &model.SystemEvent{
			TypeNum:  7,
			Contents: map[string]string{"from_user": "沈志凯", "to_chatters": "王雨蓉"},
			Values: map[string]model.SystemValue{
				"from_user":   {Kind: "CHATTER", IDs: []string{"7532828886712909825"}, Clickable: true},
				"to_chatters": {Kind: "CHATTER", IDs: []string{"7695704667660651522"}, Clickable: true},
			},
		}, "沈志凯 邀请 王雨蓉 加入群组，新成员可查看全部历史消息"},
		{"样本 B typeNum=911 会议开始", &model.SystemEvent{
			TypeNum:  911,
			Contents: map[string]string{},
		}, "会议已开始。新消息将同步至群聊与会中聊天"},
		{"样本 C typeNum=902 会议时长（模板是单空格但本地化优先）", &model.SystemEvent{
			TypeNum:  902,
			Template: " ",
			Contents: map[string]string{"numHour": "0", "numMin": "47", "numSec": "44"},
			Values: map[string]model.SystemValue{
				"numHour": {Kind: "TEXT", Text: "0"},
				"numMin":  {Kind: "TEXT", Text: "47"},
				"numSec":  {Kind: "TEXT", Text: "44"},
			},
		}, "会议已结束，时长 0 小时 47 分 44 秒"},
		// 样本 D（2026-12-26 会话列表真机数据）：typeNum=208 USER_LEAVE_CIRCLE，
		// 服务端模板 "{from_user} left the group."；官方中文端显示中文（同
		// 通用官方文案），Values 为 kind=USER（无 clickable）。
		{"样本 D typeNum=208 退出群聊", &model.SystemEvent{
			TypeNum:  208,
			Template: "{from_user} left the group.",
			Contents: map[string]string{"from_user": "赵延明"},
			Values: map[string]model.SystemValue{
				"from_user": {Kind: "USER", IDs: []string{"7071165534468833284"}},
			},
		}, "赵延明 退出了群聊"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, missing := systemEventText(tc.ev)
			if len(missing) != 0 {
				t.Fatalf("完整样本不应有缺失变量: %v", missing)
			}
			if got != tc.want {
				t.Fatalf("本地化文本 = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestSystemEventTextEnglishFallback 未知 typeNum 回退服务端英文模板 +
// 同规则变量替换（服务端权威回退，需求 §渲染规则）。
func TestSystemEventTextEnglishFallback(t *testing.T) {
	ev := &model.SystemEvent{
		TypeNum:  999,
		Template: "{from_user} pinned this conversation",
		Contents: map[string]string{"from_user": "沈志凯"},
	}
	got, missing := systemEventText(ev)
	if len(missing) != 0 {
		t.Fatalf("变量齐全不应有缺失: %v", missing)
	}
	if got != "沈志凯 pinned this conversation" {
		t.Fatalf("英文回退文本 = %q", got)
	}
}

// TestSystemEventTextValuePriority 变量值优先级 Contents[k] > Values[k].Text：
// 两者并存取 Contents；Contents 缺失时取 Values 的 TEXT 文本。
func TestSystemEventTextValuePriority(t *testing.T) {
	ev := &model.SystemEvent{
		TypeNum:  999,
		Template: "{a} 与 {b}",
		Contents: map[string]string{"a": "甲"},
		Values: map[string]model.SystemValue{
			"a": {Kind: "TEXT", Text: "不应取到的值"},
			"b": {Kind: "TEXT", Text: "乙"},
		},
	}
	got, missing := systemEventText(ev)
	if len(missing) != 0 {
		t.Fatalf("变量均可解析: %v", missing)
	}
	if got != "甲 与 乙" {
		t.Fatalf("值优先级文本 = %q, want %q", got, "甲 与 乙")
	}
}

// TestSystemEventTextMissingVarsKeptAndReported 缺失变量：{var} 原样保留 +
// missingVars 非空（由调用方记 Error，AGENTS.md #19 禁止静默兜底）。
func TestSystemEventTextMissingVarsKeptAndReported(t *testing.T) {
	ev := &model.SystemEvent{
		TypeNum:  7,
		Contents: map[string]string{"from_user": "沈志凯"},
		// to_chatters 在 Contents 与 Values 均缺失。
	}
	got, missing := systemEventText(ev)
	if got != "沈志凯 邀请 {to_chatters} 加入群组，新成员可查看全部历史消息" {
		t.Fatalf("缺失变量应保留 {var} 原样, got %q", got)
	}
	if len(missing) != 1 || missing[0] != "to_chatters" {
		t.Fatalf("missingVars = %v, want [to_chatters]", missing)
	}
}

// TestSystemEventTextEmptyTemplatePlaceholder 未知 typeNum 且模板为空（含
// 纯空白，实证 902 单空格形态）→ 显式占位 "[系统消息 type=<typeNum>]"。
func TestSystemEventTextEmptyTemplatePlaceholder(t *testing.T) {
	cases := []struct {
		name     string
		template string
	}{
		{"模板缺失", ""},
		{"模板单空格", " "},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ev := &model.SystemEvent{TypeNum: 4242, Template: tc.template,
				Contents: map[string]string{"x": "1"}}
			got, missing := systemEventText(ev)
			if got != "[系统消息 type=4242]" {
				t.Fatalf("空模板占位 = %q", got)
			}
			if len(missing) != 0 {
				t.Fatalf("占位不涉变量替换, missing = %v", missing)
			}
		})
	}
}

// TestSystemEventMissingVarsHook 钩子路径：decodeMessageText 的 SYSTEM 分支
// 在缺失变量时必须调用 SystemTemplateVarsMissing（controller 挂 Error 日志）。
func TestSystemEventMissingVarsHook(t *testing.T) {
	prev := SystemTemplateVarsMissing
	called := false
	SystemTemplateVarsMissing = func(template string, missing []string) {
		called = true
		if template != "{from_user} x" || len(missing) != 1 || missing[0] != "from_user" {
			t.Fatalf("钩子参数不符: template=%q missing=%v", template, missing)
		}
	}
	defer func() { SystemTemplateVarsMissing = prev }()
	content := sampleInviteSystemContent()
	content.TypeNum = goproto.Int32(999)
	content.Type = nil
	content.MessageTemplate = goproto.String("{from_user} x")
	content.Contents = map[string]string{}
	content.ContentValues = map[string]*pbentities.SystemContent_ContentValue{}
	content.NewContentValues = map[string]*pbentities.SystemContent_ContentValue{}
	content.SysContentValues = map[string]*pbentities.SystemContent_ContentValue{}
	got, ok, err := MessageFromMessage("om_hook", systemEntityFixture(t, "om_hook", "oc_group", content), false)
	if err != nil || !ok {
		t.Fatalf("MessageFromMessage ok=%v err=%v", ok, err)
	}
	if !called {
		t.Fatal("缺失变量未触发 SystemTemplateVarsMissing 钩子")
	}
	if got.Text != "{from_user} x" {
		t.Fatalf("缺变量文本 = %q", got.Text)
	}
}
