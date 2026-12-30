package app

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/billgone/feicraft/internal/calendar"
)

func TestCalendarPaneLoadsAndSwitchesViews(t *testing.T) {
	fixed := time.Date(2026, 12, 22, 9, 30, 0, 0, time.UTC)
	service := &calendarReaderFake{
		calendars: []calendar.Calendar{{ID: "work", Title: "工作", Visible: true, Color: "#3370FF"}},
		instances: []calendar.EventInstance{{ID: "e1", EventID: "e1", CalendarID: "work", Summary: "周例会", Start: fixed, End: fixed.Add(time.Hour)}},
	}
	pane, err := NewCalendarPane(service, CalendarPaneOptions{Now: func() time.Time { return fixed }, Location: time.UTC})
	if err != nil {
		t.Fatal(err)
	}
	tester := ui.NewTesterWith(pane.View, 1100, 720, ui.TesterOptions{Now: fixed, Preferences: ui.Preferences{ReduceMotion: true}})
	tester.Frame()
	if err := clickCalendarButton(t, tester, "加载日历"); err != nil {
		t.Fatal(err)
	}
	waitCalendarPane(t, tester, func() bool { return snapshotCalendarPane(pane).loaded })
	if !tester.HasText("周视图") || !tester.HasText("周例会") {
		t.Fatalf("初始周视图缺少内容: %v", tester.Texts())
	}
	for _, view := range []struct {
		button string
		kind   calendar.ViewKind
		label  string
	}{
		{"周", calendar.ViewWeek, "周视图"},
		{"日", calendar.ViewDay, "日视图"},
		{"日程", calendar.ViewAgenda, "日程视图"},
		{"月", calendar.ViewMonth, "月视图"},
	} {
		if err := clickCalendarButton(t, tester, view.button); err != nil {
			t.Fatalf("切换 %s: %v", view.button, err)
		}
		tester.Frame()
		if got := snapshotCalendarPane(pane).view; got != view.kind {
			t.Fatalf("view = %s, want %s", got, view.kind)
		}
		if !tester.HasText(view.label) {
			t.Fatalf("缺少 %s: %v", view.label, tester.Texts())
		}
	}
}

func TestCalendarPaneNavigationAndToday(t *testing.T) {
	fixed := time.Date(2026, 12, 22, 9, 30, 0, 0, time.UTC)
	pane, err := NewCalendarPane(&calendarReaderFake{calendars: []calendar.Calendar{{ID: "work", Visible: true}}}, CalendarPaneOptions{Now: func() time.Time { return fixed }, Location: time.UTC})
	if err != nil {
		t.Fatal(err)
	}
	pane.SetView(calendar.ViewMonth)
	if err := clickCalendarButton(t, testerForPane(pane, fixed), "下一段"); err != nil {
		t.Fatal(err)
	}
	if got := snapshotCalendarPane(pane).anchor; !got.Equal(time.Date(2027, 1, 22, 9, 30, 0, 0, time.UTC)) {
		t.Fatalf("下一段 anchor = %s", got)
	}
	if err := clickCalendarButton(t, testerForPane(pane, fixed), "今天"); err != nil {
		t.Fatal(err)
	}
	if got := snapshotCalendarPane(pane).anchor; !got.Equal(fixed) {
		t.Fatalf("今天 anchor = %s, want %s", got, fixed)
	}
}

func TestCalendarTimelinePositionsAndDragsEvent(t *testing.T) {
	fixed := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	service := &calendarReaderFake{
		calendars: []calendar.Calendar{{ID: "work", Title: "工作", Visible: true, Color: "#3370FF"}},
		instances: []calendar.EventInstance{{ID: "e1", EventID: "e1", CalendarID: "work", Summary: "晨会", Start: fixed, End: fixed.Add(time.Hour), Color: "#3370FF"}},
	}
	pane, err := NewCalendarPane(service, CalendarPaneOptions{Now: func() time.Time { return fixed }, Location: time.UTC})
	if err != nil {
		t.Fatal(err)
	}
	tester := ui.NewTesterWith(pane.View, 1100, 720, ui.TesterOptions{Now: fixed, Preferences: ui.Preferences{ReduceMotion: true}})
	tester.Frame()
	if err := clickCalendarButton(t, tester, "加载日历"); err != nil {
		t.Fatal(err)
	}
	waitCalendarPane(t, tester, func() bool { return snapshotCalendarPane(pane).loaded })
	info, ok := tester.Access("日程：晨会 10:00")
	if !ok {
		t.Fatalf("缺少时间轴日程节点: %v", tester.Texts())
	}
	if info.Bounds.H < 44 || info.Bounds.H > 52 {
		// 48px/小时：一小时日程高度 48（官方基准，分钟须换算像素）。
		t.Fatalf("一小时日程高度 = %.1f, want 48", info.Bounds.H)
	}
	cx, cy := info.Bounds.X+info.Bounds.W/2, info.Bounds.Y+info.Bounds.H/2
	tester.Move(cx, cy)
	tester.Frame()
	tester.Press(cx, cy)
	tester.Frame()
	tester.Move(cx, cy+24)
	tester.Frame()
	tester.Release(cx, cy+24)
	tester.Frame()
	waitCalendarPane(t, tester, func() bool {
		rows := snapshotCalendarPane(pane).instances
		return len(rows) == 1 && rows[0].Start.Equal(fixed.Add(30*time.Minute))
	})
}

