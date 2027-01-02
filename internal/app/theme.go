package app

import (
	"github.com/egoist/mygo/ui"
)

// 本文件是设计令牌唯一实现层（iter-006 建立，iter-008 UI 色系品牌化 +
// T-B 双主题 + §10 官方深色第四主题 + §11 官方浅色第五主题）。
// 每个常量的值与注释来源必须与 docs/spec/ui.md 保持一致：修改任何令牌必须
// 先改 spec 表并注明依据（实测/推断/用户补充截图/品牌化裁定），再同步
// theme_anchor_test.go。令牌按语义命名：无前缀常量为深色（暗列）值，
// ColorLight* 前缀为明色（明列）值，ColorOfficial* 前缀为官方深色列值（仅
// 列与暗表不同的令牌，官方复刻旧值），ColorOfficialLight* 前缀为官方浅色
// 列独立值（仅列与明表不同的令牌，官方深色表推导，§11 推断设计）；同值族
// 各表共用同一常量。运行时组件经 pal(c) 取 palette 令牌组（暗/明/官方深
// 色/官方浅色四选一），不直接引用常量。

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
	ColorBgRail        = "#1C1F21" // 分组面板背景（实测；iter-017 起语义随图标栏移除改为分组面板，值不变）
	ColorBgList        = "#151515" // 会话列表背景（实测）
	ColorBgDetail      = "#151515" // 详情区/消息区背景（实测）
	ColorBgSelected    = "#202C44" // 列表选中行（实测，≈叠 12-15% 品牌蓝）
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

	ColorAccent          = "#3370FF" // 品牌主色：激活文字、链接、发送激活态、主按钮/焦点
	ColorAccentHover     = "#4B8BFF" // 主色悬停态（品牌渐变亮端 WingBlueStart）
	ColorTextOnEmphasis  = "#1C1F21" // 橙色强调底（未读/@我徽标）上的深墨文字
	ColorBadgeBot        = "#FFB020" // "机器人"徽标描边+文字（品牌橙；旧黄 #D8A516）
	ColorDanger          = "#FFB020" // 未读/@我徽标底、警示高亮（品牌橙强调；旧红 #F54A45）
	ColorReadCheck       = "#1FA18F" // 已读单勾（实测，官方语义青绿保持）
	ColorReadCheckUnread = "#757575" // 未读单勾占位（iter-010：复用实测静音灰值族，推断占位待官方校准）
	ColorSendIdle        = "#525252" // 空输入发送纸飞机（实测）

	// iter-009 M4 新增页签彩色小图标令牌（spec §1.2 TabFile/TabCloud，双主题
	// 同值族：非文字图形件同 ReadCheck 处理；黄暂复用品牌橙值、蓝取品牌主色
	// 同族，随官方取样校准——推断，官方黄文件夹/蓝云目测）。
	ColorTabFile  = "#FFB020" // 详情页签"文件"黄色文件夹小图标
	ColorTabCloud = "#3370FF" // 详情页签"云文档"蓝色云朵小图标（品牌主色同族）

	// 迭代 014 M3/M1：OK 回应橙色与成员资料卡底色。官方对 OK 回应渲染为橙
	// 色艺术字（近品牌橙）；明色主题文字用深橙保证对比度，官方浅色表按
	// "色相不换相"裁定回落官方黄橙族。资料卡底色为消息区之上的浮层卡：
	// 暗/官方深取条底同族深灰，明/官方浅取白卡。
	ColorReactionOK              = "#FFB020" // OK 回应橙色艺术字（暗/官方深）
	ColorLightReactionOK         = "#B25E00" // OK 回应橙色（明色深橙，对白 4.67:1）
	ColorOfficialLightReactionOK = "#D8A516" // OK 回应橙色（官方浅色，官方黄橙族）
	ColorBgProfileCard           = "#1F1F1F" // 成员资料卡底（暗/官方深，浮层深灰卡）
	ColorLightBgProfileCard      = "#FFFFFF" // 成员资料卡底（明/官方浅，白卡）

	// 分组面板选中态令牌（iter-017，需求 R7/设计 §5）：官方深色两值为 225%
	// DPI 官方截图实测（药丸底 #25344D、前景 #4C88FF）；品牌暗表与官方深色
	// 表共用同值常量；明/官方浅两档无官方截图，按既有推导惯例给出（明取
	// BgSelected 同款品牌蓝浅叠色 + 品牌主色，官方浅取选中行同族 tint + 品牌
	// 蓝深档），真机明色截图后校准（F-4 遗留项）。
	ColorGroupSelectedBg              = "#25344D" // 分组面板选中药丸底（暗/官方深，实测）
	ColorGroupSelectedFg              = "#4C88FF" // 分组面板选中图标/文字/计数（暗/官方深，实测）
	ColorLightGroupSelectedBg         = "#D4E4FF" // 分组面板选中药丸底（明，=BgSelected 同款浅叠色）
	ColorLightGroupSelectedFg         = "#3370FF" // 分组面板选中前景（明，品牌主色）
	ColorOfficialLightGroupSelectedBg = "#E3EDFC" // 分组面板选中药丸底（官方浅，=选中行同族 tint）
	ColorOfficialLightGroupSelectedFg = "#2D7AFF" // 分组面板选中前景（官方浅，品牌蓝深档）

	// 通讯录工作台令牌（iter-019，官方 contacts.asar CSS + 用户截图）。
	ColorContactsNav             = "#262626" // 通讯录导航底（暗/官方深）
	ColorContactsContent         = "#1A1A1A" // 通讯录内容底（暗/官方深）
	ColorContactsPrimary         = "#4C88FF" // 通讯录主色（暗/官方深）
	ColorContactsDepartment      = "#5E68E8" // 部门图标紫（暗/官方深）
	ColorContactsBorder          = "#2E2E2E" // 通讯录分隔线（暗/官方深）
	ColorLightContactsNav        = "#F5F6F7" // 通讯录导航底（明/官方浅）
	ColorLightContactsContent    = "#FFFFFF" // 通讯录内容底（明/官方浅）
	ColorLightContactsPrimary    = "#1456F0" // 通讯录主色（明/官方浅）
	ColorLightContactsDepartment = "#5B65F5" // 部门图标紫（明/官方浅）
	ColorLightContactsBorder     = "#E5E7EB" // 通讯录分隔线（明/官方浅）

	// 消息悬停覆盖层（官方截图主色统计实测；iter-008 自 hover_actions.go 收编）。
	ColorHoverBar     = "#1C1C1C" // 工具条底
	ColorHoverLine    = "#2E2E2E" // 工具条边框
	ColorHoverDivider = "#101010" // 格间分隔线（深于条底，避开图标混色）
	ColorHoverTip     = "#3A3A3C" // 精确时间 tooltip 底（官方深色小气泡，双主题同值）

	// iter-039 选择浮动工具条（官方 AI 划词工具栏复刻；证据
	// docs/research/iter-039-selection-toolbar-rea.md §E：条底=官方浮层底
	// --bg-float（暗 #292929/明 #FFFFFF），边框=--line-border-card（暗
	// rgba(235,235,235,.15)/明 #DEE0E3）；选区高亮=官方 KnowledgeAITextPicker
	// 页 ::selection（暗 rgba(112,160,255,.3)/明 rgba(36,91,219,.3)）。
	// 条目文字/图标复用 TextPrimary/TextSecondary（官方 --text-title/--icon-n1
	// 的既有对应），悬停复用 HoverFill（官方 --fill-hover 同族）。
	ColorSelBarBg          = "#292929"
	ColorLightSelBarBg     = "#FFFFFF"
	ColorSelBarLine        = "#3D3D3D" // rgba(235,235,235,.15) 叠在 #292929 上的等效不透明近似
	ColorLightSelBarLine   = "#DEE0E3"
	ColorSelHighlight      = "#70A0FF4D" // rgba(112,160,255,.3)
	ColorLightSelHighlight = "#245BDB4D" // rgba(36,91,219,.3)

	// iter-044 官方消息菜单（UD ud__menu-normal / message-menu）。
	ColorMenuBg            = "#292929"
	ColorLightMenuBg       = "#FFFFFF"
	ColorMenuLine          = "#3D3D3D" // rgba(235,235,235,.15) 叠 #292929 的等效不透明近似
	ColorLightMenuLine     = "#DEE0E3"
	ColorMenuIcon          = "#A6A6A6"
	ColorLightMenuIcon     = "#646A73"
	ColorMenuHover         = "#383838"
	ColorLightMenuHover    = "#EBECEF"
	ColorMenuDisabled      = "#5F5F5F"
	ColorLightMenuDisabled = "#BBBFC4"
	ColorMenuDivider       = "#3D3D3D"
	ColorLightMenuDivider  = "#E5E7EB"

	// iter-044 Pin 面板与置顶横幅。暗色值来自用户官方截图（240 DPI，
	// K=2.5）；浅色底/边框沿用官方 UD 浮层与卡片边框 token。
	ColorPinPanelBg       = "#121212"
	ColorLightPinPanelBg  = "#FFFFFF"
	ColorPinCardBg        = "#292929"
	ColorLightPinCardBg   = "#FFFFFF"
	ColorPinCardLine      = "#464646"
	ColorLightPinCardLine = "#DEE0E3"
	ColorStickyBg         = "#292929"
	ColorLightStickyBg    = "#F7F8FA"
	// 回到原文的 3 秒黄色淡出：暗色取官方截图的定位黄底；明色取官方
	// main-window CSS 的 yellow-highlight keyframe 基色 rgba(252,249,220,.8)。
	ColorMessageHighlight      = "#473409"
	ColorLightMessageHighlight = "#FCF9DC"

	// iter-015 整体缩放挡位指示器（官方真机截图实测 + 官方 theme.css --bg-tips
	// token）：深色系 #505050（暗色实测 rgb(80,80,80)），浅色系 #1F2329
	// （官方浅色 --bg-tips rgb(31,35,41)）；文本纯白双主题同值。
	ColorBgZoomToast      = "#505050" // 缩放指示底（暗/官方深）
	ColorLightBgZoomToast = "#1F2329" // 缩放指示底（明/官方浅）
	ColorTextOnZoomToast  = "#FFFFFF" // 缩放指示文本（各主题同值）

	// iter-008 T-B 新增暗色令牌（值=既有现状语义的收编/拆分，spec §1.2）。
	ColorDangerText     = "#FFB020" // 橙系作为文字时（警示文字；暗=品牌橙，明=深橙见 ColorLightDangerText）
	ColorTextOnTip      = "#EBEBEB" // tooltip 深气泡上的浅字（双主题同值）
	ColorLightTextOnTip = "#EBEBEB" // 明列同值（spec §1.2 TextOnTip"同左"）

	// 官方深色令牌（spec §1 官方深色列，iter-008 §10 第四主题）：T-A 品牌化
	// 之前的原飞书复刻深色色系保留。仅列出与品牌暗表不同的 10 个令牌 +
	// TextOnEmphasis 推导值；其余官方值与暗表常量共用（未品牌化的官方实测
	// 中性令牌，见 officialPalette）。旧值依据 = 设计 §8.2 旧值列；无旧值的
	// 新增语义令牌按官方复刻原则推导（依据逐条见设计 §10.3）。
	ColorOfficialBgNavActive    = "#535B62" // 导航激活行（官方实测旧值）
	ColorOfficialBgBubbleSelf   = "#133063" // 自己消息气泡（官方实测旧值）
	ColorOfficialBgCodeHeader   = "#F0F2F5" // 代码卡头栏（官方实测旧值）
	ColorOfficialAccentHover    = "#3370FF" // 主色悬停（官方旧=与 Accent 同值）
	ColorOfficialBadgeBot       = "#D8A516" // "机器人"徽标描边+文字（官方实测旧黄）
	ColorOfficialDanger         = "#F54A45" // 未读/@我徽标底（官方实测旧红）
	ColorOfficialDangerText     = "#F54A45" // 警示文字（官方旧红作文字，对详情底 5.2:1）
	ColorOfficialTextOnEmphasis = "#FFFFFF" // 徽标底上的文字（官方旧=硬编码白）
	ColorOfficialCodeKey        = "#1C5EA8" // 代码卡高亮键色（官方实测旧值）
	ColorOfficialTabFile        = "#D8A516" // 页签"文件"黄小图标（官方系黄，同旧徽标黄）

	// 官方浅色令牌（spec §1 官方浅色列，iter-008 §11 第五主题）：以官方深
	// 色表为基按明暗映射规律推导；2026-12-21 官方浅色截图实测校准（样本
	// captures/ui-iter006/official-light.png，逐像素采样）：8 个中性底实测值
	// 与品牌明表不同，改用下列官方浅色独立常量；未采样令牌（文字/悬停/文件
	// 卡/代码系）沿用推导值并保留注记；官方色相硬保持令牌与官方深色表共用
	// 常量（色相不换相裁定：Accent/Danger/BadgeBot/TabFile/ReadCheck/
	// TabCloud/作者板）。校准记录见设计 §11.4。
	ColorOfficialLightBgNav        = "#E4EFF3" // 导航列背景（实测；标题栏同底）
	ColorOfficialLightBgNavSearch  = "#F9FBFC" // 导航搜索框填充（实测）
	ColorOfficialLightBgRail       = "#FCFCFC" // 分组面板背景（实测，与列表/详情同族；iter-017 起语义改为分组面板）
	ColorOfficialLightBgList       = "#FCFCFC" // 会话列表背景（实测）
	ColorOfficialLightBgDetail     = "#FCFCFC" // 详情区/消息区背景（实测）
	ColorOfficialLightBgSelected   = "#E3EDFC" // 列表选中行（实测浅蓝 tint）
	ColorOfficialLightBgBubble     = "#EBECED" // 他人消息气泡/引用卡（实测）
	ColorOfficialLightBgComposer   = "#FFFFFF" // 输入条背景（实测）
	ColorOfficialLightBgNavActive  = "#E3EDFC" // 导航激活行（实测=选中行同族浅蓝 tint，替换推导灰蓝 #BAC1C9）
	ColorOfficialLightBgBubbleSelf = "#3370FF" // 自己消息气泡（官方主色原值+白字 4.28:1，低对比保留项见设计 §11.3）
	ColorOfficialLightAccentHover  = "#1C5EA8" // 主色悬停（明色悬停加深方向，取官方同族深蓝=官方 CodeKey；对白 6.53:1）

	// 明色令牌（spec §1 明列；T-B 推断设计——官方无明色主题截图。推导规则
	// 与逐项对比度核对见 docs/design/iter-008-brand-logo-and-icons.md §9.3：
	// 中性底亮度反转、层级档位对齐暗色；品牌色（Accent/Danger 橙底/靛紫
	// 作者板/代码卡白卡内色）双主题不换相；悬停取加深方向；橙在浅底上作
	// 文字时用深橙。补官方明色截图后按 spec §7 锚定流程校准。
	ColorLightBgNav         = "#EBEEF4" // 导航列背景（品牌浅灰蓝底）
	ColorLightBgNavSearch   = "#D3D9E3" // 导航搜索框填充（对导航底 1.22:1，暗档 1.14 镜像）
	ColorLightBgNavActive   = "#97BEFF" // 导航激活行（品牌蓝浅调；对导航底 1.62:1，暗档 1.80 镜像）
	ColorLightBgRail        = "#DEE2EA" // 分组面板背景（较导航更深一档；iter-017 起语义改为分组面板）
	ColorLightBgList        = "#F7F8FA" // 会话列表背景
	ColorLightBgDetail      = "#FFFFFF" // 详情区/消息区背景
	ColorLightBgSelected    = "#D4E4FF" // 列表选中行（品牌蓝浅叠色；对列表底 1.21:1）
	ColorLightBgBubble      = "#EEEFF2" // 他人消息气泡/引用卡
	ColorLightBgBubbleSelf  = "#2E63E6" // 自己消息气泡（品牌蓝深化；白字对底 5.19:1）
	ColorLightBgComposer    = "#EFF1F4" // 输入条/悬停工具条药丸/菜单
	ColorLightBgFileCard    = "#F5F6F7" // 文件附件卡
	ColorLightHoverBar      = "#FFFFFF" // 悬停工具条底（白卡+边框）
	ColorLightHoverLine     = "#E5E7EB" // 悬停工具条边框（对条底 1.24:1，暗档 1.25 镜像）
	ColorLightHoverDivider  = "#D8DBE0" // 格间分隔线（对条底 1.39:1）
	ColorLightTextPrimary   = "#1F2329" // 正文（对白底 15.78:1）
	ColorLightTextSecondary = "#646A73" // 次级文字（对白底 5.45:1）
	ColorLightTextMuted     = "#7C838C" // 辅助文字（对白底 3.83:1，暗档 3.96 同档刻意浅灰）
	ColorLightAccentHover   = "#2B5FD9" // 主色悬停（明色悬停加深方向；对白 5.61:1，= CodeKey）
	ColorLightBadgeBot      = "#B25E00" // "机器人"徽标描边+文字（浅底橙字用深橙 4.67:1）
	ColorLightDangerText    = "#B25E00" // 警示文字（对白 4.67:1）
	ColorLightSendIdle      = "#A6ACB5" // 空输入发送纸飞机（空闲暗档 2.06:1，暗档 2.23 同档）
)

