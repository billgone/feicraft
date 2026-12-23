package feishumock

// 日历面（M3c）：网关命令 1000001+ 段（服务端 schema，非 renderer 的
// calendar.v1；证据 docs/research/iter-018-calendar-gateway.md）。
// 写命令（建/改/删日程）返回空 ack，改动进入状态，下次查询可见——与真机
// "保存返回空 ack、服务端 ID 由下次查询带回"语义一致。

import (
	"fmt"
	"strings"
	"sync"

	pbcalendarentities "github.com/qiangyt/FeiCraft/internal/pb/calendar_entities"
	pbcalendarevents "github.com/qiangyt/FeiCraft/internal/pb/calendarevents"
	pbcalendars "github.com/qiangyt/FeiCraft/internal/pb/calendars"
	pbcalendarweb "github.com/qiangyt/FeiCraft/internal/pb/calendarweb"
	pbentities "github.com/qiangyt/FeiCraft/internal/pb/entities/entities"
	"github.com/qiangyt/FeiCraft/internal/proto"
	goproto "google.golang.org/protobuf/proto"
)

const (
	cmdSyncCalendars    int32 = 1000001
	cmdGetUserCalIDs    int32 = 1000040
	cmdPrimaryCalendar  int32 = 1000041
	cmdListCalendarList int32 = 1000050
	cmdCreateCalendar   int32 = 1000067
	cmdPatchCalendar    int32 = 1000065
	cmdGetShareInfo     int32 = 1000081
	cmdShareCalendarV2  int32 = 1000082
	cmdDeleteCalendar   int32 = 1001005
	cmdWebCreateEvent   int32 = 1002003
	cmdWebUpdateEvent   int32 = 1002004
	cmdWebDeleteEvent   int32 = 1002005
	cmdQueryInstance    int32 = 1010006
	cmdGetEventInfo     int32 = 1010017
	cmdSearchEvent      int32 = 1010036
	cmdPullInstances    int32 = 1010047
	cmdReplyInvitation  int32 = 1020002
)

const mockCalendarID = "cal_mock_primary"

type calendarEventRecord struct {
	RefID     string
	UniqueKey string
	Summary   string
	CalID     string
	Start     int64 // epoch 秒
	End       int64
	AllDay    bool
}

type calendarState struct {
	mu       sync.Mutex
	events   []*calendarEventRecord
	eventSeq int64
}

func newCalendarState() *calendarState { return &calendarState{} }

func (c *calendarState) reset() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.events = nil
	c.eventSeq = 0
}

func (s *Server) installCalendarCommands() {
	gatewayCommands[cmdSyncCalendars] = (*Server).cmdSyncCalendars
	gatewayCommands[cmdGetUserCalIDs] = (*Server).cmdGetUserCalendarIDs
	gatewayCommands[cmdPrimaryCalendar] = (*Server).cmdPrimaryCalendar
	gatewayCommands[cmdListCalendarList] = (*Server).cmdSyncCalendars
	gatewayCommands[cmdCreateCalendar] = cmdEmptyAck
	gatewayCommands[cmdPatchCalendar] = cmdEmptyAck
	gatewayCommands[cmdGetShareInfo] = cmdEmptyAck
	gatewayCommands[cmdShareCalendarV2] = cmdEmptyAck
	gatewayCommands[cmdDeleteCalendar] = cmdEmptyAck
	gatewayCommands[cmdReplyInvitation] = cmdEmptyAck
	gatewayCommands[cmdWebCreateEvent] = (*Server).cmdWebCreateEvent
	gatewayCommands[cmdWebUpdateEvent] = (*Server).cmdWebUpdateEvent
	gatewayCommands[cmdWebDeleteEvent] = (*Server).cmdWebDeleteEvent
	gatewayCommands[cmdQueryInstance] = (*Server).cmdQueryInstance
	gatewayCommands[cmdGetEventInfo] = (*Server).cmdGetEventInfo
	gatewayCommands[cmdSearchEvent] = (*Server).cmdSearchEvent
	gatewayCommands[cmdPullInstances] = (*Server).cmdPullInstances
}

// mockCalendars 构造场景日历：一份本人主日历。
func mockCalendars() []*pbentities.Calendar {
	return []*pbentities.Calendar{{
		Id:              goproto.String(mockCalendarID),
		Summary:         goproto.String("Mock 主日历"),
		DefaultTimezone: goproto.String("Asia/Shanghai"),
		IsVisible:       goproto.Bool(true),
		IsPrimary:       goproto.Bool(true),
		CreatorUserId:   goproto.String(selfUserID),
		AccessRole:      pbentities.Calendar_OWNER.Enum(),
	}}
}

// cmdSyncCalendars 处理 cmd 1000001/1000050（两命令响应同为日历列表形状）。
func (s *Server) cmdSyncCalendars(*proto.Packet) (goproto.Message, error) {
	return &pbcalendars.SyncCalendarsResponse{Calendars: mockCalendars()}, nil
}

