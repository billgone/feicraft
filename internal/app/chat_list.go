package app

import (
	"fmt"
	"time"

	uimodel "github.com/qiangyt/FeiCraft/internal/ui/model"

	"github.com/egoist/mygo/ui"
)

// iter-006 T3：图标栏与会话列表换肤（需求 R4）。
// 图标栏：24px 图标竖排、40×40 圆角 10 激活药丸；iter-009 #8 起为官方
// 10 枚集合（消息/动态/旗标/@/邮箱/联系人/群组/云文档/便签/已完成），
// 仅"消息"可点，其余置灰占位，无旗标徽标（非目标）。
// 会话列表：行节距 68、头像 40 圆形、标题未读加粗、预览单行省略、右上时间、
// 静音图标、选中行 #202C44 圆角 8。

// railItem 是图标栏一枚入口。
type railItem struct {
	name string  // 无障碍名
	icon *ui.SVG // 24px 自绘图标
}

// railItems 官方 10 枚集合与顺序（iter-009 #8，设计 §2.10；spec §5）。
var railItems = []railItem{
	{"消息", IconRailChat},
	{"动态", IconRailDiscover},
	{"旗标", IconRailFlag},
	{"@", IconRailAt},
	{"邮箱", IconRailMail},
	{"联系人", IconRailPeople},
	{"群组", IconRailGroup},
	{"云文档", IconRailDoc},
	{"便签", IconRailNote},
	{"已完成", IconRailDone},
}

// chatListState 保存会话列表的可注入时钟，便于确定性测试。
type chatListState struct {
	// Now 返回当前时间；nil 使用 time.Now。
	Now func() time.Time
}

func (s *chatListState) clock() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// chatListTimeText 格式化会话行右上时间（spec §4）：今天 HH:MM / 昨天 /
// 同年 M月D日 / 跨年 YYYY/M/D。时间统一换算到 now 的时区（生产为本地时区，
// 测试注入固定时区保持确定性）。
func chatListTimeText(now, at time.Time) string {
	if at.IsZero() {
		return ""
	}
	localAt, localNow := at.In(now.Location()), now
	sameDay := func(a, b time.Time) bool {
		ay, am, ad := a.Date()
		by, bm, bd := b.Date()
		return ay == by && am == bm && ad == bd
	}
	switch {
	case sameDay(localAt, localNow):
		return localAt.Format("15:04")
	case sameDay(localAt, localNow.AddDate(0, 0, -1)):
		return "昨天"
	case localAt.Year() == localNow.Year():
		return fmt.Sprintf("%d月%d日", int(localAt.Month()), localAt.Day())
	default:
		return fmt.Sprintf("%d/%d/%d", localAt.Year(), int(localAt.Month()), localAt.Day())
	}
}

// chatRowTitleStyle 返回行标题字号与字重；未读加粗高亮（spec §3 标题 15~16）。
func chatRowTitleStyle(unread int) (size float32, weight int) {
	if unread > 0 {
		return FontListTitleUnread, 600
	}
	return FontListTitle, 400
}

// chatPreviewText 拼装预览文本（iter-009 #3，AC-4）：控制器派生的前缀非空
// 时显示"发送者名：内容"（群聊普通消息；自己发送同样加前缀），空 = 不加
// 前缀（P2P、系统消息、无发送者），保持原文。
func chatPreviewText(chat uimodel.ChatEntry) string {
	if chat.PreviewSender == "" {
		return chat.LastMessage
	}
	return chat.PreviewSender + "：" + chat.LastMessage
}

// viewRail 渲染图标栏：竖排 24px 图标 + 激活药丸（需求 R4）。
func (a *App) viewRail(c *ui.Context) {
	ui.Column(c).Width(RailWidth).FillHeight().Shrink(0).Background(pal(c).BgRail).Gap(2).PaddingY(6).AlignItems(ui.Center).Children(func() {
		for _, item := range railItems {
			item := item
			active := item.name == "消息"
			pill := ui.ButtonBase(c).Size(RailPillSize, RailPillSize).Radius(RadiusPill).Label(item.name).Center().Shrink(0)
			base := ui.Transparent
			if active {
				base = pal(c).BgSelected
			} else {
				pill.Disabled(true).Opacity(0.45)
			}
			applyHoverBackground(c, pill, base, active)
			pill.Children(func() {
				ui.Icon(c, item.icon).FontSize(RailIconSize).TextColor(pal(c).TextSecondary)
			})
			if active && pill.Clicked() {
				a.selectSection(sectionChats)
			}
		}
	})
}

