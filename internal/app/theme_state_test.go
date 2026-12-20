package app

import (
	"os"
	"runtime"
	"testing"
	"time"

	"github.com/egoist/mygo"
)

// T-B 外观主题系统：四态设置状态机、持久化与 mygo ThemeSource 映射
// （设计见 docs/design/iter-008-brand-logo-and-icons.md §9.2 与 §10：三态
// 之外保留第四主题"官方深色"= 原飞书复刻深色色系）。

// TestEffectiveDarkTruthTable 四态 × 系统暗色 → 生效主题的真值表。
func TestEffectiveDarkTruthTable(t *testing.T) {
	cases := []struct {
		setting      appearanceSetting
		systemIsDark bool
		wantDark     bool
	}{
		{AppearanceSystem, false, false},
		{AppearanceSystem, true, true},
		{AppearanceLight, false, false},
		{AppearanceLight, true, false}, // 强制浅色覆盖系统暗色
		{AppearanceDark, false, true},  // 强制深色覆盖系统浅色
		{AppearanceDark, true, true},
		{AppearanceOfficial, false, true}, // 官方深色：固定官方复刻深色表（生效暗色，§10）
		{AppearanceOfficial, true, true},
		{AppearanceOfficialLight, false, false}, // 官方浅色：固定官方浅色表（生效浅色，§11）
		{AppearanceOfficialLight, true, false},  // 系统暗色不改变官方浅色的强制浅色
	}
	for _, tc := range cases {
		if got := effectiveDark(tc.setting, tc.systemIsDark); got != tc.wantDark {
			t.Fatalf("effectiveDark(%v, %v) = %v，want %v", tc.setting, tc.systemIsDark, got, tc.wantDark)
		}
	}
}

// TestAppearanceDefaultIsSystem 默认设置为跟随系统（主控裁定）。
func TestAppearanceDefaultIsSystem(t *testing.T) {
	a, err := New(Config{})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Controller().Close()
	if got := a.Appearance(); got != AppearanceSystem {
		t.Fatalf("新 App 默认外观 = %v，want AppearanceSystem", got)
	}
	if zero := appearanceSetting(0); zero != AppearanceSystem {
		t.Fatalf("零值外观 = %v，want AppearanceSystem", zero)
	}
}

// TestAppearanceSettingStringAndParse 五态与字符串互转；非法值回退跟随系统
// （appearance.json 兼容：旧文件三/四值照常解析，official/official-light 为
// 新增枚举）。
func TestAppearanceSettingStringAndParse(t *testing.T) {
	for s, want := range map[appearanceSetting]string{
		AppearanceSystem:        "system",
		AppearanceLight:         "light",
		AppearanceDark:          "dark",
		AppearanceOfficial:      "official",
		AppearanceOfficialLight: "official-light",
	} {
		if got := s.String(); got != want {
			t.Fatalf("appearanceSetting(%v).String() = %q，want %q", s, got, want)
		}
	}
	for raw, want := range map[string]appearanceSetting{
		"system":         AppearanceSystem,
		"light":          AppearanceLight,
		"dark":           AppearanceDark,
		"official":       AppearanceOfficial,
		"official-light": AppearanceOfficialLight,
		"":               AppearanceSystem,
		"blue":           AppearanceSystem, // 非法值回退
		"DARK":           AppearanceSystem, // 大小写敏感，非法回退
		"OFFICIAL":       AppearanceSystem, // 大小写敏感，非法回退
		"OFFICIAL-LIGHT": AppearanceSystem, // 大小写敏感，非法回退
		"official_light": AppearanceSystem, // 下划线变体非法回退
		"light-official": AppearanceSystem, // 语序变体非法回退
	} {
		if got := parseAppearanceSetting(raw); got != want {
			t.Fatalf("parseAppearanceSetting(%q) = %v，want %v", raw, got, want)
		}
	}
}

