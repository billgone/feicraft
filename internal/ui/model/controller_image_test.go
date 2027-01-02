package model

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/png"
	"testing"
	"time"

	"github.com/billgone/feicraft/internal/feishu"
	coremodel "github.com/billgone/feicraft/internal/model"
)

type imageChat struct {
	*fakeChat
	uploads   [][]byte
	names     []string
	sends     []feishu.SendImageOptions
	uploadErr error
	sendErr   error
	started   chan struct{}
	release   chan struct{}
}

func newImageChat() *imageChat {
	return &imageChat{fakeChat: newFakeChat()}
}

func (f *imageChat) UploadImage(_ context.Context, data []byte, name string) (string, error) {
	f.uploads = append(f.uploads, append([]byte(nil), data...))
	f.names = append(f.names, name)
	return "img_key", f.uploadErr
}

func (f *imageChat) SendImageWithOptions(_ context.Context, _, _ string, opts feishu.SendImageOptions) (string, error) {
	f.sends = append(f.sends, opts)
	if f.started != nil {
		close(f.started)
		<-f.release
	}
	return "om_image", f.sendErr
}

func imageController(t *testing.T) (*Controller, *imageChat, coremodel.ComposerSource) {
	t.Helper()
	chat := newImageChat()
	chat.state = coremodel.Connected
	controller := NewController(ControllerConfig{})
	controller.client = chat
	controller.accountID = "account"
	controller.generation = 3
	controller.state.ActiveChatID = "chat"
	controller.state.Connection = coremodel.Connected
	source := coremodel.ComposerSource{AccountID: "account", ChatID: "chat", EditorKind: "main", Generation: 3}
	return controller, chat, source
}

func controllerImageTestPNG(t *testing.T, width, height int) []byte {
	t.Helper()
	var data bytes.Buffer
	if err := png.Encode(&data, image.NewRGBA(image.Rect(0, 0, width, height))); err != nil {
		t.Fatal(err)
	}
	return data.Bytes()
}

func TestComposerSourceTracksActiveEditor(t *testing.T) {
	controller, _, source := imageController(t)
	if got := controller.ComposerSource(); got != source {
		t.Fatalf("main source = %+v", got)
	}
	controller.state.ActiveReply = &ReplyReference{MessageID: "om_reply"}
	reply := controller.ComposerSource()
	if reply.EditorKind != "reply" || reply.ReplyID != "om_reply" {
		t.Fatalf("reply source = %+v", reply)
	}
	controller.state.ActiveReply = nil
	root := coremodel.Message{ID: "om_root"}
	controller.state.ActiveThread = &ThreadDetailState{RootID: "om_root", Root: &root}
	thread := controller.ComposerSource()
	if thread.EditorKind != "thread" || thread.ReplyID != "om_root" {
		t.Fatalf("thread source = %+v", thread)
	}
}

func TestInsertImageDraftClonesAndIsolatesSource(t *testing.T) {
	controller, _, source := imageController(t)
	data := controllerImageTestPNG(t, 2, 3)
	draft := coremodel.ComposerImage{PNG: data, Name: "shot.png", MIME: "image/png", Width: 2, Height: 3, Source: source}
	if err := controller.InsertImageDraft(source, draft); err != nil {
		t.Fatal(err)
	}
	data[0] ^= 0xff
	got, err := controller.ImageDraft(source)
	if err != nil {
		t.Fatal(err)
	}
	if got.Revision != 1 || got.PNG[0] == data[0] {
		t.Fatalf("draft was not cloned or revision not assigned: %+v", got)
	}
	other := source
	other.ChatID = "other"
	if _, err := controller.ImageDraft(other); !errors.Is(err, errImageDraftNotFound) {
		t.Fatalf("other source error = %v", err)
	}
}

func TestRemoveImageDraftOnlyRemovesMatchingRevision(t *testing.T) {
	controller, _, source := imageController(t)
	draft := coremodel.ComposerImage{PNG: controllerImageTestPNG(t, 1, 1), Name: "shot.png", MIME: "image/png", Width: 1, Height: 1, Source: source}
	if err := controller.InsertImageDraft(source, draft); err != nil {
		t.Fatal(err)
	}
	if err := controller.RemoveImageDraft(source, 99); err != nil {
		t.Fatal(err)
	}
	if _, err := controller.ImageDraft(source); err != nil {
		t.Fatalf("stale removal deleted draft: %v", err)
	}
	if err := controller.RemoveImageDraft(source, 1); err != nil {
		t.Fatal(err)
	}
	if _, err := controller.ImageDraft(source); !errors.Is(err, errImageDraftNotFound) {
		t.Fatalf("removed draft error = %v", err)
	}
}

