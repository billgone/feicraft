package app

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/mozillazg/go-pinyin"
	"github.com/billgone/feicraft/internal/calendar"
)

// CalendarPaneOptions 固定日历视图的时钟、时区与周起始日，供生产与 ui.Tester 共用。
type CalendarPaneOptions struct {
	Now       func() time.Time
	Location  *time.Location
	WeekStart time.Weekday
}

// CalendarPane 是可独立挂载的原生日历组件；账号切换必须调用 Reset。
type CalendarPane struct {
	service   calendar.Reader
	now       func() time.Time
	loc       *time.Location
	weekStart time.Weekday
	onChange  func()

	mu                  sync.RWMutex
	generation          int
	anchor              time.Time
	view                calendar.ViewKind
	calendars           []calendar.Calendar
	instances           []calendar.EventInstance
	loaded              bool
	loading             bool
	errorText           string
	discards            int
	calendarQuery       string
	drag                *calendarDragUI
	selectedID          string
	detail              *calendar.EventInstance
	editor              *calendarEditorState
	editorSaving        bool
	editorError         string
	settingsOpen        bool
	defaultDuration     time.Duration
	showWeekends        bool
	eventStyle          string
	eventQuery          string
	searchResults       []calendar.EventInstance
	searchActive        bool
	calendarManagerOpen bool
	calendarEdit        *calendarCalendarEditState
	calendarShare       *calendarShareState
	calendarEditSaving  bool
	calendarEditError   string
	calendarShareSaving bool
	calendarShareError  string
	deleteConfirm       bool
	timelineScroll      ui.ScrollState
}

type calendarDragUI struct {
	base   calendar.DragState
	totalY float32
	moved  bool
}

// NewCalendarPane 创建原生日历窗格，不创建窗口，也不在构造时访问网络。
func NewCalendarPane(service calendar.Reader, options CalendarPaneOptions) (*CalendarPane, error) {
	if service == nil {
		return nil, errors.New("日历服务未配置")
	}
	now := options.Now
	if now == nil {
		now = time.Now
	}
	loc := options.Location
	if loc == nil {
		loc = time.Local
	}
	weekStart := options.WeekStart
	if weekStart < time.Sunday || weekStart > time.Saturday {
		weekStart = time.Monday
	}
	anchor := now().In(loc)
	return &CalendarPane{service: service, now: now, loc: loc, weekStart: weekStart, anchor: anchor, view: calendar.ViewWeek, defaultDuration: 30 * time.Minute, showWeekends: true, eventStyle: "modern", timelineScroll: ui.ScrollState{Y: 10 * calendarPixelsPerHour}}, nil
}

// SetChangeHandler 注册视图状态变化回调，由原生壳用于请求重绘。
func (p *CalendarPane) SetChangeHandler(handler func()) {
	p.mu.Lock()
	p.onChange = handler
	p.mu.Unlock()
}

func (p *CalendarPane) changedLocked() {
	handler := p.onChange
	if handler != nil {
		handler()
	}
}

// Load 加载日历与当前可见范围；重复调用在加载期间单飞。
func (p *CalendarPane) Load() {
	p.mu.Lock()
	if p.loading {
		p.mu.Unlock()
		return
	}
	p.loading = true
	p.errorText = ""
	generation := p.generation
	anchor, view, loc, weekStart := p.anchor, p.view, p.loc, p.weekStart
	p.changedLocked()
	p.mu.Unlock()

	visible, err := calendar.VisibleRange(anchor, view, weekStart, loc)
	if err != nil {
		p.mu.Lock()
		p.loading = false
		p.errorText = "日历加载失败：" + err.Error()
		p.changedLocked()
		p.mu.Unlock()
		return
	}
	go func() {
		calendars, err := p.service.Calendars(context.Background())
		if err == nil {
			var instances []calendar.EventInstance
			instances, err = p.service.Instances(context.Background(), calendar.InstanceQuery{Range: visible, Timezone: loc.String()})
			if err == nil {
				p.mu.Lock()
				if p.generation != generation {
					p.discards++
					p.mu.Unlock()
					return
				}
				p.calendars = append([]calendar.Calendar(nil), calendars...)
				p.instances = append([]calendar.EventInstance(nil), instances...)
				p.loaded = true
				p.loading = false
				p.errorText = ""
				p.changedLocked()
				p.mu.Unlock()
				return
			}
		}
		p.mu.Lock()
		if p.generation != generation {
			p.discards++
			p.mu.Unlock()
			return
		}
		p.loading = false
		p.errorText = "日历加载失败：" + err.Error()
		p.changedLocked()
		p.mu.Unlock()
	}()
}

// Reset 清空账号数据并使在途旧请求失效。
func (p *CalendarPane) Reset() {
	p.mu.Lock()
	p.generation++
	p.calendars = nil
	p.instances = nil
	p.loaded = false
	p.loading = false
	p.errorText = ""
	p.anchor = p.now().In(p.loc)
	p.view = calendar.ViewWeek
	p.calendarQuery = ""
	p.drag = nil
	p.selectedID = ""
	p.detail = nil
	p.editor = nil
	p.editorSaving = false
	p.editorError = ""
	p.settingsOpen = false
	p.defaultDuration = 30 * time.Minute
	p.showWeekends = true
	p.eventStyle = "modern"
	p.eventQuery = ""
	p.searchResults = nil
	p.searchActive = false
	p.calendarManagerOpen = false
	p.calendarEdit = nil
	p.calendarShare = nil
	p.calendarEditSaving = false
	p.calendarEditError = ""
	p.calendarShareSaving = false
	p.calendarShareError = ""
	p.deleteConfirm = false
	p.changedLocked()
	p.mu.Unlock()
}

