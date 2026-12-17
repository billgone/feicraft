// Package model contains the headless presentation controller shared by the
// native desktop shell and deterministic integration tests.
package model

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/qiangyt/FeiCraft/internal/auth"
	"github.com/qiangyt/FeiCraft/internal/feishu"
	coremodel "github.com/qiangyt/FeiCraft/internal/model"
)

const (
	initialStatus     = "Restoring session…"
	initialIdentity   = "Not signed in"
	initialTranscript = "Chat messages will appear here."
)

// Authenticator is the auth.Service surface used by the controller.
type Authenticator interface {
	Restore(context.Context) (coremodel.SessionData, error)
	Login(context.Context) (coremodel.SessionData, error)
	SignOut(context.Context) error
}

// Client is the protocol surface used by the controller. feishu.Client directly
// satisfies it; keeping this boundary narrow makes UI tests independent of I/O.
type Client interface {
	Run(context.Context) error
	Disconnect() error
	SendText(context.Context, string, string) (string, error)
	Messages() <-chan coremodel.Message
	State() coremodel.ConnectionState
	// PullChats 经 cmd 64 拉会话详情，用于解析会话列表显示名。
	PullChats(context.Context, []string) ([]coremodel.ChatInfo, error)
}

// ReadStateClient 是可选的已读上报能力；基础 Client 不强制实现。
type ReadStateClient interface {
	MarkReadPosition(context.Context, string, int32, []string) error
}

// HistoryClient 是可选的控制器级历史能力，隐藏 protobuf 实体细节。
type HistoryClient interface {
	PullHistoryMessages(context.Context, string, []int32) ([]coremodel.Message, error)
}

// ControllerConfig accepts explicit adapters. NewServiceController supplies the
// production auth and protocol clients used by the desktop application.
type ControllerConfig struct {
	Authenticator Authenticator
	NewClient     func(coremodel.SessionData) (Client, error)
	OnChange      func(State)
}

// State is an immutable, safe-to-display snapshot. It never contains cookies,
// tickets, endpoint URLs, or other credentials.
type State struct {
	Status       string
	Identity     string
	Transcript   string
	Draft        string
	Busy         bool
	SignedIn     bool
	Connection   coremodel.ConnectionState
	ActiveChatID string
	// CanLoadEarlier 表示活动会话缓存中存在更早 position 可供加载。
	CanLoadEarlier bool
	// Chats 是会话列表快照（按最近活动排序），供原生聊天列表栏渲染。
	Chats []ChatEntry
}

// ChatEntry 是会话列表里一行会话的展示快照。Name 未解析前回退显示会话 id。
type ChatEntry struct {
	ID          string
	Name        string
	LastMessage string
	Unread      int
	Active      bool
	// AtMe 表示最后一条消息是否 @ 我（供列表 @ 徽标）。
	AtMe bool
}

// maxChatLogLines 限制每个会话保留的展示行与消息记录条数，避免长会话在
// 内存里无限增长。
const maxChatLogLines = 200

// chatRecord 是一个会话在控制器内的登记项：展示名（未解析前回退会话 id）、
// 展示行、收到的消息记录（含元数据）、未读数与末条 @我 标记。
type chatRecord struct {
	name        string
	lines       []string
	log         []coremodel.Message
	lastMessage string
	unread      int
	atMe        bool
}

// Controller serializes session and presentation transitions. Network work runs
// outside its mutex, and notifications are delivered after state is committed.
type Controller struct {
	auth     Authenticator
	factory  func(coremodel.SessionData) (Client, error)
	onChange func(State)

	ctx       context.Context
	cancel    context.CancelFunc
	runCancel context.CancelFunc

	mu         sync.Mutex
	state      State
	session    coremodel.SessionData
	client     Client
	closed     bool
	connecting bool
	// chats 是会话注册表；chatOrder 按最近活动排序（索引 0 最新）。
	chats         map[string]*chatRecord
	chatOrder     []string
	resolvedNames map[string]string
	resolving     map[string]bool
}

