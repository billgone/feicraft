package app

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/billgone/feicraft/internal/calendar"
)

type calendarEditorState struct {
	Event         calendar.Event
	Original      *calendar.EventInstance
	Span          string
	AttendeeInput string
}

func (p *CalendarPane) openCreateEditor() {
	p.mu.Lock()
	defer p.mu.Unlock()
	calendarID := ""
	for _, item := range p.calendars {
		if item.Visible && item.CanCreate {
			calendarID = item.ID
			break
		}
	}
	if calendarID == "" {
		p.errorText = "没有可创建日程的日历"
		p.changedLocked()
		return
	}
	start := p.now().In(p.loc).Truncate(30 * time.Minute).Add(30 * time.Minute)
	p.editor = &calendarEditorState{Event: calendar.Event{
		CalendarID: calendarID, CreatorCalendarID: calendarID, OrganizerCalendarID: calendarID,
		Start: start, End: start.Add(p.defaultDuration), Timezone: p.loc.String(),
	}}
	p.editorSaving = false
	p.editorError = ""
	p.detail = nil
	p.changedLocked()
}

func (p *CalendarPane) openEditEditor(instance calendar.EventInstance) {
	p.mu.Lock()
	defer p.mu.Unlock()
	original := instance
	event := eventFromInstance(instance)
	span := ""
	if event.Recurrence != nil {
		span = "THIS_EVENT"
	}
	p.editor = &calendarEditorState{Event: event, Original: &original, Span: span}
	p.editorSaving = false
	p.editorError = ""
	p.detail = nil
	p.changedLocked()
}

func (p *CalendarPane) openEventDetail(instance calendar.EventInstance) {
	p.mu.Lock()
	copy := instance
	p.detail = &copy
	p.selectedID = instance.ID
	p.deleteConfirm = false
	service, canLoad := p.service.(calendar.Service)
	p.changedLocked()
	p.mu.Unlock()
	if !canLoad || instance.Event != nil || instance.Key == "" {
		return
	}
	go func() {
		event, err := service.Event(context.Background(), calendar.EventRef{
			CalendarID: instance.CalendarID, Key: instance.Key, OriginalTime: instance.OriginalTime,
		})
		if err != nil {
			p.mu.Lock()
			p.errorText = "日程详情加载失败：" + err.Error()
			p.changedLocked()
			p.mu.Unlock()
			return
		}
		p.mu.Lock()
		if p.detail != nil && p.detail.ID == instance.ID {
			updated := *p.detail
			updated.Event = &event
			p.detail = &updated
			for i := range p.instances {
				if p.instances[i].ID == instance.ID {
					p.instances[i].Event = &event
				}
			}
		}
		p.changedLocked()
		p.mu.Unlock()
	}()
}

func (p *CalendarPane) viewWorkflows(c *ui.Context) {
	p.mu.RLock()
	detail, editor, settingsOpen := p.detail, p.editor, p.settingsOpen
	managerOpen, calendarEdit, calendarShare := p.calendarManagerOpen, p.calendarEdit, p.calendarShare
	p.mu.RUnlock()
	if detail != nil {
		open := true
		ui.Modal(c, &open, func() {
			p.viewEventDetail(c, detail)
		})
		if !open {
			p.mu.Lock()
			p.detail = nil
			p.changedLocked()
			p.mu.Unlock()
		}
	}
	if editor != nil {
		open := true
		ui.Modal(c, &open, func() {
			p.viewEventEditor(c, editor)
		})
		if !open {
			p.mu.Lock()
			p.editor = nil
			p.changedLocked()
			p.mu.Unlock()
		}
	}
	if settingsOpen {
		open := true
		ui.Modal(c, &open, func() {
			p.viewCalendarSettings(c)
		})
		if !open {
			p.mu.Lock()
			p.settingsOpen = false
			p.changedLocked()
			p.mu.Unlock()
		}
	}
	if managerOpen {
		open := true
		ui.Modal(c, &open, func() {
			p.viewCalendarManager(c)
		})
		if !open {
			p.mu.Lock()
			p.calendarManagerOpen = false
			p.changedLocked()
			p.mu.Unlock()
		}
	}
	if calendarEdit != nil {
		open := true
		ui.Modal(c, &open, func() {
			p.viewCalendarEdit(c, calendarEdit)
		})
		if !open {
			p.mu.Lock()
			p.calendarEdit = nil
			p.changedLocked()
			p.mu.Unlock()
		}
	}
	if calendarShare != nil {
		open := true
		ui.Modal(c, &open, func() {
			p.viewCalendarShare(c, calendarShare)
		})
		if !open {
			p.mu.Lock()
			p.calendarShare = nil
			p.changedLocked()
			p.mu.Unlock()
		}
	}
}