// SetView 切换主视图并保持锚点日期。
func (p *CalendarPane) SetView(view calendar.ViewKind) {
	switch view {
	case calendar.ViewMonth, calendar.ViewWeek, calendar.ViewDay, calendar.ViewAgenda:
	default:
		return
	}
	p.mu.Lock()
	if p.view == view {
		p.mu.Unlock()
		return
	}
	p.view = view
	reload := p.loaded
	p.changedLocked()
	p.mu.Unlock()
	if reload {
		p.Load()
	}
}

// Navigate 按当前视图移动前后段。
func (p *CalendarPane) Navigate(delta int) {
	if delta == 0 {
		return
	}
	p.mu.Lock()
	switch p.view {
	case calendar.ViewMonth:
		p.anchor = p.anchor.AddDate(0, delta, 0)
	case calendar.ViewWeek:
		p.anchor = p.anchor.AddDate(0, 0, delta*7)
	default:
		p.anchor = p.anchor.AddDate(0, 0, delta)
	}
	reload := p.loaded
	p.changedLocked()
	p.mu.Unlock()
	if reload {
		p.Load()
	}
}

// Today 回到注入时钟的今天。
func (p *CalendarPane) Today() {
	p.mu.Lock()
	p.anchor = p.now().In(p.loc)
	reload := p.loaded
	p.changedLocked()
	p.mu.Unlock()
	if reload {
		p.Load()
	}
}

// SelectDate 选择迷你日历中的日期。
func (p *CalendarPane) SelectDate(date time.Time) {
	if date.IsZero() {
		return
	}
	p.mu.Lock()
	p.anchor = date.In(p.loc)
	reload := p.loaded
	p.changedLocked()
	p.mu.Unlock()
	if reload {
		p.Load()
	}
}

// View 返回可交给 MyGo 或 ui.Tester 的生产视图。
func (p *CalendarPane) View(c *ui.Context) {
	p.mu.RLock()
	anchor, view := p.anchor, p.view
	calendars := append([]calendar.Calendar(nil), p.calendars...)
	instances := calendar.FilterInstances(p.instances, p.calendars, "")
	loaded, loading, errorText := p.loaded, p.loading, p.errorText
	searchActive := p.searchActive
	searchResults := append([]calendar.EventInstance(nil), p.searchResults...)
	loc, weekStart := p.loc, p.weekStart
	p.mu.RUnlock()
	theme := c.Theme()
	ui.Column(c).Fill().Gap(0).Background(calendarBackground(c)).Children(func() {
		p.viewTabs(c)
		ui.Row(c).Grow(1).FillHeight().Gap(0).Children(func() {
			p.viewSidebar(c, anchor, calendars, loc)
			ui.Column(c).Grow(1).FillHeight().Gap(0).Children(func() {
				p.viewToolbar(c, anchor, view)
				ui.Text(c, calendarViewLabel(view)).Key("calendar-view-state").Height(0).Opacity(0).Role(ui.RoleStatus)
				if errorText != "" {
					ui.Text(c, errorText).Padding(12).TextColor(theme.Danger).Role(ui.RoleAlert)
				}
				if loading {
					ui.Text(c, "日历加载中…").Padding(12).TextColor(pal(c).TextMuted).Role(ui.RoleStatus)
				}
				if !loaded && !loading {
					ui.Column(c).Grow(1).Center().Gap(8).Children(func() {
						ui.Text(c, "尚未加载日历").TextColor(pal(c).TextMuted)
						if ui.Button(c, "加载日历").Clicked() {
							p.Load()
						}
					})
					return
				}
				if !loaded {
					return
				}
				if searchActive {
					p.viewSearchResults(c, searchResults)
					return
				}
				switch view {
				case calendar.ViewMonth:
					p.viewMonth(c, anchor, instances, weekStart, loc)
				case calendar.ViewWeek, calendar.ViewDay:
					p.viewTimeline(c, anchor, view, instances, weekStart, loc)
				case calendar.ViewAgenda:
					p.viewAgenda(c, anchor, instances, loc)
				}
			})
		})
		p.viewWorkflows(c)
	})
}

func (p *CalendarPane) viewTabs(c *ui.Context) {
	theme := c.Theme()
	_, canWrite := p.service.(calendar.Service)
	ui.Row(c).Height(52).PaddingX(16).Gap(24).Center().Background(theme.Surface).Children(func() {
		ui.Text(c, "日历").FontSize(16).FontWeight(700).TextColor(pal(c).TextPrimary)
		ui.Button(c, "会议室").Disabled(true)
		ui.Button(c, "预约活动").Disabled(true)
		ui.Spacer(c)
		if ui.Button(c, "创建日程").Disabled(!canWrite).Clicked() && canWrite {
			p.openCreateEditor()
		}
		if ui.Button(c, "日历设置").Clicked() {
			p.mu.Lock()
			p.settingsOpen = true
			p.changedLocked()
			p.mu.Unlock()
		}
	})
}

