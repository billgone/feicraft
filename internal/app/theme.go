package app

import (
	"github.com/egoist/mygo/ui"
)

// 本文件是设计令牌唯一实现层（iter-006 建立，iter-008 UI 色系品牌化）。
// 每个常量的值与注释来源必须与 docs/spec/ui.md 保持一致：修改任何令牌必须
// 先改 spec 表并注明依据（实测/推断/用户补充截图/品牌化裁定），再同步
// theme_anchor_test.go。令牌按语义命名，值为深色主题现状；明/暗双主题
// 切换（T-B）沿用同名令牌换值实现。

// 颜色令牌（spec §1，iter-006 官方飞书 Windows 7.65.x 深色主题实测渲染值；
// iter-008 起按品牌标识色系（branding/feicraft-mark.svg：蓝渐变 #3370FF→
// #4B8BFF、橙 #FFB020、靛紫 #4B32D9、浅底 #F2F5FA）做仅色彩层的品牌化：
// 深色底色族层级保持官方不变，激活行/自己气泡收敛到品牌蓝色相，徽标/
// 警示/未读强调改品牌橙，靛紫进作者色板作点缀。带"推断"标注的为近似
// 值，待补截图校准；逐令牌旧值→新值映射见
// docs/design/iter-008-brand-logo-and-icons.md §8（值变更须先改 spec 表）。
const (
	ColorBgNav         = "#28313A" // 导航列背景（实测）
	ColorBgNavSearch   = "#21272F" // 导航搜索框填充（实测）
	ColorBgNavActive   = "#40577A" // 导航激活行（品牌蓝 216° 蓝灰；旧实测 #535B62）
	ColorBgRail        = "#1C1F21" // 图标栏背景（实测）
	ColorBgList        = "#151515" // 会话列表背景（实测）
	ColorBgDetail      = "#151515" // 详情区/消息区背景（实测）
	ColorBgSelected    = "#202C44" // 列表选中行 / 图标栏激活药丸（实测，≈叠 12-15% 品牌蓝）
	ColorBgBubble      = "#262626" // 他人消息气泡 / 引用卡（实测）
	ColorBgBubbleSelf  = "#1B3B7C" // 自己消息气泡与图片消息容器（品牌蓝 218° 系；旧实测 #133063）
	ColorBgComposer    = "#1A1A1A" // 输入条 / 悬停工具条药丸（实测）
	ColorBgFileCard    = "#292929" // 文件附件卡（实测）
	ColorBgCodeCard    = "#FFFFFF" // 代码块卡片背景（实测）
	ColorBgCodeHeader  = "#F2F5FA" // 代码卡头栏（品牌浅底；旧 #F0F2F5）
	ColorTextPrimary   = "#EBEBEB" // 气泡正文与标题（实测）
	ColorTextSecondary = "#B2B5B9" // 图标默认色、次级文字（目测近似）
	ColorTextMuted     = "#757575" // 预览、时间、辅助说明（文件时间戳实测）
	ColorTextOnCode    = "#24292F" // 代码卡内正文（白底深字，目测）

	// 代码卡内辅助色（iter-008 自 message_list.go 散落硬编码收编）。
	ColorTextCodeLineNo  = "#A6ACB5" // 行号（值不变）
	ColorTextCodeComment = "#8A9099" // 注释灰（值不变）
	ColorCodeKey         = "#2B5FD9" // 高亮键色（品牌蓝色相、白底对比 5.6:1；旧 #1C5EA8）

	ColorAccent         = "#3370FF" // 品牌主色：激活文字、链接、发送激活态、主按钮/焦点
	ColorAccentHover    = "#4B8BFF" // 主色悬停态（品牌渐变亮端 WingBlueStart）
	ColorTextOnEmphasis = "#1C1F21" // 橙色强调底（未读/@我徽标）上的深墨文字
	ColorBadgeBot       = "#FFB020" // "机器人"徽标描边+文字（品牌橙；旧黄 #D8A516）
	ColorDanger         = "#FFB020" // 未读/@我徽标底、警示高亮（品牌橙强调；旧红 #F54A45）
	ColorReadCheck      = "#1FA18F" // 已读单勾（实测，官方语义青绿保持）
	ColorSendIdle       = "#525252" // 空输入发送纸飞机（实测）

	// 消息悬停覆盖层（官方截图主色统计实测；iter-008 自 hover_actions.go 收编）。
	ColorHoverBar     = "#1C1C1C" // 工具条底
	ColorHoverLine    = "#2E2E2E" // 工具条边框
	ColorHoverDivider = "#101010" // 格间分隔线（深于条底，避开图标混色）
	ColorHoverTip     = "#3A3A3C" // 精确时间 tooltip 底（官方深色小气泡）
)

