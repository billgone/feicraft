package app

import (
	"context"
	"strings"
	"testing"
	"time"

	coremodel "github.com/billgone/feicraft/internal/model"
	uimodel "github.com/billgone/feicraft/internal/ui/model"

	"github.com/egoist/mygo/ui"
)

// iter-017 会话分组面板 E2E（ui.Tester headless，需求 AC-1..AC-8）。
// 固定时钟 + ReduceMotion，禁真实等待；headless Click 不走完整指针命中时序
// （iter-014 教训），悬停相关断言先 Move 建立悬停帧。
// 窗口统一 1280×800：外层 Split SecondMin 已上调 778（设计 §6），960 默认
// 窗宽会视觉压缩导航列，1280 下不影响面板与列表几何断言。
// 夹具经生产消息通道注入（app 包无法直写控制器私有登记项）：
// 甲群(群组,未读1,@我) 乙聊(单聊,未读1) 丙群(群组,未读1) 丁话(话题,已读)
// 戊聊(单聊,已读,选中)。计数期望：消息 4 / 未读 4 / @我 1，其余恒 0 不渲染。

// groupPanelNow 分组面板测试注入时钟。
var groupPanelNow = time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)

// groupPanelClient 在通用假客户端之上定制 cmd 64 会话名解析，返回夹具名。
type groupPanelClient struct {
	messageListClient
}

func (c *groupPanelClient) PullChats(_ context.Context, ids []string) ([]coremodel.ChatInfo, error) {
	names := map[string]string{"oc_a": "甲群", "oc_b": "乙聊", "oc_c": "丙群", "oc_d": "丁话", "oc_e": "戊聊"}
	out := make([]coremodel.ChatInfo, 0, len(ids))
	for _, id := range ids {
		out = append(out, coremodel.ChatInfo{ID: id, Name: names[id]})
	}
	return out, nil
}

// newGroupPanelTester 构造挂载生产主视图的 headless 测试窗（1280×800）。
// reduceMotion 缺省真（既有 E2E 均为即达路径）；复验 D1 动画测试传 false
// 沿 Advance 逐帧驱动真实缓动。
func newGroupPanelTester(t *testing.T, a *App, reduceMotion ...bool) *ui.Tester {
	t.Helper()
	reduce := len(reduceMotion) == 0 || reduceMotion[0]
	return ui.NewTesterWith(a.NativeView(), 1280, 800, ui.TesterOptions{
		Dark:        true,
		Now:         groupPanelNow,
		Preferences: ui.Preferences{ReduceMotion: reduce},
	})
}

