package app

import (
	"context"
	"errors"
	"image"
	"path/filepath"
	"testing"
	"time"

	"github.com/billgone/feicraft/internal/media"
	coremodel "github.com/billgone/feicraft/internal/model"

	"github.com/egoist/mygo/ui"
)

// iter-009 M3：消息流结构修正的保真度测试（AC-11 文件卡、AC-16 工具条
// 挂载位置、AC-17 图片纵横比）。渲染断言走 ui.Tester headless 与像素
// 采样（与已读单勾同一策略），派生断言走纯函数 UT；时钟全部注入，
// 无固定等待。

// m3SelfBelowMessages N-5 挂载位置场景（iter-024 R1 起改作镜像位置场景）：
// 自己长消息（气泡足够宽、左缘留出工具条空间）之后还有他人消息。短消息
// 气泡贴窗口右缘，镜像工具条必然越界，官方形态本就以长消息为准。
func m3SelfBelowMessages() []coremodel.Message {
	at := func(min, sec int) time.Time {
		return time.Date(2026, 12, 18, 11, min, sec, 0, hoverZone)
	}
	return []coremodel.Message{
		{ID: "m3_s1", SenderID: "ou_me", Text: "自己先说一条比较长的消息，把气泡撑宽到接近详情区上限，给气泡左缘之外的镜像工具条留出空间", CreatedAt: at(10, 0)},
		{ID: "m3_s2", SenderID: "ou_b", SenderName: "李四", Text: "对方回复一", CreatedAt: at(10, 5)},
		{ID: "m3_s3", SenderID: "ou_b", SenderName: "李四", Text: "对方回复二", CreatedAt: at(10, 6)},
	}
}

// TestHoverToolbarSelfMirrorLeftTopAligned iter-024 R1（2026-12-29 官方截图
// captures/ui-iter024/official-toolbar-positions.png 裁决，推翻 iter-009
// N-5"气泡下方左对齐"旧裁决）：自己消息工具条在气泡左缘镜像（工具条
// 右缘=气泡左缘−hoverGap）、与气泡顶部对齐。窗口加宽保证镜像空间充足。
func TestHoverToolbarSelfMirrorLeftTopAligned(t *testing.T) {
	messages := m3SelfBelowMessages()
	state := &messageListState{chatID: "oc_1", selfID: "ou_me"}
	tester := ui.NewTesterWith(func(c *ui.Context) { state.view(c, messages, "暂无消息") }, 800, 480,
		ui.TesterOptions{Dark: true, Now: hoverNow, Preferences: ui.Preferences{ReduceMotion: true}})
	tester.Frame()
	text := hoverTextCenter(t, tester, m3SelfBelowMessages()[0].Text)
	bar, ok := tester.Find("消息操作")
	if !ok {
		t.Fatalf("自己消息工具条未渲染: %v", tester.Texts())
	}
	// 左缘镜像：工具条右缘 = 气泡左缘 − hoverGap，容差 2。
	bubbleLeft := text.X - hoverBubblePadX
	if d := (bar.X + bar.W) - (bubbleLeft - hoverGap); d < -2 || d > 2 {
		t.Fatalf("自己消息工具条应镜像到气泡左缘（右缘=气泡左−hoverGap）: 工具条右缘=%.1f 期望=%.1f", bar.X+bar.W, bubbleLeft-hoverGap)
	}
	// 顶部对齐：工具条顶 = 气泡顶（文本顶−气泡垂直内边距 8），容差 2。
	bubbleTop := text.Y - hoverBubblePadY
	if d := bar.Y - bubbleTop; d < -2 || d > 2 {
		t.Fatalf("自己消息工具条应与气泡顶部对齐: 工具条顶=%.1f 气泡顶=%.1f", bar.Y, bubbleTop)
	}
	// 气泡左缘与工具条右缘之间的间隙带（外接矩形内空白）：指针经过不闪断。
	gapX := (bar.X + bar.W + bubbleLeft) / 2
	tester.Move(gapX, text.Y+text.H/2)
	tester.Frame()
	if _, ok := tester.Find("消息操作"); !ok {
		t.Fatalf("指针进入自己气泡与镜像工具条间隙带时工具条消失: 间隙=(%.1f,%.1f)", gapX, text.Y+text.H/2)
	}
	tester.Move(bar.X+bar.W/2, bar.Y+bar.H/2)
	tester.Frame()
	if _, ok := tester.Find("消息操作"); !ok {
		t.Fatalf("进入自己消息工具条后消失: %v", tester.Texts())
	}
	// 不在下方：工具条底不应低于气泡顶（旧"气泡下方"形态的回归探测器）。
	if bar.Y >= bubbleTop+bubbleTopOverrun {
		t.Fatalf("自己消息工具条不应回到气泡下方（应为左缘镜像+顶部对齐）: 工具条顶=%.1f 气泡顶=%.1f", bar.Y, bubbleTop)
	}
}

