package app

import (
	"testing"

	"github.com/egoist/mygo"
)

func TestScreenshotShortcutUsesRuntimeHooks(t *testing.T) {
	a, err := New(Config{})
	if err != nil {
		t.Fatal(err)
	}
	var registered string
	var callback func()
	var unregistered string
	a.runtime.registerShortcut = func(accelerator string, _ mygo.GlobalShortcutOptions, ready func()) error {
		registered = accelerator
		callback = ready
		return nil
	}
	a.runtime.unregisterShortcut = func(accelerator string) { unregistered = accelerator }
	if err := a.registerScreenshotShortcut(); err != nil {
		t.Fatal(err)
	}
	if registered != screenshotShortcut || callback == nil {
		t.Fatalf("shortcut registration = %q callback=%v", registered, callback != nil)
	}
	if err := a.registerScreenshotShortcut(); err != nil {
		t.Fatal(err)
	}
	a.shutdownScreenshot()
	if unregistered != screenshotShortcut {
		t.Fatalf("unregistered = %q", unregistered)
	}
}