func NewController(cfg ControllerConfig) *Controller {
	ctx, cancel := context.WithCancel(context.Background())
	c := &Controller{
		auth: cfg.Authenticator, factory: cfg.NewClient, onChange: cfg.OnChange,
		ctx: ctx, cancel: cancel,
		state:         State{Status: initialStatus, Identity: initialIdentity, Transcript: initialTranscript, Connection: coremodel.Disconnected},
		chats:         map[string]*chatRecord{},
		resolvedNames: map[string]string{},
		resolving:     map[string]bool{},
	}
	return c
}

// NewServiceController constructs the completed auth and Feishu clients. HTTP,
// Dial, and other options are injection points for deterministic local gateways.
func NewServiceController(authOptions auth.Options, clientOptions feishu.Options) (*Controller, error) {
	service, err := auth.New(authOptions)
	if err != nil {
		return nil, err
	}
	if clientOptions.Tickets == nil {
		clientOptions.Tickets = service
	}
	if clientOptions.HTTP == nil {
		clientOptions.HTTP = authOptions.HTTP
	}
	return NewController(ControllerConfig{
		Authenticator: service,
		NewClient: func(session coremodel.SessionData) (Client, error) {
			options := clientOptions
			options.Session = session
			return feishu.New(options)
		},
	}), nil
}

// State returns the current presentation snapshot.
func (c *Controller) State() State {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.state
}

// SetChangeListener installs the native shell's notification callback.
func (c *Controller) SetChangeListener(listener func(State)) {
	c.mu.Lock()
	c.onChange = listener
	c.mu.Unlock()
}

func (c *Controller) changed() {
	c.mu.Lock()
	state, listener := c.state, c.onChange
	c.mu.Unlock()
	if listener != nil {
		listener(state)
	}
}

func (c *Controller) update(change func(*State)) {
	c.mu.Lock()
	change(&c.state)
	c.commitLocked()
	c.mu.Unlock()
	c.changed()
}

// commitLocked 把会话注册表投影进 State.Chats（按最近活动排序）。
func (c *Controller) commitLocked() {
	entries := make([]ChatEntry, 0, len(c.chatOrder))
	for _, id := range c.chatOrder {
		rec, ok := c.chats[id]
		if !ok {
			continue
		}
		entries = append(entries, ChatEntry{ID: id, Name: rec.name, LastMessage: rec.lastMessage,
			Unread: rec.unread, Active: id == c.state.ActiveChatID, AtMe: rec.atMe})
	}
	c.state.Chats = entries
}

// resetChatsLocked 清空会话注册表（新会话安装或退出登录时）。
func (c *Controller) resetChatsLocked() {
	c.chats = map[string]*chatRecord{}
	c.chatOrder = nil
	c.resolvedNames = map[string]string{}
	c.resolving = map[string]bool{}
	c.state.Chats = nil
	c.state.CanLoadEarlier = false
}

// chatLocked 取（或建）会话登记项；新登记项以已缓存名称（否则回退会话 id）
// 命名，并移到最近活动首位。
func (c *Controller) chatLocked(id string) *chatRecord {
	rec, ok := c.chats[id]
	if ok {
		return rec
	}
	name := id
	if cached, resolved := c.resolvedNames[id]; resolved && cached != "" {
		name = cached
	}
	rec = &chatRecord{name: name}
	c.chats[id] = rec
	c.touchChatLocked(id)
	return rec
}

// touchChatLocked 把会话移到最近活动首位。
func (c *Controller) touchChatLocked(id string) {
	for i, v := range c.chatOrder {
		if v == id {
			copy(c.chatOrder[1:i+1], c.chatOrder[:i])
			c.chatOrder[0] = id
			return
		}
	}
	c.chatOrder = append([]string{id}, c.chatOrder...)
}

// appendBounded 追加一行并裁剪到 maxChatLogLines。
func appendBounded(lines []string, line string) []string {
	lines = append(lines, line)
	if len(lines) > maxChatLogLines {
		lines = lines[len(lines)-maxChatLogLines:]
	}
	return lines
}

// transcriptOf 把会话展示行渲染为消息区文本；空会话显示占位文案。
func transcriptOf(lines []string) string {
	if len(lines) == 0 {
		return initialTranscript
	}
	return strings.Join(lines, "\n")
}

