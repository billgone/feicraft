package proto

// 迭代 015 S1（红）：SystemContent 九字段全投影。夹具按 REA 探针 dump 的
// 真实样本构造（真实协议形态铁律，testing.md §3.1 第 5 条）：样本 A 为
// typeNum=7 邀请事件，三 values 同构并存、event 与 item_actions 为空。

import (
	"testing"

	"github.com/billgone/feicraft/internal/model"
	pbentities "github.com/billgone/feicraft/internal/pb/entities/entities"
	goproto "google.golang.org/protobuf/proto"
)

// sampleInviteSystemContent 样本 A（typeNum=7 邀请）的 SystemContent 生成
// 夹具：九字段按探针 dump 实证形态填充。
func sampleInviteSystemContent() *pbentities.SystemContent {
	values := func() map[string]*pbentities.SystemContent_ContentValue {
		return map[string]*pbentities.SystemContent_ContentValue{
			"from_user": {
				Type:        pbentities.SystemContent_CHATTER.Enum(),
				Ids:         []string{"7532828886712909825"},
				IsClickable: goproto.Bool(true),
			},
			"to_chatters": {
				Type:        pbentities.SystemContent_CHATTER.Enum(),
				Ids:         []string{"7695704667660651522"},
				IsClickable: goproto.Bool(true),
			},
		}
	}
	return &pbentities.SystemContent{
		MessageTemplate: goproto.String("{from_user} invited {to_chatters} to the group. New members can view all chat history."),
		Contents:        map[string]string{"from_user": "沈志凯", "to_chatters": "王雨蓉"},
		Type:            pbentities.SystemContent_USER_INVITE_OTHERS_JOIN.Enum(),
		TypeNum:         goproto.Int32(7),
		ContentValues:   values(),
		NewContentValues: values(),
		SysContentValues: values(),
		ItemActions:      map[int32]*pbentities.SystemMessageItemAction{},
	}
}

// sampleMeetingStartSystemContent 样本 B（typeNum=911 会议开始）：模板有值、
// contents 与三 values 全空、event 空。
func sampleMeetingStartSystemContent() *pbentities.SystemContent {
	return &pbentities.SystemContent{
		MessageTemplate:  goproto.String("Meeting has started. New messages will be synced in the group chat and in-meeting chat."),
		Contents:         map[string]string{},
		Type:             pbentities.SystemContent_VC_MEETING_START_NOTIFY_CHAT.Enum(),
		TypeNum:          goproto.Int32(911),
		ContentValues:    map[string]*pbentities.SystemContent_ContentValue{},
		NewContentValues: map[string]*pbentities.SystemContent_ContentValue{},
		SysContentValues: map[string]*pbentities.SystemContent_ContentValue{},
		ItemActions:      map[int32]*pbentities.SystemMessageItemAction{},
	}
}

// sampleMeetingDurationSystemContent 样本 C（typeNum=902 会议时长）：模板为
// 单个空格（不可用），contents 为纯文本数字变量，values 为 TEXT 型。
func sampleMeetingDurationSystemContent() *pbentities.SystemContent {
	values := map[string]*pbentities.SystemContent_ContentValue{
		"numHour": {Type: pbentities.SystemContent_TEXT.Enum(), Text: goproto.String("0"), IsClickable: goproto.Bool(false)},
		"numMin":  {Type: pbentities.SystemContent_TEXT.Enum(), Text: goproto.String("47")},
		"numSec":  {Type: pbentities.SystemContent_TEXT.Enum(), Text: goproto.String("44")},
	}
	return &pbentities.SystemContent{
		MessageTemplate:  goproto.String(" "),
		Contents:         map[string]string{"numHour": "0", "numMin": "47", "numSec": "44"},
		Type:             pbentities.SystemContent_VC_MEETING_END_NOTIFY_DURATION.Enum(),
		TypeNum:          goproto.Int32(902),
		ContentValues:    values,
		NewContentValues: values,
		SysContentValues: values,
		ItemActions:      map[int32]*pbentities.SystemMessageItemAction{},
	}
}

// systemEntityFixture 用生成 SystemContent 构造一条 SYSTEM 消息实体（真实
// 协议形态：content 为序列化字节）。
func systemEntityFixture(t *testing.T, id, chatID string, content *pbentities.SystemContent) *pbentities.Message {
	t.Helper()
	b, err := goproto.Marshal(content)
	if err != nil {
		t.Fatal(err)
	}
	return &pbentities.Message{
		Id:       goproto.String(id),
		Type:     pbentities.Message_SYSTEM.Enum(),
		FromId:   goproto.String("ou_system"),
		Content:  b,
		ChatId:   goproto.String(chatID),
		ChatType: pbentities.Message_GROUP.Enum(),
	}
}

