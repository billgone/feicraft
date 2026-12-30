package app

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"

	"github.com/billgone/feicraft/internal/feishu"
	"github.com/billgone/feicraft/internal/media"
	coremodel "github.com/billgone/feicraft/internal/model"
	uimodel "github.com/billgone/feicraft/internal/ui/model"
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

type chatReleaseStoreFunc func(context.Context, *feishu.MediaMetadata) (media.Entry, error)

func (f chatReleaseStoreFunc) Download(ctx context.Context, metadata *feishu.MediaMetadata) (media.Entry, error) {
	return f(ctx, metadata)
}

func (chatReleaseStoreFunc) CachedPath(*feishu.MediaMetadata) (string, bool) { return "", false }

type chatReleaseSaverFunc func(context.Context, *feishu.MediaMetadata, string) (media.Entry, error)

func (f chatReleaseSaverFunc) SaveFile(ctx context.Context, metadata *feishu.MediaMetadata, destination string) (media.Entry, error) {
	return f(ctx, metadata, destination)
}

func chatReleaseMessage(chatID, messageID, key string) coremodel.Message {
	return coremodel.Message{ID: messageID, ChatID: chatID, Kind: coremodel.MessageKindImage, ImageKey: key}
}

func TestMediaUISwitchChatCancelsClearsAndIgnoresLateCompletion(t *testing.T) {
	entry := media.Entry{Path: writeTestPNG(t, "switch.png", 32), Size: 1}
	synctest.Test(t, func(t *testing.T) {
		started := make(chan struct{})
		release := make(chan struct{})
		contexts := make(chan context.Context, 1)
		var calls atomic.Int32
		store := chatReleaseStoreFunc(func(ctx context.Context, _ *feishu.MediaMetadata) (media.Entry, error) {
			calls.Add(1)
			contexts <- ctx
			close(started)
			<-release
			return entry, nil
		})
		mediaUI := NewMediaUI(store, nil, nil, nil)
		t.Cleanup(func() { _ = mediaUI.Close() })
		if _, err := mediaUI.decodedImage(entry); err != nil {
			t.Fatal(err)
		}
		message := chatReleaseMessage("oc_a", "om_a", "img_a")
		row := mediaUI.row(message)
		var refreshes atomic.Int32
		mediaUI.invalidate = func() { refreshes.Add(1) }

		mediaUI.load(nil, message, row)
		<-started
		oldSessionCtx := <-contexts
		mediaUI.SwitchChat("oc_b")

		if !errors.Is(oldSessionCtx.Err(), context.Canceled) {
			t.Fatalf("切换会话应取消旧会话 context，got %v", oldSessionCtx.Err())
		}
		mediaUI.mu.Lock()
		rows, decoded := len(mediaUI.rows), len(mediaUI.decoded)
		decodeOrder, decodedTotal := len(mediaUI.decodeOrder), mediaUI.decodedTotal
		newSessionCtx := mediaUI.ctx
		mediaUI.mu.Unlock()
		if rows != 0 || decoded != 0 || decodeOrder != 0 || decodedTotal != 0 {
			t.Fatalf("切换后会话资源应清空: rows=%d decoded=%d order=%d bytes=%d", rows, decoded, decodeOrder, decodedTotal)
		}
		if newSessionCtx.Err() != nil {
			t.Fatalf("新会话 context 不应已取消: %v", newSessionCtx.Err())
		}

		close(release)
		synctest.Wait()
		if calls.Load() != 1 || refreshes.Load() != 0 {
			t.Fatalf("旧会话迟到完成不得新增下载或刷新: calls=%d refreshes=%d", calls.Load(), refreshes.Load())
		}
		mediaUI.mu.Lock()
		rows = len(mediaUI.rows)
		mediaUI.mu.Unlock()
		row.mu.Lock()
		loaded := row.loaded
		row.mu.Unlock()
		if rows != 0 || loaded {
			t.Fatalf("旧会话迟到完成不得插回行: rows=%d loaded=%v", rows, loaded)
		}
	})
}

func TestMediaUISwitchChatSameChatPreservesSessionResources(t *testing.T) {
	entry := media.Entry{Path: writeTestPNG(t, "same-chat.png", 32), Size: 1}
	synctest.Test(t, func(t *testing.T) {
		mediaUI := NewMediaUI(chatReleaseStoreFunc(func(context.Context, *feishu.MediaMetadata) (media.Entry, error) {
			return entry, nil
		}), nil, nil, nil)
		t.Cleanup(func() { _ = mediaUI.Close() })
		mediaUI.SwitchChat("oc_a")
		if _, err := mediaUI.decodedImage(entry); err != nil {
			t.Fatal(err)
		}
		message := chatReleaseMessage("oc_a", "om_a", "img_a")
		row := mediaUI.row(message)
		mediaUI.mu.Lock()
		sessionCtx := mediaUI.ctx
		mediaUI.mu.Unlock()

		mediaUI.SwitchChat("oc_a")

		mediaUI.mu.Lock()
		sameSession := mediaUI.ctx == sessionCtx
		sameRow := mediaUI.rows[mediaUI.rowKey(message)] == row
		decoded := len(mediaUI.decoded)
		mediaUI.mu.Unlock()
		if !sameSession || !sameRow || decoded != 1 {
			t.Fatalf("同会话切换应保留资源: sameSession=%v sameRow=%v decoded=%d", sameSession, sameRow, decoded)
		}
		if sessionCtx.Err() != nil {
			t.Fatalf("同会话切换不应取消 context: %v", sessionCtx.Err())
		}
	})
}

