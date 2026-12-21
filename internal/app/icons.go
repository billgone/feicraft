package app

import (
	"github.com/egoist/mygo/ui"
)

// 本文件是 iter-006 的自绘 SVG 图标集。全部图标按 24px 网格、描边 ≈1.8、
// 圆头圆角自绘，几何近似即可，禁止从官方安装包提取任何素材（spec §5）。
// 图标颜色由 ui.Icon(...).TextColor(...) 注入 currentColor。

// iconSVG 用统一规格包裹图标路径：24px 视口、1.8 描边、圆头圆角。
func iconSVG(body string) *ui.SVG {
	const head = `<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">`
	return ui.MustParseSVG([]byte(head + body + `</svg>`))
}

var (
	// 导航列图标（spec §5 清单：消息/知识问答/视频会议/日历/云文档/多维表格/
	// 工作台/通讯录/飞行社/更多/审批/新建+/搜索）。
	IconNavMessage = iconSVG(`<path d="M4 7 a3 3 0 0 1 3 -3 h10 a3 3 0 0 1 3 3 v7 a3 3 0 0 1 -3 3 h-6.5 l-4 3.2 v-3.2 a3 3 0 0 1 -2.5 -3 z"/>`)
	IconNavQA      = iconSVG(`<path d="M4 8 a3 3 0 0 1 3 -3 h10 a3 3 0 0 1 3 3 v6 a3 3 0 0 1 -3 3 h-5 l-3.5 3 v-3 a3 3 0 0 1 -2.5 -3 z"/><path d="M10.3 9 a1.9 1.9 0 1 1 2.6 1.8 c-0.6 0.25 -0.9 0.7 -0.9 1.4 v0.3"/><path d="M12 14.6 v0.1"/>`)
	IconNavMeeting = iconSVG(`<path d="M3.5 8 a2 2 0 0 1 2 -2 h8 a2 2 0 0 1 2 2 v8 a2 2 0 0 1 -2 2 h-8 a2 2 0 0 1 -2 -2 z"/><path d="M15.5 10.5 l4 -2.5 a0.6 0.6 0 0 1 0.9 0.5 v7 a0.6 0.6 0 0 1 -0.9 0.5 l-4 -2.5"/>`)
	IconNavCal     = iconSVG(`<path d="M4 7 a2 2 0 0 1 2 -2 h12 a2 2 0 0 1 2 2 v10 a2 2 0 0 1 -2 2 h-12 a2 2 0 0 1 -2 -2 z"/><path d="M8 3.5 v3"/><path d="M16 3.5 v3"/><path d="M4 10.5 h16"/><path d="M9 14.5 v0.1"/><path d="M12 14.5 v0.1"/><path d="M15 14.5 v0.1"/>`)
	IconNavDocs    = iconSVG(`<path d="M6.5 3.5 h7 L18 8 v11 a1.5 1.5 0 0 1 -1.5 1.5 h-10 A1.5 1.5 0 0 1 5 19 V5 a1.5 1.5 0 0 1 1.5 -1.5 z"/><path d="M13.5 3.5 V8 H18"/><path d="M8.5 12.5 h7"/><path d="M8.5 16 h4.5"/>`)
	IconNavSheets  = iconSVG(`<path d="M4.5 5.5 h15 v13 h-15 z"/><path d="M4.5 10.5 h15"/><path d="M4.5 15.2 h15"/><path d="M12 5.5 v13"/>`)
	IconNavBench   = iconSVG(`<rect x="4.5" y="4.5" width="6" height="6" rx="1.5"/><rect x="13.5" y="4.5" width="6" height="6" rx="1.5"/><rect x="4.5" y="13.5" width="6" height="6" rx="1.5"/><rect x="13.5" y="13.5" width="6" height="6" rx="1.5"/>`)
	IconNavPeople  = iconSVG(`<circle cx="12" cy="8.5" r="3.2"/><path d="M5.5 19.5 a6.5 6.5 0 0 1 13 0"/>`)
	IconNavPlane   = iconSVG(`<path d="M20 4 L4 10.7 l6.2 2.6 L12.8 20 z"/><path d="M20 4 l-9.8 9.3"/>`)
	IconNavMore    = iconSVG(`<circle cx="5.5" cy="5.5" r="1.5" fill="currentColor" stroke="none"/><circle cx="12" cy="5.5" r="1.5" fill="currentColor" stroke="none"/><circle cx="18.5" cy="5.5" r="1.5" fill="currentColor" stroke="none"/><circle cx="5.5" cy="12" r="1.5" fill="currentColor" stroke="none"/><circle cx="12" cy="12" r="1.5" fill="currentColor" stroke="none"/><circle cx="18.5" cy="12" r="1.5" fill="currentColor" stroke="none"/><circle cx="5.5" cy="18.5" r="1.5" fill="currentColor" stroke="none"/><circle cx="12" cy="18.5" r="1.5" fill="currentColor" stroke="none"/><circle cx="18.5" cy="18.5" r="1.5" fill="currentColor" stroke="none"/>`)
	IconNavApprove = iconSVG(`<path d="M8 5.5 H6.5 A1.5 1.5 0 0 0 5 7 v12 a1.5 1.5 0 0 0 1.5 1.5 h11 A1.5 1.5 0 0 0 19 19 V7 a1.5 1.5 0 0 0 -1.5 -1.5 H16"/><path d="M8 3.5 h8 v4 H8 z"/><path d="M9 14 l2.2 2.2 L15.5 12"/>`)
	IconPlus       = iconSVG(`<path d="M12 5 v14"/><path d="M5 12 h14"/>`)
	IconSearch     = iconSVG(`<circle cx="11" cy="11" r="6.5"/><path d="M15.8 15.8 L20 20"/>`)

	// 图标栏图标（spec §5，iter-009 #8 官方 10 枚：消息/动态/旗标/@/邮箱/
	// 联系人/群组/云文档/便签/已完成；待办/视频号/勾选移除，同步图形保留
	// 用于文件卡云上传形状。"发现"重绘为"动态"圆形流形，"文档"重绘为带
	// 云朵"云文档"，新增邮箱/便签/已完成）。
	IconRailChat     = IconNavMessage
	IconRailDiscover = iconSVG(`<circle cx="12" cy="12" r="8"/><path d="M12 12 a4.2 4.2 0 1 1 4.2 -4.2"/>`)
	IconRailFlag     = iconSVG(`<path d="M6 4 v17"/><path d="M6 5 h11 l-2.5 3.5 L17 12 H6"/>`)
	IconRailAt       = iconSVG(`<circle cx="12" cy="12" r="2.6"/><path d="M14.6 9.4 v4.4 a2.2 2.2 0 0 0 4.4 0 V12 a7 7 0 1 0 -2.8 5.6"/>`)
	IconRailMail     = iconSVG(`<rect x="3.5" y="5.5" width="17" height="13" rx="2"/><path d="M4.5 7.5 L12 13 L19.5 7.5"/>`)
	IconRailPeople   = IconNavPeople
	IconRailGroup    = iconSVG(`<circle cx="9" cy="8.5" r="3"/><circle cx="16.5" cy="9.5" r="2.4"/><path d="M4 19.5 a5 5 0 0 1 10 0"/><path d="M16 15.5 a4.2 4.2 0 0 1 4.5 4"/>`)
	IconRailDoc      = iconSVG(`<path d="M6.5 18.5 A4.3 4.3 0 0 1 7 10.6 A5.8 5.8 0 0 1 17.9 9.3 A3.7 3.7 0 0 1 17.5 18.5 z"/><path d="M9.2 12.6 h5.6"/><path d="M9.2 15.4 h3.6"/>`)
	IconRailNote     = iconSVG(`<path d="M19.5 13.5 v-7.5 A1.5 1.5 0 0 0 18 4.5 H6 A1.5 1.5 0 0 0 4.5 6 v12 A1.5 1.5 0 0 0 6 19.5 h8 z"/><path d="M19.5 13.5 L14 19.5 v-6 z"/><path d="M8 8.5 h8"/><path d="M8 11.5 h5"/>`)
	IconRailDone     = iconSVG(`<circle cx="12" cy="12" r="8.5"/><path d="M8 12.5 l2.8 2.8 L16.3 9.5"/>`)
	IconRailSync     = iconSVG(`<path d="M6 8.5 a6.5 6.5 0 0 1 11.5 -1.5"/><path d="M17.5 3.5 V7 H14"/><path d="M18 15.5 a6.5 6.5 0 0 1 -11.5 1.5"/><path d="M6.5 20.5 V17 H10"/>`)

	// 详情头部工具图标（spec §5，iter-009 N-1 补齐 5 枚：搜索/音视频/
	// 添加成员/日历·叠加当天日期/…）。
	IconAddMember    = iconSVG(`<circle cx="9.5" cy="8.5" r="3.2"/><path d="M4 19.5 a5.5 5.5 0 0 1 11 0"/><path d="M18 8.5 v5"/><path d="M15.5 11 h5"/>`)
	IconToolCalendar = iconSVG(`<rect x="4" y="5.5" width="16" height="14" rx="2"/><path d="M8 3.5 v3.5"/><path d="M16 3.5 v3.5"/><path d="M4 10 h16"/>`)
	IconToolMore     = iconSVG(`<circle cx="5.5" cy="12" r="1.6" fill="currentColor" stroke="none"/><circle cx="12" cy="12" r="1.6" fill="currentColor" stroke="none"/><circle cx="18.5" cy="12" r="1.6" fill="currentColor" stroke="none"/>`)

	// 详情页签小图标（spec §5，iter-009 #10 静态骨架：文件=黄文件夹、
	// 云文档=蓝云朵，颜色经 theme.go TabFile/TabCloud 注入）。
	IconTabFile  = iconSVG(`<path d="M3.5 7 a2 2 0 0 1 2 -2 h4.2 l2 2.4 h6.8 a2 2 0 0 1 2 2 V16.5 a2 2 0 0 1 -2 2 h-13 a2 2 0 0 1 -2 -2 z"/>`)
	IconTabCloud = iconSVG(`<path d="M6.8 17.5 A4 4 0 0 1 7.2 10.3 A5.2 5.2 0 0 1 17 9.2 A3.4 3.4 0 0 1 16.7 17.5 z"/>`)

	// Composer 图标（spec §5：Aa/表情/@/截图/⊕/展开/发送/下拉箭头）。
	IconComposeFont   = iconSVG(`<path d="M6.5 17 L10 7.5 L13.5 17"/><path d="M7.8 13.8 h4.4"/><path d="M17 17 c-1.3 0 -2.3 -0.9 -2.3 -2.2 s1 -2.2 2.3 -2.2 s2.3 0.9 2.3 2.2 V17"/>`)
	IconComposeEmoji  = iconSVG(`<circle cx="12" cy="12" r="8"/><path d="M9 9.8 v0.2"/><path d="M15 9.8 v0.2"/><path d="M8.5 14 a4.5 4.5 0 0 0 7 0"/>`)
	IconComposeAt     = IconRailAt
	IconComposeShot   = iconSVG(`<path d="M4 8 V6 a2 2 0 0 1 2 -2 h2"/><path d="M16 4 h2 a2 2 0 0 1 2 2 v2"/><path d="M20 16 v2 a2 2 0 0 1 -2 2 h-2"/><path d="M8 20 H6 a2 2 0 0 1 -2 -2 v-2"/><circle cx="12" cy="12" r="2.5"/>`)
	IconComposePlus   = iconSVG(`<circle cx="12" cy="12" r="8"/><path d="M12 8 v8"/><path d="M8 12 h8"/>`)
	IconComposeExpand = iconSVG(`<path d="M14 4 h6 v6"/><path d="M20 4 l-6.5 6.5"/><path d="M10 20 H4 v-6"/><path d="M4 20 l6.5 -6.5"/>`)
	IconSend          = iconSVG(`<path d="M20 4 L3.5 11 l6.7 2.3 L12.5 20 z"/><path d="M20 4 l-9.8 9.3"/>`)
	IconChevronDown   = iconSVG(`<path d="M6.5 9.5 L12 15 l5.5 -5.5"/>`)
	// IconBadgeChevron 角标专用贴角小箭头（iter-009 C-3 截图右下角标）：
	// 普通下拉箭头（IconChevronDown）墨迹居中，Absolute 右下锚定后视觉仍
	// 偏上左；此件墨迹贴近视口右下，供角标右下角区定位。24px 网格 1.8 描
	// 边，仅作组合渲染的角标件。
	IconBadgeChevron = iconSVG(`<path d="M8 12 L15 19 L22 12"/>`)

	// 状态图标（spec §5：已读单勾/未读单勾占位/静音铃）。已读标记对照官方
	// 截图为单勾、外侧一圈细圆描边、无文字
	// （captures/ui-iter006/official-read-mark.png）。
	IconReadCheck = iconSVG(`<circle cx="12" cy="12" r="8"/><path d="M8.6 12.1 l2.3 2.3 L15.3 9.9"/>`)
	// IconSentCheck 是未读单勾占位（iter-010）：与 IconReadCheck 同勾形、
	// 去掉外圈细圆。官方未读形态无证据的推断占位，校准只改此 SVG。
	IconSentCheck = iconSVG(`<path d="M8.6 12.1 l2.3 2.3 L15.3 9.9"/>`)
	IconBellOff   = iconSVG(`<path d="M6 16 v-5 a6 6 0 0 1 12 0 v5 l1.5 2.5 H4.5 z"/><path d="M10.5 21 a1.8 1.8 0 0 0 3 0"/><path d="M4 4 l16 16"/>`)

	// 文件卡图标（spec §5：文档页/文件夹，iter-009 #14，官方白色文档页
	// + 折角与文件夹双图标布局，几何近似自绘）。
	IconFileDoc    = iconSVG(`<path d="M6.5 3.5 h7 L18 8 v11 a1.5 1.5 0 0 1 -1.5 1.5 h-10 A1.5 1.5 0 0 1 5 19 V5 a1.5 1.5 0 0 1 1.5 -1.5 z"/><path d="M13.5 3.5 V8 H18"/>`)
	IconFileFolder = iconSVG(`<path d="M4 7 a2 2 0 0 1 2 -2 h4 l2 2.5 h6 a2 2 0 0 1 2 2 V17 a2 2 0 0 1 -2 2 H6 a2 2 0 0 1 -2 -2 z"/>`)

	// 悬停工具条图标（对照官方截图 captures/ui-iter006/official-hover-*.png：
	// 点赞/引用/转发/收藏/更多，24px 网格 1.8 描边自绘，几何近似）。
	IconHoverLike    = iconSVG(`<path d="M7.5 10.5 V19.5"/><path d="M7.5 11 l3.1 -6 a1.9 1.9 0 0 1 3.5 1 l-0.9 3.5 h4.3 a2 2 0 0 1 2 2.4 l-1.1 5.2 a2 2 0 0 1 -2 1.4 H7.5"/>`)
	IconHoverQuote   = iconSVG(`<path d="M4.5 8 a2.5 2.5 0 0 1 2.5 -2.5 h10 a2.5 2.5 0 0 1 2.5 2.5 v6 a2.5 2.5 0 0 1 -2.5 2.5 h-6.5 l-3.5 3 v-3 a2.5 2.5 0 0 1 -2.5 -2.5 z"/><path d="M9 11 v0.1"/><path d="M12 11 v0.1"/><path d="M15 11 v0.1"/>`)
	IconHoverForward = iconSVG(`<path d="M5.5 19.5 v-4 a5.5 5.5 0 0 1 5.5 -5.5 h7"/><path d="M14.5 6.5 L18 9.9 l-3.5 3.4"/>`)
	IconHoverMark    = iconSVG(`<rect x="4.5" y="5" width="15" height="14" rx="2.5"/><path d="M8.5 9.5 h7"/><path d="M8.5 13 h4.5"/>`)
	IconHoverMore    = iconSVG(`<circle cx="6" cy="12" r="1.6" fill="currentColor" stroke="none"/><circle cx="12" cy="12" r="1.6" fill="currentColor" stroke="none"/><circle cx="18" cy="12" r="1.6" fill="currentColor" stroke="none"/>`)
)