func TestCalendarEditorCreatesEventAndOpensDetail(t *testing.T) {
	fixed := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	service := &calendarReaderFake{calendars: []calendar.Calendar{{ID: "work", Title: "工作", Visible: true, CanCreate: true, Color: "#3370FF"}}}
	pane, err := NewCalendarPane(service, CalendarPaneOptions{Now: func() time.Time { return fixed }, Location: time.UTC})
	if err != nil {
		t.Fatal(err)
	}
	tester := ui.NewTesterWith(pane.View, 1100, 720, ui.TesterOptions{Now: fixed, Preferences: ui.Preferences{ReduceMotion: true}})
	tester.Frame()
	if err := clickCalendarButton(t, tester, "加载日历"); err != nil {
		t.Fatal(err)
	}
	waitCalendarPane(t, tester, func() bool { return snapshotCalendarPane(pane).loaded })
	if err := clickCalendarButton(t, tester, "创建日程"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if !tester.HasText("日程编辑器") {
		t.Fatalf("编辑器未打开: %v", tester.Texts())
	}
	if err := clickCalendarButton(t, tester, "日程主题"); err != nil {
		t.Fatal(err)
	}
	tester.Type("新日程")
	tester.Frame()
	if err := clickCalendarButton(t, tester, "保存"); err != nil {
		t.Fatal(err)
	}
	waitCalendarPane(t, tester, func() bool {
		service.mu.Lock()
		defer service.mu.Unlock()
		return len(service.saved) == 1 && pane.editor == nil
	})
	service.mu.Lock()
	saved := service.saved[0]
	service.mu.Unlock()
	label := "日程：" + saved.Summary + " " + saved.Start.Format("15:04")
	if err := clickCalendarButton(t, tester, label); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if !tester.HasText("日程详情") {
		t.Fatalf("详情未打开: %v", tester.Texts())
	}
	if err := clickCalendarButton(t, tester, "编辑日程"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if !tester.HasText("日程编辑器") {
		t.Fatalf("编辑编辑器未打开: %v", tester.Texts())
	}
}

func TestCalendarEditorSaveFailureKeepsInput(t *testing.T) {
	fixed := time.Date(2026, 12, 22, 1, 0, 0, 0, time.UTC)
	service := &calendarReaderFake{calendars: []calendar.Calendar{{ID: "work", Title: "工作", Visible: true, CanCreate: true}}, saveErr: errors.New("权限不足")}
	pane, err := NewCalendarPane(service, CalendarPaneOptions{Now: func() time.Time { return fixed }, Location: time.UTC})
	if err != nil {
		t.Fatal(err)
	}
	tester := ui.NewTesterWith(pane.View, 1100, 720, ui.TesterOptions{Now: fixed, Preferences: ui.Preferences{ReduceMotion: true}})
	tester.Frame()
	_ = clickCalendarButton(t, tester, "加载日历")
	waitCalendarPane(t, tester, func() bool { return snapshotCalendarPane(pane).loaded })
	_ = clickCalendarButton(t, tester, "创建日程")
	_ = clickCalendarButton(t, tester, "日程主题")
	tester.Type("保留输入")
	_ = clickCalendarButton(t, tester, "保存")
	waitCalendarPane(t, tester, func() bool {
		pane.mu.RLock()
		defer pane.mu.RUnlock()
		return pane.editor != nil && pane.editorError != ""
	})
	if !tester.HasText("日程保存失败：权限不足") || !tester.HasText("保留输入") {
		t.Fatalf("保存失败态不符: %v", tester.Texts())
	}
}

func TestCalendarSearchAndManagementWorkflows(t *testing.T) {
	fixed := time.Date(2026, 12, 22, 1, 0, 0, 0, time.UTC)
	service := &calendarReaderFake{
		calendars: []calendar.Calendar{{ID: "work", Title: "工作", Visible: true, CanCreate: true, CanEdit: true, CanDelete: true, CanShare: true, Color: "#3370FF"}},
		instances: []calendar.EventInstance{{ID: "e1", EventID: "e1", CalendarID: "work", Summary: "周例会", Start: fixed, End: fixed.Add(time.Hour)}},
	}
	pane, err := NewCalendarPane(service, CalendarPaneOptions{Now: func() time.Time { return fixed }, Location: time.UTC})
	if err != nil {
		t.Fatal(err)
	}
	tester := ui.NewTesterWith(pane.View, 1100, 720, ui.TesterOptions{Now: fixed, Preferences: ui.Preferences{ReduceMotion: true}})
	tester.Frame()
	_ = clickCalendarButton(t, tester, "加载日历")
	waitCalendarPane(t, tester, func() bool { return snapshotCalendarPane(pane).loaded })
	_ = clickCalendarButton(t, tester, "搜索日程")
	tester.Type("周例会")
	tester.Key(0, ui.KeyEnter)
	waitCalendarPane(t, tester, func() bool {
		pane.mu.RLock()
		defer pane.mu.RUnlock()
		return pane.searchActive && len(pane.searchResults) == 1
	})
	if !tester.HasText("搜索结果") || !tester.HasText("周例会") {
		t.Fatalf("搜索结果未显示: %v", tester.Texts())
	}
	_ = clickCalendarButton(t, tester, "清除搜索")
	_ = clickCalendarButton(t, tester, "管理日历")
	tester.Frame()
	if !tester.HasText("日历管理") {
		t.Fatalf("日历管理未打开: %v", tester.Texts())
	}
	_ = clickCalendarButton(t, tester, "分享日历")
	tester.Frame()
	if !tester.HasText("分享日历") {
		t.Fatalf("分享未打开: %v", tester.Texts())
	}
	_ = clickCalendarButton(t, tester, "成员 ID")
	tester.Type("ou_2")
	_ = clickCalendarButton(t, tester, "确认分享")
	waitCalendarPane(t, tester, func() bool {
		service.mu.Lock()
		defer service.mu.Unlock()
		return len(service.shareArgs) == 1
	})
}

func TestCalendarDetailRSVPAndDelete(t *testing.T) {
	fixed := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	event := calendar.Event{ID: "e1", CalendarID: "work", Key: "key_1", OriginalTime: fixed, Summary: "周例会", Start: fixed, End: fixed.Add(time.Hour), Timezone: "UTC"}
	service := &calendarReaderFake{
		calendars: []calendar.Calendar{{ID: "work", Title: "工作", Visible: true, CanCreate: true}},
		instances: []calendar.EventInstance{{ID: "inst_1", EventID: "e1", CalendarID: "work", Key: "key_1", OriginalTime: fixed, Summary: "周例会", Start: fixed, End: fixed.Add(time.Hour), Timezone: "UTC", Event: &event}},
	}
	pane, err := NewCalendarPane(service, CalendarPaneOptions{Now: func() time.Time { return fixed }, Location: time.UTC})
	if err != nil {
		t.Fatal(err)
	}
	tester := ui.NewTesterWith(pane.View, 1100, 720, ui.TesterOptions{Now: fixed, Preferences: ui.Preferences{ReduceMotion: true}})
	tester.Frame()
	_ = clickCalendarButton(t, tester, "加载日历")
	waitCalendarPane(t, tester, func() bool { return snapshotCalendarPane(pane).loaded })
	_ = clickCalendarButton(t, tester, "日程：周例会 10:00")
	tester.Frame()
	if !tester.HasText("日程详情") {
		t.Fatalf("详情未打开: %v", tester.Texts())
	}
	_ = clickCalendarButton(t, tester, "接受")
	waitCalendarPane(t, tester, func() bool {
		service.mu.Lock()
		defer service.mu.Unlock()
		return len(service.rsvps) == 1
	})
	_ = clickCalendarButton(t, tester, "删除日程")
	_ = clickCalendarButton(t, tester, "确认删除日程")
	waitCalendarPane(t, tester, func() bool {
		service.mu.Lock()
		defer service.mu.Unlock()
		return len(service.deleted) == 1
	})
}

func TestCalendarSettingsAndManagementWorkflows(t *testing.T) {
	fixed := time.Date(2026, 12, 22, 1, 0, 0, 0, time.UTC)
	service := &calendarReaderFake{calendars: []calendar.Calendar{{ID: "work", Title: "工作", Visible: true, CanCreate: true, CanEdit: true, CanDelete: true, CanShare: true, Color: "#3370FF"}}}
	pane, err := NewCalendarPane(service, CalendarPaneOptions{Now: func() time.Time { return fixed }, Location: time.UTC})
	if err != nil {
		t.Fatal(err)
	}
	tester := ui.NewTesterWith(pane.View, 1100, 720, ui.TesterOptions{Now: fixed, Preferences: ui.Preferences{ReduceMotion: true}})
	tester.Frame()
	_ = clickCalendarButton(t, tester, "加载日历")
	waitCalendarPane(t, tester, func() bool { return snapshotCalendarPane(pane).loaded })
	_ = clickCalendarButton(t, tester, "日历设置")
	tester.Frame()
	if !tester.HasText("日历设置") {
		t.Fatalf("设置未打开: %v", tester.Texts())
	}
	_ = clickCalendarButton(t, tester, "1小时")
	_ = clickCalendarButton(t, tester, "周日")
	_ = clickCalendarButton(t, tester, "显示周末")
	_ = clickCalendarButton(t, tester, "经典（白色文字）")
	_ = clickCalendarButton(t, tester, "关闭设置")
	_ = clickCalendarButton(t, tester, "添加日历")
	tester.Frame()
	if !tester.HasText("编辑日历") {
		t.Fatalf("日历编辑未打开: %v", tester.Texts())
	}
	_ = clickCalendarButton(t, tester, "日历名称")
	tester.Type("项目")
	_ = clickCalendarButton(t, tester, "保存日历")
	waitCalendarPane(t, tester, func() bool {
		service.mu.Lock()
		defer service.mu.Unlock()
		return len(service.calendars) == 2
	})
	_ = clickCalendarButton(t, tester, "管理日历")
	_ = clickCalendarButton(t, tester, "编辑日历")
	_ = clickCalendarButton(t, tester, "日历名称")
	tester.Key(ui.Ctrl, ui.KeyA)
	tester.Type("工作2")
	_ = clickCalendarButton(t, tester, "保存日历")
	waitCalendarPane(t, tester, func() bool {
		service.mu.Lock()
		defer service.mu.Unlock()
		return service.calendars[0].Title == "工作2"
	})
	_ = clickCalendarButton(t, tester, "管理日历")
	_ = clickCalendarButton(t, tester, "删除日历")
	_ = clickCalendarButton(t, tester, "确认删除日历")
	waitCalendarPane(t, tester, func() bool {
		service.mu.Lock()
		defer service.mu.Unlock()
		return len(service.calendars) == 1
	})
}

func TestCalendarEditorOptionsAndPreview(t *testing.T) {
	fixed := time.Date(2026, 12, 22, 1, 0, 0, 0, time.UTC)
	service := &calendarReaderFake{calendars: []calendar.Calendar{{ID: "work", Title: "工作", Visible: true, CanCreate: true}}}
	pane, err := NewCalendarPane(service, CalendarPaneOptions{Now: func() time.Time { return fixed }, Location: time.UTC})
	if err != nil {
		t.Fatal(err)
	}
	tester := ui.NewTesterWith(pane.View, 1100, 720, ui.TesterOptions{Now: fixed, Preferences: ui.Preferences{ReduceMotion: true}})
	tester.Frame()
	_ = clickCalendarButton(t, tester, "加载日历")
	waitCalendarPane(t, tester, func() bool { return snapshotCalendarPane(pane).loaded })
	_ = clickCalendarButton(t, tester, "创建日程")
	_ = clickCalendarButton(t, tester, "全天")
	_ = clickCalendarButton(t, tester, "每天")
	_ = clickCalendarButton(t, tester, "5分钟")
	_ = clickCalendarButton(t, tester, "预览后一天")
	pane.mu.RLock()
	editor := pane.editor
	pane.mu.RUnlock()
	if editor == nil || !editor.Event.AllDay || editor.Event.Recurrence == nil || len(editor.Event.Reminders) != 1 || !sameCalendarDay(editor.Event.Start, fixed.AddDate(0, 0, 1)) {
		t.Fatalf("编辑器选项未更新: %+v", editor)
	}
	_ = clickCalendarButton(t, tester, "取消")
}

func TestCalendarHelperBranches(t *testing.T) {
	fixed := time.Date(2026, 12, 22, 1, 0, 0, 0, time.UTC)
	pane, err := NewCalendarPane(&calendarReaderFake{}, CalendarPaneOptions{})
	if err != nil {
		t.Fatal(err)
	}
	pane.SelectDate(time.Time{})
	pane.SelectDate(fixed)
	pane.Navigate(0)
	pane.SetView(calendar.ViewKind("bad"))
	pane.ToggleCalendar("missing", false)
	pane.setCalendarQuery("work")
	instance := calendar.EventInstance{ID: "e", EventID: "e", Start: fixed, End: fixed.Add(time.Hour), Timezone: "UTC"}
	pane.keyboardAdjustInstance(instance, calendar.DragMove, 15*time.Minute)
	if got := calendarViewLabel(calendar.ViewKind("bad")); got != "日历" {
		t.Fatalf("unknown view label = %q", got)
	}
	if got := calendarEventTimeText(calendar.Event{Start: fixed, End: fixed.AddDate(0, 0, 1), AllDay: true}); got == "" {
		t.Fatal("all-day time text empty")
	}
	allDay, timed := splitAllDayInstances([]calendar.EventInstance{{Canceled: true}})
	if len(allDay)+len(timed) != 0 {
		t.Fatalf("canceled instance not filtered: %+v %+v", allDay, timed)
	}
}

func TestCalendarReadOnlyServiceDisablesWritesAndReportsSearchError(t *testing.T) {
	fixed := time.Date(2026, 12, 22, 1, 0, 0, 0, time.UTC)
	reader := &calendarReaderFake{calendars: []calendar.Calendar{{ID: "work", Visible: true}}}
	pane, err := NewCalendarPane(struct{ calendar.Reader }{Reader: reader}, CalendarPaneOptions{Now: func() time.Time { return fixed }, Location: time.UTC})
	if err != nil {
		t.Fatal(err)
	}
	tester := ui.NewTesterWith(pane.View, 1100, 720, ui.TesterOptions{Now: fixed})
	tester.Frame()
	info, ok := tester.Access("创建日程")
	if !ok || !info.Disabled {
		t.Fatalf("read-only create should be disabled: %+v", info)
	}
	_ = clickCalendarButton(t, tester, "加载日历")
	waitCalendarPane(t, tester, func() bool { return snapshotCalendarPane(pane).loaded })
	_ = clickCalendarButton(t, tester, "搜索日程")
	tester.Type("q")
	tester.Key(0, ui.KeyEnter)
	waitCalendarPane(t, tester, func() bool { return snapshotCalendarPane(pane).errorText != "" })
	if !tester.HasText("当前日历服务不支持搜索") {
		t.Fatalf("search error not visible: %v", tester.Texts())
	}
}

func TestCalendarDetailAsyncLoadAndEditorValidation(t *testing.T) {
	fixed := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	event := calendar.Event{ID: "e", CalendarID: "work", Key: "key", OriginalTime: fixed, Summary: "异步详情", Start: fixed, End: fixed.Add(time.Hour), Timezone: "UTC"}
	service := &calendarReaderFake{
		calendars: []calendar.Calendar{{ID: "work", Visible: true, CanCreate: true}},
		instances: []calendar.EventInstance{{ID: "i", EventID: "e", CalendarID: "work", Key: "key", OriginalTime: fixed, Summary: "异步详情", Start: fixed, End: fixed.Add(time.Hour), Timezone: "UTC"}},
		details:   map[string]calendar.Event{"key": event},
	}
	pane, err := NewCalendarPane(service, CalendarPaneOptions{Now: func() time.Time { return fixed }, Location: time.UTC})
	if err != nil {
		t.Fatal(err)
	}
	tester := ui.NewTesterWith(pane.View, 1100, 720, ui.TesterOptions{Now: fixed})
	tester.Frame()
	_ = clickCalendarButton(t, tester, "加载日历")
	waitCalendarPane(t, tester, func() bool { return snapshotCalendarPane(pane).loaded })
	_ = clickCalendarButton(t, tester, "日程：异步详情 10:00")
	waitCalendarPane(t, tester, func() bool {
		pane.mu.RLock()
		defer pane.mu.RUnlock()
		return pane.detail != nil && pane.detail.Event != nil
	})
	_ = clickCalendarButton(t, tester, "关闭详情")
	_ = clickCalendarButton(t, tester, "创建日程")
	_ = clickCalendarButton(t, tester, "保存")
	waitCalendarPane(t, tester, func() bool {
		pane.mu.RLock()
		defer pane.mu.RUnlock()
		return pane.editorError == "日程主题不能为空"
	})
}

func TestCalendarPaneDisplaysSafeErrors(t *testing.T) {
	fixed := time.Date(2026, 12, 22, 9, 30, 0, 0, time.UTC)
	pane, err := NewCalendarPane(&calendarReaderFake{err: errors.New("日历权限不足")}, CalendarPaneOptions{Now: func() time.Time { return fixed }, Location: time.UTC})
	if err != nil {
		t.Fatal(err)
	}
	tester := ui.NewTesterWith(pane.View, 1000, 680, ui.TesterOptions{Now: fixed})
	tester.Frame()
	if err := clickCalendarButton(t, tester, "加载日历"); err != nil {
		t.Fatal(err)
	}
	waitCalendarPane(t, tester, func() bool { return snapshotCalendarPane(pane).errorText != "" })
	if !tester.HasText("日历加载失败：日历权限不足") {
		t.Fatalf("错误状态未显示: %v", tester.Texts())
	}
}

func TestCalendarPaneResetDiscardsInflightLoad(t *testing.T) {
	fixed := time.Date(2026, 12, 22, 9, 30, 0, 0, time.UTC)
	service := &calendarReaderFake{calendars: []calendar.Calendar{{ID: "old", Visible: true}}, started: make(chan struct{}, 1), release: make(chan struct{})}
	pane, err := NewCalendarPane(service, CalendarPaneOptions{Now: func() time.Time { return fixed }, Location: time.UTC})
	if err != nil {
		t.Fatal(err)
	}
	pane.Load()
	select {
	case <-service.started:
	case <-time.After(3 * time.Second):
		t.Fatal("日历加载未启动")
	}
	pane.Reset()
	close(service.release)
	waitCalendarPane(t, testerForPane(pane, fixed), func() bool { return snapshotCalendarPane(pane).discards == 1 })
	if got := snapshotCalendarPane(pane); got.loaded || len(got.calendars) != 0 || len(got.instances) != 0 {
		t.Fatalf("Reset 后旧账号数据写回: %+v", got)
	}
}

func TestNativeShellMountsCalendar(t *testing.T) {
	fixed := time.Date(2026, 12, 22, 9, 30, 0, 0, time.UTC)
	service := &calendarReaderFake{calendars: []calendar.Calendar{{ID: "work", Title: "工作", Visible: true}}}
	a, err := New(Config{})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Controller().Close()
	a.now = func() time.Time { return fixed }
	if err := a.SetCalendarService(service); err != nil {
		t.Fatal(err)
	}
	tester := ui.NewTesterWith(a.NativeView(), 1100, 720, ui.TesterOptions{Now: fixed, Preferences: ui.Preferences{ReduceMotion: true}})
	tester.Frame()
	if err := tester.Click("日历"); err != nil {
		t.Fatal(err)
	}
	waitCalendarPane(t, tester, func() bool { return service.calls() >= 1 && snapshotCalendarPane(a.calendar).loaded })
	if a.section != sectionCalendar {
		t.Fatalf("section = %v, want calendar", a.section)
	}
	if !tester.HasText("周视图") {
		t.Fatalf("日历未挂载: %v", tester.Texts())
	}
}

type calendarReaderFake struct {
	mu        sync.Mutex
	calendars []calendar.Calendar
	instances []calendar.EventInstance
	err       error
	callN     int
	started   chan struct{}
	release   chan struct{}
	saved     []calendar.Event
	deleted   []string
	rsvps     []calendar.RSVPRequest
	shareArgs []calendar.CalendarShareMember
	saveErr   error
	details   map[string]calendar.Event
}

func (s *calendarReaderFake) Calendars(context.Context) ([]calendar.Calendar, error) {
	s.mu.Lock()
	s.callN++
	started := s.started
	release := s.release
	s.mu.Unlock()
	if started != nil {
		select {
		case started <- struct{}{}:
		default:
		}
	}
	if release != nil {
		<-release
	}
	return append([]calendar.Calendar(nil), s.calendars...), s.err
}

func (s *calendarReaderFake) Instances(_ context.Context, query calendar.InstanceQuery) ([]calendar.EventInstance, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []calendar.EventInstance
	for _, instance := range s.instances {
		if instance.Canceled || !instance.Start.Before(query.Range.End) || !instance.End.After(query.Range.Start) {
			continue
		}
		out = append(out, instance)
	}
	return out, s.err
}

func (s *calendarReaderFake) Event(_ context.Context, ref calendar.EventRef) (calendar.Event, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if event, ok := s.details[ref.Key]; ok {
		return event, nil
	}
	for _, instance := range s.instances {
		if instance.Event != nil && instance.Key == ref.Key {
			return *instance.Event, nil
		}
	}
	return calendar.Event{}, errors.New("日程不存在")
}

func (s *calendarReaderFake) SaveEvent(_ context.Context, event calendar.Event, _ calendar.SaveOptions) (calendar.Event, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.saveErr != nil {
		return calendar.Event{}, s.saveErr
	}
	if event.ID == "" {
		event.ID = fmt.Sprintf("saved_%d", len(s.saved)+1)
	}
	event.Key = fmt.Sprintf("key_%d", len(s.saved)+1)
	s.saved = append(s.saved, event)
	s.instances = append(s.instances, calendar.EventInstance{
		ID: event.ID, EventID: event.ID, CalendarID: event.CalendarID, Summary: event.Summary,
		Start: event.Start, End: event.End, Timezone: event.Timezone, AllDay: event.AllDay,
		Color: event.Color, Event: &event, Key: event.Key, OriginalTime: event.OriginalTime,
	})
	return event, nil
}

func (s *calendarReaderFake) DeleteEvent(_ context.Context, options calendar.DeleteOptions) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if options.Event != nil {
		s.deleted = append(s.deleted, options.Event.ID)
	}
	return nil
}

func (s *calendarReaderFake) SetRSVP(_ context.Context, request calendar.RSVPRequest) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.rsvps = append(s.rsvps, request)
	return nil
}

