package feishumock

// scenario 是 Mock 的有状态场景：跨接口共享一份状态（用户/会话/消息/日历…），
// 保证"发送后历史/补收可见、写入后查询可见"。M3a 先含二维码登录状态机与
// 自身用户；会话/消息/联系人/日历状态由 M3b 扩展。

import (
	"fmt"
	"sync"
	"time"
)

// 二维码轮询状态（与 auth.QrPollStatus 数值一致，避免依赖）。
const (
	qrStatusWaiting  = 1
	qrStatusScanned  = 2
	qrStatusCanceled = 3
	qrStatusError    = 4
	qrStatusExpired  = 5
	qrStatusSuccess  = 0
)

type user struct {
	ID    string
	Name  string
	IsBot bool
}

type qrFlow struct {
	mu      sync.Mutex
	token   string
	flowKey string
	// nextStatus 是下一次 polling 的应答状态；默认 success（首轮即可完成登录），
	// 控制面可改为 waiting/scanned/expired 驱动状态迁移测试。
	nextStatus int
	inited     bool
}

func (q *qrFlow) start() (token, flowKey string) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.inited = true
	q.token = fmt.Sprintf("mock-qr-token-%d", time.Now().UnixNano())
	q.flowKey = fmt.Sprintf("mock-flow-%d", time.Now().UnixNano())
	return q.token, q.flowKey
}

func (q *qrFlow) take() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	status := q.nextStatus
	// 默认一次性：success/expired 保持待测试显式复位，waiting 下一轮自动成功
	// 由控制面决定；这里仅返回，不改写。
	return status
}

func (q *qrFlow) setNext(status int) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.nextStatus = status
}

func (q *qrFlow) validKey(key string) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.inited && key == q.flowKey
}

type scenario struct {
	mu  sync.Mutex
	now func() time.Time

	self user

	qr qrFlow
	// qrSessions 记录每个 flow 的最终化 cookie（简单实现：全局一份会话值）。
	sessionCookie string
	deviceCookie  string
	csrfCookie    string

	im *imState
	// calendar 是日历场景状态（M3c）。
	calendar *calendarState
	// media 是媒体/上传状态（M3c）。
	media *mediaState
	// tenant 是租户身份（迭代 019 反馈 #4 提升为场景级单一事实源）：自账号
	// 所属租户 ID/名称，供 cmd 46 Chatter.TenantId、cmd 300 租户名、2152 系
	// 资料卡等各命令面统一投影，避免跨模块字段漂移。
	tenant tenantIdentity
}

// tenantIdentity 是场景租户身份。
type tenantIdentity struct {
	ID   string
	Name string
}

func newScenario(now func() time.Time) *scenario {
	return &scenario{
		now: now,
		self: user{
			ID:   selfUserID,
			Name: "Test User",
		},
		sessionCookie: "mock-session-cookie",
		deviceCookie:  "mock-device-id",
		csrfCookie:    "mock-csrf-token",
		im:            newIMState(),
		calendar:      newCalendarState(),
		media:         newMediaState(),
		tenant:        tenantIdentity{ID: "7000000000000001", Name: "Mock 企业"},
	}
}

// Tenant 返回场景租户身份（命令面投影统一取自这里）。
func (s *scenario) Tenant() tenantIdentity {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.tenant
}

func (s *scenario) reset() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.qr = qrFlow{}
	s.im.reset()
	s.calendar.reset()
	s.media.reset()
}
