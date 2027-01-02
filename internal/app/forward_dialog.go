package app

import (
	"context"
	"strconv"
	"strings"

	uimodel "github.com/billgone/feicraft/internal/ui/model"

	"github.com/egoist/mygo/ui"
)

// iter-043 官方「转发」弹窗精准复刻。证据与数值来源：
// docs/research/iter-043-forward-dialog-rea.md（官方 messenger-modals.asar
// transmitModal JS/CSS/i18n + 4 张官方截图 K=2.25 像素测量）。
// v1 说明：弹窗为固定官方深色实测配色（4 张证据截图均为深色主题），
// 明色主题适配待官方明色截图取证后另行迭代。

const (
	// 几何（研究文档 §5.1）：弹窗宽=官方 JS rect.width iP=500；可见高=截图
	// 1444 设备 px ÷2.25；内边距 24（内容宽 452 = 官方 DQ 常量）；搜索框高
	// 32（UD 输入标准，截图 72 设备 px）；行高 40（截图头像中心距 90 设备
	// px）；头像 32（官方 CSS option avatar U=32）；多选上限=官方
	// maxSelectedCount=10。
	forwardDialogWidth   = 500
	forwardDialogHeight  = 642
	forwardDialogPadding = 24
	forwardSearchHeight  = 32
	forwardRowHeight     = 40
	forwardAvatarSize    = 32
	forwardMaxSelected   = 10
	forwardFooterHeight  = 44
)

// 官方实测色值（研究文档 §5.1 表格逐项对应；仅本弹窗使用，不进全局令牌）。
var (
	forwardColorBg          = ui.RGB(0x29, 0x29, 0x29) // 弹窗底 bg-float
	forwardColorRowHover    = ui.RGB(0x38, 0x38, 0x38) // 行悬停 fill-hover
	forwardColorTitle       = ui.RGB(0xEB, 0xEB, 0xEB) // 标题/行名文本
	forwardColorLabel       = ui.RGB(0x79, 0x79, 0x79) // 分组标签 text-caption
	forwardColorCount       = ui.RGB(0x75, 0x75, 0x75) // 计数/占位 text-placeholder
	forwardColorLink        = ui.RGB(0x33, 0x6F, 0xE9) // 切换多选/创建群组链接
	forwardColorBorderIdle  = ui.RGB(0x4A, 0x4A, 0x4A) // 搜索框默认边框（深色浮层惯例）
	forwardColorBorderFocus = ui.RGB(0x4C, 0x88, 0xFF) // 搜索框聚焦边框（截图实测）
	forwardColorCheckbox    = ui.RGB(0x75, 0x75, 0x75) // 未选复选框边框
	forwardColorChecked     = ui.RGB(0x33, 0x70, 0xEB) // 选中复选框/主按钮（UD 主蓝）
	forwardColorBtnDisabled = ui.RGB(0x5F, 0x5F, 0x5F) // 主按钮禁用底
	forwardColorTextOnBtn   = ui.RGB(0xFF, 0xFF, 0xFF) // 主按钮文字
	forwardColorTipBg       = ui.RGB(0x50, 0x50, 0x50) // 输入框悬停提示气泡
	forwardColorTipText     = ui.RGB(0xE1, 0xE1, 0xE1) // 提示文本
	forwardColorError       = ui.RGB(0xF5, 0x4A, 0x45) // 失败红字（沿用官方警示红族）
)

// forwardContact 是组织内联系人的转发弹窗投影（搜索命中与创建群组共用）。
type forwardContact struct {
	ID    string
	Name  string
	Alias string
	// Kind 对应官方 PickType：1=USER，2=CHAT，3=DEPT。
	Kind           int
	memberCount    int32
	disabledReason string
}

// forwardOptionKind 区分会话目标（直接转发）与联系人目标（先建单聊）。
type forwardOptionKind int

const (
	forwardOptionChat forwardOptionKind = iota
	forwardOptionContact
)

// forwardOption 是转发弹窗一行目标。
type forwardOption struct {
	kind        forwardOptionKind
	id          string // 会话 id 或联系人 user id
	name        string
	memberCount int32
	bot         bool
	crossTenant bool
}

type forwardContactResult struct {
	people []forwardContact
	err    error
}

