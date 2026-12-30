package app

import (
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/billgone/feicraft/internal/model"
)

func TestNewNormalizesConfigAndInitializesState(t *testing.T) {
	a, err := New(Config{})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if a.config.Title != AppName || a.config.Width != 960 || a.config.Height != 640 {
		t.Fatalf("default config = %+v", a.config)
	}
	if a.config.MinWidth > a.config.Width || a.config.MinHeight > a.config.Height {
		t.Fatalf("minimum size exceeds default size: %+v", a.config)
	}
	state := a.Controller().State()
	if state.Status != "Restoring session…" || state.Identity != "Not signed in" {
		t.Fatalf("initial state = %+v", state)
	}
	native := a.nativeState()
	if native.signedIn || native.busy || native.connected || native.hasChat {
		t.Fatal("native state did not reflect initial signed-out state")
	}
}

func TestNewRejectsInvalidWindowConfig(t *testing.T) {
	tests := []struct {
		name string
		cfg  Config
	}{
		{name: "negative width", cfg: Config{Width: -1}},
		{name: "zero height", cfg: Config{Height: -1}},
		{name: "minimum wider than window", cfg: Config{Width: 640, MinWidth: 641}},
		{name: "minimum taller than window", cfg: Config{Height: 420, MinHeight: 421}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := New(tt.cfg); err == nil {
				t.Fatal("New succeeded, want configuration error")
			}
		})
	}
}

func TestSmokeTestInitializesAndExercisesLocalModel(t *testing.T) {
	a, err := New(Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := a.SmokeTest(); err != nil {
		t.Fatalf("SmokeTest: %v", err)
	}
	if got := a.Controller().State().Draft; got != "" {
		t.Fatalf("draft after smoke test = %q", got)
	}
	if got := a.nativeState().messages; !strings.HasSuffix(got, "You: smoke") {
		t.Fatalf("transcript after smoke test = %q", got)
	}
}

func TestNativeSignalsFollowControllerLifecycle(t *testing.T) {
	a, err := New(Config{})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Controller().Close()
	if err := a.Controller().SetDraft("hello"); err != nil {
		t.Fatal(err)
	}
	if got := a.nativeState().draft; got != "hello" {
		t.Fatalf("native draft = %q", got)
	}
	_ = a.Controller().Disconnect()
	native := a.nativeState()
	if native.connected || !strings.Contains(native.status, "Disconnected") {
		t.Fatalf("native state not updated: %q", native.status)
	}
	if a.Controller().State().Connection != model.Disconnected {
		t.Fatal("controller did not disconnect")
	}
}

func TestNativeViewRendersReleasedMyGoAPI(t *testing.T) {
	a, err := New(Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := a.Controller().SetDraft("hello"); err != nil {
		t.Fatal(err)
	}
	image := ui.Render(a.view, 960, 640, 1)
	if image == nil || image.Bounds().Dx() != 960 || image.Bounds().Dy() != 640 {
		t.Fatalf("native view rendered unexpected image: %v", image)
	}
}

func TestNewWithControllerRejectsNil(t *testing.T) {
	if _, err := NewWithController(Config{}, nil); err == nil {
		t.Fatal("NewWithController accepted nil controller")
	}
}

// TestApplyNativeAppearanceSetsDarkSource 钉住 R4+T-B：Run 路径以当前外
// 观设置向系统声明生效外观（深色设置下 Windows 原生标题栏随深色渲染）。
// SetSource 先在锁内写入来源、再向主线程投递应用动作；无事件循环的
// headless 测试中投递不会被消化，调用 goroutine 可能停在主线程投递上，
// 因此以独立 goroutine 调用并轮询来源可见性（来源写入先于投递），不等待
// 其返回。完整三态映射见 theme_state_test.go。
func TestApplyNativeAppearanceSetsDarkSource(t *testing.T) {
	go applyNativeAppearance(AppearanceDark)
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if source := mygo.Theme.Source(); source == mygo.ThemeDark {
			return
		}
		runtime.Gosched()
	}
	t.Fatalf("applyNativeAppearance(dark) 后 Theme.Source() = %q，want %q", mygo.Theme.Source(), mygo.ThemeDark)
}
