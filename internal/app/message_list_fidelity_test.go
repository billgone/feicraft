package app

import (
	"testing"
	"time"

	coremodel "github.com/billgone/feicraft/internal/model"

	"github.com/egoist/mygo/ui"
)

// iter-009 M1：消息流行本地派生的保真度 UT（AC-6 P2P 无名字标签、
// AC-7 相对日期分隔）。派生函数为纯函数，时钟注入固定值保证确定性。

var fidelityNow = time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC) // 星期六

// TestBuildDisplayRowsP2PSuppressesSenderHeaders 验证 #11（AC-6）：P2P 会话
// 对方消息行不渲染名字标签（官方"头像+气泡"），组首与跨发送者行全部
// header=false。
func TestBuildDisplayRowsP2PSuppressesSenderHeaders(t *testing.T) {
	messages := []coremodel.Message{
		{ID: "om_p1", SenderID: "ou_a", SenderName: "陆超", ChatType: coremodel.ChatTypeP2P, Text: "收到", CreatedAt: fidelityNow.Add(-time.Hour)},
		{ID: "om_p2", SenderID: "ou_a", SenderName: "陆超", ChatType: coremodel.ChatTypeP2P, Text: "再看一眼", CreatedAt: fidelityNow.Add(-30 * time.Minute)},
		{ID: "om_p3", SenderID: "ou_b", SenderName: "王五", ChatType: coremodel.ChatTypeP2P, Text: "我也说一句", CreatedAt: fidelityNow.Add(-time.Minute)},
	}
	rows := buildDisplayRows(messages, "ou_me", fidelityNow)
	for _, row := range rows {
		if row.separator {
			continue
		}
		if row.header {
			t.Fatalf("P2P 会话对方消息不应显示名字标签: %+v (sender=%q)", row, messages[row.index].SenderName)
		}
	}
	// 组首条头像保留（官方"头像+气泡"）；连续消息沿用既有分组占位。
	for _, row := range rows {
		if row.separator {
			continue
		}
		if messages[row.index].ID == "om_p1" && !row.avatar {
			t.Fatalf("P2P 组首条应保留头像: %+v", row)
		}
	}
}

// TestBuildDisplayRowsGroupChatKeepsSenderHeaders 验证 #11 的群聊不回退
// （AC-6 后半）：群聊组首条仍显示发送者名，连续消息与自己消息不显示。
func TestBuildDisplayRowsGroupChatKeepsSenderHeaders(t *testing.T) {
	// g1/g2 相差 1 分钟（官方 ≤5 分钟合并窗口内，同一组）；g3 与 g2 相差
	// 2 小时（新组）；超时分组的边界由 TestBuildDisplayRowsOfficialMergeRules 钉住。
	messages := []coremodel.Message{
		{ID: "om_g1", SenderID: "ou_a", SenderName: "张三", ChatType: coremodel.ChatTypeGroup, Text: "早上好", CreatedAt: fidelityNow.Add(-3 * time.Hour)},
		{ID: "om_g2", SenderID: "ou_a", SenderName: "张三", ChatType: coremodel.ChatTypeGroup, Text: "吃了吗", CreatedAt: fidelityNow.Add(-3*time.Hour + time.Minute)},
		{ID: "om_g3", SenderID: "ou_b", SenderName: "李四", ChatType: coremodel.ChatTypeGroup, Text: "吃饭去", CreatedAt: fidelityNow.Add(-time.Hour)},
		{ID: "om_g4", SenderID: "ou_me", ChatType: coremodel.ChatTypeGroup, Text: "好的", CreatedAt: fidelityNow.Add(-30 * time.Minute)},
	}
	rows := buildDisplayRows(messages, "ou_me", fidelityNow)
	var headers []string
	for _, row := range rows {
		if row.separator {
			continue
		}
		if row.header {
			headers = append(headers, messages[row.index].SenderName)
		}
	}
	// 组首条：张三(g1)、李四(g3)；张三 g2 连续消息与自己 g4 不显示名字。
	if len(headers) != 2 || headers[0] != "张三" || headers[1] != "李四" {
		t.Fatalf("群聊发送者名字标记错误: %v", headers)
	}
}

// TestMessageListP2PHidesSenderNameText 验证 #11（AC-6）的渲染形态：P2P
// 流不渲染独立名字 Text 节点（头像+气泡），无障碍标签仍保留发送者前缀。
func TestMessageListP2PHidesSenderNameText(t *testing.T) {
	messages := []coremodel.Message{
		{ID: "om_p", SenderID: "ou_a", SenderName: "陆超", ChatType: coremodel.ChatTypeP2P, Text: "收到", CreatedAt: fidelityNow},
	}
	state := messageListState{chatID: "oc_1", selfID: "ou_me", Now: func() time.Time { return fidelityNow }}
	tester := ui.NewTesterWith(func(c *ui.Context) { state.view(c, messages, "暂无消息") }, 660, 480,
		ui.TesterOptions{Now: fidelityNow, Preferences: ui.Preferences{ReduceMotion: true}})
	tester.UseScreenReader()
	tester.Frame()
	if got := countExactText(tester.Texts(), "陆超"); got != 0 {
		t.Fatalf("P2P 对方消息不应渲染独立名字节点（官方头像+气泡）: %d 个: %v", got, tester.Texts())
	}
	if !tester.HasText("陆超: 收到") {
		t.Fatalf("P2P 无障碍标签应保留发送者前缀: %v", tester.Texts())
	}
}

