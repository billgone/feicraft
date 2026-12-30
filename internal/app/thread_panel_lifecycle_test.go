package app

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	coremodel "github.com/billgone/feicraft/internal/model"
	uimodel "github.com/billgone/feicraft/internal/ui/model"
)

func TestThreadPanelCloseReleasesAppResources(t *testing.T) {
	a, err := New(Config{})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
	root := coremodel.Message{ID: "om_root", ChatID: "oc_chat", SenderID: "ou_peer", SenderName: "同事", Text: "根消息", Position: 1, CreatedAt: now, ChatType: coremodel.ChatTypeP2P, Kind: coremodel.MessageKindText}
	reply := coremodel.Message{ID: "om_reply", ChatID: "oc_chat", RootID: root.ID, ParentID: root.ID, SenderID: "ou_peer", SenderName: "同事", Text: "回复", Position: 2, CreatedAt: now.Add(time.Second), ChatType: coremodel.ChatTypeP2P, Kind: coremodel.MessageKindText}
	thread := &uimodel.ThreadDetailState{ChatID: "oc_chat", RootID: root.ID, Root: &root, Replies: []coremodel.Message{reply}}
	state := nativeState{accountID: "ou_self", signedIn: true, connected: true, activeThread: thread}
	tester := ui.NewTesterWith(func(c *ui.Context) {
		a.viewChatDetailWithThread(c, state)
	}, 1200, 800, ui.TesterOptions{Now: now, Preferences: ui.Preferences{ReduceMotion: true}})
	for i := 0; i < 5; i++ {
		tester.Frame()
	}
	if a.threadPanelLast == nil || a.threadList.list.Key == nil {
		t.Fatal("详情打开后应保留动画末态与虚拟列表")
	}
	state.activeThread = nil
	for i := 0; i < 5; i++ {
		tester.Frame()
	}
	if a.threadPanelLast != nil || a.threadList.list.Key != nil || a.threadList.labelTexts != nil || a.threadList.reactions != nil || len(a.messageActions.threadHovered) != 0 {
		t.Fatalf("详情关闭后应释放 App 资源: last=%v key=%v labels=%v reactions=%v hover=%d", a.threadPanelLast != nil, a.threadList.list.Key != nil, a.threadList.labelTexts != nil, a.threadList.reactions != nil, len(a.messageActions.threadHovered))
	}
}