type forwardSearchResult struct {
	seq     int
	options []forwardOption
	err     error
}

type forwardRecentResult struct {
	options []forwardOption
	err     error
}

// forwardDialogState 是转发弹窗的视图线程状态（沿用 messageActionsUIState
// 的单线程纪律：网络 goroutine 只经 done 通道回投）。
type forwardDialogState struct {
	open             bool
	messageID        string   // 普通消息 id 或话题根消息 id
	messageIDs       []string // 聊天消息多选
	multiForwardMode int      // 1=合并转发，2=逐条转发
	thread           bool     // true=话题/详情页合并转发（cmd 2100）
	multi            bool     // 多选模式（官方 FORWARD_PANEL_MULTIPLE_SELECT，持久化记忆）
	query            string
	selected         map[string]bool
	selOrder         []string
	// contacts 是弹窗打开时一次拉取的组织内联系人缓存；contactsErr 非空时
	// 红字展示（禁静默兜底）。
	contacts        []forwardContact
	contactsLoading bool
	contactsErr     string
	// remoteOptions/searchDone 是官方全局搜索结果（用户/机器人/群）；查询
	// 变化时递增 searchSeq，旧结果由视图线程丢弃。
	recentOptions []forwardOption
	recentDone    chan forwardRecentResult
	recentLoading bool
	recentErr     string
	remoteOptions []forwardOption
	searchDone    chan forwardSearchResult
	searchSeq     int
	searching     bool
	searchErr     string
	pending       bool
	done          chan error
	contactDone   chan forwardContactResult
	scroll        ui.ListState
}

func (s *forwardDialogState) reset(messageID string, thread bool) {
	s.open = true
	s.messageID = messageID
	s.messageIDs = nil
	s.multiForwardMode = 0
	s.thread = thread
	s.query = ""
	s.selected = map[string]bool{}
	s.selOrder = nil
	s.pending = false
	s.done = nil
	s.contactsErr = ""
	s.recentOptions = nil
	s.recentErr = ""
	s.recentLoading = false
	s.remoteOptions = nil
	s.searchErr = ""
	s.searching = false
	s.searchSeq++
}

func (s *forwardDialogState) clearResult() {
	s.pending = false
	s.done = nil
}

// selectedIDs 返回按勾选顺序排列的（会话, 联系人）目标。
func (s *forwardDialogState) selectedIDs() (chats, contacts []string) {
	for _, id := range s.selOrder {
		if !s.selected[id] {
			continue
		}
		if strings.HasPrefix(id, "u:") {
			contacts = append(contacts, strings.TrimPrefix(id, "u:"))
		} else {
			chats = append(chats, id)
		}
	}
	return chats, contacts
}

// forwardChatOptions 生成弹窗目标列表：无搜索词时按 feed 顺序给出全部会话
// （官方「最近对话」分组，含当前会话——官方允许转发回当前会话）；有搜索词
// 时按名称子串过滤会话并追加联系人（名称/别名）匹配（官方为服务端全局
// 搜索，v1 用本地 chats+contacts 过滤，差异见需求 §3）。
func forwardChatOptions(chats []uimodel.ChatEntry, contacts []forwardContact, query string) []forwardOption {
	query = strings.ToLower(strings.TrimSpace(query))
	options := make([]forwardOption, 0, len(chats)+len(contacts))
	for _, chat := range chats {
		if chat.ID == "" {
			continue
		}
		if query != "" && !strings.Contains(strings.ToLower(chat.Name), query) {
			continue
		}
		options = append(options, forwardOption{kind: forwardOptionChat, id: chat.ID,
			name: chat.Name, memberCount: chat.MemberCount, bot: chat.Bot})
	}
	if query != "" {
		for _, contact := range contacts {
			name := strings.ToLower(contact.Name + " " + contact.Alias)
			if contact.ID != "" && strings.Contains(name, query) {
				options = append(options, forwardOption{kind: forwardOptionContact, id: contact.ID,
					name: contact.Name})
			}
		}
	}
	return options
}

