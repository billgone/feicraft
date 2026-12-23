package feishumock

// 测试支撑 API（迭代 021 M3d）：把旧假网关的场景语义（命令级脚本覆盖、
// 连接即推送序列、触发式推送、连接计数与请求捕获）统一到 feishumock，
// 供 internal/app、internal/desktop 等测试通过统一装配切换。

import (
	"fmt"
	"sync"
)

// SetCommandHook 注册命令级覆盖脚本：优先于默认有状态处理器，入参请求
// payload、返回原始响应 payload。场景测试沿用旧 gatewayConfig 钩子语义。
func (s *Server) SetCommandHook(command int32, hook func(payload []byte) ([]byte, error)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.commandHooks == nil {
		s.commandHooks = map[int32]func(payload []byte) ([]byte, error){}
	}
	if hook == nil {
		delete(s.commandHooks, command)
		return
	}
	s.commandHooks[command] = hook
}

// SetCommandCapture 注册全部网关命令的请求捕获（场景断言用；只记命令与
// payload，不含 header/query）。
func (s *Server) SetCommandCapture(fn func(command int32, body []byte)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.commandCapture = fn
}

// SetWSHooks 注册 WS 连接建立/关闭回调（测试同步点）。
func (s *Server) SetWSHooks(onConnect, onClose func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.onWSConnect, s.onWSClose = onConnect, onClose
}

// Upgrades 返回已发生的 WS 升级次数。
func (s *Server) Upgrades() int {
	s.ws.mu.Lock()
	defer s.ws.mu.Unlock()
	return s.ws.upgrades
}

// QueueConnectFrames 设置每个新 WS 连接建立后按序写出的帧
// （对应旧 extraPushes 语义）。
func (s *Server) QueueConnectFrames(frames [][]byte) {
	s.ws.mu.Lock()
	defer s.ws.mu.Unlock()
	s.ws.queuedFrames = append(s.ws.queuedFrames, frames...)
}

// CloseAfterFirstPush 在首次连接写出队列帧后异常断开该连接
// （对应旧 dropAfterPush：触发一次自动重连）。
func (s *Server) CloseAfterFirstPush() {
	s.ws.mu.Lock()
	defer s.ws.mu.Unlock()
	s.ws.closeAfterFirstPush = true
}

// SetPushSink 注册触发式推送通道：向该通道投递整帧即写出到当前连接
// （对应旧 pushSink 语义；通道由调用方关闭）。
func (s *Server) SetPushSink(ch chan []byte) {
	s.ws.mu.Lock()
	defer s.ws.mu.Unlock()
	s.ws.pushSink = ch
}

var _ = fmt.Sprintf
var _ = sync.Mutex{}
