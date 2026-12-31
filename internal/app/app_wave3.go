package app

import (
	"fmt"

	"github.com/billgone/feicraft/internal/calendar"
	"github.com/billgone/feicraft/internal/media"
	"github.com/billgone/feicraft/internal/model"
	"github.com/billgone/feicraft/internal/webview"
)

// Wave3MediaOptions 显式限定媒体缓存与系统动作边界。
type Wave3MediaOptions struct {
	Dir              string
	Downloader       media.Downloader
	AvatarDownloader AvatarDownloader
	Preview          PreviewPresenter
	Chooser          SaveChooser
}

// Wave3Options 将 Wave 3 组件挂载到原生壳；每个边界均可由桌面或测试注入。
type Wave3Options struct {
	Media           Wave3MediaOptions
	SearchService   SearchService
	CalendarService calendar.Reader
	Session         func() model.SessionData
	Modules         func(model.SessionData) (*webview.Manager, error)
}

func (a *App) avatarLoader() *avatarLoader {
	a.avatarMu.RLock()
	defer a.avatarMu.RUnlock()
	return a.avatars
}

func (a *App) setAvatarDownloader(downloader AvatarDownloader) {
	if downloader == nil {
		return
	}
	a.avatarMu.Lock()
	defer a.avatarMu.Unlock()
	if a.avatars != nil {
		a.avatars.Close()
	}
	a.avatars = newAvatarLoader(downloader)
}

// ConfigureWave3 挂载媒体、搜索与复杂模块；无配置的组件不显示导航入口。
func (a *App) ConfigureWave3(options Wave3Options) error {
	a.waveMu.Lock()
	defer a.waveMu.Unlock()
	if options.SearchService != nil {
		pane, err := NewSearchPane(options.SearchService, a.jumpToSearchResult)
		if err != nil {
			return err
		}
		a.searchPane = pane
	}
	if options.CalendarService != nil {
		if err := a.SetCalendarService(options.CalendarService); err != nil {
			return err
		}
	}
	if options.Modules != nil {
		shell := newWebViewShell(nil, func() { a.selectSection(sectionChats) })
		shell.SetRefreshHandler(func() { a.invalidateWindow() })
		a.modules = shell
	}
	if options.Media.Downloader != nil {
		if options.Media.Dir == "" {
			return fmt.Errorf("媒体缓存目录未配置")
		}
		preview := options.Media.Preview
		if preview == nil {
			preview = dialogPreviewPresenter{}
		}
		chooser := options.Media.Chooser
		if chooser == nil {
			chooser = MyGoSaveChooser{}
		}
		options.Media.Preview, options.Media.Chooser = preview, chooser
	}
	a.setAvatarDownloader(options.Media.AvatarDownloader)
	a.waveOptions = options
	a.waveAccount = ""
	a.syncWaveAccountLocked(a.controller.AccountID(), a.nativeState().signedIn)
	return nil
}

func (a *App) syncWaveAccountLocked(accountID string, signedIn bool) {
	if !signedIn {
		accountID = ""
	}
	if a.waveAccount == accountID {
		return
	}
	a.mediaChatID = ""
	if a.messageList.Media != nil {
		_ = a.messageList.Media.Close()
		a.messageList.Media = nil
		a.messageList.reset("")
	}
	if a.modules != nil {
		if manager := a.modules.manager(); manager != nil {
			_ = manager.SignOut()
		}
		a.modules.setManager(nil)
		a.modules.mu.Lock()
		a.modules.active = ""
		a.modules.errorText = ""
		a.modules.mu.Unlock()
	}
	a.waveAccount = accountID
	a.stateMu.Lock()
	a.section = sectionChats
	a.stateMu.Unlock()
	if a.searchPane != nil {
		a.searchPane.SetAccountID(accountID)
	}
	if !signedIn || accountID == "" || a.waveOptions.Media.Downloader == nil {
		return
	}
	service, err := media.New(media.Config{Dir: a.waveOptions.Media.Dir, AccountID: accountID}, a.waveOptions.Media.Downloader)
	if err != nil {
		a.waveErr = err
		return
	}
	a.waveErr = nil
	a.messageList.Media = NewMediaUI(service, a.waveOptions.Media.Preview, NewMediaFileSaver(service), a.waveOptions.Media.Chooser)
}

// syncMediaChatLocked 在活动会话切换时释放上一会话的解码位图缓存（调用方
// 持有 waveMu）：避免切换后旧会话图片仍驻留内存。
func (a *App) syncMediaChatLocked(chatID string) {
	if a.mediaChatID == chatID {
		return
	}
	a.releaseReactionRequests(a.mediaChatID)
	a.mediaChatID = chatID
	if a.messageList.Media != nil {
		a.messageList.Media.SwitchChat(chatID)
	}
}

func (a *App) ensureModules() error {
	a.waveMu.Lock()
	defer a.waveMu.Unlock()
	if a.modules == nil {
		return nil
	}
	if a.modules.manager() != nil {
		return nil
	}
	if a.waveOptions.Modules == nil || a.waveAccount == "" {
		return fmt.Errorf("请先登录后使用复杂模块")
	}
	var session model.SessionData
	if a.waveOptions.Session != nil {
		session = a.waveOptions.Session()
	}
	if session.User.ID == "" {
		session.User.ID = a.waveAccount
	}
	manager, err := a.waveOptions.Modules(session)
	if err != nil {
		return err
	}
	a.modules.setManager(manager)
	return nil
}

func (a *App) shutdownWave3() error {
	a.waveMu.Lock()
	defer a.waveMu.Unlock()
	var err error
	if a.messageList.Media != nil {
		err = a.messageList.Media.Close()
		a.messageList.Media = nil
	}
	a.avatarMu.Lock()
	if a.avatars != nil {
		a.avatars.Close()
	}
	a.avatarMu.Unlock()
	if a.modules != nil {
		if manager := a.modules.manager(); manager != nil {
			_ = manager.SignOut()
		}
		a.modules.setManager(nil)
	}
	return err
}