// mergeForwardRecentOptions 形成官方“最近对话”：最近转发目标优先，随后
// 补入本地 feed 最近会话（等价最近访问），按 id 去重。HTTP 最近访问命令
// 可能只返回少量缓存目标，不能因此让弹窗空白。
func mergeForwardRecentOptions(remote []forwardOption, chats []uimodel.ChatEntry) []forwardOption {
	out := make([]forwardOption, 0, len(remote)+len(chats))
	seen := make(map[string]bool, len(remote)+len(chats))
	local := make(map[string]uimodel.ChatEntry, len(chats))
	for _, chat := range chats {
		local[chat.ID] = chat
	}
	for _, option := range remote {
		if option.id == "" || seen[option.id] {
			continue
		}
		seen[option.id] = true
		// HTTP 最近目标可能只带 id、chat_map 未填充名称；同一会话必须用
		// 本地 feed 资料补齐，不能因去重留下空白名。
		if chat, ok := local[option.id]; ok {
			if strings.TrimSpace(option.name) == "" {
				option.name = chat.Name
			}
			if option.memberCount == 0 {
				option.memberCount = chat.MemberCount
			}
			option.bot = option.bot || chat.Bot
		}
		if strings.TrimSpace(option.name) == "" {
			continue
		}
		out = append(out, option)
	}
	for _, chat := range chats {
		if chat.ID == "" || seen[chat.ID] {
			continue
		}
		seen[chat.ID] = true
		out = append(out, forwardOption{kind: forwardOptionChat, id: chat.ID, name: chat.Name, memberCount: chat.MemberCount, bot: chat.Bot})
	}
	return out
}

func (a *App) initForwardDialog() {
	if a.messageActions.forwardDialog == nil {
		a.messageActions.forwardDialog = &forwardDialogState{selected: map[string]bool{}}
	}
}

// openForwardNow 打开普通消息转发弹窗（悬停工具条入口）。
func (a *App) openForwardNow(messageID string) {
	a.initMessageActionsUI()
	a.initForwardDialog()
	a.messageActions.moreOpen = false
	a.messageActions.notice = ""
	a.messageActions.forwardDialog.reset(messageID, false)
	a.messageActions.forwardDialog.multi = a.forwardMultiSelected()
	a.startForwardRecentFetch()
	a.invalidateWindow()
}

// openThreadForwardNow 打开话题/详情页合并转发弹窗。
func (a *App) openThreadForwardNow(rootID string) {
	a.initMessageActionsUI()
	a.initForwardDialog()
	a.messageActions.moreOpen = false
	a.messageActions.notice = ""
	a.messageActions.forwardDialog.reset(rootID, true)
	a.messageActions.forwardDialog.multi = a.forwardMultiSelected()
	a.startForwardRecentFetch()
	a.invalidateWindow()
}

// startForwardContactsFetch 弹窗生命周期内一次拉取组织内联系人（官方数据
// 源为通讯录；失败红字展示）。
func (a *App) startForwardContactsFetch() {
	dialog := a.messageActions.forwardDialog
	if dialog.contactsLoading || dialog.contacts != nil || dialog.contactsErr != "" {
		return
	}
	dialog.contactsLoading = true
	if dialog.contactDone == nil {
		dialog.contactDone = make(chan forwardContactResult, 1)
	}
	go func() {
		people, err := a.forwardPickContacts(context.Background(), forwardMaxSelected*20)
		result := forwardContactResult{err: err}
		if err == nil {
			for _, person := range people {
				result.people = append(result.people, forwardContact{ID: person.ID, Name: person.Name, Alias: person.Alias})
			}
		}
		select {
		case dialog.contactDone <- result:
		default:
		}
		a.invalidateWindow()
	}()
}

// startForwardRecentFetch 读取官方最近转发+最近访问（cmd 2498/2499），形成
// 截图中的单一“最近对话”分组。
func (a *App) startForwardRecentFetch() {
	dialog := a.messageActions.forwardDialog
	if dialog.recentLoading {
		return
	}
	dialog.recentLoading = true
	if dialog.recentDone == nil {
		dialog.recentDone = make(chan forwardRecentResult, 1)
	}
	go func() {
		targets, err := a.controller.RecentForwardTargets(context.Background())
		result := forwardRecentResult{err: err}
		if err == nil {
			for _, target := range targets {
				option := forwardOption{id: target.ID, name: target.Name, memberCount: target.MemberCount, bot: target.Bot}
				if target.Kind == 2 {
					option.kind = forwardOptionContact
				}
				result.options = append(result.options, option)
			}
		}
		select {
		case dialog.recentDone <- result:
		default:
		}
		a.invalidateWindow()
	}()
}

