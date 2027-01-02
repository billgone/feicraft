package app

import (
	"fmt"
	"math"
	"strings"
	"sync"
	"time"

	"github.com/billgone/feicraft/internal/logging"
	coremodel "github.com/billgone/feicraft/internal/model"

	"github.com/egoist/mygo/ui"
)

// appLogger 是消息流渲染层的显式错误日志（AGENTS.md #19 禁止静默兜底：
// 数据不一致等异常必须留下 Error 记录，不悄悄降级）。
var appLogger = logging.Component("app")

// iter-006 T4：消息流气泡化（需求 R5）。
// 日期分隔居中灰 12；同一发送者连续消息分组（首条头像+名字）；他人气泡
// #262626 / 自己气泡 #1B3B7C 右对齐（头像右、已读单勾左下外侧、无名字）；
// 正文 #EBEBEB 14；代码块白色卡片；图片圆角卡；引用缩略条；回应 pill；
// 悬停工具条药丸（仅引用入口可用）。iter-008 品牌化：自己气泡换品牌蓝系。

// messageReaction 是一条消息的回应展示数据（派生展示字段）。
type messageReaction struct {
	emoji        string // 回应 emoji；未知协议类型回退为 type
	reactionType string // 协议回应类型（如 "OK"）；OK 渲染橙色艺术字（M3）
	names        string // 回应者名字摘要
	count        int32
	userIDs      []string
	self         bool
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

// messageListDateText 绝对日期文案（spec §4）：同年 M月D日、跨年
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

// messageListWeekdayNames 是星期X 档的星期名，下标对应 time.Weekday
// （Sunday=0 … Saturday=6，spec §4：周一…周日）。
var messageListWeekdayNames = [...]string{"星期日", "星期一", "星期二", "星期三", "星期四", "星期五", "星期六"}

// messageListDayDiff 返回 at 相对 now 的本地日历日差（今天 − 消息日）：
// 同日 0、昨天 1。两端各取当地正午再按 24h 四舍五入，规避夏令时造成的
// 23/25 小时天；判定基于日历日而非 24h 差值近似（spec §4）。
func messageListDayDiff(now, at time.Time) int {
	loc := now.Location()
	local := at.In(loc)
	today := time.Date(now.Year(), now.Month(), now.Day(), 12, 0, 0, 0, loc).UTC()
	day := time.Date(local.Year(), local.Month(), local.Day(), 12, 0, 0, 0, loc).UTC()
	return int(math.Round(today.Sub(day).Hours() / 24))
}

// messageListSameNaturalWeek 判断两时刻是否同一自然周（周一为首日）且同一
// 日历年；跨年即视为不同周，走绝对日期分支（spec §4）。
func messageListSameNaturalWeek(a, b time.Time) bool {
	aw, awy := a.ISOWeek()
	bw, bwy := b.ISOWeek()
	return aw == bw && awy == bwy && a.Year() == b.Year()
}

// messageListRelativeDateText 消息流日期分隔四级文案（spec §4，AC-7）：
// 今天/昨天/同一自然周内星期X/更早绝对日期。now 由调用方注入（生产为
// time.Now，测试注入固定时钟），换算统一到 now 的时区。
func messageListRelativeDateText(at, now time.Time) string {
	if at.IsZero() {
		return ""
	}
	local := at.In(now.Location())
	switch d := messageListDayDiff(now, local); {
	case d == 0:
		return "今天"
	case d == 1:
		return "昨天"
	case d >= 2 && d <= 7 && messageListSameNaturalWeek(local, now):
		return messageListWeekdayNames[int(local.Weekday())]
	default:
		return messageListDateText(now, at)
	}
}

// messageGroupMaxGap 是官方同一发送者连续消息合并的最大间隔（2026-12-28
// REA 官方调研：messenger.asar 模块 900519 谓词 3e5>=abs(deltaMs)，闭区间，
// 比较对象是组内最后一条而非组首，链式相邻消息可累加成组）。
const messageGroupMaxGap = 5 * time.Minute

// messageGroupable 判断 cur 能否并入 prev 所在的合并组（官方规则）：同一
// 发送者、同一本地日历日（官方 isSameDay 本地零点比较）、相邻时间差
// ≤ messageGroupMaxGap，且双方非系统消息、非撤回消息（官方
// canMergeIntoBlock 系统消息子类恒 false；isRecalled 使谓词失败）。零值
// 时间不合并：官方消息总带 createTime，本地旧行显式保守（确定性测试钉住）。
// loc 取注入时钟的时区，保证跨午夜边界可测。
func messageGroupable(prev, cur coremodel.Message, loc *time.Location) bool {
	if prev.Kind == coremodel.MessageKindSystem || cur.Kind == coremodel.MessageKindSystem {
		return false
	}
	if messageIsRecall(prev) || messageIsRecall(cur) {
		return false
	}
	if prev.SenderID == "" || prev.SenderID != cur.SenderID {
		return false
	}
	if prev.CreatedAt.IsZero() || cur.CreatedAt.IsZero() {
		return false
	}
	a, b := prev.CreatedAt.In(loc), cur.CreatedAt.In(loc)
	if a.Year() != b.Year() || a.Month() != b.Month() || a.Day() != b.Day() {
		return false
	}
	diff := b.Sub(a)
	if diff < 0 {
		diff = -diff
	}
	return diff <= messageGroupMaxGap
}

// buildDisplayRows 生成消息流行模型：日期分隔行 + 消息行（组首与 self 标记）。
// 无 CreatedAt 的消息不产生分隔行，行序与消息切片一一对应；now 为注入时钟
// （相对日期分隔文案与合并时区的判定基准）。同一发送者连续消息按官方规则
// 合并为一组（messageGroupable）：仅组首显示头像与发送者名，后续消息以
// 等宽占位保持缩进对齐；撤回状态行与系统消息仍为居中灰字行（无头像与
// 名字），并打断前后分组（官方语义）。
func buildDisplayRows(messages []coremodel.Message, selfID string, now time.Time) []displayRow {
	rows := make([]displayRow, 0, len(messages)+4)
	var lastDate time.Time
	var prev *coremodel.Message
	sameDay := func(a, b time.Time) bool {
		ay, am, ad := a.Date()
		by, bm, bd := b.Date()
		return ay == by && am == bm && ad == bd
	}
	for i := range messages {
		message := messages[i]
		if !message.CreatedAt.IsZero() {
			if lastDate.IsZero() || !sameDay(message.CreatedAt, lastDate) {
				rows = append(rows, displayRow{separator: true, dateText: messageListRelativeDateText(message.CreatedAt, now)})
				prev = nil
			}
			lastDate = message.CreatedAt
		}
		self := selfID != "" && message.SenderID == selfID
		if message.Kind == coremodel.MessageKindSystem || messageIsRecall(message) {
			// 系统消息与撤回消息：居中灰字行，无头像/名字，打断前后分组。
			rows = append(rows, displayRow{index: i, self: self})
			prev = nil
			continue
		}
		groupStart := prev == nil || !messageGroupable(*prev, message, now.Location())
		// #11（AC-6）：P2P 会话对方消息不渲染名字标签（官方"头像+气泡"，
		// 头像保留）；群聊与话题群维持组首名字。
		isGroupChat := message.ChatType != coremodel.ChatTypeP2P
		rows = append(rows, displayRow{
			index: i, avatar: groupStart, self: self,
			header: groupStart && !self && isGroupChat,
		})
		prev = &messages[i]
	}
	return rows
}

// messageIsRecall 判断消息是否为已撤回（entities.Message.status=DELETED）：
// 官方渲染为居中灰字“{发送者} 撤回了一条消息”，不显示原气泡内容。
func messageIsRecall(message coremodel.Message) bool {
	return message.Status == coremodel.MessageStatusDeleted
}

// messageListState 保存活动会话的虚拟列表位置。切换会话时重置，同一会话
// 重新挂载或前插历史时保留 ListState，以稳定滚动锚点。
type messageListState struct {
	list     ui.ListState
	chatID   string
	revealID string
	// highlightID/highlightUntil 是官方「回到原文」定位高亮：3 秒黄色
	// 淡出，由 messageBlink 的 yellow-highlight-blink keyframe 取证。
	highlightID    string
	highlightUntil time.Time
	// Now 返回当前时间（相对日期分隔文案的判定基准）；nil 使用 time.Now，
	// 测试注入固定时钟保证确定性。
	Now func() time.Time
	// selfID 是当前账号 ID，用于区分自己与他人气泡；每次渲染前由视图写入。
	selfID   string
	selfName string
	// selfAvatarURL 是当前登录用户头像；为空时按 selfName 回退首字。
	selfAvatarURL string
	// peerRead/peerReadKnown 是 iter-010 对端已读水位（活动会话），由视图
	// 每帧从控制器 State.ActivePeerRead* 写入（镜像 selfID 模式）；known=false
	// 表示无回执证据，两态判据保守按已读。reset 不清（随会话切换由视图覆盖）。
	peerRead      int32
	peerReadKnown bool
	avatars       *avatarLoader
	Media         *MediaUI
	// reactions 是回应 pill 的派生展示数据，键为消息 ID。
	reactions map[string][]messageReaction
	// quoteSummaries 仅从当前缓存消息构建 parentID→发送者/预览，不触发网络查询。
	quoteSummaries map[string]replyQuoteSummary
	// openThread 由集成层注入：rootID 为原根消息，targetReplyID 非空时定位到该回复。
	openThread func(rootID, targetReplyID string)
	// threadPlain 为详情页回复列表关闭气泡装饰，并让自己回复也左对齐。
	threadPlain bool
	app         *App
	selected    int
	// contextPartSeq 为每条消息在当前帧内的右键注册部分分配稳定序号，
	// 避免正文段落与气泡容器同时继承同一全局 open 状态而弹出两组菜单。
	contextPartSeq int

	// profileResolver/ensureProfile/startP2PChat 是资料卡数据与动作钩子，
	// 由 viewChatDetail 每帧从控制器/集成层注入；测试注入假实现
	// （迭代 014 M1）。
	profileResolver func(userID string) profileCardData
	ensureProfile   func(userID string)
	startP2PChat    func(userID string)
	// senderAlias 按发送者 ID 返回资料别名（M3）；空串表示无别名。
	senderAlias func(senderID string) string
	// preferredName 按用户 ID 返回消息展示名（Profile.MessageDisplayName：
	// localizedName 优先，不受旧缓存 SenderName 影响）；空串表示未解析。
	preferredName func(userID string) string
	// card 是打开的成员资料卡（nil 关闭）；cardNote 是备注输入的本地状态
	// （仅本地，不落库）。cardAnchor 是当前帧命中的 @段元素（锚点），每帧
	// 在 view 开头重置、bodyContent 构建命中段时记录。
	card          *openProfileCard
	cardNote      string
	cardAnchor    ui.Element
	cardAnchorSet bool
	// lastMentionChipBounds 记录最近一帧提及芯片的 bounds（测试断言
	// 指针命中基础非退化；真机缺陷：无尺寸芯片命中测试全灭）。
	lastMentionChipBounds ui.Rect

	// hoverKeep 是上一帧悬停工具条仍应显示的消息键（气泡或工具条自身被
	// 悬停时写入）。工具条是窗口覆盖层，不在行内：指针从气泡移到工具条
	// 上时气泡已不悬停，靠它保持工具条不闪没；两者都移出后下一帧清除。
	// 回应面板打开或处于 200ms 离开宽限时也保持，单指针同一时刻至多一个键。
	hoverKeep string

	// iter-042 选择浮动工具条：listEl 是本帧可选列表元素（SelectedTexts/
	// Selecting/PointerPosition 的读取口，与覆盖层同 pass 内使用）。段落
	// 登记表为包级 selPassParagraphs（同帧多个可选视图顺序共用，见
	// selection_toolbar.go）。selectionActive 是上一帧工具条可见状态，
	// 悬停工具条据它抑制（官方菜单期遮罩语义）；线程面板 state 共用同
	// 一套字段。
	listEl          ui.Element
	selectionActive bool

	labelMu        sync.Mutex
	labelTexts     []string
	labelSummary   string
	labelPrint     uint64
	labelRebuildNn int
	labelRows      []displayRow
	labelSelfID    string
	// labelAliasPrint 是发送者别名的缓存键组成部分（M3）：别名来自控制器
	// 资料缓存，消息内容指纹不含它；别名解析到达时必须重建标签缓存。
	labelAliasPrint uint64
	// labelNowDay 记录标签缓存构建时的本地日历日键（YYYYMMDD）：相对日期
	// 分隔文案（今天/昨天）随时间推移而变化，跨天后必须重建缓存。
	labelNowDay int
}

// clock 返回当前时间；未注入时使用 time.Now。
func (s *messageListState) clock() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// messageListDayKey 把时刻压缩成本地日历日键，用于跨天缓存失效判定。
func messageListDayKey(at time.Time) int {
	return at.Year()*10000 + int(at.Month())*100 + at.Day()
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
	s.highlightID = ""
	s.highlightUntil = time.Time{}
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

// highlightMessage 在目标消息已加载时启动官方 3 秒定位高亮。
func (s *messageListState) highlightMessage(chatID, messageID string) {
	if messageID == "" {
		return
	}
	s.reset(chatID)
	s.highlightID = messageID
	s.highlightUntil = s.clock().Add(3 * time.Second)
}

func messageHighlightColor(c *ui.Context, p palette, until time.Time) ui.Color {
	remaining := until.Sub(c.Now())
	if remaining <= 0 {
		return ui.Transparent
	}
	if remaining > 3*time.Second {
		remaining = 3 * time.Second
	}
	alpha := float32(remaining) / float32(3*time.Second)
	if p.MessageHighlightDark {
		return ui.RGBA(71, 52, 9, alpha)
	}
	return ui.RGBA(252, 249, 220, alpha*0.8)
}

func (s *messageListState) applyMessageHighlight(c *ui.Context, element ui.Element, messageID string) {
	if s.highlightID != messageID {
		return
	}
	if !s.highlightUntil.IsZero() && !c.Now().Before(s.highlightUntil) {
		s.highlightID = ""
		s.highlightUntil = time.Time{}
		return
	}
	element.Background(messageHighlightColor(c, pal(c), s.highlightUntil))
	c.After(s.highlightUntil.Sub(c.Now()))
}

// cachedModel 返回无障碍摘要与行模型缓存；指纹、别名指纹、selfID 或本地
// 日历日变化时重建（相对日期分隔文案跨天要刷新）。
func (s *messageListState) cachedModel(messages []coremodel.Message) (string, []displayRow) {
	print := messageListFingerprint(messages)
	aliasPrint := s.aliasFingerprint(messages)
	now := s.clock()
	nowDay := messageListDayKey(now)
	s.labelMu.Lock()
	defer s.labelMu.Unlock()
	if s.labelPrint == print && s.labelAliasPrint == aliasPrint && s.labelTexts != nil && s.labelSelfID == s.selfID && s.labelNowDay == nowDay {
		return s.labelSummary, s.labelRows
	}
	labels := make([]string, len(messages))
	for i := range messages {
		labels[i] = s.labelFor(messages[i])
	}
	summary := strings.Join(labels, "\n")
	rows := buildDisplayRows(messages, s.selfID, now)
	s.labelTexts = labels
	s.labelSummary = summary
	s.labelPrint = print
	s.labelAliasPrint = aliasPrint
	s.labelRows = rows
	s.labelSelfID = s.selfID
	s.labelNowDay = nowDay
	s.labelRebuildNn++
	return summary, rows
}

// aliasFingerprint 计算消息切片发送者别名的廉价指纹（M3）：别名在消息内容
// 不变时仍可能因资料解析到达而变化，标签缓存必须随之重建。
func (s *messageListState) aliasFingerprint(messages []coremodel.Message) uint64 {
	if s.senderAlias == nil && s.preferredName == nil {
		return 0
	}
	var h uint64
	mix := func(id, label string) {
		if id == "" || label == "" {
			return
		}
		h ^= uint64(len(id))<<32 ^ uint64(len(label))
		for _, r := range id + label {
			h = h*31 + uint64(r)
		}
	}
	seen := map[string]struct{}{}
	for _, message := range messages {
		if _, ok := seen[message.SenderID]; !ok {
			seen[message.SenderID] = struct{}{}
			mix(message.SenderID, s.aliasOf(message.SenderID))
			mix(message.SenderID, s.preferredNameOf(message.SenderID))
		}
		for _, mention := range message.Mentions {
			if _, ok := seen[mention.UserID]; ok {
				continue
			}
			seen[mention.UserID] = struct{}{}
			mix(mention.UserID, s.preferredNameOf(mention.UserID))
		}
	}
	return h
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
	// 资料卡锚点每帧重置：命中段在本帧 bodyContent 构建时重新记录，
	// 行滚出视口后锚点缺失即不再绘制覆盖层。
	s.cardAnchor = ui.Element{}
	s.cardAnchorSet = false
	// 选择工具条追踪快照在本 pass 列表构建后刷新（见 beginSelectionTrack）。
	_ = c
	s.contextPartSeq = 0
	s.rebuildQuoteSummaries(messages)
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
	ui.Column(c).Grow(1).Background(pal(c).BgDetail).Children(func() {
		// 保留稳定的 RoleStatus 文本节点，让屏幕阅读器宣告完整消息变化；
		// 零高度且透明不会影响原生列表布局。
		ui.Text(c, summary).Key("message-list-status").Height(0).Opacity(0).Role(ui.RoleStatus)
		if len(rows) == 0 {
			ui.Text(c, "暂无消息").FontSize(13).TextColor(pal(c).TextMuted).Padding(16)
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
		// iter-042：列表容器整体可选（官方 web 全文档文本可选择语义）；
		// 控件内文本（按钮/提及芯片/pill/链接）由框架保持自身交互。选区
		// 高亮按官方 picker ::selection 取色（SelHighlight，双主题）。
		s.listEl = ui.List(c, &s.list, len(rows), func(i int) {
			s.renderRow(c, rows[i], messages)
		}).Grow(1).Padding(8).Gap(2).Selectable().SelectionColor(pal(c).SelHighlight)
	})
	// 选择浮动工具条：覆盖层同 pass 读上一 commit 的选择快照，选中且非
	// 拖选中时在选区首段附近弹出（段落登记表在行构建处经 trackParagraph
	// 填充）。
	s.selectionToolbarOverlay(c)
	s.messageMultiSelectOverlay(c)
	if s.Media != nil {
		s.Media.previewDialog(c)
	}
}

// linkPreviewOf 返回文本中出现的链接预览挂点（官方链接消息仍是 TEXT，
// 挂点命中即整卡渲染）。
func linkPreviewOf(message coremodel.Message) (coremodel.URLPreview, bool) {
	for _, preview := range message.URLPreviews {
		if preview.URL != "" && strings.Contains(message.Text, preview.URL) {
			return preview, true
		}
	}
	return coremodel.URLPreview{}, false
}

// linkPreviewRow 渲染链接卡消息行（官方截图对照）：他人消息 = 头像列 +
// 满宽内容列（群聊名字 + 卡片）；自己消息镜像（卡片列在左、头像在右，
// 按既有 selfMessageRow 形态镜像）。卡片本体作为悬停覆盖层锚定元素。
func (s *messageListState) linkPreviewRow(c *ui.Context, row displayRow, message coremodel.Message, preview coremodel.URLPreview, key string) {
	sender := s.senderName(message)
	var card ui.Element
	rowEl := ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Start)
	s.applyMessageHighlight(c, rowEl, message.ID)
	rowEl.Children(func() {
		if row.self && !s.threadPlain {
			content := ui.Column(c).FillWidth().Gap(2)
			content.Children(func() {
				s.replyQuote(c, message)
				card = s.linkPreviewCard(c, message, preview, key)
			})
			avatar := strings.TrimSpace(s.selfName)
			if avatar == "" {
				avatar = "我"
			}
			alias := ""
			if strings.TrimSpace(s.selfName) != "" {
				alias = s.aliasOf(s.selfID)
			}
			avatarURL := strings.TrimSpace(s.selfAvatarURL)
			if avatarURL == "" {
				avatarURL = strings.TrimSpace(message.SenderAvatar)
			}
			avatarBoxWithURL(c, s.avatars, s.selfID, senderDisplayName(avatar, alias), avatarURL, DetailAvatarSize, true)
			return
		}
		if row.avatar {
			avatarBoxWithURL(c, s.avatars, s.selfID, sender, message.SenderAvatar, DetailAvatarSize, true)
		} else {
			ui.Box(c).Size(DetailAvatarSize, DetailAvatarSize).Shrink(0)
		}
		content := ui.Column(c).FillWidth().Gap(2)
		content.Children(func() {
			if row.header {
				trackParagraph(ui.Text(c, sender).FontSize(FontAux).TextColor(pal(c).TextMuted))
			}
			s.replyQuote(c, message)
			card = s.linkPreviewCard(c, message, preview, key)
		})
	})
	s.messageContextMenu(c, card, message)
	s.replyEntry(c, message, row.self && !s.threadPlain)
	s.hoverActionsOverlay(c, key, row.self && !s.threadPlain, row.avatar, card, message.CreatedAt, message)
	s.profileCardOverlay(c, key, message)
}

// recallRow 渲染已撤回消息（status=DELETED）：官方为居中灰字
// “{发送者} 撤回了一条消息”，无气泡/头像/发送者名字标签；自己撤回显示“你”。
func (s *messageListState) recallRow(c *ui.Context, message coremodel.Message) {
	name := ""
	if s.selfID != "" && message.SenderID == s.selfID {
		name = "你"
	} else {
		name = strings.TrimSpace(s.senderName(message))
	}
	text := "撤回了一条消息"
	if name != "" {
		text = name + " 撤回了一条消息"
	}
	ui.Column(c).FillWidth().Padding(6, 24).Center().Children(func() {
		trackParagraph(ui.Text(c, text).FontSize(FontAux).TextColor(pal(c).TextMuted))
	})
}

// systemRow 渲染系统消息居中行（迭代 015）：无 Mentions 保持既有纯文本行
// （灰字居中）；有 Mentions（CHATTER 可点击变量）按分段渲染——普通段
// TextMuted 灰字、mention 段 Accent 可点击（复用资料卡链路；系统行无气泡
// 背景，悬停背景仍是 HoverFill 透明叠加）。字号沿用系统行 FontAux（官方
// 校准留主控）。
func (s *messageListState) systemRow(c *ui.Context, row displayRow, message coremodel.Message) {
	key := s.hoverKey(row, message)
	if len(message.Mentions) == 0 {
		ui.Column(c).FillWidth().Padding(6, 24).Center().Children(func() {
			trackParagraph(ui.Text(c, messageListBody(message)).FontSize(FontAux).TextColor(pal(c).TextMuted))
		})
		return
	}
	segments := splitMentionSegments(message.Text, message.Mentions)
	if segments == nil {
		// 正文与提及失配说明解码/持久化数据被破坏：显式 Error 后按整行
		// 原文渲染（AGENTS.md #19，与气泡正文同口径）。
		appLogger.Error("系统消息分段与文本不一致", "message_id", message.ID)
		ui.Column(c).FillWidth().Padding(6, 24).Center().Children(func() {
			trackParagraph(ui.Text(c, messageListBody(message)).FontSize(FontAux).TextColor(pal(c).TextMuted))
		})
		return
	}
	ui.Column(c).FillWidth().Padding(6, 24).Center().Children(func() {
		ui.Row(c).Wrap().Gap(0).AlignItems(ui.Center).Children(func() {
			for _, segment := range segments {
				if segment.mention == nil {
					trackParagraph(ui.Text(c, segment.text).FontSize(FontAux).TextColor(pal(c).TextMuted))
					continue
				}
				// 传递提及在 Mentions 里的真实下标（段序号 ≠ 提及序号）。
				s.mentionChipAt(c, message, key, segment.mentionIndex, *segment.mention, FontAux)
			}
		})
	})
	s.profileCardOverlay(c, key, message)
}

// renderRow 渲染一行：日期分隔、系统消息居中行或气泡消息行。
func (s *messageListState) renderRow(c *ui.Context, row displayRow, messages []coremodel.Message) {
	if row.separator {
		ui.Column(c).FillWidth().Padding(10, 0, 4, 0).Center().Children(func() {
			trackParagraph(ui.Text(c, row.dateText).FontSize(FontAux).TextColor(pal(c).TextMuted))
		})
		return
	}
	message := messages[row.index]
	// 链接预览卡（挂点命中文本中的 URL）：官方形态满行宽卡片行（头像+
	// 名字/卡片），不走气泡列（气泡列 MaxWidthPercent(84) 按内容收缩，
	// 官方卡片几乎满行宽）。
	if preview, ok := linkPreviewOf(message); ok {
		s.linkPreviewRow(c, row, message, preview, s.hoverKey(row, message))
		return
	}
	if messageIsRecall(message) {
		s.recallRow(c, message)
		return
	}
	if message.Kind == coremodel.MessageKindSystem {
		s.systemRow(c, row, message)
		return
	}
	// 行容器：悬停工具条与时间标签画进窗口覆盖层（不参与行布局，行高
	// 稳定）；回应 pill 常驻消息下方。
	key := s.hoverKey(row, message)
	rowEl := ui.Row(c).FillWidth().Padding(2, 12).AlignItems(ui.Start)
	s.applyMessageHighlight(c, rowEl, message.ID)
	rowEl.Children(func() {
		if s.app != nil && s.app.messageActions.messageMultiSelect && s.app.messageActions.messageSelectChat == s.chatID {
			s.messageMultiSelectCheckbox(c, message)
			ui.Box(c).Width(8).Shrink(0)
		}
		ui.Column(c).FillWidth().Grow(1).Children(func() {
			body := ui.Box(c).FillWidth()
			var bubble ui.Element
			body.Children(func() {
				if row.self && !s.threadPlain {
					bubble = s.selfMessageRow(c, message, row.avatar, key)
				} else {
					bubble = s.otherMessageRow(c, message, row.avatar, row.header, key)
				}
			})
			if s.app != nil {
				s.messageContextMenu(c, body, message)
			}
			s.replyEntry(c, message, row.self && !s.threadPlain)
			s.hoverActionsOverlay(c, key, row.self && !s.threadPlain, row.avatar, bubble, message.CreatedAt, message)
			s.profileCardOverlay(c, key, message)
			// 图片/文件卡保留行内外部槽位；文本气泡的回应 pill 已内嵌
			// （bubbleBody 尾部，迭代 014 M2）。
			if message.Kind == coremodel.MessageKindImage || message.Kind == coremodel.MessageKindFile {
				ui.Box(c).MarginTop(2).Children(func() { s.reactionRow(c, message.ID) })
			}
		})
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

// hoverActionsOverlay 在气泡或覆盖层自身（工具条/时间标签/回应选择器）被
// 悬停时，把分段图标工具条（iter-024 R1 官方裁决：他人=气泡右缘+间隙、
// 自己=左缘镜像，均与气泡顶部对齐）与时间标签画进窗口覆盖层，自身
// 不占行布局——真机缺陷正是工具条进流使行高突变，虚拟列表按锚点重排
// 导致消息跳动与新旧两帧叠影。指针在外接矩形（气泡∪工具条，iter-024 R2）
// 或工具条/时间标签/回应选择器上时由 hoverKeep 保持可见；全部移出时先整
// 帧隐藏（保留节点，不与同帧对话框等覆盖层竞争指针与离场动画），下一帧
// 再撤除。整条规则由帧内 Hovered 读数与官方 300ms/200ms 延迟状态机共同决定。
func (s *messageListState) hoverActionsOverlay(c *ui.Context, key string, self, first bool, bubble ui.Element, at time.Time, message coremodel.Message) {
	if s.Media != nil && s.Media.previewOpen {
		// 对话框打开时不构建工具条：覆盖层与模态同帧竞争指针会吞掉
		// 对话框按钮的点击（真机与 headless 一致复现）。
		s.hoverKeep = ""
		return
	}
	if s.selectionActive || (s.app != nil && s.app.messageActions.messageMultiSelect && s.app.messageActions.messageSelectChat == s.chatID) {
		// 选择工具条可见（iter-039）：官方在菜单打开期间以全屏透明遮罩挡
		// 列表 hover 交互（REA 证据 §B2）；对应实现为悬停工具条整帧抑制，
		// 同时避免同帧双覆盖层吞选择工具条按钮点击（vendor 已知缺陷）。
		s.hoverKeep = ""
		return
	}
	contextOpen := s.app != nil && s.app.messageActions.menuOpen && s.app.messageActions.menuSource == messageMenuSourceContext
	if contextOpen {
		s.hoverKeep = ""
		return
	}
	contextPicker := s.app != nil && s.app.messageActions.reactionPickerOpen &&
		s.app.messageActions.reactionPickerFromContext && s.app.messageActions.reactionPickerMessageID == key
	bubbleHovered := bubble.Hovered()
	menuOpen := s.app != nil && s.app.messageActions.menuOpen && s.app.messageActions.menuSource == messageMenuSourceMore && s.app.messageActions.menuMessageID == key
	if menuOpen {
		s.hoverKeep = key
	}
	pickerOpen := s.app != nil && s.app.messageActions.reactionPickerOpen && s.app.messageActions.reactionPickerMessageID == key
	if pickerOpen {
		s.hoverKeep = key
	}
	if !bubbleHovered && s.hoverKeep != key && !contextPicker {
		return
	}
	var actionState nativeState
	if s.app != nil && s.app.controller != nil {
		actionState = s.app.nativeState()
		s.app.refreshReactionsNow(message.ChatID, message.ID)
	}
	ui.Overlay(c, func() {
		if contextPicker {
			anchor := ui.Box(c).Size(1, 1)
			if bounds := bubble.Bounds(); bounds.W > 0 {
				anchor.Absolute().Left(bounds.X + bounds.W).Top(bounds.Y)
			} else {
				anchor.AttachTo(bubble, ui.AnchorTopEnd, ui.AnchorTopStart)
			}
			picker := ui.PopoverBase(c, anchor, &s.app.messageActions.reactionPickerOpen, func(panel ui.Element) {
				panel.AttachTo(anchor, ui.AnchorTopEnd, ui.AnchorTopStart).MarginTop(4)
				s.app.reactionPickerSheet(c, key, panel)
			})
			if picker.Dismissed() {
				s.app.messageActions.closeReactionPicker()
				c.Invalidate()
			}
			return
		}
		label := hoverTimeLabel(c, key, self, first, bubble, at)
		// 外接矩形空白桥先于工具条/弹层构建（同层后构建者置顶）：更多菜单
		// 弹层与回应选择器都展开在工具条正下方的空白条区域内，先构建避免
		// 透明条遮挡其元素命中（headless 实测：后构建会吞掉菜单项点击）。
		// 桥矩形用锚点几何推导（与工具条 Absolute 落位同一矩形）。
		bridgeHovered := hoverToolbarKeepRegionHovered(c, bubble.Bounds(), hoverToolbarTargetRect(bubble.Bounds(), self), self)
		bar := hoverToolbar(c, s.app, actionState, message)
		bar.Key("hover-toolbar:" + key)
		// iter-024 R1 官方位置（2026-12-29 截图裁决，推翻 iter-009 N-5
		// "自己消息下方左对齐"与 iter-011"他人消息垂直居中"）：他人=气泡
		// 右缘+hoverGap、自己=气泡左缘镜像，均与气泡顶部对齐。沿用气泡
		// 上一帧窗口矩形 Bounds（缩放后 DIP）直接 Absolute 定位——不能用
		// beside 的 AttachTo：宽气泡在真机三栏布局下右缘逼近窗口右缘，
		// 挂载越界会触发 vendor alongTarget 的越界跨目标翻转（D2 缺陷，
		// 真机 2026-12-21 确诊）；悬停期间行矩形稳定（无位移核心断言），
		// 上一帧位置即本帧位置。首帧（行尚未布局，Bounds 为空）回退
		// AttachTo 侧锚点保出现及时性，垂直锚点同为顶部对齐；时间标签的
		// "空间不足自动翻转"语义仍走 AttachTo。
		if target := hoverToolbarTargetRect(bubble.Bounds(), self); target.W > 0 {
			bar.Absolute().Left(target.X).Top(target.Y)
		} else if self {
			bar.AttachTo(bubble, ui.AnchorTopLeft, ui.AnchorTopEnd).MarginEnd(hoverGap)
		} else {
			bar.AttachTo(bubble, ui.AnchorTopRight, ui.AnchorTopStart).MarginStart(hoverGap)
		}
		// 回应选择器（复用表情面板骨架，iter-024 R4）：vendor PopoverBase
		// 承载——Esc/锚点与面板外按压关闭（按压落在点赞按钮不算外部），
		// 空间不足自动翻转（设计 §4.3），无 ButtonBase 背景不夺焦点（自建
		// Modal ButtonBase 背景会夺焦并吞掉 Esc，headless 实测）。锚定整条
		// 工具条并以 Bottom/Top 中心锚点水平居中，避免面板左边缘钉在点赞
		// 按钮上；官方 300ms 进入/200ms 离开延迟由 hoverToolbar 与本帧共同
		// 维护，不再使用透明间隙桥。
		pickerShown := false
		var picker ui.Element
		if s.app != nil && s.app.messageActions.reactionPickerOpen && s.app.messageActions.reactionPickerMessageID == key {
			picker = ui.PopoverBase(c, bar, &s.app.messageActions.reactionPickerOpen, func(panel ui.Element) {
				panel.AttachTo(bar, ui.AnchorBottom, ui.AnchorTop).MarginTop(4)
				s.app.reactionPickerSheet(c, key, panel)
			})
			pickerShown = true
			if picker.Dismissed() {
				s.app.messageActions.reactionPickerSuppressed = true
				s.app.messageActions.closeReactionPicker()
				c.Invalidate()
			}
		}
		if pickerShown && s.app.messageActions.reactionPickerOpen {
			// 官方 rc-trigger：指针在点赞按钮或面板本体时取消关闭；否则给
			// 200ms 离开宽限。斜向移动、短暂经过相邻工具按钮，只要在宽限内
			// 进入面板即可保持；停留超过 200ms 仍会关闭。
			like := s.app.messageActions.reactionLikeCell
			if like.Hovered() || picker.Hovered() {
				s.app.messageActions.reactionPickerCloseAt = time.Time{}
			} else {
				now := c.Now()
				if s.app.messageActions.reactionPickerCloseAt.IsZero() {
					s.app.messageActions.reactionPickerCloseAt = now.Add(reactionPickerLeaveDelay)
					c.After(reactionPickerLeaveDelay)
				} else if !now.Before(s.app.messageActions.reactionPickerCloseAt) {
					s.app.messageActions.closeReactionPicker()
					c.Invalidate()
				}
			}
		}
		if bubbleHovered || bar.Hovered() || label.Hovered() || menuOpen || bridgeHovered ||
			(pickerShown && (picker.Hovered() || s.app.messageActions.reactionPickerOpen)) {
			s.hoverKeep = key
			return
		}
		bar.Hidden(true)
		label.Hidden(true)
		// 移出整体且无面板宽限：本消息的回应选择器一并撤除（"移出全撤"）。
		if s.app != nil && s.app.messageActions.reactionPickerOpen && s.app.messageActions.reactionPickerMessageID == key {
			s.app.messageActions.closeReactionPicker()
			s.app.messageActions.reactionPickerSuppressed = false
		}
		s.hoverKeep = ""
		c.Invalidate()
	})
}

// otherMessageRow 渲染他人消息：头像 32 + 名字（组首）+ 左对齐气泡。
// 内容列直接挂在定宽行下并按行宽上限收缩（≈详情区宽 − 96）。头像列顶部
// 对齐（迭代 014 M2，官方形态：头像与发送者名/消息首行齐平）。返回气泡
// 元素供悬停覆盖层锚定。key 是行键（@段点击开资料卡时定位）。
func (s *messageListState) otherMessageRow(c *ui.Context, message coremodel.Message, avatar, header bool, key string) ui.Element {
	sender := s.senderName(message)
	var bubble ui.Element
	ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Start).Children(func() {
		if avatar {
			avatarBoxWithURL(c, s.avatars, s.selfID, sender, message.SenderAvatar, DetailAvatarSize, true)
		} else {
			ui.Box(c).Size(DetailAvatarSize, DetailAvatarSize).Shrink(0)
		}
		ui.Column(c).MaxWidthPercent(84).Gap(2).Children(func() {
			if header {
				trackParagraph(ui.Text(c, sender).FontSize(FontAux).TextColor(pal(c).TextMuted))
			}
			bubble = s.bubbleBody(c, message, false, key)
		})
	})
	return bubble
}

// selfReadUnread 判定一条自己消息是否渲染"未读"标记（iter-010 判据表）：
// 仅 P2P 且水位已知且 position > watermark 时为未读；其余（群聊、水位未知、
// position ≤ watermark）保持已读现状（需求 §2-R2"未知保守已读"）。
func selfReadUnread(chatType coremodel.ChatType, position, watermark int32, known bool) bool {
	return known && chatType == coremodel.ChatTypeP2P && position > watermark
}

// selfMessageRow 渲染自己消息：右对齐气泡 + 头像在右 + 已读单勾左下外侧
// （官方为纯图标无文字，iter-006 曾误加“已读”标签）。文件卡的已读单勾
// 改挂在卡左下（iter-009 #14，官方文件卡形态），行外不再重复渲染。
// 返回气泡元素供悬停覆盖层锚定。
// selfCheckGlyph 返回自己消息行首勾/文件卡内勾的两态图标与色（iter-010）：
// selfReadUnread 判据为真时渲染未读灰单勾占位（IconSentCheck +
// ReadCheckUnread），否则保持已读绿圈勾（IconReadCheck + ReadCheck）。
func (s *messageListState) selfCheckGlyph(c *ui.Context, message coremodel.Message) (*ui.SVG, ui.Color) {
	if selfReadUnread(message.ChatType, message.Position, s.peerRead, s.peerReadKnown) {
		return IconSentCheck, pal(c).ReadCheckUnread
	}
	return IconReadCheck, pal(c).ReadCheck
}

func (s *messageListState) selfMessageRow(c *ui.Context, message coremodel.Message, avatar bool, key string) ui.Element {
	var bubble ui.Element
	// 头像列顶部对齐（迭代 014 M2，官方自己消息头像亦在右上方）。
	ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Start).Justify(ui.End).Children(func() {
		if message.Kind != coremodel.MessageKindFile {
			icon, color := s.selfCheckGlyph(c, message)
			// 官方已读/未读标记在自己气泡左下外侧；仅图标底对齐，
			// 行整体仍顶部对齐以保持右侧头像与气泡顶齐平。
			ui.Icon(c, icon).FontSize(14).TextColor(color).AlignSelf(ui.End)
		}
		ui.Column(c).MaxWidthPercent(84).Gap(2).Children(func() {
			bubble = s.bubbleBody(c, message, true, key)
		})
		if avatar {
			name := strings.TrimSpace(s.selfName)
			if name == "" {
				name = "我"
			}
			// 别名只追加在有本人名字时（"我"占位不参与别名格式，M3）。
			alias := ""
			if strings.TrimSpace(s.selfName) != "" {
				alias = s.aliasOf(s.selfID)
			}
			name = senderDisplayName(name, alias)
			avatarURL := strings.TrimSpace(s.selfAvatarURL)
			if avatarURL == "" {
				avatarURL = strings.TrimSpace(message.SenderAvatar)
			}
			avatarBoxWithURL(c, s.avatars, s.selfID, name, avatarURL, DetailAvatarSize, true)
		} else {
			ui.Box(c).Size(DetailAvatarSize, DetailAvatarSize).Shrink(0)
		}
	})
	return bubble
}

// bubbleBody 渲染气泡或消息卡片容器；宽度由外层内容列按行宽上限约束。
// 文本气泡尾部内嵌回应 pill（迭代 014 M2，官方形态：pill 在气泡内部底部、
// 气泡背景之上）；图片/文件卡仍用行内外部槽位。key 是行键，供 @段点击定位
// 资料卡。返回容器元素供悬停覆盖层锚定。
func (s *messageListState) bubbleBody(c *ui.Context, message coremodel.Message, self bool, key string) ui.Element {
	// 链接预览卡（挂点命中）：官方形态整卡渲染，不走文本气泡容器；返回
	// 卡片本体供悬停覆盖层锚定（引用条与卡片同列，官方引用+链接卡同现
	// 样本待真机）。
	for i := range message.URLPreviews {
		preview := message.URLPreviews[i]
		if !strings.Contains(message.Text, preview.URL) {
			continue
		}
		var card ui.Element
		ui.Column(c).MaxWidthPercent(84).Gap(2).Children(func() {
			s.replyQuote(c, message)
			card = s.linkPreviewCard(c, message, preview, key)
		})
		return card
	}
	switch message.Kind {
	case coremodel.MessageKindCard:
		if message.Card != nil {
			// 三段卡片渲染（迭代 016 Phase A）：横幅+正文+按钮，容器仍供
			// 悬停工具条锚定（与文本气泡同机制）。
			if message.ParentID == "" {
				return s.cardBody(c, message, self)
			}
			var card ui.Element
			ui.Column(c).Gap(2).Children(func() {
				s.replyQuote(c, message)
				card = s.cardBody(c, message, self)
			})
			return card
		}
		// Card 投影缺失（解码失败回退/旧数据）：落到下方文本气泡，
		// 保持 "[卡片]" 占位既有行为。
	case coremodel.MessageKindImage:
		if message.ParentID == "" {
			return s.imageCard(c, message, self)
		}
		var card ui.Element
		ui.Column(c).Gap(2).Children(func() {
			s.replyQuote(c, message)
			card = s.imageCard(c, message, self)
		})
		return card
	case coremodel.MessageKindFile:
		if message.ParentID == "" {
			return s.fileCard(c, message, self)
		}
		var card ui.Element
		ui.Column(c).Gap(2).Children(func() {
			s.replyQuote(c, message)
			card = s.fileCard(c, message, self)
		})
		return card
	}
	// 气泡容器带无障碍标签（"消息气泡"）：屏幕阅读器可整体聚焦气泡，
	// 几何断言（pill 内嵌）也以同一身份观测。详情页回复列表使用平铺容器，
	// 不绘制气泡底色、内边距与圆角。
	surface := ui.Column(c)
	if s.threadPlain {
		surface = surface.Label("平铺消息")
	} else {
		surface = surface.Radius(RadiusBubble).Padding(8, 12).Background(bubbleBackground(c, self, message)).
			Role(ui.RoleGroup).Label("消息气泡")
	}
	return surface.Children(func() {
		s.replyQuote(c, message)
		s.bodyContent(c, message, key)
		s.reactionPillInline(c, message.ID)
	})
}

// bubbleBackground 返回气泡底色：自己 BgBubbleSelf（品牌蓝系），他人
// BgBubble（spec §1.1；T-B 起按生效主题取表）。
func bubbleBackground(c *ui.Context, self bool, message coremodel.Message) ui.Color {
	if self {
		return pal(c).BgBubbleSelf
	}
	return pal(c).BgBubble
}

// bodyContent 渲染气泡正文：无 @提及保持现状（含 ``` 围栏分段逻辑不变）；
// 有 @提及按段渲染——普通段 TextPrimary、AT 段品牌蓝高亮可点击（命中
// specialMentionTargets 的特殊目标仅高亮，M1）。
func (s *messageListState) bodyContent(c *ui.Context, message coremodel.Message, key string) {
	if message.ComposerDraft != nil {
		renderStructuredMessageBody(c, message.ComposerDraft)
		return
	}
	text := message.Text
	track := func(paragraph ui.Element) ui.Element { return s.messageParagraph(c, paragraph, message) }
	if len(message.Mentions) == 0 {
		if !strings.Contains(text, "```") {
			// 官方艺术字表情（雪碧图子图）渲染；未收录占位回退 Unicode/原文本。
			renderBodyWithEmojiTracked(c, text, message.URLPreviews, track)
			return
		}
		for _, segment := range splitFenceSegments(text) {
			if segment.code {
				codeCard(c, segment.lang, segment.body)
			} else if strings.TrimSpace(segment.text) != "" {
				track(ui.Text(c, segment.text).FontSize(FontBody).TextColor(pal(c).TextPrimary))
			}
		}
		return
	}
	segments := splitMentionSegments(text, message.Mentions)
	if segments == nil {
		// 正文与提及失配表示解码/持久化数据被破坏：显式 Error 后按整行
		// 原文渲染（AGENTS.md #19，不静默降级）。
		appLogger.Error("提及分段与消息文本不一致", "message_id", message.ID)
		track(ui.Text(c, messageListBody(message)).FontSize(FontBody).TextColor(pal(c).TextPrimary))
		return
	}
	ui.Row(c).Wrap().Gap(0).FillWidth().AlignItems(ui.Center).Children(func() {
		for _, segment := range segments {
			if segment.mention == nil {
				renderInlineBodyTracked(c, segment.text, message.URLPreviews, track)
				continue
			}
			// 传递提及在 Mentions 里的真实下标（段序号 ≠ 提及序号）。
			s.mentionChip(c, message, key, segment.mentionIndex, *segment.mention)
		}
	})
}

// mentionChip 渲染一个 @提及段（气泡正文，FontBody）：品牌蓝文本；表外成员
// 可点击（开/关资料卡），命中 specialMentionTargets 的特殊目标仅高亮不可
// 点卡。
func (s *messageListState) mentionChip(c *ui.Context, message coremodel.Message, key string, index int, mention coremodel.Mention) {
	s.mentionChipAt(c, message, key, index, mention, FontBody)
}

// mentionChipAt 渲染一个可点击提及段，字号由调用方决定（气泡正文 FontBody、
// 系统行 FontAux）：品牌蓝文本 + 悬停背景（透明底 HoverFill 叠加）+ 资料卡
// 锚点与命中诊断挂点。表外成员可点击（开/关资料卡），命中
// specialMentionTargets 的特殊目标仅高亮不可点卡。
func (s *messageListState) mentionChipAt(c *ui.Context, message coremodel.Message, key string, index int, mention coremodel.Mention, fontSize float32) {
	if strings.TrimSpace(mention.Text) == "" {
		// AtProperty.Content 为协议 deprecated 字段、明确可空：无可展示文本
		// 时不渲染空段（非兜底）。
		return
	}
	// 显示名按资料展示名覆盖（真机样本：消息原文 @于先生，官方显示
	// @于禹洋——消息内容持久化的是旧名，资料 display_name.zh_cn 才是权威）。
	displayText := s.mentionDisplayText(mention)
	chip := ui.ButtonBase(c).Label(displayText).Shrink(0)
	applyHoverBackground(c, chip, ui.Transparent, !specialMentionTargets[mention.UserID])
	chip.Children(func() {
		ui.Text(c, displayText).FontSize(fontSize).TextColor(pal(c).Accent)
	})
	if specialMentionTargets[mention.UserID] {
		// 特殊目标（@所有人等，显式映射表）：仅高亮，点击无动作。
		return
	}
	// 资料卡锚点：卡片打开且本段是命中段时记录本帧元素，供同帧稍后的
	// profileCardOverlay AttachTo 使用（悬停工具条同机制）。
	if s.card != nil && s.card.messageKey == key && s.card.mentionIndex == index {
		s.cardAnchor = chip
		s.cardAnchorSet = true
	}
	// 诊断/测试挂点：记录本帧芯片 bounds（指针命中测试的物理基础，
	// 真机实证无尺寸芯片 hover/点击全灭而 headless Click 直达元素）。
	s.lastMentionChipBounds = chip.Bounds()
	if chip.Clicked() {
		s.toggleProfileCard(key, index, mention)
		c.Invalidate()
	}
}

// toggleProfileCard 打开或关闭成员资料卡；打开时经 ensureProfile 异步补齐
// 缺失资料（cmd 46，控制器内防重）。
func (s *messageListState) toggleProfileCard(key string, index int, mention coremodel.Mention) {
	if s.card != nil && s.card.messageKey == key && s.card.mentionIndex == index {
		s.card = nil
		return
	}
	s.card = &openProfileCard{messageKey: key, mentionIndex: index, userID: mention.UserID}
	s.cardNote = ""
	if s.ensureProfile != nil {
		s.ensureProfile(mention.UserID)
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
	ui.Column(c).FillWidth().Radius(RadiusCodeCard).Background(pal(c).BgCodeCard).Gap(0).Children(func() {
		ui.Row(c).FillWidth().Padding(6, 10).Background(pal(c).BgCodeHeader).Children(func() {
			trackParagraph(ui.Text(c, title).FontSize(FontAux).FontWeight(600).TextColor(pal(c).TextOnCode))
		})
		ui.Column(c).FillWidth().Padding(8, 10).Gap(0).Children(func() {
			lines := strings.Split(code, "\n")
			for i, line := range lines {
				line := line
				ui.Row(c).Gap(8).Children(func() {
					trackParagraph(ui.Text(c, fmt.Sprintf("%d", i+1)).FontSize(FontCode).TextColor(pal(c).TextCodeLineNo).AlignSelf(ui.End))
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
	base := pal(c).TextOnCode
	comment := pal(c).TextCodeComment
	keyColor := pal(c).CodeKey
	trimmed := strings.TrimSpace(line)
	switch {
	case strings.HasPrefix(trimmed, "#") || strings.HasPrefix(trimmed, ";"):
		trackParagraph(ui.RichText(c, ui.Span{Text: line, Size: FontCode, Color: comment}))
	case strings.Contains(line, "="):
		idx := strings.Index(line, "=")
		trackParagraph(ui.RichText(c,
			ui.Span{Text: line[:idx], Size: FontCode, Color: keyColor},
			ui.Span{Text: line[idx:], Size: FontCode, Color: base}))
	default:
		trackParagraph(ui.RichText(c, ui.Span{Text: line, Size: FontCode, Color: base}))
	}
}

// reactionRow 使用固定高度常驻槽位，新增/撤销回应不改变消息行高。
// 图片/文件卡仍用它（迭代 014 M2：文本气泡的 pill 已内嵌 bubbleBody 尾部）。
func (s *messageListState) reactionRow(c *ui.Context, messageID string) {
	ui.Row(c).Height(reactionSlotHeight).Gap(4).PaddingX(2).AlignItems(ui.Center).Children(func() {
		for _, reaction := range s.reactions[messageID] {
			summary := reactionSummary(reaction)
			pill := ui.Row(c).Gap(4).Padding(2, 8).Radius(12).Background(pal(c).BgBubble).AlignItems(ui.Center).
				Label(reactionPillEmojiText(reaction) + " " + summary)
			pill.Children(func() {
				s.reactionPillEmoji(c, reaction)
				if summary != "" {
					ui.Text(c, summary).FontSize(FontAux).TextColor(pal(c).TextMuted).SingleLine()
				}
			})
			ui.TooltipBase(c, pill, func(tip ui.Element) {
				tip.Children(func() {
					ui.Box(c).Radius(6).Background(pal(c).HoverTip).Padding(4, 10).Children(func() {
						ui.Text(c, reactionNamesTooltip(reaction)).FontSize(FontAux).TextColor(pal(c).TextOnTip).SingleLine()
					})
				})
			})
		}
	})
}

// reactionPillEmoji 渲染 pill 首元素（M3 reactionDisplay 映射）：OK 回应为
// 官方橙色加粗艺术字 "OK"（ReactionOK 令牌）；其余协议类型命中官方雪碧图
// 时渲染表情子图（占位名反查自协议键），未收录/unicode 回退保持文本。
func (s *messageListState) reactionPillEmoji(c *ui.Context, reaction messageReaction) {
	s.reactionPillEmojiWithStyle(c, reaction, bubbleReactionPillStyle(c))
}

// reactionPillEmojiWithStyle 渲染 pill 首元素：命中官方雪碧图时按样式尺寸
// 绘制子图（气泡 16 DIP / 卡片 18 DIP）；OK 艺术字与未收录键文本回退不变。
func (s *messageListState) reactionPillEmojiWithStyle(c *ui.Context, reaction messageReaction, style reactionPillStyle) {
	if src := reactionPillEmojiSource(reaction); src != nil {
		size := style.emojiSize
		if size <= 0 {
			size = 16
		}
		ui.Image(c, src).Fit(ui.Contain).Size(size, size)
		return
	}
	ui.Text(c, reactionPillEmojiText(reaction)).FontSize(FontAux).
		FontWeight(reactionPillEmojiWeight(reaction)).
		TextColor(reactionPillEmojiColor(c, reaction))
}

// reactionPillEmojiSource 返回回应 pill 首元素的官方雪碧子图：仅非 OK 且
// 占位名命中雪碧图坐标时返回（OK 特例保持橙色艺术字，见 reactionPillEmoji）；
// 未知协议键/unicode 回退返回 nil（调用方渲染文本，不伪造表情）。
func reactionPillEmojiSource(reaction messageReaction) ui.ImageSource {
	if reaction.reactionType == "OK" {
		return nil
	}
	return emojiSpriteSource(reaction.emoji)
}

// reactionPillEmojiText pill 首元素文本：OK 艺术字或 unicode 回退。
func reactionPillEmojiText(reaction messageReaction) string {
	if reaction.reactionType == "OK" {
		return "OK"
	}
	return reaction.emoji
}

// reactionPillEmojiWeight OK 艺术字加粗。
func reactionPillEmojiWeight(reaction messageReaction) int {
	if reaction.reactionType == "OK" {
		return 700
	}
	return 400
}

// reactionPillEmojiColor OK 艺术字橙色（ReactionOK），其余默认正文色。
func reactionPillEmojiColor(c *ui.Context, reaction messageReaction) ui.Color {
	if reaction.reactionType == "OK" {
		return pal(c).ReactionOK
	}
	return pal(c).TextPrimary
}

// reactionPillInline 内嵌在文本气泡尾部的回应 pill（迭代 014 M2，官方形态）：
// 气泡背景之上、自身浅色底（BgDetail，相对气泡底的浅档；官方取样待校准）、
// 圆角。无回应时不渲染（气泡高度自然增长，虚拟列表按实测行高）。
func (s *messageListState) reactionPillInline(c *ui.Context, messageID string) {
	s.reactionPillRow(c, messageID, 6, 0, 0, 0)
}

// reactionPillStyle 描述一条消息回应 pill 行的可调样式：气泡默认样式与
// 卡片实测样式共用同一渲染器（2026-12-30 官方卡片截图精修）。
type reactionPillStyle struct {
	background    ui.Color
	textColor     ui.Color
	dividerColor  ui.Color
	emojiSize     float32
	paddingY      float32
	paddingX      float32
	innerGap      float32
	rowGap        float32
	wrap          bool
	showDivider   bool
	dividerHeight float32
	dividerWidth  float32
	minHeight     float32
}

// bubbleReactionPillStyle 文本气泡/图片/文件卡的既有回应 pill 样式（iter-014
// 形态，官方卡片样式另行传入 cardReactionPillStyle）。
func bubbleReactionPillStyle(c *ui.Context) reactionPillStyle {
	return reactionPillStyle{
		background: pal(c).BgDetail, textColor: pal(c).TextMuted,
		emojiSize: 16, paddingY: 2, paddingX: 8, innerGap: 4, rowGap: 4,
	}
}

// reactionPillRow 渲染消息回应 pill 行；padding 顺序同 ui.Padding
// （top, right, bottom, left）。无回应时不渲染任何元素（不占行高）。
func (s *messageListState) reactionPillRow(c *ui.Context, messageID string, padding ...float32) {
	s.reactionPillRowWithStyle(c, messageID, bubbleReactionPillStyle(c), padding...)
}

// reactionPillRowWithStyle 按给定样式渲染回应 pill 行（文本气泡与卡片消息
// 共用雪碧图渲染；卡片在卡体内部底部调用，2026-12-30 官方卡片截图精修）。
func (s *messageListState) reactionPillRowWithStyle(c *ui.Context, messageID string, style reactionPillStyle, padding ...float32) {
	reactions := s.reactions[messageID]
	if len(reactions) == 0 {
		return
	}
	row := ui.Row(c).Gap(style.rowGap).AlignItems(ui.Center)
	if style.wrap {
		row = row.Wrap()
	}
	if len(padding) > 0 {
		row = row.Padding(padding...)
	}
	row.Children(func() {
		for _, reaction := range reactions {
			summary := reactionSummary(reaction)
			pill := ui.Row(c).Gap(style.innerGap).Padding(style.paddingY, style.paddingX).Radius(12).
				Background(style.background).AlignItems(ui.Center).
				Label(reactionPillEmojiText(reaction) + " " + summary)
			if style.minHeight > 0 {
				pill = pill.MinHeight(style.minHeight)
			}
			pill.Children(func() {
				s.reactionPillEmojiWithStyle(c, reaction, style)
				if style.showDivider {
					ui.Box(c).Width(style.dividerWidth).Height(style.dividerHeight).
						Background(style.dividerColor).Shrink(0)
				}
				if summary != "" {
					ui.Text(c, summary).FontSize(FontAux).TextColor(style.textColor).SingleLine()
				}
			})
			ui.TooltipBase(c, pill, func(tip ui.Element) {
				tip.Children(func() {
					ui.Box(c).Radius(6).Background(pal(c).HoverTip).Padding(4, 10).Children(func() {
						ui.Text(c, reactionNamesTooltip(reaction)).FontSize(FontAux).TextColor(pal(c).TextOnTip).SingleLine()
					})
				})
			})
		}
	})
}

// imageCardTextPlaceholder 与 wire 层 IMAGE 占位文案一致（internal/proto
// 未导出，UI 层锚定同一字面量）：decodeMessageText 对 IMAGE 恒写"[图片]"，
// 合卡判定不得把它当复合文字区重复渲染。
const imageCardTextPlaceholder = "[图片]"

// imageCardCaption 图片+文字复合消息的文字区派生（iter-009 N-7，AC-18；
// spec §6）：IMAGE 消息携带真实文字 content（去空白非空且非"[图片]"wire
// 占位）时返回该文字（渲染在图片区下方同一气泡容器）；纯图片或非图片
// 消息返回空，不追加文字区。纯函数，UT 锚定。
func imageCardCaption(message coremodel.Message) string {
	if message.Kind != coremodel.MessageKindImage {
		return ""
	}
	text := strings.TrimSpace(message.Text)
	if text == "" || text == imageCardTextPlaceholder {
		return ""
	}
	return text
}

// imageCard 渲染图片圆角卡：复用媒体缓存；自己消息容器 #1B3B7C（品牌蓝系）。
// 卡片取图片展示宽度 300 + 内缩 8 的定宽，保证媒体按钮几何确定，供
// 懒加载视口判定使用。N-7（AC-18）：图片+文字复合消息在同一容器渲染——
// 文字区在图片区下方、共用气泡底色；纯图片不追加文字区。
func (s *messageListState) imageCard(c *ui.Context, message coremodel.Message, self bool) ui.Element {
	if s.threadPlain {
		return ui.Column(c).Width(imageDisplayWidth).Label("平铺图片").Children(func() {
			if s.Media != nil {
				s.Media.imageRow(c, message, s.Media.row(message))
				if caption := imageCardCaption(message); caption != "" {
					s.messageParagraph(c, ui.Text(c, caption).FontSize(FontBody).TextColor(pal(c).TextPrimary), message)
				}
				return
			}
			s.messageParagraph(c, ui.Text(c, messageListBody(message)).FontSize(FontBody).TextColor(pal(c).TextPrimary), message)
		})
	}
	// 图片卡气泡宽=紧凑卡宽+padding（官方紧凑卡 181，气泡只留 4px 边距），
	// 原 Width(308) 会在图片右侧露出气泡底色灰条（用户复验根因）。
	return ui.Column(c).Width(imageDisplayWidth + 8).Radius(RadiusRow).Padding(4).Background(bubbleBackground(c, self, message)).Children(func() {
		if s.Media != nil {
			s.Media.imageRow(c, message, s.Media.row(message))
			if caption := imageCardCaption(message); caption != "" {
				s.messageParagraph(c, ui.Text(c, caption).FontSize(FontBody).TextColor(pal(c).TextPrimary), message)
			}
			return
		}
		s.messageParagraph(c, ui.Text(c, messageListBody(message)).FontSize(FontBody).TextColor(pal(c).TextPrimary), message)
	})
}

// fileCardName 文件卡文件名派生（#14）：有名去首尾空白，无名回退
// "未命名文件"（纯函数，UT 锚定）。
func fileCardName(message coremodel.Message) string {
	if name := strings.TrimSpace(message.FileName); name != "" {
		return name
	}
	return "未命名文件"
}

// fileCardHint 文件卡副行文案派生（#14，AC-11）：默认官方"点击查看"
// （accent 形态，AccentHover 色）；媒体处理中/保存失败/保存结果即时回显
// 在同一副行（非 accent 形态）。纯函数，UT 锚定。
func fileCardHint(loading bool, err error, saved string) (string, bool) {
	switch {
	case loading:
		return "处理中…", false
	case err != nil:
		return "保存失败，可重试", false
	case saved != "":
		return saved, false
	}
	return "点击查看", true
}

// fileCard 渲染文件附件卡（iter-009 #14，AC-11；spec §6）：整卡可点复用
// 媒体预览管线（未加载点击触发下载、已加载/有缓存打开既有预览浮层），
// 文档页图标 + 文件名 + "点击查看"副行（无大小）+ 右侧云上传/文件夹双
// 图标；自己发送的卡左下绿色圆圈勾（判据同预览勾）。定宽 320，文件名
// 超长省略。
func (s *messageListState) fileCard(c *ui.Context, message coremodel.Message, self bool) ui.Element {
	var row *mediaRowState
	loading, saved := false, ""
	var loadErr error
	if s.Media != nil {
		row = s.Media.row(message)
		row.mu.Lock()
		loading, loadErr, saved = row.loading, row.err, row.message
		row.mu.Unlock()
	}
	hintText, hintAccent := fileCardHint(loading, loadErr, saved)
	card := ui.ButtonBase(c).Width(320).Padding(10).Radius(RadiusRow).Background(pal(c).BgFileCard).AlignItems(ui.Center)
	card.Children(func() {
		ui.Column(c).FillWidth().Gap(4).Children(func() {
			ui.Row(c).FillWidth().Gap(10).AlignItems(ui.Center).Children(func() {
				ui.Icon(c, IconFileDoc).FontSize(24).TextColor(pal(c).TextPrimary)
				ui.Column(c).Gap(2).Children(func() {
					s.messageParagraph(c, ui.Text(c, fileCardName(message)).FontSize(FontBody).TextColor(pal(c).TextPrimary).SingleLine(), message)
					hintColor := pal(c).AccentHover
					if !hintAccent {
						hintColor = pal(c).TextMuted
					}
					if loadErr != nil {
						hintColor = pal(c).Danger
					}
					s.messageParagraph(c, ui.Text(c, hintText).FontSize(FontAux).TextColor(hintColor).SingleLine(), message)
				})
				ui.Spacer(c)
				if s.Media != nil {
					s.Media.fileActions(c, message, row)
				}
			})
			if self {
				ui.Row(c).PaddingX(2).Children(func() {
					// 卡内勾两态（iter-010）：判据同详情行（selfReadUnread），
					// 未读灰单勾占位、已读绿圈勾。
					icon, color := s.selfCheckGlyph(c, message)
					ui.Icon(c, icon).FontSize(14).TextColor(color)
				})
			}
		})
	})
	if s.Media != nil && card.Clicked() {
		row.mu.Lock()
		loaded, entry := row.loaded, row.entry
		row.mu.Unlock()
		switch {
		case loading:
			// 下载/保存进行中：不重复触发、不开预览。
		case !loaded && loadErr != nil:
			s.Media.load(c, message, row)
		case loaded:
			s.Media.openPreview(c, entry)
		default:
			// 未加载：点击卡片触发下载（官方"点击查看"）。
			s.Media.load(c, message, row)
		}
	}
	return card
}

// messageFilePreviewText FILE 消息的"[文件]"占位派生（N-2，AC-8）：文件名
// 可得时 "[文件]"+文件名（无空格、无大小，与官方列表预览一致），否则回退
// "[文件]"。优先模型 FileName；缺失时回提 wire 解码文本（"[文件]"+名字
// 形式）中的名字——列表预览与消息体占位共用 wire 的同一解析。
func messageFilePreviewText(message coremodel.Message) string {
	if name := strings.TrimSpace(message.FileName); name != "" {
		return "[文件]" + name
	}
	if name := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(message.Text), "[文件]")); name != "" {
		return "[文件]" + name
	}
	return "[文件]"
}

func messageListSender(message coremodel.Message) string {
	if name := strings.TrimSpace(message.SenderName); name != "" {
		return name
	}
	return strings.TrimSpace(message.SenderID)
}

// senderDisplayName 按 M3 官方格式派生发送者展示名：别名非空且不等于名字时
// 显示"名字（别名）"（全角括号）；别名空或同名仅显示名字。
func senderDisplayName(name, alias string) string {
	if name != "" && alias != "" && alias != name {
		return name + "（" + alias + "）"
	}
	return name
}

// aliasOf 返回发送者资料别名；未注入别名钩子或无别名返回空串。
func (s *messageListState) aliasOf(senderID string) string {
	if s.senderAlias == nil || senderID == "" {
		return ""
	}
	return strings.TrimSpace(s.senderAlias(senderID))
}

// mentionDisplayText 返回 @提及的展示文本：资料展示名可得时替换旧名，
// 保留原 "@" 前缀；资料未解析保持原文。
func (s *messageListState) mentionDisplayText(mention coremodel.Mention) string {
	display := mention.Text
	if preferred := s.preferredNameOf(mention.UserID); preferred != "" {
		if strings.HasPrefix(display, "@") {
			return "@" + preferred
		}
		return preferred
	}
	return display
}

// displayBody 返回消息正文的可访问性/引用摘要展示文本：@提及段替换为
// 资料展示名（与气泡视觉一致），其余沿用 messageListBody。
func (s *messageListState) displayBody(message coremodel.Message) string {
	body := messageListBody(message)
	if len(message.Mentions) == 0 || message.Text == "" {
		return body
	}
	segments := splitMentionSegments(message.Text, message.Mentions)
	if segments == nil {
		return body
	}
	var b strings.Builder
	for _, segment := range segments {
		if segment.mention == nil {
			b.WriteString(segment.text)
			continue
		}
		b.WriteString(s.mentionDisplayText(*segment.mention))
	}
	if out := strings.TrimSpace(b.String()); out != "" {
		return out
	}
	return body
}

// preferredNameOf 返回资料展示名（localizedName 优先）；未注入或未解析返回空。
func (s *messageListState) preferredNameOf(userID string) string {
	if s.preferredName == nil || userID == "" {
		return ""
	}
	return strings.TrimSpace(s.preferredName(userID))
}

// senderName 别名/资料显示名感知的发送者展示名（M3）。
func (s *messageListState) senderName(message coremodel.Message) string {
	name := messageListSender(message)
	if preferred := s.preferredNameOf(message.SenderID); preferred != "" {
		name = preferred
	}
	return senderDisplayName(name, s.aliasOf(message.SenderID))
}

// labelFor 别名感知的无障碍行标签。
func (s *messageListState) labelFor(message coremodel.Message) string {
	body := s.displayBody(message)
	if sender := s.senderName(message); sender != "" {
		return sender + ": " + body
	}
	return body
}

// mentionSegment 是正文里的普通文本段或 @提及段（迭代 014 M1）。
// mentionIndex 是提及在 message.Mentions 里的下标（文本段为 -1）。
type mentionSegment struct {
	text         string
	mention      *coremodel.Mention
	mentionIndex int
}

// splitMentionSegments 按 Mentions 顺序把消息正文拆为普通段与 AT 段：解码
// 层的段拼接即 Text 本身，因此按序扫描必然匹配；提及文本失配（数据被破坏）
// 返回 nil，由调用方显式暴露错误，不静默降级。
func splitMentionSegments(text string, mentions []coremodel.Mention) []mentionSegment {
	segments := make([]mentionSegment, 0, len(mentions)*2+1)
	cursor := 0
	for i := range mentions {
		mention := mentions[i]
		if mention.Text == "" {
			// Content 缺省的提及无可展示文本，跳过定位（协议可空）。
			continue
		}
		idx := strings.Index(text[cursor:], mention.Text)
		if idx < 0 {
			return nil
		}
		at := cursor + idx
		if at > cursor {
			segments = append(segments, mentionSegment{text: text[cursor:at], mentionIndex: -1})
		}
		copied := mention
		segments = append(segments, mentionSegment{text: mention.Text, mention: &copied, mentionIndex: i})
		cursor = at + len(mention.Text)
	}
	if cursor < len(text) {
		segments = append(segments, mentionSegment{text: text[cursor:], mentionIndex: -1})
	}
	return segments
}

func messageListBody(message coremodel.Message) string {
	if messageIsRecall(message) {
		return "撤回了一条消息"
	}
	switch message.Kind {
	case coremodel.MessageKindImage:
		return "[图片]"
	case coremodel.MessageKindFile:
		return messageFilePreviewText(message)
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
		// 表情占位渲染（迭代 023）：飞书 TEXT 消息中表情以 [笑哭] 等占位
		// 文本表示，替换为 Unicode emoji 字符显示；未收录占位保留原文本。
		return replaceEmojiPlaceholders(text)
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
