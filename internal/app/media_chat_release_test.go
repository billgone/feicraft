package app

import (
	"testing"

	"github.com/qiangyt/FeiCraft/internal/media"
	uimodel "github.com/qiangyt/FeiCraft/internal/ui/model"
)

// TestRefreshReleasesDecodedImagesOnChatSwitch 钉住会话切换释放解码图缓存：
// 同一会话重复刷新不释放；切换到不同会话才释放（并允许按需重新解码）。
func TestRefreshReleasesDecodedImagesOnChatSwitch(t *testing.T) {
	controller := uimodel.NewController(uimodel.ControllerConfig{})
	t.Cleanup(func() { _ = controller.Close() })
	a, err := NewWithController(Config{}, controller)
	if err != nil {
		t.Fatal(err)
	}
	mediaUI := NewMediaUI(newFakeMediaStore(t), nil, nil, nil)
	a.messageList.Media = mediaUI
	a.mediaChatID = "oc_a"
	entry := media.Entry{Path: writeTestPNG(t, "chat.png", 32), Size: 1}
	if _, err := mediaUI.decodedImage(entry); err != nil {
		t.Fatal(err)
	}
	// 同会话刷新：缓存保留。
	a.refresh(uimodel.State{ActiveChatID: "oc_a"})
	if mediaUI.decodes() != 1 {
		t.Fatal("同会话刷新不应释放解码缓存")
	}
	// 切换会话：缓存清空，随后按需重新解码。
	a.refresh(uimodel.State{ActiveChatID: "oc_b"})
	mediaUI.mu.Lock()
	cached := len(mediaUI.decoded)
	mediaUI.mu.Unlock()
	if cached != 0 {
		t.Fatalf("切换会话后解码缓存应清空，cached=%d", cached)
	}
	if _, err := mediaUI.decodedImage(entry); err != nil {
		t.Fatal(err)
	}
	if mediaUI.decodes() != 2 {
		t.Fatalf("切换后再次解码次数 = %d，want 2", mediaUI.decodes())
	}
}