func (p *CalendarPane) viewEventDetail(c *ui.Context, instance *calendar.EventInstance) {
	theme := c.Theme()
	_, canWrite := p.service.(calendar.Service)
	p.mu.RLock()
	confirmDelete := p.deleteConfirm
	p.mu.RUnlock()
	event := eventFromInstance(*instance)
	if instance.Event != nil {
		event = *instance.Event
		event.Start = instance.Start
		event.End = instance.End
	}
	panel := ui.Column(c).Width(401).MaxHeight(620).Radius(12).Background(theme.Surface).Border(1, theme.Border).Padding(20).Gap(12).Label("日程详情")
	panel.Children(func() {
		ui.Row(c).Gap(8).Center().Children(func() {
			ui.Box(c).Size(10, 10).Radius(5).Background(calendarEventColor(c, event.Color))
			ui.Text(c, event.Summary).FontSize(18).FontWeight(700).TextColor(pal(c).TextPrimary).Grow(1)
			if ui.Button(c, "关闭详情").Clicked() {
				p.mu.Lock()
				p.detail = nil
				p.changedLocked()
				p.mu.Unlock()
			}
		})
		ui.Text(c, calendarEventTimeText(event)).FontSize(13).TextColor(pal(c).TextSecondary)
		if event.Location != "" {
			ui.Text(c, "地点："+event.Location).FontSize(13).TextColor(pal(c).TextPrimary)
		}
		if event.Description != "" {
			ui.Text(c, event.Description).FontSize(13).TextColor(pal(c).TextPrimary)
		}
		if event.MeetingInfo != "" {
			ui.Text(c, "会议："+event.MeetingInfo).FontSize(13).TextColor(pal(c).TextSecondary)
		}
		if len(event.Attendees) > 0 {
			ui.Text(c, fmt.Sprintf("%d 位参与人", len(event.Attendees))).FontSize(13).FontWeight(600).TextColor(pal(c).TextPrimary)
			for _, attendee := range event.Attendees {
				ui.Text(c, attendee.Name+" · "+attendee.RSVP).FontSize(12).TextColor(pal(c).TextSecondary)
			}
		}
		ui.Row(c).Gap(8).Children(func() {
			if ui.Button(c, "接受").Disabled(!canWrite).Clicked() {
				p.replyDetail(instance, "ACCEPT")
			}
			if ui.Button(c, "拒绝").Disabled(!canWrite).Clicked() {
				p.replyDetail(instance, "DECLINE")
			}
			if ui.Button(c, "待定").Disabled(!canWrite).Clicked() {
				p.replyDetail(instance, "TENTATIVE")
			}
		})
		ui.Spacer(c)
		ui.Row(c).Gap(8).Children(func() {
			if ui.Button(c, "编辑日程").Disabled(!canWrite).Clicked() {
				p.openEditEditor(*instance)
			}
			deleteLabel := "删除日程"
			if confirmDelete {
				deleteLabel = "确认删除日程"
			}
			if ui.Button(c, deleteLabel).Disabled(!canWrite).Clicked() {
				if confirmDelete {
					p.deleteDetail(instance)
				} else {
					p.mu.Lock()
					p.deleteConfirm = true
					p.changedLocked()
					p.mu.Unlock()
				}
			}
		})
	})
}

