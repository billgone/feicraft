package app

import (
	"fmt"
	"strings"
	"sync"
	"time"

	coremodel "github.com/qiangyt/FeiCraft/internal/model"

	"github.com/egoist/mygo/ui"
)

// iter-006 T4：消息流气泡化（需求 R5）。
// 日期分隔居中灰 12；同一发送者连续消息分组（首条头像+名字）；他人气泡
// #262626 / 自己气泡 #133063 右对齐（头像右、已读单勾左下外侧、无名字）；
// 正文 #EBEBEB 14；代码块白色卡片；图片圆角卡；引用缩略条；回应 pill；
// 悬停工具条药丸（仅引用入口可用）。

// messageReaction 是一条消息的回应展示数据（派生展示字段）。
type messageReaction struct {
	emoji string // 回应 emoji
	names string // 回应者名字摘要
}

// displayRow 是消息流的一行：日期分隔或消息。
type displayRow struct {
	separator bool
	dateText  string
	index     int  // 消息在切片中的下标；分隔行无效
	avatar    bool // 组首条：显示头像，其余行以等宽占位保持缩进对齐
	header    bool // 组首条显示发送者名（自己消息与系统消息不显示）
	self      bool
}

// messageListDateText 日期分隔文案（spec §4）：同年 M月D日、跨年
// YYYY年M月D日。
func messageListDateText(now, at time.Time) string {
	if at.IsZero() {
		return ""
	}
	local := at.In(now.Location())
	if local.Year() == now.Year() {
		return fmt.Sprintf("%d月%d日", int(local.Month()), local.Day())
	}
	return fmt.Sprintf("%d年%d月%d日", local.Year(), int(local.Month()), local.Day())
}

// buildDisplayRows 生成消息流行模型：日期分隔行 + 消息行（组首与 self 标记）。
// 无 CreatedAt 的消息不产生分隔行，行序与消息切片一一对应。
func buildDisplayRows(messages []coremodel.Message, selfID string) []displayRow {
	rows := make([]displayRow, 0, len(messages)+4)
	var lastDate time.Time
	lastSender := ""
	lastSelf := false
	started := false
	sameDay := func(a, b time.Time) bool {
		ay, am, ad := a.Date()
		by, bm, bd := b.Date()
		return ay == by && am == bm && ad == bd
	}
	for i, message := range messages {
		if !message.CreatedAt.IsZero() {
			if lastDate.IsZero() || !sameDay(message.CreatedAt, lastDate) {
				rows = append(rows, displayRow{separator: true, dateText: messageListDateText(message.CreatedAt, message.CreatedAt)})
				started = false
			}
			lastDate = message.CreatedAt
		}
		self := selfID != "" && message.SenderID == selfID
		isSystem := message.Kind == coremodel.MessageKindSystem
		groupStart := !isSystem && (!started || message.SenderID != lastSender || self != lastSelf)
		rows = append(rows, displayRow{
			index: i, avatar: groupStart, self: self,
			header: groupStart && !self,
		})
		started = true
		lastSender, lastSelf = message.SenderID, self
	}
	return rows
}

// messageListState 保存活动会话的虚拟列表位置。切换会话时重置，同一会话
// 重新挂载或前插历史时保留 ListState，以稳定滚动锚点。
type messageListState struct {
	list     ui.ListState
	chatID   string
	revealID string
	// selfID 是当前账号 ID，用于区分自己与他人气泡；每次渲染前由视图写入。
	selfID   string
	selfName string
	// selfAvatarURL 是当前登录用户头像；为空时按 selfName 回退首字。
	selfAvatarURL string
	avatars       *avatarLoader
	Media         *MediaUI
	// reactions 是回应 pill 的派生展示数据，键为消息 ID。协议层暂未提供
	// 回应事件，集成层可后续填充。
	reactions map[string][]messageReaction
	selected  int

	// hoverKeep 是上一帧悬停工具条仍应显示的消息键（气泡或工具条自身被
	// 悬停时写入）。工具条是窗口覆盖层，不在行内：指针从气泡移到工具条
	// 上时气泡已不悬停，靠它保持工具条不闪没；两者都移出后下一帧清除。
	// 单指针同一时刻至多一个键，确定性、无定时器。
	hoverKeep string

	labelMu        sync.Mutex
	labelTexts     []string
	labelSummary   string
	labelPrint     uint64
	labelRebuildNn int
	labelRows      []displayRow
	labelSelfID    string
}

