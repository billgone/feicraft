package app

import (
	"context"
	"errors"
	"fmt"
	"html"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"

	"github.com/billgone/feicraft/internal/feishu"
	"github.com/billgone/feicraft/internal/media"
	coremodel "github.com/billgone/feicraft/internal/model"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// MediaStore 是消息 UI 的下载边界；MediaService 可直接实现。
type MediaStore interface {
	Download(context.Context, *feishu.MediaMetadata) (media.Entry, error)
	CachedPath(*feishu.MediaMetadata) (string, bool)
}

// PreviewPresenter 是原生图片预览边界，测试用它捕获展示事件。
type PreviewPresenter interface {
	ShowImage(context.Context, media.Entry) error
	Close() error
}

// FileSaver 是系统保存流程边界，负责把下载内容写入用户选择的位置。
type FileSaver interface {
	SaveFile(context.Context, *feishu.MediaMetadata, string) (media.Entry, error)
}

// SaveChooser 返回用户选择的绝对路径，不应把服务端文件名直接拼成路径。
type SaveChooser interface {
	ChooseSaveFile(string) (string, error)
}

type mediaRowState struct {
	mu      sync.Mutex
	loading bool
	loaded  bool
	entry   media.Entry
	err     error
	message string
}

// MediaUI 管理富媒体行、视口懒加载和原生预览。挂载者拥有其生命周期。
type MediaUI struct {
	store   MediaStore
	preview PreviewPresenter
	saver   FileSaver
	chooser SaveChooser

	openFolder func(string) error

	mu            sync.Mutex
	rows          map[string]*mediaRowState
	decoded       map[string]ui.ImageSource
	decodeOrder   []string
	decodeBytes   map[string]int64
	decodedTotal  int64
	decodedBudget int64
	decodeCount   int
	previewOpen   bool
	previewEntry  media.Entry
	previewErr    string
	invalidate    func()
	accountCtx    context.Context
	accountCancel context.CancelFunc
	ctx           context.Context
	cancel        context.CancelFunc
	chatID        string
	generation    uint64
	closed        bool
}

// maxDecodedImages 限制驻留内存的解码位图数量；超出按先进先出淘汰。
const maxDecodedImages = 32

// maxDecodedSide 是解码位图的最大边（像素）：聊天图片展示宽 181 DIP、高
// 上限 480 DIP（2.5x DPI 约 452×1200 物理像素），链接预览窗 400 DIP 宽
// （约 1000 物理像素）。全尺寸解码真实图片（1080×1920=8.3MB、2858×1400
// =16MB）会把 32 张缓存推到 200MB+（2026-12-30 用户报告 400MB 内存）；
// 按显示所需缩放解码（MyGo DecodeBitmapScaled 均值缩放）保留清晰度并
// 把单张降到 ≤4MB。
const maxDecodedSide = 1024

// maxDecodedBytes 是解码位图缓存的总字节预算（w*h*4 近似）：即使缩放后
// 仍按预算淘汰最旧项，防止长会话滚动积累。单张超过预算时保留最新一张。
const maxDecodedBytes int64 = 32 << 20

// NewMediaUI 创建富媒体 UI；nil 保存器采用安全的错误回退。
func NewMediaUI(store MediaStore, preview PreviewPresenter, saver FileSaver, chooser SaveChooser) *MediaUI {
	accountCtx, accountCancel := context.WithCancel(context.Background())
	ctx, cancel := context.WithCancel(accountCtx)
	return &MediaUI{
		store: store, preview: preview, saver: saver, chooser: chooser,
		openFolder: mygo.Shell.OpenPath,
		rows:       map[string]*mediaRowState{}, decoded: map[string]ui.ImageSource{},
		decodeBytes: map[string]int64{}, decodedBudget: maxDecodedBytes,
		accountCtx: accountCtx, accountCancel: accountCancel, ctx: ctx, cancel: cancel,
	}
}

func (m *MediaUI) clearDecodedLocked() {
	m.decoded = map[string]ui.ImageSource{}
	m.decodeBytes = map[string]int64{}
	m.decodeOrder = nil
	m.decodedTotal = 0
}

// SwitchChat 切换当前会话。同会话无操作；实际切换会取消旧会话下载、清空
// 会话行与解码缓存，并从账号级 context 派生新会话 context。显式保存继续
// 使用账号级 context，不随会话切换取消。
func (m *MediaUI) SwitchChat(chatID string) {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed || m.chatID == chatID {
		return
	}
	if m.cancel != nil {
		m.cancel()
	}
	m.chatID = chatID
	m.generation++
	m.rows = map[string]*mediaRowState{}
	m.clearDecodedLocked()
	m.ctx, m.cancel = context.WithCancel(m.accountCtx)
}

// ReleaseDecoded 清空已解码位图缓存（保留下载/行状态）：切换会话时调用，
// 常驻解码内存由"历史累计"降为当前会话；切回旧会话按需从磁盘重新解码。
func (m *MediaUI) ReleaseDecoded() {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.clearDecodedLocked()
	m.mu.Unlock()
}

// Close 取消尚未完成的下载与保存，释放解码位图缓存与原生预览资源。
func (m *MediaUI) Close() error {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	m.closed = true
	m.generation++
	if m.cancel != nil {
		m.cancel()
	}
	if m.accountCancel != nil {
		m.accountCancel()
	}
	m.rows = map[string]*mediaRowState{}
	m.clearDecodedLocked()
	preview := m.preview
	m.mu.Unlock()
	if preview != nil {
		return preview.Close()
	}
	return nil
}

// decodedImage 按内容稳定的缓存键复用解码位图，避免逐帧重复读盘与解码。
// 缓存键为对象路径加大小：缓存对象以内容哈希命名且完整性受校验，路径
// 不变即内容不变。
func (m *MediaUI) decodedImage(entry media.Entry) (ui.ImageSource, error) {
	key := entry.Path + "\x00" + strconv.FormatInt(entry.Size, 10)
	m.mu.Lock()
	generation := m.generation
	if source, ok := m.decoded[key]; ok {
		m.mu.Unlock()
		return source, nil
	}
	m.mu.Unlock()
	data, err := os.ReadFile(entry.Path)
	if err != nil {
		return nil, err
	}
	// 按显示所需最大边缩放解码（保留纵横比）；非位图（如 SVG）回退通用解码。
	var source ui.ImageSource
	if bitmap, decodeErr := ui.DecodeBitmapScaled(data, maxDecodedSide); decodeErr == nil {
		source = bitmap
	} else if source, err = ui.DecodeImage(data); err != nil {
		return nil, err
	}
	width, height := ui.ImageSize(source)
	bytes := int64(width) * int64(height) * 4
	m.mu.Lock()
	if m.closed || generation != m.generation {
		m.mu.Unlock()
		return source, nil
	}
	if _, ok := m.decoded[key]; !ok {
		m.decoded[key] = source
		m.decodeOrder = append(m.decodeOrder, key)
		m.decodeBytes[key] = bytes
		m.decodedTotal += bytes
		m.decodeCount++
		budget := m.decodedBudget
		if budget <= 0 {
			budget = maxDecodedBytes
		}
		for len(m.decodeOrder) > maxDecodedImages || (m.decodedTotal > budget && len(m.decodeOrder) > 1) {
			oldest := m.decodeOrder[0]
			m.decodeOrder = m.decodeOrder[1:]
			delete(m.decoded, oldest)
			m.decodedTotal -= m.decodeBytes[oldest]
			delete(m.decodeBytes, oldest)
		}
	}
	m.mu.Unlock()
	return source, nil
}

// decodes 返回累计解码次数，供确定性测试观察复用行为。
func (m *MediaUI) decodes() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.decodeCount
}