// scheduleChatResolveLocked 为未解析名称的会话安排一次 cmd 64 名称解析；
// 并发去重，解析结果（含空名）缓存避免重复请求。
func (c *Controller) scheduleChatResolveLocked(id string, client Client) {
	if _, resolved := c.resolvedNames[id]; resolved || c.resolving[id] {
		return
	}
	c.resolving[id] = true
	go c.resolveChat(id, client)
}

func (c *Controller) resolveChat(id string, client Client) {
	if c.ctx.Err() != nil {
		c.mu.Lock()
		delete(c.resolving, id)
		c.mu.Unlock()
		return
	}
	infos, err := client.PullChats(c.ctx, []string{id})
	name := ""
	if err == nil {
		for _, info := range infos {
			if info.ID == id {
				name = strings.TrimSpace(info.Name)
			}
		}
	}
	c.mu.Lock()
	delete(c.resolving, id)
	if err == nil {
		// 名称解析成功即缓存（空名也缓存，回退显示 id），避免重复拉取。
		c.resolvedNames[id] = name
		if rec, ok := c.chats[id]; ok && name != "" {
			rec.name = name
		}
		c.commitLocked()
	}
	c.mu.Unlock()
	if err == nil && name != "" {
		c.changed()
	}
}

// Restore loads and validates persisted credentials without starting a session.
func (c *Controller) Restore(ctx context.Context) error {
	if c.auth == nil {
		c.update(func(s *State) {
			s.Busy = false
			s.Status = "Sign in to connect. Saved credentials are unavailable or expired."
		})
		return errors.New("authentication is unavailable")
	}
	c.update(func(s *State) { s.Busy = true; s.Status = "Restoring session…" })
	data, err := c.auth.Restore(ctx)
	if err != nil {
		c.update(func(s *State) {
			s.Busy = false
			s.SignedIn = false
			s.Identity = initialIdentity
			s.Status = "Sign in to connect. Saved credentials are unavailable or expired."
		})
		return err
	}
	return c.install(data)
}

// Login runs the QR sign-in flow and persists the validated session.
func (c *Controller) Login(ctx context.Context) error {
	if c.auth == nil {
		return errors.New("authentication is unavailable")
	}
	return c.LoginWith(ctx, c.auth.Login)
}

// LoginWith lets the desktop adapter supply the QR login flow while its
// dedicated native login window shows the QR code and status transitions.
func (c *Controller) LoginWith(ctx context.Context, login func(context.Context) (coremodel.SessionData, error)) error {
	if login == nil {
		return errors.New("login flow is unavailable")
	}
	c.update(func(s *State) { s.Busy = true; s.Status = "Scan the QR code in the login window to sign in." })
	data, err := login(ctx)
	if err != nil {
		c.update(func(s *State) {
			s.Busy = false
			if ctx.Err() == nil {
				s.Status = "Sign-in did not complete. Please try again."
			}
		})
		return err
	}
	return c.install(data)
}

func (c *Controller) install(data coremodel.SessionData) error {
	client, err := c.newClient(data)
	if err != nil {
		c.update(func(s *State) { s.Busy = false; s.Status = "Session needs a fresh sign-in." })
		return err
	}
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		_ = client.Disconnect()
		return context.Canceled
	}
	c.session = data
	c.client = client
	identity := strings.TrimSpace(data.User.Name)
	if identity == "" {
		identity = "Signed in"
	}
	c.state.SignedIn = true
	c.state.Identity = identity
	c.state.Busy = false
	c.state.Status = "Signed in. Connect when ready."
	c.state.Connection = coremodel.Disconnected
	c.state.ActiveChatID = ""
	c.state.Transcript = initialTranscript
	c.resetChatsLocked()
	c.mu.Unlock()
	c.changed()
	go c.consume(client)
	return nil
}

func (c *Controller) newClient(data coremodel.SessionData) (Client, error) {
	if c.factory == nil {
		return nil, errors.New("message client is unavailable")
	}
	client, err := c.factory(data)
	if err != nil {
		return nil, err
	}
	if client == nil {
		return nil, errors.New("message client is unavailable")
	}
	return client, nil
}

