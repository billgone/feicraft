package app

// 迭代 023：表情选择器面板（点击 composer 表情按钮弹出官方表情网格，点击
// 插入到输入框）。官方表情面板形态：最常使用/默认表情网格；本实现显示
// 官方默认表情集（雪碧图子图 24x24 DIP），点击插入 [xxx] 占位到输入框。

import (
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"
)

// viewEmojiPanel 渲染表情选择器 Overlay：全屏透明背景层（点击卡外/Esc 关闭，
// 复用资料卡关闭模式）+ 面板（AttachTo composer 表情按钮上方）。面板内含官方默认
// 表情网格（Row.Wrap 每行 8 个），点击插入 [xxx] 占位到输入框。
const (
	emojiPanelTriggerGap     = float32(16)
	emojiPanelTriggerOffsetX = float32(10)
)

func (a *App) viewEmojiPanel(c *ui.Context, state nativeState) {
	if !a.emojiPanelOpen {
		return
	}
	ui.Overlay(c, func() {
		// 全屏透明背景层（Modal 吸收卡外点击；ButtonBase 无外观可点击）。
		back := ui.ButtonBase(c).Absolute().Left(0).Top(0).Right(0).Bottom(0).Modal().Label("表情面板背景").Shrink(0)
		escaped := back.OverlayShortcut(0, ui.KeyEscape)
		// 官方 messenger.asar 的 popupAlign 为 bc→tc、offset[-10,-16]：
		// 面板顶中锚到表情按钮底中，再上移 16 DIP、左移 10 DIP。
		panel := ui.Column(c).Width(320).Radius(8).Background(pal(c).BgNav).Padding(8).Gap(6).
			Label("表情选择器")
		if a.emojiAnchor.Valid() {
			panel.AttachTo(a.emojiAnchor, ui.AnchorBottom, ui.AnchorTop).
				MarginBottom(emojiPanelTriggerGap).MarginRight(emojiPanelTriggerOffsetX)
		} else {
			// 独立渲染测试无表情按钮时，保留以窗口底边为基准的
			// 46/82 DIP 锚点；生产路径始终使用实际按钮 AttachTo。
			panel.Absolute().Right(ComposerInset).Bottom(composerReplyHeight(state.activeReply != nil) + 8)
		}
		panel.Children(func() {
			ui.Text(c, "选择表情").FontSize(FontAux).TextColor(pal(c).TextMuted)
			// 全量表情可滚动（官方全量表情集，不限前 48）：ui.List 按行显示
			// （每行 8 个），固定高度 400 DIP 可滚动查看全部。
			names := emojiPanelNames()
			rows := (len(names) + 8) / 9
			ui.List(c, &a.emojiList, rows, func(i int) {
				start := i * 9
				end := start + 9
				if end > len(names) {
					end = len(names)
				}
				ui.Row(c).Gap(4).Children(func() {
					for _, name := range names[start:end] {
						a.emojiPanelItem(c, state, name)
					}
				})
			}).Height(400)
		})
		if escaped || back.Clicked() {
			a.emojiPanelOpen = false
			c.Invalidate()
		}
	})
}

// emojiPanelNames 返回面板显示的占位名列表（常用优先 + 其余按拼音序）。
func emojiPanelNames() []string {
	if emojiAtlas == nil {
		return nil
	}
	// 常用优先（官方"最常使用"近似）：OK/笑哭/微笑/点赞/玫瑰/爱心等。
	preferred := []string{"OK", "笑哭", "微笑", "赞", "玫瑰", "爱心", "呲牙", "大笑", "偷笑", "调皮", "可爱", "加油", "胜利", "握手", "抱拳", "谢谢"}
	seen := map[string]bool{}
	out := make([]string, 0, len(emojiAtlas.coords))
	for _, name := range preferred {
		if _, ok := emojiAtlas.coords[name]; ok && !seen[name] {
			out = append(out, name)
			seen[name] = true
		}
	}
	rest := make([]string, 0, len(emojiAtlas.coords))
	for name := range emojiAtlas.coords {
		if !seen[name] {
			rest = append(rest, name)
		}
	}
	sort.Strings(rest)
	return append(out, rest...)
}

