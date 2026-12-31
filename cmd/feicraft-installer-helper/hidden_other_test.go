//go:build !windows

package main

import "testing"

func TestRunHiddenProcessRejectsNonWindows(t *testing.T) {
	_, code, err := runHiddenProcess("script.ps1")
	if err == nil || code != 1 {
		t.Fatalf("runHiddenProcess = %d, %v; want 1, error", code, err)
	}
}
