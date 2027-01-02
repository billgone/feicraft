package app

import (
	"github.com/egoist/mygo/ui"
)

// 本文件包含两类 SVG：既有 24px 网格自绘图标，以及 iter-044 按用户精准复刻
// 要求从官方 7.65.8 shipped chunk 提取的菜单图标。官方图标保留原始 viewBox 与
// fill=currentColor，不额外套描边；来源见 docs/research/iter-044-message-menus-rea.md §6。
// 图标颜色由 ui.Icon(...).TextColor(...) 注入 currentColor。

// iconSVG 用统一规格包裹自绘图标：24px 视口、1.8 描边、圆头圆角。
func iconSVG(body string) *ui.SVG {
	const head = `<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">`
	return ui.MustParseSVG([]byte(head + body + `</svg>`))
}

// officialIconSVG 原样承载官方 path；viewBox 由调用方提供。
func officialIconSVG(viewBox, body string) *ui.SVG {
	head := `<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="` + viewBox + `" fill="none">`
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

	// 通讯录入口图标（iter-019，24px 网格自绘；不复刻官方素材）。
	IconContactsOrganization = iconSVG(`<rect x="4.5" y="4.5" width="15" height="15" rx="2"/><path d="M8.5 9 h7"/><path d="M8.5 12.5 h7"/><path d="M8.5 16 h4"/>`)
	IconContactsExternal     = iconSVG(`<circle cx="9" cy="8.5" r="3"/><circle cx="16.5" cy="9.5" r="2.4"/><path d="M4 19.5 a5 5 0 0 1 10 0"/><path d="M16 15.5 a4.2 4.2 0 0 1 4.5 4"/>`)
	IconContactsNew          = iconSVG(`<circle cx="9.5" cy="8.5" r="3.2"/><path d="M4 19.5 a5.5 5.5 0 0 1 11 0"/><path d="M18 8.5 v5"/><path d="M15.5 11 h5"/>`)
	IconContactsStar         = iconSVG(`<path d="M12 3.8 l2.6 5.3 5.8.85 -4.2 4.1 1 5.8 -5.2 -2.75 -5.2 2.75 1 -5.8 -4.2 -4.1 5.8 -.85 z"/>`)
	IconContactsMail         = iconSVG(`<rect x="3.5" y="5.5" width="17" height="13" rx="2"/><path d="M4.5 7.5 l7.5 5.5 7.5 -5.5"/>`)
	IconContactsGroups       = IconGroupMembers
	IconContactsHelpdesk     = iconSVG(`<path d="M4.5 13 v-2 a7.5 7.5 0 0 1 15 0 v2"/><rect x="3.5" y="12" width="4" height="6" rx="1.5"/><rect x="16.5" y="12" width="4" height="6" rx="1.5"/><path d="M19 18 v0.5 a2.5 2.5 0 0 1 -2.5 2.5 h-3"/>`)

	// 分组面板图标（iter-017，设计 §4；逐枚对照 captures/ui-iter017/crops/
	// icon-*.png 4x 特写自绘，禁止拷贝官方素材。24px 网格、描边 1.8、实心件
	// 用 fill=currentColor。复用/重绘决策（与特写逐枚比对）：
	//   旗标/@我/群组双人/单聊四枚与旧图标栏 IconRailFlag/IconRailAt/
	//   IconRailGroup/IconNavPeople 形状一致 → 改语义名复用（旧引用全部
	//   迁移，旧符号随 railItems 删除）；
	//   开关两态/齿轮/消息气泡/未读/标签箭头/云文档/话题/已完成八枚无同形
	//   旧件（旧"消息"为圆角方气泡、旧"已完成"为整圆内勾不穿出、旧"云文档"
	//   为纯云形无文档页）→ 重绘；
	//   IconRailSync（云同步）形状仍被文件卡云上传复用（media_ui.go，非本
	//   迭代可改文件）→ 保留原符号与 allIcons 键 file.cloudsync。
	// IconGroupToggleClosed 收起态头部开关：顶条全宽、二三级横杠右缩，
	// 左下实心 ▶（crops/icon-toggle-collapsed.png）。
	IconGroupToggleClosed = iconSVG(`<path d="M4 5.5 h16"/>` +
		`<path d="M13.5 12 h6.5"/>` +
		`<path d="M13.5 18.5 h6.5"/>` +
		`<path d="M4.5 8.8 L11.2 12.6 L4.5 16.4 z" fill="currentColor" stroke="none"/>`)
	// IconGroupToggleOpen 展开态（面板头部）开关：收起态的镜像，实心 ◀ 在右
	// （crops/icon-toggle-panel.png、panel-header-3x.png）。
	IconGroupToggleOpen = iconSVG(`<path d="M4 5.5 h16"/>` +
		`<path d="M4 12 h6.5"/>` +
		`<path d="M4 18.5 h6.5"/>` +
		`<path d="M19.5 8.8 L12.8 12.6 L19.5 16.4 z" fill="currentColor" stroke="none"/>`)
	// IconGroupGear 分组设置齿轮：六齿描边圆环 + 中孔（crops/icon-gear.png；
	// 齿为 3.4 宽圆头短棒，视觉近似特写的圆齿轮廓）。
	IconGroupGear = iconSVG(`<path d="M12 5.8 V3.4 M17.4 8.9 L19.5 7.7 M17.4 15.1 L19.5 16.3 M12 18.2 V20.6 M6.6 15.1 L4.5 16.3 M6.6 8.9 L4.5 7.7" stroke-width="3.4"/>` +
		`<circle cx="12" cy="12" r="6.6"/>` +
		`<circle cx="12" cy="12" r="2.5"/>`)
	// IconGroupChat "消息"条目：圆形对话气泡左下小尾 + 内两横杠上长下短
	// （crops/icon-msg.png；旧 IconRailChat 为圆角方气泡无内杠，形状不一致故重绘）。
	IconGroupChat = iconSVG(`<circle cx="12.2" cy="11.4" r="7.3"/>` +
		`<path d="M7.2 17.1 L4.6 19.8 L8.3 19.3"/>` +
		`<path d="M8.8 9.6 h6.8"/>` +
		`<path d="M8.8 13 h3.7"/>`)
	// IconGroupUnread "未读"条目：圆弧开口朝右上、开口处一枚实心圆点，弧形
	// 左下带同款气泡小尾（crops/icon-unread.png 特写弧左下确有小尾）。
	IconGroupUnread = iconSVG(`<path d="M15.4 5.6 A7.3 7.3 0 1 0 19.1 10.5"/>` +
		`<path d="M6.6 16.9 L4.6 19.3 L8.2 19"/>` +
		`<circle cx="18.7" cy="5.9" r="1.9" fill="currentColor" stroke="none"/>`)
	// IconGroupFlag "标记"条目：旗杆下伸 + 右缘内凹燕尾横幅（crops/icon-flag.png；
	// 与旧 IconRailFlag 形状一致，改名复用）。
	IconGroupFlag = iconSVG(`<path d="M6 4 v17"/><path d="M6 5 h11 l-2.5 3.5 L17 12 H6"/>`)
	// IconGroupAt "@我"条目：@ 外圈 + 内圈 + 尾笔（crops/icon-at.png；
	// 与旧 IconRailAt 形状一致，改名复用；Composer 的 @ 别名同步迁移）。
	IconGroupAt = iconSVG(`<circle cx="12" cy="12" r="2.6"/><path d="M14.6 9.4 v4.4 a2.2 2.2 0 0 0 4.4 0 V12 a7 7 0 1 0 -2.8 5.6"/>`)
	// IconGroupTagArrow "标签"父项行的实心 ▼ 小三角（crops/icon-tag-arrow.png，
	// 墨迹约 4.5 DIP @ 渲染 14）；groupTagsOpen 时渲染层 Rotate(180) 翻转为 ▶。
	IconGroupTagArrow = iconSVG(`<path d="M8.1 9.9 L15.9 9.9 L12 14.6 z" fill="currentColor" stroke="none"/>`)
	// IconGroupP2P "单聊"条目：单人圆头圆肩描边（crops/icon-p2p.png；
	// 与导航"通讯录"IconNavPeople 单人形状一致，复用其符号）。
	IconGroupP2P = IconNavPeople
	// IconGroupMembers "群组"条目：双人前大后小（crops/icon-group.png；
	// 与旧 IconRailGroup 形状一致，改名复用）。
	IconGroupMembers = iconSVG(`<circle cx="9" cy="8.5" r="3"/><circle cx="16.5" cy="9.5" r="2.4"/><path d="M4 19.5 a5 5 0 0 1 10 0"/><path d="M16 15.5 a4.2 4.2 0 0 1 4.5 4"/>`)
	// IconGroupCloudDoc "云文档"条目：文档页两横杠 + 右下叠云（crops/icon-cloud.png；
	// 旧 IconRailDoc 为纯云形无文档页，形状不一致故重绘；云形取 IconTabCloud
	// 同族构造缩小右移）。
	IconGroupCloudDoc = iconSVG(`<rect x="6" y="3.5" width="11.5" height="16.5" rx="2"/>` +
		`<path d="M9 8 h5.8"/>` +
		`<path d="M9 11.3 h3.4"/>` +
		`<path d="M19.2 19.8 H15.8 a2.8 2.8 0 1 1 2.7 -3.6 h0.7 a1.8 1.8 0 1 1 0 3.6 Z"/>`)
	// IconGroupTopic "话题"条目：圆角方气泡左缘中部左向凸尾 + 内两短杠
	// （crops/icon-topic.png）。
	IconGroupTopic = iconSVG(`<path d="M9 5.6 h9 a2.4 2.4 0 0 1 2.4 2.4 v8 a2.4 2.4 0 0 1 -2.4 2.4 h-9 a2.4 2.4 0 0 1 -2.4 -2.4 v-1.4 L4.2 12.2 L6.6 10.4 V8 a2.4 2.4 0 0 1 2.4 -2.4 z"/>` +
		`<path d="M10.4 10.2 h5"/>` +
		`<path d="M10.4 13.6 h3.2"/>`)
	// IconGroupDone "已完成"条目：右上开口圆弧 + 对勾勾尾穿出开口
	// （crops/icon-done.png；旧 IconRailDone 为整圆内勾不穿出，形状不一致故重绘）。
	IconGroupDone = iconSVG(`<path d="M15.4 5.6 A7.3 7.3 0 1 0 19.1 10.5"/>` +
		`<path d="M8.1 12.3 l3.1 3.1 L19 5.3"/>`)
	// IconRailSync 云上传/同步形状：iter-009 引入，仍被文件卡云上传复用
	// （media_ui.go），保留原符号（分组面板不使用）。
	IconRailSync = iconSVG(`<path d="M6 8.5 a6.5 6.5 0 0 1 11.5 -1.5"/><path d="M17.5 3.5 V7 H14"/><path d="M18 15.5 a6.5 6.5 0 0 1 -11.5 1.5"/><path d="M6.5 20.5 V17 H10"/>`)

	// 详情头部工具图标（spec §5，iter-009 N-1 补齐 5 枚：搜索/音视频/
	// 添加成员/日历·叠加当天日期/…）。
	IconAddMember    = iconSVG(`<circle cx="9.5" cy="8.5" r="3.2"/><path d="M4 19.5 a5.5 5.5 0 0 1 11 0"/><path d="M18 8.5 v5"/><path d="M15.5 11 h5"/>`)
	IconToolCalendar = iconSVG(`<rect x="4" y="5.5" width="16" height="14" rx="2"/><path d="M8 3.5 v3.5"/><path d="M16 3.5 v3.5"/><path d="M4 10 h16"/>`)
	IconToolMore     = iconSVG(`<circle cx="5.5" cy="12" r="1.6" fill="currentColor" stroke="none"/><circle cx="12" cy="12" r="1.6" fill="currentColor" stroke="none"/><circle cx="18.5" cy="12" r="1.6" fill="currentColor" stroke="none"/>`)

	// 详情页签小图标（spec §5，iter-009 #10 静态骨架：文件=黄文件夹、
	// 云文档=蓝云朵，颜色经 theme.go TabFile/TabCloud 注入）。
	IconTabFile  = iconSVG(`<path d="M3.5 7 a2 2 0 0 1 2 -2 h4.2 l2 2.4 h6.8 a2 2 0 0 1 2 2 V16.5 a2 2 0 0 1 -2 2 h-13 a2 2 0 0 1 -2 -2 z"/>`)
	IconTabCloud = iconSVG(`<path d="M6.8 17.5 A4 4 0 0 1 7.2 10.3 A5.2 5.2 0 0 1 17 9.2 A3.4 3.4 0 0 1 16.7 17.5 z"/>`)

	// IconCloudDocAddTab 为官方 DocSpace 行操作“添加标签页”，path 取自
	// 7.65.8 shipped udIconsAll-2/d179301b3a.js 的 AddTagOutlined。
	IconCloudDocAddTab = officialIconSVG("0 0 24 24", `<path d="M21 5.969H3v11.81h8v1.97H3c-1.105 0-2-.882-2-1.97V5.97C1 4.88 1.895 4 3 4h18c1.105 0 2 .881 2 1.969v3.937h-2V5.969Z" fill="currentColor"/><path d="M18 11.992c-.552 0-1 .44-1 .984v2.835h-3.016c-.552 0-1 .44-1 .984s.448.985 1 .985H17v3.248c0 .544.448.985 1 .985s1-.441 1-.985V17.78h2.984c.553 0 1-.441 1-.985a.992.992 0 0 0-1-.984H19v-2.835a.992.992 0 0 0-1-.984ZM6 7.937c-.552 0-1 .44-1 .984s.448.985 1 .985h4c.552 0 1-.441 1-.985a.992.992 0 0 0-1-.984H6Z" fill="currentColor"/>`)

	// Composer 图标（spec §5：Aa/表情/@/截图/⊕/展开/发送/下拉箭头）。
	IconComposeFont  = iconSVG(`<path d="M6.5 17 L10 7.5 L13.5 17"/><path d="M7.8 13.8 h4.4"/><path d="M17 17 c-1.3 0 -2.3 -0.9 -2.3 -2.2 s1 -2.2 2.3 -2.2 s2.3 0.9 2.3 2.2 V17"/>`)
	IconComposeEmoji = iconSVG(`<circle cx="12" cy="12" r="8"/><path d="M9 9.8 v0.2"/><path d="M15 9.8 v0.2"/><path d="M8.5 14 a4.5 4.5 0 0 0 7 0"/>`)
	IconComposeAt    = IconGroupAt
	IconComposeShot  = iconSVG(`<path d="M4 8 V6 a2 2 0 0 1 2 -2 h2"/><path d="M16 4 h2 a2 2 0 0 1 2 2 v2"/><path d="M20 16 v2 a2 2 0 0 1 -2 2 h-2"/><path d="M8 20 H6 a2 2 0 0 1 -2 -2 v-2"/><circle cx="12" cy="12" r="2.5"/>`)
	// IconComposeScissors 对应当前官方输入框的剪刀图标（自绘近似）。
	IconComposeScissors = iconSVG(`<circle cx="6" cy="7" r="2.5"/><circle cx="6" cy="17" r="2.5"/><path d="M8.2 8.5 L20 19"/><path d="M8.2 15.5 L20 5"/>`)
	IconComposePlus     = iconSVG(`<circle cx="12" cy="12" r="8"/><path d="M12 8 v8"/><path d="M8 12 h8"/>`)
	IconComposeExpand   = iconSVG(`<path d="M14 4 h6 v6"/><path d="M20 4 l-6.5 6.5"/><path d="M10 20 H4 v-6"/><path d="M4 20 l6.5 -6.5"/>`)
	IconSend            = iconSVG(`<path d="M20 4 L3.5 11 l6.7 2.3 L12.5 20 z"/><path d="M20 4 l-9.8 9.3"/>`)
	IconChevronDown     = iconSVG(`<path d="M6.5 9.5 L12 15 l5.5 -5.5"/>`)

	// 输入框格式工具栏九项动作（iter-045，24px 网格自绘）。
	IconFormatBold      = iconSVG(`<path d="M7 4 h6 a4 4 0 0 1 0 8 H7 z"/><path d="M7 12 h7 a4 4 0 0 1 0 8 H7 z"/>`)
	IconFormatStrike    = iconSVG(`<path d="M8 19 L11 5 h3 a3.5 3.5 0 0 1 0 7 H9"/><path d="M5 12 h14"/>`)
	IconFormatItalic    = iconSVG(`<path d="M10 5 h7"/><path d="M7 19 h7"/><path d="M14 5 l-4 14"/>`)
	IconFormatUnderline = iconSVG(`<path d="M7 5 v6 a5 5 0 0 0 10 0 V5"/><path d="M5 20 h14"/>`)
	IconFormatOrdered   = iconSVG(`<path d="M10 6 h11"/><path d="M10 12 h11"/><path d="M10 18 h11"/><path d="M3 5 h2 v5"/><path d="M3 10 h3"/><path d="M3 14 c0 -1.5 3 -1.5 3 0 c0 1 -3 1.5 -3 3 h3"/>`)
	IconFormatBullet    = iconSVG(`<circle cx="4.5" cy="6" r="1.2" fill="currentColor" stroke="none"/><circle cx="4.5" cy="12" r="1.2" fill="currentColor" stroke="none"/><circle cx="4.5" cy="18" r="1.2" fill="currentColor" stroke="none"/><path d="M9 6 h11"/><path d="M9 12 h11"/><path d="M9 18 h11"/>`)
	IconFormatQuote     = iconSVG(`<path d="M5 11 h4 v7 H4 v-6 a7 7 0 0 1 6 -6.8"/><path d="M15 11 h4 v7 h-5 v-6 a7 7 0 0 1 6 -6.8"/>`)
	IconFormatLink      = iconSVG(`<path d="M10 14 l4 -4"/><path d="M8.5 15.5 l-1 1 a3.5 3.5 0 0 1 -5 -5 l3 -3 a3.5 3.5 0 0 1 5 0"/><path d="M15.5 8.5 l1 -1 a3.5 3.5 0 0 1 5 5 l-3 3 a3.5 3.5 0 0 1 -5 0"/>`)
	IconFormatCodeBlock = iconSVG(`<path d="M9 4 H6 v16 h3"/><path d="M15 4 h3 v16 h-3"/><path d="M10 9 l-2 3 2 3"/><path d="M14 9 l2 3 -2 3"/>`)
	// IconBadgeChevron 角标专用贴角小箭头（iter-009 C-3 截图右下角标）：
	// 普通下拉箭头（IconChevronDown）墨迹居中，Absolute 右下锚定后视觉仍
	// 偏上左；此件墨迹贴近视口右下，供角标右下角区定位。24px 网格 1.8 描
	// 边，仅作组合渲染的角标件。
	IconBadgeChevron = iconSVG(`<path d="M8 12 L15 19 L22 12"/>`)

	// 状态图标（spec §5：已读单勾/未读单勾占位/静音铃）。已读标记对照官方
	// 截图为单勾、外侧一圈细圆描边、无文字
	// （captures/ui-iter006/official-read-mark.png）。
	IconReadCheck = iconSVG(`<circle cx="12" cy="12" r="8"/><path d="M8.6 12.1 l2.3 2.3 L15.3 9.9"/>`)
	// iter-043 转发弹窗三个小图标（官方 ⇄ 切换、⇒ 机器人名片、✓ 复选勾）。
	IconForwardSwitch  = iconSVG(`<path d="M4.5 8.5 h12.5"/><path d="M14.3 5.8 L17 8.5 l-2.7 2.7"/><path d="M19.5 15.5 H7"/><path d="M9.7 12.8 L7 15.5 l2.7 2.7"/>`)
	IconForwardInfo    = iconSVG(`<circle cx="12" cy="12" r="8.2"/><path d="M12 11 v4.6"/><path d="M12 8.2 v0.1"/>`)
	IconForwardCheck   = iconSVG(`<path d="M5.5 12.5 l4 4 L18.5 7.5"/>`)
	IconForwardBack    = iconSVG(`<path d="M14.5 5.5 L8 12 l6.5 6.5"/>`)
	IconForwardChevron = iconSVG(`<path d="M9.5 6 L15.5 12 L9.5 18"/>`)
	IconForwardClose   = iconSVG(`<path d="M6 6 L18 18"/><path d="M18 6 L6 18"/>`)
	// IconSentCheck 是未读单勾占位（iter-010）：与 IconReadCheck 同勾形、
	// 去掉外圈细圆。官方未读形态无证据的推断占位，校准只改此 SVG。
	IconSentCheck = iconSVG(`<path d="M8.6 12.1 l2.3 2.3 L15.3 9.9"/>`)
	IconBellOff   = iconSVG(`<path d="M6 16 v-5 a6 6 0 0 1 12 0 v5 l1.5 2.5 H4.5 z"/><path d="M10.5 21 a1.8 1.8 0 0 0 3 0"/><path d="M4 4 l16 16"/>`)
	// IconFoldedTray 是“折叠的会话”入口行的收纳盒图标（iter-023 会话列表
	// 保真，24px 网格自绘；官方为蓝底白色收纳盒）。
	IconFoldedTray = iconSVG(`<path d="M5 6.5 a2 2 0 0 1 2 -2 h10 a2 2 0 0 1 2 2 v11 a2 2 0 0 1 -2 2 H7 a2 2 0 0 1 -2 -2 z"/><path d="M5 12 h4.2 l1.3 2 h2.9 l1.3 -2 H19"/>`)

	// 文件卡图标（spec §5：文档页/文件夹，iter-009 #14，官方白色文档页
	// + 折角与文件夹双图标布局，几何近似自绘）。
	// IconLinkCopy 链接卡复制按钮：双层描边方框（官方底行复制 glyph 近似）。
	IconLinkCopy   = iconSVG(`<path d="M8.5 8.5 h9 v9 h-9 z"/><path d="M6 14.5 V6 a1.5 1.5 0 0 1 1.5 -1.5 H15"/>`)
	IconFileDoc    = iconSVG(`<path d="M6.5 3.5 h7 L18 8 v11 a1.5 1.5 0 0 1 -1.5 1.5 h-10 A1.5 1.5 0 0 1 5 19 V5 a1.5 1.5 0 0 1 1.5 -1.5 z"/><path d="M13.5 3.5 V8 H18"/>`)
	IconFileFolder = iconSVG(`<path d="M4 7 a2 2 0 0 1 2 -2 h4 l2 2.5 h6 a2 2 0 0 1 2 2 V17 a2 2 0 0 1 -2 2 H6 a2 2 0 0 1 -2 -2 z"/>`)

	// 悬停工具条图标（对照官方截图 captures/ui-iter006/official-hover-*.png：
	// 点赞/引用/转发/收藏/更多，24px 网格 1.8 描边自绘，几何近似）。
	IconHoverLike    = iconSVG(`<path d="M7.5 10.5 V19.5"/><path d="M7.5 11 l3.1 -6 a1.9 1.9 0 0 1 3.5 1 l-0.9 3.5 h4.3 a2 2 0 0 1 2 2.4 l-1.1 5.2 a2 2 0 0 1 -2 1.4 H7.5"/>`)
	IconHoverQuote   = iconSVG(`<path d="M4.5 8 a2.5 2.5 0 0 1 2.5 -2.5 h10 a2.5 2.5 0 0 1 2.5 2.5 v6 a2.5 2.5 0 0 1 -2.5 2.5 h-6.5 l-3.5 3 v-3 a2.5 2.5 0 0 1 -2.5 -2.5 z"/><path d="M9 11 v0.1"/><path d="M12 11 v0.1"/><path d="M15 11 v0.1"/>`)
	IconHoverForward = iconSVG(`<path d="M5.5 19.5 v-4 a5.5 5.5 0 0 1 5.5 -5.5 h7"/><path d="M14.5 6.5 L18 9.9 l-3.5 3.4"/>`)
	IconHoverMark    = iconSVG(`<rect x="4.5" y="5" width="15" height="14" rx="2.5"/><path d="M8.5 9.5 h7"/><path d="M8.5 13 h4.5"/>`)
	IconHoverMore    = iconSVG(`<circle cx="6" cy="12" r="1.6" fill="currentColor" stroke="none"/><circle cx="12" cy="12" r="1.6" fill="currentColor" stroke="none"/><circle cx="18" cy="12" r="1.6" fill="currentColor" stroke="none"/>`)

	// iter-044 官方消息菜单图标。path 直接取自 7.65.8 shipped chunk，来源与
	// module/offset 见 docs/research/iter-044-message-menus-rea.md §6。
	IconMenuReaction    = officialIconSVG("0 0 54 60", `<path d="M12.62-5.89v-2.49h-4.4v-4.37H5.73v4.37H1.34v2.49h4.39v4.4h2.49v-4.4h4.4zM23.15 0v-18.64h-2.67l-3.64 3.14v2.96l3.64-3.2V0h2.67z" fill="currentColor"/>`)
	IconMenuReply       = officialIconSVG("0 0 24 24", `<path d="M6.5 9a1 1 0 0 0-1 1v1a1 1 0 0 0 1 1h1a1 1 0 0 0 1-1v-1a1 1 0 0 0-1-1h-1Zm5 0a1 1 0 0 0-1 1v1a1 1 0 0 0 1 1h1a1 1 0 0 0 1-1v-1a1 1 0 0 0-1-1h-1Zm4 1a1 1 0 0 1 1-1h1a1 1 0 0 1 1 1v1a1 1 0 0 1-1 1h-1a1 1 0 0 1-1-1v-1Z" fill="currentColor"/><path d="M23 4c0-1.1-.9-2-2-2H3c-1.1 0-2 .9-2 2v13.011c0 1.01.9 2 2 2h4.759L10.477 22c.505.502.84.631 1.523.7.414.007 1.05-.19 1.5-.7l2.741-2.989H21c1.1 0 2-.9 2-2V4ZM3 4h18v13.011h-5.5l-3.5 3.66-3.5-3.66H3V4Z" fill="currentColor"/>`)
	IconMenuForward     = officialIconSVG("0 0 24 24", `<path d="m12.016 7.51-.01-4.093c-.002-.891 1.07-1.343 1.702-.714 2.167 2.161 5.869 5.855 7.923 7.916a1.948 1.948 0 0 1-.003 2.762c-2.044 2.05-5.75 5.75-7.92 7.915-.63.63-1.704.178-1.702-.714l.01-4.067h-1.028c-3.989 0-7.01.802-8.845 3.158-.372.478-1.143.18-1.143-.425v-.402c0-6.16 4.932-11.335 11.016-11.335Zm0 2.006c-3.945 0-7.602 2.923-8.514 6.348 2.048-1.225 5.581-1.36 8.488-1.36H14V18l5.74-5.29a1 1 0 0 0 .03-1.443L14 5.501v4l-1.984.015Z" fill="currentColor"/>`)
	IconMenuMultiSelect = officialIconSVG("0 0 24 24", `<path d="M6.707 3.707a1 1 0 0 0-1.414-1.414L3 4.586l-.793-.793A1 1 0 0 0 .793 5.207l1.5 1.5a1 1 0 0 0 1.414 0l3-3ZM10 3a1 1 0 0 0 0 2h12a1 1 0 1 0 0-2H10Zm0 8a1 1 0 1 0 0 2h12a1 1 0 1 0 0-2H10Zm0 8a1 1 0 1 0 0 2h12a1 1 0 1 0 0-2H10Zm-3.293-.293a1 1 0 1 0-1.414-1.414L3 19.586l-.793-.793a1 1 0 0 0-1.414 1.414l1.5 1.5a1 1 0 0 0 1.414 0l3-3Zm0-8.914a1 1 0 0 1 0 1.414l-3 3a1 1 0 0 1-1.414 0l-1.5-1.5a1 1 0 1 1 1.414-1.414l.793.793 2.293-2.293a1 1 0 0 1 1.414 0Z" fill="currentColor"/>`)
	IconMenuFlag        = officialIconSVG("0 0 24 24", `<path d="M5 15h15.415a1.5 1.5 0 0 0 1.303-2.244l-2.434-4.26a1 1 0 0 1 0-.992l2.434-4.26A1.5 1.5 0 0 0 20.415 1H5a2 2 0 0 0-2 2v19a1 1 0 0 0 2 .003V15Zm0-2V3h14.577c-.416.739-1.648 2.72-2.42 3.954a2.005 2.005 0 0 0-.017 2.103L19.53 13H5Z" fill="currentColor"/>`)
	IconMenuPin         = officialIconSVG("0 0 24 24", `<path d="M6.32 1.5c-.625 0-1.022.478-1.022 1.03 0 .534.487.973 1.022.97l1.692.003v4.526c0 .134-.113.264-.208.36l-4.156 4.77a.508.508 0 0 0-.147.358l-.001.803a1 1 0 0 0 1.01 1.012l6.482.001.007 6.6a1 1 0 0 0 1 .998h.021a1 1 0 0 0 1-1v-6.597l6.48-.002c.55 0 1-.452.999-1.012l.001-.804a.51.51 0 0 0-.15-.36l-4.144-4.769c-.092-.092-.186-.221-.186-.356V3.505l1.69-.005c.71 0 1.024-.603 1.024-.98 0-.616-.484-1.02-1.024-1.02H6.32Zm3.737 2.002L14.06 3.5l.006 5.419 3.826 4.416-11.698-.003L10.06 8.9l-.003-5.398Z" fill="currentColor"/>`)
	IconMenuPinFilled   = officialIconSVG("0 0 24 24", `<path d="M5.298 2.45c0-.552.397-1.03 1.022-1.03h11.39c.54 0 1.024.404 1.024 1.02 0 .376-.314.98-1.024.98l-1.69.005v4.526c0 .135.094.264.186.356l4.145 4.77a.51.51 0 0 1 .149.36l-.001.803a1.005 1.005 0 0 1-.999 1.012l-6.48.002v6.597a1 1 0 0 1-1 1h-.021a1 1 0 0 1-1-.999l-.007-6.599-6.482-.001A1 1 0 0 1 3.5 14.24v-.803a.513.513 0 0 1 .148-.359l4.156-4.77c.095-.095.207-.225.207-.359V3.423L6.32 3.42c-.535.003-1.022-.436-1.022-.97Z" fill="currentColor"/>`)
	IconMenuCopyLink    = officialIconSVG("0 0 24 24", `<path d="M4.15 1.7h14.894a2 2 0 0 1 2 2v2.014h-2V3.7H4.15v14.895h2.543v2H4.15a2 2 0 0 1-2-2V3.7a2 2 0 0 1 2-2Zm17.57 5.954c1.9 1.594 2.296 4.415.703 6.313l-.443.528a1 1 0 1 1-1.532-1.286l.443-.528c.81-.965.687-2.536-.456-3.495-1.142-.959-2.71-.808-3.521.158l-2.487 2.963c-.638.761-.552 2.019.374 2.795l.675.567A1 1 0 1 1 14.19 17.2l-.675-.567c-1.683-1.412-2.04-3.919-.62-5.612l2.487-2.963c1.592-1.899 4.439-2 6.339-.405Zm-5.697 13.942c-1.593 1.898-4.44 1.999-6.34.404-1.9-1.594-2.294-4.415-.702-6.313l.443-.527a1 1 0 1 1 1.532 1.285l-.443.528c-.81.966-.687 2.537.456 3.495 1.143.96 2.711.808 3.521-.158l2.487-2.963c.639-.761.552-2.018-.373-2.795l-.676-.566a1 1 0 1 1 1.286-1.533l.675.567c1.683 1.412 2.04 3.92.62 5.613l-2.486 2.963Z" fill="currentColor"/>`)
	IconMenuTranslate   = officialIconSVG("0 0 24 24", `<path d="M18.656 9.5h1.47a8.504 8.504 0 0 0-16.252 0H1.799c1.122-4.592 5.264-8 10.201-8 4.938 0 9.079 3.408 10.2 8h1.644a.16.16 0 0 1 .156.162.166.166 0 0 1-.046.115l-2.539 2.652a.226.226 0 0 1-.33 0l-2.54-2.652a.167.167 0 0 1 0-.23.152.152 0 0 1 .11-.047Zm-13.312 5h-1.47a8.504 8.504 0 0 0 16.252 0h2.075c-1.122 4.592-5.264 8-10.201 8s-9.079-3.408-10.2-8H.155a.152.152 0 0 1-.11-.048.168.168 0 0 1 0-.23l2.539-2.65a.226.226 0 0 1 .33 0l2.54 2.65a.169.169 0 0 1 .045.116.16.16 0 0 1-.156.162Z" fill="currentColor"/><path d="M13.015 7.5H11.01l-3.51 9h2.016l1.025-2.484H13.4l1.116 2.484H16.5l-3.485-9ZM12.93 12h-1.873l.958-2.52.915 2.52Z" fill="currentColor"/>`)
	IconMenuDelete      = officialIconSVG("0 0 24 24", `<path d="M8 4a2 2 0 0 1 2-2h4a2 2 0 0 1 2 2h5a1 1 0 1 1 0 2h-1v14a2 2 0 0 1-2 2H6a2 2 0 0 1-2-2V6H3a1 1 0 0 1 0-2h5ZM6 6v14h12V6H6Zm4 3a1 1 0 0 1 1 1v6a1 1 0 1 1-2 0v-6a1 1 0 0 1 1-1Zm4 0a1 1 0 0 1 1 1v6a1 1 0 1 1-2 0v-6a1 1 0 0 1 1-1Z" fill="currentColor"/>`)
	IconMenuTodo        = officialIconSVG("0 0 24 24", `<path d="M20.2 3.63a1 1 0 0 0-1.415 0L6.05 16.367a1 1 0 0 0 0 1.414l2.83 2.829a1 1 0 0 0 1.414 0L23.028 7.873a1 1 0 0 0 0-1.414L20.2 3.631ZM4.636 7.88a1 1 0 0 0-1.414 0L.393 10.71a1 1 0 0 0 0 1.414l2.829 2.829a1 1 0 0 0 1.414 0l2.829-2.829a1 1 0 0 0 0-1.414L4.636 7.881Z" fill="currentColor"/>`)
	IconMenuDeriveToDoc = officialIconSVG("0 0 24 24", `<path d="M4 3h12.595c.93 0 1.806.355 2.439.96A3.07 3.07 0 0 1 20 6.176V21H7.405a3.53 3.53 0 0 1-2.439-.96A3.068 3.068 0 0 1 4 17.823V3ZM3 1a1 1 0 0 0-1 1v15.823c0 1.373.57 2.69 1.583 3.66A5.529 5.529 0 0 0 7.405 23H21a1 1 0 0 0 1-1V6.176a5.07 5.07 0 0 0-1.583-3.66A5.53 5.53 0 0 0 16.595 1H3Z" fill="currentColor"/><path d="M6.75 8a1 1 0 0 1 1-1h8.5a1 1 0 1 1 0 2h-8.5a1 1 0 0 1-1-1Zm0 4a1 1 0 0 1 1-1h8.5a1 1 0 1 1 0 2h-8.5a1 1 0 0 1-1-1Zm0 4a1 1 0 0 1 1-1h4.5a1 1 0 1 1 0 2h-4.5a1 1 0 0 1-1-1Z" fill="currentColor"/>`)
	IconMenuQuickApp    = officialIconSVG("0 0 24 24", `<path d="M4 2c-1.1 0-2 .9-2 2v5c0 1.1.9 2 2 2h5c1.1 0 2-.9 2-2V4c0-1.1-.9-2-2-2H4Zm0 2h5v5H4V4Zm9 0c0-1.1.9-2 2-2h5c1.1 0 2 .9 2 2v5c0 1.1-.9 2-2 2h-5c-1.1 0-2-.9-2-2V4Zm7 0h-5v5h5V4Zm-7 11c0-1.1.9-2 2-2h5c1.1 0 2 .9 2 2v5c0 1.1-.9 2-2 2h-5c-1.1 0-2-.9-2-2v-5Zm7 0h-5v5h5v-5ZM2 15c0-1.1.9-2 2-2h5c1.1 0 2 .9 2 2v5c0 1.1-.9 2-2 2H4c-1.1 0-2-.9-2-2v-5Zm7 0H4v5h5v-5Z" fill="currentColor"/>`)
	IconMenuViewInChat  = officialIconSVG("0 0 24 24", `<path d="m12.986 11-2.132-2.131a.996.996 0 0 1 .007-1.408.996.996 0 0 1 1.407-.007l4.207 4.207a.5.5 0 0 1 0 .707l-4.188 4.187a1 1 0 0 1-1.414-1.414L13.014 13H3a1 1 0 1 1 0-2h9.986ZM4 4v5H2V3.999C2 2.894 2.895 2 4 2h16a2 2 0 0 1 2 2v16a2 2 0 0 1-2 2H4a2 2 0 0 1-2-2v-5h2v5h16V4H4Z" fill="currentColor"/>`)
	IconMenuUnpin       = officialIconSVG("0 0 24 24", `<path d="M2.205 1.193a1 1 0 0 0 0 1.414l19.092 19.092a1 1 0 0 0 1.415-1.414L3.62 1.193a1 1 0 0 0-1.415 0Zm1.443 11.965 3.239-3.717 1.443 1.443-2.135 2.448 4.584.001 2.241 2.24v6.358a1 1 0 0 1-1 1h-.021a1 1 0 0 1-1-.999l-.007-6.599-6.482-.001A1 1 0 0 1 3.5 14.32v-.803c0-.134.053-.264.148-.359Zm14.245.177h-.034l1.948 1.948a1.01 1.01 0 0 0 .692-.963v-.804a.51.51 0 0 0-.149-.36l-4.144-4.769c-.092-.092-.186-.221-.186-.356V3.505l1.69-.005c.71 0 1.024-.604 1.024-.98 0-.617-.484-1.02-1.024-1.02H6.32c-.094 0-.182.01-.265.03l4.003 4.004-.001-2.032L14.06 3.5l.006 5.419 3.826 4.416Z" fill="currentColor"/>`)
	IconMenuCancelTop   = officialIconSVG("0 0 24 24", `<path d="M6.243 3 4.536 1.293A3.024 3.024 0 0 0 4.196 1H21a1 1 0 1 1 0 2H6.243Zm-3.121-.293a.997.997 0 0 0-1.415 0 1 1 0 0 0 0 1.414l18.385 18.385a1 1 0 0 0 1.414-1.414L3.122 2.707Zm2.55 8.207-1.379 1.379a1 1 0 1 0 1.414 1.414l1.379-1.379-1.414-1.414ZM11 22v-5.757l2 2V22a1 1 0 1 1-2 0ZM9.914 6.672 13 9.757V8.414l5.293 5.293a1 1 0 0 0 1.414-1.414l-7-7a1 1 0 0 0-1.414 0L9.914 6.672Z" fill="currentColor"/>`)
	IconMenuWarning     = officialIconSVG("0 0 24 24", `<path d="M12 21a9 9 0 1 1 0-18 9 9 0 0 1 0 18Zm0 2c6.075 0 11-4.925 11-11S18.075 1 12 1 1 5.925 1 12s4.925 11 11 11Z" fill="currentColor"/><path d="M12 7a1 1 0 0 0-1 1v5a1 1 0 1 0 2 0V8a1 1 0 0 0-1-1Zm0 8a1 1 0 1 0 0 2 1 1 0 0 0 0-2Z" fill="currentColor"/>`)

	// iter-042 选择工具条图标（spec §5 口径：自绘近似，禁止提取官方素材；
	// 按钮集合按官方 AI 划词工具栏照片+设置页 i18n 取证：AI 搜索/翻译/解释/
	// 保存/复制，design/report 记录出处。官方图标为彩色系（AiSearchColorful
	// 紫/AiExplainColorful 绿），工具条内按照片呈单色描边，故按官方形态
	// 自绘单色近似）。
	IconSelCopy      = iconSVG(`<rect x="9" y="9" width="10.5" height="10.5" rx="2"/><path d="M6.5 15 H5.5 A1.5 1.5 0 0 1 4 13.5 V5.5 A1.5 1.5 0 0 1 5.5 4 H13.5 A1.5 1.5 0 0 1 15 5.5 V6.5"/>`)
	IconSelAiSearch  = iconSVG(`<circle cx="10.5" cy="10.5" r="6"/><path d="M15.2 15.2 L20 20"/><path d="M18.5 3.5 v4 M16.5 5.5 h4" stroke-width="1.4"/>`)
	IconSelTranslate = iconSVG(`<circle cx="12" cy="12" r="8.2"/><path d="M8.6 15.5 L11.4 8.5 L14.2 15.5"/><path d="M9.6 13.2 h3.6"/>`)
	IconSelExplain   = iconSVG(`<path d="M4.5 7 a2.5 2.5 0 0 1 2.5 -2.5 h10 a2.5 2.5 0 0 1 2.5 2.5 v6.5 a2.5 2.5 0 0 1 -2.5 2.5 h-6.2 l-3.6 3 v-3 H7 a2.5 2.5 0 0 1 -2.5 -2.5 z"/><path d="M10.6 9.6 a1.5 1.5 0 1 1 2.1 1.5 c-0.5 0.2 -0.7 0.5 -0.7 1 v0.2"/><path d="M12 14.6 v0.1"/>`)
	IconSelSave      = iconSVG(`<path d="M6.5 4.5 h11 v15 l-5.5 -4.2 -5.5 4.2 z"/>`)
)