// emojiReactionKey 面板占位名 → 官方表情键（emojiKeyToI18n keyMap，与
// reaction_type 同命名空间，iter-024 R4 回应选择器发送键）；未收录占位名
// 原样返回（调用方键为空才忽略，不静默假写成别的键）。
func emojiReactionKey(placeholder string) string {
	if emojiAtlas != nil {
		if key := emojiAtlas.keys[placeholder]; key != "" {
			return key
		}
	}
	return placeholder
}

// reactionPickerSheet 消息回应选择器（iter-024 R4，2026-12-29 官方截图
// captures/ui-iter024/official-own-toolbar-picker.png）：复用 composer
// "选择表情"面板骨架（emojiPanelItemPick 雪碧整格网格），面板承载由调用
// 方 vendor PopoverBase 提供（锚定点赞按钮、Esc/外部按压关闭、空间不足
// 自动翻转）。点击项以面板 keyMap 键发送回应（ReactToMessageWith），不
// 插入草稿。composer 表情面板行为不变。
func (a *App) reactionPickerSheet(c *ui.Context, messageID string, panel ui.Element) {
	panel.Width(320).Radius(8).Background(pal(c).BgNav).Padding(8).Gap(6).
		Label("表情选择器").MarginTop(4)
	panel.Children(func() {
		ui.Text(c, "选择表情").FontSize(FontAux).TextColor(pal(c).TextMuted)
		// 与 composer 面板同一数据源与网格布局（每行 9 个）；列表视口较
		// composer（400）收紧为 240：面板锚定点赞按钮下方，视口过高会在
		// 中小窗口触底被裁剪/翻转反盖工具条，收紧后常见窗口整面板落于
		// 按钮下方不遮挡。
		names := emojiPanelNames()
		rows := (len(names) + 8) / 9
		ui.List(c, &a.messageActions.reactionEmojiList, rows, func(i int) {
			start := i * 9
			end := start + 9
			if end > len(names) {
				end = len(names)
			}
			ui.Row(c).Gap(4).Children(func() {
				for _, name := range names[start:end] {
					a.emojiPanelItemPick(c, name, func(c *ui.Context, name string) {
						// 回应用途：以 keyMap 键发送回应并关闭选择器。
						a.reactToMessageWithTypeNow(messageID, emojiReactionKey(name))
						a.messageActions.closeReactionPicker()
						c.Invalidate()
					})
				}
			})
		}).Height(240)
	})
}

// emojiPanelItem 渲染面板中的一枚表情（composer 用途：官方雪碧图子图
// 24x24 DIP，点击插入 [name] 占位到输入框，iter-023 行为不变）。
func (a *App) emojiPanelItem(c *ui.Context, state nativeState, name string) {
	a.emojiPanelItemPick(c, name, func(c *ui.Context, name string) {
		// 插入表情占位到输入框（[name] 格式，与飞书 TEXT 表情占位一致）。
		a.controller.SetDraft(state.draft + "[" + name + "]")
		a.emojiPanelOpen = false
		c.Invalidate()
	})
}

// emojiPanelItemPick 渲染面板中的一枚表情，点击行为按面板用途分派
// （iter-024 R4）：onPick 由调用方注入——composer 用途插入草稿占位
// （emojiPanelItem 薄封装），回应用途以 keyMap 键发送回应（不插草稿）。
func (a *App) emojiPanelItemPick(c *ui.Context, name string, onPick func(*ui.Context, string)) {
	src := emojiSpriteSource(name)
	if src == nil {
		return
	}
	button := ui.ButtonBase(c).Size(28, 28).Label(name).Radius(4).Center().Shrink(0)
	applyHoverBackground(c, button, ui.Transparent, true)
	// hover 顺滑放大（官方 hover 表情放大并提示文字）：Animate 进度 0→1
	// 时 Size 24→32，配合 Tooltip 显示占位名。
	var target float32
	if button.Hovered() {
		target = 1
	}
	progress := button.Animate("emoji-hover-"+name, target, 150*time.Millisecond)
	size := 24 + 8*progress
	button.Children(func() {
		ui.Image(c, src).Fit(ui.Contain).Size(size, size)
	})
	button.Tooltip(name)
	if button.Clicked() && onPick != nil {
		onPick(c, name)
	}
}

