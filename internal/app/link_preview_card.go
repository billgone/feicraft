package app

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"

	"github.com/billgone/feicraft/internal/media"
	coremodel "github.com/billgone/feicraft/internal/model"

	"github.com/egoist/mygo/ui"
)

// linkPreviewImageWidth 是普通图片（无服务端宽高比）的自然比例派生基准。
// DOC_IMAGE 使用服务端 style.aspect_ratio（百分数，178 → 1.78）固定预览窗。
const (
	linkPreviewCardMaxWidth   float32 = 400
	linkPreviewCardPadding    float32 = 12
	linkPreviewCardGap        float32 = 8
	linkPreviewCardRadius     float32 = 6
	linkPreviewImageWidth     float32 = 340
	linkPreviewImageMinHeight float32 = 120
	linkPreviewImageMaxHeight float32 = 360
)

// clampLinkPreviewHeight 夹取预览图高度到官方卡片的合理区间。
func clampLinkPreviewHeight(h float32) float32 {
	if h < linkPreviewImageMinHeight {
		return linkPreviewImageMinHeight
	}
	if h > linkPreviewImageMaxHeight {
		return linkPreviewImageMaxHeight
	}
	return h
}

// errorsNewImageCorrupted 与图片消息行同口径的缓存损坏错误。
func errorsNewImageCorrupted() error { return errors.New("图片缓存损坏") }

// 链接预览卡（iter-023 方案 C 渲染层，2026-12-26 官方截图对照：华瑞知识库poc
// sheets 链接卡）。结构严格对齐官方：
//  1. 容器：深灰圆角卡（BgFileCard），满内容宽，内边距 12；无气泡底（卡片
//     直接坐在消息区背景上）；
//  2. 标题行：蓝色文档图标（自绘 IconFileDoc，Accent）+ 蓝色标题
//     （ServerTitle，无标题回退 URL），整行可点击经系统浏览器打开；
//  3. 预览图：服务端预览实体 DOC_IMAGE 组件的加密缩略图（cmd 1310 拉取，
//     密文下载+解密走 media 管线，按 preview_id 缓存）经 InView 懒加载，
//     按服务端 aspect_ratio 固定预览窗、顶部对齐 Cover 裁剪；未下发不占位；
//  4. 分隔线（HoverLine）与底部行：FooterText（正文色，官方样本
//     "你可编辑"）+ 撑开 + 复制图标（点击复制原始链接到剪贴板）；
//  5. 标题/图/底行均缺失时退化为简易形态（仅标题行）。
// 预览数据缺失不是兜底而是官方同构行为（官方同样按数据有无渲染部件）；
// 拉取失败由控制器 Warn 可观测。