func (s *calendarReaderFake) SaveCalendar(_ context.Context, item calendar.Calendar) (calendar.Calendar, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if item.ID == "" {
		item.ID = fmt.Sprintf("cal_%d", len(s.calendars)+1)
	}
	for i := range s.calendars {
		if s.calendars[i].ID == item.ID {
			s.calendars[i] = item
			return item, nil
		}
	}
	s.calendars = append(s.calendars, item)
	return item, nil
}

func (s *calendarReaderFake) DeleteCalendar(_ context.Context, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.calendars {
		if s.calendars[i].ID == id {
			s.calendars = append(s.calendars[:i], s.calendars[i+1:]...)
			break
		}
	}
	return nil
}

func (s *calendarReaderFake) ShareCalendar(_ context.Context, _ string, members []calendar.CalendarShareMember) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.shareArgs = append(s.shareArgs, members...)
	return nil
}

func (s *calendarReaderFake) CalendarShareInfo(_ context.Context, id string) (calendar.CalendarShareInfo, error) {
	return calendar.CalendarShareInfo{Summary: id, ShareURL: "https://calendar.feishu.cn/share/" + id}, nil
}

func (s *calendarReaderFake) Search(_ context.Context, query calendar.SearchQuery) (calendar.SearchPage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	page := calendar.SearchPage{}
	for _, instance := range s.instances {
		if strings.Contains(strings.ToLower(instance.Summary), strings.ToLower(query.Query)) {
			page.Instances = append(page.Instances, instance)
		}
	}
	return page, nil
}

