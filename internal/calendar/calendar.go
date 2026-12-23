// Package calendar 定义原生日历的领域模型、时间范围与布局逻辑，不依赖 MyGo 或 protobuf。
package calendar

import (
	"errors"
	"fmt"
	"sort"
	"time"
)

// ViewKind 是日历主视图的稳定标识。
type ViewKind string

const (
	ViewMonth  ViewKind = "month"
	ViewWeek   ViewKind = "week"
	ViewDay    ViewKind = "day"
	ViewAgenda ViewKind = "agenda"
)

var (
	ErrInvalidRange    = errors.New("日历时间范围无效")
	ErrInvalidInstance = errors.New("日历实例无效")
	ErrOutsideRange    = errors.New("日历实例不在可见范围内")
)

// TimeRange 使用左闭右开区间，避免相邻事件在边界被误判为重叠。
type TimeRange struct {
	Start time.Time
	End   time.Time
}

// Validate 校验范围顺序与零值。
func (r TimeRange) Validate() error {
	if r.Start.IsZero() || r.End.IsZero() || !r.End.After(r.Start) {
		return ErrInvalidRange
	}
	return nil
}

// Contains 判断时刻是否位于左闭右开范围。
func (r TimeRange) Contains(t time.Time) bool {
	return !t.Before(r.Start) && t.Before(r.End)
}

// Overlaps 判断两个左闭右开范围是否相交。
func (r TimeRange) Overlaps(other TimeRange) bool {
	return r.Start.Before(other.End) && other.Start.Before(r.End)
}

// Calendar 是日历侧栏与权限守卫共用的领域 DTO。
type Calendar struct {
	ID      string
	Title   string
	Color   string
	Visible bool
	Primary bool
	// Managed 表示本账号有管理权的日历（官方侧栏"我管理的"分组）。
	Managed bool
	// OwnerUserID 是日历创建者的用户 ID；OwnerResigned 标记其已离职
	// （官方侧栏"XX（已离职）"灰显）。
	OwnerUserID   string
	OwnerResigned bool
	Role          string
	Timezone      string
	Workday       []time.Weekday
	CanView       bool
	CanCreate     bool
	CanEdit       bool
	CanDelete     bool
	CanShare      bool
	Description   string
}

// Reminder 保留官方渠道与触发偏移，未知渠道不得静默丢弃。
type Reminder struct {
	Kind   string
	Offset time.Duration
	Raw    string
}

// Recurrence 是官方重复规则的领域投影；具体枚举与字段由协议证据填充。
type Recurrence struct {
	Frequency string
	Interval  int
	Until     *time.Time
	Raw       string
}

// Attendee 是日程参与人的展示与 RSVP DTO。
type Attendee struct {
	ID        string
	Name      string
	Email     string
	Required  bool
	RSVP      string
	FreeBusy  string
	Organizer bool
	Optional  bool
}

// Permission 表示服务端返回的日程能力，UI 与写入守卫共同使用。
type Permission struct {
	CanView   bool
	CanEdit   bool
	CanDelete bool
	CanShare  bool
}

// Event 是日程详情与编辑表单共用的领域 DTO。
type Event struct {
	ID                  string
	CalendarID          string
	CreatorCalendarID   string
	OrganizerCalendarID string
	Key                 string
	OriginalTime        time.Time
	ServerID            string
	Summary             string
	Description         string
	Location            string
	Start               time.Time
	End                 time.Time
	Timezone            string
	AllDay              bool
	Color               string
	Visibility          string
	Recurrence          *Recurrence
	Reminders           []Reminder
	Attendees           []Attendee
	Permission          Permission
	MeetingInfo         string
}

// EventInstance 是服务端返回的可见日程实例；重复系列以 EventID 关联原事件。
type EventInstance struct {
	ID            string
	EventID       string
	CalendarID    string
	OrganizerID   string
	Key           string
	OriginalTime  time.Time
	EventServerID string
	Summary       string
	Location      string
	Start         time.Time
	End           time.Time
	Timezone      string
	AllDay        bool
	Color         string
	Canceled      bool
	Exception     bool
	RSVP          string
	Editable      bool
	Attendees     []Attendee
	Event         *Event
}

// PositionedInstance 是完成范围裁剪与重叠分列后的可见实例。
type PositionedInstance struct {
	Instance EventInstance
	Start    time.Time
	End      time.Time
	Column   int
	Columns  int
}