func (p *CalendarPane) viewEventEditor(c *ui.Context, editor *calendarEditorState) {
	theme := c.Theme()
	p.mu.RLock()
	saving, saveError := p.editorSaving, p.editorError
	p.mu.RUnlock()
	panel := ui.Column(c).Width(940).Height(650).Radius(12).Background(calendarBackground(c)).Border(1, theme.Border).Label("日程编辑器")
	panel.Children(func() {
		ui.Row(c).Height(52).PaddingX(16).Center().Background(theme.Surface).Children(func() {
			ui.Text(c, "创建日程").FontSize(16).FontWeight(700).TextColor(pal(c).TextPrimary)
			ui.Spacer(c)
			if ui.Button(c, "取消").Clicked() {
				p.mu.Lock()
				p.editor = nil
				p.changedLocked()
				p.mu.Unlock()
			}
			if ui.PrimaryButton(c, "保存").Disabled(saving).Clicked() {
				p.saveEditor(editor)
			}
		})
		ui.Row(c).Grow(1).FillHeight().Children(func() {
			ui.Scroll(c).Width(520).FillHeight().Padding(20).Children(func() {
				ui.Column(c).Gap(14).Children(func() {
					ui.Text(c, "添加主题").FontSize(12).TextColor(pal(c).TextMuted)
					ui.TextInput(c, &editor.Event.Summary).Label("日程主题").FillWidth()
					ui.Text(c, "参与人").FontSize(12).TextColor(pal(c).TextMuted)
					ui.TextInput(c, &editor.AttendeeInput).Label("参与人 ID").Placeholder("联系人、群组或邮箱").FillWidth()
					ui.Row(c).Gap(8).Children(func() {
						start := editor.Event.Start
						if ui.DateInput(c, &start).Label("开始日期").Changed() {
							editor.Event.Start = start
						}
						start = editor.Event.Start
						if ui.TimeInput(c, &start).Label("开始时间").Changed() {
							editor.Event.Start = start
						}
					})
					ui.Row(c).Gap(8).Children(func() {
						end := editor.Event.End
						if ui.DateInput(c, &end).Label("结束日期").Changed() {
							editor.Event.End = end
						}
						end = editor.Event.End
						if ui.TimeInput(c, &end).Label("结束时间").Changed() {
							editor.Event.End = end
						}
					})
					allDay := editor.Event.AllDay
					if ui.Checkbox(c, &allDay, "全天").Changed() {
						editor.Event.AllDay = allDay
					}
					ui.Text(c, "日历").FontSize(12).TextColor(pal(c).TextMuted)
					p.viewEditorCalendars(c, editor)
					ui.Text(c, "重复").FontSize(12).TextColor(pal(c).TextMuted)
					p.viewEditorRecurrence(c, editor)
					ui.Text(c, "提醒").FontSize(12).TextColor(pal(c).TextMuted)
					p.viewEditorReminders(c, editor)
					ui.TextInput(c, &editor.Event.Location).Label("地点").FillWidth()
					ui.Text(c, "描述").FontSize(12).TextColor(pal(c).TextMuted)
					ui.TextArea(c, &editor.Event.Description).Label("日程描述").FillWidth().Height(100)
					if saveError != "" {
						ui.Text(c, saveError).FontSize(12).TextColor(theme.Danger).Role(ui.RoleAlert)
					}
				})
			})
			ui.Column(c).Grow(1).FillHeight().Background(theme.Surface).Border(1, theme.Border).Children(func() {
				ui.Row(c).Height(52).PaddingX(12).Center().Children(func() {
					if ui.Button(c, "预览前一天").Clicked() {
						editor.Event.Start = editor.Event.Start.AddDate(0, 0, -1)
						editor.Event.End = editor.Event.End.AddDate(0, 0, -1)
					}
					ui.Text(c, editor.Event.Start.Format("1月2日")).FontWeight(600).TextColor(pal(c).TextPrimary)
					if ui.Button(c, "预览后一天").Clicked() {
						editor.Event.Start = editor.Event.Start.AddDate(0, 0, 1)
						editor.Event.End = editor.Event.End.AddDate(0, 0, 1)
					}
				})
				ui.Text(c, editor.Event.Start.Format("15:04")+" - "+editor.Event.End.Format("15:04")).Padding(16).FontSize(13).TextColor(pal(c).TextSecondary)
				ui.Text(c, "日程预览").Padding(16).FontSize(18).FontWeight(700).TextColor(pal(c).TextPrimary)
				if editor.Event.Summary != "" {
					ui.Text(c, editor.Event.Summary).Padding(16).FontSize(15).TextColor(pal(c).TextPrimary)
				}
			})
		})
	})
}