// labelRebuilds 返回标签缓存重建次数，供确定性测试观察。
func (s *messageListState) labelRebuilds() int {
	s.labelMu.Lock()
	defer s.labelMu.Unlock()
	return s.labelRebuildNn
}

func (s *messageListState) reset(chatID string) {
	if s.chatID == chatID {
		return
	}
	s.chatID = chatID
	s.revealID = ""
	s.hoverKeep = ""
	s.list = ui.ListState{}
	s.selected = -1
	s.labelMu.Lock()
	s.labelTexts = nil
	s.labelSummary = ""
	s.labelPrint = 0
	s.labelRows = nil
	s.labelMu.Unlock()
}

// messageListFingerprint 计算消息切片的廉价内容指纹（FNV-1a，不做字符串
// 分配）。消息一经入库不可变，同 ID 只会补充元数据，长度指纹足以判定
// 标签缓存失效；应用不支持对已入库消息做等长文本编辑。
func messageListFingerprint(messages []coremodel.Message) uint64 {
	const (
		fnvOffset uint64 = 14695981039346656037
		fnvPrime  uint64 = 1099511628211
	)
	h := fnvOffset
	mix := func(value uint64) {
		for i := 0; i < 8; i++ {
			h ^= value & 0xff
			h *= fnvPrime
			value >>= 8
		}
	}
	mixText := func(text string) {
		mix(uint64(len(text)))
	}
	mix(uint64(len(messages)))
	for _, message := range messages {
		mixText(message.ID)
		mix(uint64(message.Position))
		mixText(string(message.Kind))
		mix(uint64(message.Status))
		if message.AtMe {
			mix(1)
		} else {
			mix(0)
		}
		mixText(message.SenderName)
		mixText(message.Text)
		mixText(message.FileName)
		mix(uint64(message.FileSize))
		mix(uint64(message.Duration))
		mixText(message.CardSummary)
	}
	return h
}

// revealMessage 在目标消息已加载时将其滚动到可见位置；未加载时由集成层继续补拉。
func (s *messageListState) revealMessage(chatID, messageID string) {
	if messageID == "" {
		return
	}
	s.revealID = messageID
	s.reset(chatID)
}

// cachedModel 返回无障碍摘要与行模型缓存；指纹或 selfID 变化时重建。
func (s *messageListState) cachedModel(messages []coremodel.Message) (string, []displayRow) {
	print := messageListFingerprint(messages)
	s.labelMu.Lock()
	defer s.labelMu.Unlock()
	if s.labelPrint == print && s.labelTexts != nil && s.labelSelfID == s.selfID {
		return s.labelSummary, s.labelRows
	}
	labels := make([]string, len(messages))
	for i := range messages {
		labels[i] = messageListLabel(messages[i])
	}
	summary := strings.Join(labels, "\n")
	rows := buildDisplayRows(messages, s.selfID)
	s.labelTexts = labels
	s.labelSummary = summary
	s.labelPrint = print
	s.labelRows = rows
	s.labelSelfID = s.selfID
	s.labelRebuildNn++
	return summary, rows
}

// cachedTexts 返回当前消息切片的标签文本；指纹未变化时复用缓存，避免每帧
// 重新构建全部标签与无障碍摘要字符串。
func (s *messageListState) cachedTexts(messages []coremodel.Message) []string {
	s.cachedModel(messages)
	s.labelMu.Lock()
	defer s.labelMu.Unlock()
	return s.labelTexts
}