func (p *CalendarPane) viewToolbar(c *ui.Context, anchor time.Time, view calendar.ViewKind) {
	theme := c.Theme()
	ui.Row(c).Height(56).PaddingX(12).Gap(8).Center().Background(theme.Surface).Children(func() {
		if ui.Button(c, "今天").Clicked() {
			p.Today()
		}
		if ui.Button(c, "上一段").Clicked() {
			p.Navigate(-1)
		}
		if ui.Button(c, "下一段").Clicked() {
			p.Navigate(1)
		}
		ui.Text(c, calendarAnchorTitle(anchor, view, p.weekStart)).FontSize(16).FontWeight(600).TextColor(pal(c).TextPrimary)
		ui.Spacer(c)
		p.mu.RLock()
		query := p.eventQuery
		p.mu.RUnlock()
		search := ui.SearchField(c, &query).Label("搜索日程").Placeholder("搜索日程").Width(220)
		if search.Changed() {
			p.mu.Lock()
			p.eventQuery = query
			p.mu.Unlock()
		}
		if search.Submitted() {
			p.runSearch(query)
		}
		if p.searchActive && ui.Button(c, "清除搜索").Clicked() {
			p.mu.Lock()
			p.searchActive = false
			p.searchResults = nil
			p.eventQuery = ""
			p.changedLocked()
			p.mu.Unlock()
		}
		for _, item := range []struct {
			label string
			view  calendar.ViewKind
		}{{"月", calendar.ViewMonth}, {"周", calendar.ViewWeek}, {"日", calendar.ViewDay}, {"日程", calendar.ViewAgenda}} {
			if ui.Button(c, item.label).Clicked() {
				p.SetView(item.view)
			}
		}
	})
}

// ToggleCalendar 切换日历显隐；可见实例由 FilterInstances 即时重算。
func (p *CalendarPane) ToggleCalendar(id string, visible bool) {
	p.mu.Lock()
	for i := range p.calendars {
		if p.calendars[i].ID == id {
			p.calendars[i].Visible = visible
		}
	}
	p.changedLocked()
	p.mu.Unlock()
}

func (p *CalendarPane) setCalendarQuery(query string) {
	p.mu.Lock()
	p.calendarQuery = query
	p.changedLocked()
	p.mu.Unlock()
}

func (p *CalendarPane) viewSidebar(c *ui.Context, anchor time.Time, calendars []calendar.Calendar, loc *time.Location) {
	theme := c.Theme()
	query := p.calendarQuery
	_, canWrite := p.service.(calendar.Service)
	ui.Column(c).Width(276).FillHeight().Padding(12).Gap(10).Background(theme.Surface).Border(1, theme.Border).Children(func() {
		p.viewMiniMonth(c, anchor, loc)
		if ui.SearchField(c, &query).Label("搜索日历").Placeholder("搜索联系人、公共日历").Changed() {
			p.setCalendarQuery(query)
		}
		ui.Row(c).Gap(6).Children(func() {
			if ui.Button(c, "添加日历").Disabled(!canWrite).Clicked() {
				p.openCalendarEdit(calendar.Calendar{Timezone: p.loc.String(), Visible: true, Color: "#3370FF"})
			}
			if ui.Button(c, "管理日历").Disabled(!canWrite).Clicked() {
				p.mu.Lock()
				p.calendarManagerOpen = true
				p.changedLocked()
				p.mu.Unlock()
			}
		})
		managed, subscribed := calendarGroups(calendars, query)
		p.viewCalendarGroup(c, "我管理的", managed)
		p.viewCalendarGroup(c, "我订阅的", subscribed)
	})
}

func (p *CalendarPane) viewMiniMonth(c *ui.Context, anchor time.Time, loc *time.Location) {
	theme := c.Theme()
	visible, err := calendar.VisibleRange(anchor, calendar.ViewMonth, p.weekStart, loc)
	if err != nil {
		ui.Text(c, "迷你日历范围错误").Role(ui.RoleAlert)
		return
	}
	days := int(visible.End.Sub(visible.Start).Hours() / 24)
	ui.Column(c).Gap(6).Children(func() {
		ui.Row(c).Height(28).Center().Gap(4).Children(func() {
			ui.Text(c, fmt.Sprintf("%d年%d月", anchor.Year(), anchor.Month())).FontSize(13).FontWeight(600).TextColor(pal(c).TextPrimary).SingleLine()
			ui.Spacer(c)
			// 官方基准：小号箭头按钮；长文本按钮会把标题挤到换行。
			if calendarChevronButton(c, "迷你日历上个月", "<") {
				p.SelectDate(anchor.AddDate(0, -1, 0))
			}
			if calendarChevronButton(c, "迷你日历下个月", ">") {
				p.SelectDate(anchor.AddDate(0, 1, 0))
			}
		})
		ui.Row(c).Children(func() {
			for i := 0; i < 7; i++ {
				day := (int(p.weekStart) + i) % 7
				ui.Text(c, calendarWeekdayName(time.Weekday(day))).Grow(1).Center().FontSize(10).TextColor(pal(c).TextMuted)
			}
		})
		for week := 0; week < days/7; week++ {
			ui.Row(c).Children(func() {
				for weekday := 0; weekday < 7; weekday++ {
					date := visible.Start.AddDate(0, 0, week*7+weekday)
					selected := sameCalendarDay(date, anchor)
					today := sameCalendarDay(date, p.now().In(loc))
					inMonth := date.Month() == anchor.Month()
					element := ui.ButtonBase(c).Grow(1).Height(24).Radius(4).Label(fmt.Sprintf("选择%d月%d日", date.Month(), date.Day()))
					if selected {
						element.Background(theme.SurfacePressed)
					}
					element.Children(func() {
						color := pal(c).TextPrimary
						if !inMonth {
							color = pal(c).TextMuted
						}
						if today {
							color = pal(c).Accent
						}
						ui.Text(c, fmt.Sprintf("%d", date.Day())).FontSize(11).FontWeight(600).TextColor(color)
					})
					if element.Clicked() {
						p.SelectDate(date)
					}
				}
			})
		}
	})
}

