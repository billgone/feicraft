//go:build windows

package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRunHiddenProcessPowerShellSuccessAndFailure(t *testing.T) {
	for _, test := range []struct {
		name string
		body string
		code int
	}{
		{name: "success", body: "exit 0\n", code: 0},
		{name: "failure", body: "exit 7\n", code: 7},
	} {
		t.Run(test.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "script.ps1")
			if err := os.WriteFile(path, []byte(test.body), 0o600); err != nil {
				t.Fatal(err)
			}
			output, code, err := runHiddenProcess(path)
			if err != nil {
				t.Fatalf("runHiddenProcess failed: %v", err)
			}
			if code != test.code {
				t.Fatalf("exit code = %d, want %d; output=%s", code, test.code, output)
			}
		})
	}
}

func TestRunHiddenProcessBatchCompatibility(t *testing.T) {
	path := filepath.Join(t.TempDir(), "script.bat")
	if err := os.WriteFile(path, []byte("@echo off\r\nexit /b 0\r\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, code, err := runHiddenProcess(path)
	if err != nil || code != 0 {
		t.Fatalf("batch run = %d, %v", code, err)
	}
}