func (s *calendarReaderFake) calls() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.callN
}

type calendarPaneSnapshot struct {
	loaded    bool
	view      calendar.ViewKind
	anchor    time.Time
	calendars []calendar.Calendar
	instances []calendar.EventInstance
	errorText string
	discards  int
}

func snapshotCalendarPane(pane *CalendarPane) calendarPaneSnapshot {
	pane.mu.RLock()
	defer pane.mu.RUnlock()
	return calendarPaneSnapshot{
		loaded: pane.loaded, view: pane.view, anchor: pane.anchor,
		calendars: append([]calendar.Calendar(nil), pane.calendars...),
		instances: append([]calendar.EventInstance(nil), pane.instances...),
		errorText: pane.errorText, discards: pane.discards,
	}
}

func testerForPane(pane *CalendarPane, now time.Time) *ui.Tester {
	return ui.NewTesterWith(pane.View, 1000, 680, ui.TesterOptions{Now: now, Preferences: ui.Preferences{ReduceMotion: true}})
}

func clickCalendarButton(t *testing.T, tester *ui.Tester, label string) error {
	t.Helper()
	info, ok := tester.Access(label)
	if !ok {
		return fmt.Errorf("缺少按钮 %q: %v", label, tester.Texts())
	}
	cx, cy := info.Bounds.X+info.Bounds.W/2, info.Bounds.Y+info.Bounds.H/2
	tester.Move(cx, cy)
	tester.Frame()
	tester.Press(cx, cy)
	tester.Frame()
	tester.Release(cx, cy)
	tester.Frame()
	return nil
}