func (p *CalendarPane) viewEditorCalendars(c *ui.Context, editor *calendarEditorState) {
	p.mu.RLock()
	calendars := append([]calendar.Calendar(nil), p.calendars...)
	p.mu.RUnlock()
	ui.Row(c).Gap(6).Children(func() {
		for _, item := range calendars {
			if !item.CanCreate {
				continue
			}
			if ui.Button(c, item.Title).Disabled(editor.Event.CalendarID != item.ID).Clicked() {
				editor.Event.CalendarID = item.ID
				editor.Event.CreatorCalendarID = item.ID
				editor.Event.OrganizerCalendarID = item.ID
			}
		}
	})
}

func (p *CalendarPane) viewEditorRecurrence(c *ui.Context, editor *calendarEditorState) {
	current := ""
	if editor.Event.Recurrence != nil {
		current = editor.Event.Recurrence.Raw
	}
	options := []struct{ label, rule string }{{"不重复", ""}, {"每天", "FREQ=DAILY"}, {"每周", "FREQ=WEEKLY"}, {"每月", "FREQ=MONTHLY"}}
	ui.Row(c).Gap(6).Children(func() {
		for _, option := range options {
			if ui.Button(c, option.label).Disabled(current == option.rule).Clicked() {
				if option.rule == "" {
					editor.Event.Recurrence = nil
				} else {
					editor.Event.Recurrence = &calendar.Recurrence{Raw: option.rule}
				}
			}
		}
	})
}

func (p *CalendarPane) viewEditorReminders(c *ui.Context, editor *calendarEditorState) {
	current := time.Duration(0)
	if len(editor.Event.Reminders) > 0 {
		current = editor.Event.Reminders[0].Offset
	}
	options := []struct {
		label  string
		offset time.Duration
	}{{"无", 0}, {"5分钟", 5 * time.Minute}, {"15分钟", 15 * time.Minute}, {"30分钟", 30 * time.Minute}}
	ui.Row(c).Gap(6).Children(func() {
		for _, option := range options {
			if ui.Button(c, option.label).Disabled(current == option.offset).Clicked() {
				editor.Event.Reminders = nil
				if option.offset > 0 {
					editor.Event.Reminders = []calendar.Reminder{{Kind: "POPUP", Offset: option.offset}}
				}
			}
		}
	})
}

func (p *CalendarPane) saveEditor(editor *calendarEditorState) {
	p.mu.Lock()
	if p.editorSaving {
		p.mu.Unlock()
		return
	}
	p.mu.Unlock()
	if strings.TrimSpace(editor.Event.Summary) == "" {
		p.setEditorError("日程主题不能为空")
		return
	}
	if editor.Event.Start.IsZero() || editor.Event.End.IsZero() || !editor.Event.End.After(editor.Event.Start) {
		p.setEditorError("日程时间范围无效")
		return
	}
	if strings.TrimSpace(editor.AttendeeInput) != "" {
		for _, id := range strings.Split(editor.AttendeeInput, ",") {
			id = strings.TrimSpace(id)
			if id != "" {
				editor.Event.Attendees = append(editor.Event.Attendees, calendar.Attendee{ID: id, Name: id, Required: true, RSVP: "NEEDS_ACTION"})
			}
		}
		editor.AttendeeInput = ""
	}
	service, ok := p.service.(calendar.Service)
	if !ok {
		p.setEditorError("当前日历服务不支持写操作")
		return
	}
	eventToSave := editor.Event
	options := calendar.SaveOptions{Span: editor.Span}
	if editor.Original != nil {
		originalInstance := *editor.Original
		originalEvent := eventFromInstance(originalInstance)
		options.OriginalEvent = &originalEvent
		options.Instance = &originalInstance
	}
	p.mu.Lock()
	p.editorSaving = true
	p.editorError = ""
	p.changedLocked()
	p.mu.Unlock()
	go func() {
		saved, err := service.SaveEvent(context.Background(), eventToSave, options)
		if err != nil {
			p.mu.Lock()
			if p.editor == editor {
				p.editorSaving = false
				p.editorError = "日程保存失败：" + err.Error()
			}
			p.changedLocked()
			p.mu.Unlock()
			return
		}
		p.mu.Lock()
		if p.editor == editor {
			p.editor = nil
		}
		p.editorSaving = false
		p.editorError = ""
		replaced := false
		for i := range p.instances {
			if p.instances[i].EventID == saved.ID || p.instances[i].ID == saved.ID {
				instance := p.instances[i]
				instance.Event = &saved
				instance.Summary = saved.Summary
				instance.Start = saved.Start
				instance.End = saved.End
				instance.Location = saved.Location
				instance.AllDay = saved.AllDay
				instance.Color = saved.Color
				p.instances[i] = instance
				replaced = true
			}
		}
		if !replaced {
			p.instances = append(p.instances, calendar.EventInstance{
				ID: saved.ID, EventID: saved.ID, CalendarID: saved.CalendarID, Summary: saved.Summary,
				Start: saved.Start, End: saved.End, Timezone: saved.Timezone, AllDay: saved.AllDay,
				Color: saved.Color, Event: &saved, Key: saved.Key, OriginalTime: saved.OriginalTime,
			})
		}
		p.changedLocked()
		p.mu.Unlock()
		p.Load()
	}()
}

