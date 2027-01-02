package app

import (
	"strings"

	coremodel "github.com/billgone/feicraft/internal/model"

	"github.com/egoist/mygo/ui"
)

// 迭代 023：飞书默认表情占位文本 → Unicode emoji 映射。飞书 TEXT 消息中
// 表情以 [笑哭]/[微笑] 等占位文本表示，官方渲染为对应表情图片；本实现用
// Unicode emoji 字符渲染（系统 emoji 字体显示彩色），不认识的占位保留
// 原文本（禁静默兜底：未收录的占位原样可见，不吞掉）。[OK] 例外：官方是
// 橙色艺术字（ReactionOK 令牌），不走 Unicode 👌，由正文渲染层分段着色。
// emojiPlaceholders 飞书默认表情占位文本 → Unicode emoji（常用默认表情集；
// 未收录的占位保留原文本，后续可按需扩充）。
var emojiPlaceholders = map[string]string{
	"笑哭": "😂", "微笑": "🙂", "点赞": "👍", "鼓掌": "👏",
	"玫瑰": "🌹", "爱心": "❤️", "呲牙": "😁", "大笑": "😄", "偷笑": "😏",
	"调皮": "😜", "鬼脸": "😝", "可爱": "😊", "憨笑": "😃", "坏笑": "😈",
	"尴尬": "😅", "紧张": "😰", "流汗": "😓", "流泪": "😢", "大哭": "😭",
	"委屈": "🥺", "生气": "😠", "愤怒": "😡", "惊讶": "😲", "震惊": "😱",
	"恐惧": "😨", "无语": "😑", "白眼": "🙄", "疑问": "❓", "思考": "🤔",
	"睡觉": "😴", "困": "🥱", "口罩": "😷", "生病": "🤒", "受伤": "🤕",
	"加油": "💪", "胜利": "✌️", "握手": "🤝", "抱拳": "🙏", "祈祷": "🙏",
	"谢谢": "🙏", "再见": "👋", "挥手": "👋", "恭喜": "🎉", "庆祝": "🎉",
	"礼物": "🎁", "蛋糕": "🎂", "生日": "🎂", "烟花": "🎆", "爆竹": "🧨",
	"灯笼": "🏮", "福": "🧧", "红包": "🧧", "发财": "💰", "钱": "💰",
	"咖啡": "☕", "茶": "🍵", "啤酒": "🍺", "干杯": "🍻", "西瓜": "🍉",
	"苹果": "🍎", "香蕉": "🍌", "葡萄": "🍇", "草莓": "🍓", "橙子": "🍊",
	"柠檬": "🍋", "桃子": "🍑", "樱桃": "🍒", "芒果": "🥭", "菠萝": "🍍",
	"月亮": "🌙", "星星": "⭐", "太阳": "☀️", "彩虹": "🌈", "云": "☁️",
	"雨": "🌧️", "雪": "❄️", "闪电": "⚡", "火": "🔥", "水": "💧",
	"花": "🌸", "草": "🌿", "树": "🌳", "向日葵": "🌻", "郁金香": "🌷",
	"蝴蝶": "🦋", "蜜蜂": "🐝", "狗": "🐶", "猫": "🐱", "兔子": "🐰",
	"熊猫": "🐼", "猴子": "🐵", "猪": "🐷", "牛": "🐮", "羊": "🐑",
	"马": "🐴", "鸡": "🐔", "鸭": "🦆", "鹅": "🦢", "鹰": "🦅",
	"企鹅": "🐧", "鸟": "🐦", "鱼": "🐟", "鲨鱼": "🦈", "鲸鱼": "🐳",
	"海豚": "🐬", "章鱼": "🐙", "螃蟹": "🦀", "虾": "🦐", "蜗牛": "🐌",
	"乌龟": "🐢", "青蛙": "🐸", "蛇": "🐍", "龙": "🐉", "狮子": "🦁",
	"老虎": "🐯", "熊": "🐻", "考拉": "🐨", "狐狸": "🦊", "狼": "🐺",
}

// replaceEmojiPlaceholders 把文本中的 [xxx] 表情占位替换为 Unicode emoji
// 字符；不认识的 [xxx] 保留原文本（可见错误态，不吞掉）。
func replaceEmojiPlaceholders(text string) string {
	if !strings.Contains(text, "[") {
		return text
	}
	var b strings.Builder
	for i := 0; i < len(text); {
		if text[i] == '[' {
			if j := strings.IndexByte(text[i:], ']'); j > 1 {
				name := text[i+1 : i+j]
				if emoji, ok := emojiPlaceholders[name]; ok {
					b.WriteString(emoji)
					i += j + 1
					continue
				}
			}
		}
		b.WriteByte(text[i])
		i++
	}
	return b.String()
}

// renderBodyWithEmoji 渲染正文表情与 http(s) 链接：官方艺术字优先（雪碧图
// 子图 24x24 DIP），未收录的占位回退 Unicode emoji 字符（系统字体），未收录
// 且无映射保留原文本；http(s) 链接按官方样式以品牌蓝渲染并可点击经系统
// 浏览器打开（官方窗口对照：URL 为蓝色可点击文本）。
type bodyParagraphTracker func(ui.Element) ui.Element

func renderBodyWithEmoji(c *ui.Context, text string, previews []coremodel.URLPreview) {
	renderBodyWithEmojiTracked(c, text, previews, trackParagraph)
}

