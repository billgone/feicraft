package app

import (
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// applyNativeAppearance 在事件循环启动前以当前外观设置向系统声明生效外
// 观（T-B：三态设置映射 mygo.ThemeSource，Windows 原生标题栏随设置/系统
// 渲染；iter-007 R4 的硬编码 ThemeDark 由此参数化）。提炼为独立函数以便
// 无窗口测试钉住 Run 路径的外观来源声明。
func applyNativeAppearance(setting appearanceSetting) {
	// SetSource 在 Run 前只记录来源（Run 时应用），headless 测试可读取
	// mygo.Theme.Source 断言；主线程投递由事件循环启动后消化。
	mygo.Theme.SetSource(themeSource(setting))
}

// Zoom 返回当前整体缩放（1 为 100%）；并发安全。
func (a *App) Zoom() float32 {
	a.zoomMu.RLock()
	defer a.zoomMu.RUnlock()
	return a.zoom
}

// setZoom 应用新的整体缩放：截断到档位范围并持久化（zoomDir 为空时只改
// 内存状态）。
func (a *App) setZoom(z float32) {
	z = clampZoom(z)
	a.zoomMu.Lock()
	a.zoom = z
	dir := a.zoomDir
	a.zoomMu.Unlock()
	if dir != "" {
		_ = saveZoomState(dir, z)
	}
	a.invalidateWindow()
}

// zoomStepBy 按方向调整整体缩放：1 放大一档、-1 缩小一档、0 重置 100%。
// iter-015：无论是否实际换档（含首/末档越界）都显示当前挡位指示并重置
// 3 秒计时（官方行为）。
func (a *App) zoomStepBy(dir int, now time.Time) {
	var z float32
	if dir == 0 {
		z = 1
	} else {
		z = zoomStep(a.Zoom(), dir)
	}
	z = clampZoom(z)
	a.setZoom(z)
	a.markZoomIndicator(z, now)
}

// markZoomIndicator 记录最近一次快捷键缩放的目标挡位与指示隐藏时刻。
func (a *App) markZoomIndicator(level float32, now time.Time) {
	a.zoomMu.Lock()
	a.zoomToastLevel = level
	a.zoomToastUntil = now.Add(zoomIndicatorDuration)
	a.zoomMu.Unlock()
}

// zoomIndicatorState 读取当前帧的缩放指示：now 早于隐藏时刻时返回百分比
// 文本与截止时刻；从未触发或已到期返回 visible=false。
func (a *App) zoomIndicatorState(now time.Time) (string, time.Time, bool) {
	a.zoomMu.RLock()
	level := a.zoomToastLevel
	until := a.zoomToastUntil
	a.zoomMu.RUnlock()
	if until.IsZero() || !now.Before(until) {
		return "", until, false
	}
	return zoomPercentLabel(level), until, true
}

// viewZoomIndicator 渲染窗口正中央的整体缩放挡位指示覆盖层（iter-015）。
// 全屏透明容器 IgnoreInput 不拦截指针、不参与布局；面板 96×48、圆角 8、
// 底色 BgZoomToast、16 号 TextOnZoomToast 白字居中；随 c.SetZoom 同比例
// 缩放（与官方实测一致）。可见时用 c.After 预约到期帧，到期自然撤除。
func (a *App) viewZoomIndicator(c *ui.Context, now time.Time) {
	label, until, visible := a.zoomIndicatorState(now)
	if !visible {
		return
	}
	if remaining := until.Sub(now); remaining > 0 {
		c.After(remaining)
	}
	p := pal(c)
	ui.Overlay(c, func() {
		ui.Box(c).Key("zoom-indicator-layer").Absolute().Left(0).Top(0).Right(0).Bottom(0).
			Center().IgnoreInput(true).Children(func() {
			ui.Box(c).Key("zoom-indicator").
				Width(ZoomIndicatorWidth).Height(ZoomIndicatorHeight).Radius(RadiusZoomIndicator).
				Background(p.BgZoomToast).Center().Label("缩放指示").Children(func() {
				ui.Text(c, label).Key("zoom-indicator-text").
					FontSize(FontZoomIndicator).TextColor(p.TextOnZoomToast).SingleLine()
			})
		})
	})
}

// setZoomDir 设置缩放持久化目录（生产为用户数据目录；测试注入临时目录）。
func (a *App) setZoomDir(dir string) {
	a.zoomMu.Lock()
	a.zoomDir = dir
	a.zoomMu.Unlock()
}

// Appearance 返回当前外观五态设置（T-B 三态 + §10/§11 官方两主题）；并发安全。
func (a *App) Appearance() appearanceSetting {
	a.appearanceMu.Lock()
	defer a.appearanceMu.Unlock()
	return a.appearance
}

// setAppearance 应用新的外观设置：立即持久化（appearanceDir 为空时只改
// 内存状态），并在生产窗口存在时向 mygo 声明来源（独立 goroutine 投递，
// 使原生标题栏/登录窗/webview 随设置同步，官方深色声明深色；headless 无
// 窗口不投递，避免无事件循环时的主线程阻塞）。官方浅色声明 ThemeLight。
func (a *App) setAppearance(setting appearanceSetting) {
	a.appearanceMu.Lock()
	a.appearance = setting
	dir := a.appearanceDir
	a.appearanceMu.Unlock()
	if dir != "" {
		_ = saveAppearanceState(dir, setting)
	}
	a.windowMu.RLock()
	hasWindow := a.windowOps != nil
	a.windowMu.RUnlock()
	if hasWindow {
		go mygo.Theme.SetSource(themeSource(setting))
	}
}

// setAppearanceDir 设置外观持久化目录（生产为用户数据目录；测试注入临时
// 目录）。
func (a *App) setAppearanceDir(dir string) {
	a.appearanceMu.Lock()
	a.appearanceDir = dir
	a.appearanceMu.Unlock()
}

// SetPersistenceDir 预设外观/缩放持久化目录；非空时 Run 不再读取 MyGo 用户
// 数据目录（Mock Profile 状态隔离，迭代 021）。
func (a *App) SetPersistenceDir(dir string) {
	a.persistMu.Lock()
	a.persistenceOverride = dir
	a.persistMu.Unlock()
}

// PersistenceDir 返回预设持久化目录；未设置为空串。
func (a *App) PersistenceDir() string {
	a.persistMu.Lock()
	defer a.persistMu.Unlock()
	return a.persistenceOverride
}

// loadAppearanceState 从目录恢复外观设置；缺失、损坏或非法值回退跟随系
// 统，并登记该目录为后续持久化目标。
func (a *App) loadAppearanceState(dir string) {
	setting, err := readAppearanceState(dir)
	if err != nil {
		setting = AppearanceSystem
	}
	a.setAppearanceDir(dir)
	a.setAppearance(setting)
}

// loadZoomState 从目录恢复整体缩放；缺失或损坏回退 100%，并登记该目录为
// 后续持久化目标。
func (a *App) loadZoomState(dir string) {
	z, err := readZoomState(dir)
	if err != nil || z <= 0 {
		z = 1
	}
	a.setZoomDir(dir)
	a.setZoom(clampZoom(z))
}
