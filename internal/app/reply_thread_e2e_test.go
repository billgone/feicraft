package app_test

import (
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/billgone/feicraft/internal/app"
	"github.com/billgone/feicraft/internal/model"
	pbentities "github.com/billgone/feicraft/internal/pb/entities/entities"
	pbmessages "github.com/billgone/feicraft/internal/pb/messages"
	pbreplies "github.com/billgone/feicraft/internal/pb/replies"
	"github.com/billgone/feicraft/internal/proto"
	uimodel "github.com/billgone/feicraft/internal/ui/model"
	goproto "google.golang.org/protobuf/proto"
)

const (
	replyThreadRootText   = "iter025 根消息"
	replyThreadMainText   = "iter025 主 composer 回复"
	replyThreadPanelText  = "iter025 详情面板回复"
	replyThreadMainDraft  = "iter025 主草稿必须保留"
	replyThreadRootID     = "om_iter025_root"
	replyThreadMainID     = "om_iter025_reply_main"
	replyThreadPanelID    = "om_iter025_reply_panel"
	replyThreadTargetChat = "oc_iter025_target"
)

type replyThreadPutRequest struct {
	text          string
	rootID        string
	parentID      string
	isReplyThread bool
}

// replyThreadLegacyEntity 构造 cmd 8 的旧 entities.Message 文本实体。
// 根/回复均携带 thread_id；回复显式携带 root_id/parent_id，根计数按旧 schema
// 使用字符串 reply_count，避免把 basic.v1 的字段号与类型误套到旧实体。
func replyThreadLegacyEntity(t *testing.T, id, text, rootID, parentID string, position int32) *pbentities.Message {
	t.Helper()
	message := scenarioMessageFixture(t, id, text, position)
	message.CreateTime = goproto.Int64(time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC).Unix())
	message.UpdateTime = goproto.Int64(time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC).Unix())
	message.RootId = goproto.String(rootID)
	message.ParentId = goproto.String(parentID)
	message.ThreadId = goproto.String("omt_iter025_root")
	if id == replyThreadMainID || id == replyThreadPanelID {
		message.FromId = goproto.String("ou_self")
	}
	return message
}

func replyThreadRootCount(controller *uimodel.Controller) (int32, bool) {
	for _, message := range controller.ChatMessages("oc_chat") {
		if message.ID == replyThreadRootID {
			return message.ReplyCount, true
		}
	}
	return 0, false
}

func replyThreadHasMessage(controller *uimodel.Controller, id string) bool {
	for _, message := range controller.ChatMessages("oc_chat") {
		if message.ID == id {
			return true
		}
	}
	return false
}

func replyThreadAccessBounds(tester *ui.Tester, label string) (ui.Rect, bool) {
	for _, info := range tester.AccessAll() {
		if info.Name == label {
			return info.Bounds, true
		}
	}
	return ui.Rect{}, false
}