// linkPreviewCard 渲染挂点命中的链接预览卡；返回容器元素供悬停覆盖层锚定。
func (s *messageListState) linkPreviewCard(c *ui.Context, message coremodel.Message, preview coremodel.URLPreview, key string) ui.Element {
	display := strings.TrimSpace(preview.Title)
	if display == "" {
		display = preview.URL
	}
	card := ui.Column(c).FillWidth().MaxWidth(linkPreviewCardMaxWidth).Radius(linkPreviewCardRadius).
		Background(linkPreviewCardBackground(c)).Gap(linkPreviewCardGap).Padding(linkPreviewCardPadding).Shrink(0).
		Role(ui.RoleGroup).Label("链接预览")
	card.Children(func() {
		// 标题行：图标 + 蓝色标题，整行可点击。
		titleRow := ui.ButtonBase(c).FillWidth().Label("打开链接").Cursor(ui.CursorPointer)
		applyHoverBackground(c, titleRow, ui.Transparent, true)
		titleRow.Children(func() {
			ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Icon(c, IconFileDoc).FontSize(16).TextColor(linkPreviewTitleColor(c))
				ui.Text(c, display).FontSize(FontBody).FixedLineHeight(22).FontWeight(500).TextColor(linkPreviewTitleColor(c)).SingleLine().Ellipsis("…")
			})
		})
		if titleRow.Clicked() {
			c.OpenURL(strings.TrimSpace(preview.URL))
			c.Invalidate()
		}
		// 预览图：仅服务端下发 image key 时渲染（media 懒加载管线）；整图可
		// 点击经系统浏览器打开原始链接（与标题行同行为）。
		hasImage := strings.TrimSpace(preview.PreviewImageURL) != "" || strings.TrimSpace(preview.PreviewImageKey) != ""
		if hasImage && s.Media != nil {
			s.linkPreviewImage(c, message, preview)
		}
		// 底部行：仅服务端下发文本时渲染（官方样本 "你可编辑" + 复制按钮）。
		footer := strings.TrimSpace(preview.FooterText)
		if footer == "" {
			return
		}
		ui.Row(c).FillWidth().Gap(0).AlignItems(ui.Center).Children(func() {
			ui.Box(c).FillWidth().Height(1).Background(pal(c).HoverLine)
		})
		ui.Row(c).FillWidth().Height(24).Gap(0).AlignItems(ui.Center).Children(func() {
			trackParagraph(ui.Text(c, footer).FontSize(FontBody).FixedLineHeight(20).TextColor(pal(c).TextPrimary))
			ui.Box(c).Grow(1)
			copyButton := ui.ButtonBase(c).Size(24, 24).Radius(6).Center().Shrink(0).Label("复制链接").Tooltip("复制链接").Cursor(ui.CursorPointer)
			applyHoverBackground(c, copyButton, ui.Transparent, true)
			copyButton.Children(func() {
				ui.Icon(c, IconLinkCopy).FontSize(16).TextColor(pal(c).TextSecondary)
			})
			if copyButton.Clicked() {
				c.WriteClipboard(strings.TrimSpace(preview.URL))
				c.Invalidate()
			}
		})
	})
	_ = key
	return card
}