// TestAppearanceStatePersistsAndRestores 设置写盘并在"重启"（新 App 加载
// 同一目录）后恢复；官方深色同样落盘恢复；损坏与非法值回退跟随系统。
func TestAppearanceStatePersistsAndRestores(t *testing.T) {
	dir := t.TempDir()
	a, err := New(Config{})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Controller().Close()
	a.setAppearanceDir(dir)
	a.setAppearance(AppearanceDark)
	if got := a.Appearance(); got != AppearanceDark {
		t.Fatalf("setAppearance 后 Appearance() = %v，want dark", got)
	}
	// 重启语义：新实例从同一目录恢复。
	b, err := New(Config{})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Controller().Close()
	b.loadAppearanceState(dir)
	if got := b.Appearance(); got != AppearanceDark {
		t.Fatalf("重启后未恢复外观: %v，want dark", got)
	}
	// 官方深色（第四主题）同样写盘并在"重启"后恢复（§10）。
	a.setAppearance(AppearanceOfficial)
	if got := a.Appearance(); got != AppearanceOfficial {
		t.Fatalf("setAppearance 后 Appearance() = %v，want official", got)
	}
	f, err := New(Config{})
	if err != nil {
		t.Fatal(err)
	}
	defer f.Controller().Close()
	f.loadAppearanceState(dir)
	if got := f.Appearance(); got != AppearanceOfficial {
		t.Fatalf("重启后未恢复官方深色: %v，want official", got)
	}
	// 官方浅色（第五主题）同样写盘并在"重启"后恢复（§11）。
	a.setAppearance(AppearanceOfficialLight)
	if got := a.Appearance(); got != AppearanceOfficialLight {
		t.Fatalf("setAppearance 后 Appearance() = %v，want official-light", got)
	}
	g, err := New(Config{})
	if err != nil {
		t.Fatal(err)
	}
	defer g.Controller().Close()
	g.loadAppearanceState(dir)
	if got := g.Appearance(); got != AppearanceOfficialLight {
		t.Fatalf("重启后未恢复官方浅色: %v，want official-light", got)
	}
	// 显式 "system" 字面量同样往返解析（readAppearanceState 合法枚举全覆盖）。
	if err := writeFileRaw(appearanceStatePath(dir), `{"appearance":"system"}`); err != nil {
		t.Fatal(err)
	}
	h, err := New(Config{})
	if err != nil {
		t.Fatal(err)
	}
	defer h.Controller().Close()
	h.loadAppearanceState(dir)
	if got := h.Appearance(); got != AppearanceSystem {
		t.Fatalf("显式 system 应解析为跟随系统: %v", got)
	}
	// 损坏文件回退跟随系统。
	if err := writeFileRaw(appearanceStatePath(dir), "{not-json"); err != nil {
		t.Fatal(err)
	}
	c, err := New(Config{})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Controller().Close()
	c.loadAppearanceState(dir)
	if got := c.Appearance(); got != AppearanceSystem {
		t.Fatalf("损坏外观文件应回退跟随系统: %v", got)
	}
	// 合法 JSON 但非法枚举值同样回退。
	if err := writeFileRaw(appearanceStatePath(dir), `{"appearance":"blue"}`); err != nil {
		t.Fatal(err)
	}
	d, err := New(Config{})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Controller().Close()
	d.loadAppearanceState(dir)
	if got := d.Appearance(); got != AppearanceSystem {
		t.Fatalf("非法枚举值应回退跟随系统: %v", got)
	}
	// 缺失文件回退跟随系统。
	other := t.TempDir()
	e, err := New(Config{})
	if err != nil {
		t.Fatal(err)
	}
	defer e.Controller().Close()
	e.loadAppearanceState(other)
	if got := e.Appearance(); got != AppearanceSystem {
		t.Fatalf("缺失外观文件应回退跟随系统: %v", got)
	}
}