func (p *CalendarPane) viewCalendarGroup(c *ui.Context, title string, calendars []calendar.Calendar) {
	if len(calendars) == 0 {
		return
	}
	ui.Column(c).Gap(2).Children(func() {
		ui.Text(c, "▾ "+title).FontSize(12).FontWeight(600).TextColor(pal(c).TextSecondary)
		for _, item := range calendars {
			visible := item.Visible
			ui.Row(c).Height(30).Gap(8).Center().PaddingX(4).Children(func() {
				// 官方基准：彩色勾选框在名字左侧，勾选态填充日历色。
				color := pal(c).Accent
				if item.Color != "" {
					color = ui.Hex(item.Color)
				}
				box := ui.ButtonBase(c).Size(16, 16).Radius(3).Label("日历可见：" + item.Title)
				box.Draw(func(painter *ui.Painter, rect ui.Rect) {
					if visible {
						painter.Fill(rect, color, 3)
						check := ui.Hex("#FFFFFF")
						painter.Line(rect.X+3, rect.Y+8, rect.X+6, rect.Y+11, 1.6, check)
						painter.Line(rect.X+6, rect.Y+11, rect.X+12, rect.Y+4, 1.6, check)
					} else {
						painter.Line(rect.X, rect.Y, rect.X+rect.W, rect.Y, 1, color)
						painter.Line(rect.X+rect.W-1, rect.Y, rect.X+rect.W-1, rect.Y+rect.H, 1, color)
						painter.Line(rect.X+rect.W-1, rect.Y+rect.H-1, rect.X, rect.Y+rect.H-1, 1, color)
						painter.Line(rect.X, rect.Y+rect.H-1, rect.X, rect.Y, 1, color)
					}
				})
				if box.Clicked() {
					p.ToggleCalendar(item.ID, !visible)
				}
				titleColor := pal(c).TextPrimary
				if item.OwnerResigned {
					titleColor = pal(c).TextMuted
				}
				ui.Text(c, calendarDisplayName(item)).FontSize(12).TextColor(titleColor).SingleLine().Ellipsis("…")
			})
		}
	})
}

func calendarGroups(calendars []calendar.Calendar, query string) (managed, subscribed []calendar.Calendar) {
	query = strings.ToLower(strings.TrimSpace(query))
	for _, item := range calendars {
		if query != "" && !strings.Contains(strings.ToLower(item.Title), query) {
			continue
		}
		if item.Managed || item.Primary || strings.Contains(strings.ToLower(item.Role), "owner") || strings.Contains(strings.ToLower(item.Role), "manage") {
			managed = append(managed, item)
		} else {
			subscribed = append(subscribed, item)
		}
	}
	// 官方基准：主日历置顶，其余按标题拼音升序。
	sort.SliceStable(managed, func(i, j int) bool {
		if managed[i].Primary != managed[j].Primary {
			return managed[i].Primary
		}
		return calendarTitleLess(managed[i].Title, managed[j].Title)
	})
	sort.SliceStable(subscribed, func(i, j int) bool {
		return calendarTitleLess(subscribed[i].Title, subscribed[j].Title)
	})
	return managed, subscribed
}

var (
	calendarPinyinOnce sync.Once
	calendarPinyinArgs pinyin.Args
)

// calendarTitleLess 按中文拼音逐字升序比较标题（官方侧栏顺序）。
// 逐字比较而非整串拼接：拼接会让 "chengjichao" 排到 "chenjinqiang"
// 之前（'g' < 'j'），而官方按字比较时 陈(chen) 组整体在 成(cheng) 前。
// x/text collate 的 CLDR 表对简体字缺拼音权重（退回部首序），故用
// go-pinyin 显式转拼音；非汉字标题产生空段，排在汉字之前（官方把
// 拉丁名排在我订阅的最前）。
func calendarTitleLess(a, b string) bool {
	calendarPinyinOnce.Do(func() {
		calendarPinyinArgs = pinyin.NewArgs()
	})
	as := pinyin.Pinyin(a, calendarPinyinArgs)
	bs := pinyin.Pinyin(b, calendarPinyinArgs)
	for i := 0; i < len(as) && i < len(bs); i++ {
		sa, sb := "", ""
		if len(as[i]) > 0 {
			sa = as[i][0]
		}
		if len(bs[i]) > 0 {
			sb = bs[i][0]
		}
		if sa != sb {
			return sa < sb
		}
	}
	return len(as) < len(bs)
}

// calendarDisplayName 侧栏显示名：已离职创建者追加（已离职）标记。
func calendarDisplayName(item calendar.Calendar) string {
	if item.OwnerResigned {
		return item.Title + "（已离职）"
	}
	return item.Title
}

func (p *CalendarPane) viewMonth(c *ui.Context, anchor time.Time, instances []calendar.EventInstance, weekStart time.Weekday, loc *time.Location) {
	visible, err := calendar.VisibleRange(anchor, calendar.ViewMonth, weekStart, loc)
	if err != nil {
		ui.Text(c, "月视图范围错误："+err.Error()).Role(ui.RoleAlert)
		return
	}
	days := int(visible.End.Sub(visible.Start).Hours() / 24)
	ui.Column(c).Grow(1).FillHeight().Gap(0).Children(func() {
		ui.Row(c).Height(32).Gap(0).Children(func() {
			for i := 0; i < 7; i++ {
				day := (int(weekStart) + i) % 7
				ui.Text(c, calendarWeekdayName(time.Weekday(day))).Grow(1).Center().FontSize(12).TextColor(pal(c).TextMuted)
			}
		})
		ui.Row(c).Grow(1).FillHeight().Gap(0).Children(func() {
			for day := 0; day < days; day++ {
				date := visible.Start.AddDate(0, 0, day)
				p.viewMonthCell(c, date, anchor, instances, loc)
			}
		})
	})
}