func (p *CalendarPane) setEditorError(message string) {
	p.mu.Lock()
	p.editorError = message
	p.changedLocked()
	p.mu.Unlock()
}

func (p *CalendarPane) replyDetail(instance *calendar.EventInstance, status string) {
	service, ok := p.service.(calendar.Service)
	if !ok {
		return
	}
	go func() {
		err := service.SetRSVP(context.Background(), calendar.RSVPRequest{
			CalendarID: instance.CalendarID, Key: instance.Key, OriginalTime: instance.OriginalTime, Status: status,
		})
		p.mu.Lock()
		if err != nil {
			p.errorText = "日程回复失败：" + err.Error()
		} else if p.detail != nil && p.detail.ID == instance.ID {
			p.detail.RSVP = status
		}
		p.changedLocked()
		p.mu.Unlock()
	}()
}

func (p *CalendarPane) deleteDetail(instance *calendar.EventInstance) {
	service, ok := p.service.(calendar.Service)
	if !ok {
		return
	}
	event := eventFromInstance(*instance)
	span := ""
	if event.Recurrence != nil {
		span = "THIS_EVENT"
	}
	go func() {
		err := service.DeleteEvent(context.Background(), calendar.DeleteOptions{Event: &event, Instance: instance, Span: span})
		p.mu.Lock()
		if err != nil {
			p.errorText = "日程删除失败：" + err.Error()
		} else {
			p.detail = nil
			for i := range p.instances {
				if p.instances[i].ID == instance.ID {
					p.instances = append(p.instances[:i], p.instances[i+1:]...)
					break
				}
			}
		}
		p.changedLocked()
		p.mu.Unlock()
	}()
}

func (p *CalendarPane) viewCalendarSettings(c *ui.Context) {
	theme := c.Theme()
	panel := ui.Column(c).Width(720).Height(560).Radius(12).Background(theme.Surface).Border(1, theme.Border).Label("日历设置")
	panel.Children(func() {
		ui.Row(c).Height(52).PaddingX(16).Center().Children(func() {
			ui.Text(c, "日历设置").FontSize(16).FontWeight(700).TextColor(pal(c).TextPrimary)
			ui.Spacer(c)
			if ui.Button(c, "关闭设置").Clicked() {
				p.mu.Lock()
				p.settingsOpen = false
				p.changedLocked()
				p.mu.Unlock()
			}
		})
		ui.Scroll(c).Grow(1).Padding(20).Children(func() {
			ui.Column(c).Gap(18).Children(func() {
				ui.Text(c, "日程默认时长").FontSize(14).FontWeight(600).TextColor(pal(c).TextPrimary)
				ui.Row(c).Gap(8).Children(func() {
					for _, option := range []struct {
						label string
						value time.Duration
					}{{"15分钟", 15 * time.Minute}, {"30分钟", 30 * time.Minute}, {"1小时", time.Hour}} {
						if ui.Button(c, option.label).Disabled(p.defaultDuration == option.value).Clicked() {
							p.mu.Lock()
							p.defaultDuration = option.value
							p.changedLocked()
							p.mu.Unlock()
						}
					}
				})
				ui.Text(c, "每周的第一天").FontSize(14).FontWeight(600).TextColor(pal(c).TextPrimary)
				ui.Row(c).Gap(8).Children(func() {
					for _, option := range []struct {
						label string
						value time.Weekday
					}{{"周一", time.Monday}, {"周日", time.Sunday}} {
						if ui.Button(c, option.label).Disabled(p.weekStart == option.value).Clicked() {
							p.mu.Lock()
							p.weekStart = option.value
							p.changedLocked()
							p.mu.Unlock()
						}
					}
				})
				showWeekends := p.showWeekends
				if ui.Checkbox(c, &showWeekends, "显示周末").Changed() {
					p.mu.Lock()
					p.showWeekends = showWeekends
					p.changedLocked()
					p.mu.Unlock()
				}
				ui.Text(c, "日程颜色").FontSize(14).FontWeight(600).TextColor(pal(c).TextPrimary)
				ui.Row(c).Gap(8).Children(func() {
					if ui.Button(c, "现代（彩色文字）").Disabled(p.eventStyle == "modern").Clicked() {
						p.mu.Lock()
						p.eventStyle = "modern"
						p.changedLocked()
						p.mu.Unlock()
					}
					if ui.Button(c, "经典（白色文字）").Disabled(p.eventStyle == "classic").Clicked() {
						p.mu.Lock()
						p.eventStyle = "classic"
						p.changedLocked()
						p.mu.Unlock()
					}
				})
				ui.Text(c, "当前设备时区："+p.loc.String()).FontSize(13).TextColor(pal(c).TextSecondary)
			})
		})
	})
}

