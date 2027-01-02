//go:build linux

package screencapture

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestPortalContextErrorClassifiesDeadlineAndCancel(t *testing.T) {
	if err := portalContextError(context.Background()); err != nil {
		t.Fatal(err)
	}
	deadline, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	if !errors.Is(portalContextError(deadline), ErrTimeout) {
		t.Fatal("deadline must map to ErrTimeout")
	}
	cancelled, cancelCancelled := context.WithCancel(context.Background())
	cancelCancelled()
	if !errors.Is(portalContextError(cancelled), context.Canceled) {
		t.Fatal("cancel must remain context.Canceled")
	}
}

func TestReadPortalFileRequiresFileURIAndRemovesTemporaryFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "portal.png")
	if err := os.WriteFile(path, []byte("png-bytes"), 0o600); err != nil {
		t.Fatal(err)
	}
	data, err := readPortalFile("file://" + path)
	if err != nil || string(data) != "png-bytes" {
		t.Fatalf("portal read = %q, %v", data, err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("portal temporary file was not removed: %v", err)
	}
	if _, err := readPortalFile("https://example.test/shot.png"); !errors.Is(err, ErrCaptureFailed) {
		t.Fatalf("non-file URI error = %v", err)
	}
}