// avatarPalette 头像/作者底色板（spec §1.2 AvatarPalette，nav.go avatarColor
// 按名字散列取色）。iter-008 以品牌靛紫 #4B32D9 替换 #B05FC4 作"作者色/
// 特殊标记"点缀，其余七色保持多用户区分度；官方深色表用官方复刻板
// officialAvatarPalette（设计 §8.2 旧值列）。
var avatarPalette = []string{"#3370FF", "#00B96B", "#D07A2A", "#ED6A45", "#4B32D9", "#2AA5BF", "#9C6BFF", "#6B8A2A"}

// officialAvatarPalette 官方深色作者板（spec §1 官方深色列 = 设计 §8.2 旧值
// 列 8 色板）：官方紫 #B05FC4 在板、无品牌靛紫 #4B32D9，其余七色同官方板。
var officialAvatarPalette = []string{"#3370FF", "#00B96B", "#D07A2A", "#ED6A45", "#9C6BFF", "#2AA5BF", "#B05FC4", "#6B8A2A"}

// 版式令牌（spec §2，UIA 树实测 bounds）。iter-007 起窗口标题栏由 Windows
// 原生提供，自绘标题栏行与按钮热区令牌（原 标题栏高 28 / 按钮热区 34×26）
// 随 R4 删除。
const (
	WindowMinWidth    = 960 // 窗口最小宽
	NavWidth          = 195 // 导航列默认宽
	NavMinWidth       = 160 // 导航列拖动下限
	NavMaxWidth       = 280 // 导航列拖动上限
	NavDividerWidth   = 4   // 导航列与消息栏之间的可拖分隔宽
	ChatListWidth     = 375 // 会话列表默认宽
	ChatListMinWidth  = 280 // 会话列表拖动下限
	ChatListMaxWidth  = 520 // 会话列表拖动上限
	GroupPanelWidth   = 178 // 分组面板宽（iter-017，官方 400px @225% DPI 实测）
	GroupRowHeight    = 40  // 分组面板行高（iter-017，官方 10 行中心间距 90px 实测）
	GroupRowInset     = 7   // 分组面板行水平内边（iter-017，选中药丸左右留边实测）
	DetailMinWidth    = 320 // 详情区最小宽（窗口更小时由 Split 自动让位）
	NavAvatarSize     = 32  // 导航头像（圆角方 8）
	NavNewButtonSize  = 24  // 新建按钮
	NavSearchHeight   = 32  // 导航搜索框高
	NavSearchWidth    = 179 // 导航搜索框占宽
	NavItemHeight     = 32  // 标签项高
	NavItemStride     = 36  // 标签项节距
	ChatRowStride     = 68  // 会话行节距（含间距）
	ChatAvatarSize    = 40  // 列表头像（圆）
	DetailAvatarSize  = 32  // 详情头像（圆）
	AccountAvatarSize = 26  // 底部账号栏头像（圆）
	BubbleInset       = 96  // 气泡最大宽 = 详情区宽 − 96
)

