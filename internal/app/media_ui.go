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

	"github.com/qiangyt/FeiCraft/internal/feishu"
	"github.com/qiangyt/FeiCraft/internal/media"
	coremodel "github.com/qiangyt/FeiCraft/internal/model"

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

	mu           sync.Mutex
	rows         map[string]*mediaRowState
	decoded      map[string]ui.ImageSource
	decodeOrder  []string
	decodeCount  int
	previewOpen  bool
	previewEntry media.Entry
	previewErr   string
	invalidate   func()
	ctx          context.Context
	cancel       context.CancelFunc
}

// maxDecodedImages 限制驻留内存的解码位图数量；超出按先进先出淘汰。
const maxDecodedImages = 32

// NewMediaUI 创建富媒体 UI；nil 保存器采用安全的错误回退。
func NewMediaUI(store MediaStore, preview PreviewPresenter, saver FileSaver, chooser SaveChooser) *MediaUI {
	ctx, cancel := context.WithCancel(context.Background())
	return &MediaUI{
		store: store, preview: preview, saver: saver, chooser: chooser,
		rows: map[string]*mediaRowState{}, decoded: map[string]ui.ImageSource{},
		ctx: ctx, cancel: cancel,
	}
}

// Close 取消尚未完成的下载与保存，释放解码位图缓存与原生预览资源。
func (m *MediaUI) Close() error {
	m.cancel()
	m.mu.Lock()
	m.decoded = map[string]ui.ImageSource{}
	m.decodeOrder = nil
	m.mu.Unlock()
	if m.preview != nil {
		return m.preview.Close()
	}
	return nil
}

// decodedImage 按内容稳定的缓存键复用解码位图，避免逐帧重复读盘与解码。
// 缓存键为对象路径加大小：缓存对象以内容哈希命名且完整性受校验，路径
// 不变即内容不变。
func (m *MediaUI) decodedImage(entry media.Entry) (ui.ImageSource, error) {
	key := entry.Path + "\x00" + strconv.FormatInt(entry.Size, 10)
	m.mu.Lock()
	if source, ok := m.decoded[key]; ok {
		m.mu.Unlock()
		return source, nil
	}
	m.mu.Unlock()
	data, err := os.ReadFile(entry.Path)
	if err != nil {
		return nil, err
	}
	source, err := ui.DecodeImage(data)
	if err != nil {
		return nil, err
	}
	m.mu.Lock()
	if _, ok := m.decoded[key]; !ok {
		m.decoded[key] = source
		m.decodeOrder = append(m.decodeOrder, key)
		m.decodeCount++
		for len(m.decodeOrder) > maxDecodedImages {
			oldest := m.decodeOrder[0]
			m.decodeOrder = m.decodeOrder[1:]
			delete(m.decoded, oldest)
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

// rowKey 以会话、消息与媒体键构成稳定行键：消息在列表中的位置变化不重建
// 行状态，避免重复下载与状态抖动。
func (m *MediaUI) rowKey(message coremodel.Message) string {
	return fmt.Sprintf("%s:%s:%s", message.ChatID, message.ID, message.ImageKey)
}

func (m *MediaUI) row(message coremodel.Message) *mediaRowState {
	m.mu.Lock()
	defer m.mu.Unlock()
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
	metadata, err := mediaMetadataFor(message)
	if err != nil || m.store == nil {
		row.mu.Lock()
		row.err = errors.New("媒体信息不可用")
		row.mu.Unlock()
		return
	}
	row.mu.Lock()
	if row.loading || row.loaded {
		row.mu.Unlock()
		return
	}
	row.loading, row.err = true, nil
	row.mu.Unlock()
	go func() {
		entry, downloadErr := m.store.Download(m.ctx, metadata)
		row.mu.Lock()
		row.loading, row.loaded, row.entry, row.err = false, downloadErr == nil, entry, downloadErr
		row.mu.Unlock()
		m.refresh()
	}()
}

func (m *MediaUI) imageRow(c *ui.Context, message coremodel.Message, row *mediaRowState) {
	element := ui.ButtonBase(c).Key("image-" + m.rowKey(message)).Label("预览图片").Height(160).FillWidth().Background(c.Theme().SurfaceHover).Radius(6)
	if element.InViewMargin(240) {
		m.load(c, message, row)
	}
	row.mu.Lock()
	loading, loaded, entry, loadErr := row.loading, row.loaded, row.entry, row.err
	row.mu.Unlock()
	if loaded {
		source, err := m.decodedImage(entry)
		if err == nil {
			ui.Image(c, source).Size(300, 160)
		}
		if err != nil {
			row.mu.Lock()
			row.loaded, row.err = false, errors.New("图片缓存损坏")
			row.mu.Unlock()
			loaded, loadErr = false, row.err
		}
	}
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

func (m *MediaUI) fileRow(c *ui.Context, message coremodel.Message, row *mediaRowState) {
	button := ui.Button(c, "下载"+message.FileName).Key("save-" + m.rowKey(message))
	if button.Clicked() {
		m.save(c, message, row)
	}
	row.mu.Lock()
	loading, loadErr, saveMessage := row.loading, row.err, row.message
	row.mu.Unlock()
	if loading {
		ui.Text(c, "处理中…").FontSize(12)
	} else if loadErr != nil {
		ui.Text(c, "保存失败，可重试").FontSize(12).TextColor(c.Theme().Danger)
	} else if saveMessage != "" {
		ui.Text(c, saveMessage).FontSize(12)
	}
}

func (m *MediaUI) save(c *ui.Context, message coremodel.Message, row *mediaRowState) {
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
	row.mu.Lock()
	if row.loading {
		row.mu.Unlock()
		return
	}
	row.loading, row.err, row.message = true, nil, ""
	row.mu.Unlock()
	go func() {
		_, saveErr := m.saver.SaveFile(m.ctx, metadata, destination)
		row.mu.Lock()
		row.loading, row.err = false, saveErr
		if saveErr == nil {
			row.message = "已保存"
		}
		row.mu.Unlock()
		m.refresh()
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

func messageFileSize(size int64) string {
	if size <= 0 {
		return "大小未知"
	}
	units := []string{"B", "KiB", "MiB", "GiB"}
	value := float64(size)
	unit := 0
	for value >= 1024 && unit < len(units)-1 {
		value /= 1024
		unit++
	}
	if unit == 0 {
		return fmt.Sprintf("%d B", size)
	}
	return fmt.Sprintf("%.1f %s", value, units[unit])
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
