package app

import (
	"fmt"
	"strings"
	"time"

	coremodel "github.com/qiangyt/FeiCraft/internal/model"

	"github.com/egoist/mygo/ui"
)

// messageListState 保存活动会话的虚拟列表位置。切换会话时重置，同一会话
// 重新挂载或前插历史时保留 ListState，以稳定滚动锚点。
type messageListState struct {
	list   ui.ListState
	chatID string
}

func (s *messageListState) reset(chatID string) {
	if s.chatID == chatID {
		return
	}
	s.chatID = chatID
	s.list = ui.ListState{}
}

func (s *messageListState) view(c *ui.Context, messages []coremodel.Message, emptyText string) {
	theme := c.Theme()
	labels := make([]string, len(messages))
	for i, message := range messages {
		labels[i] = messageListLabel(message)
	}
	summary := emptyText
	if len(messages) > 0 {
		summary = strings.Join(labels, "\n")
	}
	ui.Column(c).Grow(1).Background(theme.Surface).Border(1, theme.Border).Radius(8).Children(func() {
		// 保留稳定的 RoleStatus 文本节点，让屏幕阅读器宣告完整消息变化；
		// 零高度且透明不会影响原生列表布局。
		ui.Text(c, summary).Key("message-list-status").Height(0).Opacity(0).Role(ui.RoleStatus)
		if len(messages) == 0 {
			ui.Text(c, emptyText).FontSize(13).TextColor(theme.TextMuted).Padding(16)
			return
		}

		keys := make([]string, len(messages))
		keyCounts := make(map[string]int)
		for i, message := range messages {
			key := message.ID
			if key == "" {
				key = fmt.Sprintf("%s:%d:%d", s.chatID, message.Position, i)
			}
			keyCounts[key]++
			if keyCounts[key] > 1 {
				key = fmt.Sprintf("%s#%d", key, keyCounts[key])
			}
			keys[i] = key
		}
		s.list.Key = func(i int) any { return keys[i] }
		s.list.FollowEnd = true
		s.list.Label = func(i int) string { return labels[i] }
		ui.List(c, &s.list, len(messages), func(i int) {
			message := messages[i]
			ui.Column(c).FillWidth().Padding(10, 12).Gap(2).Children(func() {
				if sender := messageListSender(message); sender != "" {
					ui.Text(c, sender).FontSize(11).FontWeight(600).TextColor(theme.TextMuted)
				}
				ui.Text(c, messageListBody(message)).FontSize(14)
			})
		}).Grow(1).Padding(8).Gap(6)
	})
}

func messageListSender(message coremodel.Message) string {
	if name := strings.TrimSpace(message.SenderName); name != "" {
		return name
	}
	return strings.TrimSpace(message.SenderID)
}

func messageListBody(message coremodel.Message) string {
	switch message.Kind {
	case coremodel.MessageKindImage:
		return "[图片]"
	case coremodel.MessageKindFile:
		if name := strings.TrimSpace(message.FileName); name != "" {
			return "[文件] " + name
		}
		return "[文件]"
	case coremodel.MessageKindAudio:
		return messageListPlaceholder("语音", message.Duration)
	case coremodel.MessageKindVideo:
		return messageListPlaceholder("视频", message.Duration)
	case coremodel.MessageKindMedia:
		return messageListPlaceholder("媒体", message.Duration)
	case coremodel.MessageKindCard:
		if summary := strings.TrimSpace(message.CardSummary); summary != "" {
			return "[卡片] " + summary
		}
		return "[卡片]"
	}
	if text := strings.TrimSpace(message.Text); text != "" {
		return text
	}
	return "[消息]"
}

func messageListPlaceholder(kind string, duration time.Duration) string {
	if duration <= 0 {
		return "[" + kind + "]"
	}
	return fmt.Sprintf("[%s] %g秒", kind, duration.Seconds())
}

func messageListLabel(message coremodel.Message) string {
	body := messageListBody(message)
	if sender := messageListSender(message); sender != "" {
		return sender + ": " + body
	}
	return body
}

// messagesWithSentLines 兼容控制器当前只把发送成功写入 Transcript、尚未写入
// ChatMessages 的行为；接收历史仍以 ChatMessages 的结构化行为事实来源。
func messagesWithSentLines(messages []coremodel.Message, transcript string) []coremodel.Message {
	out := append([]coremodel.Message(nil), messages...)
	sentCounts := map[string]int{}
	for _, message := range messages {
		if messageListSender(message) == "You" {
			sentCounts[message.Text]++
		}
	}
	occurrences := map[string]int{}
	for _, line := range strings.Split(transcript, "\n") {
		if !strings.HasPrefix(line, "You: ") {
			continue
		}
		text := strings.TrimPrefix(line, "You: ")
		if sentCounts[text] > 0 {
			sentCounts[text]--
			continue
		}
		occurrences[text]++
		out = append(out, coremodel.Message{
			ID: fmt.Sprintf("sent:%d:%s", occurrences[text], text), SenderName: "You",
			Kind: coremodel.MessageKindText, Text: text,
		})
	}
	return out
}