// newGroupPanelApp 构造已注入分组夹具的生产 App（含控制器与测试窗）。
func newGroupPanelApp(t *testing.T, reduceMotion ...bool) (*App, *uimodel.Controller, *ui.Tester) {
	t.Helper()
	client := &groupPanelClient{messageListClient: messageListClient{
		messages: make(chan coremodel.Message, 8), state: coremodel.Disconnected,
	}}
	controller := uimodel.NewController(uimodel.ControllerConfig{
		Authenticator: messageListAuth{},
		NewClient:     func(coremodel.SessionData) (uimodel.Client, error) { return client, nil },
	})
	t.Cleanup(func() { _ = controller.Close() })
	if err := controller.LoginWith(context.Background(), func(context.Context) (coremodel.SessionData, error) {
		return coremodel.SessionData{User: coremodel.User{ID: "ou_me", Name: "我"}, AppKey: "test-app", WebAppID: "161471", DeviceID: "test-device"}, nil
	}); err != nil {
		t.Fatal(err)
	}
	a, err := NewWithController(Config{}, controller)
	if err != nil {
		t.Fatal(err)
	}
	tester := newGroupPanelTester(t, a, reduceMotion...)
	// 连接后经生产消息通道注入夹具：戊聊最先到达成为活动会话（已读）。
	client.state = coremodel.Connected
	if err := tester.Click("连接"); err != nil {
		t.Fatal(err)
	}
	waitMessageListState(t, tester, controller, func(s uimodel.State) bool { return s.Connection == coremodel.Connected && !s.Busy })
	// 戊聊（单聊，已读，选中）：首条消息创建条目并自动选中；甲/乙/丙/丁均
	// 计 1 条未读（非活动会话首条消息必未读），合计未读 4。
	client.messages <- coremodel.Message{ID: "om_e", ChatID: "oc_e", SenderID: "ou_peer_e", SenderName: "戊聊对端",
		Text: "戊聊消息", P2P: true, ChatType: coremodel.ChatTypeP2P, Position: 1,
		CreatedAt: groupPanelNow.Add(-4 * time.Hour)}
	waitMessageListState(t, tester, controller, func(s uimodel.State) bool { return len(s.Chats) == 1 && s.ActiveChatID == "oc_e" })
	// 甲群（群组，未读 1，@我）。
	client.messages <- coremodel.Message{ID: "om_a", ChatID: "oc_a", SenderID: "ou_peer_a", SenderName: "甲群成员",
		Text: "甲群消息", ChatType: coremodel.ChatTypeGroup, AtMe: true, Position: 1,
		CreatedAt: groupPanelNow.Add(-30 * time.Minute)}
	// 乙聊（单聊，未读 1）。
	client.messages <- coremodel.Message{ID: "om_b", ChatID: "oc_b", SenderID: "ou_peer_b", SenderName: "乙聊对端",
		Text: "乙聊消息", P2P: true, ChatType: coremodel.ChatTypeP2P, Position: 1,
		CreatedAt: groupPanelNow.Add(-time.Hour)}
	waitMessageListState(t, tester, controller, func(s uimodel.State) bool { return len(s.Chats) == 3 })
	// 丙群（群组，未读 1）。
	client.messages <- coremodel.Message{ID: "om_c", ChatID: "oc_c", SenderID: "ou_peer_c", SenderName: "丙群成员",
		Text: "丙群消息", ChatType: coremodel.ChatTypeGroup, Position: 1,
		CreatedAt: groupPanelNow.Add(-2 * time.Hour)}
	// 丁话（话题群，未读 1）。
	client.messages <- coremodel.Message{ID: "om_d", ChatID: "oc_d", SenderID: "ou_peer_d", SenderName: "丁话成员",
		Text: "丁话消息", ChatType: coremodel.ChatTypeTopicGroup, Position: 1,
		CreatedAt: groupPanelNow.Add(-3 * time.Hour)}
	// 等夹具齐：5 条目、活动会话保持戊聊、名称批量解析完成（列表显示群名）。
	waitMessageListState(t, tester, controller, func(s uimodel.State) bool {
		if len(s.Chats) != 5 || s.ActiveChatID != "oc_e" {
			return false
		}
		for _, entry := range s.Chats {
			if entry.Name == "" {
				return false
			}
		}
		return true
	})
	return a, controller, tester
}

// panelRegionNode 在无障碍树中查找面板列区域（X ≥ 导航列+分隔线）内首个
// 匹配节点：精确同名，或"基础名+空格+计数"前缀（面板行无障碍名带计数且
// 计数随过滤集变化）。导航列存在同名条目（"消息""云文档"），必须按区域
// 限定；AccessAll 按树序返回，面板行先于列表头部同名文本，取首枚即
// 自上而下语义。
func panelRegionNode(t *testing.T, tester *ui.Tester, name string) (ui.AccessInfo, bool) {
	t.Helper()
	const panelX = float32(NavWidth + NavDividerWidth)
	for _, info := range tester.AccessAll() {
		if info.Bounds.X < panelX {
			continue
		}
		if info.Name == name || strings.HasPrefix(info.Name, name+" ") {
			return info, true
		}
	}
	return ui.AccessInfo{}, false
}

// clickPanelRow 点击面板列区域内指定条目（按条目基础名定位：面板行无障碍
// 名带计数且计数随过滤集变化，行内文本节点的中心同样落在行热区内；区域
// 限定避开导航列同名条目的命中歧义）。先 Move 到目标中心建立悬停帧，
// 按下与释放各占一帧——headless 指针无完整命中时序，同帧 Down+Up 不注册
// ButtonBase.Clicked（iter-014 教训的按压帧版本）。
func clickPanelRow(t *testing.T, tester *ui.Tester, name string) {
	t.Helper()
	info, ok := panelRegionNode(t, tester, name)
	if !ok {
		t.Fatalf("分组面板缺少条目 %q: %v", name, tester.Texts())
	}
	cx, cy := info.Bounds.X+info.Bounds.W/2, info.Bounds.Y+info.Bounds.H/2
	// headless 指针无完整命中时序：Move 建立悬停帧后，按下与释放各占一帧
	// 才会注册为点击（同帧 Down+Up 的 ClickAt 不触发 ButtonBase.Clicked）。
	tester.Move(cx, cy)
	tester.Frame()
	tester.Press(cx, cy)
	tester.Frame()
	tester.Release(cx, cy)
	tester.Frame()
}