// composerCompose 是输入法组合串（preedit）在 composer 显示层的呈现：
// Text 为组合中的拼音（如 ni'hao），Caret 为其在 draft 中的 rune 插入位；
// 零值（Text 空）表示当前无组合。组合串由框架编辑器持有、候选确认前不进
// draft，而 TextInputBase 文本色为透明（显示层代绘全部可见文本），故组合
// 串必须由显示层在插入位代绘，否则组合期间输入框空白（iter-038 用户截图
// 实证）。
type composerCompose struct {
	Text  string
	Caret int
}

// composerComposeOf 读取 input 元素的输入法组合状态。
func composerComposeOf(input ui.Element) composerCompose {
	text, caret := input.Composition()
	return composerCompose{Text: text, Caret: caret}
}

// renderComposerInput 渲染 composer 输入框的富文本显示层：把 draft 按 [xxx]
// 拆分，普通段文本显示，占位段显示官方表情图（24x24 DIP）——解决"点击后
// 表情符号录入输入框却变成了文字"（官方输入框表情显示为图片，非占位文本）。
// 组合非空时在插入位（Caret）拆开 draft，中间插入下划线拼音段（IME preedit
// 惯例，官方一致；未设 DecorationColor 时下划线取文本色，双主题成立）。
// 显示层 IgnoreInput(true) 不拦截输入（TextInputBase 编辑功能保留）。
// 行占满覆盖层全高并垂直居中：vendor layoutInput 把单行输入文本在其盒内
// 垂直居中，显示层必须同样居中才能让光标/选区落在可见文本处；不用 Wrap
// ——单行输入从不换行（超宽横向滚动），换行会让两套布局进一步分叉。
func renderComposerInput(c *ui.Context, draft string, compose composerCompose) {
	ui.Row(c).FillWidth().FillHeight().AlignItems(ui.Center).Children(func() {
		before, after := draft, ""
		if compose.Text != "" {
			caret := compose.Caret
			// Composition 的插入位恒在 [0, RuneCount(draft)]（框架编辑器
			// 光标不变式）；防御性夹回避免异常输入触发切片越界 panic。
			if n := utf8.RuneCountInString(draft); caret < 0 || caret > n {
				caret = min(max(caret, 0), n)
			}
			at := byteAtRune(draft, caret)
			before, after = draft[:at], draft[at:]
		}
		renderComposerSegments(c, before)
		if compose.Text != "" {
			ui.Text(c, compose.Text).FontSize(FontBody).TextColor(pal(c).TextPrimary).Underline()
		}
		renderComposerSegments(c, after)
	})
}

// renderComposerSegments 渲染一段已提交文本：按 [xxx] 拆分，普通段显示文
// 本，已收录占位段显示表情图。
func renderComposerSegments(c *ui.Context, s string) {
	for i := 0; i < len(s); {
		if s[i] == '[' {
			if j := strings.IndexByte(s[i:], ']'); j > 1 {
				name := s[i+1 : i+j]
				if src := emojiSpriteSource(name); src != nil {
					ui.Image(c, src).Fit(ui.Contain).Size(24, 24)
					i += j + 1
					continue
				}
			}
		}
		// 与消息正文解析同理：当前 '[' 未识别时从下一字节继续找，
		// 保证 next>0，未知占位原样显示且不死循环。
		next := strings.IndexByte(s[i+1:], '[')
		if next < 0 {
			next = len(s) - i
		} else {
			next++
		}
		segment := s[i : i+next]
		if segment != "" {
			ui.Text(c, segment).FontSize(FontBody).TextColor(pal(c).TextPrimary)
		}
		i += next
	}
}

// byteAtRune 返回 s 第 i 个 rune 的字节偏移（i ∈ [0, RuneCount(s)]）。
func byteAtRune(s string, i int) int {
	at := 0
	for ; i > 0 && at < len(s); i-- {
		_, size := utf8.DecodeRuneInString(s[at:])
		at += size
	}
	return at
}