func (m *MediaUI) refresh() {
	m.mu.Lock()
	invalidate := m.invalidate
	m.mu.Unlock()
	if invalidate != nil {
		invalidate()
	}
}

func (m *MediaUI) refreshGeneration(generation uint64) {
	m.mu.Lock()
	if m.closed || m.generation != generation {
		m.mu.Unlock()
		return
	}
	invalidate := m.invalidate
	m.mu.Unlock()
	if invalidate != nil {
		invalidate()
	}
}

func (m *MediaUI) rejectsLoad(chatID string) bool {
	if m == nil {
		return true
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.closed || m.chatID != "" && m.chatID != chatID
}

func (m *MediaUI) isClosed() bool {
	if m == nil {
		return true
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.closed
}

// rowKey 以会话、消息与媒体键构成稳定行键：消息在列表中的位置变化不重建
// 行状态，避免重复下载与状态抖动。
func (m *MediaUI) rowKey(message coremodel.Message) string {
	return fmt.Sprintf("%s:%s:%s", message.ChatID, message.ID, message.ImageKey)
}

func (m *MediaUI) row(message coremodel.Message) *mediaRowState {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed || m.chatID != "" && m.chatID != message.ChatID {
		return &mediaRowState{}
	}
	key := m.rowKey(message)
	row := m.rows[key]
	if row == nil {
		row = &mediaRowState{}
		m.rows[key] = row
	}
	return row
}

func mediaMetadataFor(message coremodel.Message) (*feishu.MediaMetadata, error) {
	kind := "file"
	if message.Kind == coremodel.MessageKindImage {
		kind = "image"
	}
	return media.Metadata(message.ID, message.ChatID, kind, message.ImageKey, message.FileName, message.FileMIME, message.FileSize)
}

func (m *MediaUI) load(c *ui.Context, message coremodel.Message, row *mediaRowState) {
	if m.rejectsLoad(message.ChatID) {
		return
	}
	metadata, err := mediaMetadataFor(message)
	if err != nil || m.store == nil {
		// 元数据构造失败必须留 Error 日志（AGENTS.md 第 19 条）：UI 灰框
		// 是可见错误态，缺失字段（如 key 为空）只有日志可查。
		appLogger.Error("媒体元数据不可用", "message_id", message.ID,
			"kind", message.Kind, "has_key", message.ImageKey != "", "err", err)
		row.mu.Lock()
		row.err = errors.New("媒体信息不可用")
		row.mu.Unlock()
		return
	}
	m.startLoad(message.ID, metadata, row)
}

// loadPreview 加载链接预览缩略图（DOC_IMAGE 密文下载与解密由下载层完成）。
func (m *MediaUI) loadPreview(messageID string, metadata *feishu.MediaMetadata, row *mediaRowState) {
	if m.isClosed() {
		return
	}
	if metadata != nil && m.rejectsLoad(metadata.ChatID) {
		return
	}
	if metadata == nil || m.store == nil {
		appLogger.Error("链接预览图元数据不可用", "message_id", messageID, "has_metadata", metadata != nil, "has_store", m.store != nil)
		row.mu.Lock()
		row.err = errors.New("预览图信息不可用")
		row.mu.Unlock()
		return
	}
	m.startLoad(messageID, metadata, row)
}

func (m *MediaUI) startLoad(messageID string, metadata *feishu.MediaMetadata, row *mediaRowState) {
	if m == nil || m.store == nil || metadata == nil || row == nil {
		return
	}
	m.mu.Lock()
	if m.closed || m.chatID != "" && m.chatID != metadata.ChatID {
		m.mu.Unlock()
		return
	}
	if m.chatID == "" {
		// 首次加载绑定会话，兼容直接挂载 MediaUI 的现有调用方。
		m.chatID = metadata.ChatID
	}
	ctx, generation := m.ctx, m.generation
	row.mu.Lock()
	if row.loading || row.loaded {
		row.mu.Unlock()
		m.mu.Unlock()
		return
	}
	row.loading, row.err = true, nil
	row.mu.Unlock()
	m.mu.Unlock()

	go func() {
		entry, downloadErr := m.store.Download(ctx, metadata)
		if downloadErr != nil && !errors.Is(downloadErr, context.Canceled) && !errors.Is(downloadErr, context.DeadlineExceeded) {
			// 媒体下载失败必须留 Error 日志（AGENTS.md 第 19 条）：UI 灰框
			// 是可见错误态，但根因（网络/凭据/解密）只有日志可查。
			appLogger.Error("媒体下载失败", "message_id", messageID, "kind", metadata.Kind, "key", metadata.Key,
				"err", downloadErr.Error())
		}
		m.mu.Lock()
		if m.closed || generation != m.generation || m.chatID != metadata.ChatID || ctx.Err() != nil {
			m.mu.Unlock()
			return
		}
		row.mu.Lock()
		row.loading, row.loaded, row.entry, row.err = false, downloadErr == nil, entry, downloadErr
		row.mu.Unlock()
		m.mu.Unlock()
		m.refreshGeneration(generation)
	}()
}

func (m *MediaUI) imageRow(c *ui.Context, message coremodel.Message, row *mediaRowState) {
	// 高度在构建本帧时同步派生（N-6：不能靠解码回调改行高）：已加载即读
	// 解码位图尺寸定高，未加载/失败回退默认 160，占位稳定。宽度按官方
	// 紧凑卡固定（181 DIP，像素实测 1912-2322 物理/2.5），Contain 完整显示。
	width := imageDisplayWidth
	height := imageDisplayDefaultHeight
	row.mu.Lock()
	loading, loaded, entry, loadErr := row.loading, row.loaded, row.entry, row.err
	row.mu.Unlock()
	var source ui.ImageSource
	if loaded {
		var err error
		source, err = m.decodedImage(entry)
		if err == nil {
			w, h := ui.ImageSize(source)
			if h > 0 {
				height = imageDisplayHeight(w/h, width)
			}
		} else {
			row.mu.Lock()
			row.loaded, row.err = false, errors.New("图片缓存损坏")
			row.mu.Unlock()
			loaded, loadErr, source = false, row.err, nil
		}
	}
	element := ui.ButtonBase(c).Key("image-" + m.rowKey(message)).Label("预览图片").Width(width).Height(height).
		Shrink(0).Radius(6).Clip()
	// 官方图片卡无底色（图片即卡）：加载完成纯图片显示，显式透明背景
	// （Contain 两侧灰条根因=ButtonBase 默认背景残留）；仅未加载/失败时
	// 底色占位（错误态可辨）。
	if !loaded {
		element = element.Background(c.Theme().SurfaceHover)
	} else {
		element = element.Background(ui.Transparent)
	}
	if element.InViewMargin(240) {
		m.load(c, message, row)
	}
	// Image 必须作为按钮子元素绘制（mentionChip 同构）：写成兄弟节点会脱离
	// 布局流错位绘制（真机电梯图纯灰空框、headless 探针复现）。Contain 完整
	// 显示整张图（官方对照：电梯图原样完整入框不裁切），行高按纵横比派生
	// （上限放宽到 480，竖图 9:16 也能完整入框），极端长图按 Contain 缩放。
	element.Children(func() {
		if source != nil {
			ui.Image(c, source).Fit(ui.Contain).Fill()
		}
	})
	if element.Clicked() {
		if !loaded && loadErr != nil {
			m.load(c, message, row)
		} else if loaded {
			m.openPreview(c, entry)
		}
	}
	if loading {
		ui.Text(c, "图片加载中…").FontSize(12)
	} else if loadErr != nil {
		ui.Text(c, "图片加载失败，点击重试").FontSize(12).TextColor(c.Theme().Danger)
	}
}

func (m *MediaUI) openPreview(c *ui.Context, entry media.Entry) {
	m.mu.Lock()
	m.previewOpen = true
	m.previewEntry = entry
	m.previewErr = ""
	m.mu.Unlock()
	if m.preview != nil {
		if err := m.preview.ShowImage(m.ctx, entry); err != nil {
			m.mu.Lock()
			m.previewErr = "图片预览失败"
			m.mu.Unlock()
		}
	}
}

// fileActions 文件卡右侧双图标（iter-009 #14，AC-11；spec §6）：云上传
// 图标触发现有保存流程（无障碍标签沿用"下载<文件名>"），文件夹图标打开
// 本地缓存目录（openFolder 边界注入，生产默认 Shell.OpenPath）。下载与
// 保存状态文案改由文件卡副行即时回显（fileCardHint）。
func (m *MediaUI) fileActions(c *ui.Context, message coremodel.Message, row *mediaRowState) {
	cloud := ui.ButtonBase(c).Size(28, 28).Center().Label("下载" + message.FileName).Key("save-" + m.rowKey(message))
	cloud.Children(func() {
		// 云上传/同步形状复用 IconRailSync（计划内新增图标仅
		// IconFileDoc/IconFileFolder）。
		ui.Icon(c, IconRailSync).FontSize(18).TextColor(pal(c).TextMuted)
	})
	if cloud.Clicked() {
		m.save(c, message, row)
	}
	folder := ui.ButtonBase(c).Size(28, 28).Center().Label("打开文件夹").Key("folder-" + m.rowKey(message))
	folder.Children(func() {
		ui.Icon(c, IconFileFolder).FontSize(18).TextColor(pal(c).TextMuted)
	})
	if folder.Clicked() {
		m.openCachedFolder(message)
	}
}

// openCachedFolder 打开文件所在本地缓存目录：仅已缓存（CachedPath 命中）
// 时触发，未缓存不打开。
func (m *MediaUI) openCachedFolder(message coremodel.Message) {
	if m.store == nil || m.openFolder == nil {
		return
	}
	metadata, err := mediaMetadataFor(message)
	if err != nil {
		return
	}
	if path, ok := m.store.CachedPath(metadata); ok {
		_ = m.openFolder(filepath.Dir(path))
	}
}

func (m *MediaUI) save(c *ui.Context, message coremodel.Message, row *mediaRowState) {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	generation, accountCtx := m.generation, m.accountCtx
	m.mu.Unlock()
	if m.saver == nil {
		row.mu.Lock()
		row.err, row.message = errors.New("保存不可用"), "保存失败"
		row.mu.Unlock()
		return
	}
	metadata, err := mediaMetadataFor(message)
	if err != nil {
		return
	}
	destination := ""
	if m.chooser != nil {
		destination, err = m.chooser.ChooseSaveFile(media.SafeFileName(message.FileName, "file", message.ImageKey))
		if err != nil {
			row.mu.Lock()
			row.message = "已取消保存"
			row.mu.Unlock()
			return
		}
	}
	if destination == "" {
		row.mu.Lock()
		row.message = "保存失败"
		row.mu.Unlock()
		return
	}
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	row.mu.Lock()
	if row.loading {
		row.mu.Unlock()
		m.mu.Unlock()
		return
	}
	row.loading, row.err, row.message = true, nil, ""
	row.mu.Unlock()
	m.mu.Unlock()
	go func() {
		_, saveErr := m.saver.SaveFile(accountCtx, metadata, destination)
		m.mu.Lock()
		if m.closed || generation != m.generation {
			m.mu.Unlock()
			return
		}
		row.mu.Lock()
		row.loading, row.err = false, saveErr
		if saveErr == nil {
			row.message = "已保存"
		}
		row.mu.Unlock()
		m.mu.Unlock()
		m.refreshGeneration(generation)
	}()
}

func (m *MediaUI) previewDialog(c *ui.Context) {
	ui.DialogBase(c, &m.previewOpen, func(backdrop, panel ui.Element) {
		panel.Width(560).Padding(16).Gap(12).Background(c.Theme().Surface).Border(1, c.Theme().Border).Radius(8).Children(func() {
			ui.Text(c, "图片预览").FontSize(16).FontWeight(600)
			if m.preview == nil {
				if source, err := m.decodedImage(m.previewEntry); err == nil {
					ui.Image(c, source).Size(520, 360)
				}
			}
			if m.previewErr != "" {
				ui.Text(c, m.previewErr)
			}
			if ui.Button(c, "关闭预览").Clicked() {
				m.previewOpen = false
			}
		})
	})
}

var (
	unsafeCardBlock = regexp.MustCompile(`(?is)<(script|style)\b[^>]*>.*?</(script|style)\s*>`)
	cardTag         = regexp.MustCompile(`(?s)<[^>]*>`)
	cardWhitespace  = regexp.MustCompile(`\s+`)
)

// safeCardSummary 只提取纯文本摘要，不保留链接、按钮、图片或任何 HTML。
func safeCardSummary(summary string) string {
	summary = unsafeCardBlock.ReplaceAllString(summary, " ")
	summary = cardTag.ReplaceAllString(summary, " ")
	summary = html.UnescapeString(summary)
	summary = strings.ReplaceAll(summary, "\u00a0", " ")
	summary = strings.TrimSpace(cardWhitespace.ReplaceAllString(summary, " "))
	runes := []rune(summary)
	if len(runes) > 240 {
		runes = append(runes[:240], []rune("…")...)
	}
	return string(runes)
}

// 图片消息卡展示几何（iter-009 N-6，AC-17；spec §6）：展示宽固定 300
// （与图片/文件卡内容宽一致，保证媒体按钮几何确定，供懒加载视口判定），
// 高度按解码位图纵横比派生并夹取在 [80, 320]，防极端长/宽图撑爆虚拟
// 列表；未加载/解码前保持默认 160，占位稳定、滚动锚点不跳。
const (
	imageDisplayWidth         float32 = 181
	imageDisplayDefaultHeight float32 = 160
	imageDisplayMinHeight     float32 = 80
	// 上限 480：竖图（9:16 宽高比）完整入框（官方 Contain 完整显示对照），
	// 原 320 上限会把竖图压扁或 Cover 裁掉上半（用户复验"图片好像被切掉了
	// 部分"根因）。极端长图按 Contain 缩放，虚拟列表高度可预测。
	// 注意：图片卡宽固定 181（官方紧凑卡），行高按纵横比派生（竖图行高≈181
	// ÷ 0.5625 = 322），Contain 完整显示不裁切、两侧正常留白（官方留白）。
	imageDisplayMaxHeight float32 = 480
)

// imageDisplayHeight 按纵横比派生图片展示高（spec §6）：高 = 展示宽 ÷
// 宽高比，上限 480、下限 80；宽高比或宽度非法（≤0）回退默认 160。
// 纯函数，UT 锚定各比例与上下限。
func imageDisplayHeight(aspect, containerWidth float32) float32 {
	if aspect <= 0 || containerWidth <= 0 {
		return imageDisplayDefaultHeight
	}
	height := containerWidth / aspect
	if height > imageDisplayMaxHeight {
		return imageDisplayMaxHeight
	}
	if height < imageDisplayMinHeight {
		return imageDisplayMinHeight
	}
	return height
}

// MediaFileSaver 用应用缓存服务实现原生文件保存流程。
type MediaFileSaver struct{ service *media.Service }

func NewMediaFileSaver(service *media.Service) *MediaFileSaver {
	return &MediaFileSaver{service: service}
}

func (s *MediaFileSaver) SaveFile(ctx context.Context, metadata *feishu.MediaMetadata, destination string) (media.Entry, error) {
	if s == nil || s.service == nil {
		return media.Entry{}, errors.New("媒体保存服务不可用")
	}
	if !filepath.IsAbs(destination) || filepath.Base(destination) == "." || filepath.Base(destination) == string(filepath.Separator) || media.SafeFileName(filepath.Base(destination), "file", "") != filepath.Base(destination) {
		return media.Entry{}, errors.New("保存文件名不安全")
	}
	return s.service.Save(ctx, metadata, destination)
}

// dialogPreviewPresenter 使用原生预览对话框展示图片，兼容不支持系统 Quick Look 的平台。
type dialogPreviewPresenter struct{}

func (dialogPreviewPresenter) ShowImage(context.Context, media.Entry) error { return nil }
func (dialogPreviewPresenter) Close() error                                 { return nil }

// MyGoSaveChooser 使用 MyGo 系统保存对话框，不采用服务端路径。
type MyGoSaveChooser struct{}

func (MyGoSaveChooser) ChooseSaveFile(name string) (string, error) {
	return mygo.Dialog.Save(mygo.SaveDialogOptions{Title: "保存文件", DefaultPath: media.SafeFileName(name, "file", ""), ButtonLabel: "保存"})
}

// DefaultSaveChooser 使用系统下载目录，并仅保留安全文件名。
type DefaultSaveChooser struct{}

func (DefaultSaveChooser) ChooseSaveFile(name string) (string, error) {
	base, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(base, "Downloads", media.SafeFileName(name, "file", "")), nil
}
