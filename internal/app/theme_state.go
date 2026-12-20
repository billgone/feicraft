package app

// T-B 外观主题系统：三态设置状态机、持久化与原生壳外观映射。设计见
// docs/design/iter-008-brand-logo-and-icons.md §9：设置（跟随系统/浅色/
// 深色，默认跟随系统）× 系统暗色 → 生效主题，每帧重估；持久化照 zoom.go
// 模式（临时文件原子替换 + 损坏回退默认）。

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"

	"github.com/egoist/mygo"
)

// appearanceSetting 是外观三态设置；零值为跟随系统（主控裁定：桌面惯例、
// 零配置下最稳妥，且与 iter-007 前行为衔接自然）。
type appearanceSetting int

const (
	AppearanceSystem appearanceSetting = iota
	AppearanceLight
	AppearanceDark
)

// String 返回设置的持久化/标记字符串。
func (s appearanceSetting) String() string {
	switch s {
	case AppearanceLight:
		return "light"
	case AppearanceDark:
		return "dark"
	default:
		return "system"
	}
}

// parseAppearanceSetting 解析持久化字符串；空值或非法值回退跟随系统。
func parseAppearanceSetting(raw string) appearanceSetting {
	switch raw {
	case "light":
		return AppearanceLight
	case "dark":
		return AppearanceDark
	case "system":
		return AppearanceSystem
	default:
		return AppearanceSystem
	}
}

// effectiveDark 状态机：设置 × 系统暗色 → 生效主题。跟随系统透传系统值；
// 显式浅/深为强制覆盖（TDD 真值表见 theme_state_test.go）。
func effectiveDark(setting appearanceSetting, systemIsDark bool) bool {
	switch setting {
	case AppearanceLight:
		return false
	case AppearanceDark:
		return true
	default:
		return systemIsDark
	}
}

// themeSource 把三态设置映射为 mygo.ThemeSource，驱动原生壳外观（Windows
// 标题栏、QR 登录窗默认主题与 webview prefers-color-scheme）随设置同步。
func themeSource(setting appearanceSetting) mygo.ThemeSource {
	return mygo.ThemeSource(setting.String())
}

// appearanceMarker 是生效主题的隐藏状态文本（主窗口根部 RoleStatus 零高
// 度行），供确定性 E2E 与人工核对。
func appearanceMarker(dark bool) string {
	if dark {
		return "appearance-dark"
	}
	return "appearance-light"
}

// appearanceStateFile 是外观设置文件名；与缩放（zoom.json）/窗口几何独立
// 持久化在用户数据目录，重启恢复。
const appearanceStateFile = "appearance.json"

// appearanceState 是外观设置持久化载荷。
type appearanceState struct {
	Appearance string `json:"appearance"`
}

// appearanceStatePath 返回外观设置文件路径。
func appearanceStatePath(dir string) string { return filepath.Join(dir, appearanceStateFile) }

// saveAppearanceState 以临时文件加原子替换把外观设置持久化为 JSON；dir 为
// 空时（headless 测试或用户目录不可用）为无操作。
func saveAppearanceState(dir string, setting appearanceSetting) error {
	if dir == "" {
		return nil
	}
	data, err := json.Marshal(appearanceState{Appearance: setting.String()})
	if err != nil {
		return err
	}
	path := appearanceStatePath(dir)
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// readAppearanceState 读取持久化的外观设置；缺失、损坏或非法枚举返回错
// 误，由调用方回退跟随系统。
func readAppearanceState(dir string) (appearanceSetting, error) {
	data, err := os.ReadFile(appearanceStatePath(dir))
	if err != nil {
		return AppearanceSystem, err
	}
	var state appearanceState
	if err := json.Unmarshal(data, &state); err != nil {
		return AppearanceSystem, err
	}
	switch state.Appearance {
	case "light":
		return AppearanceLight, nil
	case "dark":
		return AppearanceDark, nil
	case "system":
		return AppearanceSystem, nil
	default:
		return AppearanceSystem, errInvalidAppearance
	}
}

// errInvalidAppearance 标记持久化载荷为非法枚举值（回退跟随系统）。
var errInvalidAppearance = errors.New("appearance: invalid setting")