// VisibleRange 计算视图的可见左闭右开范围。月网格按周起始日动态取 4~6 行。
func VisibleRange(anchor time.Time, view ViewKind, weekStart time.Weekday, loc *time.Location) (TimeRange, error) {
	if anchor.IsZero() {
		return TimeRange{}, fmt.Errorf("%w: anchor 为零值", ErrInvalidRange)
	}
	if loc == nil {
		return TimeRange{}, fmt.Errorf("%w: location 为空", ErrInvalidRange)
	}
	if weekStart < time.Sunday || weekStart > time.Saturday {
		return TimeRange{}, fmt.Errorf("%w: 周起始日无效", ErrInvalidRange)
	}
	local := anchor.In(loc)
	switch view {
	case ViewMonth:
		first := time.Date(local.Year(), local.Month(), 1, 0, 0, 0, 0, loc)
		offset := (int(first.Weekday()) - int(weekStart) + 7) % 7
		start := first.AddDate(0, 0, -offset)
		daysInMonth := time.Date(local.Year(), local.Month()+1, 0, 0, 0, 0, 0, loc).Day()
		weeks := (offset + daysInMonth + 6) / 7
		return TimeRange{Start: start, End: start.AddDate(0, 0, weeks*7)}, nil
	case ViewWeek:
		dayStart := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, loc)
		offset := (int(dayStart.Weekday()) - int(weekStart) + 7) % 7
		start := dayStart.AddDate(0, 0, -offset)
		return TimeRange{Start: start, End: start.AddDate(0, 0, 7)}, nil
	case ViewDay, ViewAgenda:
		start := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, loc)
		return TimeRange{Start: start, End: start.AddDate(0, 0, 1)}, nil
	default:
		return TimeRange{}, fmt.Errorf("%w: 未知视图 %q", ErrInvalidRange, view)
	}
}

// SnapTime 按增量就近吸附时间，并保留原时区。
func SnapTime(t time.Time, increment time.Duration) (time.Time, error) {
	if t.IsZero() {
		return time.Time{}, fmt.Errorf("%w: 时间为零值", ErrInvalidRange)
	}
	if increment <= 0 {
		return time.Time{}, fmt.Errorf("%w: 吸附增量必须为正", ErrInvalidRange)
	}
	return t.Round(increment), nil
}

// ClipInstance 把实例裁剪到可见范围；不相交返回 ErrOutsideRange。
func ClipInstance(instance EventInstance, visible TimeRange) (EventInstance, error) {
	if err := visible.Validate(); err != nil {
		return EventInstance{}, err
	}
	if instance.Start.IsZero() || instance.End.IsZero() || !instance.End.After(instance.Start) {
		return EventInstance{}, ErrInvalidInstance
	}
	if !instance.Start.Before(visible.End) || !instance.End.After(visible.Start) {
		return EventInstance{}, ErrOutsideRange
	}
	if instance.Start.Before(visible.Start) {
		instance.Start = visible.Start
	}
	if instance.End.After(visible.End) {
		instance.End = visible.End
	}
	return instance, nil
}

// LayoutOverlaps 计算实例自身范围的重叠分列，输出保持输入顺序。
func LayoutOverlaps(instances []EventInstance) []PositionedInstance {
	return layoutOverlaps(instances, nil)
}

// LayoutOverlapsInRange 先把实例裁剪到可见范围，再计算重叠分列。
func LayoutOverlapsInRange(instances []EventInstance, visible TimeRange) ([]PositionedInstance, error) {
	if err := visible.Validate(); err != nil {
		return nil, err
	}
	return layoutOverlaps(instances, &visible), nil
}

func layoutOverlaps(instances []EventInstance, visibleRange *TimeRange) []PositionedInstance {
	type indexed struct {
		instance EventInstance
		index    int
	}
	visible := make([]indexed, 0, len(instances))
	for i, instance := range instances {
		if instance.Canceled || instance.Start.IsZero() || instance.End.IsZero() || !instance.End.After(instance.Start) {
			continue
		}
		if visibleRange != nil {
			clipped, err := ClipInstance(instance, *visibleRange)
			if errors.Is(err, ErrOutsideRange) {
				continue
			}
			if err != nil {
				continue
			}
			instance = clipped
		}
		visible = append(visible, indexed{instance: instance, index: i})
	}
	if len(visible) == 0 {
		return nil
	}
	sort.SliceStable(visible, func(i, j int) bool {
		if !visible[i].instance.Start.Equal(visible[j].instance.Start) {
			return visible[i].instance.Start.Before(visible[j].instance.Start)
		}
		if !visible[i].instance.End.Equal(visible[j].instance.End) {
			return visible[i].instance.End.Before(visible[j].instance.End)
		}
		return visible[i].index < visible[j].index
	})

	rows := make([]PositionedInstance, len(visible))
	clusterStart := 0
	for clusterStart < len(visible) {
		clusterEnd := clusterStart + 1
		clusterLatest := visible[clusterStart].instance.End
		for clusterEnd < len(visible) && visible[clusterEnd].instance.Start.Before(clusterLatest) {
			if visible[clusterEnd].instance.End.After(clusterLatest) {
				clusterLatest = visible[clusterEnd].instance.End
			}
			clusterEnd++
		}

		columnEnds := []time.Time{}
		columns := make([]int, clusterEnd-clusterStart)
		for i := clusterStart; i < clusterEnd; i++ {
			instance := visible[i].instance
			column := -1
			for candidate, end := range columnEnds {
				if !end.After(instance.Start) {
					column = candidate
					break
				}
			}
			if column == -1 {
				column = len(columnEnds)
				columnEnds = append(columnEnds, instance.End)
			} else {
				columnEnds[column] = instance.End
			}
			columns[i-clusterStart] = column
		}
		maxColumns := len(columnEnds)
		for i := clusterStart; i < clusterEnd; i++ {
			rows[visible[i].index] = PositionedInstance{
				Instance: visible[i].instance,
				Start:    visible[i].instance.Start,
				End:      visible[i].instance.End,
				Column:   columns[i-clusterStart],
				Columns:  maxColumns,
			}
		}
		clusterStart = clusterEnd
	}
	return rows
}