// startForwardSearch 调用官方全局搜索窄接口；失败显式暴露，不降级为本地过滤。
func (a *App) startForwardSearch(query string) {
	dialog := a.messageActions.forwardDialog
	query = strings.TrimSpace(query)
	if query == "" {
		dialog.remoteOptions = nil
		dialog.searchErr = ""
		dialog.searching = false
		dialog.searchSeq++
		return
	}
	if a.searchPane == nil {
		dialog.searchErr = "官方全局搜索服务未挂载"
		return
	}
	dialog.searchSeq++
	seq := dialog.searchSeq
	dialog.searching = true
	dialog.searchErr = ""
	if dialog.searchDone == nil {
		dialog.searchDone = make(chan forwardSearchResult, 1)
	}
	go func() {
		results, err := a.searchPane.ForwardSearch(context.Background(), query)
		options := make([]forwardOption, 0, len(results))
		if err == nil {
			for _, result := range results {
				option := forwardOption{id: result.ID, name: result.Title}
				switch result.Type {
				case 3: // GROUP_CHAT：会话 id，直接转发。
					option.kind = forwardOptionChat
				case 2: // BOT：用户 id，先建单聊。
					option.kind = forwardOptionContact
					option.bot = true
				default: // USER。
					option.kind = forwardOptionContact
				}
				if option.id != "" {
					options = append(options, option)
				}
			}
		}
		select {
		case dialog.searchDone <- forwardSearchResult{seq: seq, options: options, err: err}:
		default:
		}
		a.invalidateWindow()
	}()
}

// toggleForwardMultiNow 切换单/多选（官方 Shift+Enter 与「切换多选」链接
// 同一回调）；切回单选清空勾选。
func (a *App) toggleForwardMultiNow() {
	dialog := a.messageActions.forwardDialog
	multi := !dialog.multi
	if err := a.persistForwardMulti(multi); err != nil {
		a.messageActions.notice = "转发面板偏好保存失败：" + err.Error()
		a.invalidateWindow()
		return
	}
	dialog.multi = multi
	dialog.selected = map[string]bool{}
	dialog.selOrder = nil
	a.invalidateWindow()
}

// toggleForwardSelectNow 勾选/取消一个目标（多选模式）；勾满上限后其余行
// 由视图禁用（官方 maxSelectedCount=10）。
func (a *App) toggleForwardSelectNow(option forwardOption) {
	dialog := a.messageActions.forwardDialog
	key := option.id
	if option.kind == forwardOptionContact {
		key = "u:" + option.id
	}
	if dialog.selected[key] {
		delete(dialog.selected, key)
		for i, id := range dialog.selOrder {
			if id == key {
				dialog.selOrder = append(dialog.selOrder[:i], dialog.selOrder[i+1:]...)
				break
			}
		}
	} else {
		if len(dialog.selOrder) >= forwardMaxSelected {
			return
		}
		dialog.selected[key] = true
		dialog.selOrder = append(dialog.selOrder, key)
	}
	a.invalidateWindow()
}

// clickForwardOptionNow 单选模式点击行立即转发（官方 multiSingle 语义）；
// 联系人目标先建单聊。
func (a *App) clickForwardOptionNow(option forwardOption) {
	dialog := a.messageActions.forwardDialog
	if dialog.multi || dialog.pending {
		return
	}
	state := a.nativeState()
	if !state.connected {
		dialog.done = nil
		a.messageActions.notice = "连接不可用，无法转发"
		a.invalidateWindow()
		return
	}
	dialog.pending = true
	done := make(chan error, 1)
	dialog.done = done
	var chats, contacts []string
	if option.kind == forwardOptionContact {
		contacts = []string{option.id}
	} else {
		chats = []string{option.id}
	}
	thread, messageID := dialog.thread, dialog.messageID
	ids := append([]string(nil), dialog.messageIDs...)
	mode := dialog.multiForwardMode
	go func() {
		if len(ids) > 1 {
			if mode == 2 {
				done <- a.controller.QuickForwardMessagesToTargets(context.Background(), ids, chats, contacts)
			} else {
				done <- a.controller.ForwardMessagesToTargets(context.Background(), ids, chats, contacts)
			}
			return
		}
		if thread {
			done <- a.controller.ForwardThreadToTargets(context.Background(), chats, contacts)
			return
		}
		done <- a.controller.ForwardMessageToTargets(context.Background(), messageID, chats, contacts)
	}()
	a.invalidateWindow()
}