func TestSendImageUploadsSendsAndClearsMatchingDraft(t *testing.T) {
	controller, chat, source := imageController(t)
	draft := coremodel.ComposerImage{PNG: controllerImageTestPNG(t, 2, 2), Name: "shot.png", MIME: "image/png", Width: 2, Height: 2, Source: source}
	if err := controller.InsertImageDraft(source, draft); err != nil {
		t.Fatal(err)
	}
	if err := controller.SendImage(context.Background(), source); err != nil {
		t.Fatal(err)
	}
	if len(chat.uploads) != 1 || len(chat.sends) != 1 || string(chat.uploads[0]) != string(draft.PNG) || chat.names[0] != "shot.png" {
		t.Fatalf("upload/send calls = %d/%d names=%v", len(chat.uploads), len(chat.sends), chat.names)
	}
	if _, err := controller.ImageDraft(source); !errors.Is(err, errImageDraftNotFound) {
		t.Fatalf("sent draft error = %v", err)
	}
}

func TestSendImageReplyUsesQuoteFields(t *testing.T) {
	controller, chat, source := imageController(t)
	source.EditorKind = "reply"
	source.ReplyID = "om_reply"
	controller.state.ActiveReply = &ReplyReference{MessageID: "om_reply", RootID: "om_root"}
	draft := coremodel.ComposerImage{PNG: controllerImageTestPNG(t, 1, 1), Name: "reply.png", MIME: "image/png", Width: 1, Height: 1, Source: source}
	if err := controller.InsertImageDraft(source, draft); err != nil {
		t.Fatal(err)
	}
	if err := controller.SendImage(context.Background(), source); err != nil {
		t.Fatal(err)
	}
	if len(chat.sends) != 1 || chat.sends[0].RootID != "om_root" || chat.sends[0].ParentID != "om_reply" || !chat.sends[0].Quote {
		t.Fatalf("reply options = %+v", chat.sends)
	}
}

func TestSendImageFailurePreservesDraft(t *testing.T) {
	controller, chat, source := imageController(t)
	chat.uploadErr = errors.New("upload failed")
	draft := coremodel.ComposerImage{PNG: controllerImageTestPNG(t, 1, 1), Name: "shot.png", MIME: "image/png", Width: 1, Height: 1, Source: source}
	if err := controller.InsertImageDraft(source, draft); err != nil {
		t.Fatal(err)
	}
	if err := controller.SendImage(context.Background(), source); err == nil {
		t.Fatal("expected upload failure")
	}
	if _, err := controller.ImageDraft(source); err != nil {
		t.Fatalf("failed send lost draft: %v", err)
	}
	if controller.State().Busy {
		t.Fatal("busy was not cleared after failure")
	}
}

func TestSendImageDoesNotClearNewerRevision(t *testing.T) {
	controller, chat, source := imageController(t)
	chat.started = make(chan struct{})
	chat.release = make(chan struct{})
	draft := coremodel.ComposerImage{PNG: controllerImageTestPNG(t, 1, 1), Name: "old.png", MIME: "image/png", Width: 1, Height: 1, Source: source}
	if err := controller.InsertImageDraft(source, draft); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- controller.SendImage(context.Background(), source) }()
	select {
	case <-chat.started:
	case <-time.After(time.Second):
		t.Fatal("send did not start")
	}
	newer := draft
	newer.Name = "new.png"
	if err := controller.InsertImageDraft(source, newer); err != nil {
		t.Fatal(err)
	}
	close(chat.release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	got, err := controller.ImageDraft(source)
	if err != nil {
		t.Fatalf("new draft was cleared: %v", err)
	}
	if got.Name != "new.png" || got.Revision != 2 {
		t.Fatalf("unexpected surviving draft: %+v", got)
	}
}

func TestSendImageRejectsMixedTextAndImage(t *testing.T) {
	controller, _, source := imageController(t)
	if err := controller.SetDraft("caption"); err != nil {
		t.Fatal(err)
	}
	draft := coremodel.ComposerImage{PNG: controllerImageTestPNG(t, 1, 1), Name: "shot.png", MIME: "image/png", Width: 1, Height: 1, Source: source}
	if err := controller.InsertImageDraft(source, draft); err != nil {
		t.Fatal(err)
	}
	if err := controller.SendImage(context.Background(), source); err == nil {
		t.Fatal("expected mixed text/image rejection")
	}
	if _, err := controller.ImageDraft(source); err != nil {
		t.Fatalf("mixed send lost image: %v", err)
	}
}