// cachedLabels 按指纹重建或复用标签数组与摘要字符串，返回摘要。
func (s *messageListState) cachedLabels(messages []coremodel.Message) string {
	summary, _ := s.cachedModel(messages)
	return summary
}

func (s *messageListState) view(c *ui.Context, messages []coremodel.Message, emptyText string) {
	if s.Media != nil {
		s.Media.mu.Lock()
		s.Media.invalidate = c.Invalidate
		s.Media.mu.Unlock()
	}
	summary, rows := s.cachedModel(messages)
	if len(messages) == 0 {
		summary = emptyText
	}
	labels := s.cachedTexts(messages)
	// 消息区直接落在详情背景上，不再绘制边框卡片（需求 R5）。
	ui.Column(c).Grow(1).Background(ui.Hex(ColorBgDetail)).Children(func() {
		// 保留稳定的 RoleStatus 文本节点，让屏幕阅读器宣告完整消息变化；
		// 零高度且透明不会影响原生列表布局。
		ui.Text(c, summary).Key("message-list-status").Height(0).Opacity(0).Role(ui.RoleStatus)
		if len(rows) == 0 {
			ui.Text(c, "暂无消息").FontSize(13).TextColor(ui.Hex(ColorTextMuted)).Padding(16)
			return
		}
		keys := make([]string, len(rows))
		keyCounts := make(map[string]int)
		for i, row := range rows {
			var key string
			if row.separator {
				key = fmt.Sprintf("sep:%s@%d", row.dateText, row.index)
			} else {
				message := messages[row.index]
				key = message.ID
				if key == "" {
					key = fmt.Sprintf("%s:%d:%d", s.chatID, message.Position, row.index)
				}
			}
			keyCounts[key]++
			if keyCounts[key] > 1 {
				key = fmt.Sprintf("%s#%d", key, keyCounts[key])
			}
			keys[i] = key
		}
		s.list.Key = func(i int) any { return keys[i] }
		if s.revealID != "" {
			for i, row := range rows {
				if !row.separator && messages[row.index].ID == s.revealID {
					s.list.Selected = &s.selected
					s.selected = i
					s.list.ScrollIntoView(i)
					break
				}
			}
			s.revealID = ""
		}
		s.list.FollowEnd = true
		s.list.Label = func(i int) string {
			if rows[i].separator {
				return rows[i].dateText
			}
			return labels[rows[i].index]
		}
		ui.List(c, &s.list, len(rows), func(i int) {
			s.renderRow(c, rows[i], messages)
		}).Grow(1).Padding(8).Gap(2)
	})
	if s.Media != nil {
		s.Media.previewDialog(c)
	}
}

// renderRow 渲染一行：日期分隔、系统消息居中行或气泡消息行。
func (s *messageListState) renderRow(c *ui.Context, row displayRow, messages []coremodel.Message) {
	if row.separator {
		ui.Column(c).FillWidth().Padding(10, 0, 4, 0).Center().Children(func() {
			ui.Text(c, row.dateText).FontSize(FontAux).TextColor(ui.Hex(ColorTextMuted))
		})
		return
	}
	message := messages[row.index]
	if message.Kind == coremodel.MessageKindSystem {
		ui.Column(c).FillWidth().Padding(6, 24).Center().Children(func() {
			ui.Text(c, messageListBody(message)).FontSize(FontAux).TextColor(ui.Hex(ColorTextMuted))
		})
		return
	}
	// 行容器：悬停工具条画进窗口覆盖层（不参与行布局，行高稳定）；
	// 回应 pill 常驻消息下方。
	ui.Column(c).FillWidth().Padding(2, 12).Gap(2).Children(func() {
		body := ui.Box(c).FillWidth()
		body.Children(func() {
			if row.self {
				s.selfMessageRow(c, message, row.avatar)
			} else {
				s.otherMessageRow(c, message, row.avatar, row.header)
			}
		})
		s.hoverToolbarOverlay(c, s.hoverKey(row, message), row.self, body)
		s.reactionRow(c, message.ID)
	})
}

