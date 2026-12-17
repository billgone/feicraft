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
	list     ui.ListState
	chatID   string
	revealID string
	Media    *MediaUI
	selected int
}

func (s *messageListState) reset(chatID string) {
	if s.chatID == chatID {
		return
	}
	s.chatID = chatID
	s.revealID = ""
	s.list = ui.ListState{}
	s.selected = -1
}

// revealMessage 在目标消息已加载时将其滚动到可见位置；未加载时由集成层继续补拉。
func (s *messageListState) revealMessage(chatID, messageID string) {
	if messageID == "" {
		return
	}
	s.revealID = messageID
	s.reset(chatID)
}

func (s *messageListState) view(c *ui.Context, messages []coremodel.Message, emptyText string) {
	if s.Media != nil {
		s.Media.mu.Lock()
		s.Media.invalidate = c.Invalidate
		s.Media.mu.Unlock()
	}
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
		if s.revealID != "" {
			for i := range messages {
				if messages[i].ID == s.revealID {
					s.list.Selected = &s.selected
					s.selected = i
					s.list.ScrollIntoView(i)
					break
				}
			}
			s.revealID = ""
		}
		s.list.FollowEnd = true
		s.list.Label = func(i int) string { return labels[i] }
		ui.List(c, &s.list, len(messages), func(i int) {
			if s.Media != nil {
				s.Media.messageRow(c, messages[i], i)
				return
			}
			message := messages[i]
			ui.Column(c).FillWidth().Padding(10, 12).Gap(2).Children(func() {
				if sender := messageListSender(message); sender != "" {
					ui.Text(c, sender).FontSize(11).FontWeight(600).TextColor(theme.TextMuted)
				}
				ui.Text(c, messageListBody(message)).FontSize(14)
			})
		}).Grow(1).Padding(8).Gap(6)
	})
	if s.Media != nil {
		s.Media.previewDialog(c)
	}
}

func (m *MediaUI) messageRow(c *ui.Context, message coremodel.Message, index int) {
	ui.Column(c).FillWidth().Padding(10, 12).Gap(4).Children(func() {
		if sender := messageListSender(message); sender != "" {
			ui.Text(c, sender).FontSize(11).FontWeight(600).TextColor(c.Theme().TextMuted)
		}
		ui.Text(c, messageListBody(message)).FontSize(14)
		if message.ImageKey == "" {
			return
		}
		row := m.row(message, index)
		switch message.Kind {
		case coremodel.MessageKindImage:
			m.imageRow(c, message, index, row)
		case coremodel.MessageKindFile:
			m.fileRow(c, message, index, row)
		}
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
		body := "[文件]"
		if name := strings.TrimSpace(message.FileName); name != "" {
			body += " " + name
		}
		body += " (" + messageFileSize(message.FileSize) + ")"
		return body
	case coremodel.MessageKindAudio:
		return messageListPlaceholder("语音", message.Duration)
	case coremodel.MessageKindVideo:
		return messageListPlaceholder("视频", message.Duration)
	case coremodel.MessageKindMedia:
		return messageListPlaceholder("媒体", message.Duration)
	case coremodel.MessageKindCard:
		if summary := safeCardSummary(message.CardSummary); summary != "" {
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
