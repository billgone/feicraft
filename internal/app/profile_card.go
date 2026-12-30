package app

import (
	"strings"

	coremodel "github.com/billgone/feicraft/internal/model"

	"github.com/egoist/mygo/ui"
)

// 成员资料卡（迭代 014 M1，官方截图复刻）：点击 @提及段弹出窗口覆盖层，
// 机制同悬停工具条（ui.Overlay + AttachTo，不参与行布局）。布局：居中圆形
// 头像 64px、姓名加粗、描述次要色；三按钮行 消息/语音/视频（等宽）；
// 字段区：日历行（标题 + 右侧"查看日程"，禁用）、邮箱行（Email 优先、空
// 回退 EnterpriseEmail、再空显示 "—"）、直属上级行（LeaderName，空显示
// "—"）、备注行（可编辑输入框，仅本地不落库）。宽度 320 逻辑 px，四主题
// pal(c) 令牌。

const (
	profileCardWidth      = 320 // 卡宽（逻辑 px）
	profileCardAvatarSize = 64  // 圆形头像
	profileCardGap        = 8   // 卡与 @段的间距
	profileCardButtonH    = 30  // 三按钮行高
	profileCardFieldH     = 28  // 字段行高
)

// specialMentionTargets 是特殊提及目标的显式映射表（AGENTS.md #19 禁止静默
// 兜底）：命中表内 UserID 的 @提及仅高亮、不可点卡——这是指定行为，而非把
// "成员解析失败"伪装成"特殊目标"。表内容以真机核实的真实值为准；"all"
// （所有人）为协议已知常量，待真机核实后固化。
var specialMentionTargets = map[string]bool{"all": true}

// profileCardData 是资料卡当前帧的数据快照（found/failed 二态互斥，均假为
// 加载中骨架）。数据由 viewChatDetail 注入的 profileResolver 从控制器跨会
// 话缓存派生。
type profileCardData struct {
	found  bool // 资料已解析
	failed bool // 解析显式失败（渲染可见错误态，AGENTS.md #19）

	name        string
	avatarURL   string
	description string
	email       string
	leaderName  string
}

// openProfileCard 记录打开的资料卡归属：行键 + 提及序号定位锚点，userID
// 定位资料。
type openProfileCard struct {
	messageKey   string
	mentionIndex int
	userID       string
}

// profileCardEmail 资料卡邮箱派生：Email 优先、空回退 EnterpriseEmail（协议
// 两个字段均明确可空，调用方对空值显示 "—"）。
func profileCardEmail(email, enterpriseEmail string) string {
	if strings.TrimSpace(email) != "" {
		return strings.TrimSpace(email)
	}
	return strings.TrimSpace(enterpriseEmail)
}

// startP2PChatFromCard 资料卡"消息"按钮：走已有 CreateP2PChat 路径（通讯录
// 服务 → cmd 13）发起私聊。失败写入动作状态行显式暴露，不静默降级。
func (a *App) startP2PChatFromCard(userID string) {
	a.initMessageActionsUI()
	a.messageActions.notice = ""
	a.invalidateWindow()
	go func() {
		if _, err := a.contacts.StartP2PChatWith(userID); err != nil {
			a.messageActions.notice = "发起私聊失败：" + err.Error()
			a.invalidateWindow()
		}
	}()
}

