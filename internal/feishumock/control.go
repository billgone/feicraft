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