func TestMediaUILoadRejectsForeignChatAndBindsFirstChat(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var calls atomic.Int32
		store := chatReleaseStoreFunc(func(_ context.Context, metadata *feishu.MediaMetadata) (media.Entry, error) {
			calls.Add(1)
			return media.Entry{Path: metadata.Key, Size: 1}, nil
		})
		mediaUI := NewMediaUI(store, nil, nil, nil)
		t.Cleanup(func() { _ = mediaUI.Close() })
		message := chatReleaseMessage("oc_a", "om_a", "img_a")
		mediaUI.load(nil, message, mediaUI.row(message))
		synctest.Wait()
		mediaUI.mu.Lock()
		boundChatID := mediaUI.chatID
		mediaUI.mu.Unlock()
		if boundChatID != "oc_a" || calls.Load() != 1 {
			t.Fatalf("首次加载应绑定会话: chatID=%q calls=%d", boundChatID, calls.Load())
		}

		foreignMessage := chatReleaseMessage("oc_b", "om_b", "img_b")
		loadRow := &mediaRowState{}
		mediaUI.load(nil, foreignMessage, loadRow)
		previewRow := &mediaRowState{}
		mediaUI.loadPreview("om_preview", &feishu.MediaMetadata{
			MessageID: "om_preview", ChatID: "oc_b", Kind: "preview_image", Key: "preview_b", SourceURL: "https://example.test/preview.png",
		}, previewRow)
		directRow := &mediaRowState{}
		mediaUI.startLoad("om_direct", &feishu.MediaMetadata{MessageID: "om_direct", ChatID: "oc_b", Kind: "image", Key: "direct_b"}, directRow)
		synctest.Wait()

		if calls.Load() != 1 {
			t.Fatalf("foreign chat 加载必须拒绝，实际下载次数=%d", calls.Load())
		}
		for name, row := range map[string]*mediaRowState{"load": loadRow, "loadPreview": previewRow, "startLoad": directRow} {
			row.mu.Lock()
			loading, loaded := row.loading, row.loaded
			row.mu.Unlock()
			if loading || loaded {
				t.Fatalf("%s foreign chat 行不应进入加载态: loading=%v loaded=%v", name, loading, loaded)
			}
		}
	})
}

func TestMediaUICloseCancelsAllAndRejectsNewLoads(t *testing.T) {
	entry := media.Entry{Path: writeTestPNG(t, "close.png", 32), Size: 1}
	destination := filepath.Join(t.TempDir(), "saved.bin")
	synctest.Test(t, func(t *testing.T) {
		downloadStarted := make(chan struct{})
		downloadRelease := make(chan struct{})
		downloadContexts := make(chan context.Context, 1)
		var calls atomic.Int32
		store := chatReleaseStoreFunc(func(ctx context.Context, _ *feishu.MediaMetadata) (media.Entry, error) {
			calls.Add(1)
			downloadContexts <- ctx
			close(downloadStarted)
			<-downloadRelease
			return entry, nil
		})
		saveStarted := make(chan struct{})
		saveRelease := make(chan struct{})
		saveContexts := make(chan context.Context, 1)
		saver := chatReleaseSaverFunc(func(ctx context.Context, _ *feishu.MediaMetadata, _ string) (media.Entry, error) {
			saveContexts <- ctx
			close(saveStarted)
			<-saveRelease
			return media.Entry{Path: destination}, nil
		})
		mediaUI := NewMediaUI(store, nil, saver, fakeSaveChooser{path: destination})
		if _, err := mediaUI.decodedImage(entry); err != nil {
			t.Fatal(err)
		}
		loadMessage := chatReleaseMessage("oc_a", "om_load", "img_load")
		saveMessage := chatReleaseMessage("oc_a", "om_save", "img_save")
		mediaUI.load(nil, loadMessage, mediaUI.row(loadMessage))
		<-downloadStarted
		mediaUI.save(nil, saveMessage, mediaUI.row(saveMessage))
		<-saveStarted
		downloadCtx, saveCtx := <-downloadContexts, <-saveContexts
		var refreshes atomic.Int32
		mediaUI.invalidate = func() { refreshes.Add(1) }

		if err := mediaUI.Close(); err != nil {
			t.Fatal(err)
		}
		if !errors.Is(downloadCtx.Err(), context.Canceled) || !errors.Is(saveCtx.Err(), context.Canceled) {
			t.Fatalf("Close 应取消会话下载与账号级保存: download=%v save=%v", downloadCtx.Err(), saveCtx.Err())
		}
		mediaUI.mu.Lock()
		rows, decoded := len(mediaUI.rows), len(mediaUI.decoded)
		mediaUI.mu.Unlock()
		if rows != 0 || decoded != 0 {
			t.Fatalf("Close 应清空会话资源: rows=%d decoded=%d", rows, decoded)
		}

		afterClose := chatReleaseMessage("oc_a", "om_after_close", "img_after_close")
		mediaUI.load(nil, afterClose, &mediaRowState{})
		mediaUI.loadPreview("om_after_preview", &feishu.MediaMetadata{
			MessageID: "om_after_preview", ChatID: "oc_a", Kind: "preview_image", Key: "preview_after", SourceURL: "https://example.test/after.png",
		}, &mediaRowState{})
		mediaUI.startLoad("om_after_direct", &feishu.MediaMetadata{
			MessageID: "om_after_direct", ChatID: "oc_a", Kind: "image", Key: "direct_after",
		}, &mediaRowState{})
		close(downloadRelease)
		close(saveRelease)
		synctest.Wait()
		if calls.Load() != 1 || refreshes.Load() != 0 {
			t.Fatalf("Close 后不得加载或刷新: calls=%d refreshes=%d", calls.Load(), refreshes.Load())
		}
	})
}