// bubbleTopOverrun 顶部对齐断言的回归探测器容差（DIP）：旧下方形态工具条
// 顶=气泡底，偏差远超该值。
const bubbleTopOverrun = 8

// TestHoverToolbarSelfSurvivesGapWithoutExtraFrame 覆盖自己消息首次显示后
// 立即进入镜像间隙带（外接矩形内空白）的真机指针节奏，首帧工具条无上一帧
// Bounds 时桥按锚点几何推导保持，不额外 Frame 准备覆盖层。
func TestHoverToolbarSelfSurvivesGapWithoutExtraFrame(t *testing.T) {
	messages := m3SelfBelowMessages()
	state := &messageListState{chatID: "oc_1", selfID: "ou_me"}
	tester := ui.NewTesterWith(func(c *ui.Context) { state.view(c, messages, "暂无消息") }, 800, 480,
		ui.TesterOptions{Dark: true, Now: hoverNow, Preferences: ui.Preferences{ReduceMotion: true}})
	tester.Frame()
	text, ok := tester.Find(m3SelfBelowMessages()[0].Text)
	if !ok {
		t.Fatalf("自己消息未渲染: %v", tester.Texts())
	}
	tester.Move(text.X+text.W/2, text.Y+text.H/2)
	bar, ok := tester.Find("消息操作")
	if !ok {
		t.Fatalf("首次悬停后工具条未渲染: %v", tester.Texts())
	}
	bubbleLeft := text.X - hoverBubblePadX
	tester.Move((bar.X+bar.W+bubbleLeft)/2, text.Y+text.H/2)
	if _, ok := tester.Find("消息操作"); !ok {
		t.Fatalf("自己消息首次显示后立即进入镜像间隙带，工具条仍消失: 气泡左缘=%.1f 工具条右缘=%.1f", bubbleLeft, bar.X+bar.W)
	}
	tester.Move(bar.X+bar.W/2, bar.Y+bar.H/2)
	if _, ok := tester.Find("消息操作"); !ok {
		t.Fatalf("进入自己消息工具条后仍消失: %v", tester.Texts())
	}
}

// m3FileMessages #14 文件卡场景：自己与他人的文件消息各一条。
func m3FileMessages() []coremodel.Message {
	return []coremodel.Message{
		{ID: "m3_fs", ChatID: "oc_1", SenderID: "ou_me", Kind: coremodel.MessageKindFile, ImageKey: "file_s", FileName: "自传.pdf", FileSize: 1024},
		{ID: "m3_fo", ChatID: "oc_1", SenderID: "ou_a", Kind: coremodel.MessageKindFile, ImageKey: "file_o", FileName: "他传.pdf", FileSize: 2048},
	}
}