// viewChatList 渲染会话列表列：头部标题 + 滚动行列表（需求 R4）。
// 未传宽度时使用默认 ChatListWidth，保持既有独立组件调用兼容。
func (s *chatListState) view(c *ui.Context, chats []uimodel.ChatEntry, onSelect func(chatID string), width ...float32) {
	columnWidth := float32(ChatListWidth)
	if len(width) > 0 && width[0] > 0 {
		columnWidth = width[0]
	}
	now := s.clock()
	ui.Column(c).Width(columnWidth).FillHeight().Shrink(0).Background(pal(c).BgList).Gap(0).Padding(10, 8, 4, 8).Children(func() {
		ui.Text(c, "消息").FontSize(FontDetailTitle).FontWeight(600).TextColor(pal(c).TextPrimary).Padding(2, 6, 8, 6)
		if len(chats) == 0 {
			ui.Text(c, "暂无会话").FontSize(FontAux).TextColor(pal(c).TextMuted).Padding(12, 6)
			return
		}
		ui.Scroll(c).Grow(1).Children(func() {
			ui.Column(c).FillWidth().Gap(0).Children(func() {
				for _, chat := range chats {
					viewChatRow(c, now, chat, onSelect)
				}
			})
		})
	})
}

// viewChatRow 渲染一行会话：头像 40 + 标题/徽标/预览 + 时间/未读（需求 R4）。
func viewChatRow(c *ui.Context, now time.Time, chat uimodel.ChatEntry, onSelect func(chatID string)) {
	row := ui.ButtonBase(c).Height(64).FillWidth().MarginY(2).Radius(RadiusRow).Shrink(0)
	base := ui.Transparent
	if chat.Active {
		base = pal(c).BgSelected
	}
	applyHoverBackground(c, row, base, true)
	row.Children(func() {
		ui.Row(c).FillWidth().PaddingX(12).Gap(10).AlignItems(ui.Center).Children(func() {
			avatarBox(c, chat.Name, ChatAvatarSize, true)
			ui.Column(c).Grow(1).Gap(3).Children(func() {
				ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
					size, weight := chatRowTitleStyle(chat.Unread)
					ui.Text(c, chat.Name).FontSize(size).FontWeight(weight).TextColor(pal(c).TextPrimary).SingleLine()
					if chat.AllMembers {
						allMembersBadge(c)
					}
					if chat.Bot {
						botBadge(c)
					}
				})
				// 预览行（iter-009 #3/#4，iter-010 三态）：行首勾按控制器
				// 派生槽位选择——PreviewRead 真 → 已读绿圈勾（ReadCheck）；
				// 仅 PreviewSelfSent 真（自己尾条未读，P2P 对端已读水位判据）
				// → 灰单勾占位（IconSentCheck + ReadCheckUnread，官方形态待
				// 真机校准）；两者皆假（他人尾条）→ 不渲染。非 P2P 恒已读
				// （M1 判据保证群聊 self 尾条 read==true），灰勾只出现在 P2P。
				ui.Row(c).Grow(1).Gap(4).AlignItems(ui.Center).Children(func() {
					switch {
					case chat.PreviewRead:
						ui.Icon(c, IconReadCheck).FontSize(14).TextColor(pal(c).ReadCheck)
					case chat.PreviewSelfSent:
						ui.Icon(c, IconSentCheck).FontSize(14).TextColor(pal(c).ReadCheckUnread)
					}
					ui.Text(c, chatPreviewText(chat)).FontSize(FontAux).TextColor(pal(c).TextMuted).SingleLine().Ellipsis("…")
				})
			})
			ui.Column(c).Gap(4).AlignItems(ui.End).Shrink(0).Children(func() {
				if text := chatListTimeText(now, chat.LastActive); text != "" {
					ui.Text(c, text).FontSize(FontAux).TextColor(pal(c).TextMuted).SingleLine()
				}
				// 静音铃（iter-009 #5 位置部分）：时间列的时间文字下方，
				// 灰色半透明、无文字标签；标题行内不再渲染。
				if chat.Muted {
					ui.Icon(c, IconBellOff).FontSize(14).TextColor(pal(c).TextMuted).Opacity(0.6)
				}
				if chat.AtMe {
					atMeBadge(c)
				}
				if badge := unreadBadgeText(chat.Unread); badge != "" {
					unreadBadgePill(c, badge)
				}
			})
		})
	})
	if onSelect != nil && row.Clicked() {
		onSelect(chat.ID)
	}
}

// allMembersBadge 渲染"全员"徽标：品牌蓝半透明底 + 渐变亮端字（spec §1.2）。
func allMembersBadge(c *ui.Context) {
	ui.Box(c).Height(16).Radius(4).PaddingX(4).Background(ui.RGBA(51, 112, 255, 0.25)).Center().Shrink(0).Children(func() {
		ui.Text(c, "全员").FontSize(10).TextColor(pal(c).AccentHover).SingleLine()
	})
}

// botBadge 渲染"机器人"徽标：品牌橙描边药丸（spec §1.2 BadgeBot）。
func botBadge(c *ui.Context) {
	ui.Box(c).Height(16).Radius(8).PaddingX(6).Border(1, pal(c).BadgeBot).Center().Shrink(0).Children(func() {
		ui.Text(c, "机器人").FontSize(10).TextColor(pal(c).BadgeBot).SingleLine()
	})
}

// atMeBadge 渲染 @我 徽标：品牌橙底深墨字（spec §1.2）。
func atMeBadge(c *ui.Context) {
	ui.Box(c).Height(16).Radius(4).PaddingX(4).Background(pal(c).Danger).Center().Shrink(0).Children(func() {
		ui.Text(c, "@我").FontSize(10).TextColor(pal(c).TextOnEmphasis).SingleLine()
	})
}