// hoverKey 返回悬停状态的稳定键，与列表行键的回退规则一致（无 ID 时
// 用会话 + 位置 + 行号）。
func (s *messageListState) hoverKey(row displayRow, message coremodel.Message) string {
	if message.ID != "" {
		return message.ID
	}
	return fmt.Sprintf("%s:%d:%d", s.chatID, message.Position, row.index)
}

// hoverToolbarOverlay 在气泡或工具条自身被悬停时，把悬停工具条画进窗口
// 覆盖层并挂在 body 正下方（贴不下时 vendor 自动翻到上方），自身不占行
// 布局——真机缺陷正是工具条进流使行高突变，虚拟列表按锚点重排导致消息
// 跳动与新旧两帧叠影。指针从气泡移到工具条上时由 hoverKeep 保持可见；
// 两者都移出时先整帧隐藏（保留节点，不与同帧对话框等覆盖层竞争指针与
// 离场动画），下一帧再撤除。整条规则只依赖帧内 Hovered 读数，确定性、
// 无定时器。
func (s *messageListState) hoverToolbarOverlay(c *ui.Context, key string, self bool, body ui.Element) {
	if s.Media != nil && s.Media.previewOpen {
		// 对话框打开时不构建工具条：覆盖层药丸与模态同帧竞争指针会
		// 吞掉对话框按钮的点击（真机与 headless 一致复现）。
		s.hoverKeep = ""
		return
	}
	bodyHovered := body.Hovered()
	if !bodyHovered && s.hoverKeep != key {
		return
	}
	ui.Overlay(c, func() {
		// 对齐沿用原工具条语义：他人消息药丸挂行右端，自己消息镜像
		// 左端；上下贴合由 AttachTo 表达。
		at, selfAt := ui.AnchorBottomEnd, ui.AnchorTopEnd
		if self {
			at, selfAt = ui.AnchorBottomStart, ui.AnchorTopStart
		}
		bar := hoverToolbar(c)
		bar.Key("hover-toolbar:" + key).Absolute().AttachTo(body, at, selfAt)
		if bodyHovered || bar.Hovered() {
			s.hoverKeep = key
			return
		}
		bar.Hidden(true)
		s.hoverKeep = ""
		c.Invalidate()
	})
}

// otherMessageRow 渲染他人消息：头像 32 + 名字（组首）+ 左对齐气泡。
// 内容列直接挂在定宽行下并按行宽上限收缩（≈详情区宽 − 96）。
func (s *messageListState) otherMessageRow(c *ui.Context, message coremodel.Message, avatar, header bool) {
	sender := messageListSender(message)
	ui.Row(c).FillWidth().Gap(8).AlignItems(ui.End).Children(func() {
		if avatar {
			avatarBoxWithURL(c, s.avatars, s.selfID, sender, message.SenderAvatar, DetailAvatarSize, true)
		} else {
			ui.Box(c).Size(DetailAvatarSize, DetailAvatarSize).Shrink(0)
		}
		ui.Column(c).MaxWidthPercent(84).Gap(2).Children(func() {
			if header {
				ui.Text(c, sender).FontSize(FontAux).TextColor(ui.Hex(ColorTextMuted))
			}
			s.bubbleBody(c, message, false)
		})
	})
}