// m3FileTester 构造文件卡 headless 测试窗（固定暗色外观保证像素判定）。
func m3FileTester(store *fakeMediaStore, messages []coremodel.Message, preview PreviewPresenter) (*ui.Tester, *messageListState, *MediaUI) {
	state := messageListState{chatID: "oc_1", selfID: "ou_me", Media: NewMediaUI(store, preview, nil, nil)}
	tester := ui.NewTesterWith(func(c *ui.Context) { state.view(c, messages, "暂无消息") }, 660, 480, ui.TesterOptions{
		Dark:        true,
		Now:         time.Date(2026, 12, 18, 0, 0, 0, 0, time.UTC),
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tester.UseScreenReader()
	return tester, &state, state.Media
}

// TestFileCardStructureE2E 验证 #14（AC-11）：文件卡渲染文档页图标 +
// 文件名 + 副行"点击查看"（副行无大小）+ 右侧云上传/文件夹双图标
// （无障碍标签锚定）；无名回退"未命名文件"；新图标进入 allIcons 注册表。
func TestFileCardStructureE2E(t *testing.T) {
	store := newFakeMediaStore(t)
	messages := []coremodel.Message{
		{ID: "m3_f1", ChatID: "oc_1", Kind: coremodel.MessageKindFile, ImageKey: "file_1", FileName: "方案.pdf", FileSize: 1024},
		{ID: "m3_f2", ChatID: "oc_1", Kind: coremodel.MessageKindFile, ImageKey: "file_2"},
	}
	tester, _, _ := m3FileTester(store, messages, nil)
	tester.Frame()
	if !tester.HasText("方案.pdf") {
		t.Fatalf("文件名未渲染: %v", tester.Texts())
	}
	if !tester.HasText("点击查看") {
		t.Fatalf("副行\"点击查看\"未渲染: %v", tester.Texts())
	}
	// 副行不再显示大小（官方副行是"点击查看"）。
	for _, gone := range []string{"1.0 KiB", "大小未知", "2.0 KiB"} {
		if tester.HasText(gone) {
			t.Fatalf("文件卡副行不应显示大小 %q（应显示\"点击查看\"）: %v", gone, tester.Texts())
		}
	}
	if !tester.HasText("未命名文件") {
		t.Fatalf("无名文件应回退\"未命名文件\": %v", tester.Texts())
	}
	// 右侧双图标：云上传沿用"下载<文件名>"无障碍标签；文件夹新标签。
	if !tester.HasText("下载方案.pdf") {
		t.Fatalf("云上传图标（下载入口）未渲染: %v", tester.Texts())
	}
	if !tester.HasText("打开文件夹") {
		t.Fatalf("文件夹图标未渲染: %v", tester.Texts())
	}
	// 图标注册表（spec §5 清单）：文档页/文件夹图标入库。
	icons := allIcons()
	if icons["file.doc"] == nil {
		t.Fatalf("IconFileDoc 未注册进 allIcons: %v", iconNames(icons))
	}
	if icons["file.folder"] == nil {
		t.Fatalf("IconFileFolder 未注册进 allIcons: %v", iconNames(icons))
	}
}

// iconNames 返回注册表键序（测试失败信息用）。
func iconNames(icons map[string]*ui.SVG) []string {
	names := make([]string, 0, len(icons))
	for name := range icons {
		names = append(names, name)
	}
	return names
}

// TestFileCardClickDownloadsAndOpensPreviewE2E 验证 #14（AC-11）媒体集成：
// 未加载点击卡片经假 HTTP 触发下载且不开预览；已加载再点击打开既有
// 预览浮层（复用媒体管线）。
func TestFileCardClickDownloadsAndOpensPreviewE2E(t *testing.T) {
	store := newFakeMediaStore(t)
	preview := &fakePreview{}
	messages := []coremodel.Message{{ID: "m3_fc", ChatID: "oc_1", Kind: coremodel.MessageKindFile, ImageKey: "file_c", FileName: "方案.pdf", FileSize: 1024}}
	tester, _, _ := m3FileTester(store, messages, preview)
	tester.Frame()
	// 未加载：点击卡片触发下载（假 HTTP），不直接开预览。
	if err := tester.Click("方案.pdf"); err != nil {
		t.Fatalf("文件卡应可点: %v; 视图=%v", err, tester.Texts())
	}
	waitMedia(t, tester, func() bool { return store.callCount("file_c") == 1 })
	preview.mu.Lock()
	n := len(preview.entries)
	preview.mu.Unlock()
	if n != 0 {
		t.Fatalf("未加载点击卡片不应直接开预览: %d 次", n)
	}
	// 已加载：再点击卡片打开既有预览浮层。
	tester.Frame()
	if err := tester.Click("方案.pdf"); err != nil {
		t.Fatalf("已加载文件卡应可点: %v", err)
	}
	tester.Frame()
	preview.mu.Lock()
	n = len(preview.entries)
	preview.mu.Unlock()
	if n != 1 {
		t.Fatalf("已加载点击卡片应打开预览: %d 次: %v", n, tester.Texts())
	}
}

// TestFileCardFolderOpensCacheDirE2E 验证 #14 右侧文件夹图标：文件已缓存
// 时点击打开本地缓存目录（openFolder 边界注入捕获）；未缓存不触发。
func TestFileCardFolderOpensCacheDirE2E(t *testing.T) {
	store := newFakeMediaStore(t)
	messages := []coremodel.Message{{ID: "m3_ff", ChatID: "oc_1", Kind: coremodel.MessageKindFile, ImageKey: "file_f", FileName: "方案.pdf"}}
	tester, _, mediaUI := m3FileTester(store, messages, nil)
	var opened []string
	mediaUI.openFolder = func(path string) error { opened = append(opened, path); return nil }
	tester.Frame()
	// 未缓存：点击文件夹不触发打开。
	if err := tester.Click("打开文件夹"); err != nil {
		t.Fatalf("文件夹图标应可点: %v", err)
	}
	if len(opened) != 0 {
		t.Fatalf("未缓存时点击文件夹不应打开目录: %v", opened)
	}
	// 预置缓存（与渲染路径同一 Metadata 键）：点击打开缓存目录。
	metadata, err := media.Metadata("m3_ff", "oc_1", "file", "file_f", "方案.pdf", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Download(context.Background(), metadata); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if err := tester.Click("打开文件夹"); err != nil {
		t.Fatalf("文件夹图标应可点: %v", err)
	}
	if len(opened) != 1 || opened[0] != filepath.Dir(store.path) {
		t.Fatalf("文件夹图标应打开缓存目录: got %v want %q", opened, filepath.Dir(store.path))
	}
}

// TestFileCardSelfReadCheckInCard 验证 #14 卡左下绿勾：自己发送的文件卡
// 左下渲染绿色圆圈勾（ReadCheck，无文字），气泡行外不再重复渲染；他人
// 文件卡无勾。勾无文字标签，按像素断言（与已读单勾同一策略）；"卡内"
// 判定取勾像素左邻底色——卡内勾的左邻是文件卡底色（#292929），旧行外
// 勾的左邻是详情背景（#151515）。
func TestFileCardSelfReadCheckInCard(t *testing.T) {
	store := newFakeMediaStore(t)
	tester, _, _ := m3FileTester(store, m3FileMessages(), nil)
	tester.Frame()
	selfRect, ok := tester.Find("自传.pdf")
	if !ok {
		t.Fatalf("自己文件卡未渲染: %v", tester.Texts())
	}
	otherRect, ok := tester.Find("他传.pdf")
	if !ok {
		t.Fatalf("他人文件卡未渲染: %v", tester.Texts())
	}
	// 自己卡：检测带内命中 ReadCheck 像素，且其左邻底色为文件卡底色。
	img := tester.Image()
	cx, cy, found := checkPixelIn(img, checkZone(selfRect), palReadCheck, 28)
	if !found {
		t.Fatalf("自己文件卡左下缺少绿色圆圈勾（检测带内无 ReadCheck 像素）")
	}
	if r, g, b := intRgb(darkPalette.BgFileCard); !pixelNear(img, int(cx)-3, int(cy), r, g, b, 16) {
		t.Fatalf("绿勾应挂在文件卡内（左邻应为卡底色 #292929，实为详情背景或卡外像素）: 勾=(%.0f,%.0f)", cx, cy)
	}
	// 他人卡：同带无勾。
	if n := countPixelsOfColor(img, checkZone(otherRect), palReadCheck, 28); n != 0 {
		t.Fatalf("他人文件卡不应渲染绿勾（ReadCheck 像素 = %d）", n)
	}
}

// checkZone 返回文件卡名左侧的勾检测带（勾挂卡左下：卡内边距 + 图标
// 14px；带不含跨行像素）。
func checkZone(name ui.Rect) ui.Rect {
	x := name.X - 42
	if x < 0 {
		x = 0
	}
	return ui.Rect{X: x, Y: name.Y, W: 22, H: name.H + 32}
}

// checkPixelIn 返回检测带内首个匹配色像素坐标。
func checkPixelIn(img *image.RGBA, region ui.Rect, color ui.Color, tol int) (float32, float32, bool) {
	x0 := max(0, int(region.X))
	y0 := max(0, int(region.Y))
	x1 := min(img.Bounds().Dx(), int(region.X+region.W))
	y1 := min(img.Bounds().Dy(), int(region.Y+region.H))
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			i := img.PixOffset(x, y)
			r, g, b := int(img.Pix[i]), int(img.Pix[i+1]), int(img.Pix[i+2])
			if absi(r-int(color.R)) <= tol && absi(g-int(color.G)) <= tol && absi(b-int(color.B)) <= tol {
				return float32(x), float32(y), true
			}
		}
	}
	return 0, 0, false
}

// intRgb 取 ui.Color 的 8bit RGB（与渲染同源）。
func intRgb(color ui.Color) (int, int, int) {
	return int(color.R), int(color.G), int(color.B)
}

// TestImageDisplayHeightFollowsAspectAndClamps 验证 N-6（AC-17）尺寸派生
// 纯函数：高 = 展示宽 ÷ 宽高比，上限 320、下限 80；非法/零输入回退默认
// 160。
func TestImageDisplayHeightFollowsAspectAndClamps(t *testing.T) {
	cases := []struct {
		name   string
		aspect float32
		width  float32
		want   float32
	}{
		{"正方形一比一", 1, 300, 300},
		{"横图二比一", 2, 300, 150},
		{"竖图超上限收 480（Contain 完整入框，iter-022 放宽）", 0.5, 300, 480},
		{"超宽图抬下限 80", 5, 300, 80},
		{"边界恰为上限", 300.0 / 480.0, 300, 480},
		{"边界恰为下限", 300.0 / 80.0, 300, 80},
		{"非法宽高比回退默认", 0, 300, 160},
		{"零宽度回退默认", 1, 0, 160},
	}
	for _, tc := range cases {
		if got := imageDisplayHeight(tc.aspect, tc.width); got != tc.want {
			t.Fatalf("%s: imageDisplayHeight(%g,%g) = %g，want %g", tc.name, tc.aspect, tc.width, got, tc.want)
		}
	}
}

// TestImageRowHeightFollowsDecodedAspect 验证 N-6（AC-17）渲染：未加载
// 保持默认高 160（占位稳定，下载经 delay 通道暂停保证确定性）；解码后
// 行高随位图纵横比派生（夹具 2×2 PNG 纵横比 1 → 展示宽 300 → 高 300），
// 不再固定 160。窗口加高到 760：加载后按钮(300)+图片(300) 的合高超出
// 480 视口时会被 FollowEnd 裁剪，矩形断言取完整行。
func TestImageRowHeightFollowsDecodedAspect(t *testing.T) {
	store := newFakeMediaStore(t)
	pending := make(chan struct{})
	store.mu.Lock()
	store.delay["img_000"] = pending
	store.mu.Unlock()
	messages := mediaMessages(1)
	state := messageListState{chatID: "oc_1", Media: NewMediaUI(store, nil, nil, nil)}
	tester := ui.NewTesterWith(func(c *ui.Context) { state.view(c, messages, "暂无消息") }, 640, 760, ui.TesterOptions{
		Now:         time.Date(2026, 12, 18, 0, 0, 0, 0, time.UTC),
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tester.UseScreenReader()
	tester.Frame()
	row, ok := tester.Find("预览图片")
	if !ok {
		t.Fatalf("图片行未渲染: %v", tester.Texts())
	}
	if d := row.H - 160; d < -1 || d > 1 {
		t.Fatalf("未加载图片行应保持默认高 160（占位稳定）: %.1f", row.H)
	}
	tester.Frame()
	row, _ = tester.Find("预览图片")
	if d := row.H - 160; d < -1 || d > 1 {
		t.Fatalf("加载中图片行应保持默认高 160（占位稳定）: %.1f", row.H)
	}
	// 放行下载：解码完成后行高按纵横比派生。等待谓词取行加载完成态——
	// callCount 在下载 goroutine 进入即计数，不反映完成，曾致偶发红灯
	// （close(pending) 后行状态尚未写回，帧仍按 160 渲染）。
	close(pending)
	waitMedia(t, tester, func() bool { return waveRowLoaded(state.Media.row(messages[0])) })
	tester.Frame()
	loaded, ok := tester.Find("预览图片")
	if !ok {
		t.Fatalf("加载后图片行未渲染: %v", tester.Texts())
	}
	if d := loaded.H - imageDisplayWidth; d < -2 || d > 2 {
		t.Fatalf("图片行高应随纵横比派生（1:1 → 紧凑卡宽），实际 %.1f（仍固定 160?）", loaded.H)
	}
}

// TestImageLoadFailureStateUnchanged 验证 N-6 不回退：加载失败态文案与
// 重试行为保持（失败回退断言在既有用例覆盖，此处钉住行高回退默认）。
func TestImageLoadFailureStateUnchanged(t *testing.T) {
	store := newFakeMediaStore(t)
	store.errKey = "img_000"
	tester, _, _ := mediaTester(store, mediaMessages(1), nil, nil, nil)
	tester.Frame()
	waitMedia(t, tester, func() bool { return tester.HasText("图片加载失败，点击重试") })
	row, ok := tester.Find("预览图片")
	if !ok {
		t.Fatalf("失败态图片行未渲染: %v", tester.Texts())
	}
	if d := row.H - 160; d < -1 || d > 1 {
		t.Fatalf("失败态图片行应回退默认高 160: %.1f", row.H)
	}
}

// TestFileCardNameAndHintDerivation 验证 #14 副行文案派生 UT：文件名有名
// 去空白、无名回退"未命名文件"；副行默认"点击查看"，处理中/保存失败/
// 保存结果即时回显。
func TestFileCardNameAndHintDerivation(t *testing.T) {
	if got := fileCardName(coremodel.Message{FileName: " 方案.pdf "}); got != "方案.pdf" {
		t.Fatalf("fileCardName 去空白 = %q", got)
	}
	if got := fileCardName(coremodel.Message{FileName: ""}); got != "未命名文件" {
		t.Fatalf("fileCardName 无名回退 = %q", got)
	}
	cases := []struct {
		name    string
		loading bool
		err     error
		saved   string
		want    string
	}{
		{"默认点击查看", false, nil, "", "点击查看"},
		{"处理中", true, nil, "", "处理中…"},
		{"保存失败可重试", false, errors.New("磁盘已满"), "", "保存失败，可重试"},
		{"已保存", false, nil, "已保存", "已保存"},
		{"已取消保存", false, nil, "已取消保存", "已取消保存"},
	}
	for _, tc := range cases {
		if got, _ := fileCardHint(tc.loading, tc.err, tc.saved); got != tc.want {
			t.Fatalf("%s: fileCardHint = %q，want %q", tc.name, got, tc.want)
		}
	}
	// accent 标记只属于默认"点击查看"（AccentHover 副行），状态回显为灰。
	if _, accent := fileCardHint(false, nil, ""); !accent {
		t.Fatal("默认副行应为 accent 形态（AccentHover）")
	}
	if _, accent := fileCardHint(true, nil, ""); accent {
		t.Fatal("处理中副行不应为 accent 形态")
	}
}