// drainForwardDialogResults 每帧回收转发结果：成功关弹窗清状态；失败保留
// 弹窗并红字展示（禁静默兜底）。
func (a *App) drainForwardDialogResults() {
	dialog := a.messageActions.forwardDialog
	if dialog == nil {
		return
	}
	if dialog.done != nil {
		select {
		case err := <-dialog.done:
			dialog.clearResult()
			if err == nil {
				dialog.open = false
				dialog.messageID = ""
				dialog.messageIDs = nil
				dialog.multiForwardMode = 0
				dialog.selected = map[string]bool{}
				dialog.selOrder = nil
				dialog.query = ""
				if a.messageActions.messageMultiSelect {
					a.clearMessageMultiSelectNow()
				}
			} else {
				a.messageActions.notice = err.Error()
			}
		default:
		}
	}
	if dialog.recentDone != nil {
		select {
		case result := <-dialog.recentDone:
			dialog.recentDone = nil
			dialog.recentLoading = false
			if result.err != nil {
				dialog.recentErr = result.err.Error()
			} else {
				dialog.recentOptions = result.options
			}
		default:
		}
	}
	if dialog.searchDone != nil {
		select {
		case result := <-dialog.searchDone:
			if result.seq == dialog.searchSeq {
				dialog.searching = false
				dialog.remoteOptions = result.options
				if result.err != nil {
					dialog.searchErr = "官方全局搜索失败：" + result.err.Error()
				}
			}
		default:
		}
	}
	if dialog.contactDone != nil {
		select {
		case result := <-dialog.contactDone:
			dialog.contactDone = nil
			dialog.contactsLoading = false
			if result.err != nil {
				dialog.contactsErr = result.err.Error()
			} else {
				dialog.contacts = result.people
			}
		default:
		}
	}
}

