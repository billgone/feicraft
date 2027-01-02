package app

import (
	"context"
	"fmt"
	"image"
	"math"
	"sync"

	"github.com/billgone/feicraft/internal/model"
	"github.com/billgone/feicraft/internal/screencapture"
	"github.com/billgone/feicraft/internal/screenshot"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

const screenshotShortcut = "CmdOrCtrl+Shift+A"

type screenshotComposerImageCache struct {
	mu       sync.Mutex
	source   string
	revision uint64
	image    model.ComposerImage
	bitmap   ui.ImageSource
	err      error
}

// SetScreenshotServiceForTest 替换截图协调器，供确定性 UI E2E 使用。
func (a *App) SetScreenshotServiceForTest(service *ScreenshotService) { a.screenshot = service }

func (a *App) newScreenshotService() (*ScreenshotService, error) {
	backend, recognizer, err := screencapture.NewBackend()
	if err != nil {
		return nil, err
	}
	return NewScreenshotService(ScreenshotServiceConfig{
		Backend: backend, Recognizer: recognizer, Factory: MyGoScreenshotOverlayFactory{},
		Cursor: func() image.Point {
			point := mygo.Screen.CursorScreenPoint()
			display := mygo.Screen.DisplayNearestPoint(point)
			scale := display.ScaleFactor
			if scale <= 0 {
				scale = 1
			}
			return image.Pt(int(math.Round(float64(point.X)*scale)), int(math.Round(float64(point.Y)*scale)))
		},
		SetMainHidden: func(hidden bool) {
			if hidden {
				a.hideWindow()
			} else {
				a.ShowWindow()
			}
		},
		Copy:   func(data []byte) error { return mygo.Clipboard.WriteImage(data) },
		Save:   a.saveScreenshotPNG,
		Insert: a.insertScreenshotDraft,
		OnError: func(err error) {
			a.controller.SetActionStatus("截图失败：" + err.Error())
		},
		RunOnMain: mygo.RunOnMain,
	}), nil
}

func (a *App) saveScreenshotPNG(name string, data []byte) (bool, error) {
	chooser := a.selectionSaveChooser
	if chooser == nil {
		chooser = MyGoSaveChooser{}
	}
	path, err := chooser.ChooseSaveFile(name)
	if err != nil {
		return false, err
	}
	if path == "" {
		return false, nil
	}
	if err := screenshot.WritePNGAtomic(path, data); err != nil {
		return false, err
	}
	return true, nil
}

func (a *App) insertScreenshotDraft(source screenshot.Source, result screenshot.Result) {
	composerSource := model.ComposerSource{
		AccountID: source.AccountID, ChatID: source.ChatID, EditorKind: source.EditorKind,
		ReplyID: source.ReplyID, Generation: source.Generation,
	}
	name := "FeiCraft-" + a.now().Format("20060102-150405") + ".png"
	draft := model.ComposerImage{
		PNG: result.PNG, Name: name, MIME: "image/png", Width: result.Width, Height: result.Height, Source: composerSource,
	}
	if err := a.controller.InsertImageDraft(composerSource, draft); err != nil {
		a.controller.SetActionStatus("截图插入失败：" + err.Error())
	}
}

func (a *App) registerScreenshotShortcut() error {
	a.screenshotShortcutMu.Lock()
	defer a.screenshotShortcutMu.Unlock()
	if a.screenshotShortcut {
		return nil
	}
	if a.runtime.registerShortcut == nil {
		// headless runtime 明确不提供桌面全局快捷键。
		return nil
	}
	err := a.runtime.registerShortcut(screenshotShortcut, mygo.GlobalShortcutOptions{
		Description: "截图",
		OnKeys: func(keys string) {
			if keys == "" {
				a.controller.SetActionStatus("截图快捷键未被桌面绑定")
			}
		},
	}, func() { a.startScreenshot(false) })
	if err != nil {
		return err
	}
	a.screenshotShortcut = true
	return nil
}

func (a *App) startScreenshot(hideMain bool) {
	source := a.controller.ComposerSource()
	if source.AccountID == "" || source.ChatID == "" {
		a.controller.SetActionStatus("请先登录并选择会话再截图")
		return
	}
	if a.screenshot == nil {
		a.controller.SetActionStatus("截图后端不可用")
		return
	}
	go func() {
		if err := a.screenshot.Start(context.Background(), screenshot.Source{
			AccountID: source.AccountID, ChatID: source.ChatID, EditorKind: source.EditorKind,
			ReplyID: source.ReplyID, Generation: source.Generation,
		}, hideMain); err != nil {
			a.controller.SetActionStatus("截图失败：" + err.Error())
		}
	}()
}

func (a *App) shutdownScreenshot() {
	if a.screenshot != nil {
		a.screenshot.Cancel()
	}
	a.screenshotShortcutMu.Lock()
	registered := a.screenshotShortcut
	a.screenshotShortcut = false
	a.screenshotShortcutMu.Unlock()
	if registered && a.runtime.unregisterShortcut != nil {
		a.runtime.unregisterShortcut(screenshotShortcut)
	}
}

func (a *App) cancelScreenshot() {
	if a.screenshot != nil {
		a.screenshot.Cancel()
	}
}

func (a *App) composerImagePresent() bool {
	if a == nil || a.controller == nil {
		return false
	}
	_, ok := a.controller.ImageDraftRevision(a.controller.ComposerSource())
	return ok
}

func (a *App) currentComposerImage() (model.ComposerImage, ui.ImageSource, error) {
	if a == nil || a.controller == nil {
		return model.ComposerImage{}, nil, nil
	}
	source := a.controller.ComposerSource()
	revision, ok := a.controller.ImageDraftRevision(source)
	a.composerImages.mu.Lock()
	defer a.composerImages.mu.Unlock()
	if !ok {
		a.composerImages.source = ""
		a.composerImages.revision = 0
		a.composerImages.image = model.ComposerImage{}
		a.composerImages.bitmap = nil
		a.composerImages.err = nil
		return model.ComposerImage{}, nil, nil
	}
	if a.composerImages.source == source.Key() && a.composerImages.revision == revision {
		return a.composerImages.image, a.composerImages.bitmap, a.composerImages.err
	}
	draft, err := a.controller.ImageDraft(source)
	if err != nil {
		return model.ComposerImage{}, nil, err
	}
	var bitmap ui.ImageSource
	if err == nil {
		bitmap, err = ui.DecodeImage(draft.PNG)
	}
	a.composerImages.source = source.Key()
	a.composerImages.revision = revision
	a.composerImages.image = draft
	a.composerImages.bitmap = bitmap
	a.composerImages.err = err
	return draft, bitmap, err
}

func (a *App) removeComposerImageNow() {
	source := a.controller.ComposerSource()
	revision, ok := a.controller.ImageDraftRevision(source)
	if !ok {
		return
	}
	if err := a.controller.RemoveImageDraft(source, revision); err != nil {
		a.controller.SetActionStatus("移除截图失败：" + err.Error())
	}
}

func (a *App) viewComposerImage(c *ui.Context) {
	draft, bitmap, err := a.currentComposerImage()
	if draft.Revision == 0 {
		return
	}
	ui.Row(c).FillWidth().Shrink(0).Padding(8).Gap(10).AlignItems(ui.Center).Background(pal(c).BgSelected).Children(func() {
		ui.Box(c).Size(64, 64).Radius(6).Background(pal(c).BgComposer).Children(func() {
			if bitmap != nil {
				ui.Image(c, bitmap).Fit(ui.Contain).Fill()
			}
		})
		ui.Column(c).Grow(1).Shrink(1).Gap(2).Children(func() {
			ui.Text(c, draft.Name).FontSize(FontAux).TextColor(pal(c).TextPrimary).SingleLine()
			ui.Text(c, fmt.Sprintf("%d × %d", draft.Width, draft.Height)).FontSize(FontAux).TextColor(pal(c).TextMuted)
			if err != nil {
				ui.Text(c, "图片预览失败："+err.Error()).FontSize(FontAux).TextColor(pal(c).Danger)
			}
		})
		remove := ui.ButtonBase(c).Size(28, 28).Label("移除截图").Radius(6).Center().Shrink(0)
		applyHoverBackground(c, remove, ui.Transparent, true)
		remove.Children(func() { ui.Text(c, "×").FontSize(18).TextColor(pal(c).TextSecondary) })
		if remove.Clicked() {
			a.removeComposerImageNow()
		}
	})
}
