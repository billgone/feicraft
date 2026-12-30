package app

import (
	"fmt"
	"testing"
	"time"

	coremodel "github.com/billgone/feicraft/internal/model"
)

// 2026-12-28 REA 官方调研（messenger.asar 模块 900519）：同一发送者连续消息
// 合并判定 = 相邻两条时间差 ≤ 5 分钟（3e5>=abs(delta)，闭区间，比较对象是
// 组内最后一条）+ 同一本地日历日 + 双方非系统消息、非撤回消息。系统/撤回行
// 独立成行并打断前后分组；@提及与消息类型不影响；零值时间不合并（官方总有
// createTime，本地旧行显式保守）。

var groupLoc = time.UTC

func groupMessages(times []time.Time, senderID string) []coremodel.Message {
	messages := make([]coremodel.Message, 0, len(times))
	for i, at := range times {
		messages = append(messages, coremodel.Message{
			ID: fmt.Sprintf("om_g%d", i), SenderID: senderID, SenderName: "陈金强",
			ChatType: coremodel.ChatTypeGroup, Kind: coremodel.MessageKindText,
			Text: "消息", CreatedAt: at,
		})
	}
	return messages
}

func messageRowIndexes(rows []displayRow) []displayRow {
	out := make([]displayRow, 0, len(rows))
	for _, row := range rows {
		if !row.separator {
			out = append(out, row)
		}
	}
	return out
}

// TestBuildDisplayRowsOfficialMergeRules 钉住官方合并判定的边界：闭区间
// 5 分钟、链式相邻累加、跨午夜不合并、系统/撤回行打断、零值时间不合并。
func TestBuildDisplayRowsOfficialMergeRules(t *testing.T) {
	base := time.Date(2026, 12, 23, 16, 0, 0, 0, groupLoc)
	t.Run("恰好5分钟闭区间合并", func(t *testing.T) {
		messages := groupMessages([]time.Time{base, base.Add(5 * time.Minute)}, "ou_chen")
		rows := messageRowIndexes(buildDisplayRows(messages, "ou_me", base))
		if len(rows) != 2 || rows[0].avatar != true || rows[1].avatar {
			t.Fatalf("恰好 5 分钟应合并为一组: %+v", rows)
		}
	})
	t.Run("超过5分钟重新分组", func(t *testing.T) {
		messages := groupMessages([]time.Time{base, base.Add(5*time.Minute + time.Nanosecond)}, "ou_chen")
		rows := messageRowIndexes(buildDisplayRows(messages, "ou_me", base))
		if len(rows) != 2 || !rows[0].avatar || !rows[1].avatar || !rows[1].header {
			t.Fatalf("超过 5 分钟应为两个组: %+v", rows)
		}
	})
	t.Run("链式相邻4分钟全合并", func(t *testing.T) {
		messages := groupMessages([]time.Time{base, base.Add(4 * time.Minute), base.Add(8 * time.Minute)}, "ou_chen")
		rows := messageRowIndexes(buildDisplayRows(messages, "ou_me", base))
		if len(rows) != 3 || !rows[0].avatar || rows[1].avatar || rows[2].avatar {
			t.Fatalf("链式相邻 4 分钟应全部合并: %+v", rows)
		}
	})
	t.Run("跨午夜不足5分钟不合并", func(t *testing.T) {
		crossing := time.Date(2026, 12, 23, 23, 59, 30, 0, groupLoc)
		messages := groupMessages([]time.Time{crossing, crossing.Add(40 * time.Second)}, "ou_chen")
		rows := buildDisplayRows(messages, "ou_me", crossing)
		separators := 0
		messageRows := messageRowIndexes(rows)
		for _, row := range rows {
			if row.separator {
				separators++
			}
		}
		if separators != 2 || len(messageRows) != 2 || !messageRows[1].avatar || !messageRows[1].header {
			t.Fatalf("跨午夜应产生日期分隔并重新分组: separators=%d rows=%+v", separators, messageRows)
		}
	})
	t.Run("撤回行打断分组", func(t *testing.T) {
		messages := []coremodel.Message{
			{ID: "om_a1", SenderID: "ou_chen", SenderName: "陈金强", ChatType: coremodel.ChatTypeGroup, Kind: coremodel.MessageKindText, Text: "一", CreatedAt: base},
			{ID: "om_a2", SenderID: "ou_chen", SenderName: "陈金强", ChatType: coremodel.ChatTypeGroup, Kind: coremodel.MessageKindText, Text: "撤回原文", Status: coremodel.MessageStatusDeleted, CreatedAt: base.Add(time.Second)},
			{ID: "om_a3", SenderID: "ou_chen", SenderName: "陈金强", ChatType: coremodel.ChatTypeGroup, Kind: coremodel.MessageKindText, Text: "三", CreatedAt: base.Add(2 * time.Second)},
		}
		rows := messageRowIndexes(buildDisplayRows(messages, "ou_me", base))
		if len(rows) != 3 {
			t.Fatalf("应生成 3 行: %+v", rows)
		}
		if !rows[0].avatar || !rows[0].header {
			t.Fatalf("第一条应为组首: %+v", rows[0])
		}
		if rows[1].avatar || rows[1].header {
			t.Fatalf("撤回行不应有头像/名字: %+v", rows[1])
		}
		if !rows[2].avatar || !rows[2].header {
			t.Fatalf("撤回行后的正常消息应重新成为组首: %+v", rows[2])
		}
	})
	t.Run("系统行打断分组", func(t *testing.T) {
		messages := []coremodel.Message{
			{ID: "om_b1", SenderID: "ou_chen", SenderName: "陈金强", ChatType: coremodel.ChatTypeGroup, Kind: coremodel.MessageKindText, Text: "一", CreatedAt: base},
			{ID: "om_b2", SenderID: "1", ChatType: coremodel.ChatTypeGroup, Kind: coremodel.MessageKindSystem, Text: "陆超 邀请 李乐乐 加入群组", CreatedAt: base.Add(time.Second)},
			{ID: "om_b3", SenderID: "ou_chen", SenderName: "陈金强", ChatType: coremodel.ChatTypeGroup, Kind: coremodel.MessageKindText, Text: "三", CreatedAt: base.Add(2 * time.Second)},
		}
		rows := messageRowIndexes(buildDisplayRows(messages, "ou_me", base))
		if len(rows) != 3 || !rows[0].avatar || rows[1].avatar || rows[1].header || !rows[2].avatar || !rows[2].header {
			t.Fatalf("系统行应打断分组: %+v", rows)
		}
	})
	t.Run("零值时间不合并", func(t *testing.T) {
		messages := []coremodel.Message{
			{ID: "om_c1", SenderID: "ou_chen", SenderName: "陈金强", ChatType: coremodel.ChatTypeGroup, Kind: coremodel.MessageKindText, Text: "一", CreatedAt: base},
			{ID: "om_c2", SenderID: "ou_chen", SenderName: "陈金强", ChatType: coremodel.ChatTypeGroup, Kind: coremodel.MessageKindText, Text: "二"},
		}
		rows := messageRowIndexes(buildDisplayRows(messages, "ou_me", base))
		if len(rows) != 2 || !rows[0].avatar || !rows[1].avatar || !rows[1].header {
			t.Fatalf("零值时间应保守不合并: %+v", rows)
		}
	})
}