// TestReplyThreadFakeGatewayE2E 走真实 feishu.Client + 本地 feishumock + 生产原生视图：
// 根消息引用发送、乐观计数、cmd23+cmd8 详情、面板独立发送、cmd6 threads 校正、
// 主草稿隔离，以及详情头部根+回复合并转发。全部网络与消息均止于本地假网关。
func TestReplyThreadFakeGatewayE2E(t *testing.T) {
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	var putMu sync.Mutex
	var puts []replyThreadPutRequest
	var repliesRootIDs []string
	var pulledMessageIDs [][]string
	var mergeIDs []string
	var mergeChatIDs []string
	var mergeLocale string
	pushSink := make(chan []byte, 4)
	t.Cleanup(func() { close(pushSink) })

	cfg := gatewayConfig{
		skipDefaultPush: true,
		extraPushes: [][]byte{
			pushFrame("sid-iter025-root", buildChatTextPush(replyThreadRootID, "oc_chat", "ou_peer", replyThreadRootText, proto.ChatP2P,
				wireVarint(4, uint64(now.Unix())), wireVarint(13, 1))),
			pushFrame("sid-iter025-target", buildGroupTextPush("om_iter025_target", replyThreadTargetChat, "ou_target", "iter025 转发目标消息")),
		},
		pushSink: pushSink,
		pullChats: func([]byte) []byte {
			return pullChatsResponse(t, map[string]*pbentities.Chat{
				"oc_chat": {
					Id: goproto.String("oc_chat"), Name: goproto.String("假勤会话"),
					Type: pbentities.Chat_P2P.Enum(),
				},
				replyThreadTargetChat: {
					Id: goproto.String(replyThreadTargetChat), Name: goproto.String("转发目标"),
					Type: pbentities.Chat_GROUP.Enum(), MemberCount: goproto.Int32(2),
				},
			})
		},
		pullChatters: func([]byte) []byte {
			return pullChattersResponse(t, map[string]*pbentities.Chatter{
				"ou_peer":   {Id: goproto.String("ou_peer"), Name: goproto.String("假勤")},
				"ou_target": {Id: goproto.String("ou_target"), Name: goproto.String("目标同事")},
			})
		},
		putMessage: func(body []byte) []byte {
			packet, err := proto.ParsePacket(body)
			if err != nil {
				t.Errorf("cmd 5 请求信封解析失败: %v", err)
				return putMessageResponse("om_iter025_bad")
			}
			var request pbmessages.PutMessageRequest
			if err := goproto.Unmarshal(packet.Payload, &request); err != nil {
				t.Errorf("cmd 5 请求解析失败: %v", err)
				return putMessageResponse("om_iter025_bad")
			}
			text := request.GetContent().GetRichText().GetInnerText()
			putMu.Lock()
			puts = append(puts, replyThreadPutRequest{
				text: text, rootID: request.GetRootId(), parentID: request.GetParentId(),
				isReplyThread: request.GetIsReplyInThread(),
			})
			id := replyThreadMainID
			if len(puts) >= 2 {
				id = replyThreadPanelID
			}
			putMu.Unlock()
			return putMessageResponse(id)
		},
		getReplies: func(body []byte) []byte {
			packet, err := proto.ParsePacket(body)
			if err != nil {
				t.Errorf("cmd 23 请求信封解析失败: %v", err)
				return actionTestResponse(proto.CommandPullThreadReplies, &pbreplies.PullRepliesResponse{})
			}
			var request pbreplies.PullRepliesReqeust
			if err := goproto.Unmarshal(packet.Payload, &request); err != nil {
				t.Errorf("cmd 23 请求解析失败: %v", err)
				return actionTestResponse(proto.CommandPullThreadReplies, &pbreplies.PullRepliesResponse{})
			}
			putMu.Lock()
			repliesRootIDs = append(repliesRootIDs, request.GetRootId())
			putMu.Unlock()
			return actionTestResponse(proto.CommandPullThreadReplies, &pbreplies.PullRepliesResponse{
				RootId:   goproto.String(replyThreadRootID),
				ChildIds: []string{replyThreadMainID},
			})
		},
		pullByIds: func(body []byte) []byte {
			packet, err := proto.ParsePacket(body)
			if err != nil {
				t.Errorf("cmd 8 请求信封解析失败: %v", err)
				return pullMessagesResponse(t, nil)
			}
			var request pbmessages.PullMessagesByIdsRequest
			if err := goproto.Unmarshal(packet.Payload, &request); err != nil {
				t.Errorf("cmd 8 请求解析失败: %v", err)
				return pullMessagesResponse(t, nil)
			}
			putMu.Lock()
			pulledMessageIDs = append(pulledMessageIDs, append([]string(nil), request.GetMessageIds()...))
			putMu.Unlock()
			root := replyThreadLegacyEntity(t, replyThreadRootID, replyThreadRootText, replyThreadRootID, "", 1)
			root.ReplyCount = goproto.String("1")
			return pullMessagesResponse(t, map[string]*pbentities.Message{
				replyThreadRootID: root,
				replyThreadMainID: replyThreadLegacyEntity(t, replyThreadMainID, replyThreadMainText, replyThreadRootID, replyThreadRootID, 2),
			})
		},
		mergeForward: func(body []byte) []byte {
			packet, err := proto.ParsePacket(body)
			if err != nil {
				t.Errorf("cmd 1201 请求信封解析失败: %v", err)
				return actionTestResponse(1201, &pbmessages.PutMergeForwardMessageResponse{})
			}
			var request pbmessages.PutMergeForwardMessageRequest
			if err := goproto.Unmarshal(packet.Payload, &request); err != nil {
				t.Errorf("cmd 1201 请求解析失败: %v", err)
				return actionTestResponse(1201, &pbmessages.PutMergeForwardMessageResponse{})
			}
			putMu.Lock()
			mergeIDs = append([]string(nil), request.GetMessageIds()...)
			mergeChatIDs = append([]string(nil), request.GetToChatIds()...)
			mergeLocale = request.GetLocale()
			putMu.Unlock()
			return actionTestResponse(1201, &pbmessages.PutMergeForwardMessageResponse{Messages: map[string]*pbentities.Message{
				replyThreadTargetChat: {Id: goproto.String("om_iter025_forwarded")},
			}})
		},
	}

	g, _, controller := buildScenarioController(t, cfg, false, nil)
	a, err := app.NewWithController(app.Config{}, controller)
	if err != nil {
		t.Fatal(err)
	}
	// 宽度足以让 351 DIP 详情页推挤主聊天，而不是触发 <=700 DIP 的 cover 兜底。
	tester := ui.NewTesterWith(a.NativeView(), 1920, 1080, ui.TesterOptions{
		Now: now, Preferences: ui.Preferences{ReduceMotion: true},
	})
	tester.UseScreenReader()
	scenarioLogin(t, tester, controller)
	clickNativeUI(t, tester, "连接")
	waitNativeUI(t, tester, controller, func(s uimodel.State) bool {
		_, target := chatEntryOf(controller, replyThreadTargetChat)
		return s.Connection == model.Connected && s.ActiveChatID == "oc_chat" && !s.Busy &&
			strings.Contains(s.Transcript, replyThreadRootText) && target
	})

	// 1) 根消息 hover 工具条保留“引用”，点击后进入官方回复条。
	// 根文本同时出现在会话列表预览与详情气泡；只悬停主详情区的那个节点。
	detailMinX := float32(app.ChatListWidth + app.NavWidth + app.NavDividerWidth)
	var rootRect ui.Rect
	rootFound := false
	for _, info := range tester.AccessAll() {
		if info.Name == replyThreadRootText && info.Bounds.X >= detailMinX {
			rootRect = info.Bounds
			rootFound = true
			break
		}
	}
	if !rootFound {
		t.Fatalf("主详情区未找到根消息节点: %v", tester.Texts())
	}
	tester.Move(rootRect.X+rootRect.W/2, rootRect.Y+rootRect.H/2)
	tester.Frame()
	if _, ok := tester.Access("消息操作"); !ok {
		t.Fatalf("根消息工具条未弹出: %v", tester.Texts())
	}
	if rect, ok := tester.Find("引用"); ok {
		tester.Move(rect.X+rect.W/2, rect.Y+rect.H/2)
		tester.Frame()
	}
	clickNativeUI(t, tester, "引用")
	waitNativeUI(t, tester, controller, func(s uimodel.State) bool {
		return s.ActiveReply != nil && s.ActiveReply.MessageID == replyThreadRootID &&
			s.ActiveReply.RootID == replyThreadRootID && strings.Contains(s.ActiveReply.Text, replyThreadRootText)
	})
	if _, ok := tester.Access("回复条"); !ok {
		t.Fatalf("引用后未显示官方回复条: %v", tester.Texts())
	}

	// 2) SetDraft 后经生产发送按钮发出第一条普通会话回复。
	if err := controller.SetDraft(replyThreadMainText); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	clickNativeUI(t, tester, "发送")
	waitNativeUI(t, tester, controller, func(s uimodel.State) bool {
		count, ok := replyThreadRootCount(controller)
		return s.ActiveReply == nil && s.Draft == "" && ok && count == 1 && replyThreadHasMessage(controller, replyThreadMainID)
	})
	putMu.Lock()
	putCount := len(puts)
	if putCount != 1 {
		captured := append([]replyThreadPutRequest(nil), puts...)
		putMu.Unlock()
		t.Fatalf("第一条回复 cmd 5 次数 = %d, puts=%+v", putCount, captured)
	}
	firstPut := puts[0]
	putMu.Unlock()
	if firstPut.text != replyThreadMainText || firstPut.rootID != replyThreadRootID ||
		firstPut.parentID != replyThreadRootID || firstPut.isReplyThread {
		t.Fatalf("主 composer cmd 5 字段错误: %+v", firstPut)
	}

	// 3) 主列表出现回复气泡/引用头，根消息蓝行乐观显示 1 条回复。
	tester.Frame()
	if !tester.HasText(replyThreadMainText) {
		t.Fatalf("主列表未出现回复气泡: %v", tester.Texts())
	}
	if _, ok := tester.Access("回复引用头"); !ok {
		t.Fatalf("主列表回复气泡缺少引用头: %v", tester.Texts())
	}
	if _, ok := replyThreadAccessBounds(tester, "根消息回复计数"); !ok || !tester.HasText("1 条回复") {
		t.Fatalf("根消息未显示 1 条回复蓝行: %v", tester.Texts())
	}

	// 先建立主草稿，再打开详情，后续关闭面板必须原样恢复。
	if err := controller.SetDraft(replyThreadMainDraft); err != nil {
		t.Fatal(err)
	}
	clickNativeUI(t, tester, "1 条回复")
	waitNativeUI(t, tester, controller, func(s uimodel.State) bool {
		return s.ActiveThread != nil && !s.ActiveThread.Loading && s.ActiveThread.Error == "" &&
			s.ActiveThread.RootID == replyThreadRootID && len(s.ActiveThread.Replies) == 1
	})
	commands := waitGatewayCommand(t, g, "23")
	if commands["23"] != 1 || commands["8"] != 1 {
		t.Fatalf("cmd 23/cmd 8 请求次数 = %d/%d", commands["23"], commands["8"])
	}
	putMu.Lock()
	if !reflect.DeepEqual(repliesRootIDs, []string{replyThreadRootID}) {
		captured := append([]string(nil), repliesRootIDs...)
		putMu.Unlock()
		t.Fatalf("cmd 23 root_id = %v", captured)
	}
	if !reflect.DeepEqual(pulledMessageIDs, [][]string{{replyThreadRootID, replyThreadMainID}}) {
		captured := make([][]string, len(pulledMessageIDs))
		for i := range pulledMessageIDs {
			captured[i] = append([]string(nil), pulledMessageIDs[i]...)
		}
		putMu.Unlock()
		t.Fatalf("cmd 8 message_ids = %v", captured)
	}
	putMu.Unlock()

	// 4) 详情页、回复列表与独立 composer 均由真实控制器快照渲染。
	panel, ok := tester.Access("回复详情页")
	if !ok || panel.Bounds.W != app.ThreadPanelWidth {
		t.Fatalf("详情页几何错误: ok=%v panel=%+v texts=%v", ok, panel, tester.Texts())
	}
	if _, ok := tester.Access("回复列表"); !ok {
		t.Fatalf("详情页缺少回复列表: %v", tester.Texts())
	}
	input, ok := tester.Access("线程回复输入框")
	if !ok || !strings.HasPrefix(input.Placeholder, "发送给 ") {
		t.Fatalf("详情页独立 composer 错误: ok=%v input=%+v", ok, input)
	}
	if !tester.HasText("详情页") || !tester.HasText(replyThreadMainText) {
		t.Fatalf("详情页未显示标题与 cmd23/cmd8 回复: %v", tester.Texts())
	}
	if got := controller.State().Draft; got != replyThreadMainDraft {
		t.Fatalf("打开详情破坏主草稿: %q", got)
	}

	// 5) 面板发送第二条回复：root=parent=根、false；面板列表与根计数更新。
	if err := controller.SetThreadDraft(replyThreadPanelText); err != nil {
		t.Fatal(err)
	}
	waitNativeUI(t, tester, controller, func(s uimodel.State) bool {
		return s.ActiveThread != nil && s.ActiveThread.Draft == replyThreadPanelText
	})
	panelInput, ok := tester.Access("线程回复输入框")
	if !ok || panelInput.Value != replyThreadPanelText || panelInput.Disabled {
		t.Fatalf("面板草稿未投影到独立输入框: ok=%v input=%+v", ok, panelInput)
	}
	clickNativeUI(t, tester, "发送线程回复")
	waitNativeUI(t, tester, controller, func(s uimodel.State) bool {
		if s.ActiveThread == nil || s.ActiveThread.Draft != "" || len(s.ActiveThread.Replies) != 2 || s.ActiveThread.Root == nil {
			return false
		}
		count, ok := replyThreadRootCount(controller)
		return ok && count == 2 && s.ActiveThread.Root.ReplyCount == 2 && replyThreadHasMessage(controller, replyThreadPanelID)
	})
	putMu.Lock()
	secondPutCount := len(puts)
	if secondPutCount != 2 {
		captured := append([]replyThreadPutRequest(nil), puts...)
		putMu.Unlock()
		t.Fatalf("面板回复 cmd 5 次数 = %d, puts=%+v", secondPutCount, captured)
	}
	secondPut := puts[1]
	putMu.Unlock()
	if secondPut.text != replyThreadPanelText || secondPut.rootID != replyThreadRootID ||
		secondPut.parentID != replyThreadRootID || secondPut.isReplyThread {
		t.Fatalf("面板 cmd 5 字段错误: %+v", secondPut)
	}
	tester.Frame()
	if !tester.HasText(replyThreadPanelText) || !tester.HasText("2 条回复") {
		t.Fatalf("面板发送后列表/计数未更新: %v", tester.Texts())
	}

	// 6) cmd 6 PushMessagesRequest.threads 推 count=3，主列表与面板共同校正。
	threadPush, err := goproto.Marshal(&pbmessages.PushMessagesRequest{Threads: map[string]*pbentities.Thread{
		"omt_iter025_root": {
			Id: goproto.String("omt_iter025_root"), RootMessageId: goproto.String(replyThreadRootID),
			ReplyCount: goproto.Int32(3), NoReplyCount: goproto.Int32(1),
			UpdateTime: goproto.Int64(now.Unix()), LatestReplyTime: goproto.Int64(now.Unix()),
		},
	}})
	if err != nil {
		t.Fatal(err)
	}
	pushSink <- proto.WrapFrame(proto.Packet{SID: "sid-iter025-threads", PayloadType: proto.PayloadPB, Command: proto.CommandPush, Payload: threadPush}, now)
	waitNativeUI(t, tester, controller, func(s uimodel.State) bool {
		count, ok := replyThreadRootCount(controller)
		return ok && count == 3 && s.ActiveThread != nil && s.ActiveThread.Root != nil && s.ActiveThread.Root.ReplyCount == 3
	})
	tester.Frame()
	if !tester.HasText("3 条回复") {
		t.Fatalf("cmd6 threads 后未显示 3 条回复: %v", tester.Texts())
	}
	mainReplyMeta, mainOK := replyThreadAccessBounds(tester, "根消息回复计数")
	if !mainOK || mainReplyMeta.X >= panel.Bounds.X {
		t.Fatalf("主列表蓝行未随 cmd6 更新: meta=%+v panel=%+v", mainReplyMeta, panel.Bounds)
	}

	// 8) 详情头部合并转发收集根 + 两条回复，保持 position 顺序。
	clickNativeUI(t, tester, "转发")
	tester.Frame()
	// iter-043 官方弹窗单选即转发（multiSingle）。
	clickNativeUI(t, tester, "转发目标 转发目标")
	waitNativeUI(t, tester, controller, func(s uimodel.State) bool {
		return strings.Contains(s.ActionStatus, "已转发到")
	})
	putMu.Lock()
	if !reflect.DeepEqual(mergeIDs, []string{replyThreadRootID, replyThreadMainID, replyThreadPanelID}) {
		captured := append([]string(nil), mergeIDs...)
		putMu.Unlock()
		t.Fatalf("详情合并转发 message_ids = %v", captured)
	}
	if !reflect.DeepEqual(mergeChatIDs, []string{replyThreadTargetChat}) || mergeLocale != "zh-CN" {
		capturedIDs := append([]string(nil), mergeIDs...)
		capturedChats := append([]string(nil), mergeChatIDs...)
		locale := mergeLocale
		putMu.Unlock()
		t.Fatalf("详情合并转发目标/语言 = %v %q ids=%v", capturedChats, locale, capturedIDs)
	}
	putMu.Unlock()

	// 7) 关闭详情不破坏主 composer 草稿，也不重新进入回复态。
	clickNativeUI(t, tester, "关闭")
	waitNativeUI(t, tester, controller, func(s uimodel.State) bool {
		return s.ActiveThread == nil && s.Draft == replyThreadMainDraft && s.ActiveReply == nil
	})
	tester.Frame()
	composerInput, ok := tester.Access("消息输入框")
	if !ok || composerInput.Value != replyThreadMainDraft {
		t.Fatalf("关闭详情后主 composer 草稿未保留: %#v", composerInput)
	}

	// 最终网关计数只断言本场景关键命令，避免会话名/回应自动刷新等异步请求耦合。
	commands = waitGatewayCommand(t, g, "1201")
	if commands["5"] != 2 || commands["23"] != 1 || commands["8"] != 1 || commands["1201"] != 1 {
		t.Fatalf("回复线程关键网关命令次数错误: %v", commands)
	}
}
