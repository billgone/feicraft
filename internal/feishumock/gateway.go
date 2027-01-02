package feishumock

// HTTP 网关：POST /im/gateway/，请求/响应均为裸 improto.Packet（无 Frame）。
// 按 X-Command 分派到命令处理器；未注册命令显式失败（禁静默兜底）。
// 真机语义：响应不回显请求命令，Packet.status==0 为成功判据
// （docs/research/feishu-gateway-protocol.md §1.3、pb-desc-arbitration.md）。

import (
	"errors"
	"fmt"
	"io"
	"net/http"

	"github.com/billgone/feicraft/internal/proto"
	goproto "google.golang.org/protobuf/proto"
)

const maxGatewayBodyBytes = 8 << 20

func (s *Server) installGatewayRoutes() {
	for _, domain := range []string{"feishu.cn", "larksuite.com"} {
		s.route.add("internal-api-lark-api."+domain, "/im/gateway/", http.MethodPost, s.handleGateway)
	}
}

// commandHandler 处理单个网关命令：入参请求 Packet 的 payload，返回响应消息。
type commandHandler func(s *Server, req *proto.Packet) (goproto.Message, error)

// handleGateway 收包 → 分派 → 回包（故障注入优先于分派）。
func (s *Server) handleGateway(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxGatewayBodyBytes))
	if err != nil {
		http.Error(w, "feishumock: 读取网关请求失败", http.StatusBadRequest)
		return
	}
	packet, err := proto.ParsePacket(body)
	if err != nil {
		http.Error(w, "feishumock: 非法 Packet", http.StatusBadRequest)
		return
	}
	s.mu.Lock()
	hook := s.commandHooks[packet.Command]
	capture := s.commandCapture
	s.mu.Unlock()
	if capture != nil {
		// 捕获在故障注入之前：故障也是"请求已到达"的证据。
		capture(packet.Command, packet.Payload)
	}
	if fault, ok := s.faultOf(packet.Command); ok {
		if fault.Body == "" && fault.ContentType == "" {
			http.Error(w, fmt.Sprintf("feishumock: 命令 %d 故障注入 HTTP %d", packet.Command, fault.Status), fault.Status)
			return
		}
		if fault.ContentType != "" {
			w.Header().Set("Content-Type", fault.ContentType)
		}
		w.WriteHeader(fault.Status)
		_, _ = w.Write([]byte(fault.Body))
		return
	}
	handler, ok := gatewayCommands[packet.Command]
	// 40102 同时被旧联系人 V2 搜索与 iter-048 云文档使用。联系人面会在
	// installContactCommands 中覆盖注册表，因此云文档请求在分派时显式优先，
	// 旧 SMART_SEARCH 请求仍保留原有处理器语义。
	if packet.Command == cmdSearchCloudDocs && !isLegacyUniversalSearchV2Request(packet.Payload) {
		handler = (*Server).cmdSearchCloudDocs
		ok = true
	}
	if !ok && hook == nil {
		s.journ.add(JournalEntry{Kind: KindHTTP, Dir: "in", Host: requestHost(r), Path: r.URL.Path,
			Command: fmt.Sprint(packet.Command), Unmatched: "未注册命令"})
		http.Error(w, fmt.Sprintf("feishumock: 未注册网关命令 %d", packet.Command), http.StatusBadRequest)
		return
	}
	var payload []byte
	if hook != nil {
		// 场景钩子沿用旧假网关语义：入参是完整请求信封（裸 Packet）字节。
		custom, err := hook(body)
		if err != nil {
			s.journ.add(JournalEntry{Kind: KindHTTP, Dir: "in", Host: requestHost(r), Path: r.URL.Path,
				Command: fmt.Sprint(packet.Command), Unmatched: err.Error()})
			http.Error(w, fmt.Sprintf("feishumock: 命令 %d 场景钩子失败: %v", packet.Command, err), http.StatusBadRequest)
			return
		}
		payload = custom
	} else {
		respMessage, err := handler(s, &packet)
		if err != nil {
			s.journ.add(JournalEntry{Kind: KindHTTP, Dir: "in", Host: requestHost(r), Path: r.URL.Path,
				Command: fmt.Sprint(packet.Command), Unmatched: err.Error()})
			http.Error(w, fmt.Sprintf("feishumock: 命令 %d 处理失败: %v", packet.Command, err), http.StatusBadRequest)
			return
		}
		encoded, err := goproto.Marshal(respMessage)
		if err != nil {
			http.Error(w, "feishumock: 编码响应失败", http.StatusInternalServerError)
			return
		}
		payload = encoded
	}
	w.Header().Set("Content-Type", "application/x-protobuf")
	_, _ = w.Write(proto.MarshalPacket(proto.Packet{
		PayloadType: proto.PayloadPB,
		Command:     packet.Command,
		Status:      0,
		Payload:     payload,
	}))
	return
}

// faultResponse 是按命令注入的 HTTP 错误响应（迭代 019 反馈 #3）：
// 显式错误 UI 的 e2e 可直接注入 status/body，不再依赖测试内 fake。
type faultResponse struct {
	Status      int
	ContentType string
	Body        string
}

func (s *Server) faultOf(command int32) (faultResponse, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	fault, ok := s.faults[command]
	return fault, ok
}