// profileCardOverlay 渲染打开的资料卡覆盖层：锚定本帧命中的 @段元素（行键
// 与消息匹配时由 bodyContent 记录）；行滚出视口后锚点缺失即不绘制。
func (s *messageListState) profileCardOverlay(c *ui.Context, key string, message coremodel.Message) {
	if s.card == nil || s.card.messageKey != key || !s.cardAnchorSet || s.profileResolver == nil {
		return
	}
	index := s.card.mentionIndex
	if index < 0 || index >= len(message.Mentions) {
		// 消息提及数据缺失（不应发生）：关闭卡片，不做无锚点渲染。
		s.card = nil
		c.Invalidate()
		return
	}
	mention := message.Mentions[index]
	ui.Overlay(c, func() {
		// 全屏透明背景层（Modal 吸收卡外点击；ButtonBase 无外观但可点击），
		// 与卡片平级不嵌套（按钮嵌套会破坏卡内按钮的无障碍语义）：点击卡外
		// 任意处关闭；Esc 经 OverlayShortcut 关闭（与官方一致）。
		back := ui.ButtonBase(c).Absolute().Left(0).Top(0).Right(0).Bottom(0).Modal().
			Label("资料卡背景").Shrink(0)
		escaped := back.OverlayShortcut(0, ui.KeyEscape)
		card := s.profileCardBody(c, key, mention)
		card.AttachTo(s.cardAnchor, ui.AnchorTopStart, ui.AnchorBottomStart).MarginTop(profileCardGap)
		if escaped || back.Clicked() {
			s.card = nil
			c.Invalidate()
		}
	})
}

// profileCardBody 构建卡片内容：错误态 / 加载骨架 / 完整资料三态。
// cardKey 是稳定身份键：悬停工具条等兄弟覆盖层显隐会改变 Overlay 子树次序，
// 无键时卡片节点身份漂移、点击按压状态丢失（与 hover-toolbar Key 同机制）。
func (s *messageListState) profileCardBody(c *ui.Context, cardKey string, mention coremodel.Mention) ui.Element {
	card := ui.Column(c).Width(profileCardWidth).Radius(12).Background(pal(c).BgProfileCard).
		Border(1, pal(c).HoverLine).Padding(14).Gap(10).Label("成员资料卡").Key("profile-card:" + cardKey)
	data := s.profileResolver(mention.UserID)
	card.Children(func() {
		if data.failed {
			// 显式错误态（AGENTS.md #19）：解析失败必须可见，禁止静默降级
			// 为"无资料"或"不可点击"。
			ui.Column(c).FillWidth().Gap(6).Center().Children(func() {
				ui.Text(c, "资料加载失败").FontSize(FontBody).FontWeight(600).TextColor(pal(c).DangerText)
				ui.Text(c, "无法获取该成员资料，请稍后重试").FontSize(FontAux).TextColor(pal(c).TextMuted)
			})
			return
		}
		// 居中圆形头像 64px（复用既有公共头像组件，缺失 URL 时按名字首字
		// 圆底，与全应用头像口径一致）。
		ui.Row(c).FillWidth().Center().Children(func() {
			avatarBoxWithURL(c, s.avatars, s.selfID, s.cardDisplayName(mention, data), data.avatarURL, profileCardAvatarSize, true)
		})
		ui.Text(c, s.cardDisplayName(mention, data)).FontSize(FontDetailTitle).FontWeight(600).
			TextColor(pal(c).TextPrimary).SingleLine()
		if data.found && strings.TrimSpace(data.description) != "" {
			ui.Text(c, strings.TrimSpace(data.description)).FontSize(FontAux).
				TextColor(pal(c).TextSecondary).SingleLine()
		}
		if !data.found {
			// 加载中骨架（任务指定：先显示姓名=ID，异步 cmd 46 补齐后刷新）。
			ui.Text(c, "资料加载中…").FontSize(FontAux).TextColor(pal(c).TextMuted)
		}
		s.profileCardButtons(c, mention)
		profileCardDivider(c)
		s.profileCardFields(c, data)
	})
	return card
}

// cardDisplayName 卡内姓名派生：资料已解析显示资料名；加载中按任务约定
// 显示成员 ID（骨架，随异步补齐刷新）。
func (s *messageListState) cardDisplayName(mention coremodel.Mention, data profileCardData) string {
	if data.found {
		if name := strings.TrimSpace(data.name); name != "" {
			return name
		}
		return mention.UserID
	}
	return mention.UserID
}