func (s *Server) cmdGetUserCalendarIDs(*proto.Packet) (goproto.Message, error) {
	return &pbcalendars.GetUserCalendarIdsResponse{}, nil
}

func (s *Server) cmdPrimaryCalendar(*proto.Packet) (goproto.Message, error) {
	return &pbcalendars.GetUserPrimaryCalendarResponse{Calendar: mockCalendars()[0]}, nil
}

// cmdEmptyAck 处理管理类命令的空 ack：0 字节（proto 解码为全默认）。
var cmdEmptyAck commandHandler = func(*Server, *proto.Packet) (goproto.Message, error) {
	return &pbcalendars.SyncCalendarsResponse{}, nil
}

// cmdWebCreateEvent 处理 cmd 1002003：入状态库，返回空 ack。
func (s *Server) cmdWebCreateEvent(req *proto.Packet) (goproto.Message, error) {
	var request pbcalendarweb.CreateEventRequest
	if err := goproto.Unmarshal(req.Payload, &request); err != nil {
		return nil, err
	}
	event := request.GetEvent()
	if event == nil || strings.TrimSpace(event.GetSummary()) == "" {
		return nil, fmt.Errorf("创建日程缺少 summary")
	}
	cal := s.state.calendar
	cal.mu.Lock()
	defer cal.mu.Unlock()
	cal.eventSeq++
	refID := fmt.Sprintf("mock-event-%d", cal.eventSeq)
	record := &calendarEventRecord{
		RefID: refID, UniqueKey: event.GetKey(),
		Summary: event.GetSummary(), CalID: event.GetCalendarId(),
		Start: event.GetStartTime(), End: event.GetEndTime(), AllDay: event.GetIsAllDay(),
	}
	if record.UniqueKey == "" {
		record.UniqueKey = "mock-key-" + refID
	}
	if record.CalID == "" {
		record.CalID = mockCalendarID
	}
	if record.End <= record.Start {
		record.End = record.Start + 3600
	}
	cal.events = append(cal.events, record)
	return &pbcalendarweb.CreateEventResponse{}, nil
}

// cmdWebUpdateEvent 处理 cmd 1002004：按 key 覆盖。
func (s *Server) cmdWebUpdateEvent(req *proto.Packet) (goproto.Message, error) {
	var request pbcalendarweb.UpdateEventRequest
	if err := goproto.Unmarshal(req.Payload, &request); err != nil {
		return nil, err
	}
	event := request.GetEvent()
	if event == nil {
		return nil, fmt.Errorf("更新日程缺少 event")
	}
	cal := s.state.calendar
	cal.mu.Lock()
	defer cal.mu.Unlock()
	for _, record := range cal.events {
		if record.UniqueKey == event.GetKey() {
			record.Summary = event.GetSummary()
			record.Start = event.GetStartTime()
			record.End = event.GetEndTime()
			record.AllDay = event.GetIsAllDay()
			return &pbcalendarweb.UpdateEventResponse{}, nil
		}
	}
	return nil, fmt.Errorf("更新的日程不存在: key=%s", event.GetKey())
}

// cmdWebDeleteEvent 处理 cmd 1002005：按 key 删除。
func (s *Server) cmdWebDeleteEvent(req *proto.Packet) (goproto.Message, error) {
	var request pbcalendarweb.DeleteEventRequest
	if err := goproto.Unmarshal(req.Payload, &request); err != nil {
		return nil, err
	}
	key := request.GetKey()
	cal := s.state.calendar
	cal.mu.Lock()
	defer cal.mu.Unlock()
	kept := cal.events[:0]
	found := false
	for _, record := range cal.events {
		if record.UniqueKey == key {
			found = true
			continue
		}
		kept = append(kept, record)
	}
	if !found {
		return nil, fmt.Errorf("删除的日程不存在: key=%s", key)
	}
	cal.events = kept
	return &pbcalendarweb.DeleteEventResponse{}, nil
}

// cmdQueryInstance 处理 cmd 1010006：按 [start,end] 返回实例与事件映射。
func (s *Server) cmdQueryInstance(req *proto.Packet) (goproto.Message, error) {
	var request pbcalendarevents.QueryInstanceRequest
	if err := goproto.Unmarshal(req.Payload, &request); err != nil {
		return nil, err
	}
	cal := s.state.calendar
	cal.mu.Lock()
	defer cal.mu.Unlock()
	resp := &pbcalendarevents.QueryInstanceResponse{Events: map[string]*pbentities.CalendarEvent{}}
	for _, record := range cal.events {
		if record.End < request.GetStartTime() || record.Start > request.GetEndTime() {
			continue
		}
		if len(request.GetCalendarIds()) > 0 && !containsString(request.GetCalendarIds(), record.CalID) {
			continue
		}
		resp.CalendarEventInstance = append(resp.CalendarEventInstance, &pbentities.CalendarEventInstance{
			Id:         goproto.String(record.RefID + "-inst"),
			EventRefId: goproto.String(record.RefID),
			CalendarId: goproto.String(record.CalID),
			BeginTime:  goproto.Int64(record.Start),
			EndTime:    goproto.Int64(record.End),
		})
		resp.Events[record.RefID] = mockCalendarEvent(record)
	}
	return resp, nil
}