// markRead 异步上报活动会话最新已读位置；失败只被忽略，不阻断接收流程。
func (c *Controller) markRead(client Client, chatID string, message coremodel.Message) {
	reader, ok := client.(ReadStateClient)
	if !ok || message.Position <= 0 {
		return
	}
	go func() {
		_ = reader.MarkReadPosition(c.ctx, chatID, message.Position, []string{message.ID})
	}()
}

// consume 接收消息并更新会话展示。
func (c *Controller) consume(client Client) {
	for {
		select {
		case <-c.ctx.Done():
			return
		case msg, ok := <-client.Messages():
			if !ok {
				return
			}
			c.mu.Lock()
			if c.client != client {
				c.mu.Unlock()
				continue
			}
			state := client.State()
			if msg.ChatID != "" {
				rec := c.chatLocked(msg.ChatID)
				rec.log = append(rec.log, msg)
				if len(rec.log) > maxChatLogLines {
					rec.log = rec.log[len(rec.log)-maxChatLogLines:]
				}
				rec.lines = appendBounded(rec.lines, msg.SenderID+": "+msg.Text)
				rec.lastMessage = msg.Text
				rec.atMe = msg.AtMe
				c.touchChatLocked(msg.ChatID)
				// 首条消息或当前会话的新消息：跟随为活动会话并渲染；其余
				// 会话只计未读，不打断当前视图。
				if c.state.ActiveChatID == "" || c.state.ActiveChatID == msg.ChatID {
					c.state.ActiveChatID = msg.ChatID
					c.state.Transcript = transcriptOf(rec.lines)
					c.state.CanLoadEarlier = hasEarlierMessages(rec)
					c.markRead(client, msg.ChatID, msg)
				} else {
					rec.unread++
				}
				c.scheduleChatResolveLocked(msg.ChatID, client)
			}
			c.state.Connection = state
			c.commitLocked()
			c.mu.Unlock()
			c.changed()
		}
	}
}

// SelectChat 把会话切换为活动会话：清零未读并把消息区渲染成该会话的记录。
func (c *Controller) SelectChat(chatID string) error {
	chatID = strings.TrimSpace(chatID)
	if chatID == "" {
		return errors.New("chat ID is required")
	}
	c.mu.Lock()
	rec, ok := c.chats[chatID]
	if ok {
		rec.unread = 0
		c.state.Transcript = transcriptOf(rec.lines)
	} else {
		c.state.Transcript = initialTranscript
	}
	c.state.ActiveChatID = chatID
	c.state.CanLoadEarlier = hasEarlierMessages(rec)
	c.commitLocked()
	client := c.client
	c.mu.Unlock()
	if ok && len(rec.log) > 0 {
		c.markRead(client, chatID, rec.log[len(rec.log)-1])
	}
	c.changed()
	return nil
}

func hasEarlierMessages(rec *chatRecord) bool {
	if rec == nil || len(rec.log) == 0 {
		return false
	}
	earliest := rec.log[0].Position
	for _, message := range rec.log {
		if message.Position > 0 && (earliest <= 0 || message.Position < earliest) {
			earliest = message.Position
		}
	}
	return earliest > 1
}