func (p *CalendarPane) viewMonthCell(c *ui.Context, date, anchor time.Time, instances []calendar.EventInstance, loc *time.Location) {
	theme := c.Theme()
	dayStart := time.Date(date.Year(), date.Month(), date.Day(), 0, 0, 0, 0, loc)
	dayEnd := dayStart.AddDate(0, 0, 1)
	dayInstances := instancesForRange(instances, dayStart, dayEnd)
	inMonth := date.Month() == anchor.Month()
	isToday := sameCalendarDay(date, p.now().In(loc))
	ui.Column(c).Grow(1).FillHeight().Border(1, theme.Border).Padding(4).Gap(3).Children(func() {
		ui.Row(c).Height(22).Center().Children(func() {
			color := pal(c).TextPrimary
			if !inMonth {
				color = pal(c).TextMuted
			}
			if isToday {
				ui.Box(c).Size(22, 22).Radius(11).Background(pal(c).Accent).Center().Children(func() {
					ui.Text(c, fmt.Sprintf("%d", date.Day())).FontSize(12).FontWeight(700).TextColor(theme.AccentText)
				})
			} else {
				ui.Text(c, fmt.Sprintf("%d", date.Day())).FontSize(12).FontWeight(600).TextColor(color)
			}
		})
		limit := 3
		for i, instance := range dayInstances {
			if i >= limit {
				break
			}
			p.viewEventPill(c, instance, true)
		}
		if len(dayInstances) > limit {
			ui.Text(c, fmt.Sprintf("+%d 更多", len(dayInstances)-limit)).FontSize(11).TextColor(pal(c).TextMuted)
		}
	})
}

const (
	calendarPixelsPerHour  = 48.0
	calendarTimelineHeight = 24 * calendarPixelsPerHour
	calendarNowLineColor   = "#F54A45"
)

// calendarMinutesToY 把当日分钟数换算为时间轴纵向像素（官方基准：
// 事件块与刻度线严格对齐，48px/小时）。
func calendarMinutesToY(minutes float32) float32 {
	return minutes * calendarPixelsPerHour / 60
}

// calendarGMTLabel 生成官方样式的时区标签（GMT+8 / GMT+5:30 / GMT-8）。
func calendarGMTLabel(now time.Time, loc *time.Location) string {
	_, offset := now.In(loc).Zone()
	sign := "+"
	if offset < 0 {
		sign = "-"
		offset = -offset
	}
	hours := offset / 3600
	minutes := (offset % 3600) / 60
	if minutes == 0 {
		return fmt.Sprintf("GMT%s%d", sign, hours)
	}
	return fmt.Sprintf("GMT%s%d:%02d", sign, hours, minutes)
}

// calendarColor 返回日历的显示颜色；未设色返回空。
func (p *CalendarPane) calendarColor(id string) string {
	for i := range p.calendars {
		if p.calendars[i].ID == id {
			return p.calendars[i].Color
		}
	}
	return ""
}

func (p *CalendarPane) viewTimeline(c *ui.Context, anchor time.Time, view calendar.ViewKind, instances []calendar.EventInstance, weekStart time.Weekday, loc *time.Location) {
	visible, err := calendar.VisibleRange(anchor, view, weekStart, loc)
	if err != nil {
		ui.Text(c, "时间轴范围错误："+err.Error()).Role(ui.RoleAlert)
		return
	}
	theme := c.Theme()
	days := int(visible.End.Sub(visible.Start).Hours() / 24)
	allDay, timed := splitAllDayInstances(instances)
	timed = p.applyDragPreview(timed)
	ui.Column(c).Grow(1).FillHeight().Gap(0).Children(func() {
		if len(allDay) > 0 {
			ui.Row(c).MinHeight(34).Gap(4).Padding(4, 60, 4, 4).Border(1, theme.Border).Children(func() {
				for _, instance := range allDay {
					p.viewEventPill(c, instance, true)
				}
			})
		}
		ui.Row(c).Height(56).Gap(0).Border(1, theme.Border).Children(func() {
			ui.Column(c).Width(56).Center().Children(func() {
				ui.Text(c, calendarGMTLabel(p.now(), loc)).FontSize(10).TextColor(pal(c).TextMuted)
			})
			for day := 0; day < days; day++ {
				date := visible.Start.AddDate(0, 0, day)
				isToday := sameCalendarDay(date, p.now().In(loc))
				ui.Column(c).Grow(1).Center().Gap(2).Border(1, theme.Border).Children(func() {
					ui.Text(c, calendarWeekdayName(date.Weekday())).FontSize(11).TextColor(pal(c).TextMuted)
					color := pal(c).TextPrimary
					if isToday {
						color = pal(c).Accent
					}
					ui.Text(c, fmt.Sprintf("%d", date.Day())).FontSize(16).FontWeight(600).TextColor(color)
				})
			}
		})
		ui.Scroll(c).Grow(1).FillHeight().TrackScroll(&p.timelineScroll).Children(func() {
			ui.Row(c).Height(calendarTimelineHeight).Gap(0).Children(func() {
				p.viewTimeGutter(c, loc)
				for day := 0; day < days; day++ {
					date := visible.Start.AddDate(0, 0, day)
					dayStart := time.Date(date.Year(), date.Month(), date.Day(), 0, 0, 0, 0, loc)
					dayEnd := dayStart.AddDate(0, 0, 1)
					p.viewTimelineDay(c, dayStart, dayEnd, timed, loc)
				}
			})
		})
	})
}