func (p *CalendarPane) runSearch(query string) {
	query = strings.TrimSpace(query)
	if query == "" {
		p.setEditorError("日历搜索关键词不能为空")
		return
	}
	service, ok := p.service.(calendar.Service)
	if !ok {
		p.mu.Lock()
		p.errorText = "当前日历服务不支持搜索"
		p.changedLocked()
		p.mu.Unlock()
		return
	}
	p.mu.Lock()
	p.searchActive = true
	p.eventQuery = query
	p.changedLocked()
	p.mu.Unlock()
	go func() {
		page, err := service.Search(context.Background(), calendar.SearchQuery{Query: query, Timezone: p.loc.String()})
		p.mu.Lock()
		if err != nil {
			p.errorText = "日历搜索失败：" + err.Error()
		} else {
			p.searchResults = append([]calendar.EventInstance(nil), page.Instances...)
		}
		p.changedLocked()
		p.mu.Unlock()
	}()
}

func (p *CalendarPane) viewSearchResults(c *ui.Context, instances []calendar.EventInstance) {
	ui.Scroll(c).Grow(1).FillHeight().Padding(16).Children(func() {
		ui.Column(c).Gap(8).Children(func() {
			ui.Text(c, "搜索结果").FontSize(16).FontWeight(700).TextColor(pal(c).TextPrimary)
			if len(instances) == 0 {
				ui.Text(c, "没有匹配的日程").Padding(16).TextColor(pal(c).TextMuted)
			}
			for _, instance := range instances {
				if ui.Button(c, instance.Summary+" "+instance.Start.Format("01-02 15:04")).Clicked() {
					p.openEventDetail(instance)
				}
			}
		})
	})
}

type calendarCalendarEditState struct {
	Item calendar.Calendar
}

type calendarShareState struct {
	CalendarID string
	MemberID   string
	Kind       string
	Role       string
}

func (p *CalendarPane) openCalendarEdit(item calendar.Calendar) {
	p.mu.Lock()
	p.calendarEdit = &calendarCalendarEditState{Item: item}
	p.calendarManagerOpen = false
	p.calendarEditSaving = false
	p.calendarEditError = ""
	p.changedLocked()
	p.mu.Unlock()
}