func renderBodyWithEmojiTracked(c *ui.Context, text string, previews []coremodel.URLPreview, track bodyParagraphTracker) {
	if !hasInlineSpecial(text) {
		track(ui.Text(c, text).FontSize(FontBody).TextColor(pal(c).TextPrimary))
		return
	}
	ui.Row(c).Wrap().Gap(0).AlignItems(ui.Center).Children(func() {
		renderInlineBodyTracked(c, text, previews, track)
	})
}

// hasInlineSpecial 判断文本是否含表情占位或 http(s) 链接。
func hasInlineSpecial(text string) bool {
	return strings.ContainsAny(text, "[") || strings.Contains(text, "http://") || strings.Contains(text, "https://")
}

// renderInlineBody 把文本按官方富文本顺序直接发射到当前容器（表情图/文本/
// 蓝色链接按钮），供普通正文 Row.Wrap 与 @提及分段复用。未知 [占位] 与
// 未收录表情保留原文本（可见错误态，不吞内容）。
func renderInlineBody(c *ui.Context, text string, previews []coremodel.URLPreview) {
	renderInlineBodyTracked(c, text, previews, trackParagraph)
}

func renderInlineBodyTracked(c *ui.Context, text string, previews []coremodel.URLPreview, track bodyParagraphTracker) {
	for i := 0; i < len(text); {
		if strings.HasPrefix(text[i:], "http://") || strings.HasPrefix(text[i:], "https://") {
			end := i
			for end < len(text) && text[end] > ' ' && text[end] < 0x80 {
				end++
			}
			raw := text[i:end]
			url := strings.TrimRight(raw, ".,;:!?)]}")
			if url != "" {
				if hasURLPreview(previews, url) {
					// 挂点命中：渲染"链接预览"卡（官方卡片形态骨架）。
					// 标题来自 cmd 1310 预览实体（控制器回填），未拉取/
					// 服务端无标题时以 URL 本身展示，不伪造标题。
					emitLinkCard(c, url, urlPreviewTitleFor(previews, url))
				} else {
					emitLink(c, url)
				}
				i += len(url)
				continue
			}
		}
		if text[i] == '[' {
			if j := strings.IndexByte(text[i:], ']'); j > 1 {
				name := text[i+1 : i+j]
				if src := emojiSpriteSource(name); src != nil {
					// 官方艺术字：雪碧图子图 24x24 DIP（96x96 源区缩放）。
					ui.Image(c, src).Fit(ui.Contain).Size(24, 24)
					i += j + 1
					continue
				}
				if emoji, ok := emojiPlaceholders[name]; ok {
					track(ui.Text(c, emoji).FontSize(FontBody).TextColor(pal(c).TextPrimary))
					i += j + 1
					continue
				}
			}
		}
		// 普通文本段（到下一个 [ 或 http(s) 开头或末尾）。当前位置本身可能
		// 就是未识别的 '['/链接前缀，必须从 i+1 查找，否则 next=0 会死循环。
		next := nextInlineSpecial(text, i+1)
		if next <= i {
			next = len(text)
		}
		segment := text[i:next]
		if segment != "" {
			track(ui.Text(c, segment).FontSize(FontBody).TextColor(pal(c).TextPrimary))
		}
		i = next
	}
}

// nextInlineSpecial 返回 from 之后最早出现的表情占位/链接起点；无则返回 len。
func nextInlineSpecial(text string, from int) int {
	if from > len(text) {
		return len(text)
	}
	best := len(text)
	for _, marker := range []string{"[", "http://", "https://"} {
		if idx := strings.Index(text[from:], marker); idx >= 0 {
			if at := from + idx; at < best {
				best = at
			}
		}
	}
	return best
}

// hasURLPreview 判断 url 是否命中消息的链接预览挂点（URL 精确匹配；协议
// 挂点键即消息中的 URL）。
func hasURLPreview(previews []coremodel.URLPreview, url string) bool {
	for _, preview := range previews {
		if preview.URL == url {
			return true
		}
	}
	return false
}

// urlPreviewTitleFor 返回挂点的卡片标题（cmd 1310 回填）；未命中或无标题
// 返回空串。
func urlPreviewTitleFor(previews []coremodel.URLPreview, url string) string {
	for _, preview := range previews {
		if preview.URL == url {
			return strings.TrimSpace(preview.Title)
		}
	}
	return ""
}

// emitLinkCard 渲染挂点命中的"链接预览"卡：圆角容器 + 蓝色标题（cmd 3845
// 预览实体 ServerTitle；无标题回退 URL 本身），可点击经系统浏览器打开。
// 预览图（服务端下发的 ImageSetV2）留待后续接入，不加载网页。
func emitLinkCard(c *ui.Context, url, title string) {
	display := strings.TrimSpace(title)
	if display == "" {
		display = url
	}
	card := ui.ButtonBase(c).FillWidth().Radius(RadiusRow).Background(pal(c).BgDetail).Label("链接预览").Cursor(ui.CursorPointer)
	card.Children(func() {
		ui.Text(c, display).FontSize(FontBody).TextColor(pal(c).Accent)
	})
	if card.Clicked() {
		c.OpenURL(strings.TrimSpace(url))
		c.Invalidate()
	}
}

// emitLink 渲染一个 http(s) 链接：品牌蓝文本、可点击经系统浏览器打开；悬停
// 叠加 HoverFill（与 @提及/按钮同口径）。仅 http/https 可点（协议白名单）。
func emitLink(c *ui.Context, url string) {
	link := ui.ButtonBase(c).Label(url).Shrink(0).Cursor(ui.CursorPointer)
	link.Children(func() {
		ui.Text(c, url).FontSize(FontBody).TextColor(pal(c).Accent)
	})
	if link.Clicked() {
		c.OpenURL(strings.TrimSpace(url))
		c.Invalidate()
	}
}