func TestMediaUIExplicitSaveSurvivesSwitchChat(t *testing.T) {
	destination := filepath.Join(t.TempDir(), "saved.bin")
	synctest.Test(t, func(t *testing.T) {
		saveStarted := make(chan struct{})
		saveRelease := make(chan struct{})
		saveContexts := make(chan context.Context, 1)
		saver := chatReleaseSaverFunc(func(ctx context.Context, _ *feishu.MediaMetadata, _ string) (media.Entry, error) {
			saveContexts <- ctx
			close(saveStarted)
			<-saveRelease
			return media.Entry{Path: destination}, nil
		})
		var loadCalls atomic.Int32
		store := chatReleaseStoreFunc(func(_ context.Context, metadata *feishu.MediaMetadata) (media.Entry, error) {
			loadCalls.Add(1)
			return media.Entry{Path: metadata.Key, Size: 1}, nil
		})
		mediaUI := NewMediaUI(store, nil, saver, fakeSaveChooser{path: destination})
		t.Cleanup(func() { _ = mediaUI.Close() })
		mediaUI.SwitchChat("oc_a")
		saveMessage := chatReleaseMessage("oc_a", "om_save", "img_save")
		mediaUI.save(nil, saveMessage, mediaUI.row(saveMessage))
		<-saveStarted
		saveCtx := <-saveContexts

		mediaUI.SwitchChat("oc_b")
		if saveCtx.Err() != nil {
			t.Fatalf("显式保存使用账号级 context，不应随会话切换取消: %v", saveCtx.Err())
		}
		newMessage := chatReleaseMessage("oc_b", "om_new", "img_new")
		mediaUI.load(nil, newMessage, mediaUI.row(newMessage))
		synctest.Wait()
		if loadCalls.Load() != 1 {
			t.Fatalf("切换后的新会话应可加载，实际下载次数=%d", loadCalls.Load())
		}
		var refreshes atomic.Int32
		mediaUI.invalidate = func() { refreshes.Add(1) }
		beforeLateSave := refreshes.Load()
		close(saveRelease)
		synctest.Wait()
		if refreshes.Load() != beforeLateSave {
			t.Fatalf("旧会话迟到保存不应刷新新会话: before=%d after=%d", beforeLateSave, refreshes.Load())
		}
		mediaUI.mu.Lock()
		rows := len(mediaUI.rows)
		_, oldSaveReinserted := mediaUI.rows[mediaUI.rowKey(saveMessage)]
		mediaUI.mu.Unlock()
		if rows != 1 || oldSaveReinserted {
			t.Fatalf("旧会话迟到保存不得插回行: rows=%d oldSaveReinserted=%v", rows, oldSaveReinserted)
		}
	})
}

func TestMediaUICanceledDownloadDoesNotLogError(t *testing.T) {
	var logs bytes.Buffer
	previousLogger := appLogger
	appLogger = slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	defer func() { appLogger = previousLogger }()

	synctest.Test(t, func(t *testing.T) {
		started := make(chan struct{})
		store := chatReleaseStoreFunc(func(ctx context.Context, _ *feishu.MediaMetadata) (media.Entry, error) {
			close(started)
			<-ctx.Done()
			return media.Entry{}, ctx.Err()
		})
		mediaUI := NewMediaUI(store, nil, nil, nil)
		t.Cleanup(func() { _ = mediaUI.Close() })
		message := chatReleaseMessage("oc_a", "om_cancel", "img_cancel")
		mediaUI.load(nil, message, mediaUI.row(message))
		<-started
		mediaUI.SwitchChat("oc_b")
		synctest.Wait()
		if strings.Contains(logs.String(), "level=ERROR") || strings.Contains(logs.String(), "媒体下载失败") {
			t.Fatalf("预期 context.Canceled 不应记录 Error: %s", logs.String())
		}
	})
}
