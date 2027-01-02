package model

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/billgone/feicraft/internal/auth"
	"github.com/billgone/feicraft/internal/feishu"
	"github.com/billgone/feicraft/internal/logging"
	coremodel "github.com/billgone/feicraft/internal/model"
	pbentities "github.com/billgone/feicraft/internal/pb/entities/entities"
	"github.com/billgone/feicraft/internal/store"
)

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
	var controller *Controller
	controller = NewController(ControllerConfig{
		Authenticator: service,
		NewClient: func(session coremodel.SessionData) (Client, error) {
			options := clientOptions
			options.Session = session
			var client *feishu.Client
			var err error
			options.OnConnected = func() { controller.ConnectionReady(client) }
			client, err = feishu.New(options)
			if err != nil {
				return nil, err
			}
			return client, nil
		},
	})
	return controller, nil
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
		if errors.Is(err, auth.ErrNoCredentials) {
			c.logger.Debug("没有可恢复的登录凭据")
		} else {
			c.logger.Warn("恢复登录凭据失败", "error", logging.RedactText(err.Error()))
		}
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
		c.logger.Warn("用户登录失败", "error", logging.RedactText(err.Error()))
		c.update(func(s *State) {
			s.Busy = false
			if ctx.Err() == nil {
				s.Status = loginFailureStatus(err)
			}
		})
		return err
	}
	return c.install(data)
}

// loginFailureStatus 优先显示认证层提供的脱敏失败原因（SafeMessage，
// 如“登录失败：ticket 校验被拒”），避免真实拒绝原因被折叠成泛化提示；
// 其余错误保持既有英文提示。脱敏文案由 auth 层固定常量生成，
// 绝不包含 cookie 值、ticket、token、设备标识或 URL。
func loginFailureStatus(err error) string {
	var safe interface{ SafeMessage() string }
	if errors.As(err, &safe) {
		if msg := strings.TrimSpace(safe.SafeMessage()); msg != "" {
			return msg
		}
	}
	return "Sign-in did not complete. Please try again."
}

type hydratedChat struct {
	id         string
	name       string
	chatType   coremodel.ChatType
	log        []coremodel.Message
	unread     int
	hasEarlier bool
}

// loadStorePage 查询最新一页，并在缺口导致不足一页时额外探测更早游标。
func (c *Controller) loadStorePage(ctx context.Context, accountID, chatID string, before int64, limit int) ([]coremodel.Message, bool, error) {
	rows, err := c.store.Messages(ctx, accountID, chatID, before, int64(limit+1))
	if err != nil {
		return nil, false, err
	}
	hasMore := len(rows) > limit
	messages := make([]coremodel.Message, 0, len(rows))
	for _, row := range rows {
		message, err := messageFromStore(row)
		if err != nil {
			return nil, false, err
		}
		messages = append(messages, message)
	}
	if !hasMore && len(messages) > 0 {
		oldest := int64(messages[0].Position)
		if oldest > 1 {
			older, err := c.store.Messages(ctx, accountID, chatID, oldest, 1)
			if err != nil {
				return nil, false, err
			}
			hasMore = len(older) > 0
		}
	}
	if len(messages) > limit {
		messages = messages[len(messages)-limit:]
	}
	return messages, hasMore, nil
}

func (c *Controller) hydrateStore(accountID string) ([]hydratedChat, bool) {
	if c.store == nil {
		return nil, false
	}
	chats, err := c.store.RecentChats(c.ctx, accountID, 100)
	if err != nil {
		return nil, true
	}
	result := make([]hydratedChat, 0, len(chats))
	failed := false
	for _, chat := range chats {
		// 非活动会话初始只加载最近 inactiveChatLogLines 条；选中时按需从
		// SQLite 重载完整显示窗口（2026-12-30 内存优化）。
		messages, hasEarlier, err := c.loadStorePage(c.ctx, accountID, chat.ChatID, 0, inactiveChatLogLines)
		if err != nil {
			failed = true
			continue
		}
		name := strings.TrimSpace(chat.Name)
		if name == "" {
			name = chat.ChatID
		}
		result = append(result, hydratedChat{
			id: chat.ChatID, name: name, chatType: coremodel.ChatType(chat.ChatType),
			log: messages, unread: chat.UnreadCount, hasEarlier: hasEarlier,
		})
	}
	return result, failed
}