func (p *CalendarPane) viewCalendarManager(c *ui.Context) {
	theme := c.Theme()
	p.mu.RLock()
	calendars := append([]calendar.Calendar(nil), p.calendars...)
	p.mu.RUnlock()
	panel := ui.Column(c).Width(620).Height(520).Radius(12).Background(theme.Surface).Border(1, theme.Border).Label("日历管理")
	panel.Children(func() {
		ui.Row(c).Height(52).PaddingX(16).Center().Children(func() {
			ui.Text(c, "日历管理").FontSize(16).FontWeight(700).TextColor(pal(c).TextPrimary)
			ui.Spacer(c)
			if ui.Button(c, "关闭日历管理").Clicked() {
				p.mu.Lock()
				p.calendarManagerOpen = false
				p.changedLocked()
				p.mu.Unlock()
			}
		})
		ui.Scroll(c).Grow(1).Padding(16).Children(func() {
			ui.Column(c).Gap(8).Children(func() {
				for _, item := range calendars {
					ui.Row(c).Height(44).Gap(8).Center().Padding(8).Border(1, theme.Border).Radius(8).Children(func() {
						ui.Box(c).Size(10, 10).Radius(5).Background(calendarEventColor(c, item.Color))
						ui.Text(c, item.Title).Grow(1).FontSize(14).TextColor(pal(c).TextPrimary)
						if ui.Button(c, "编辑日历").Clicked() {
							p.openCalendarEdit(item)
						}
						if ui.Button(c, "分享日历").Disabled(!item.CanShare).Clicked() {
							p.mu.Lock()
							p.calendarShare = &calendarShareState{CalendarID: item.ID, Kind: "USER", Role: "READER"}
							p.calendarManagerOpen = false
							p.calendarShareSaving = false
							p.calendarShareError = ""
							p.changedLocked()
							p.mu.Unlock()
						}
						if ui.Button(c, "删除日历").Disabled(!item.CanDelete).Clicked() {
							p.mu.Lock()
							p.calendarEdit = &calendarCalendarEditState{Item: item}
							p.calendarManagerOpen = false
							p.calendarEditSaving = false
							p.calendarEditError = ""
							p.changedLocked()
							p.mu.Unlock()
						}
					})
				}
			})
		})
	})
}

func (p *CalendarPane) viewCalendarEdit(c *ui.Context, state *calendarCalendarEditState) {
	theme := c.Theme()
	p.mu.RLock()
	saving, saveError := p.calendarEditSaving, p.calendarEditError
	p.mu.RUnlock()
	panel := ui.Column(c).Width(520).Height(480).Radius(12).Background(theme.Surface).Border(1, theme.Border).Label("编辑日历")
	panel.Children(func() {
		ui.Row(c).Height(52).PaddingX(16).Center().Children(func() {
			ui.Text(c, "编辑日历").FontSize(16).FontWeight(700).TextColor(pal(c).TextPrimary)
			ui.Spacer(c)
			if ui.Button(c, "取消日历编辑").Clicked() {
				p.mu.Lock()
				p.calendarEdit = nil
				p.changedLocked()
				p.mu.Unlock()
			}
			if ui.PrimaryButton(c, "保存日历").Disabled(saving).Clicked() {
				p.saveCalendarEdit(state)
			}
		})
		ui.Scroll(c).Grow(1).Padding(20).Children(func() {
			ui.Column(c).Gap(14).Children(func() {
				ui.TextInput(c, &state.Item.Title).Label("日历名称").FillWidth()
				ui.TextInput(c, &state.Item.Description).Label("日历描述").FillWidth()
				ui.TextInput(c, &state.Item.Timezone).Label("日历时区").FillWidth()
				ui.TextInput(c, &state.Item.Color).Label("日历颜色").Placeholder("#3370FF").FillWidth()
				if saveError != "" {
					ui.Text(c, saveError).FontSize(12).TextColor(theme.Danger).Role(ui.RoleAlert)
				}
				if state.Item.ID != "" {
					if ui.Button(c, "确认删除日历").Disabled(!state.Item.CanDelete || saving).Clicked() {
						p.deleteCalendarEdit(state)
					}
				}
			})
		})
	})
}

func (p *CalendarPane) saveCalendarEdit(state *calendarCalendarEditState) {
	service, ok := p.service.(calendar.Service)
	if !ok {
		return
	}
	item := state.Item
	p.mu.Lock()
	p.calendarEditSaving = true
	p.calendarEditError = ""
	p.changedLocked()
	p.mu.Unlock()
	go func() {
		saved, err := service.SaveCalendar(context.Background(), item)
		p.mu.Lock()
		if err != nil {
			p.calendarEditSaving = false
			p.calendarEditError = "日历保存失败：" + err.Error()
		} else {
			replaced := false
			for i := range p.calendars {
				if p.calendars[i].ID == saved.ID {
					p.calendars[i] = saved
					replaced = true
				}
			}
			if !replaced {
				p.calendars = append(p.calendars, saved)
			}
			p.calendarEdit = nil
			p.calendarEditSaving = false
			p.calendarEditError = ""
		}
		p.changedLocked()
		p.mu.Unlock()
	}()
}