func waitCalendarPane(t *testing.T, tester *ui.Tester, ready func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if ready() {
			tester.Frame()
			return
		}
		tester.Frame()
		runtime.Gosched()
	}
	t.Fatalf("日历窗格未达到预期状态: %v", tester.Texts())
}

func TestCalendarPaneRejectsNilService(t *testing.T) {
	if _, err := NewCalendarPane(nil, CalendarPaneOptions{}); err == nil {
		t.Fatal(fmt.Errorf("expected nil service error"))
	}
}

func TestCalendarTimelineEventAlignsWithGutter(t *testing.T) {
	// 官方基准：事件块纵向位置与时间刻度严格对齐（10:00 块的顶边
	// 压在 10:00 刻度线上）；分钟必须换算为像素（48px/小时）。
	fixed := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	service := &calendarReaderFake{
		calendars: []calendar.Calendar{{ID: "work", Title: "工作", Visible: true, Color: "#3370FF"}},
		instances: []calendar.EventInstance{{ID: "e1", EventID: "e1", CalendarID: "work", Summary: "晨会", Start: fixed, End: fixed.Add(time.Hour)}},
	}
	pane, err := NewCalendarPane(service, CalendarPaneOptions{Now: func() time.Time { return fixed }, Location: time.UTC})
	if err != nil {
		t.Fatal(err)
	}
	pane.mu.Lock()
	pane.timelineScroll = ui.ScrollState{Y: 0}
	pane.mu.Unlock()
	tester := ui.NewTesterWith(pane.View, 1100, 900, ui.TesterOptions{Now: fixed, Preferences: ui.Preferences{ReduceMotion: true}})
	tester.Frame()
	if err := clickCalendarButton(t, tester, "加载日历"); err != nil {
		t.Fatal(err)
	}
	waitCalendarPane(t, tester, func() bool { return snapshotCalendarPane(pane).loaded })
	tester.Frame()
	info, ok := tester.Access("日程：晨会 10:00")
	if !ok {
		t.Fatalf("缺少时间轴日程节点: %v", tester.Texts())
	}
	gutter, ok := tester.Access("10:00")
	if !ok {
		t.Fatalf("缺少 10:00 刻度标签: %v", tester.Texts())
	}
	lineY := gutter.Bounds.Y + 7 // 刻度文本放在刻度线上方 7px
	if diff := info.Bounds.Y - lineY; diff < -2 || diff > 2 {
		t.Fatalf("事件块顶边 = %.1f, 刻度线 = %.1f, 偏差 %.1f 超差", info.Bounds.Y, lineY, diff)
	}
	if info.Bounds.H < 44 || info.Bounds.H > 52 {
		t.Fatalf("一小时日程高度 = %.1f, want 48", info.Bounds.H)
	}
}

