package app

import (
	"reflect"
	"testing"

	coremodel "github.com/billgone/feicraft/internal/model"
)

func menuEntryIDs(groups [][]messageMenuEntry) [][]messageMenuActionID {
	out := make([][]messageMenuActionID, len(groups))
	for i, group := range groups {
		out[i] = make([]messageMenuActionID, len(group))
		for j, entry := range group {
			out[i][j] = entry.ID
		}
	}
	return out
}

func TestMessageMenuMoreGroupsAndOrder(t *testing.T) {
	groups := buildMessageMenu(messageMenuSourceMore, coremodel.Message{ID: "1001"}, messageMenuPresentation{})
	want := [][]messageMenuActionID{
		{menuActionMultiSelect},
		{menuActionFlag},
		{menuActionPin, menuActionStickyPin, menuActionCopyLink, menuActionTranslate, menuActionDelete},
		{menuActionTodo, menuActionDeriveToDoc, menuActionQuickApp},
	}
	if got := menuEntryIDs(groups); !reflect.DeepEqual(got, want) {
		t.Fatalf("More 菜单分组/顺序不一致:\n got=%v\nwant=%v", got, want)
	}
}

func TestMessageMenuContextAddsPrimaryGroup(t *testing.T) {
	groups := buildMessageMenu(messageMenuSourceContext, coremodel.Message{ID: "1001"}, messageMenuPresentation{})
	want := [][]messageMenuActionID{
		{menuActionReaction, menuActionReply, menuActionForward, menuActionReplyInThread},
		{menuActionMultiSelect},
		{menuActionFlag},
		{menuActionPin, menuActionStickyPin, menuActionCopyLink, menuActionTranslate, menuActionDelete},
		{menuActionTodo, menuActionDeriveToDoc, menuActionQuickApp},
	}
	if got := menuEntryIDs(groups); !reflect.DeepEqual(got, want) {
		t.Fatalf("右键菜单分组/顺序不一致:\n got=%v\nwant=%v", got, want)
	}
}

func TestMessageMenuDynamicLabels(t *testing.T) {
	cases := []struct {
		name string
		p    messageMenuPresentation
		want map[messageMenuActionID]string
	}{
		{
			name: "默认",
			p:    messageMenuPresentation{},
			want: map[messageMenuActionID]string{
				menuActionFlag:          "标记",
				menuActionPin:           "Pin",
				menuActionStickyPin:     "置顶消息",
				menuActionTranslate:     "翻译",
				menuActionReplyInThread: "创建话题",
			},
		},
		{
			name: "已标记已Pin已置顶已翻译且为线程根",
			p: messageMenuPresentation{
				Flagged:      true,
				Pinned:       true,
				Sticky:       true,
				Translation: messageTranslationShowing,
				ThreadRoot:   true,
			},
			want: map[messageMenuActionID]string{
				menuActionFlag:          "取消标记",
				menuActionPin:           "取消 Pin",
				menuActionStickyPin:     "取消置顶",
				menuActionTranslate:     "原文",
				menuActionReplyInThread: "查看话题",
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			groups := buildMessageMenu(messageMenuSourceContext, coremodel.Message{ID: "1001"}, tc.p)
			got := map[messageMenuActionID]string{}
			for _, group := range groups {
				for _, entry := range group {
					got[entry.ID] = entry.Label
				}
			}
			for id, label := range tc.want {
				if got[id] != label {
					t.Errorf("action %q label=%q, want %q", id, got[id], label)
				}
			}
		})
	}
}

func TestMessageMenuTaskAndQuickAppStayVisibleButUnwired(t *testing.T) {
	groups := buildMessageMenu(messageMenuSourceContext, coremodel.Message{ID: "1001"}, messageMenuPresentation{})
	for _, group := range groups {
		for _, entry := range group {
			if entry.ID == menuActionTodo || entry.ID == menuActionQuickApp {
				if entry.Wired {
					t.Errorf("action %q 本轮不应接线", entry.ID)
				}
				if entry.Disabled {
					t.Errorf("action %q 应保持可见可点击，并提示暂未接入", entry.ID)
				}
			}
		}
	}
}