// backfillCachedSenderNamesLocked 用 store 用户缓存预填会话消息的发送者资料：
// 对去重后的发送者逐个 GetUser（本地 SQLite，量级可控，小 map 防重复查询），
// 命中且名字或头像非空时写 resolvedNames/resolvedProfiles 并回填消息。
// 调用方必须持有 c.mu。离线（未连接）状态下转录与头像均可显示缓存资料。
func (c *Controller) backfillCachedSenderNamesLocked(rec *chatRecord, accountID string) {
	if c.store == nil || len(rec.log) == 0 {
		return
	}
	// 参与机器人徽标派生的发送者集合（D3 修复）：系统消息发送者豁免——其缓
	// 存资料可能 Type=BOT（真机 user_cache 里 sender '1' 的形状），但它不代
	// 表会话成员构成，按它置位会把真人会话整行误标机器人。集合与消息顺序无
	// 关：发送者出现在任一非系统消息里才参与；对端本身是 BOT（普通消息）的
	// 置位语义保持不变。
	badgeSenders := make(map[string]struct{}, len(rec.log))
	for i := range rec.log {
		if messageIsSystem(rec.log[i]) {
			continue
		}
		if sender := strings.TrimSpace(rec.log[i].SenderID); sender != "" {
			badgeSenders[sender] = struct{}{}
		}
	}
	queried := make(map[string]struct{}, len(rec.log))
	for i := range rec.log {
		sender := strings.TrimSpace(rec.log[i].SenderID)
		if sender == "" {
			continue
		}
		if _, done := queried[sender]; !done {
			queried[sender] = struct{}{}
			user, ok, err := c.store.GetUser(c.ctx, accountID, sender)
			if err == nil && ok {
				// Type 一并恢复（iter-009 M5）：离线 hydrate 也能按缓存资料
				// 置位机器人徽标，重启不必等连接后的 cmd 46。
				profile := feishu.Profile{ID: user.UserID, Name: user.DisplayName, AvatarKey: user.AvatarKey, AvatarURL: user.AvatarURL,
					Type: pbentities.ChatterType(user.UserType)}
				c.resolvedProfiles[sender] = profile
				if _, badges := badgeSenders[sender]; badges && entryIsBot(profile.Type) {
					rec.bot = true
				}
				if name := strings.TrimSpace(user.DisplayName); name != "" {
					c.resolvedNames[sender] = name
				}
			}
		}
		if profile, ok := c.resolvedProfiles[sender]; ok {
			if name := strings.TrimSpace(profile.Name); name != "" {
				rec.log[i].SenderName = name
			}
			if avatar := strings.TrimSpace(profile.AvatarURL); avatar != "" {
				rec.log[i].SenderAvatar = avatar
			}
		}
	}
}

// backfillCachedSelfProfileLocked 从用户缓存恢复本人头像，供离线账号栏与
// 自己消息使用；缓存缺失时保持空串并等待连接后的 cmd 46。
func (c *Controller) backfillCachedSelfProfileLocked(accountID string) {
	if c.store == nil || accountID == "" {
		return
	}
	user, ok, err := c.store.GetUser(c.ctx, accountID, accountID)
	if err != nil || !ok {
		return
	}
	profile := feishu.Profile{ID: user.UserID, Name: user.DisplayName, AvatarKey: user.AvatarKey, AvatarURL: user.AvatarURL}
	c.resolvedProfiles[accountID] = profile
	if name := strings.TrimSpace(profile.Name); name != "" {
		c.resolvedNames[accountID] = name
	}
	c.state.SelfAvatarURL = strings.TrimSpace(profile.AvatarURL)
	c.state.SelfAvatarKey = strings.TrimSpace(profile.AvatarKey)
}

// profileUserCache 把 cmd 46 资料转换为用户缓存，保留头像、类型与部门信息。
func profileUserCache(accountID string, profile feishu.Profile) store.UserCache {
	departments := make([]string, 0, len(profile.Departments))
	for _, department := range profile.Departments {
		if department != nil && strings.TrimSpace(department.GetId()) != "" {
			departments = append(departments, department.GetId())
		}
	}
	return store.UserCache{
		AccountID: accountID, UserID: profile.ID, DisplayName: strings.TrimSpace(profile.Name),
		AvatarKey: strings.TrimSpace(profile.AvatarKey), AvatarURL: strings.TrimSpace(profile.AvatarURL),
		UserType: int(profile.Type), DepartmentIDs: departments,
	}
}

// hasProfileCacheValue 判断资料是否包含值得持久化的展示字段；空资料不写缓存。
func hasProfileCacheValue(profile feishu.Profile) bool {
	return strings.TrimSpace(profile.Name) != "" || strings.TrimSpace(profile.AvatarKey) != "" ||
		strings.TrimSpace(profile.AvatarURL) != "" || profile.Type != 0 || len(profile.Departments) != 0
}