func mockCalendarEvent(record *calendarEventRecord) *pbentities.CalendarEvent {
	return &pbentities.CalendarEvent{
		UniqueKey:           goproto.String(record.UniqueKey),
		Summary:             goproto.String(record.Summary),
		OrganizerCalendarId: goproto.String(record.CalID),
		CalendarId:          goproto.String(record.CalID),
		Start:               goproto.Int64(record.Start),
		End:                 goproto.Int64(record.End),
		OriginalTime:        goproto.Int64(record.Start),
		StartTimezone:       goproto.String("Asia/Shanghai"),
		EndTimezone:         goproto.String("Asia/Shanghai"),
		IsAllDay:            goproto.Bool(record.AllDay),
	}
}

// cmdGetEventInfo 处理 cmd 1010017（按 unique_key）。
func (s *Server) cmdGetEventInfo(req *proto.Packet) (goproto.Message, error) {
	var request pbcalendarevents.GetCalendarEventInfoRequest
	if err := goproto.Unmarshal(req.Payload, &request); err != nil {
		return nil, err
	}
	cal := s.state.calendar
	cal.mu.Lock()
	defer cal.mu.Unlock()
	for _, record := range cal.events {
		if record.UniqueKey == request.GetUid() {
			return &pbcalendarevents.GetCalendarEventInfoResponse{CalendarEvent: mockCalendarEvent(record)}, nil
		}
	}
	return nil, fmt.Errorf("日程不存在: uid=%s", request.GetUid())
}

// cmdSearchEvent 处理 cmd 1010036：summary 子串匹配。
func (s *Server) cmdSearchEvent(req *proto.Packet) (goproto.Message, error) {
	var request pbcalendarevents.SearchCalendarEventRequest
	if err := goproto.Unmarshal(req.Payload, &request); err != nil {
		return nil, err
	}
	query := request.GetQuery()
	cal := s.state.calendar
	cal.mu.Lock()
	defer cal.mu.Unlock()
	resp := &pbcalendarevents.SearchCalendarEventResponse{Contents: map[string]*pbcalendarentities.SearchEventContent{}}
	for _, record := range cal.events {
		if !strings.Contains(record.Summary, query) {
			continue
		}
		resp.Instances = append(resp.Instances, &pbcalendarentities.SearchEventInstance{
			EventRefId: goproto.String(record.RefID),
			StartTime:  goproto.Int64(record.Start),
			EndTime:    goproto.Int64(record.End),
		})
		resp.Contents[record.RefID] = &pbcalendarentities.SearchEventContent{}
	}
	return resp, nil
}

// cmdPullInstances 处理 cmd 1010047（按日历翻页：一次性返回全部实例）。
func (s *Server) cmdPullInstances(req *proto.Packet) (goproto.Message, error) {
	var request pbcalendarevents.PullCalendarInstancesRequest
	if err := goproto.Unmarshal(req.Payload, &request); err != nil {
		return nil, err
	}
	cal := s.state.calendar
	cal.mu.Lock()
	defer cal.mu.Unlock()
	resp := &pbcalendarevents.PullCalendarInstancesResponse{}
	for _, record := range cal.events {
		if record.CalID != request.GetCalendarId() {
			continue
		}
		resp.CalendarInstances = append(resp.CalendarInstances, &pbentities.EventInfoInstances{
			EventId:      goproto.String(record.RefID),
			Uid:          goproto.String(record.UniqueKey),
			Summary:      goproto.String(record.Summary),
			OriginalTime: goproto.Int64(record.Start),
			StartTime:    goproto.Int64(record.Start),
			IsAllDay:     goproto.Bool(record.AllDay),
		})
	}
	return resp, nil
}

func containsString(list []string, target string) bool {
	for _, item := range list {
		if item == target {
			return true
		}
	}
	return false
}

// AddCalendarEvent 控制面辅助：向主日历预置一条日程，返回 unique_key。
func (s *Server) AddCalendarEvent(summary string, start, end int64) string {
	cal := s.state.calendar
	cal.mu.Lock()
	defer cal.mu.Unlock()
	cal.eventSeq++
	refID := fmt.Sprintf("mock-event-%d", cal.eventSeq)
	record := &calendarEventRecord{
		RefID: refID, UniqueKey: "mock-key-" + refID,
		Summary: summary, CalID: mockCalendarID, Start: start, End: end,
	}
	cal.events = append(cal.events, record)
	return record.UniqueKey
}