// profileCardButtons 三按钮行：消息（走已有 CreateP2PChat 路径）/ 语音 / 视频
// （后两者本迭代无后端，禁用置灰）。等宽 Grow(1)。
func (s *messageListState) profileCardButtons(c *ui.Context, mention coremodel.Mention) {
	ui.Row(c).FillWidth().Gap(8).Children(func() {
		canChat := s.startP2PChat != nil
		chat := ui.ButtonBase(c).Grow(1).Height(profileCardButtonH).Radius(8).Center().
			Label("消息").Disabled(!canChat)
		applyHoverBackground(c, chat, ui.Transparent, canChat)
		chat.Children(func() {
			ui.Text(c, "消息").FontSize(FontBody).TextColor(pal(c).TextPrimary)
		})
		if chat.Clicked() && canChat {
			s.startP2PChat(mention.UserID)
			s.card = nil
			c.Invalidate()
		}
		// 语音/视频：协议/后端未接入，禁用置灰（显式不可用，非静默）。
		for _, name := range []string{"语音", "视频"} {
			button := ui.ButtonBase(c).Grow(1).Height(profileCardButtonH).Radius(8).Center().
				Label(name).Disabled(true).Opacity(0.45)
			button.Children(func() {
				ui.Text(c, name).FontSize(FontBody).TextColor(pal(c).TextSecondary)
			})
		}
	})
}

// profileCardDivider 字段区行间分隔线。
func profileCardDivider(c *ui.Context) {
	ui.Box(c).FillWidth().Height(1).Background(pal(c).HoverFill).Shrink(0)
}

// profileCardField 字段行：左标题次要色 + 右值正文色（空值 "—" 仅用于协议
// 明确可为空的展示字段）。
func profileCardField(c *ui.Context, label, value string, valueColor ui.Color) {
	ui.Row(c).FillWidth().Height(profileCardFieldH).AlignItems(ui.Center).Children(func() {
		ui.Text(c, label).FontSize(FontBody).TextColor(pal(c).TextSecondary).Shrink(0)
		ui.Spacer(c)
		ui.Text(c, value).FontSize(FontBody).TextColor(valueColor).SingleLine()
	})
}

// profileCardFields 字段区：日历 / 邮箱 / 直属上级 / 备注。
func (s *messageListState) profileCardFields(c *ui.Context, data profileCardData) {
	// 日历行：标题 + 右侧"查看日程"（本迭代无日历模块，禁用置灰）。
	ui.Row(c).FillWidth().Height(profileCardFieldH).AlignItems(ui.Center).Children(func() {
		ui.Text(c, "日历").FontSize(FontBody).TextColor(pal(c).TextSecondary).Shrink(0)
		ui.Spacer(c)
		schedule := ui.ButtonBase(c).Label("查看日程").Disabled(true).Opacity(0.45)
		schedule.Children(func() {
			ui.Text(c, "查看日程").FontSize(FontAux).TextColor(pal(c).TextMuted)
		})
	})
	profileCardDivider(c)
	// 邮箱行：Email 优先、空回退 EnterpriseEmail、再空显示 "—"（协议明确
	// 可空字段的既定展示）。
	email := strings.TrimSpace(data.email)
	if email == "" {
		email = "—"
	}
	profileCardField(c, "邮箱", email, pal(c).TextPrimary)
	profileCardDivider(c)
	// 直属上级行：无内嵌 Leader 留空显示 "—"（协议明确可为空）。
	leader := strings.TrimSpace(data.leaderName)
	if leader == "" {
		leader = "—"
	}
	profileCardField(c, "直属上级", leader, pal(c).TextPrimary)
	profileCardDivider(c)
	// 备注行：可编辑输入框，仅本地显示，不落库。
	ui.Row(c).FillWidth().Height(profileCardFieldH).AlignItems(ui.Center).Children(func() {
		ui.Text(c, "备注").FontSize(FontBody).TextColor(pal(c).TextSecondary).Shrink(0)
		ui.TextInputBase(c, &s.cardNote).Label("备注输入框").Grow(1).Placeholder("添加备注")
	})
}