// 圆角令牌（spec §2）。
const (
	RadiusBubble        = 10 // 气泡
	RadiusRow           = 8  // 列表选中行 / 图片卡
	RadiusCard          = 8  // 卡片
	RadiusComposer      = 8  // composer（iter-025 官方实测）
	RadiusCodeCard      = 10 // 代码卡
	RadiusAvatarSquare  = 8  // 方形头像
	RadiusGroupRow      = 6  // 分组面板行药丸圆角（iter-017，官方实测 ~6）
	RadiusZoomIndicator = 8  // 整体缩放指示器圆角（iter-015，官方实测）
)

// 整体缩放挡位指示器尺寸（iter-015，官方 100% 挡位 250% DPI 实测 240×120
// 物理 px = 96×48 逻辑 px；各挡位随整体缩放同比例缩放）。
const (
	ZoomIndicatorWidth  = 96 // 指示面板宽
	ZoomIndicatorHeight = 48 // 指示面板高
)

// composer 尺寸（spec §2）。
const (
	ComposerHeight = 46 // 输入条高（iter-025 官方实测）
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
	FontZoomIndicator   float32 = 16 // 整体缩放指示器（iter-015 官方实测）
)

// palette 是一套生效主题的颜色令牌组（T-B）：组件经 pal(c) 按当前帧主题
// 取用，暗表=spec §1 暗列（theme.go 常量），明表=spec §1 明列（T-B 推断），
// 官方深色表=spec §1 官方深色列（§10，官方复刻旧值），官方浅色表=spec §1
// 官方浅色列（§11，官方深色表推导的推断设计）。
// 同值族（代码卡白卡内色、品牌主色、橙强调底、tooltip 深气泡等）各表填
// 同值，见 theme_anchor_test.go 的同值/异值清单。
type palette struct {
	BgNav                ui.Color
	BgNavSearch          ui.Color
	BgNavActive          ui.Color
	BgRail               ui.Color
	BgList               ui.Color
	BgDetail             ui.Color
	BgSelected           ui.Color
	BgBubble             ui.Color
	BgBubbleSelf         ui.Color
	BgComposer           ui.Color
	BgFileCard           ui.Color
	BgCodeCard           ui.Color
	BgCodeHeader         ui.Color
	HoverBar             ui.Color
	HoverLine            ui.Color
	HoverDivider         ui.Color
	HoverTip             ui.Color
	HoverFill            ui.Color // 悬停叠加（暗=白 8%、明=黑 6%，spec §1.1 BgHover）
	TextPrimary          ui.Color
	TextSecondary        ui.Color
	TextMuted            ui.Color
	TextOnCode           ui.Color
	TextCodeLineNo       ui.Color
	TextCodeComment      ui.Color
	TextOnEmphasis       ui.Color
	TextOnTip            ui.Color
	Accent               ui.Color
	AccentHover          ui.Color
	BadgeBot             ui.Color
	Danger               ui.Color
	DangerText           ui.Color
	ReadCheck            ui.Color
	ReadCheckUnread      ui.Color // 未读单勾占位（iter-010，双主题同值族同 ReadCheck）
	SendIdle             ui.Color
	CodeKey              ui.Color
	TabFile              ui.Color // 页签"文件"黄小图标（iter-009，双主题同值）
	TabCloud             ui.Color // 页签"云文档"蓝小图标（iter-009，双主题同值）
	ReactionOK           ui.Color // OK 回应橙色（迭代 014 M3）
	BgProfileCard        ui.Color // 成员资料卡底色（迭代 014 M1）
	BgZoomToast          ui.Color // 整体缩放指示器底色（iter-015）
	TextOnZoomToast      ui.Color // 整体缩放指示器文本（iter-015）
	GroupSelectedBg      ui.Color // 分组面板选中药丸底（iter-017）
	GroupSelectedFg      ui.Color // 分组面板选中图标/文字/计数前景（iter-017）
	BgContactsNav        ui.Color // 通讯录导航底（iter-019）
	BgContactsContent    ui.Color // 通讯录内容底（iter-019）
	ContactsActiveFill   ui.Color // 通讯录入口激活填充（iter-019）
	ContactsPrimary      ui.Color // 通讯录主色（iter-019）
	ContactsDepartment   ui.Color // 通讯录部门紫（iter-019）
	ContactsBorder       ui.Color // 通讯录分隔线（iter-019）
	SelBarBg             ui.Color // 选择浮动工具条底（iter-039，官方 --bg-float）
	SelBarLine           ui.Color // 选择浮动工具条边框（iter-039，官方 --line-border-card）
	SelHighlight         ui.Color // 文本选区高亮（iter-039，官方 picker ::selection）
	MenuBg               ui.Color // 消息菜单底（iter-044，官方 --bg-float）
	MenuLine             ui.Color // 消息菜单边框
	MenuIcon             ui.Color // 消息菜单图标
	MenuHover            ui.Color // 消息菜单 hover
	MenuDisabled         ui.Color // 消息菜单 disabled
	MenuDivider          ui.Color // 消息菜单 Divider
	PinPanelBg           ui.Color // Pin 侧栏底
	PinCardBg            ui.Color // Pin 消息卡底
	PinCardLine          ui.Color // Pin 消息卡边框
	StickyBg             ui.Color // 置顶横幅底
	MessageHighlight     ui.Color // 回到原文定位高亮基色
	MessageHighlightDark bool     // 定位高亮使用暗色 RGB
}