func TestCalendarGutterShowsCurrentTimeLabel(t *testing.T) {
	// 官方基准：刻度栏在当前时间线处显示实时时间文本（如 12:53）。
	fixed := time.Date(2026, 12, 22, 10, 23, 0, 0, time.UTC)
	pane, err := NewCalendarPane(&calendarReaderFake{}, CalendarPaneOptions{Now: func() time.Time { return fixed }, Location: time.UTC})
	if err != nil {
		t.Fatal(err)
	}
	tester := ui.NewTesterWith(pane.View, 1100, 900, ui.TesterOptions{Now: fixed, Preferences: ui.Preferences{ReduceMotion: true}})
	tester.Frame()
	if err := clickCalendarButton(t, tester, "加载日历"); err != nil {
		t.Fatal(err)
	}
	waitCalendarPane(t, tester, func() bool { return snapshotCalendarPane(pane).loaded })
	tester.Frame()
	if !tester.HasText("10:23") {
		t.Fatalf("刻度栏缺少当前时间标签: %v", tester.Texts())
	}
}

func TestCalendarGMTLabelUsesRealOffset(t *testing.T) {
	shanghai := time.FixedZone("Asia/Shanghai", 8*60*60)
	cases := []struct {
		loc  *time.Location
		want string
	}{
		{time.UTC, "GMT+0"},
		{shanghai, "GMT+8"},
		{time.FixedZone("IST", 5*60*60+30*60), "GMT+5:30"},
		{time.FixedZone("PST", -8*60*60), "GMT-8"},
	}
	now := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	for _, tc := range cases {
		if got := calendarGMTLabel(now, tc.loc); got != tc.want {
			t.Fatalf("calendarGMTLabel(%v) = %q, want %q", tc.loc, got, tc.want)
		}
	}
}