// viewForwardDialog 渲染官方「转发」弹窗（研究文档 §5.1 布局）。
func (a *App) viewForwardDialog(c *ui.Context, state nativeState) {
	a.drainForwardDialogResults()
	dialog := a.messageActions.forwardDialog
	if dialog == nil || !dialog.open {
		return
	}
	open := &dialog.open
	ui.Modal(c, open, func() {
		// 官方键盘语义：下拉可见时 Shift+Enter 切换单/多选；多选且有选中时
		// Ctrl+Enter 提交（研究文档 §3，`ye` 键盘捕获与 `ge` 提交回调）。
		// Shortcut 仅在 modal 内生效（vendor Context.Shortcut insideModal 约束）。
		if c.Shortcut(ui.Shift, ui.KeyEnter) {
			a.toggleForwardMultiNow()
		}
		if dialog.multi && len(dialog.selOrder) > 0 && c.Shortcut(ui.Ctrl, ui.KeyEnter) && !dialog.pending {
			a.confirmForwardMultiNow()
		}
		ui.Column(c).Size(forwardDialogWidth, forwardDialogHeight).
			Background(forwardBg(c)).Radius(8).
			Padding(forwardDialogPadding).Gap(12).Label("转发").Children(func() {
			// 标题行：转发 ＋ 右上「⊕ 创建群组并转发」。
			ui.Row(c).FillWidth().Height(28).AlignItems(ui.Center).Children(func() {
				ui.Text(c, "转发").FontSize(FontBody).FontWeight(600).TextColor(forwardTitle(c))
				ui.Box(c).Grow(1)
				createGroup := ui.ButtonBase(c).Shrink(0).Height(28).Label("创建群组并转发").Disabled(dialog.pending)
				createGroup.Children(func() {
					ui.Row(c).Gap(4).AlignItems(ui.Center).Children(func() {
						ui.Icon(c, IconPlus).FontSize(14).TextColor(forwardLink(c))
						ui.Text(c, "创建群组并转发").FontSize(FontBody).TextColor(forwardLink(c)).SingleLine()
					})
				})
				applyForwardHover(c, createGroup)
				if createGroup.Clicked() {
					a.openForwardGroupNow()
				}
			})
			// 搜索框（悬浮提示随模式切换文案，官方锚在输入框上方）。
			a.viewForwardSearchBox(c, dialog)
			// 分组标签行：最近对话 ⇄ 切换多选/切换单选。
			ui.Row(c).FillWidth().Height(20).AlignItems(ui.Center).Children(func() {
				ui.Text(c, "最近对话").FontSize(FontAux).TextColor(forwardLabel(c))
				ui.Box(c).Grow(1)
				switchLabel := "切换多选"
				if dialog.multi {
					switchLabel = "切换单选"
				}
				switchBtn := ui.ButtonBase(c).Shrink(0).Height(20).PaddingX(4).Label(switchLabel).
					Disabled(dialog.pending)
				switchBtn.Children(func() {
					ui.Row(c).Gap(2).AlignItems(ui.Center).Children(func() {
						ui.Icon(c, IconForwardSwitch).FontSize(12).TextColor(forwardLink(c))
						ui.Text(c, switchLabel).FontSize(FontAux).TextColor(forwardLink(c)).SingleLine()
					})
				})
				applyForwardHover(c, switchBtn)
				if switchBtn.Clicked() {
					a.toggleForwardMultiNow()
				}
			})
			// 错误红字（失败不关弹窗）。
			if notice := strings.TrimSpace(a.messageActions.notice); notice != "" {
				ui.Text(c, notice).FontSize(FontAux).TextColor(forwardColorError).SingleLine()
			}
			if dialog.contactsErr != "" {
				ui.Text(c, "联系人加载失败："+dialog.contactsErr).FontSize(FontAux).TextColor(forwardColorError).SingleLine()
			}
			// 目标列表。
			options := forwardChatOptions(state.chats, dialog.contacts, dialog.query)
			if strings.TrimSpace(dialog.query) != "" {
				options = dialog.remoteOptions
			} else {
				options = mergeForwardRecentOptions(dialog.recentOptions, state.chats)
			}
			if dialog.recentLoading {
				ui.Text(c, "最近对话加载中…").FontSize(FontAux).TextColor(forwardCount(c)).Padding(12, 4)
			}
			if dialog.recentErr != "" {
				ui.Text(c, dialog.recentErr).FontSize(FontAux).TextColor(forwardColorError).SingleLine()
			}
			if dialog.searching {
				ui.Text(c, "正在搜索…").FontSize(FontAux).TextColor(forwardCount(c)).Padding(12, 4)
			}
			if dialog.searchErr != "" {
				ui.Text(c, dialog.searchErr).FontSize(FontAux).TextColor(forwardColorError).SingleLine()
			}
			ui.Scroll(c).Grow(1).Children(func() {
				ui.Column(c).FillWidth().Gap(0).Children(func() {
					for _, option := range options {
						a.viewForwardOptionRow(c, dialog, option, state)
					}
					if len(options) == 0 {
						ui.Text(c, "无匹配结果").FontSize(FontAux).TextColor(forwardCount(c)).Padding(12, 4)
					}
				})
			})
			// 底部确认（仅多选且 ≥1 选中时出现，官方截图 0 选中无底部按钮）。
			if dialog.multi && len(dialog.selOrder) > 0 {
				ui.Row(c).FillWidth().Height(forwardFooterHeight).AlignItems(ui.Center).Children(func() {
					ui.Box(c).Grow(1)
					label := "发送"
					if len(dialog.selOrder) > 1 {
						label = "分别发送"
					}
					confirm := ui.ButtonBase(c).Height(32).PaddingX(14).Radius(5).Label("确认转发").
						Disabled(dialog.pending || !state.connected)
					confirm.Background(forwardChecked(c))
					confirm.Children(func() {
						ui.Row(c).Gap(2).AlignItems(ui.Center).Children(func() {
							ui.Text(c, label).FontSize(FontBody).TextColor(forwardColorTextOnBtn).SingleLine()
							ui.Text(c, "(Ctrl+Enter)").FontSize(FontBody).TextColor(forwardColorTextOnBtn).SingleLine()
						})
					})
					if confirm.Clicked() {
						a.confirmForwardMultiNow()
					}
				})
			}
		})
	})
}