// avatarPaletteFor 按帧首主题单选作者板（§10/§11 四表）：官方深/浅色单例
// → 官方复刻板（#B05FC4 系，色相不换相裁定，官方浅色与官方深色同板）；
// 品牌暗/明表共用 avatarPalette（含品牌靛紫点缀）。作者板不入 palette 结
// 构体，保持令牌组可比较（chat_header 等既有 == 用法）。
func avatarPaletteFor(t *ui.Theme) []string {
	if t == officialDarkUITheme || t == officialLightUITheme {
		return officialAvatarPalette
	}
	return avatarPalette
}

// darkPalette 深色令牌表：全部由暗色常量构建（锚定测试保证与 spec 一致）。
var darkPalette = palette{
	BgNav:                tokenColor(ColorBgNav),
	BgNavSearch:          tokenColor(ColorBgNavSearch),
	BgNavActive:          tokenColor(ColorBgNavActive),
	BgRail:               tokenColor(ColorBgRail),
	BgList:               tokenColor(ColorBgList),
	BgDetail:             tokenColor(ColorBgDetail),
	BgSelected:           tokenColor(ColorBgSelected),
	BgBubble:             tokenColor(ColorBgBubble),
	BgBubbleSelf:         tokenColor(ColorBgBubbleSelf),
	BgComposer:           tokenColor(ColorBgComposer),
	BgFileCard:           tokenColor(ColorBgFileCard),
	BgCodeCard:           tokenColor(ColorBgCodeCard),
	BgCodeHeader:         tokenColor(ColorBgCodeHeader),
	HoverBar:             tokenColor(ColorHoverBar),
	HoverLine:            tokenColor(ColorHoverLine),
	HoverDivider:         tokenColor(ColorHoverDivider),
	HoverTip:             tokenColor(ColorHoverTip),
	HoverFill:            hoverWhite(),
	TextPrimary:          tokenColor(ColorTextPrimary),
	TextSecondary:        tokenColor(ColorTextSecondary),
	TextMuted:            tokenColor(ColorTextMuted),
	TextOnCode:           tokenColor(ColorTextOnCode),
	TextCodeLineNo:       tokenColor(ColorTextCodeLineNo),
	TextCodeComment:      tokenColor(ColorTextCodeComment),
	TextOnEmphasis:       tokenColor(ColorTextOnEmphasis),
	TextOnTip:            tokenColor(ColorTextOnTip),
	Accent:               tokenColor(ColorAccent),
	AccentHover:          tokenColor(ColorAccentHover),
	BadgeBot:             tokenColor(ColorBadgeBot),
	Danger:               tokenColor(ColorDanger),
	DangerText:           tokenColor(ColorDangerText),
	ReadCheck:            tokenColor(ColorReadCheck),
	ReadCheckUnread:      tokenColor(ColorReadCheckUnread),
	SendIdle:             tokenColor(ColorSendIdle),
	CodeKey:              tokenColor(ColorCodeKey),
	TabFile:              tokenColor(ColorTabFile),
	TabCloud:             tokenColor(ColorTabCloud),
	ReactionOK:           tokenColor(ColorReactionOK),
	BgProfileCard:        tokenColor(ColorBgProfileCard),
	BgZoomToast:          tokenColor(ColorBgZoomToast),
	TextOnZoomToast:      tokenColor(ColorTextOnZoomToast),
	GroupSelectedBg:      tokenColor(ColorGroupSelectedBg),
	GroupSelectedFg:      tokenColor(ColorGroupSelectedFg),
	BgContactsNav:        tokenColor(ColorContactsNav),
	BgContactsContent:    tokenColor(ColorContactsContent),
	ContactsActiveFill:   ui.RGBA(76, 136, 255, 0.2),
	ContactsPrimary:      tokenColor(ColorContactsPrimary),
	ContactsDepartment:   tokenColor(ColorContactsDepartment),
	ContactsBorder:       tokenColor(ColorContactsBorder),
	SelBarBg:             tokenColor(ColorSelBarBg),
	SelBarLine:           tokenColor(ColorSelBarLine),
	SelHighlight:         tokenColor(ColorSelHighlight),
	MenuBg:               tokenColor(ColorMenuBg),
	MenuLine:             tokenColor(ColorMenuLine),
	MenuIcon:             tokenColor(ColorMenuIcon),
	MenuHover:            tokenColor(ColorMenuHover),
	MenuDisabled:         tokenColor(ColorMenuDisabled),
	MenuDivider:          tokenColor(ColorMenuDivider),
	PinPanelBg:           tokenColor(ColorPinPanelBg),
	PinCardBg:            tokenColor(ColorPinCardBg),
	PinCardLine:          tokenColor(ColorPinCardLine),
	StickyBg:             tokenColor(ColorStickyBg),
	MessageHighlight:     tokenColor(ColorMessageHighlight),
	MessageHighlightDark: true,
}

