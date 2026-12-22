package calendar

import (
	"sort"
	"strings"
)

// FilterInstances 按日历可见性与查询词过滤实例，并按开始时间稳定排序。
// 查询匹配标题、地点、描述和参与人姓名；输入切片不会被修改。
func FilterInstances(instances []EventInstance, calendars []Calendar, query string) []EventInstance {
	visible := make(map[string]bool, len(calendars))
	for _, item := range calendars {
		visible[item.ID] = item.Visible
	}
	query = strings.ToLower(strings.TrimSpace(query))
	filtered := make([]EventInstance, 0, len(instances))
	for _, instance := range instances {
		if instance.Canceled || !visible[instance.CalendarID] {
			continue
		}
		if query != "" && !instanceMatches(instance, query) {
			continue
		}
		filtered = append(filtered, instance)
	}
	sort.SliceStable(filtered, func(i, j int) bool {
		if !filtered[i].Start.Equal(filtered[j].Start) {
			return filtered[i].Start.Before(filtered[j].Start)
		}
		if !filtered[i].End.Equal(filtered[j].End) {
			return filtered[i].End.Before(filtered[j].End)
		}
		return filtered[i].ID < filtered[j].ID
	})
	return filtered
}

func instanceMatches(instance EventInstance, query string) bool {
	if strings.Contains(strings.ToLower(instance.Summary), query) ||
		strings.Contains(strings.ToLower(instance.Location), query) {
		return true
	}
	if instance.Event != nil && strings.Contains(strings.ToLower(instance.Event.Description), query) {
		return true
	}
	for _, attendee := range instance.Attendees {
		if strings.Contains(strings.ToLower(attendee.Name), query) ||
			strings.Contains(strings.ToLower(attendee.Email), query) {
			return true
		}
	}
	if instance.Event != nil {
		for _, attendee := range instance.Event.Attendees {
			if strings.Contains(strings.ToLower(attendee.Name), query) ||
				strings.Contains(strings.ToLower(attendee.Email), query) {
				return true
			}
		}
	}
	return false
}
