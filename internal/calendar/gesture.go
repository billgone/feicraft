package calendar

import (
	"errors"
	"time"
)

// ErrInvalidDrag 表示拖拽模式、增量或实例不合法。
var ErrInvalidDrag = errors.New("日历拖拽参数无效")

// DragMode 是周/日时间轴上的手势类型。
type DragMode int

const (
	DragNone DragMode = iota
	DragMove
	DragResizeStart
	DragResizeEnd
)

// DragState 保存手势原始值与当前预览；释放前不得写回服务端。
type DragState struct {
	Mode         DragMode
	InstanceID   string
	OriginStart  time.Time
	OriginEnd    time.Time
	PreviewStart time.Time
	PreviewEnd   time.Time
	Increment    time.Duration
	AllDay       bool
	Moved        bool
}

// BeginDrag 校验并初始化手势，不修改原实例。
func BeginDrag(instance EventInstance, mode DragMode, increment time.Duration) (DragState, error) {
	if mode < DragMove || mode > DragResizeEnd {
		return DragState{}, ErrInvalidDrag
	}
	if increment <= 0 || instance.Start.IsZero() || instance.End.IsZero() || !instance.End.After(instance.Start) {
		return DragState{}, ErrInvalidDrag
	}
	return DragState{
		Mode:         mode,
		InstanceID:   instance.ID,
		OriginStart:  instance.Start,
		OriginEnd:    instance.End,
		PreviewStart: instance.Start,
		PreviewEnd:   instance.End,
		Increment:    increment,
		AllDay:       instance.AllDay,
	}, nil
}

// UpdateDrag 按指针时间差更新预览，并把起止限制在最小时长内。
func UpdateDrag(state DragState, delta time.Duration) (DragState, error) {
	if state.Mode < DragMove || state.Mode > DragResizeEnd || state.Increment <= 0 ||
		state.OriginStart.IsZero() || state.OriginEnd.IsZero() || !state.OriginEnd.After(state.OriginStart) {
		return DragState{}, ErrInvalidDrag
	}
	state.PreviewStart = state.OriginStart
	state.PreviewEnd = state.OriginEnd

	switch state.Mode {
	case DragMove:
		start, err := dragStart(state.OriginStart, delta, state.Increment, state.AllDay)
		if err != nil {
			return DragState{}, err
		}
		state.PreviewStart = start
		state.PreviewEnd = start.Add(state.OriginEnd.Sub(state.OriginStart))
	case DragResizeStart:
		start, err := dragStart(state.OriginStart, delta, state.Increment, state.AllDay)
		if err != nil {
			return DragState{}, err
		}
		latest := state.OriginEnd.Add(-state.Increment)
		if !start.Before(latest) {
			start = latest
		}
		state.PreviewStart = start
	case DragResizeEnd:
		end, err := SnapTime(state.OriginEnd.Add(delta), state.Increment)
		if err != nil {
			return DragState{}, err
		}
		earliest := state.OriginStart.Add(state.Increment)
		if !end.After(earliest) {
			end = earliest
		}
		state.PreviewEnd = end
	}
	state.Moved = !state.PreviewStart.Equal(state.OriginStart) || !state.PreviewEnd.Equal(state.OriginEnd)
	return state, nil
}

func dragStart(start time.Time, delta, increment time.Duration, allDay bool) (time.Time, error) {
	if !allDay {
		return SnapTime(start.Add(delta), increment)
	}
	loc := start.Location()
	dayStart := time.Date(start.Year(), start.Month(), start.Day(), 0, 0, 0, 0, loc)
	days := int(delta / (24 * time.Hour))
	return dayStart.AddDate(0, 0, days), nil
}

// CancelDrag 恢复原始起止并清除移动标记。
func CancelDrag(state DragState) DragState {
	state.PreviewStart = state.OriginStart
	state.PreviewEnd = state.OriginEnd
	state.Moved = false
	return state
}