// LoadEarlierMessages 加载活动会话最早缓存位置之前的至多 50 条历史，
// 按 ID 去重并合并到该会话；活动会话与另一会话的展示不被改变。
func (c *Controller) LoadEarlierMessages(ctx context.Context) error {
	c.mu.Lock()
	client := c.client
	chatID := c.state.ActiveChatID
	rec := c.chats[chatID]
	if client == nil || rec == nil || len(rec.log) == 0 {
		c.mu.Unlock()
		return errors.New("select a conversation with cached messages first")
	}
	history, ok := client.(HistoryClient)
	if !ok {
		c.mu.Unlock()
		return errors.New("history loading is unavailable")
	}
	earliest := rec.log[0].Position
	for _, message := range rec.log {
		if message.Position > 0 && (earliest <= 0 || message.Position < earliest) {
			earliest = message.Position
		}
	}
	if earliest <= 1 {
		c.mu.Unlock()
		return nil
	}
	start := earliest - 1
	if start > 50 {
		start = 50
	}
	positions := make([]int32, start)
	for i := range positions {
		positions[i] = earliest - 1 - int32(i)
	}
	c.mu.Unlock()

	messages, err := history.PullHistoryMessages(ctx, chatID, positions)
	if err != nil {
		return err
	}
	c.mu.Lock()
	if c.client != client {
		c.mu.Unlock()
		return context.Canceled
	}
	rec = c.chats[chatID]
	if rec == nil {
		c.mu.Unlock()
		return context.Canceled
	}
	merged := make([]coremodel.Message, 0, len(messages)+len(rec.log))
	seen := map[string]bool{}
	for _, batch := range [][]coremodel.Message{messages, rec.log} {
		for _, message := range batch {
			key := message.ID
			if key == "" {
				key = fmt.Sprintf("%d", message.Position)
			}
			if seen[key] {
				continue
			}
			seen[key] = true
			merged = append(merged, message)
		}
	}
	sort.SliceStable(merged, func(i, j int) bool { return merged[i].Position < merged[j].Position })
	if len(merged) > maxChatLogLines {
		merged = merged[len(merged)-maxChatLogLines:]
	}
	rec.log = merged
	rec.lines = make([]string, 0, len(merged))
	for _, message := range merged {
		rec.lines = append(rec.lines, message.SenderID+": "+message.Text)
	}
	if c.state.ActiveChatID == chatID {
		c.state.Transcript = transcriptOf(rec.lines)
	}
	c.state.CanLoadEarlier = c.state.ActiveChatID == chatID && hasEarlierMessages(rec)
	c.commitLocked()
	c.mu.Unlock()
	c.changed()
	return nil
}

// ChatMessages 返回一个会话收到的消息记录副本（含元数据），供历史与
// 话题展示层使用。
func (c *Controller) ChatMessages(chatID string) []coremodel.Message {
	c.mu.Lock()
	defer c.mu.Unlock()
	rec, ok := c.chats[chatID]
	if !ok {
		return nil
	}
	out := make([]coremodel.Message, len(rec.log))
	copy(out, rec.log)
	return out
}

// Connect creates a fresh protocol client because Disconnect is terminal for a
// feishu.Client. Run remains active until disconnect, sign-out, or application exit.
func (c *Controller) Connect(ctx context.Context) error {
	c.mu.Lock()
	if !c.state.SignedIn || c.client == nil {
		c.mu.Unlock()
		return errors.New("sign in first")
	}
	if c.state.Connection == coremodel.Connected || c.state.Connection == coremodel.Connecting {
		c.mu.Unlock()
		return nil
	}
	session := c.session
	c.mu.Unlock()
	client, err := c.newClient(session)
	if err != nil {
		c.update(func(s *State) { s.Busy = false; s.Status = "Session needs a fresh sign-in." })
		return err
	}
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		_ = client.Disconnect()
		return context.Canceled
	}
	if c.client != nil && c.client != client {
		_ = c.client.Disconnect()
	}
	if c.runCancel != nil {
		c.runCancel()
	}
	runCtx, cancel := context.WithCancel(c.ctx)
	c.runCancel = cancel
	c.client = client
	c.state.Busy = true
	c.state.Status = "Connecting to Feishu…"
	c.state.Connection = coremodel.Connecting
	c.connecting = true
	c.mu.Unlock()
	c.changed()
	go c.consume(client)
	go c.monitor(runCtx, client)

	go func() {
		err := client.Run(runCtx)
		cancel()
		if runCtx.Err() != nil {
			return
		}
		c.mu.Lock()
		current := c.client == client
		if current {
			c.connecting = false
			c.state.Busy = false
			c.state.Connection = coremodel.Disconnected
			c.state.Status = "Disconnected. You can reconnect."
		}
		c.mu.Unlock()
		if current {
			c.changed()
		}
		_ = err // Protocol errors are intentionally not exposed as raw strings.
	}()
	return nil
}