// selfMessageRow 渲染自己消息：右对齐气泡 + 头像在右 + 已读单勾左下外侧
// （官方为纯图标无文字，iter-006 曾误加“已读”标签）。
func (s *messageListState) selfMessageRow(c *ui.Context, message coremodel.Message, avatar bool) {
	ui.Row(c).FillWidth().Gap(8).AlignItems(ui.End).Justify(ui.End).Children(func() {
		ui.Icon(c, IconReadCheck).FontSize(14).TextColor(ui.Hex(ColorReadCheck))
		ui.Column(c).MaxWidthPercent(84).Gap(2).Children(func() {
			s.bubbleBody(c, message, true)
		})
		if avatar {
			name := strings.TrimSpace(s.selfName)
			if name == "" {
				name = "我"
			}
			avatarURL := strings.TrimSpace(s.selfAvatarURL)
			if avatarURL == "" {
				avatarURL = strings.TrimSpace(message.SenderAvatar)
			}
			avatarBoxWithURL(c, s.avatars, s.selfID, name, avatarURL, DetailAvatarSize, true)
		} else {
			ui.Box(c).Size(DetailAvatarSize, DetailAvatarSize).Shrink(0)
		}
	})
}

// bubbleBody 渲染气泡或消息卡片容器；宽度由外层内容列按行宽上限约束。
func (s *messageListState) bubbleBody(c *ui.Context, message coremodel.Message, self bool) {
	switch message.Kind {
	case coremodel.MessageKindImage:
		s.imageCard(c, message, self)
	case coremodel.MessageKindFile:
		s.fileCard(c, message)
	default:
		ui.Column(c).Radius(RadiusBubble).Padding(8, 12).Background(bubbleBackground(self, message)).Children(func() {
			if message.ParentID != "" {
				quoteBar(c)
			}
			s.bodyContent(c, message)
		})
	}
}

// bubbleBackground 返回气泡底色：自己 #133063，他人 #262626（spec §1.1）。
func bubbleBackground(self bool, message coremodel.Message) ui.Color {
	if self {
		return ui.Hex(ColorBgBubbleSelf)
	}
	return ui.Hex(ColorBgBubble)
}

// bodyContent 渲染气泡正文：纯文本或分段（正文 + 代码块卡片）。
func (s *messageListState) bodyContent(c *ui.Context, message coremodel.Message) {
	text := message.Text
	if !strings.Contains(text, "```") {
		ui.Text(c, messageListBody(message)).FontSize(FontBody).TextColor(ui.Hex(ColorTextPrimary))
		return
	}
	for _, segment := range splitFenceSegments(text) {
		if segment.code {
			codeCard(c, segment.lang, segment.body)
		} else if strings.TrimSpace(segment.text) != "" {
			ui.Text(c, segment.text).FontSize(FontBody).TextColor(ui.Hex(ColorTextPrimary))
		}
	}
}

// fenceSegment 是正文里的普通文本段或围栏代码段。
type fenceSegment struct {
	code bool
	lang string
	text string
	body string
}

// splitFenceSegments 按围栏 ``` 分割消息文本。
func splitFenceSegments(text string) []fenceSegment {
	var segments []fenceSegment
	var plain strings.Builder
	lines := strings.Split(text, "\n")
	inCode := false
	var lang, code strings.Builder
	flushPlain := func() {
		if plain.Len() > 0 {
			segments = append(segments, fenceSegment{text: plain.String()})
			plain.Reset()
		}
	}
	flushCode := func() {
		if code.Len() > 0 || lang.Len() > 0 {
			segments = append(segments, fenceSegment{code: true, lang: strings.TrimSpace(lang.String()), body: strings.TrimRight(code.String(), "\n")})
			code.Reset()
			lang.Reset()
		}
	}
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if !inCode && strings.HasPrefix(trimmed, "```") {
			flushPlain()
			inCode = true
			lang.WriteString(strings.TrimPrefix(trimmed, "```"))
			continue
		}
		if inCode && strings.HasPrefix(trimmed, "```") {
			flushCode()
			inCode = false
			continue
		}
		if inCode {
			code.WriteString(line)
			code.WriteString("\n")
		} else {
			plain.WriteString(line)
			plain.WriteString("\n")
		}
	}
	if inCode {
		flushCode()
	}
	flushPlain()
	return segments
}