// allIcons 汇集全部自绘图标，供锚定测试与渲染冒烟遍历。
func allIcons() map[string]*ui.SVG {
	return map[string]*ui.SVG{
		"nav.message":   IconNavMessage,
		"nav.qa":        IconNavQA,
		"nav.meeting":   IconNavMeeting,
		"nav.calendar":  IconNavCal,
		"nav.docs":      IconNavDocs,
		"nav.sheets":    IconNavSheets,
		"nav.workbench": IconNavBench,
		"nav.people":    IconNavPeople,
		"nav.plane":     IconNavPlane,
		"nav.more":      IconNavMore,
		"nav.approve":   IconNavApprove,
		"nav.plus":      IconPlus,
		"nav.search":    IconSearch,
		// 通讯录入口图标（iter-019）。
		"contacts.organization": IconContactsOrganization,
		"contacts.external":     IconContactsExternal,
		"contacts.new":          IconContactsNew,
		"contacts.star":         IconContactsStar,
		"contacts.mail":         IconContactsMail,
		"contacts.groups":       IconContactsGroups,
		"contacts.helpdesk":     IconContactsHelpdesk,
		// 分组面板图标（iter-017）。
		"group.toggle-closed":      IconGroupToggleClosed,
		"group.toggle-open":        IconGroupToggleOpen,
		"group.gear":               IconGroupGear,
		"group.chat":               IconGroupChat,
		"group.unread":             IconGroupUnread,
		"group.flag":               IconGroupFlag,
		"group.at":                 IconGroupAt,
		"group.tag-arrow":          IconGroupTagArrow,
		"group.p2p":                IconGroupP2P,
		"group.members":            IconGroupMembers,
		"group.cloud-doc":          IconGroupCloudDoc,
		"group.topic":              IconGroupTopic,
		"group.done":               IconGroupDone,
		"file.cloudsync":           IconRailSync,
		"tool.addmember":           IconAddMember,
		"tool.calendar":            IconToolCalendar,
		"tool.more":                IconToolMore,
		"tab.file":                 IconTabFile,
		"tab.cloud":                IconTabCloud,
		"clouddocs.addtab":         IconCloudDocAddTab,
		"compose.font":             IconComposeFont,
		"compose.emoji":            IconComposeEmoji,
		"compose.at":               IconComposeAt,
		"compose.shot":             IconComposeShot,
		"compose.scissors":         IconComposeScissors,
		"compose.format.bold":      IconFormatBold,
		"compose.format.strike":    IconFormatStrike,
		"compose.format.italic":    IconFormatItalic,
		"compose.format.underline": IconFormatUnderline,
		"compose.format.ordered":   IconFormatOrdered,
		"compose.format.bullet":    IconFormatBullet,
		"compose.format.quote":     IconFormatQuote,
		"compose.format.link":      IconFormatLink,
		"compose.format.codeblock": IconFormatCodeBlock,
		"compose.plus":             IconComposePlus,
		"compose.expand":           IconComposeExpand,
		"compose.send":             IconSend,
		"compose.chevron":          IconChevronDown,
		"compose.badgechevron":     IconBadgeChevron,
		"status.readcheck":         IconReadCheck,
		"status.sentcheck":         IconSentCheck,
		"status.belloff":           IconBellOff,
		"chat.folded":              IconFoldedTray,
		"file.doc":                 IconFileDoc,
		"file.folder":              IconFileFolder,
		"hover.like":               IconHoverLike,
		"hover.quote":              IconHoverQuote,
		"hover.forward":            IconHoverForward,
		"hover.mark":               IconHoverMark,
		"hover.more":               IconHoverMore,
		"menu.reaction":            IconMenuReaction,
		"menu.reply":               IconMenuReply,
		"menu.forward":             IconMenuForward,
		"menu.multi-select":        IconMenuMultiSelect,
		"menu.flag":                IconMenuFlag,
		"menu.pin":                 IconMenuPin,
		"menu.pin-filled":          IconMenuPinFilled,
		"menu.copy-link":           IconMenuCopyLink,
		"menu.translate":           IconMenuTranslate,
		"menu.delete":              IconMenuDelete,
		"menu.todo":                IconMenuTodo,
		"menu.derive-doc":          IconMenuDeriveToDoc,
		"menu.quick-app":           IconMenuQuickApp,
		"menu.view-in-chat":        IconMenuViewInChat,
		"menu.unpin":               IconMenuUnpin,
		"menu.cancel-top":          IconMenuCancelTop,
		"menu.warning":             IconMenuWarning,
	}
}