// TestMessageFromMessageProjectsSystemEventNineFields 样本 A 九字段全投影断言：
// Template/Type/TypeNum/Contents/Event/Values（三 values 合并视图）/
// Actions，且 Kind=system（居中行判别器）。
func TestMessageFromMessageProjectsSystemEventNineFields(t *testing.T) {
	got, ok, err := MessageFromMessage("om_sys_a", systemEntityFixture(t, "om_sys_a", "oc_group", sampleInviteSystemContent()), false)
	if err != nil || !ok {
		t.Fatalf("MessageFromMessage ok=%v err=%v", ok, err)
	}
	if got.Kind != model.MessageKindSystem {
		t.Fatalf("SYSTEM 消息 Kind = %q, want %q", got.Kind, model.MessageKindSystem)
	}
	ev := got.SystemEvent
	if ev == nil {
		t.Fatal("SystemEvent 未投影")
	}
	if ev.Template != "{from_user} invited {to_chatters} to the group. New members can view all chat history." {
		t.Fatalf("Template 投影 = %q", ev.Template)
	}
	if ev.Type != "USER_INVITE_OTHERS_JOIN" {
		t.Fatalf("Type 投影 = %q, want USER_INVITE_OTHERS_JOIN", ev.Type)
	}
	if ev.TypeNum != 7 {
		t.Fatalf("TypeNum 投影 = %d, want 7", ev.TypeNum)
	}
	if ev.Contents["from_user"] != "沈志凯" || ev.Contents["to_chatters"] != "王雨蓉" {
		t.Fatalf("Contents 投影 = %v", ev.Contents)
	}
	if len(ev.Event) != 0 {
		t.Fatalf("样本 A 的 event 为空，投影 = %v", ev.Event)
	}
	if len(ev.Actions) != 0 {
		t.Fatalf("样本 A 的 item_actions 为空 map，投影 = %v", ev.Actions)
	}
	// Values 合并视图：CHATTER 型携带 ids 与 is_clickable（to_chatters 的
	// ids 是被邀请人 chatter id，实证样本）。
	if len(ev.Values) != 2 {
		t.Fatalf("Values 投影键数 = %d, want 2: %v", len(ev.Values), ev.Values)
	}
	from := ev.Values["from_user"]
	if from.Kind != "CHATTER" || !from.Clickable || len(from.IDs) != 1 || from.IDs[0] != "7532828886712909825" {
		t.Fatalf("from_user 值投影 = %+v", from)
	}
	to := ev.Values["to_chatters"]
	if to.Kind != "CHATTER" || !to.Clickable || len(to.IDs) != 1 || to.IDs[0] != "7695704667660651522" {
		t.Fatalf("to_chatters 值投影 = %+v", to)
	}
}

// TestMessageFromMessageProjectsSystemEventTextValues 样本 C 的 TEXT 型值投影
// （无 ids、is_clickable=false）与空模板透传。
func TestMessageFromMessageProjectsSystemEventTextValues(t *testing.T) {
	got, ok, err := MessageFromMessage("om_sys_c", systemEntityFixture(t, "om_sys_c", "oc_group", sampleMeetingDurationSystemContent()), false)
	if err != nil || !ok {
		t.Fatalf("MessageFromMessage ok=%v err=%v", ok, err)
	}
	ev := got.SystemEvent
	if ev == nil {
		t.Fatal("SystemEvent 未投影")
	}
	if ev.TypeNum != 902 || ev.Type != "VC_MEETING_END_NOTIFY_DURATION" {
		t.Fatalf("类型投影 = %q/%d", ev.Type, ev.TypeNum)
	}
	if ev.Template != " " {
		t.Fatalf("空格模板必须原样透传（不丢信息），投影 = %q", ev.Template)
	}
	hour := ev.Values["numHour"]
	if hour.Kind != "TEXT" || hour.Text != "0" || hour.Clickable || len(hour.IDs) != 0 {
		t.Fatalf("numHour 值投影 = %+v", hour)
	}
	if ev.Values["numMin"].Text != "47" || ev.Values["numSec"].Text != "44" {
		t.Fatalf("TEXT 值投影 = %v", ev.Values)
	}
}