// lightPalette 明色令牌表（T-B 推断设计）：明色常量构建，品牌同值族与暗表
// 取相同常量（spec §1 明列"同左"项）。
var lightPalette = palette{
	BgNav:                tokenColor(ColorLightBgNav),
	BgNavSearch:          tokenColor(ColorLightBgNavSearch),
	BgNavActive:          tokenColor(ColorLightBgNavActive),
	BgRail:               tokenColor(ColorLightBgRail),
	BgList:               tokenColor(ColorLightBgList),
	BgDetail:             tokenColor(ColorLightBgDetail),
	BgSelected:           tokenColor(ColorLightBgSelected),
	BgBubble:             tokenColor(ColorLightBgBubble),
	BgBubbleSelf:         tokenColor(ColorLightBgBubbleSelf),
	BgComposer:           tokenColor(ColorLightBgComposer),
	BgFileCard:           tokenColor(ColorLightBgFileCard),
	BgCodeCard:           tokenColor(ColorBgCodeCard),
	BgCodeHeader:         tokenColor(ColorBgCodeHeader),
	HoverBar:             tokenColor(ColorLightHoverBar),
	HoverLine:            tokenColor(ColorLightHoverLine),
	HoverDivider:         tokenColor(ColorLightHoverDivider),
	HoverTip:             tokenColor(ColorHoverTip),
	HoverFill:            hoverBlack(),
	TextPrimary:          tokenColor(ColorLightTextPrimary),
	TextSecondary:        tokenColor(ColorLightTextSecondary),
	TextMuted:            tokenColor(ColorLightTextMuted),
	TextOnCode:           tokenColor(ColorTextOnCode),
	TextCodeLineNo:       tokenColor(ColorTextCodeLineNo),
	TextCodeComment:      tokenColor(ColorTextCodeComment),
	TextOnEmphasis:       tokenColor(ColorTextOnEmphasis),
	TextOnTip:            tokenColor(ColorTextOnTip),
	Accent:               tokenColor(ColorAccent),
	AccentHover:          tokenColor(ColorLightAccentHover),
	BadgeBot:             tokenColor(ColorLightBadgeBot),
	Danger:               tokenColor(ColorDanger),
	DangerText:           tokenColor(ColorLightDangerText),
	ReadCheck:            tokenColor(ColorReadCheck),
	ReadCheckUnread:      tokenColor(ColorReadCheckUnread),
	SendIdle:             tokenColor(ColorLightSendIdle),
	CodeKey:              tokenColor(ColorCodeKey),
	TabFile:              tokenColor(ColorTabFile),
	TabCloud:             tokenColor(ColorTabCloud),
	ReactionOK:           tokenColor(ColorLightReactionOK),
	BgProfileCard:        tokenColor(ColorLightBgProfileCard),
	BgZoomToast:          tokenColor(ColorLightBgZoomToast),
	TextOnZoomToast:      tokenColor(ColorTextOnZoomToast),
	GroupSelectedBg:      tokenColor(ColorLightGroupSelectedBg),
	GroupSelectedFg:      tokenColor(ColorLightGroupSelectedFg),
	BgContactsNav:        tokenColor(ColorLightContactsNav),
	BgContactsContent:    tokenColor(ColorLightContactsContent),
	ContactsActiveFill:   ui.RGBA(20, 86, 240, 0.15),
	ContactsPrimary:      tokenColor(ColorLightContactsPrimary),
	ContactsDepartment:   tokenColor(ColorLightContactsDepartment),
	ContactsBorder:       tokenColor(ColorLightContactsBorder),
	SelBarBg:             tokenColor(ColorLightSelBarBg),
	SelBarLine:           tokenColor(ColorLightSelBarLine),
	SelHighlight:         tokenColor(ColorLightSelHighlight),
	MenuBg:               tokenColor(ColorLightMenuBg),
	MenuLine:             tokenColor(ColorLightMenuLine),
	MenuIcon:             tokenColor(ColorLightMenuIcon),
	MenuHover:            tokenColor(ColorLightMenuHover),
	MenuDisabled:         tokenColor(ColorLightMenuDisabled),
	MenuDivider:          tokenColor(ColorLightMenuDivider),
	PinPanelBg:           tokenColor(ColorLightPinPanelBg),
	PinCardBg:            tokenColor(ColorLightPinCardBg),
	PinCardLine:          tokenColor(ColorLightPinCardLine),
	StickyBg:             tokenColor(ColorLightStickyBg),
	MessageHighlight:     tokenColor(ColorLightMessageHighlight),
	MessageHighlightDark: false,
}

