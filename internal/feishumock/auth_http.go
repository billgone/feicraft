package feishumock

// 认证面：二维码扫码登录（init/polling/app）、最终化跳转、CSRF、用户信息、
// 网关票据与主 settings。响应形态与生产 auth 层的协议研究一致
// （docs/research/feishu-gateway-protocol.md §1.1、local-login-uri.md）。

import (
	"encoding/json"
	"net/http"
	"strings"
)

// domainOf 从请求主机推导区域根域（accounts.feishu.cn → feishu.cn）。
func domainOf(host string) string {
	host = trimLower(host)
	if host == "" {
		return ""
	}
	parts := strings.SplitN(host, ".", 2)
	if len(parts) < 2 {
		return host
	}
	return parts[1]
}

func webOriginOf(host string) string {
	return "https://open-dev." + domainOf(host)
}

func writeJSON(w http.ResponseWriter, body any) {
	w.Header().Set("Content-Type", "application/json")
	enc := json.NewEncoder(w)
	_ = enc.Encode(body)
}

func (s *Server) installAuthRoutes() {
	for _, domain := range []string{"feishu.cn", "larksuite.com"} {
		s.route.add("accounts."+domain, "/accounts/qrlogin/init", http.MethodPost, s.handleQRInit)
		s.route.add("accounts."+domain, "/accounts/qrlogin/polling", http.MethodPost, s.handleQRPolling)
		s.route.add("accounts."+domain, "/accounts/app", http.MethodPost, s.handleLoginApp)
		s.route.add("login."+domain, "/suite/passport/frontier_ticket/", http.MethodGet, s.handleTicket)
		s.route.add("internal-api-lark-api."+domain, "/accounts/web/user", http.MethodGet, s.handleWebUser)
		s.route.add("internal-api-lark-api."+domain, "/accounts/csrf", http.MethodPost, s.handleCSRF)
		s.route.add("internal-api-lark-api."+domain, "/settings/v3/", http.MethodGet, s.handleSettings)
		s.route.add("open-dev."+domain, "/next/messenger", "", s.handleFinalizeHop)
	}
}

// handleQRInit 响应 code=0、data.step_info.token 与 X-Flow-Key 响应头。
func (s *Server) handleQRInit(w http.ResponseWriter, r *http.Request) {
	token, flowKey := s.state.qr.start()
	w.Header().Set("X-Flow-Key", flowKey)
	writeJSON(w, map[string]any{
		"code": 0,
		"data": map[string]any{
			"next_step": "qr_login_polling",
			"step_info": map[string]any{"token": token},
		},
	})
}

// handleQRPolling 按 scenario 状态机应答；success 时下发会话 cookie 并给出
// redirect 模式的 enter_app 步骤。
func (s *Server) handleQRPolling(w http.ResponseWriter, r *http.Request) {
	if !s.state.qr.validKey(r.Header.Get("X-Flow-Key")) {
		http.Error(w, "feishumock: polling 缺少有效 X-Flow-Key", http.StatusBadRequest)
		return
	}
	status := s.state.qr.take()
	switch status {
	case qrStatusSuccess:
		host := requestHost(r)
		// 会话 cookie 必须带区域根域（auth 只采纳飞书/Lark 域的 cookie）。
		w.Header().Add("Set-Cookie", "session="+s.state.sessionCookie+"; Domain=."+domainOf(host)+"; Path=/; Secure; HttpOnly")
		w.Header().Add("Set-Cookie", "passport_web_did="+s.state.deviceCookie+"; Domain=."+domainOf(host)+"; Path=/; Secure")
		writeJSON(w, map[string]any{
			"code": 0,
			"data": map[string]any{
				"next_step": "enter_app",
				"step_info": map[string]any{
					"status": 0, "mode": "redirect", "cross_login_uri": webOriginOf(host) + "/next/messenger",
				},
			},
		})
	case qrStatusWaiting, qrStatusScanned:
		writeJSON(w, map[string]any{
			"code": 0,
			"data": map[string]any{
				"next_step": "qr_login_polling",
				"step_info": map[string]any{"status": status},
			},
		})
	case qrStatusExpired:
		writeJSON(w, map[string]any{
			"code": 0,
			"data": map[string]any{
				"next_step": "qr_login_polling",
				"step_info": map[string]any{"status": qrStatusExpired},
			},
		})
	default:
		writeJSON(w, map[string]any{
			"code": 0,
			"data": map[string]any{
				"next_step": "qr_login_polling",
				"step_info": map[string]any{"status": status},
			},
		})
	}
}

// handleLoginApp 支持 login_app 最终化变体（根级 user_id/flow_type）。
func (s *Server) handleLoginApp(w http.ResponseWriter, r *http.Request) {
	host := requestHost(r)
	w.Header().Add("Set-Cookie", "session="+s.state.sessionCookie+"; Domain=."+domainOf(host)+"; Path=/; Secure; HttpOnly")
	writeJSON(w, map[string]any{"code": 0, "data": map[string]any{"user_id": s.state.self.ID}})
}

// handleFinalizeHop 最终化跳转目标：下发伴随 cookie 并返回 200。
func (s *Server) handleFinalizeHop(w http.ResponseWriter, r *http.Request) {
	host := requestHost(r)
	w.Header().Add("Set-Cookie", "session="+s.state.sessionCookie+"; Domain=."+domainOf(host)+"; Path=/; Secure; HttpOnly")
	w.WriteHeader(http.StatusOK)
}

// handleTicket 响应非空 ticket（网关鉴权材料）。
func (s *Server) handleTicket(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, map[string]any{"code": 0, "ticket": "mock-ticket-1"})
}

// handleWebUser 响应登录用户身份（Validate 要求 data.user.id）。
func (s *Server) handleWebUser(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, map[string]any{
		"code": 0,
		"data": map[string]any{"user": map[string]any{"id": s.state.self.ID, "name": s.state.self.Name}},
	})
}

// handleCSRF 补取 swp_csrf_token（缺失不阻塞登录，这里始终下发）。
func (s *Server) handleCSRF(w http.ResponseWriter, r *http.Request) {
	host := requestHost(r)
	w.Header().Add("Set-Cookie", "swp_csrf_token="+s.state.csrfCookie+"; Domain=."+domainOf(host)+"; Path=/; Secure")
	writeJSON(w, map[string]any{"code": 0})
}

// handleSettings 主 settings：Validate 要求 meta.complete=true 与 appKey。
func (s *Server) handleSettings(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, map[string]any{
		"meta": map[string]any{"complete": true},
		"data": map[string]any{
			"client_frontier_config": map[string]any{"lark_frontier_app_key": "mock-app-key"},
		},
	})
}

// SetQRNextStatus 控制下一次 polling 的应答状态（进程内控制面）。
func (s *Server) SetQRNextStatus(status int) { s.state.qr.setNext(status) }

// SelfUser 返回 Mock 登录用户（测试断言用）。
func (s *Server) SelfUser() user {
	s.state.mu.Lock()
	defer s.state.mu.Unlock()
	return s.state.self
}