func (p *CalendarPane) viewTimeGutter(c *ui.Context, loc *time.Location) {
	theme := c.Theme()
	now := p.now().In(loc)
	ui.Column(c).Width(56).Height(calendarTimelineHeight).Border(1, theme.Border).Children(func() {
		for hour := 0; hour < 24; hour++ {
			y := float32(hour) * calendarPixelsPerHour
			ui.Text(c, fmt.Sprintf("%02d:00", hour)).Absolute().Top(y - 7).Right(6).FontSize(10).TextColor(pal(c).TextMuted)
		}
		// 官方基准：当前时间线处显示实时时间文本。
		ui.Text(c, now.Format("15:04")).Absolute().
			Top(calendarMinutesToY(float32(now.Hour())*60+float32(now.Minute())) - 7).
			Right(6).FontSize(10).FontWeight(600).TextColor(pal(c).Accent)
	})
}

func (p *CalendarPane) viewTimelineDay(c *ui.Context, start, end time.Time, instances []calendar.EventInstance, loc *time.Location) {
	theme := c.Theme()
	dayInstances := instancesForRange(instances, start, end)
	positioned, err := calendar.LayoutOverlapsInRange(dayInstances, calendar.TimeRange{Start: start, End: end})
	if err != nil {
		ui.Text(c, "日程布局失败："+err.Error()).Role(ui.RoleAlert)
		return
	}
	isToday := sameCalendarDay(start, p.now().In(loc))
	column := ui.Column(c).Grow(1).Height(calendarTimelineHeight).Border(1, theme.Border)
	column.Draw(func(painter *ui.Painter, rect ui.Rect) {
		for hour := 1; hour < 24; hour++ {
			y := float32(hour) * calendarPixelsPerHour
			painter.Line(rect.X, rect.Y+y, rect.X+rect.W, rect.Y+y, 1, theme.Border)
		}
	})
	if isToday {
		column.DrawOver(func(painter *ui.Painter, rect ui.Rect) {
			now := p.now().In(loc)
			y := calendarMinutesToY(float32(now.Hour())*60 + float32(now.Minute()))
			color := ui.Hex(calendarNowLineColor)
			painter.Line(rect.X, rect.Y+y, rect.X+rect.W, rect.Y+y, 1, color)
			painter.Fill(ui.Rect{X: rect.X - 3, Y: rect.Y + y - 3, W: 6, H: 6}, color, 3)
		})
	}
	// 事件块必须挂在本日列之下：Absolute 相对直接父节点布局，若挂到
	// 时间轴 Row 上，Left/RightPercent 会按整条时间轴宽度计算而跨日列。
	column.Children(func() {
		for _, item := range positioned {
			instance := item.Instance
			minutesStart := float32(instance.Start.In(loc).Hour())*60 + float32(instance.Start.In(loc).Minute())
			minutesEnd := float32(instance.End.In(loc).Hour())*60 + float32(instance.End.In(loc).Minute())
			top := calendarMinutesToY(minutesStart)
			height := calendarMinutesToY(minutesEnd - minutesStart)
			if height < 20 {
				height = 20
			}
			leftPercent := float32(item.Column) / float32(item.Columns) * 100
			rightPercent := float32(item.Columns-item.Column-1) / float32(item.Columns) * 100
			p.viewTimelineEvent(c, instance, top, height, leftPercent, rightPercent)
		}
	})
}

