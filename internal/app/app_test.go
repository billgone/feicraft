package app

import (
	"strings"
	"testing"

	"github.com/qiangyt/FeiCraft/internal/model"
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
	if a.signedIn.Get() || a.busy.Get() || a.connected.Get() || a.hasChat.Get() {
		t.Fatal("native signals did not reflect initial signed-out state")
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
	if got := a.messages.Get(); !strings.HasSuffix(got, "You: smoke") {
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
	if got := a.input.Get(); got != "hello" {
		t.Fatalf("native draft = %q", got)
	}
	_ = a.Controller().Disconnect()
	if a.connected.Get() || !strings.Contains(a.status.Get(), "Disconnected") {
		t.Fatalf("native connection signals not updated: %q", a.status.Get())
	}
	if a.Controller().State().Connection != model.Disconnected {
		t.Fatal("controller did not disconnect")
	}
}

func TestNewWithControllerRejectsNil(t *testing.T) {
	if _, err := NewWithController(Config{}, nil); err == nil {
		t.Fatal("NewWithController accepted nil controller")
	}
}