// faultStatus 返回命令的故障注入 HTTP 状态（0=正常）。
func (s *Server) faultStatus(command int32) int {
	fault, ok := s.faultOf(command)
	if !ok {
		return 0
	}
	return fault.Status
}

// SetFault 注入/清除网关命令的 HTTP 状态故障（控制面；默认脱敏 body）。
func (s *Server) SetFault(command int32, httpStatus int) {
	s.SetFaultResponse(command, httpStatus, "", "")
}

// SetFaultResponse 注入/清除按命令的完整错误响应；status=0 清除。
func (s *Server) SetFaultResponse(command int32, httpStatus int, contentType, body string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.faults == nil {
		s.faults = map[int32]faultResponse{}
	}
	if httpStatus == 0 {
		delete(s.faults, command)
		return
	}
	s.faults[command] = faultResponse{Status: httpStatus, ContentType: contentType, Body: body}
}

// 网关命令号（proto 包未命名的沿用生产常量字面量；依据
// docs/research/feishu-gateway-protocol.md §3 与 internal/feishu 各文件）。
const (
	cmdDeleteMessage         int32 = 9
	cmdPutChat               int32 = 13
	cmdPutReadMessages       int32 = 40
	cmdPullPositions         int32 = 43
	cmdPullChatters          int32 = 46
	cmdPutTransmit           int32 = 51
	cmdPutMergeForward       int32 = 1201
	cmdPatchChatSetting      int32 = 60
	cmdPullChattersResign    int32 = 71
	cmdPullFeedCards         int32 = 1000
	cmdGetFlags              int32 = 2484
	cmdPullMessagePreviews   int32 = 1310
	cmdGetTempPreviewByBatch int32 = 1329
	cmdRecentTransmitTargets int32 = 900009
	cmdRecentVisitTargets    int32 = 900037
	cmdSearchCloudDocs       int32 = 40102
)

// gatewayCommands 是网关命令注册表（M3b IM 核心；联系人/日历由 M3c 扩展）。
var gatewayCommands = map[int32]commandHandler{
	proto.CommandPutMessage:        (*Server).cmdPutMessage,
	proto.CommandPullMessagesByIds: (*Server).cmdPullMessagesByIds,
	cmdDeleteMessage:               (*Server).cmdDeleteMessage,
	cmdPutChat:                     (*Server).cmdPutChat,
	proto.CommandPullReactions:     (*Server).cmdPullReactions,
	proto.CommandPullThreadReplies: (*Server).cmdPullReplies,
	proto.CommandPutReaction:       (*Server).cmdPutReaction,
	proto.CommandDeleteReaction:    (*Server).cmdDeleteReaction,
	cmdPutReadMessages:             (*Server).cmdMarkRead,
	cmdPullPositions:               (*Server).cmdPullByPositions,
	cmdPullChatters:                (*Server).cmdPullChatters,
	cmdPutTransmit:                 (*Server).cmdPutTransmit,
	cmdPutMergeForward:             (*Server).cmdPutMergeForward,
	cmdPatchChatSetting:            (*Server).cmdPatchChatSetting,
	proto.CommandPullChatsByIds:    (*Server).cmdPullChats,
	cmdPullChattersResign:          (*Server).cmdPullChattersResignStatus,
	cmdPullFeedCards:               (*Server).cmdPullFeedCards,
	cmdGetFlags:                    (*Server).cmdGetFlags,
	cmdPullMessagePreviews:         (*Server).cmdPullMessagePreviews,
	cmdGetTempPreviewByBatch:       (*Server).cmdGetTempPreviewByBatch,
	cmdRecentTransmitTargets:       (*Server).cmdRecentTransmitTargets,
	cmdRecentVisitTargets:          (*Server).cmdRecentVisitTargets,
	proto.CommandPullPacketsBySids: (*Server).cmdPullPacketsBySids,
	cmdUpdateMessageFlags:          (*Server).cmdUpdateMessageFlags,
	cmdCreateMessageChatPin:        (*Server).cmdCreateMessageChatPin,
	cmdDeleteUniversalPin:          (*Server).cmdDeleteUniversalChatPin,
	cmdGetChatPinInfo:              (*Server).cmdGetChatPinInfo,
	cmdStickChatPinToTop:           (*Server).cmdStickChatPinToTop,
	cmdPutMessageLink:              (*Server).cmdPutMessageLink,
	cmdTranslateMessagesV3:         (*Server).cmdTranslateMessagesV3,
	cmdRemoveMessagesUser:          (*Server).cmdRemoveMessagesFromUser,
	cmdDeriveMessagesToDoc:         (*Server).cmdDeriveMessagesToDoc,
	cmdSearchCloudDocs:             (*Server).cmdSearchCloudDocs,
}

// requireChat 校验会话存在；缺失按显式错误返回（禁静默兜底）。
func (s *Server) requireChat(chatID string) (*chat, error) {
	if chatID == "" {
		return nil, errors.New("chat_id 为空")
	}
	s.state.im.mu.Lock()
	defer s.state.im.mu.Unlock()
	c, ok := s.state.im.chats[chatID]
	if !ok {
		return nil, fmt.Errorf("会话不存在: %s", chatID)
	}
	return c, nil
}