func (p *CalendarPane) deleteCalendarEdit(state *calendarCalendarEditState) {
	service, ok := p.service.(calendar.Service)
	if !ok || state.Item.ID == "" {
		return
	}
	p.mu.Lock()
	p.calendarEditSaving = true
	p.calendarEditError = ""
	p.changedLocked()
	p.mu.Unlock()
	go func() {
		err := service.DeleteCalendar(context.Background(), state.Item.ID)
		p.mu.Lock()
		if err != nil {
			p.calendarEditSaving = false
			p.calendarEditError = "日历删除失败：" + err.Error()
		} else {
			for i := range p.calendars {
				if p.calendars[i].ID == state.Item.ID {
					p.calendars = append(p.calendars[:i], p.calendars[i+1:]...)
					break
				}
			}
			p.calendarEdit = nil
			p.calendarEditSaving = false
			p.calendarEditError = ""
		}
		p.changedLocked()
		p.mu.Unlock()
	}()
}

func (p *CalendarPane) viewCalendarShare(c *ui.Context, state *calendarShareState) {
	theme := c.Theme()
	p.mu.RLock()
	saving, shareError := p.calendarShareSaving, p.calendarShareError
	p.mu.RUnlock()
	panel := ui.Column(c).Width(460).Height(360).Radius(12).Background(theme.Surface).Border(1, theme.Border).Label("分享日历")
	panel.Children(func() {
		ui.Row(c).Height(52).PaddingX(16).Center().Children(func() {
			ui.Text(c, "分享日历").FontSize(16).FontWeight(700).TextColor(pal(c).TextPrimary)
			ui.Spacer(c)
			if ui.Button(c, "关闭分享").Clicked() {
				p.mu.Lock()
				p.calendarShare = nil
				p.changedLocked()
				p.mu.Unlock()
			}
		})
		ui.Column(c).Grow(1).Padding(20).Gap(12).Children(func() {
			ui.TextInput(c, &state.MemberID).Label("成员 ID").FillWidth()
			ui.Row(c).Gap(8).Children(func() {
				if ui.Button(c, "用户").Disabled(state.Kind == "USER").Clicked() {
					state.Kind = "USER"
				}
				if ui.Button(c, "群组").Disabled(state.Kind == "GROUP").Clicked() {
					state.Kind = "GROUP"
				}
			})
			ui.Row(c).Gap(8).Children(func() {
				for _, role := range []string{"READER", "WRITER", "OWNER"} {
					if ui.Button(c, role).Disabled(state.Role == role).Clicked() {
						state.Role = role
					}
				}
			})
			if shareError != "" {
				ui.Text(c, shareError).FontSize(12).TextColor(theme.Danger).Role(ui.RoleAlert)
			}
			ui.Spacer(c)
			if ui.PrimaryButton(c, "确认分享").Disabled(saving).Clicked() {
				p.submitCalendarShare(state)
			}
		})
	})
}

func (p *CalendarPane) submitCalendarShare(state *calendarShareState) {
	service, ok := p.service.(calendar.Service)
	if !ok {
		return
	}
	p.mu.Lock()
	p.calendarShareSaving = true
	p.calendarShareError = ""
	p.changedLocked()
	p.mu.Unlock()
	go func() {
		err := service.ShareCalendar(context.Background(), state.CalendarID, []calendar.CalendarShareMember{{ID: state.MemberID, Kind: state.Kind, AccessRole: state.Role}})
		p.mu.Lock()
		if err != nil {
			p.calendarShareSaving = false
			p.calendarShareError = "日历分享失败：" + err.Error()
		} else {
			p.calendarShare = nil
			p.calendarShareSaving = false
			p.calendarShareError = ""
		}
		p.changedLocked()
		p.mu.Unlock()
	}()
}

func calendarEventColor(c *ui.Context, value string) ui.Color {
	if value == "" {
		return pal(c).Accent
	}
	return ui.Hex(value)
}

func calendarEventTimeText(event calendar.Event) string {
	if event.AllDay {
		return event.Start.Format("2006年1月2日") + " 全天"
	}
	return event.Start.Format("2006年1月2日 15:04") + " - " + event.End.Format("15:04")
}