// linkPreviewImage 加载并渲染卡片预览图：伪消息索引复用 media 管线
// （chatID/messageID#url/PreviewImageKey 与聊天图片同一下载+缓存+解码链
// 路，懒加载 InView）。DOC_IMAGE 按服务端 aspect_ratio 固定宽高比，图片
// 顶部对齐 Cover 裁剪为官方预览窗；普通 ImageSet 无比例时沿用自然比例。
func (s *messageListState) linkPreviewImage(c *ui.Context, message coremodel.Message, preview coremodel.URLPreview) {
	pseudo := coremodel.Message{
		ID:       message.ID + "#link:" + preview.URL,
		ChatID:   message.ChatID,
		Kind:     coremodel.MessageKindImage,
		ImageKey: previewImageCacheKey(preview),
	}
	row := s.Media.row(pseudo)
	row.mu.Lock()
	loaded, entry := row.loaded, row.entry
	row.mu.Unlock()
	var source ui.ImageSource
	aspectRatio := preview.PreviewImageAspectRatio
	height := float32(160)
	if loaded {
		if decoded, err := s.Media.decodedImage(entry); err == nil {
			source = decoded
			if aspectRatio <= 0 {
				if w, h := ui.ImageSize(source); w > 0 && h > 0 {
					height = clampLinkPreviewHeight(float32(h) / float32(w) * linkPreviewImageWidth)
				}
			}
		} else {
			row.mu.Lock()
			row.loaded, row.err = false, errorsNewImageCorrupted()
			row.mu.Unlock()
		}
	}
	// 失败/加载中占位保持可见（灰框即错误态，load 已有 Error 日志）；不再
	// 自动重试（点击预览图/标题可打开原始内容，预览图失败不阻断主流程）。
	// 官方 DOC_IMAGE：固定比例窗口 + 图片 width:100%/height:auto，从顶部
	// 自然显示并由窗口裁掉底部；宽图下方留白（--static-white 白底）。
	// ButtonBase 是居中子元素的 Row，会破坏顶部裁剪，因此点击层在外侧、
	// 裁剪窗口用内层 Box 承载。
	baseColor := ui.RGB(255, 255, 255)
	if aspectRatio <= 0 || source == nil {
		baseColor = c.Theme().SurfaceHover
	}
	clickable := ui.ButtonBase(c).FillWidth().Shrink(0).Label("链接预览图").Cursor(ui.CursorPointer)
	var box ui.Element
	clickable.Children(func() {
		inner := ui.Box(c).FillWidth().Clip().Shrink(0)
		if aspectRatio > 0 {
			inner = inner.AspectRatio(aspectRatio)
		} else {
			inner = inner.Height(height)
		}
		applyHoverBackground(c, inner, baseColor, true)
		if inner.InViewMargin(240) {
			if strings.TrimSpace(preview.PreviewImageURL) != "" {
				chatID := strings.TrimSpace(message.ChatID)
				if chatID == "" {
					chatID = strings.TrimSpace(s.chatID)
				}
				metadata, err := media.PreviewImageMetadata(message.ID, chatID, previewImageCacheKey(preview),
					preview.PreviewImageURL, preview.PreviewImageSecretKey, preview.PreviewImageSecretType, preview.PreviewImageSecretNonce)
				if err != nil {
					appLogger.Error("链接预览图元数据不可用", "message_id", message.ID, "err", err.Error())
					row.mu.Lock()
					row.err = errors.New("预览图信息不可用")
					row.mu.Unlock()
				} else {
					s.Media.loadPreview(message.ID, metadata, row)
				}
			} else {
				s.Media.load(c, pseudo, row)
			}
		}
		inner.Children(func() {
			if source != nil {
				ui.Image(c, source).FillWidth()
			}
			// 官方 --fill-img-mask：悬停遮罩叠在图片上方（Box 背景会被图片
			// 盖住不可见）。暗色 rgba(0,0,0,.12) 官方 CSS 实测；明色官方无
			// 截图，按同族半透明遮罩推断黑 6%（待真机校准）。
			if source != nil && inner.Hovered() {
				ui.Box(c).Absolute().Left(0).Top(0).Right(0).Bottom(0).Background(linkPreviewImageMask(c))
			}
		})
		box = inner
	})
	if clickable.Clicked() {
		c.OpenURL(strings.TrimSpace(preview.URL))
		c.Invalidate()
	}
	_ = box
}

// linkPreviewCardBackground 返回官方嵌入消息卡底：暗色/官方深色实测
// #373737（imtoken-message-card-bg-body-embed），明色沿用文件卡层级。
func linkPreviewCardBackground(c *ui.Context) ui.Color {
	if c.Theme().Dark {
		return ui.Hex("#373737")
	}
	return pal(c).BgFileCard
}

// linkPreviewTitleColor 返回官方链接色：暗色/官方深色实测 #4C88FF
// （text-link-normal），明色沿用品牌链接色。
func linkPreviewTitleColor(c *ui.Context) ui.Color {
	if c.Theme().Dark {
		return ui.Hex("#4C88FF")
	}
	return pal(c).Accent
}

// linkPreviewImageMask 返回预览图悬停遮罩：暗色 rgba(0,0,0,.12) 官方 CSS
// （--fill-img-mask）实测；明色官方无截图，按同族半透明遮罩推断黑 6%。
func linkPreviewImageMask(c *ui.Context) ui.Color {
	if c.Theme().Dark {
		return ui.RGBA(0, 0, 0, 0.12)
	}
	return ui.RGBA(0, 0, 0, 0.06)
}

// previewImageCacheKey 是链接预览缩略图的稳定缓存键：优先 preview_id，
// 缺失时用 URL 哈希（安全路径段，避免 URL 的斜杠进入磁盘缓存键）。
func previewImageCacheKey(preview coremodel.URLPreview) string {
	if id := strings.TrimSpace(preview.PreviewID); id != "" {
		return id
	}
	sum := sha256.Sum256([]byte(preview.URL))
	return "url_" + hex.EncodeToString(sum[:8])
}