// viewForwardSearchBox 渲染搜索框与模式悬浮提示。
func (a *App) viewForwardSearchBox(c *ui.Context, dialog *forwardDialogState) {
	tip := "切换多选 (Shift+Enter)"
	if dialog.multi {
		tip = "切换单选 (Shift+Enter)"
	}
	input := ui.TextInputBase(c, &dialog.query).Height(forwardSearchHeight).FillWidth().
		Placeholder("搜索").Label("搜索转发目标").FontSize(FontBody).
		TextColor(forwardTitle(c)).Disabled(dialog.pending)
	if input.Changed() {
		a.startForwardSearch(dialog.query)
		a.invalidateWindow()
	}
	border := forwardBorderIdle(c)
	if input.Focused() {
		border = forwardBorderFocus(c)
	}
	input.Border(1, border).Radius(6)
	ui.TooltipBase(c, input, func(tipEl ui.Element) {
		tipEl.MarginBottom(6).Children(func() {
			ui.Box(c).Radius(4).Background(forwardColorTipBg).Padding(6, 12).Children(func() {
				ui.Text(c, tip).FontSize(FontAux).TextColor(forwardColorTipText).SingleLine()
			})
		})
	})
}

// viewForwardOptionRow 渲染一行目标（多选含复选框；联系人行标注（联系人））。
func (a *App) viewForwardOptionRow(c *ui.Context, dialog *forwardDialogState, option forwardOption, state nativeState) {
	key := option.id
	if option.kind == forwardOptionContact {
		key = "u:" + option.id
	}
	checked := dialog.selected[key]
	atLimit := dialog.multi && !checked && len(dialog.selOrder) >= forwardMaxSelected
	row := ui.ButtonBase(c).FillWidth().Height(forwardRowHeight).Radius(4).Shrink(0).
		Label("转发目标 " + option.name).
		Disabled(dialog.pending || atLimit)
	row.Children(func() {
		ui.Row(c).FillWidth().Height(forwardRowHeight).PaddingX(4).Gap(8).AlignItems(ui.Center).Children(func() {
			if dialog.multi {
				viewForwardCheckbox(c, checked, !dialog.pending && !atLimit)
			}
			avatarBox(c, option.name, forwardAvatarSize, true)
			nameText := option.name
			if option.kind == forwardOptionContact {
				nameText += "（联系人）"
			}
			ui.Text(c, nameText).FontSize(FontBody).TextColor(forwardTitle(c)).Grow(1).SingleLine()
			if option.kind == forwardOptionChat && option.memberCount > 0 {
				ui.Text(c, "("+strconv.FormatInt(int64(option.memberCount), 10)+")").FontSize(FontAux).TextColor(forwardCount(c)).SingleLine()
			}
			if option.bot {
				info := ui.ButtonBase(c).Size(20, 20).Center().Shrink(0).Label("打开会话预览")
				info.Children(func() {
					ui.Icon(c, IconForwardInfo).FontSize(16).TextColor(forwardCount(c))
				})
				if info.Clicked() {
					a.openForwardChatPreviewNow(option.id, option.name)
				}
			}
		})
	})
	// 行悬停整行 #383838（官方 option-container--active）。
	applyForwardHover(c, row)
	if row.Clicked() {
		if dialog.multi {
			a.toggleForwardSelectNow(option)
		} else {
			a.clickForwardOptionNow(option)
		}
	}
}

// viewForwardCheckbox 复选框：14 DIP，未选 #757575 边框，选中 #3370EB 填充
// + 白勾（官方 ud-checkbox）。
func viewForwardCheckbox(c *ui.Context, checked, enabled bool) {
	box := ui.Box(c).Size(14, 14).Radius(2).Center().Shrink(0)
	if checked {
		box.Background(forwardChecked(c))
		box.Children(func() {
			ui.Icon(c, IconForwardCheck).FontSize(10).TextColor(forwardColorTextOnBtn)
		})
	} else {
		box.Background(ui.Transparent).Border(1, forwardCheckbox(c))
	}
}

// applyForwardHover 官方悬停底色（#383838）。
func applyForwardHover(c *ui.Context, element ui.Element) {
	if element.Hovered() {
		element.Background(forwardRowHover(c))
	}
}
