package app

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
)

// iter-043 官方 FORWARD_PANEL_MULTIPLE_SELECT 的本地等价持久化。与外观/缩放
// 一样放在用户数据目录；空目录（headless 未注入）表示不落盘。
const forwardPreferenceFile = "forward.json"

type forwardPreferenceState struct {
	MultiSelect bool `json:"multi_select"`
}

func forwardPreferencePath(dir string) string { return filepath.Join(dir, forwardPreferenceFile) }

func saveForwardMultiPreference(dir string, multi bool) error {
	if dir == "" {
		return nil
	}
	data, err := json.Marshal(forwardPreferenceState{MultiSelect: multi})
	if err != nil {
		return err
	}
	path := forwardPreferencePath(dir)
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func readForwardMultiPreference(dir string) (bool, error) {
	if dir == "" {
		return false, nil
	}
	data, err := os.ReadFile(forwardPreferencePath(dir))
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	var state forwardPreferenceState
	if err := json.Unmarshal(data, &state); err != nil {
		return false, err
	}
	return state.MultiSelect, nil
}

// loadForwardPreference 在 Run 启动时恢复模式；损坏文件显式返回错误，由
// 调用方记录日志，不静默伪装成官方设置。
func (a *App) loadForwardPreference(dir string) error {
	a.forwardMu.Lock()
	a.forwardPrefsDir = dir
	a.forwardMu.Unlock()
	multi, err := readForwardMultiPreference(dir)
	if err != nil {
		return err
	}
	a.forwardMu.Lock()
	a.forwardMulti = multi
	a.forwardMu.Unlock()
	return nil
}

func (a *App) forwardMultiSelected() bool {
	a.forwardMu.RLock()
	defer a.forwardMu.RUnlock()
	return a.forwardMulti
}

// persistForwardMulti 在视图线程切换模式时写盘；失败返回并在弹窗红字暴露。
func (a *App) persistForwardMulti(multi bool) error {
	a.forwardMu.Lock()
	a.forwardMulti = multi
	dir := a.forwardPrefsDir
	a.forwardMu.Unlock()
	return saveForwardMultiPreference(dir, multi)
}