// allIcons 汇集全部自绘图标，供锚定测试与渲染冒烟遍历。
func allIcons() map[string]*ui.SVG {
	return map[string]*ui.SVG{
		"nav.message":          IconNavMessage,
		"nav.qa":               IconNavQA,
		"nav.meeting":          IconNavMeeting,
		"nav.calendar":         IconNavCal,
		"nav.docs":             IconNavDocs,
		"nav.sheets":           IconNavSheets,
		"nav.workbench":        IconNavBench,
		"nav.people":           IconNavPeople,
		"nav.plane":            IconNavPlane,
		"nav.more":             IconNavMore,
		"nav.approve":          IconNavApprove,
		"nav.plus":             IconPlus,
		"nav.search":           IconSearch,
		"rail.chat":            IconRailChat,
		"rail.discover":        IconRailDiscover,
		"rail.flag":            IconRailFlag,
		"rail.at":              IconRailAt,
		"rail.mail":            IconRailMail,
		"rail.people":          IconRailPeople,
		"rail.group":           IconRailGroup,
		"rail.doc":             IconRailDoc,
		"rail.note":            IconRailNote,
		"rail.done":            IconRailDone,
		"file.cloudsync":       IconRailSync,
		"tool.addmember":       IconAddMember,
		"tool.calendar":        IconToolCalendar,
		"tool.more":            IconToolMore,
		"tab.file":             IconTabFile,
		"tab.cloud":            IconTabCloud,
		"compose.font":         IconComposeFont,
		"compose.emoji":        IconComposeEmoji,
		"compose.at":           IconComposeAt,
		"compose.shot":         IconComposeShot,
		"compose.plus":         IconComposePlus,
		"compose.expand":       IconComposeExpand,
		"compose.send":         IconSend,
		"compose.chevron":      IconChevronDown,
		"compose.badgechevron": IconBadgeChevron,
		"status.readcheck":     IconReadCheck,
		"status.sentcheck":     IconSentCheck,
		"status.belloff":       IconBellOff,
		"file.doc":             IconFileDoc,
		"file.folder":          IconFileFolder,
		"hover.like":           IconHoverLike,
		"hover.quote":          IconHoverQuote,
		"hover.forward":        IconHoverForward,
		"hover.mark":           IconHoverMark,
		"hover.more":           IconHoverMore,
	}
}
