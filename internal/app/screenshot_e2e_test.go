package app_test

import (
	"bytes"
	"context"
	"image"
	"image/png"
	"testing"
	"time"

	"github.com/billgone/feicraft/internal/app"
	"github.com/billgone/feicraft/internal/model"
	pbentities "github.com/billgone/feicraft/internal/pb/entities/entities"
	pbmessages "github.com/billgone/feicraft/internal/pb/messages"
	"github.com/billgone/feicraft/internal/proto"
	"github.com/billgone/feicraft/internal/screencapture"
	"github.com/billgone/feicraft/internal/screenshot"
	uimodel "github.com/billgone/feicraft/internal/ui/model"
	"github.com/egoist/mygo/ui"
	goproto "google.golang.org/protobuf/proto"
)

func TestScreenshotComposerPreviewAndRemoveE2E(t *testing.T) {
	_, controller := loginAndConnect(t, gatewayConfig{})
	waitState(t, controller, func(state uimodel.State) bool {
		return !state.Busy && state.ActiveChatID != "" && controller.AccountID() != ""
	})

	a, err := app.NewWithController(app.DefaultConfig(), controller)
	if err != nil {
		t.Fatal(err)
	}
	source := controller.ComposerSource()
	pngData := screenshotE2EPNG(t, 3, 2)
	if err := controller.InsertImageDraft(source, model.ComposerImage{
		PNG: pngData, Name: "shot.png", MIME: "image/png", Width: 3, Height: 2, Source: source,
	}); err != nil {
		t.Fatal(err)
	}
	tester := ui.NewTesterWith(a.NativeView(), 960, 640, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	tester.Frame()
	if _, ok := tester.Find("移除截图"); !ok {
		t.Fatalf("截图预览移除按钮缺失: %v", tester.Texts())
	}
	if err := tester.Click("移除截图"); err != nil {
		t.Fatal(err)
	}
	waitState(t, controller, func(state uimodel.State) bool {
		_, ok := controller.ImageDraftRevision(source)
		return !ok
	})
}

func TestScreenshotShiftClickHidesMainWindowE2E(t *testing.T) {
	_, controller := loginAndConnect(t, gatewayConfig{})
	waitState(t, controller, func(state uimodel.State) bool {
		return !state.Busy && state.ActiveChatID != "" && controller.AccountID() != ""
	})

	a, err := app.NewWithController(app.DefaultConfig(), controller)
	if err != nil {
		t.Fatal(err)
	}
	display := screencapture.Display{ID: 1, Bounds: image.Rect(0, 0, 200, 120), Scale: 1, Primary: true}
	frame := image.NewRGBA(display.Bounds)
	backend := screencapture.NewFake([]screencapture.Display{display}, map[image.Rectangle]*screencapture.Frame{
		display.Bounds: {Bounds: display.Bounds, Scale: 1, RGBA: frame},
	})
	factory := &screenshotE2EFactory{}
	hidden := make(chan bool, 4)
	service := app.NewScreenshotService(app.ScreenshotServiceConfig{
		Backend: backend, Recognizer: screenshotE2ERecognizer{}, Factory: factory,
		Cursor: func() image.Point { return image.Pt(10, 10) }, SetMainHidden: func(value bool) { hidden <- value },
		Copy: func([]byte) error { return nil }, Save: func(string, []byte) (bool, error) { return true, nil },
		Insert: func(screenshot.Source, screenshot.Result) {}, OnError: func(error) {},
	})
	a.SetScreenshotServiceForTest(service)
	tester := ui.NewTesterWith(a.NativeView(), 960, 640, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	tester.Frame()
	button, ok := tester.Find("截图")
	if !ok {
		t.Fatalf("截图按钮缺失: %v", tester.Texts())
	}
	tester.ClickAtWith(ui.Shift, button.X+button.W/2, button.Y+button.H/2)
	select {
	case value := <-hidden:
		if !value {
			t.Fatal("Shift 点击未隐藏主窗口")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Shift 点击未触发截图")
	}
	if len(factory.overlays) != 1 {
		t.Fatalf("覆盖层数量 = %d", len(factory.overlays))
	}
	factory.overlays[0].events.Cancel()
	select {
	case value := <-hidden:
		if value {
			t.Fatal("取消后主窗口未恢复")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("取消后主窗口未恢复")
	}
}

func TestScreenshotImageMockUploadSendE2E(t *testing.T) {
	cfg := gatewayConfig{putMessage: func(body []byte) []byte {
		packet, err := proto.ParsePacket(body)
		if err != nil {
			t.Errorf("解析发送 packet: %v", err)
			return putMessageResponse("om_bad")
		}
		var request pbmessages.PutMessageRequest
		if err := goproto.Unmarshal(packet.Payload, &request); err != nil {
			t.Errorf("解析图片发送请求: %v", err)
			return putMessageResponse("om_bad")
		}
		if request.GetType() != pbentities.Message_IMAGE || request.GetContent().GetImageKey() == "" || request.GetContent().GetCryptoToken() != request.GetContent().GetImageKey() {
			t.Errorf("图片发送请求不符: %+v", &request)
		}
		return putMessageResponse("om_image_e2e")
	}}
	_, controller := loginAndConnect(t, cfg)
	waitState(t, controller, func(state uimodel.State) bool {
		return !state.Busy && state.ActiveChatID != "" && controller.AccountID() != ""
	})
	source := controller.ComposerSource()
	if err := controller.InsertImageDraft(source, model.ComposerImage{
		PNG: screenshotE2EPNG(t, 4, 3), Name: "mock.png", MIME: "image/png", Width: 4, Height: 3, Source: source,
	}); err != nil {
		t.Fatal(err)
	}
	if err := controller.SendImage(context.Background(), source); err != nil {
		t.Fatal(err)
	}
	waitState(t, controller, func(uimodel.State) bool {
		for _, message := range controller.ChatMessages(source.ChatID) {
			if message.ID == "om_image_e2e" {
				return message.Kind == model.MessageKindImage && message.ImageKey != "" && message.Text == "[图片]"
			}
		}
		return false
	})
	if _, ok := controller.ImageDraftRevision(source); ok {
		t.Fatal("发送成功后图片草稿未清理")
	}
}

func screenshotE2EPNG(t *testing.T, width, height int) []byte {
	t.Helper()
	var data bytes.Buffer
	if err := png.Encode(&data, image.NewRGBA(image.Rect(0, 0, width, height))); err != nil {
		t.Fatal(err)
	}
	return data.Bytes()
}

type screenshotE2EOverlay struct {
	events app.ScreenshotOverlayEvents
}

func (*screenshotE2EOverlay) Show()                             {}
func (*screenshotE2EOverlay) Hide()                             {}
func (*screenshotE2EOverlay) Close()                            {}
func (*screenshotE2EOverlay) Render(app.ScreenshotOverlayFrame) {}

type screenshotE2EFactory struct{ overlays []*screenshotE2EOverlay }

func (f *screenshotE2EFactory) Create(_ screencapture.Display, events app.ScreenshotOverlayEvents) (app.ScreenshotOverlay, error) {
	overlay := &screenshotE2EOverlay{events: events}
	f.overlays = append(f.overlays, overlay)
	return overlay, nil
}

type screenshotE2ERecognizer struct{}

func (screenshotE2ERecognizer) Windows(context.Context) ([]screencapture.Window, error) {
	return nil, screencapture.ErrUnsupported
}
func (screenshotE2ERecognizer) WindowAt(context.Context, image.Point) (screencapture.Window, error) {
	return screencapture.Window{}, screencapture.ErrUnsupported
}