// groupRowOrder 断言面板 10 条目在无障碍树中自上而下严格递增（顺序固定，
// 需求 R3；有计数的条目无障碍名带计数）。
func groupRowOrder(t *testing.T, tester *ui.Tester) {
	t.Helper()
	names := []string{"消息 4", "未读 4", "标记", "@我 1", "标签", "单聊", "群组", "云文档", "话题", "已完成"}
	lastY := float32(-1)
	for _, name := range names {
		info, ok := panelRegionNode(t, tester, name)
		if !ok {
			t.Fatalf("分组面板缺少条目 %q: %v", name, tester.Texts())
		}
		if info.Bounds.Y <= lastY {
			t.Fatalf("分组条目顺序不符官方：%q Y=%.1f 应在上一枚 (%.1f) 之下", name, info.Bounds.Y, lastY)
		}
		lastY = info.Bounds.Y
	}
}

// TestGroupPanelDefaultsClosed AC-1/AC-2：默认收起态——无面板、头部 ▶ 切换
// 图标（无障碍名"分组切换"）存在；点击展开后面板头部三要素（◀"收起分组"、
// "分组"、"分组设置"齿轮置灰占位）齐全、10 条目顺序与计数正确、"消息"行
// 选中药丸、列表头部图标消失；再点收起复原。
func TestGroupPanelDefaultsClosed(t *testing.T) {
	a, _, tester := newGroupPanelApp(t)
	tester.Frame()
	// 收起态：面板不存在；旧图标栏"动态"占位也不复存在（官方收起态无图标条）。
	if _, ok := tester.Access("收起分组"); ok {
		t.Fatal("收起态不应渲染面板头部收起按钮")
	}
	if _, ok := tester.Access("分组设置"); ok {
		t.Fatal("收起态不应渲染面板齿轮占位")
	}
	if _, ok := tester.Access("动态"); ok {
		t.Fatalf("旧 53px 图标条应已移除: %v", tester.Texts())
	}
	toggle, ok := tester.Access("分组切换")
	if !ok {
		t.Fatalf("收起态头部缺少分组切换按钮: %v", tester.Texts())
	}
	// 头部几何：切换图标左缘 ≈ 列表列起点(199) + 15（官方实测 @x15）。
	if d := toggle.Bounds.X + 4 - float32(NavWidth+NavDividerWidth+15); d < -1 || d > 1 {
		t.Fatalf("头部切换图标位置 = %.1f，期望 %.1f（左缘 x15）", toggle.Bounds.X+4, float32(NavWidth+NavDividerWidth+15))
	}
	// 展开。
	if err := tester.Click("分组切换"); err != nil {
		t.Fatalf("点击分组切换失败: %v", err)
	}
	tester.Frame()
	if !a.groupPanelOpen {
		t.Fatal("点击后面板未展开")
	}
	if _, ok := tester.Access("分组切换"); ok {
		t.Fatal("展开态列表头部不应再渲染切换图标")
	}
	if _, ok := tester.Access("收起分组"); !ok {
		t.Fatal("展开态面板头部缺少收起按钮")
	}
	gear, ok := tester.Access("分组设置")
	if !ok || !gear.Disabled {
		t.Fatalf("齿轮应为置灰占位: ok=%v info=%+v", ok, gear)
	}
	groupRowOrder(t, tester)
	// "消息"行选中药丸：满槽 164 宽（178 − 2×7），底色 GroupSelectedBg。
	pill, ok := panelRegionNode(t, tester, "消息 4")
	if !ok {
		t.Fatal("缺少消息行")
	}
	if d := pill.Bounds.X - float32(NavWidth+NavDividerWidth+GroupRowInset); d < -1 || d > 1 {
		t.Fatalf("选中药丸左缘 = %.1f，期望 %.1f（面板内边 7）", pill.Bounds.X, float32(NavWidth+NavDividerWidth+GroupRowInset))
	}
	// Access Bounds 为含外边距的布局框，药丸实际宽度（164）用像素采样钉住：
	// 右缘内 2px 命中选中底色、右缘外 2px 为面板背景。
	img := tester.Image()
	cy := int(pill.Bounds.Y + pill.Bounds.H/2)
	inBand := ui.Rect{X: pill.Bounds.X + float32(GroupPanelWidth-2*GroupRowInset) - 2, Y: float32(cy), W: 1, H: 1}
	if countPixelsOfColor(img, inBand, darkPalette.GroupSelectedBg, 4) != 1 {
		t.Fatal("选中药丸右缘内像素非 GroupSelectedBg")
	}
	outBand := ui.Rect{X: pill.Bounds.X + float32(GroupPanelWidth-GroupRowInset) + 2, Y: float32(cy), W: 1, H: 1}
	if countPixelsOfColor(img, outBand, darkPalette.GroupSelectedBg, 4) != 0 {
		t.Fatalf("选中药丸右缘外像素仍为选中底色（药丸宽度超出 %d）", GroupPanelWidth-2*GroupRowInset)
	}
	if n := countPixelsOfColor(img, pill.Bounds, darkPalette.GroupSelectedBg, 4); n < 1000 {
		t.Fatalf("选中药丸底色非 GroupSelectedBg（匹配像素 = %d）", n)
	}
	// 展开态列表头部仅标题（"分组切换"不再渲染，上面已断言）。
	// 收起复原。
	if err := tester.Click("收起分组"); err != nil {
		t.Fatalf("点击收起分组失败: %v", err)
	}
	tester.Frame()
	if a.groupPanelOpen {
		t.Fatal("再点后面板未收起")
	}
	if _, ok := tester.Access("分组切换"); !ok {
		t.Fatal("收起后头部切换图标未恢复")
	}
	if _, ok := tester.Access("分组设置"); ok {
		t.Fatal("收起后面板未移除")
	}
}

