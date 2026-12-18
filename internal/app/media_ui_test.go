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

	"github.com/qiangyt/FeiCraft/internal/feishu"
	"github.com/qiangyt/FeiCraft/internal/media"
	coremodel "github.com/qiangyt/FeiCraft/internal/model"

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
	return metadata.Key, s.calls[metadata.Key] > 0 && metadata.Key != s.errKey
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
	tester, state, _ := mediaTester(store, messages, nil, nil, nil)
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
	if !tester.HasText("方案.pdf") || !tester.HasText("1.0 KiB") {
		t.Fatalf("文件元数据未展示: %v", tester.Texts())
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