// officialPalette 官方复刻深色令牌表（iter-008 §10 第四主题）：未品牌化的
// 官方实测中性令牌与品牌暗表共用常量（§8.2 B 保持项），T-A 品牌化的令牌
// 回落官方旧值（§8.2 旧值列），作者板用官方复刻板；tooltip 深气泡、悬停
// 叠加白 8% 与暗表同值。
var officialPalette = palette{
	BgNav:                tokenColor(ColorBgNav),
	BgNavSearch:          tokenColor(ColorBgNavSearch),
	BgNavActive:          tokenColor(ColorOfficialBgNavActive),
	BgRail:               tokenColor(ColorBgRail),
	BgList:               tokenColor(ColorBgList),
	BgDetail:             tokenColor(ColorBgDetail),
	BgSelected:           tokenColor(ColorBgSelected),
	BgBubble:             tokenColor(ColorBgBubble),
	BgBubbleSelf:         tokenColor(ColorOfficialBgBubbleSelf),
	BgComposer:           tokenColor(ColorBgComposer),
	BgFileCard:           tokenColor(ColorBgFileCard),
	BgCodeCard:           tokenColor(ColorBgCodeCard),
	BgCodeHeader:         tokenColor(ColorOfficialBgCodeHeader),
	HoverBar:             tokenColor(ColorHoverBar),
	HoverLine:            tokenColor(ColorHoverLine),
	HoverDivider:         tokenColor(ColorHoverDivider),
	HoverTip:             tokenColor(ColorHoverTip),
	HoverFill:            hoverWhite(),
	TextPrimary:          tokenColor(ColorTextPrimary),
	TextSecondary:        tokenColor(ColorTextSecondary),
	TextMuted:            tokenColor(ColorTextMuted),
	TextOnCode:           tokenColor(ColorTextOnCode),
	TextCodeLineNo:       tokenColor(ColorTextCodeLineNo),
	TextCodeComment:      tokenColor(ColorTextCodeComment),
	TextOnEmphasis:       tokenColor(ColorOfficialTextOnEmphasis),
	TextOnTip:            tokenColor(ColorTextOnTip),
	Accent:               tokenColor(ColorAccent),
	AccentHover:          tokenColor(ColorOfficialAccentHover),
	BadgeBot:             tokenColor(ColorOfficialBadgeBot),
	Danger:               tokenColor(ColorOfficialDanger),
	DangerText:           tokenColor(ColorOfficialDangerText),
	ReadCheck:            tokenColor(ColorReadCheck),
	ReadCheckUnread:      tokenColor(ColorReadCheckUnread),
	SendIdle:             tokenColor(ColorSendIdle),
	CodeKey:              tokenColor(ColorOfficialCodeKey),
	TabFile:              tokenColor(ColorOfficialTabFile),
	TabCloud:             tokenColor(ColorTabCloud),
	ReactionOK:           tokenColor(ColorReactionOK),
	BgProfileCard:        tokenColor(ColorBgProfileCard),
	BgZoomToast:          tokenColor(ColorBgZoomToast),
	TextOnZoomToast:      tokenColor(ColorTextOnZoomToast),
	GroupSelectedBg:      tokenColor(ColorGroupSelectedBg),
	GroupSelectedFg:      tokenColor(ColorGroupSelectedFg),
	BgContactsNav:        tokenColor(ColorContactsNav),
	BgContactsContent:    tokenColor(ColorContactsContent),
	ContactsActiveFill:   ui.RGBA(76, 136, 255, 0.2),
	ContactsPrimary:      tokenColor(ColorContactsPrimary),
	ContactsDepartment:   tokenColor(ColorContactsDepartment),
	ContactsBorder:       tokenColor(ColorContactsBorder),
	SelBarBg:             tokenColor(ColorSelBarBg),
	SelBarLine:           tokenColor(ColorSelBarLine),
	SelHighlight:         tokenColor(ColorSelHighlight),
	MenuBg:               tokenColor(ColorMenuBg),
	MenuLine:             tokenColor(ColorMenuLine),
	MenuIcon:             tokenColor(ColorMenuIcon),
	MenuHover:            tokenColor(ColorMenuHover),
	MenuDisabled:         tokenColor(ColorMenuDisabled),
	MenuDivider:          tokenColor(ColorMenuDivider),
	PinPanelBg:           tokenColor(ColorPinPanelBg),
	PinCardBg:            tokenColor(ColorPinCardBg),
	PinCardLine:          tokenColor(ColorPinCardLine),
	StickyBg:             tokenColor(ColorStickyBg),
	MessageHighlight:     tokenColor(ColorMessageHighlight),
	MessageHighlightDark: true,
}