// TestGroupPanelSwitchFilters AC-5/AC-6：切换未读/群组/@我/单聊/话题列表按
// R4 过滤、高亮移动、排序不变；标记/云文档/已完成/标签如实空态；详情选中
// 全程不变（R6）。
func TestGroupPanelSwitchFilters(t *testing.T) {
	a, _, tester := newGroupPanelApp(t)
	tester.Frame()
	if err := tester.Click("分组切换"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	// 会话行的无障碍名是整行组合文本（头像字+标题+预览+时间+徽标），
	// 标题可见性用 Find（精确文本匹配）断言；标题文本唯一（预览为
	// "发送者：内容"整段文本，不与标题同名）。
	assertChatVisible := func(name string, want bool) {
		t.Helper()
		_, ok := tester.Find(name)
		if want && !ok {
			t.Fatalf("过滤后列表缺少 %q: %v", name, tester.Texts())
		}
		if !want && ok {
			t.Fatalf("过滤后列表不应包含 %q", name)
		}
	}
	assertActive := func() {
		t.Helper()
		if got := a.nativeState().activeChatID; got != "oc_e" {
			t.Fatalf("详情选中被过滤改变: %q", got)
		}
	}
	steps := []struct {
		row     string
		visible []string
		hidden  []string
		empty   bool
	}{
		// 活动会话戊聊留在详情区头部，列表级缺席用非活动会话断言。
		// 夹具甲/乙/丙/丁均计 1 条未读：未读集 = 四者，戊聊（已读）不在。
		{row: "未读", visible: []string{"甲群", "乙聊", "丙群", "丁话"}, hidden: nil},
		{row: "群组", visible: []string{"甲群", "丙群"}, hidden: []string{"乙聊", "丁话"}},
		{row: "@我", visible: []string{"甲群"}, hidden: []string{"乙聊", "丙群", "丁话"}},
		{row: "单聊", visible: []string{"乙聊"}, hidden: []string{"甲群", "丙群", "丁话"}},
		{row: "话题", visible: []string{"丁话"}, hidden: []string{"甲群", "乙聊", "丙群"}},
		{row: "标记", empty: true},
		{row: "云文档", empty: true},
		{row: "已完成", empty: true},
		{row: "标签", empty: true},
		{row: "消息", visible: []string{"甲群", "乙聊", "丙群", "丁话"}, hidden: nil},
	}
	for _, step := range steps {
		clickPanelRow(t, tester, step.row)
		tester.Frame()
		for _, name := range step.visible {
			assertChatVisible(name, true)
		}
		for _, name := range step.hidden {
			assertChatVisible(name, false)
		}
		if step.empty && !tester.HasText("暂无会话") {
			t.Fatalf("点击 %q 后列表应显示空态\"暂无会话\": %v", step.row, tester.Texts())
		}
		if !step.empty && tester.HasText("暂无会话") {
			t.Fatalf("点击 %q 后列表不应为空: %v", step.row, tester.Texts())
		}
		assertActive()
	}
	// 排序不变：恢复全量后列表仍按最近活动降序（甲→乙→丙→丁）。
	clickPanelRow(t, tester, "消息")
	tester.Frame()
	lastY := float32(-1)
	for _, name := range []string{"甲群", "乙聊", "丙群", "丁话"} {
		rect, ok := tester.Find(name)
		if !ok {
			t.Fatalf("全量列表缺少 %q", name)
		}
		if rect.Y <= lastY {
			t.Fatalf("过滤恢复后排序改变：%q Y=%.1f 应在 %.1f 之下", name, rect.Y, lastY)
		}
		lastY = rect.Y
	}
	// 高亮移动：切到"未读"后选中药丸随行移动（像素判底色；先把指针移出，
	// 避免悬停叠加 HoverFill 混色）。
	clickPanelRow(t, tester, "未读")
	tester.Move(0, 0)
	tester.Frame()
	unread, ok := panelRegionNode(t, tester, "未读")
	if !ok {
		t.Fatal("缺少未读行")
	}
	if n := countPixelsOfColor(tester.Image(), unread.Bounds, darkPalette.GroupSelectedBg, 4); n < 1000 {
		t.Fatalf("未读行未呈选中底色（匹配像素 = %d）", n)
	}
}

// TestGroupTagsArrowToggle AC-7：▼ 点击展开/收起，箭头翻转（状态位），过滤
// 不变，无子项渲染（当前无标签数据，如实）。
func TestGroupTagsArrowToggle(t *testing.T) {
	a, _, tester := newGroupPanelApp(t)
	tester.Frame()
	if err := tester.Click("分组切换"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if a.groupTagsOpen {
		t.Fatal("标签子项默认应收起")
	}
	before := len(tester.Texts())
	if err := tester.Click("标签子项切换"); err != nil {
		t.Fatalf("点击标签箭头失败: %v", tester.Texts())
	}
	tester.Frame()
	if !a.groupTagsOpen {
		t.Fatal("点击箭头后子项未展开")
	}
	// 无子项渲染且过滤不变：文本集合不变、列表仍全量（丙群在）。
	if len(tester.Texts()) != before {
		t.Fatalf("展开标签后渲染了子项: %v", tester.Texts())
	}
	if _, ok := tester.Find("丙群"); !ok {
		t.Fatal("展开标签改变了当前过滤")
	}
	if err := tester.Click("标签子项切换"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if a.groupTagsOpen {
		t.Fatal("再次点击箭头后子项未收起")
	}
}

// TestChatColumnNoRail AC-8：无 53px 图标条；展开态列表整体右移恰好面板宽
// 178、列表宽不缩（详情区边界不动）、选中会话保持、收起复原。
func TestChatColumnNoRail(t *testing.T) {
	a, _, tester := newGroupPanelApp(t)
	tester.Frame()
	rowCollapsed, ok := tester.Find("甲群")
	if !ok {
		t.Fatalf("收起态列表缺少甲群: %v", tester.Texts())
	}
	splittersBefore := splitterBounds(t, tester)
	if len(splittersBefore) != 2 {
		t.Fatalf("分隔条数量 = %d，期望 2", len(splittersBefore))
	}
	if err := tester.Click("分组切换"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	rowExpanded, ok := tester.Find("甲群")
	if !ok {
		t.Fatal("展开态列表缺少甲群")
	}
	if d := (rowExpanded.X - rowCollapsed.X) - float32(GroupPanelWidth); d < -1 || d > 1 {
		t.Fatalf("展开后会话行右移 = %.1f，期望恰好面板宽 %d", rowExpanded.X-rowCollapsed.X, GroupPanelWidth)
	}
	// 列表宽不缩（R2）：详情区分隔线右移恰好面板宽（详情区让位 178）。
	splittersAfter := splitterBounds(t, tester)
	if len(splittersAfter) != 2 {
		t.Fatalf("展开态分隔条数量 = %d，期望 2", len(splittersAfter))
	}
	if d := (splittersAfter[1].Bounds.X - splittersBefore[1].Bounds.X) - float32(GroupPanelWidth); d < -1 || d > 1 {
		t.Fatalf("展开后详情区边界移动 = %.1f，期望恰好面板宽 %d（列表宽不缩、详情让位）",
			splittersAfter[1].Bounds.X-splittersBefore[1].Bounds.X, GroupPanelWidth)
	}
	// 选中会话保持。
	if got := a.nativeState().activeChatID; got != "oc_e" {
		t.Fatalf("展开/收起改变了选中会话: %q", got)
	}
	// 收起复原：会话行回到原位。
	if err := tester.Click("收起分组"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	rowRestored, ok := tester.Find("甲群")
	if !ok || rowRestored.X != rowCollapsed.X {
		t.Fatalf("收起后会话行未复原: %+v vs %+v", rowRestored, rowCollapsed)
	}
}

// TestGroupPanelSlideAnimation（iter-017 复验 D1）：收起/展开为宽度滑动
// 过渡而非瞬跳——ReduceMotion 关闭（真实缓动）+ Advance 逐帧驱动：
// 点击同帧列表不动（动画刚起步）；随后单调增宽、列表恒宽右移
//（chatColumnWidth − groupPanelApplied == ChatListWidth 不变量，R2）；
// 越过时长后收尾恰 +GroupPanelWidth；收起对称回退且复原；展开途中反向
// 点击收起，过渡从当前宽度接续（vendor 中途换向）不瞬跳。
func TestGroupPanelSlideAnimation(t *testing.T) {
	a, _, tester := newGroupPanelApp(t, false)
	tester.Frame()
	collapsed, ok := tester.Find("甲群")
	if !ok {
		t.Fatalf("收起态列表缺少甲群: %v", tester.Texts())
	}
	if a.chatColumnWidth != float32(ChatListWidth) || a.groupPanelApplied != 0 {
		t.Fatalf("收起态基线：chatColumnWidth=%.1f groupPanelApplied=%.1f", a.chatColumnWidth, a.groupPanelApplied)
	}
	// 展开：点击同帧动画刚起步（面板宽 ≈0），列表不瞬跳、聊天列不瞬增。
	if err := tester.Click("分组切换"); err != nil {
		t.Fatalf("点击分组切换失败: %v", err)
	}
	tester.Frame()
	if !a.groupPanelOpen {
		t.Fatal("点击后面板未展开")
	}
	sameFrame, _ := tester.Find("甲群")
	if sameFrame.X != collapsed.X {
		t.Fatalf("点击同帧列表就位瞬跳：%.1f → %.1f", collapsed.X, sameFrame.X)
	}
	if a.chatColumnWidth != float32(ChatListWidth) {
		t.Fatalf("点击同帧聊天列就应增宽：%.1f", a.chatColumnWidth)
	}
	// 展开即渲染（裁剪揭示）：条目立即可访问。
	if _, ok := panelRegionNode(t, tester, "消息 4"); !ok {
		t.Fatalf("展开后面板条目应立即在无障碍树中: %v", tester.Texts())
	}
	// 逐帧推进（每步 40ms，共 6 步 > 时长）：单调增宽、列表恒宽、行持续右移。
	prevW, prevX := a.chatColumnWidth, sameFrame.X
	for step := 0; step < 6; step++ {
		tester.Advance(40 * time.Millisecond)
		w := a.chatColumnWidth
		if w < prevW {
			t.Fatalf("第 %d 步动画宽度回退：%.1f < %.1f", step, w, prevW)
		}
		if inv := a.chatColumnWidth - a.groupPanelApplied; inv < float32(ChatListWidth)-0.01 || inv > float32(ChatListWidth)+0.01 {
			t.Fatalf("第 %d 步列表恒宽不变量破坏：%.1f（面板宽 %.1f）", step, inv, a.groupPanelApplied)
		}
		x, ok := tester.Find("甲群")
		if !ok {
			t.Fatal("动画帧列表缺少甲群")
		}
		if x.X < prevX {
			t.Fatalf("第 %d 步会话行左移：%.1f < %.1f", step, x.X, prevX)
		}
		prevW, prevX = w, x.X
	}
	// 收尾：恰 +GroupPanelWidth；列表恒宽（行恰右移面板宽）。
	if d := a.chatColumnWidth - float32(ChatListWidth+GroupPanelWidth); d < -0.01 || d > 0.01 {
		t.Fatalf("展开收尾聊天列宽 = %.1f，期望 %d", a.chatColumnWidth, ChatListWidth+GroupPanelWidth)
	}
	if a.groupPanelApplied != float32(GroupPanelWidth) {
		t.Fatalf("展开收尾 groupPanelApplied = %.1f，期望 %d", a.groupPanelApplied, GroupPanelWidth)
	}
	expanded, _ := tester.Find("甲群")
	if d := expanded.X - collapsed.X - float32(GroupPanelWidth); d < -0.5 || d > 0.5 {
		t.Fatalf("展开收尾会话行右移 = %.1f，期望恰面板宽 %d", expanded.X-collapsed.X, GroupPanelWidth)
	}
	// 收起：点击同帧仍满宽（动画起步），逐帧单调递减、列表恒宽，越过时长复原。
	if err := tester.Click("收起分组"); err != nil {
		t.Fatalf("点击收起分组失败: %v", err)
	}
	tester.Frame()
	if a.groupPanelOpen {
		t.Fatal("收起点击后仍展开")
	}
	if d := a.chatColumnWidth - float32(ChatListWidth+GroupPanelWidth); d < -0.01 || d > 0.01 {
		t.Fatalf("收起点击同帧聊天列不应瞬减：%.3f", a.chatColumnWidth)
	}
	prevW, prevX = a.chatColumnWidth, expanded.X
	for step := 0; step < 6; step++ {
		tester.Advance(40 * time.Millisecond)
		w := a.chatColumnWidth
		if w > prevW {
			t.Fatalf("收起第 %d 步动画宽度回增：%.1f > %.1f", step, w, prevW)
		}
		if inv := a.chatColumnWidth - a.groupPanelApplied; inv < float32(ChatListWidth)-0.01 || inv > float32(ChatListWidth)+0.01 {
			t.Fatalf("收起第 %d 步列表恒宽不变量破坏：%.1f（面板宽 %.1f）", step, inv, a.groupPanelApplied)
		}
		x, ok := tester.Find("甲群")
		if !ok {
			t.Fatal("收起动画帧列表缺少甲群")
		}
		if x.X > prevX {
			t.Fatalf("收起第 %d 步会话行右移：%.1f > %.1f", step, x.X, prevX)
		}
		prevW, prevX = w, x.X
	}
	if d := a.chatColumnWidth - float32(ChatListWidth); d < -0.01 || d > 0.01 {
		t.Fatalf("收起复原聊天列宽 = %.1f，期望 %d", a.chatColumnWidth, ChatListWidth)
	}
	if a.groupPanelApplied != 0 {
		t.Fatalf("收起复原 groupPanelApplied = %.1f，期望 0", a.groupPanelApplied)
	}
	if _, ok := panelRegionNode(t, tester, "消息 4"); ok {
		t.Fatal("收起复原后面板条目不应残留")
	}
	restored, _ := tester.Find("甲群")
	if restored.X != collapsed.X {
		t.Fatalf("收起复原后会话行未回到原位: %.1f vs %.1f", restored.X, collapsed.X)
	}
	// 展开途中反向：部分推进后点收起，过渡从当前宽度接续且最终复原。
	if err := tester.Click("分组切换"); err != nil {
		t.Fatalf("再次展开失败: %v", err)
	}
	tester.Frame()
	tester.Advance(80 * time.Millisecond)
	midW := a.chatColumnWidth
	if midW <= float32(ChatListWidth) || midW >= float32(ChatListWidth+GroupPanelWidth) {
		t.Fatalf("二次展开应处于中间宽度：%.1f", midW)
	}
	if err := tester.Click("收起分组"); err != nil {
		t.Fatalf("中途收起失败: %v", err)
	}
	tester.Frame()
	tester.Advance(200 * time.Millisecond)
	if d := a.chatColumnWidth - float32(ChatListWidth); d < -0.01 || d > 0.01 {
		t.Fatalf("中途反向收起未复原：%.1f", a.chatColumnWidth)
	}
	if a.groupPanelApplied != 0 {
		t.Fatalf("中途反向收起 groupPanelApplied = %.1f，期望 0", a.groupPanelApplied)
	}
}
