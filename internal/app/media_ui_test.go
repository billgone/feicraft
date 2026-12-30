package app

import (
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/billgone/feicraft/internal/feishu"
	"github.com/billgone/feicraft/internal/media"
	coremodel "github.com/billgone/feicraft/internal/model"

	"github.com/egoist/mygo/ui"
)

type fakeMediaStore struct {
	mu     sync.Mutex
	calls  map[string]int
	delay  map[string]chan struct{}
	errKey string
	data   []byte
	path   string
}

func newFakeMediaStore(t *testing.T) *fakeMediaStore {
	t.Helper()
	data := testPNG(t)
	file, err := os.CreateTemp(t.TempDir(), "image-*.png")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := file.Write(data); err != nil {
		t.Fatal(err)
	}
	file.Close()
	store := &fakeMediaStore{calls: map[string]int{}, delay: map[string]chan struct{}{}, data: data, path: file.Name()}
	return store
}

func testPNG(t *testing.T) []byte {
	t.Helper()
	picture := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	picture.Set(0, 0, color.NRGBA{R: 255, A: 255})
	var buffer strings.Builder
	if err := png.Encode(&buffer, picture); err != nil {
		t.Fatal(err)
	}
	return []byte(buffer.String())
}

func (s *fakeMediaStore) Download(_ context.Context, metadata *feishu.MediaMetadata) (media.Entry, error) {
	s.mu.Lock()
	s.calls[metadata.Key]++
	delay := s.delay[metadata.Key]
	s.mu.Unlock()
	if delay != nil {
		<-delay
	}
	if metadata.Key == s.errKey {
		return media.Entry{}, errors.New("下载失败")
	}
	return media.Entry{Path: s.path, FileName: metadata.FileName, Size: int64(len(s.data))}, nil
}

func (s *fakeMediaStore) CachedPath(metadata *feishu.MediaMetadata) (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	// 缓存路径契约：返回真实对象路径（文件夹入口据此打开所在目录）。
	return s.path, s.calls[metadata.Key] > 0 && metadata.Key != s.errKey
}

func (s *fakeMediaStore) callCount(key string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.calls[key]
}

type fakePreview struct {
	mu      sync.Mutex
	entries []media.Entry
}

func (p *fakePreview) ShowImage(_ context.Context, entry media.Entry) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.entries = append(p.entries, entry)
	return nil
}
func (p *fakePreview) Close() error { return nil }

type fakeFileSaver struct {
	mu       sync.Mutex
	calls    int
	metadata *feishu.MediaMetadata
	dest     string
	err      error
}

func (s *fakeFileSaver) SaveFile(_ context.Context, metadata *feishu.MediaMetadata, destination string) (media.Entry, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls++
	s.metadata, s.dest = metadata, destination
	if s.err != nil {
		return media.Entry{}, s.err
	}
	return media.Entry{Path: destination, FileName: metadata.FileName}, nil
}

type fakeSaveChooser struct {
	path string
	err  error
}

func (c fakeSaveChooser) ChooseSaveFile(name string) (string, error) {
	if c.path == "" {
		return filepath.Join(os.TempDir(), name), nil
	}
	return c.path, c.err
}

func mediaMessages(count int) []coremodel.Message {
	messages := make([]coremodel.Message, count)
	for i := range messages {
		messages[i] = coremodel.Message{ID: fmt.Sprintf("om_%03d", i), ChatID: "oc_1", Kind: coremodel.MessageKindImage, ImageKey: fmt.Sprintf("img_%03d", i)}
	}
	return messages
}