// avatarPalette 头像/作者底色板（spec §1.2 AvatarPalette，nav.go avatarColor
// 按名字散列取色）。iter-008 以品牌靛紫 #4B32D9 替换 #B05FC4 作"作者色/
// 特殊标记"点缀，其余七色保持多用户区分度。
var avatarPalette = []string{"#3370FF", "#00B96B", "#D07A2A", "#ED6A45", "#4B32D9", "#2AA5BF", "#9C6BFF", "#6B8A2A"}

// 版式令牌（spec §2，UIA 树实测 bounds）。iter-007 起窗口标题栏由 Windows
// 原生提供，自绘标题栏行与按钮热区令牌（原 标题栏高 28 / 按钮热区 34×26）
// 随 R4 删除。
const (
	WindowMinWidth    = 960 // 窗口最小宽
	NavWidth          = 195 // 导航列宽
	NavDividerWidth   = 4   // 导航列与消息栏之间的可拖分隔宽
	RailWidth         = 53  // 图标栏宽
	ChatListWidth     = 375 // 会话列表宽
	NavAvatarSize     = 32  // 导航头像（圆角方 8）
	NavNewButtonSize  = 24  // 新建按钮
	NavSearchHeight   = 32  // 导航搜索框高
	NavSearchWidth    = 179 // 导航搜索框占宽
	NavItemHeight     = 32  // 标签项高
	NavItemStride     = 36  // 标签项节距
	RailIconSize      = 24  // 图标栏图标
	RailPillSize      = 40  // 图标栏激活药丸（圆角 10）
	ChatRowStride     = 68  // 会话行节距（含间距）
	ChatAvatarSize    = 40  // 列表头像（圆）
	DetailAvatarSize  = 32  // 详情头像（圆）
	AccountAvatarSize = 26  // 底部账号栏头像（圆）
	BubbleInset       = 96  // 气泡最大宽 = 详情区宽 − 96
)

// 圆角令牌（spec §2）。
const (
	RadiusBubble       = 10 // 气泡
	RadiusRow          = 8  // 列表选中行 / 图片卡
	RadiusCard         = 8  // 卡片
	RadiusComposer     = 10 // composer
	RadiusCodeCard     = 10 // 代码卡
	RadiusAvatarSquare = 8  // 方形头像
	RadiusPill         = 10 // 图标栏激活药丸
)

// composer 尺寸（spec §2）。
const (
	ComposerHeight = 56 // 输入条高
	ComposerInset  = 16 // 距详情区边缘内缩
)

// 字号令牌（spec §3）。
const (
	FontBody            float32 = 14 // 正文
	FontListTitle       float32 = 15 // 列表标题
	FontListTitleUnread float32 = 16 // 列表标题未读加粗高亮档
	FontDetailTitle     float32 = 16 // 详情标题
	FontAux             float32 = 12 // 辅助/时间/日期分隔
	FontTabs            float32 = 13 // 模块 tabs
	FontCode            float32 = 13 // 代码
)

// feishuTheme 构建官方深色主题的 MyGo 主题：以 DarkTheme 为基底，用实测
// 令牌覆盖背景、表面、文字与强调色。浅色主题只预留令牌结构（spec §1.3），
// 本轮不实现切换。
func feishuTheme() *ui.Theme {
	t := ui.DarkTheme()
	t.Background = ui.Hex(ColorBgDetail)
	t.Surface = ui.Hex(ColorBgComposer)
	t.SurfaceHover = hoverWhite()
	t.SurfacePressed = hoverWhite()
	t.Border = ui.Hex(ColorBgComposer)
	t.Text = ui.Hex(ColorTextPrimary)
	t.TextMuted = ui.Hex(ColorTextMuted)
	t.Accent = ui.Hex(ColorAccent)
	t.AccentHover = ui.Hex(ColorAccentHover)
	t.AccentPressed = ui.Hex(ColorAccent)
	t.InactiveAccent = ui.Hex(ColorBgSelected)
	t.Danger = ui.Hex(ColorDanger)
	t.DisableAutoDimming = true
	return t
}

// hoverWhite 是悬停态近似色 rgba(255,255,255,0.08)（推断，官方未截图）。
func hoverWhite() ui.Color { return ui.RGBA(255, 255, 255, 0.08) }

// tokenColor 把十六进制令牌转为 MyGo 颜色；令牌均为编译期常量字面量。
func tokenColor(hex string) ui.Color { return ui.Hex(hex) }