// codeCard 渲染代码块白色卡片：语言/文件名头栏 + 行号 + 简化语法高亮。
func codeCard(c *ui.Context, lang, code string) {
	title := strings.ToUpper(lang)
	if title == "" {
		title = "代码"
	}
	ui.Column(c).FillWidth().Radius(RadiusCodeCard).Background(ui.Hex(ColorBgCodeCard)).Gap(0).Children(func() {
		ui.Row(c).FillWidth().Padding(6, 10).Background(ui.Hex("#F0F2F5")).Children(func() {
			ui.Text(c, title).FontSize(FontAux).FontWeight(600).TextColor(ui.Hex(ColorTextOnCode))
		})
		ui.Column(c).FillWidth().Padding(8, 10).Gap(0).Children(func() {
			lines := strings.Split(code, "\n")
			for i, line := range lines {
				line := line
				ui.Row(c).Gap(8).Children(func() {
					ui.Text(c, fmt.Sprintf("%d", i+1)).FontSize(FontCode).TextColor(ui.Hex("#A6ACB5")).AlignSelf(ui.End)
					codeLineRich(c, line)
				})
			}
		})
	})
}

// codeLineRich 简化语法高亮：注释灰、键蓝、其余深色（仅 TOML/INI 类）。
func codeLineRich(c *ui.Context, line string) {
	if line == "" {
		line = " "
	}
	base := ui.Hex(ColorTextOnCode)
	comment := ui.Hex("#8A9099")
	keyColor := ui.Hex("#1C5EA8")
	trimmed := strings.TrimSpace(line)
	switch {
	case strings.HasPrefix(trimmed, "#") || strings.HasPrefix(trimmed, ";"):
		ui.RichText(c, ui.Span{Text: line, Size: FontCode, Color: comment})
	case strings.Contains(line, "="):
		idx := strings.Index(line, "=")
		ui.RichText(c,
			ui.Span{Text: line[:idx], Size: FontCode, Color: keyColor},
			ui.Span{Text: line[idx:], Size: FontCode, Color: base})
	default:
		ui.RichText(c, ui.Span{Text: line, Size: FontCode, Color: base})
	}
}

// quoteBar 渲染引用缩略条。
func quoteBar(c *ui.Context) {
	ui.Row(c).Gap(6).PaddingY(2).AlignItems(ui.Center).Children(func() {
		ui.Box(c).Width(2).Height(12).Background(ui.Hex(ColorAccent)).Shrink(0)
		ui.Text(c, "引用了一条消息").FontSize(FontAux).TextColor(ui.Hex(ColorTextMuted))
	})
}

// hoverToolbar 构建消息悬停工具条药丸：BgComposer 圆角药丸；仅引用入口
// 可用，其余占位（需求 R5）。作为覆盖层普通子节点构建（可交互、指针不
// 穿透），左右对齐由调用方以 AttachTo 锚点表达。
func hoverToolbar(c *ui.Context) ui.Element {
	return ui.Row(c).Gap(4).Padding(4, 8).Radius(14).Background(ui.Hex(ColorBgComposer)).Children(func() {
		ui.Text(c, "点赞").FontSize(11).TextColor(ui.Hex(ColorTextMuted))
		quote := ui.ButtonBase(c).Padding(2, 4).Radius(6).Center()
		quote.Children(func() { ui.Text(c, "引用").FontSize(11).TextColor(ui.Hex(ColorTextPrimary)) })
		if quote.Clicked() {
			// 引用入口本轮仅可点；回复引用内容组装在后续迭代接入。
		}
		ui.Text(c, "转发").FontSize(11).TextColor(ui.Hex(ColorTextMuted))
		ui.Text(c, "收藏").FontSize(11).TextColor(ui.Hex(ColorTextMuted))
		ui.Text(c, "更多").FontSize(11).TextColor(ui.Hex(ColorTextMuted))
	})
}