func (p *CalendarPane) viewTimelineEvent(c *ui.Context, instance calendar.EventInstance, top, height, leftPercent, rightPercent float32) {
	color := p.instanceColor(c, instance)
	p.mu.Lock()
	selected := p.selectedID == instance.ID
	p.mu.Unlock()
	element := ui.ButtonBase(c).Absolute().Top(top).LeftPercent(leftPercent).RightPercent(rightPercent).Height(height).
		Radius(4).Padding(4, 6).Key(instance.ID).Label("日程：" + instance.Summary + " " + instance.Start.Format("15:04"))
	element.Draw(func(painter *ui.Painter, rect ui.Rect) {
		if selected {
			// 官方基准：选中事件实底 + 白色斜纹高亮。
			painter.Fill(rect, color.Alpha(0.85), 4)
			step := float32(10)
			for x := rect.X - rect.H; x < rect.X+rect.W; x += step {
				painter.Line(x, rect.Y+rect.H, x+rect.H, rect.Y, 1, ui.Hex("#FFFFFF").Alpha(0.25))
			}
			painter.Fill(ui.Rect{X: rect.X, Y: rect.Y, W: 3, H: rect.H}, ui.Hex("#FFFFFF"), 0)
			return
		}
		painter.Fill(rect, color.Alpha(0.18), 4)
		painter.Fill(ui.Rect{X: rect.X, Y: rect.Y, W: 3, H: rect.H}, color, 0)
	})
	element.Children(func() {
		ui.Column(c).Gap(2).Children(func() {
			ui.Text(c, instance.Start.Format("15:04")+" - "+instance.End.Format("15:04")).FontSize(10).TextColor(pal(c).TextMuted).SingleLine()
			ui.Text(c, instance.Summary).FontSize(12).FontWeight(600).TextColor(pal(c).TextPrimary).SingleLine().Ellipsis("…")
		})
	})

	p.mu.Lock()
	drag := p.drag
	p.mu.Unlock()
	if element.Pressed() && drag == nil {
		_, pointerY, over := element.PointerPosition()
		if over {
			mode := calendar.DragMove
			if pointerY < 6 {
				mode = calendar.DragResizeStart
			} else if pointerY > height-6 {
				mode = calendar.DragResizeEnd
			}
			base, err := calendar.BeginDrag(instance, mode, 15*time.Minute)
			if err == nil {
				p.mu.Lock()
				p.drag = &calendarDragUI{base: base}
				p.mu.Unlock()
			}
		}
	}
	if drag != nil && drag.base.InstanceID == instance.ID {
		_, deltaY, held := element.Dragged()
		if held {
			drag.totalY += deltaY
			updated, err := calendar.UpdateDrag(drag.base, time.Duration(drag.totalY*60/calendarPixelsPerHour)*time.Minute)
			if err == nil {
				drag.base = updated
				drag.moved = updated.Moved
				p.mu.Lock()
				p.drag = drag
				p.changedLocked()
				p.mu.Unlock()
			}
		}
		if element.PressCanceled() {
			p.mu.Lock()
			p.drag = nil
			p.changedLocked()
			p.mu.Unlock()
			return
		}
		if _, _, ended := element.DragEnded(); ended {
			p.mu.Lock()
			p.drag = nil
			p.changedLocked()
			p.mu.Unlock()
			if drag.moved {
				p.commitDraggedInstance(drag.base)
			}
			return
		}
	}
	if element.Clicked() && (drag == nil || !drag.moved) {
		p.openEventDetail(instance)
	}
	if element.Shortcut(ui.Ctrl, ui.KeyLeft) {
		p.keyboardAdjustInstance(instance, calendar.DragMove, -15*time.Minute)
	}
	if element.Shortcut(ui.Ctrl, ui.KeyRight) {
		p.keyboardAdjustInstance(instance, calendar.DragMove, 15*time.Minute)
	}
	if element.Shortcut(ui.Ctrl, ui.KeyUp) {
		p.keyboardAdjustInstance(instance, calendar.DragResizeEnd, -15*time.Minute)
	}
	if element.Shortcut(ui.Ctrl, ui.KeyDown) {
		p.keyboardAdjustInstance(instance, calendar.DragResizeEnd, 15*time.Minute)
	}
	if element.Shortcut(ui.Ctrl|ui.Shift, ui.KeyUp) {
		p.keyboardAdjustInstance(instance, calendar.DragResizeStart, -15*time.Minute)
	}
	if element.Shortcut(ui.Ctrl|ui.Shift, ui.KeyDown) {
		p.keyboardAdjustInstance(instance, calendar.DragResizeStart, 15*time.Minute)
	}
}

func (p *CalendarPane) keyboardAdjustInstance(instance calendar.EventInstance, mode calendar.DragMode, delta time.Duration) {
	base, err := calendar.BeginDrag(instance, mode, 15*time.Minute)
	if err != nil {
		return
	}
	updated, err := calendar.UpdateDrag(base, delta)
	if err != nil || !updated.Moved {
		return
	}
	p.commitDraggedInstance(updated)
}

func (p *CalendarPane) applyDragPreview(instances []calendar.EventInstance) []calendar.EventInstance {
	p.mu.RLock()
	drag := p.drag
	p.mu.RUnlock()
	if drag == nil {
		return instances
	}
	out := append([]calendar.EventInstance(nil), instances...)
	for i := range out {
		if out[i].ID == drag.base.InstanceID || (out[i].ID == "" && out[i].EventID == drag.base.InstanceID) {
			out[i].Start = drag.base.PreviewStart
			out[i].End = drag.base.PreviewEnd
		}
	}
	return out
}

func (p *CalendarPane) commitDraggedInstance(state calendar.DragState) {
	p.mu.Lock()
	var saved calendar.Event
	var original calendar.EventInstance
	var options calendar.SaveOptions
	found := false
	for i := range p.instances {
		if p.instances[i].ID == state.InstanceID || (p.instances[i].ID == "" && p.instances[i].EventID == state.InstanceID) {
			original = p.instances[i]
			saved = eventFromInstance(original)
			p.instances[i].Start = state.PreviewStart
			p.instances[i].End = state.PreviewEnd
			if saved.Recurrence != nil {
				options = calendar.SaveOptions{OriginalEvent: &saved, Instance: &original, Span: "THIS_EVENT"}
			}
			found = true
		}
	}
	service, canSave := p.service.(calendar.Service)
	p.changedLocked()
	p.mu.Unlock()
	if !found || !canSave {
		return
	}
	go func() {
		if _, err := service.SaveEvent(context.Background(), saved, options); err != nil {
			p.mu.Lock()
			p.errorText = "日程保存失败：" + err.Error()
			p.changedLocked()
			p.mu.Unlock()
		}
	}()
}

func eventFromInstance(instance calendar.EventInstance) calendar.Event {
	if instance.Event != nil {
		event := *instance.Event
		event.Start = instance.Start
		event.End = instance.End
		return event
	}
	return calendar.Event{
		ID: instance.EventID, CalendarID: instance.CalendarID, OrganizerCalendarID: instance.OrganizerID,
		Key: instance.Key, OriginalTime: instance.OriginalTime, ServerID: instance.EventServerID,
		Summary: instance.Summary, Location: instance.Location, Start: instance.Start, End: instance.End,
		Timezone: instance.Timezone, AllDay: instance.AllDay, Color: instance.Color,
		Permission: calendar.Permission{CanView: true, CanEdit: instance.Editable},
		Attendees:  append([]calendar.Attendee(nil), instance.Attendees...),
	}
}

