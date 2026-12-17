package main

import (
	"bytes"
	"errors"
	"strings"
	"testing"
)

func TestRunVersion(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := run([]string{"-version"}, &stdout, &stderr, func() error {
		t.Fatal("version must not start the GUI")
		return nil
	}); code != 0 {
		t.Fatalf("exit code = %d, stderr = %q", code, stderr.String())
	}
	if got := strings.TrimSpace(stdout.String()); got != "FeiCraft 0.1.0" {
		t.Fatalf("version output = %q", got)
	}
}

func TestRunHelp(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := run([]string{"--help"}, &stdout, &stderr, func() error {
		t.Fatal("help must not start the GUI")
		return nil
	}); code != 0 {
		t.Fatalf("exit code = %d, stderr = %q", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "Usage: feicraft") {
		t.Fatalf("help output = %q", stdout.String())
	}
}

func TestRunRejectsUnknownArguments(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := run([]string{"--unknown"}, &stdout, &stderr, func() error {
		t.Fatal("invalid arguments must not start the GUI")
		return nil
	}); code != 2 {
		t.Fatalf("exit code = %d, want 2", code)
	}
	if !strings.Contains(stderr.String(), "unknown option") {
		t.Fatalf("stderr = %q", stderr.String())
	}
}

func TestRunSmokeTestDoesNotStartGUI(t *testing.T) {
	var stdout, stderr bytes.Buffer
	smoked := false
	if code := runWithSmoke([]string{"--smoke-test"}, &stdout, &stderr, func() error {
		t.Fatal("smoke test must not start the GUI")
		return nil
	}, func() error {
		smoked = true
		return nil
	}); code != 0 {
		t.Fatalf("exit code = %d, stderr = %q", code, stderr.String())
	}
	if !smoked {
		t.Fatal("smoke callback was not called")
	}
	if got := strings.TrimSpace(stdout.String()); got != "smoke test passed" {
		t.Fatalf("smoke output = %q", got)
	}
}

func TestRunReportsApplicationError(t *testing.T) {
	var stdout, stderr bytes.Buffer
	want := errors.New("native backend unavailable")
	if code := run(nil, &stdout, &stderr, func() error { return want }); code != 1 {
		t.Fatalf("exit code = %d, want 1", code)
	}
	if !strings.Contains(stderr.String(), want.Error()) {
		t.Fatalf("stderr = %q", stderr.String())
	}
}