// reactionRow 渲染回应 pill（emoji + 名字）。
func (s *messageListState) reactionRow(c *ui.Context, messageID string) {
	if len(s.reactions) == 0 {
		return
	}
	list, ok := s.reactions[messageID]
	if !ok || len(list) == 0 {
		return
	}
	ui.Row(c).Gap(4).PaddingX(2).Children(func() {
		for _, reaction := range list {
			ui.Row(c).Gap(4).Padding(2, 8).Radius(12).Background(ui.Hex(ColorBgBubble)).AlignItems(ui.Center).Children(func() {
				ui.Text(c, reaction.emoji).FontSize(FontAux)
				ui.Text(c, reaction.names).FontSize(FontAux).TextColor(ui.Hex(ColorTextMuted))
			})
		}
	})
}

// imageCard 渲染图片圆角卡：复用媒体缓存；自己消息容器 #133063。
// 卡片取图片展示宽度 300 + 内缩 8 的定宽，保证媒体按钮几何确定，供
// 懒加载视口判定使用。
func (s *messageListState) imageCard(c *ui.Context, message coremodel.Message, self bool) {
	ui.Column(c).Width(308).Radius(RadiusRow).Padding(4).Background(bubbleBackground(self, message)).Children(func() {
		if s.Media != nil {
			s.Media.imageRow(c, message, s.Media.row(message))
			return
		}
		ui.Text(c, messageListBody(message)).FontSize(FontBody).TextColor(ui.Hex(ColorTextPrimary))
	})
}

// fileCard 渲染文件附件卡（BgFileCard）；定宽 320，文件名超长省略。
func (s *messageListState) fileCard(c *ui.Context, message coremodel.Message) {
	ui.Row(c).Width(320).Gap(10).Padding(10).Radius(RadiusRow).Background(ui.Hex(ColorBgFileCard)).AlignItems(ui.Center).Children(func() {
		ui.Column(c).Gap(2).Children(func() {
			name := strings.TrimSpace(message.FileName)
			if name == "" {
				name = "未命名文件"
			}
			ui.Text(c, name).FontSize(FontBody).TextColor(ui.Hex(ColorTextPrimary)).SingleLine()
			ui.Text(c, messageFileSize(message.FileSize)).FontSize(FontAux).TextColor(ui.Hex(ColorTextMuted))
		})
		ui.Spacer(c)
		if s.Media != nil {
			s.Media.fileRow(c, message, s.Media.row(message))
		}
	})
}

func messageListSender(message coremodel.Message) string {
	if name := strings.TrimSpace(message.SenderName); name != "" {
		return name
	}
	return strings.TrimSpace(message.SenderID)
}

func messageListBody(message coremodel.Message) string {
	switch message.Kind {
	case coremodel.MessageKindImage:
		return "[图片]"
	case coremodel.MessageKindFile:
		body := "[文件]"
		if name := strings.TrimSpace(message.FileName); name != "" {
			body += " " + name
		}
		body += " (" + messageFileSize(message.FileSize) + ")"
		return body
	case coremodel.MessageKindAudio:
		return messageListPlaceholder("语音", message.Duration)
	case coremodel.MessageKindVideo:
		return messageListPlaceholder("视频", message.Duration)
	case coremodel.MessageKindMedia:
		return messageListPlaceholder("媒体", message.Duration)
	case coremodel.MessageKindCard:
		if summary := safeCardSummary(message.CardSummary); summary != "" {
			return "[卡片] " + summary
		}
		return "[卡片]"
	}
	if text := strings.TrimSpace(message.Text); text != "" {
		return text
	}
	return "[消息]"
}

func messageListPlaceholder(kind string, duration time.Duration) string {
	if duration <= 0 {
		return "[" + kind + "]"
	}
	return fmt.Sprintf("[%s] %g秒", kind, duration.Seconds())
}

func messageListLabel(message coremodel.Message) string {
	body := messageListBody(message)
	if sender := messageListSender(message); sender != "" {
		return sender + ": " + body
	}
	return body
}