// TestAppearanceWithoutDirDoesNotPersist 空 appearanceDir 时 setAppearance
// 只改内存状态，不落盘。
func TestAppearanceWithoutDirDoesNotPersist(t *testing.T) {
	dir := t.TempDir()
	a, err := New(Config{})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Controller().Close()
	a.setAppearance(AppearanceLight)
	if got := a.Appearance(); got != AppearanceLight {
		t.Fatalf("setAppearance 后 Appearance() = %v，want light", got)
	}
	if _, err := os.Stat(appearanceStatePath(dir)); !os.IsNotExist(err) {
		t.Fatalf("空 appearanceDir 不应写出外观状态文件: %v", err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		names := make([]string, 0, len(entries))
		for _, entry := range entries {
			names = append(names, entry.Name())
		}
		t.Fatalf("空 appearanceDir 场景向临时目录写出了文件: %v", names)
	}
}

// TestThemeSourceMapping 五态设置映射 mygo.ThemeSource（驱动原生壳外观）；
// 官方深色对原生壳仍声明深色（mygo 无官方深色来源，§10）；官方浅色映射
// ThemeLight（vendor mygo 有 ThemeLight 源，modules.go:396，§11）。
func TestThemeSourceMapping(t *testing.T) {
	cases := []struct {
		setting appearanceSetting
		want    mygo.ThemeSource
	}{
		{AppearanceSystem, mygo.ThemeSystem},
		{AppearanceLight, mygo.ThemeLight},
		{AppearanceDark, mygo.ThemeDark},
		{AppearanceOfficial, mygo.ThemeDark},
		{AppearanceOfficialLight, mygo.ThemeLight},
	}
	for _, tc := range cases {
		if got := themeSource(tc.setting); got != tc.want {
			t.Fatalf("themeSource(%v) = %q，want %q", tc.setting, got, tc.want)
		}
	}
}

// TestApplyNativeAppearanceFollowsSetting Run 路径以当前设置为系统声明生效
// 外观（iter-007 硬编码 ThemeDark 的参数化；官方深色仍声明深色，§10；官方
// 浅色声明浅色，§11）。SetSource 先在锁内写入来源再向主线程投递；无事件
// 循环的 headless 测试中投递不会被消化，因此以独立 goroutine 调用并轮询来
// 源可见性，不等待其返回。
//
// mygo.Theme 是全局单例且与本文件外的同类测试共享：以"Light 哨兵 →
// Official(=ThemeDark) → System → Dark → OfficialLight(=ThemeLight)"的独有
// 中间态串联——观测到首段 Light 只能来自本次 Light 写入（其他测试只写
// Dark/System），观测到 ThemeDark 只能来自本次 Official 写入（此刻链路前序
// 仅 Light），证明写入链路已落；此后 System/Dark 各自等待即确定（即使有陈
// 旧 Dark 写入落在观测窗口内，与本次 Dark 同值收敛）。末段 OfficialLight
// 观测 ThemeLight 时：链路前序的 Light 写入早已落地并被后续 Dark/System/
// Dark 写入覆盖（当前可见值恰为 Dark），故此刻观测到 ThemeLight 只能来自
// 本次 OfficialLight 写入——两次 ThemeLight 写入以独有中间态隔开，轮询仍
// 确定。
func TestApplyNativeAppearanceFollowsSetting(t *testing.T) {
	waitThemeSource(t, func() { go applyNativeAppearance(AppearanceLight) }, mygo.ThemeLight)
	waitThemeSource(t, func() { go applyNativeAppearance(AppearanceOfficial) }, mygo.ThemeDark)
	waitThemeSource(t, func() { go applyNativeAppearance(AppearanceSystem) }, mygo.ThemeSystem)
	waitThemeSource(t, func() { go applyNativeAppearance(AppearanceDark) }, mygo.ThemeDark)
	waitThemeSource(t, func() { go applyNativeAppearance(AppearanceOfficialLight) }, mygo.ThemeLight)
}

// waitThemeSource 以独立 goroutine 调用 launch 并轮询全局来源直到 want 可
// 见；轮询让出调度（Gosched + 短睡眠），无固定等待业务时序。
func waitThemeSource(t *testing.T, launch func(), want mygo.ThemeSource) {
	t.Helper()
	launch()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if source := mygo.Theme.Source(); source == want {
			return
		}
		runtime.Gosched()
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("applyNativeAppearance 后 Theme.Source() = %q，want %q", mygo.Theme.Source(), want)
}

// TestAppearanceMarker 生效主题隐藏状态文本（E2E 与人工核对断言口）。
func TestAppearanceMarker(t *testing.T) {
	if got := appearanceMarker(true); got != "appearance-dark" {
		t.Fatalf("appearanceMarker(true) = %q，want appearance-dark", got)
	}
	if got := appearanceMarker(false); got != "appearance-light" {
		t.Fatalf("appearanceMarker(false) = %q，want appearance-light", got)
	}
}