func splitAllDayInstances(instances []calendar.EventInstance) (allDay, timed []calendar.EventInstance) {
	for _, instance := range instances {
		if instance.Canceled {
			continue
		}
		startDay := time.Date(instance.Start.Year(), instance.Start.Month(), instance.Start.Day(), 0, 0, 0, 0, instance.Start.Location())
		endDay := time.Date(instance.End.Year(), instance.End.Month(), instance.End.Day(), 0, 0, 0, 0, instance.End.Location())
		if instance.AllDay || !startDay.Equal(endDay) {
			allDay = append(allDay, instance)
		} else {
			timed = append(timed, instance)
		}
	}
	return allDay, timed
}

func (p *CalendarPane) viewAgenda(c *ui.Context, anchor time.Time, instances []calendar.EventInstance, loc *time.Location) {
	theme := c.Theme()
	ui.Scroll(c).Grow(1).FillHeight().Padding(12).Children(func() {
		ui.Column(c).Gap(10).Children(func() {
			ui.Text(c, fmt.Sprintf("%d月%d日", anchor.Month(), anchor.Day())).FontSize(16).FontWeight(700).TextColor(pal(c).TextPrimary)
			if len(instances) == 0 {
				ui.Text(c, "当天暂无日程").Padding(16).TextColor(pal(c).TextMuted)
			}
			for _, instance := range instances {
				ui.Row(c).Height(54).Gap(12).Center().Padding(8).Border(1, theme.Border).Radius(8).Children(func() {
					ui.Text(c, instance.Start.Format("15:04")).FontSize(12).TextColor(pal(c).TextMuted)
					ui.Column(c).Grow(1).Gap(2).Children(func() {
						ui.Text(c, instance.Summary).FontSize(14).FontWeight(600).TextColor(pal(c).TextPrimary)
						if instance.Location != "" {
							ui.Text(c, instance.Location).FontSize(12).TextColor(pal(c).TextMuted)
						}
					})
				})
			}
		})
	})
}

// instanceColor 事件显示颜色：事件色优先，其次所属日历色（官方基准：
// 服务端事件多为无色 -1，按日历色渲染），最后主题强调色。
func (p *CalendarPane) instanceColor(c *ui.Context, instance calendar.EventInstance) ui.Color {
	if instance.Color != "" {
		return ui.Hex(instance.Color)
	}
	if color := p.calendarColor(instance.CalendarID); color != "" {
		return ui.Hex(color)
	}
	return pal(c).Accent
}

func (p *CalendarPane) viewEventPill(c *ui.Context, instance calendar.EventInstance, compact bool) {
	theme := c.Theme()
	color := p.instanceColor(c, instance)
	label := instance.Summary
	if label == "" {
		label = "未命名日程"
	}
	if !compact {
		label = instance.Start.Format("15:04") + " " + label
	}
	element := ui.ButtonBase(c).FillWidth().Height(22).Radius(4).Background(color).PaddingX(6).Label("日程：" + instance.Summary + " " + instance.Start.Format("15:04"))
	element.Children(func() {
		ui.Text(c, label).FontSize(11).FontWeight(500).TextColor(theme.AccentText).SingleLine().Ellipsis("…")
	})
}

func instancesForRange(instances []calendar.EventInstance, start, end time.Time) []calendar.EventInstance {
	out := make([]calendar.EventInstance, 0, len(instances))
	for _, instance := range instances {
		if instance.Canceled || !instance.Start.Before(end) || !instance.End.After(start) {
			continue
		}
		out = append(out, instance)
	}
	return out
}

func sameCalendarDay(a, b time.Time) bool {
	return a.Year() == b.Year() && a.YearDay() == b.YearDay()
}

func calendarBackground(c *ui.Context) ui.Color {
	if c.Theme().Dark {
		return ui.Hex("#1A1A1A")
	}
	return c.Theme().Background
}

func calendarViewLabel(view calendar.ViewKind) string {
	switch view {
	case calendar.ViewMonth:
		return "月视图"
	case calendar.ViewWeek:
		return "周视图"
	case calendar.ViewDay:
		return "日视图"
	case calendar.ViewAgenda:
		return "日程视图"
	default:
		return "日历"
	}
}

func calendarAnchorTitle(anchor time.Time, view calendar.ViewKind, weekStart time.Weekday) string {
	switch view {
	case calendar.ViewMonth:
		return fmt.Sprintf("%d年%d月", anchor.Year(), anchor.Month())
	case calendar.ViewWeek:
		start := anchor.AddDate(0, 0, -(int(anchor.Weekday())-int(weekStart)+7)%7)
		end := start.AddDate(0, 0, 6)
		return fmt.Sprintf("%d年%d月%d日 - %d月%d日", start.Year(), start.Month(), start.Day(), end.Month(), end.Day())
	default:
		return fmt.Sprintf("%d月%d日 %s", anchor.Month(), anchor.Day(), calendarWeekdayName(anchor.Weekday()))
	}
}

func calendarWeekdayName(day time.Weekday) string {
	return []string{"周日", "周一", "周二", "周三", "周四", "周五", "周六"}[int(day)%7]
}

// calendarChevronButton 官方样式的迷你箭头按钮；a11y 标签独立于可见文本。
func calendarChevronButton(c *ui.Context, label, glyph string) bool {
	element := ui.ButtonBase(c).Size(22, 22).Radius(4).Center().Label(label)
	element.Children(func() {
		ui.Text(c, glyph).FontSize(12).TextColor(pal(c).TextSecondary)
	})
	return element.Clicked()
}
