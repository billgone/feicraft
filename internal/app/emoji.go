package app

import (
	"strings"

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

// renderBodyWithEmoji 渲染正文表情：官方艺术字优先（雪碧图子图 24x24 DIP），
// 未收录的占位回退 Unicode emoji 字符（系统字体），未收录且无映射保留原文本。
// 官方表情是定制小黄脸图片（官方艺术字），用户要求全部使用官方艺术字。
func renderBodyWithEmoji(c *ui.Context, text string) {
	if !strings.Contains(text, "[") {
		ui.Text(c, text).FontSize(FontBody).TextColor(pal(c).TextPrimary)
		return
	}
	ui.Row(c).Wrap().Gap(0).AlignItems(ui.Center).Children(func() {
		for i := 0; i < len(text); {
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
						ui.Text(c, emoji).FontSize(FontBody).TextColor(pal(c).TextPrimary)
						i += j + 1
						continue
					}
				}
			}
			// 普通文本段（到下一个 [ 或末尾）。当前位置本身可能就是未识别
			// 的 '['，必须从 i+1 查找，否则 next=0 会让渲染帧死循环。
			next := strings.IndexByte(text[i+1:], '[')
			if next < 0 {
				next = len(text) - i
			} else {
				next++
			}
			segment := text[i : i+next]
			if segment != "" {
				ui.Text(c, segment).FontSize(FontBody).TextColor(pal(c).TextPrimary)
			}
			i += next
		}
	})
}