// monitor reflects protocol connection transitions even when no message arrives.
func (c *Controller) monitor(ctx context.Context, client Client) {
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			state := client.State()
			c.mu.Lock()
			current := c.client == client
			changed := current && (c.state.Connection != state || (state == coremodel.Connected && c.connecting))
			if changed {
				c.state.Connection = state
				if state == coremodel.Connected {
					c.connecting = false
					c.state.Busy = false
					c.state.Status = "Connected."
				}
			}
			c.mu.Unlock()
			if changed {
				c.changed()
			}
		}
	}
}

// SetDraft updates the native composer.
func (c *Controller) SetDraft(text string) error {
	c.update(func(s *State) { s.Draft = text })
	return nil
}

// Send transmits the trimmed draft to the active P2P conversation.
func (c *Controller) Send(ctx context.Context) error {
	c.mu.Lock()
	client := c.client
	chatID := c.state.ActiveChatID
	text := strings.TrimSpace(c.state.Draft)
	connected := client != nil && client.State() == coremodel.Connected && chatID != ""
	c.mu.Unlock()
	if !connected {
		return errors.New("connect and select a P2P conversation before sending")
	}
	if text == "" {
		return errors.New("message text is required")
	}
	c.mu.Lock()
	if c.state.Busy {
		c.mu.Unlock()
		return errors.New("another operation is in progress")
	}
	c.state.Busy = true
	c.state.Status = "Sending…"
	c.mu.Unlock()
	c.changed()
	if _, err := client.SendText(ctx, chatID, text); err != nil {
		c.update(func(s *State) { s.Busy = false; s.Status = "Message was not sent." })
		return errors.New("message was not sent")
	}
	c.mu.Lock()
	// 发送记录也进入该会话的展示行与列表末条，保持与收到的消息一致。
	rec := c.chatLocked(chatID)
	rec.lines = appendBounded(rec.lines, "You: "+text)
	rec.lastMessage = text
	rec.atMe = false
	c.touchChatLocked(chatID)
	c.state.Transcript = transcriptOf(rec.lines)
	c.state.Draft = ""
	c.state.Busy = false
	c.state.Status = "Message sent."
	c.commitLocked()
	c.mu.Unlock()
	c.changed()
	return nil
}

// Disconnect closes the active websocket and records the terminal UI state.
func (c *Controller) Disconnect() error {
	c.mu.Lock()
	client := c.client
	cancel := c.runCancel
	c.runCancel = nil
	c.connecting = false
	c.state.Busy = false
	c.state.Connection = coremodel.Disconnected
	c.state.Status = "Disconnected."
	c.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	var err error
	if client != nil {
		err = client.Disconnect()
	}
	c.changed()
	return err
}

// SignOut disconnects, clears persisted credentials, and resets presentation.
func (c *Controller) SignOut(ctx context.Context) error {
	if err := c.Disconnect(); err != nil {
		return err
	}
	if c.auth == nil {
		return errors.New("authentication is unavailable")
	}
	if err := c.auth.SignOut(ctx); err != nil {
		c.update(func(s *State) { s.Status = "Could not clear saved credentials." })
		return err
	}
	c.mu.Lock()
	c.client = nil
	c.session = coremodel.SessionData{}
	c.state.SignedIn = false
	c.state.Identity = initialIdentity
	c.state.Transcript = initialTranscript
	c.state.Draft = ""
	c.state.ActiveChatID = ""
	c.resetChatsLocked()
	c.state.Status = "Signed out."
	c.mu.Unlock()
	c.changed()
	return nil
}

// SmokeTest validates the controller without authentication or network access.
func (c *Controller) SmokeTest() error {
	if c == nil {
		return fmt.Errorf("application state is not initialized")
	}
	c.update(func(s *State) {
		prefix := ""
		if s.Transcript != initialTranscript {
			prefix = s.Transcript + "\n"
		}
		s.Transcript = prefix + "You: smoke"
		s.Draft = ""
	})
	return nil
}

// Close releases background work. It is safe to call more than once.
func (c *Controller) Close() error {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil
	}
	c.closed = true
	client := c.client
	cancel := c.runCancel
	c.runCancel = nil
	c.mu.Unlock()
	c.cancel()
	if cancel != nil {
		cancel()
	}
	if client != nil {
		return client.Disconnect()
	}
	return nil
}
