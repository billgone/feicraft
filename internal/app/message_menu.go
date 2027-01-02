package app

import (
	coremodel "github.com/billgone/feicraft/internal/model"
)

// messageMenuSource 区分 Hover More、普通右键与线程详情右键。三种来源共用
// 动作 ID 与皮肤，但主动作组按官方 registry 不同。
type messageMenuSource uint8

const (
	messageMenuSourceMore messageMenuSource = iota
	messageMenuSourceContext
	messageMenuSourceThread
)

type messageMenuActionID string

const (
	menuActionReaction      messageMenuActionID = "reaction"
	menuActionReply         messageMenuActionID = "reply"
	menuActionForward       messageMenuActionID = "forward"
	menuActionReplyInThread messageMenuActionID = "reply-in-thread"
	menuActionViewInChat    messageMenuActionID = "view-in-chat"
	menuActionMultiSelect   messageMenuActionID = "multi-select"
	menuActionFlag          messageMenuActionID = "flag"
	menuActionPin           messageMenuActionID = "pin"
	menuActionStickyPin     messageMenuActionID = "sticky-pin"
	menuActionCopyLink      messageMenuActionID = "copy-link"
	menuActionTranslate     messageMenuActionID = "translate"
	menuActionDelete        messageMenuActionID = "delete"
	menuActionTodo          messageMenuActionID = "todo"
	menuActionDeriveToDoc   messageMenuActionID = "derive-to-doc"
	menuActionQuickApp      messageMenuActionID = "quick-app"
)

type messageTranslationDisplay uint8

const (
	messageTranslationNone messageTranslationDisplay = iota
	messageTranslationShowing
	messageTranslationExpanded
)

// messageMenuPresentation 是菜单构建所需的纯展示状态；网络与持久化状态由
// controller 投影，菜单模型不直接访问客户端。
type messageMenuPresentation struct {
	Flagged      bool
	Pinned       bool
	Sticky       bool
	Translation messageTranslationDisplay
	ThreadRoot   bool
}

// messageMenuEntry 的 Icon 是官方图标资源 key，由 message_menu_ui.go 映射到
// 从官方 chunk 提取的 SVG；Wired=false 的条目保持可见可点击，但动作层必须
// 明确提示“暂未接入”，不得静默无动作。
type messageMenuEntry struct {
	ID       messageMenuActionID
	Label    string
	Icon     string
	Disabled bool
	Wired    bool
}

func wiredMenuEntry(id messageMenuActionID, label, icon string) messageMenuEntry {
	return messageMenuEntry{ID: id, Label: label, Icon: icon, Wired: true}
}

func unwiredMenuEntry(id messageMenuActionID, label, icon string) messageMenuEntry {
	return messageMenuEntry{ID: id, Label: label, Icon: icon, Wired: false}
}

// buildMessageMenu 按官方 module 505304 的四/五组配置构建菜单。空组由调用
// 方过滤，Divider 不进入模型，UI 仅在相邻非空组之间绘制。
func buildMessageMenu(source messageMenuSource, message coremodel.Message, present messageMenuPresentation) [][]messageMenuEntry {
	flagLabel := "标记"
	if present.Flagged {
		flagLabel = "取消标记"
	}
	pinLabel := "Pin"
	if present.Pinned {
		pinLabel = "取消 Pin"
	}
	stickyLabel := "置顶消息"
	if present.Sticky {
		stickyLabel = "取消置顶"
	}
	translateLabel := "翻译"
	switch present.Translation {
	case messageTranslationShowing:
		translateLabel = "原文"
	case messageTranslationExpanded:
		translateLabel = "收起译文"
	}
	threadLabel := "创建话题"
	if present.ThreadRoot || message.RootID == message.ID && message.ID != "" {
		threadLabel = "查看话题"
	}

	common := [][]messageMenuEntry{
		{wiredMenuEntry(menuActionMultiSelect, "多选", "multi-select")},
		{wiredMenuEntry(menuActionFlag, flagLabel, "flag")},
		{
			wiredMenuEntry(menuActionPin, pinLabel, "pin"),
			wiredMenuEntry(menuActionStickyPin, stickyLabel, "sticky-pin"),
			wiredMenuEntry(menuActionCopyLink, "复制消息链接", "copy-link"),
			wiredMenuEntry(menuActionTranslate, translateLabel, "translate"),
			wiredMenuEntry(menuActionDelete, "删除", "delete"),
		},
		{
			unwiredMenuEntry(menuActionTodo, "添加任务", "todo"),
			wiredMenuEntry(menuActionDeriveToDoc, "导出到文档", "derive-to-doc"),
			unwiredMenuEntry(menuActionQuickApp, "快捷应用", "quick-app"),
		},
	}

	switch source {
	case messageMenuSourceContext:
		primary := []messageMenuEntry{
			wiredMenuEntry(menuActionReaction, "表情回复", "reaction"),
			wiredMenuEntry(menuActionReply, "回复", "reply"),
			wiredMenuEntry(menuActionForward, "转发", "forward"),
			wiredMenuEntry(menuActionReplyInThread, threadLabel, "reply"),
		}
		return append([][]messageMenuEntry{primary}, common...)
	case messageMenuSourceThread:
		primary := []messageMenuEntry{
			wiredMenuEntry(menuActionReaction, "表情回复", "reaction"),
			wiredMenuEntry(menuActionReply, "回复", "reply"),
			wiredMenuEntry(menuActionForward, "转发", "forward"),
			wiredMenuEntry(menuActionViewInChat, "在会话中查看", "view-in-chat"),
		}
		return append([][]messageMenuEntry{primary}, common...)
	default:
		return common
	}
}