func mediaTester(store *fakeMediaStore, messages []coremodel.Message, preview PreviewPresenter, saver FileSaver, chooser SaveChooser) (*ui.Tester, *messageListState, *MediaUI) {
	state := messageListState{chatID: "oc_1", Media: NewMediaUI(store, preview, saver, chooser)}
	tester := ui.NewTesterWith(func(c *ui.Context) { state.view(c, messages, "暂无消息") }, 640, 480, ui.TesterOptions{
		Now:         time.Date(2026, 12, 18, 0, 0, 0, 0, time.UTC),
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tester.UseScreenReader()
	return tester, &state, state.Media
}

func waitMedia(t *testing.T, tester *ui.Tester, predicate func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if predicate() {
			tester.Frame()
			return
		}
		tester.Frame()
		runtime.Gosched()
	}
	t.Fatalf("媒体 UI 状态未就绪: %v", tester.Texts())
}

func TestMediaRowsLazyLoadOnlyNearViewport(t *testing.T) {
	store := newFakeMediaStore(t)
	messages := mediaMessages(100)
	// N-6 起图片行高按纵横比派生（夹具 1:1 → 300px），480 高窗口只容一行；
	// 用 1200 高窗口保持"多行可见"的测试前提（语义不变）。
	state := messageListState{chatID: "oc_1", Media: NewMediaUI(store, nil, nil, nil)}
	tester := ui.NewTesterWith(func(c *ui.Context) { state.view(c, messages, "暂无消息") }, 640, 1200, ui.TesterOptions{
		Now:         time.Date(2026, 12, 18, 0, 0, 0, 0, time.UTC),
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tester.UseScreenReader()
	tester.Frame()
	first, last := state.list.Visible()
	if last <= first {
		t.Fatalf("可见范围无效: %d %d", first, last)
	}
	waitMedia(t, tester, func() bool {
		return store.callCount(fmt.Sprintf("img_%03d", first)) == 1
	})
	if store.callCount("img_000") != 0 {
		t.Fatal("远端图片在进入视口前被下载")
	}
	state.list.ScrollTo(0, ui.Start)
	tester.Frame()
	waitMedia(t, tester, func() bool { return store.callCount("img_000") == 1 })
	if store.callCount("img_050") != 0 {
		t.Fatal("跨越视口导致全量下载")
	}
}

func TestMediaImagePreviewDialogE2E(t *testing.T) {
	store := newFakeMediaStore(t)
	preview := &fakePreview{}
	tester, _, _ := mediaTester(store, mediaMessages(1), preview, nil, nil)
	tester.Frame()
	waitMedia(t, tester, func() bool {
		return store.callCount("img_000") == 1 && strings.Contains(strings.Join(tester.Texts(), "\n"), "预览图片")
	})
	if err := tester.Click("预览图片"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if !tester.HasText("关闭预览") {
		t.Fatalf("图片预览对话框未打开: %v", tester.Texts())
	}
	preview.mu.Lock()
	count := len(preview.entries)
	preview.mu.Unlock()
	if count != 1 {
		t.Fatalf("原生预览调用次数=%d", count)
	}
	if err := tester.Click("关闭预览"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if tester.HasText("关闭预览") {
		t.Fatal("图片预览对话框未关闭")
	}
}

func TestMediaNativePreviewFallbackDialogE2E(t *testing.T) {
	store := newFakeMediaStore(t)
	tester, _, mediaUI := mediaTester(store, mediaMessages(1), nil, nil, nil)
	defer mediaUI.Close()
	tester.Frame()
	waitMedia(t, tester, func() bool { return store.callCount("img_000") == 1 })
	tester.Frame()
	if err := tester.Click("预览图片"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if !tester.HasText("图片预览") || !tester.HasText("关闭预览") {
		t.Fatalf("内置原生预览未打开: %v", tester.Texts())
	}
}

func TestMediaFileMetadataAndSaveFlowE2E(t *testing.T) {
	store := newFakeMediaStore(t)
	saver := &fakeFileSaver{}
	destination := filepath.Join(t.TempDir(), "保存", "方案.pdf")
	messages := []coremodel.Message{{ID: "om_file", ChatID: "oc_1", Kind: coremodel.MessageKindFile, ImageKey: "file_1", FileName: "方案.pdf", FileSize: 1024, FileMIME: "application/pdf"}}
	tester, _, _ := mediaTester(store, messages, nil, saver, fakeSaveChooser{path: destination})
	tester.Frame()
	// iter-009 #14：副行为官方"点击查看"，不再显示大小。
	if !tester.HasText("方案.pdf") || !tester.HasText("点击查看") {
		t.Fatalf("文件元数据未展示: %v", tester.Texts())
	}
	if tester.HasText("1.0 KiB") {
		t.Fatalf("文件卡副行不应显示大小: %v", tester.Texts())
	}
	if err := tester.Click("下载方案.pdf"); err != nil {
		t.Fatal(err)
	}
	waitMedia(t, tester, func() bool {
		saver.mu.Lock()
		defer saver.mu.Unlock()
		return saver.calls == 1
	})
	saver.mu.Lock()
	defer saver.mu.Unlock()
	if saver.dest != destination || saver.metadata.Key != "file_1" {
		t.Fatalf("保存参数错误: %+v", saver)
	}
}

func TestMediaFailureFallbackAndCardSummary(t *testing.T) {
	store := newFakeMediaStore(t)
	store.errKey = "bad"
	messages := []coremodel.Message{
		{ID: "om_bad", Kind: coremodel.MessageKindImage, ImageKey: "bad"},
		{ID: "om_card", Kind: coremodel.MessageKindCard, CardSummary: `<script>alert("x")</script><b>周会</b>&nbsp;纪要
<a href="javascript:evil()">点击</a>`},
	}
	tester, _, _ := mediaTester(store, messages, nil, nil, nil)
	tester.Frame()
	waitMedia(t, tester, func() bool { return strings.Contains(strings.Join(tester.Texts(), "\n"), "图片加载失败") })
	text := strings.Join(tester.Texts(), "\n")
	for _, forbidden := range []string{"<script>", "javascript:", "alert("} {
		if strings.Contains(text, forbidden) {
			t.Fatalf("卡片包含不可信内容 %q: %s", forbidden, text)
		}
	}
	if !strings.Contains(text, "周会 纪要 点击") {
		t.Fatalf("卡片白名单摘要缺失: %s", text)
	}
	if !tester.HasText("图片加载失败，点击重试") {
		t.Fatalf("图片失败回退缺失: %s", text)
	}
}

func TestMediaFileSaveFailureFallback(t *testing.T) {
	store := newFakeMediaStore(t)
	saver := &fakeFileSaver{err: errors.New("磁盘已满")}
	messages := []coremodel.Message{
		{ID: "om_file", ChatID: "oc_1", Kind: coremodel.MessageKindFile, ImageKey: "file_1", FileName: "方案.pdf", FileSize: 1024},
	}
	tester, _, _ := mediaTester(store, messages, nil, saver, fakeSaveChooser{path: filepath.Join(t.TempDir(), "方案.pdf")})
	tester.Frame()
	tester.Frame()
	if err := tester.Click("下载方案.pdf"); err != nil {
		t.Fatal(err)
	}
	waitMedia(t, tester, func() bool {
		saver.mu.Lock()
		defer saver.mu.Unlock()
		return saver.calls == 1
	})
	tester.Frame()
	if !tester.HasText("保存失败，可重试") {
		t.Fatalf("保存失败回退缺失: %v", tester.Texts())
	}
}

// TestMediaImageDecodedOnceAcrossFrames 验证位图缓存：同一已加载图片在多帧
// 渲染之间复用解码结果，不逐帧重复读盘与解码。
func TestMediaImageDecodedOnceAcrossFrames(t *testing.T) {
	store := newFakeMediaStore(t)
	tester, _, mediaUI := mediaTester(store, mediaMessages(1), nil, nil, nil)
	tester.Frame()
	waitMedia(t, tester, func() bool { return store.callCount("img_000") == 1 })
	tester.Frame()
	tester.Frame()
	tester.Frame()
	if got := mediaUI.decodes(); got != 1 {
		t.Fatalf("多帧渲染应复用解码位图，实际解码 %d 次", got)
	}
}

// TestMediaRowStateSurvivesListIndexShift 验证稳定行键：消息在列表中的位置
// 变化不重建行状态，不触发重复下载。
func TestMediaRowStateSurvivesListIndexShift(t *testing.T) {
	store := newFakeMediaStore(t)
	messages := mediaMessages(4)
	current := messages
	state := messageListState{chatID: "oc_1", Media: NewMediaUI(store, nil, nil, nil)}
	tester := ui.NewTesterWith(func(c *ui.Context) { state.view(c, current, "暂无消息") }, 640, 480, ui.TesterOptions{
		Now:         time.Date(2026, 12, 18, 0, 0, 0, 0, time.UTC),
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	tester.Frame()
	waitMedia(t, tester, func() bool { return store.callCount("img_000") == 1 })
	// 前插一条文本消息，图片行索引整体后移。
	shifted := append([]coremodel.Message{{ID: "om_text", ChatID: "oc_1", Kind: coremodel.MessageKindText, Text: "文本"}}, messages...)
	current = shifted
	tester.Frame()
	tester.Frame()
	if got := store.callCount("img_000"); got != 1 {
		t.Fatalf("行键稳定时索引位移不应重新下载: %d", got)
	}
}

// chooserFunc 是测试用可编程保存位置选择器。
type chooserFunc func(string) (string, error)

func (f chooserFunc) ChooseSaveFile(name string) (string, error) { return f(name) }

// T-B 覆盖率门禁补齐（iter-008）：save() 不可用/取消/空目的地/元数据非法
// 分支（保存相关文案即时同步返回，断言确定无等待）。
func TestMediaSaveBranches(t *testing.T) {
	newFileMessages := func(key string) []coremodel.Message {
		return []coremodel.Message{{ID: "om_f1", ChatID: "oc_1", Kind: coremodel.MessageKindFile, ImageKey: key, FileName: "方案.pdf"}}
	}
	// saver 为 nil：保存不可用。
	tester, _, _ := mediaTester(newFakeMediaStore(t), newFileMessages("file_ok"), nil, nil, nil)
	tester.Frame()
	if err := tester.Click("下载方案.pdf"); err != nil {
		t.Fatalf("下载按钮应可点: %v", err)
	}
	tester.Frame()
	if !tester.HasText("保存失败") {
		t.Fatalf("无 saver 应显示保存失败: %v", tester.Texts())
	}

	// 选择器取消：显示已取消保存。
	store := newFakeMediaStore(t)
	tester, _, _ = mediaTester(store, newFileMessages("file_ok"), nil, &fakeFileSaver{}, chooserFunc(func(string) (string, error) {
		return "", errors.New("用户取消")
	}))
	tester.Frame()
	if err := tester.Click("下载方案.pdf"); err != nil {
		t.Fatalf("下载按钮应可点: %v", err)
	}
	tester.Frame()
	if !tester.HasText("已取消保存") {
		t.Fatalf("取消保存应显示已取消保存: %v", tester.Texts())
	}

	// 选择器返回空目的地：显示保存失败。
	tester, _, _ = mediaTester(newFakeMediaStore(t), newFileMessages("file_ok"), nil, &fakeFileSaver{}, chooserFunc(func(string) (string, error) {
		return "", nil
	}))
	tester.Frame()
	if err := tester.Click("下载方案.pdf"); err != nil {
		t.Fatalf("下载按钮应可点: %v", err)
	}
	tester.Frame()
	if !tester.HasText("保存失败") {
		t.Fatalf("空目的地应显示保存失败: %v", tester.Texts())
	}

	// 元数据非法（缺对象键）：保存静默返回，不进入处理中。
	tester, _, _ = mediaTester(newFakeMediaStore(t), []coremodel.Message{{ID: "om_f2", ChatID: "oc_1", Kind: coremodel.MessageKindFile, FileName: "坏键.pdf"}}, nil, &fakeFileSaver{}, nil)
	tester.Frame()
	if err := tester.Click("下载坏键.pdf"); err != nil {
		t.Fatalf("下载按钮应可点: %v", err)
	}
	tester.Frame()
	if tester.HasText("处理中…") {
		t.Fatalf("元数据非法不应进入处理中: %v", tester.Texts())
	}
}

// T-B 覆盖率门禁补齐（iter-008）：坏图缓存（下载成功但解码失败）的可观
// 察行为是自动重载循环（下载次数持续增长）+ 解码失败路径执行；点击失败行
// 走"失败重试"入口；缺失缓存文件直接解码报错。
func TestMediaImageCorruptCacheRetries(t *testing.T) {
	store := newFakeMediaStore(t)
	garbage := filepath.Join(t.TempDir(), "garbage.bin")
	if err := os.WriteFile(garbage, []byte("not-a-png"), 0o644); err != nil {
		t.Fatal(err)
	}
	store.mu.Lock()
	store.data, store.path = []byte("not-a-png"), garbage
	store.mu.Unlock()
	tester, _, mediaUI := mediaTester(store, mediaMessages(1), nil, nil, nil)
	tester.Frame()
	before := store.callCount("img_000")
	// 坏缓存行每帧"下载→解码失败→重载"，观察为下载次数持续增长。
	waitMedia(t, tester, func() bool { return store.callCount("img_000") > before })
	// 点击失败行：走 !loaded && err 的重试入口分支。
	_ = tester.Click("预览图片")
	tester.Frame()
	tester.Frame()
	// 缺失缓存文件：decodedImage 直接报错（读文件失败分支）。
	if _, err := mediaUI.decodedImage(media.Entry{Path: filepath.Join(t.TempDir(), "missing.png"), Size: 3}); err == nil {
		t.Fatal("缺失缓存文件应解码失败")
	}
}

// T-B 覆盖率门禁补齐（iter-008）：图片加载成功后点击打开预览；原生预览
// 器返回错误时提示即时置错并展示预览对话框。
func TestMediaImagePreviewErrorShowsDialog(t *testing.T) {
	store := newFakeMediaStore(t)
	failingPreview := &failingFakePreview{}
	tester, _, mediaUI := mediaTester(store, mediaMessages(1), failingPreview, nil, nil)
	tester.Frame()
	// 解码完成（decodes ≥1）即 loaded 稳定为真，此时点击必走打开预览分支。
	waitMedia(t, tester, func() bool { return mediaUI.decodes() >= 1 })
	if err := tester.Click("预览图片"); err != nil {
		t.Fatalf("图片行应可点: %v", err)
	}
	waitMedia(t, tester, func() bool {
		tester.Frame()
		return tester.HasText("图片预览失败")
	})
	if !tester.HasText("图片预览") {
		t.Fatalf("预览对话框未展开: %v", tester.Texts())
	}
}

// failingFakePreview 是 ShowImage 总是失败的预览器。
type failingFakePreview struct {
	mu      sync.Mutex
	entries int
}

func (p *failingFakePreview) ShowImage(_ context.Context, _ media.Entry) error {
	p.mu.Lock()
	p.entries++
	p.mu.Unlock()
	return errors.New("预览窗口打开失败")
}

func (p *failingFakePreview) Close() error { return nil }

func (p *failingFakePreview) count() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.entries
}

// 内存优化（2026-12-30 用户报告 400MB+ 内存）：真实聊天图片 1080×1920/2858×1400
// 全尺寸解码 2~16MB/张，32 张缓存最坏 200MB+。改为按显示所需最大边
// （maxDecodedSide）缩放解码，并按字节预算淘汰（不再仅按张数）。
func TestDecodedImageScalesDownAndBudgetsByBytes(t *testing.T) {
	picture := image.NewNRGBA(image.Rect(0, 0, 2048, 1024))
	for y := 0; y < 1024; y++ {
		for x := 0; x < 2048; x++ {
			picture.Set(x, y, color.NRGBA{R: uint8(x), G: uint8(y), B: 128, A: 255})
		}
	}
	path := filepath.Join(t.TempDir(), "big.png")
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(file, picture); err != nil {
		t.Fatal(err)
	}
	file.Close()
	mediaUI := NewMediaUI(newFakeMediaStore(t), nil, nil, nil)
	source, err := mediaUI.decodedImage(media.Entry{Path: path, Size: 1})
	if err != nil {
		t.Fatal(err)
	}
	w, h := ui.ImageSize(source)
	if w > maxDecodedSide || h > maxDecodedSide {
		t.Fatalf("解码图应缩放到最大边 ≤ %d，got %vx%v", maxDecodedSide, w, h)
	}
	if w <= 0 || h <= 0 {
		t.Fatalf("缩放后尺寸无效: %vx%v", w, h)
	}
}

func TestDecodedImageEvictsByByteBudget(t *testing.T) {
	dir := t.TempDir()
	makePNG := func(name string, side int) string {
		img := image.NewNRGBA(image.Rect(0, 0, side, side))
		p := filepath.Join(dir, name)
		f, err := os.Create(p)
		if err != nil {
			t.Fatal(err)
		}
		if err := png.Encode(f, img); err != nil {
			t.Fatal(err)
		}
		f.Close()
		return p
	}
	p1, p2 := makePNG("a.png", 256), makePNG("b.png", 256)
	mediaUI := NewMediaUI(newFakeMediaStore(t), nil, nil, nil)
	// 每张 256×256×4 = 256KiB；预算设为 300KiB → 第二张解码后必须淘汰第一张。
	mediaUI.decodedBudget = 300 << 10
	if _, err := mediaUI.decodedImage(media.Entry{Path: p1, Size: 1}); err != nil {
		t.Fatal(err)
	}
	if _, err := mediaUI.decodedImage(media.Entry{Path: p2, Size: 2}); err != nil {
		t.Fatal(err)
	}
	mediaUI.mu.Lock()
	n := len(mediaUI.decoded)
	mediaUI.mu.Unlock()
	if n != 1 {
		t.Fatalf("超字节预算应淘汰最旧解码图，缓存数 = %d，want 1", n)
	}
}

// 内存优化（2026-12-30 续）：切换会话时释放已解码位图缓存，切回后按需
// 重新解码；避免旧会话图片在切换后继续驻留。
func TestMediaUIReleaseDecodedClearsCacheAndReloads(t *testing.T) {
	mediaUI := NewMediaUI(newFakeMediaStore(t), nil, nil, nil)
	entry := media.Entry{Path: writeTestPNG(t, "release.png", 64), Size: 1}
	if _, err := mediaUI.decodedImage(entry); err != nil {
		t.Fatal(err)
	}
	if mediaUI.decodes() != 1 {
		t.Fatalf("首次解码次数 = %d，want 1", mediaUI.decodes())
	}
	mediaUI.ReleaseDecoded()
	mediaUI.mu.Lock()
	cached := len(mediaUI.decoded)
	total := mediaUI.decodedTotal
	mediaUI.mu.Unlock()
	if cached != 0 || total != 0 {
		t.Fatalf("ReleaseDecoded 后缓存应为空，cached=%d total=%d", cached, total)
	}
	if _, err := mediaUI.decodedImage(entry); err != nil {
		t.Fatal(err)
	}
	if mediaUI.decodes() != 2 {
		t.Fatalf("释放后再次解码次数 = %d，want 2", mediaUI.decodes())
	}
}

func writeTestPNG(t *testing.T, name string, side int) string {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, side, side))
	path := filepath.Join(t.TempDir(), name)
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(file, img); err != nil {
		t.Fatal(err)
	}
	file.Close()
	return path
}