// backfillResolvedProfilesLocked 把已解析资料回填到会话消息，保证跨会话与
// 后续选中操作都能立即看到最新名字和头像。
func (c *Controller) backfillResolvedProfilesLocked(rec *chatRecord) {
	for i := range rec.log {
		profile, ok := c.resolvedProfiles[strings.TrimSpace(rec.log[i].SenderID)]
		if !ok {
			continue
		}
		if name := strings.TrimSpace(profile.MessageDisplayName()); name != "" {
			rec.log[i].SenderName = name
		} else if name := strings.TrimSpace(profile.Name); name != "" {
			rec.log[i].SenderName = name
		}
		if avatar := strings.TrimSpace(profile.AvatarURL); avatar != "" {
			rec.log[i].SenderAvatar = avatar
		}
	}
}

func (c *Controller) startConsumeLocked(client Client) {
	if _, active := c.consuming[client]; active {
		return
	}
	c.consuming[client] = struct{}{}
	go c.consume(client)
}

func (c *Controller) install(data coremodel.SessionData) error {
	accountID := strings.TrimSpace(data.User.ID)
	if accountID == "" || strings.TrimSpace(data.AppKey) == "" || strings.TrimSpace(data.WebAppID) == "" || strings.TrimSpace(data.DeviceID) == "" {
		c.update(func(s *State) { s.Busy = false; s.Status = "Session needs a fresh sign-in." })
		return fmt.Errorf("%w: incomplete validated session", auth.ErrInvalidSession)
	}
	client, err := c.newClient(data)
	if err != nil {
		c.logger.Error("创建飞书客户端失败", "error", logging.RedactText(err.Error()))
		c.update(func(s *State) { s.Busy = false; s.Status = "Session needs a fresh sign-in." })
		return err
	}
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		_ = client.Disconnect()
		return context.Canceled
	}
	c.generation++
	generation := c.generation
	oldClient := c.client
	c.stopCatchupLocked()
	c.downAt = time.Time{}
	if c.runCancel != nil {
		c.runCancel()
		c.runCancel = nil
	}
	c.session = data
	c.client = client
	c.accountID = accountID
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
	if oldClient != nil && oldClient != client {
		_ = oldClient.Disconnect()
	}

	hydrated, hydrateFailed := c.hydrateStore(accountID)
	c.mu.Lock()
	current := c.client == client && c.generation == generation && c.accountID == accountID
	if current {
		c.backfillCachedSelfProfileLocked(accountID)
		for _, chat := range hydrated {
			rec := c.chatLocked(chat.id)
			rec.name = chat.name
			rec.chatType = chat.chatType
			rec.log = append([]coremodel.Message(nil), chat.log...)
			// F3：从用户缓存预填发送者名（distinct sender 去重 GetUser），
			// 再重建展示行；离线状态下转录即可显示缓存名字，重启不再回退
			// 数字 id。
			c.backfillCachedSenderNamesLocked(rec, accountID)
			c.rebuildChatLinesLocked(rec, accountID)
			rec.unread = chat.unread
			rec.hasEarlier = chat.hasEarlier
			rec.trimmed = len(rec.log) >= inactiveChatLogLines && chat.hasEarlier
			rec.historyBefore = int64(earliestPosition(rec.log))
			if len(rec.log) > 0 {
				last := rec.log[len(rec.log)-1]
				c.noteChatTailLocked(rec, last, accountID)
				rec.atMe = last.AtMe
			}
			if chat.name != chat.id {
				c.resolvedNames[chat.id] = chat.name
			}
		}
		c.chatOrder = c.chatOrder[:0]
		for _, chat := range hydrated {
			c.chatOrder = append(c.chatOrder, chat.id)
		}
		if hydrateFailed {
			c.state.Status = "Signed in. Local history could not be loaded."
		}
		c.commitLocked()
	}
	c.mu.Unlock()
	if !current {
		_ = client.Disconnect()
		return context.Canceled
	}
	c.changed()
	c.mu.Lock()
	if c.client == client && c.generation == generation {
		c.startConsumeLocked(client)
	}
	c.mu.Unlock()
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
	c.generation++
	c.client = nil
	c.session = coremodel.SessionData{}
	c.accountID = ""
	c.state.SignedIn = false
	c.state.Identity = initialIdentity
	c.state.Transcript = initialTranscript
	c.state.Draft = ""
	c.state.DraftModel = coremodel.ComposerDraft{}
	c.state.ActiveChatID = ""
	c.resetChatsLocked()
	c.state.Status = "Signed out."
	c.mu.Unlock()
	c.changed()
	return nil
}