func TestCalendarInstanceColorFallsBackToCalendarColor(t *testing.T) {
	// 服务端事件多为无色（-1）；官方按所属日历颜色渲染。
	fixed := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	service := &calendarReaderFake{
		calendars: []calendar.Calendar{
			{ID: "pink", Title: "粉", Visible: true, Color: "#F757C1"},
			{ID: "nocolor", Title: "无色", Visible: true},
		},
		instances: []calendar.EventInstance{
			{ID: "e1", EventID: "e1", CalendarID: "pink", Summary: "甲", Start: fixed, End: fixed.Add(time.Hour)},
		},
	}
	pane, err := NewCalendarPane(service, CalendarPaneOptions{Now: func() time.Time { return fixed }, Location: time.UTC})
	if err != nil {
		t.Fatal(err)
	}
	tester := ui.NewTesterWith(pane.View, 1100, 900, ui.TesterOptions{Now: fixed, Preferences: ui.Preferences{ReduceMotion: true}})
	tester.Frame()
	if err := clickCalendarButton(t, tester, "加载日历"); err != nil {
		t.Fatal(err)
	}
	waitCalendarPane(t, tester, func() bool { return snapshotCalendarPane(pane).loaded })
	if got := pane.calendarColor("pink"); got != "#F757C1" {
		t.Fatalf("日历颜色 = %q, want #F757C1", got)
	}
	if got := pane.calendarColor("nocolor"); got != "" {
		t.Fatalf("未设色日历应返回空, got %q", got)
	}
	if got := pane.calendarColor("missing"); got != "" {
		t.Fatalf("未知日历应返回空, got %q", got)
	}
}