// TestMessageListRelativeDateTextTiers 验证 #12（AC-7）：消息流日期分隔
// 四级相对词，注入时钟、本地日历日判定（非 24h 差值近似）。
func TestMessageListRelativeDateTextTiers(t *testing.T) {
	cases := []struct {
		name string
		now  time.Time
		at   time.Time
		want string
	}{
		{"今天", fidelityNow, time.Date(2026, 12, 19, 8, 0, 0, 0, time.UTC), "今天"},
		{"昨天", fidelityNow, time.Date(2026, 12, 18, 23, 0, 0, 0, time.UTC), "昨天"},
		{"三天前同一自然周", fidelityNow, time.Date(2026, 12, 16, 9, 0, 0, 0, time.UTC), "星期三"},
		{"六天前跨自然周", fidelityNow, time.Date(2026, 12, 13, 9, 0, 0, 0, time.UTC), "12月13日"},
		{"十天前", fidelityNow, time.Date(2026, 12, 9, 9, 0, 0, 0, time.UTC), "12月9日"},
		{"跨年走绝对日期", time.Date(2027, 1, 1, 10, 0, 0, 0, time.UTC), time.Date(2026, 12, 30, 9, 0, 0, 0, time.UTC), "2026年12月30日"},
		{"跨天边界23时59分59秒", time.Date(2026, 12, 19, 0, 0, 1, 0, time.UTC), time.Date(2026, 12, 18, 23, 59, 59, 0, time.UTC), "昨天"},
		{"零值时间", fidelityNow, time.Time{}, ""},
	}
	for _, tc := range cases {
		if got := messageListRelativeDateText(tc.at, tc.now); got != tc.want {
			t.Fatalf("%s: messageListRelativeDateText = %q，want %q", tc.name, got, tc.want)
		}
	}
}

// TestBuildDisplayRowsEmitsRelativeSeparators 验证 #12（AC-7）行级派生：
// 跨日才产生分隔，文案取注入时钟的相对词（今天/昨天/星期X）。
func TestBuildDisplayRowsEmitsRelativeSeparators(t *testing.T) {
	messages := []coremodel.Message{
		{ID: "om_r1", SenderID: "ou_a", SenderName: "张三", Text: "周三的话", CreatedAt: time.Date(2026, 12, 16, 9, 0, 0, 0, time.UTC)},
		{ID: "om_r2", SenderID: "ou_a", SenderName: "张三", Text: "周五的话", CreatedAt: time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)},
		{ID: "om_r3", SenderID: "ou_b", SenderName: "李四", Text: "周六的话", CreatedAt: time.Date(2026, 12, 19, 9, 0, 0, 0, time.UTC)},
	}
	rows := buildDisplayRows(messages, "ou_me", fidelityNow)
	var separators []string
	for _, row := range rows {
		if row.separator {
			separators = append(separators, row.dateText)
		}
	}
	if len(separators) != 3 || separators[0] != "星期三" || separators[1] != "昨天" || separators[2] != "今天" {
		t.Fatalf("相对日期分隔行错误: %v", separators)
	}
}

// TestMessageListLabelsRebuildOnDayRollover 验证 #12 的缓存配套：内容未变
// 但注入时钟跨入新的本地日历日时，相对日期分隔（今天→昨天）必须重建缓存。
func TestMessageListLabelsRebuildOnDayRollover(t *testing.T) {
	messages := []coremodel.Message{
		{ID: "om_d", SenderID: "ou_a", SenderName: "张三", Text: "跨天消息", CreatedAt: fidelityNow},
	}
	day := fidelityNow
	state := messageListState{chatID: "oc_1", selfID: "ou_me", Now: func() time.Time { return day }}
	tester := ui.NewTesterWith(func(c *ui.Context) { state.view(c, messages, "暂无消息") }, 660, 480,
		ui.TesterOptions{Now: day, Preferences: ui.Preferences{ReduceMotion: true}})
	tester.UseScreenReader()
	tester.Frame()
	tester.Frame()
	if got := state.labelRebuilds(); got != 1 {
		t.Fatalf("同日多帧应复用标签缓存，重建 %d 次", got)
	}
	if !tester.HasText("今天") {
		t.Fatalf("同日分隔应为今天: %v", tester.Texts())
	}
	// 时钟跨天（内容不变）→ 重建，且昨天的消息分隔变为"昨天"。
	day = fidelityNow.AddDate(0, 0, 1)
	tester.Frame()
	if got := state.labelRebuilds(); got != 2 {
		t.Fatalf("跨天应重建标签缓存，重建 %d 次", got)
	}
	if !tester.HasText("昨天") {
		t.Fatalf("跨天后分隔应变为昨天: %v", tester.Texts())
	}
}

// TestMessageFilePreviewText 验证 N-2（AC-8）的消息体占位派生：文件名可得
// 时 "[文件]文件名"（无空格、无大小，与官方预览一致），解不出回退 "[文件]"。
// 模型 FileName 缺失时回提 wire 解码文本中的名字（同一解析一处生效）。
func TestMessageFilePreviewText(t *testing.T) {
	cases := []struct {
		name    string
		message coremodel.Message
		want    string
	}{
		{"模型文件名", coremodel.Message{Kind: coremodel.MessageKindFile, FileName: "方案.pdf"}, "[文件]方案.pdf"},
		{"wire 解码文本回提", coremodel.Message{Kind: coremodel.MessageKindFile, Text: "[文件]admin-xinai-需求.md"}, "[文件]admin-xinai-需求.md"},
		{"两者皆空", coremodel.Message{Kind: coremodel.MessageKindFile}, "[文件]"},
		{"旧占位无名", coremodel.Message{Kind: coremodel.MessageKindFile, Text: "[文件]"}, "[文件]"},
	}
	for _, tc := range cases {
		if got := messageFilePreviewText(tc.message); got != tc.want {
			t.Fatalf("%s: messageFilePreviewText = %q，want %q", tc.name, got, tc.want)
		}
	}
}
