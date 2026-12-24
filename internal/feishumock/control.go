package feishumock

// 控制面（独立 loopback HTTP）：进程外的生产二进制经它驱动 Mock——场景
// 复位、二维码状态机、通信 journal 查询。进程内测试直接调用 Server 方法，
// 两者共享同一实现。推送/故障注入端点由 M3b/M3c 扩展。

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
)

func (s *Server) controlMux() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /control/reset", func(w http.ResponseWriter, r *http.Request) {
		s.Reset()
		writeJSON(w, map[string]any{"code": 0})
	})
	mux.HandleFunc("POST /control/qr/status", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Status int `json:"status"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, "feishumock: 非法 JSON: "+err.Error(), http.StatusBadRequest)
			return
		}
		s.SetQRNextStatus(body.Status)
		writeJSON(w, map[string]any{"code": 0})
	})
	mux.HandleFunc("GET /control/journal", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, map[string]any{"code": 0, "data": s.Journal()})
	})
	mux.HandleFunc("DELETE /control/journal", func(w http.ResponseWriter, r *http.Request) {
		s.ResetJournal()
		writeJSON(w, map[string]any{"code": 0})
	})
	mux.HandleFunc("GET /control/state", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, map[string]any{"code": 0, "data": s.stateSnapshot()})
	})
	// 推送族触发（外部进程驱动 Mock 的主通道）。
	mux.HandleFunc("POST /control/push", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Type      string `json:"type"` // message | gzip_message | reaction | read | batchcopy | sidonly
			ChatID    string `json:"chat_id"`
			SenderID  string `json:"sender_id"`
			Text      string `json:"text"`
			MessageID string `json:"message_id"`
			ReadCount int32  `json:"read_count"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, "feishumock: 非法 JSON: "+err.Error(), http.StatusBadRequest)
			return
		}
		sender := body.SenderID
		if sender == "" {
			sender = peerUserID
		}
		var err error
		switch body.Type {
		case "message":
			err = s.PushMessage(body.ChatID, sender, body.Text)
		case "gzip_message":
			err = s.PushMessageEncoded(body.ChatID, sender, body.Text, "gzip")
		case "reaction":
			if err0 := s.PutReactionForTest(body.MessageID, sender); err0 != nil {
				err = err0
				break
			}
			err = s.PushReactionEvent(body.MessageID)
		case "read":
			err = s.PushReadReceipt(body.ChatID, body.MessageID, body.ReadCount)
		case "batchcopy":
			err = s.PushBatchCopy(body.ChatID)
		case "sidonly":
			err = s.PushSidOnly()
		default:
			http.Error(w, "feishumock: 未知推送类型 "+body.Type, http.StatusBadRequest)
			return
		}
		if err != nil {
			http.Error(w, "feishumock: 推送失败: "+err.Error(), http.StatusBadRequest)
			return
		}
		writeJSON(w, map[string]any{"code": 0})
	})
	// WS 断连故障注入。
	mux.HandleFunc("POST /control/ws/close", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Abnormal bool `json:"abnormal"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, "feishumock: 非法 JSON: "+err.Error(), http.StatusBadRequest)
			return
		}
		s.CloseConns(body.Abnormal)
		writeJSON(w, map[string]any{"code": 0})
	})
	// 网关命令故障注入（HTTP 状态）。
	mux.HandleFunc("POST /control/fault", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Command     int32  `json:"command"`
			HTTPStatus  int    `json:"http_status"` // 0 清除
			ContentType string `json:"content_type"`
			Body        string `json:"body"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, "feishumock: 非法 JSON: "+err.Error(), http.StatusBadRequest)
			return
		}
		s.SetFaultResponse(body.Command, body.HTTPStatus, body.ContentType, body.Body)
		writeJSON(w, map[string]any{"code": 0})
	})
	return mux
}

// stateSnapshot 暴露场景状态摘要（控制面 GET /control/state）。
func (s *Server) stateSnapshot() map[string]any {
	s.state.mu.Lock()
	defer s.state.mu.Unlock()
	return map[string]any{
		"self_user": map[string]any{"id": s.state.self.ID, "name": s.state.self.Name},
	}
}

// ControlRequest 是控制面请求的便捷封装（测试/CLI 用）。
func ControlRequest(addr, method, path, body string) (*http.Response, error) {
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req, err := http.NewRequest(method, "http://"+addr+path, reader)
	if err != nil {
		return nil, err
	}
	return http.DefaultClient.Do(req)
}