func TestCalendarTimelineEventStaysInOwnDayColumn(t *testing.T) {
	// 官方基准：事件块只落在所属日列内。块 X 范围必须落在其日列表头
	// 的 X 范围内（表头列与时间轴列同宽对齐）。
	fixed := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC) // 周二
	monday := fixed.AddDate(0, 0, -1)
	service := &calendarReaderFake{
		calendars: []calendar.Calendar{{ID: "work", Title: "工作", Visible: true, Color: "#3370FF"}},
		instances: []calendar.EventInstance{
			{ID: "e_mon", EventID: "e1", CalendarID: "work", Summary: "周一会", Start: monday.Add(time.Hour), End: monday.Add(2 * time.Hour)},
		},
	}
	pane, err := NewCalendarPane(service, CalendarPaneOptions{Now: func() time.Time { return fixed }, Location: time.UTC})
	if err != nil {
		t.Fatal(err)
	}
	pane.mu.Lock()
	pane.timelineScroll = ui.ScrollState{Y: 0}
	pane.mu.Unlock()
	tester := ui.NewTesterWith(pane.View, 1100, 900, ui.TesterOptions{Now: fixed, Preferences: ui.Preferences{ReduceMotion: true}})
	tester.Frame()
	if err := clickCalendarButton(t, tester, "加载日历"); err != nil {
		t.Fatal(err)
	}
	waitCalendarPane(t, tester, func() bool { return snapshotCalendarPane(pane).loaded })
	tester.Frame()
	info, ok := tester.Access("日程：周一会 11:00")
	if !ok {
		t.Fatalf("缺少事件节点: %v", tester.Texts())
	}
	// 布局常量：侧栏 276 + 刻度栏 56，其余宽度 7 等分（tester 窗口 1100）。
	dayStart := float32(276 + 56)
	dayWidth := float32(1100-276-56) / 7
	left := dayStart + dayWidth // 周一是第 2 列
	if info.Bounds.X < left-2 {
		t.Fatalf("事件块左缘 %.1f 越过周一列左缘 %.1f", info.Bounds.X, left)
	}
	if right := left + dayWidth; info.Bounds.X+info.Bounds.W > right+2 {
		t.Fatalf("事件块右缘 %.1f 越过周一列右缘 %.1f", info.Bounds.X+info.Bounds.W, right)
	}
}

func TestCalendarGroupsSplitManagedAndSubscribed(t *testing.T) {
	// 官方基准：侧栏分"我管理的 / 我订阅的"；服务端对每人日历 type 都
	// 标 PRIMARY，分组依据是 Managed（创建者/OWNER）。
	calendars := []calendar.Calendar{
		{ID: "mine", Title: "羌冀亭", Managed: true, Primary: true},
		{ID: "task", Title: "我的任务", Managed: true},
		{ID: "a", Title: "陈斌"},
		{ID: "b", Title: "work", Role: "READER"},
	}
	managed, subscribed := calendarGroups(calendars, "")
	if len(managed) != 2 || managed[0].ID != "mine" || managed[1].ID != "task" {
		t.Fatalf("我管理的分组不符: %+v", managed)
	}
	// 拼音/脚本序与官方一致：拉丁名（work）排在中文之前。
	if len(subscribed) != 2 || subscribed[0].ID != "b" || subscribed[1].ID != "a" {
		t.Fatalf("我订阅的分组不符: %+v", subscribed)
	}
	// 搜索过滤
	managed, subscribed = calendarGroups(calendars, "羌")
	if len(managed) != 1 || len(subscribed) != 0 {
		t.Fatalf("搜索过滤不符: %+v, %+v", managed, subscribed)
	}
}

func TestCalendarGroupsSortsByPinyin(t *testing.T) {
	// 官方基准：我订阅的按拼音升序（陈斌、陈金强、陈思吟、成季超…）。
	calendars := []calendar.Calendar{
		{ID: "1", Title: "刘超", Managed: true},
		{ID: "2", Title: "陈斌"},
		{ID: "3", Title: "王璐"},
		{ID: "4", Title: "陈金强"},
		{ID: "5", Title: "李乐乐"},
		{ID: "6", Title: "尧冀亭", Managed: true, Primary: true},
		{ID: "7", Title: "王雨睿"},
		{ID: "8", Title: "work"},
		{ID: "9", Title: "成季超"},
	}
	managed, subscribed := calendarGroups(calendars, "")
	// 我管理的：主日历置顶，其余按拼音（尧冀亭 yao > 我的… 不涉及）。
	if len(managed) != 2 || managed[0].Title != "尧冀亭" || managed[1].Title != "刘超" {
		t.Fatalf("我管理的排序不符: %+v", managed)
	}
	// 我订阅的：逐字拼音升序（陈<成，官方基准）；拉丁名在前。
	want := []string{"work", "陈斌", "陈金强", "成季超", "李乐乐", "王璐", "王雨睿"}
	if len(subscribed) != len(want) {
		t.Fatalf("我订阅的数量不符: %+v", subscribed)
	}
	for i, item := range subscribed {
		if item.Title != want[i] {
			t.Fatalf("我订阅的排序不符: [%d] %s, want %s", i, item.Title, want[i])
		}
	}
}

func TestCalendarDisplayNameMarksResigned(t *testing.T) {
	resigned := calendar.Calendar{Title: "姜琳", OwnerResigned: true}
	active := calendar.Calendar{Title: "刘超"}
	if got := calendarDisplayName(resigned); got != "姜琳（已离职）" {
		t.Fatalf("离职显示名 = %q", got)
	}
	if got := calendarDisplayName(active); got != "刘超" {
		t.Fatalf("在职显示名 = %q", got)
	}
}
