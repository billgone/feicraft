package model

import coremodel "github.com/qiangyt/FeiCraft/internal/model"

// ThreadDetailState 是右侧回复详情页的只读展示快照；草稿仅保存在控制器，
// 快照投影当前编辑值供输入框绑定。Error 非空必须显式渲染。
type ThreadDetailState struct {
	ChatID        string
	RootID        string
	TargetReplyID string
	Loading       bool
	Error         string
	Root          *coremodel.Message
	Replies       []coremodel.Message
	Draft         string
}