// TestDecodeSystemEventValuesMergePriority 三 values 合并优先级（设计 §1）：
// new_content_values 非空取它，否则 content_values，否则 sys_content_values。
// 夹具让三层携带可区分的标记文本，按层逐层剥夺断言取值。
func TestDecodeSystemEventValuesMergePriority(t *testing.T) {
	layered := func(newVal, contentVal, sysVal string) *pbentities.SystemContent {
		mk := func(text string) map[string]*pbentities.SystemContent_ContentValue {
			if text == "" {
				return map[string]*pbentities.SystemContent_ContentValue{}
			}
			return map[string]*pbentities.SystemContent_ContentValue{
				"from_user": {Type: pbentities.SystemContent_TEXT.Enum(), Text: goproto.String(text)},
			}
		}
		return &pbentities.SystemContent{
			MessageTemplate:  goproto.String("{from_user}"),
			Contents:         map[string]string{"from_user": "无关"},
			Type:             pbentities.SystemContent_USER_INVITE_OTHERS_JOIN.Enum(),
			TypeNum:          goproto.Int32(7),
			NewContentValues: mk(newVal),
			ContentValues:    mk(contentVal),
			SysContentValues: mk(sysVal),
		}
	}
	cases := []struct {
		name                        string
		newVal, contentVal, sysVal  string
		want                        string
	}{
		{"三层并存取 new_content_values", "新层", "内容层", "系统层", "新层"},
		{"new 空取 content_values", "", "内容层", "系统层", "内容层"},
		{"仅 sys_content_values", "", "", "系统层", "系统层"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok, err := MessageFromMessage("om_merge", systemEntityFixture(t, "om_merge", "oc_group", layered(tc.newVal, tc.contentVal, tc.sysVal)), false)
			if err != nil || !ok {
				t.Fatalf("MessageFromMessage ok=%v err=%v", ok, err)
			}
			if got.SystemEvent == nil {
				t.Fatal("SystemEvent 未投影")
			}
			if got.SystemEvent.Values["from_user"].Text != tc.want {
				t.Fatalf("合并取值 = %+v, want %q", got.SystemEvent.Values["from_user"], tc.want)
			}
		})
	}
}

// TestDecodeSystemEventProjectsEventAndItemActions event 与 item_actions 的
// 非空透传投影（样本为空，字段真实存在；语义未知不解释，只保证不丢）：
// event 记原始字节，item_actions 记 oneof 分支名与原始字节。
func TestDecodeSystemEventProjectsEventAndItemActions(t *testing.T) {
	action := &pbentities.SystemMessageItemAction{
		Action: &pbentities.SystemMessageItemAction_InviteAtChatters_{
			InviteAtChatters: &pbentities.SystemMessageItemAction_InviteAtChatters{AtChatterIds: []int64{42}},
		},
	}
	content := sampleInviteSystemContent()
	content.Event = []byte{0x01, 0x02, 0x03}
	content.ItemActions = map[int32]*pbentities.SystemMessageItemAction{5: action}
	got, ok, err := MessageFromMessage("om_sys_evt", systemEntityFixture(t, "om_sys_evt", "oc_group", content), false)
	if err != nil || !ok {
		t.Fatalf("MessageFromMessage ok=%v err=%v", ok, err)
	}
	ev := got.SystemEvent
	if ev == nil {
		t.Fatal("SystemEvent 未投影")
	}
	if string(ev.Event) != "\x01\x02\x03" {
		t.Fatalf("event 字节透传 = %v", ev.Event)
	}
	act, ok := ev.Actions[5]
	if !ok {
		t.Fatalf("item_actions 键 5 未投影: %v", ev.Actions)
	}
	if act.Kind != "invite_at_chatters" {
		t.Fatalf("item_action 分支名投影 = %q", act.Kind)
	}
	if len(act.Raw) == 0 {
		t.Fatal("item_action 原始字节未保留")
	}
}

// TestMessageFromMessageSystemDecodeFailsToPlaceholder 坏形 SystemContent 维持
// 既有占位回退（占位路径二次解包失败不阻断整条推送，wire.go 既有契约），
// 此时 SystemEvent 为空、Kind 仍为 system。
func TestMessageFromMessageSystemDecodeFailsToPlaceholder(t *testing.T) {
	m := &pbentities.Message{
		Id:       goproto.String("om_sys_bad"),
		Type:     pbentities.Message_SYSTEM.Enum(),
		FromId:   goproto.String("ou_system"),
		Content:  []byte{0x0a, 0xff},
		ChatId:   goproto.String("oc_group"),
		ChatType: pbentities.Message_GROUP.Enum(),
	}
	got, ok, err := MessageFromMessage("om_sys_bad", m, false)
	if err != nil || !ok {
		t.Fatalf("MessageFromMessage ok=%v err=%v", ok, err)
	}
	if got.SystemEvent != nil {
		t.Fatalf("坏形内容不应投影 SystemEvent: %+v", got.SystemEvent)
	}
	if got.Text != placeholderSystem {
		t.Fatalf("坏形内容应回退占位 %q, got %q", placeholderSystem, got.Text)
	}
}