// officialLightPalette 官方浅色令牌表（iter-008 §11 第五主题，推断设计待
// 官方浅色样本校准）：以官方深色表为基推导——未推导的中性令牌与品牌明表
// 共用常量（官方深色中性基=品牌暗基，亮度反转结果一致，§9.3 规则复用），
// 官方色相硬保持令牌回落官方深色表值（色相不换相裁定），3 个独立推导值见
// ColorOfficialLight*；作者板用官方复刻板（avatarPaletteFor 分发）；悬停
// 叠加取明色方向（黑 6%，与品牌明表一致）；代码卡白卡内色双主题同值不变。
var officialLightPalette = palette{
	BgNav:                tokenColor(ColorOfficialLightBgNav),
	BgNavSearch:          tokenColor(ColorOfficialLightBgNavSearch),
	BgNavActive:          tokenColor(ColorOfficialLightBgNavActive),
	BgRail:               tokenColor(ColorOfficialLightBgRail),
	BgList:               tokenColor(ColorOfficialLightBgList),
	BgDetail:             tokenColor(ColorOfficialLightBgDetail),
	BgSelected:           tokenColor(ColorOfficialLightBgSelected),
	BgBubble:             tokenColor(ColorOfficialLightBgBubble),
	BgBubbleSelf:         tokenColor(ColorOfficialLightBgBubbleSelf),
	BgComposer:           tokenColor(ColorOfficialLightBgComposer),
	BgFileCard:           tokenColor(ColorLightBgFileCard),
	BgCodeCard:           tokenColor(ColorBgCodeCard),
	BgCodeHeader:         tokenColor(ColorOfficialBgCodeHeader),
	HoverBar:             tokenColor(ColorLightHoverBar),
	HoverLine:            tokenColor(ColorLightHoverLine),
	HoverDivider:         tokenColor(ColorLightHoverDivider),
	HoverTip:             tokenColor(ColorHoverTip),
	HoverFill:            hoverBlack(),
	TextPrimary:          tokenColor(ColorLightTextPrimary),
	TextSecondary:        tokenColor(ColorLightTextSecondary),
	TextMuted:            tokenColor(ColorLightTextMuted),
	TextOnCode:           tokenColor(ColorTextOnCode),
	TextCodeLineNo:       tokenColor(ColorTextCodeLineNo),
	TextCodeComment:      tokenColor(ColorTextCodeComment),
	TextOnEmphasis:       tokenColor(ColorOfficialTextOnEmphasis),
	TextOnTip:            tokenColor(ColorLightTextOnTip),
	Accent:               tokenColor(ColorAccent),
	AccentHover:          tokenColor(ColorOfficialLightAccentHover),
	BadgeBot:             tokenColor(ColorOfficialBadgeBot),
	Danger:               tokenColor(ColorOfficialDanger),
	DangerText:           tokenColor(ColorOfficialDangerText),
	ReadCheck:            tokenColor(ColorReadCheck),
	ReadCheckUnread:      tokenColor(ColorReadCheckUnread),
	SendIdle:             tokenColor(ColorLightSendIdle),
	CodeKey:              tokenColor(ColorOfficialCodeKey),
	TabFile:              tokenColor(ColorOfficialTabFile),
	TabCloud:             tokenColor(ColorTabCloud),
	ReactionOK:           tokenColor(ColorOfficialLightReactionOK),
	BgProfileCard:        tokenColor(ColorLightBgProfileCard),
	BgZoomToast:          tokenColor(ColorLightBgZoomToast),
	TextOnZoomToast:      tokenColor(ColorTextOnZoomToast),
	GroupSelectedBg:      tokenColor(ColorOfficialLightGroupSelectedBg),
	GroupSelectedFg:      tokenColor(ColorOfficialLightGroupSelectedFg),
	BgContactsNav:        tokenColor(ColorLightContactsNav),
	BgContactsContent:    tokenColor(ColorLightContactsContent),
	ContactsActiveFill:   ui.RGBA(20, 86, 240, 0.15),
	ContactsPrimary:      tokenColor(ColorLightContactsPrimary),
	ContactsDepartment:   tokenColor(ColorLightContactsDepartment),
	ContactsBorder:       tokenColor(ColorLightContactsBorder),
	SelBarBg:             tokenColor(ColorLightSelBarBg),
	SelBarLine:           tokenColor(ColorLightSelBarLine),
	SelHighlight:         tokenColor(ColorLightSelHighlight),
	MenuBg:               tokenColor(ColorLightMenuBg),
	MenuLine:             tokenColor(ColorLightMenuLine),
	MenuIcon:             tokenColor(ColorLightMenuIcon),
	MenuHover:            tokenColor(ColorLightMenuHover),
	MenuDisabled:         tokenColor(ColorLightMenuDisabled),
	MenuDivider:          tokenColor(ColorLightMenuDivider),
	PinPanelBg:           tokenColor(ColorLightPinPanelBg),
	PinCardBg:            tokenColor(ColorLightPinCardBg),
	PinCardLine:          tokenColor(ColorLightPinCardLine),
	StickyBg:             tokenColor(ColorLightStickyBg),
	MessageHighlight:     tokenColor(ColorLightMessageHighlight),
	MessageHighlightDark: false,
}

// pal 返回当前帧生效主题的令牌组：在主视图 ui.Themed 子树内 c.Theme() 即
// 帧首传入的主题单例（设计 §9.1 观察口 2），paletteFor 据此三表分发。
func pal(c *ui.Context) palette {
	return paletteFor(c.Theme())
}

// paletteFor 按帧首主题单例选令牌表（§10/§11 四表）：官方深色单例 → 官方
// 复刻深色表；官方浅色单例 → 官方浅色表；其余深色 → 品牌暗表；浅色（含
// nil 安全回退）→ 品牌明表。ui.Themed 子树内 Context.Theme() 恰为传入的
// *ui.Theme 指针（vendor 不克隆），官方两表复用 Dark/Light 基座、Dark 位
// 与基座一致，仅以单例指针区分品牌/官方两张深色表与官方浅色表——与
// vendor 自身（followedTheme、match.go）按主题指针判等的机制一致。
func paletteFor(t *ui.Theme) palette {
	if t == nil || !t.Dark {
		if t == officialLightUITheme {
			return officialLightPalette
		}
		return lightPalette
	}
	if t == officialDarkUITheme {
		return officialPalette
	}
	return darkPalette
}

// buildFeishuTheme 用令牌表构建官方飞书品牌主题的 MyGo 主题：dark 为真以
// DarkTheme 为基底（否则 LightTheme），用令牌表覆盖背景、表面、文字与强调
// 色。仅初始化三张主题单例时调用；构建后只读，可跨帧/跨 Tester 复用。
func buildFeishuTheme(p palette, dark bool) *ui.Theme {
	t := ui.LightTheme()
	if dark {
		t = ui.DarkTheme()
	}
	t.Background = p.BgDetail
	t.Surface = p.BgComposer
	t.SurfaceHover = p.HoverFill
	t.SurfacePressed = p.HoverFill
	t.Border = p.BgComposer
	t.Text = p.TextPrimary
	t.TextMuted = p.TextMuted
	t.Accent = p.Accent
	t.AccentHover = p.AccentHover
	t.AccentPressed = p.Accent
	t.InactiveAccent = p.BgSelected
	t.Danger = p.Danger
	t.DisableAutoDimming = true
	// Tooltip/Toast 反转配色（vendor buildTooltips 用 t.inverse()）：零值会
	// 回退 Text/Background，暗色主题气泡变成浅底深字（真机缺陷）。spec §1.1
	// HoverTip/TextOnTip：深色小气泡双主题同值（明色白底上深气泡为官方惯例）。
	t.Inverse = p.HoverTip
	t.InverseText = p.TextOnTip
	return t
}

// 四张生效主题单例（§9/§10/§11）：每帧 view 按设置选其一传入 ui.Themed，
// paletteFor 以指针识别官方两张表。构建后不写（vendor 只读 Theme 字段；
// WithPreferences 亦在副本上操作）。
var (
	darkUITheme          = buildFeishuTheme(darkPalette, true)
	lightUITheme         = buildFeishuTheme(lightPalette, false)
	officialDarkUITheme  = buildFeishuTheme(officialPalette, true)
	officialLightUITheme = buildFeishuTheme(officialLightPalette, false)
)

// feishuTheme 返回品牌双主题单例（system/light/dark 三态路径，T-B 行为不
// 变）；官方两单例经 feishuThemeFor 选取。
func feishuTheme(dark bool) *ui.Theme {
	if dark {
		return darkUITheme
	}
	return lightUITheme
}

// feishuThemeFor 每帧选表（§10/§11）：official 固定官方复刻深色单例（原生
// 壳 themeSource 声明深色，Dark 位恒真）；official-light 固定官方浅色单例
// （原生壳 themeSource 声明 ThemeLight，Dark 位恒假，系统暗色不影响）；
// system/light/dark 沿品牌双表。
func feishuThemeFor(setting appearanceSetting, dark bool) *ui.Theme {
	switch setting {
	case AppearanceOfficial:
		return officialDarkUITheme
	case AppearanceOfficialLight:
		return officialLightUITheme
	}
	return feishuTheme(dark)
}

// hoverWhite 是暗色悬停叠加 rgba(255,255,255,0.08)（推断，官方未截图）。
func hoverWhite() ui.Color { return ui.RGBA(255, 255, 255, 0.08) }

// hoverBlack 是明色悬停叠加 rgba(0,0,0,0.06)（T-B 推断，官方未截图）。
func hoverBlack() ui.Color { return ui.RGBA(0, 0, 0, 0.06) }

// tokenColor 把十六进制令牌转为 MyGo 颜色；令牌均为编译期常量字面量。
func tokenColor(hex string) ui.Color { return ui.Hex(hex) }
