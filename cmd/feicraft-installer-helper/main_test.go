package main

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf16"
)

func encodeOuter(t *testing.T, outer string) string {
	t.Helper()
	units := utf16.Encode([]rune(outer))
	data := make([]byte, len(units)*2)
	for index, unit := range units {
		data[index*2] = byte(unit)
		data[index*2+1] = byte(unit >> 8)
	}
	return base64.StdEncoding.EncodeToString(data)
}

func TestDecodeEncodedScriptExtractsPayloadAndExtension(t *testing.T) {
	payload := []byte("$ErrorActionPreference = 'Stop'\nexit 0\n")
	outer := "$f = Join-Path $env:TEMP ('nfpm_NfpmPostInstall_' + [IO.Path]::GetRandomFileName() + '.ps1')\n" +
		"$b = [Convert]::FromBase64String('" + base64.StdEncoding.EncodeToString(payload) + "')"
	script, extension, err := decodeEncodedScript(encodeOuter(t, outer))
	if err != nil {
		t.Fatalf("decodeEncodedScript failed: %v", err)
	}
	if string(script) != string(payload) {
		t.Fatalf("script = %q, want %q", script, payload)
	}
	if extension != ".ps1" {
		t.Fatalf("extension = %q, want .ps1", extension)
	}
	if action := maintenanceAction(outer); action != "NfpmPostInstall" {
		t.Fatalf("action = %q, want NfpmPostInstall", action)
	}
}

func TestDecodeEncodedScriptSupportsBatForCompatibility(t *testing.T) {
	payload := []byte("@echo off\r\nexit /b 0\r\n")
	outer := "nfpm_NfpmPreRemove_.bat [Convert]::FromBase64String('" + base64.StdEncoding.EncodeToString(payload) + "')"
	script, extension, err := decodeEncodedScript(encodeOuter(t, outer))
	if err != nil {
		t.Fatalf("decodeEncodedScript failed: %v", err)
	}
	if string(script) != string(payload) || extension != ".bat" {
		t.Fatalf("script/extension = %q/%q", script, extension)
	}
}

func TestDecodeEncodedScriptRejectsMalformedInput(t *testing.T) {
	cases := []string{
		"not-base64",
		encodeOuter(t, "no payload here"),
		encodeOuter(t, "[Convert]::FromBase64String('not-base64')"),
		encodeOuter(t, "nfpm_NfpmPostInstall_.exe [Convert]::FromBase64String('QQ==')"),
	}
	for _, encoded := range cases {
		if _, _, err := decodeEncodedScript(encoded); err == nil {
			t.Fatalf("decodeEncodedScript(%q) succeeded, want error", encoded)
		}
	}
}

func TestMaintenanceActionAndLogPaths(t *testing.T) {
	cases := map[string]string{
		"NfpmPostInstall": "postinstall.log",
		"NfpmPreRemove":   "installer.log",
		"Unknown":         "installer-helper.log",
	}
	for action, name := range cases {
		if got := maintenanceAction(action); got != action {
			t.Fatalf("maintenanceAction(%q) = %q", action, got)
		}
		if got := filepath.Base(logPath(action)); got != name {
			t.Fatalf("logPath(%q) = %q, want %q", action, got, name)
		}
	}
	if got := maintenanceAction("no action here"); got != "Unknown" {
		t.Fatalf("unknown action = %q", got)
	}
}

func TestLocalAppDataFallbacks(t *testing.T) {
	t.Setenv("LOCALAPPDATA", "")
	t.Setenv("USERPROFILE", t.TempDir())
	if got := localAppData(); !strings.HasSuffix(got, filepath.Join("AppData", "Local")) {
		t.Fatalf("localAppData fallback = %q", got)
	}
	t.Setenv("USERPROFILE", "")
	if got := localAppData(); got != os.TempDir() {
		t.Fatalf("localAppData temp fallback = %q, want %q", got, os.TempDir())
	}
}

func TestAppendLogCreatesDirectoryAndRecordsOutput(t *testing.T) {
	path := filepath.Join(t.TempDir(), "FeiCraft", "postinstall.log")
	if err := appendLog(path, "NfpmPostInstall", 0, []byte("hello\n"), nil); err != nil {
		t.Fatalf("appendLog failed: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	for _, wanted := range []string{"helper action=NfpmPostInstall exit=0", "hello"} {
		if !strings.Contains(text, wanted) {
			t.Fatalf("log missing %q: %s", wanted, text)
		}
	}
}

func TestRunDecodesScriptPropagatesExitAndWritesLog(t *testing.T) {
	local := t.TempDir()
	t.Setenv("LOCALAPPDATA", local)
	t.Setenv("TEMP", t.TempDir())
	payload := []byte("exit 0\n")
	outer := "nfpm_NfpmPostInstall_.ps1 [Convert]::FromBase64String('" + base64.StdEncoding.EncodeToString(payload) + "')"
	oldArgs := os.Args
	oldRunHidden := runHidden
	t.Cleanup(func() {
		os.Args = oldArgs
		runHidden = oldRunHidden
	})
	os.Args = []string{"helper", "-EncodedCommand", encodeOuter(t, outer)}
	runHidden = func(script string) ([]byte, int, error) {
		data, err := os.ReadFile(script)
		if err != nil {
			return nil, 1, err
		}
		if string(data) != string(payload) {
			return nil, 1, os.ErrInvalid
		}
		return []byte("script output\n"), 7, nil
	}
	if code := run(); code != 7 {
		t.Fatalf("run() = %d, want 7", code)
	}
	data, err := os.ReadFile(filepath.Join(local, "FeiCraft", "postinstall.log"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	if !strings.Contains(text, "helper action=NfpmPostInstall exit=7") || !strings.Contains(text, "script output") {
		t.Fatalf("unexpected helper log: %s", text)
	}
}

func TestRunRejectsMissingAndMalformedEncodedCommand(t *testing.T) {
	t.Setenv("LOCALAPPDATA", t.TempDir())
	t.Setenv("TEMP", t.TempDir())
	oldArgs := os.Args
	t.Cleanup(func() { os.Args = oldArgs })
	for _, args := range [][]string{{"helper"}, {"helper", "-EncodedCommand", "bad"}} {
		os.Args = args
		if code := run(); code != 1 {
			t.Fatalf("run(%v) = %d, want 1", args, code)
		}
	}
}

func TestRunFailsWhenPrimaryLogCannotBeWritten(t *testing.T) {
	localFile := filepath.Join(t.TempDir(), "not-a-directory")
	if err := os.WriteFile(localFile, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	tempDir := t.TempDir()
	t.Setenv("LOCALAPPDATA", localFile)
	t.Setenv("TEMP", tempDir)
	t.Setenv("TMP", tempDir)
	t.Setenv("TMPDIR", tempDir)
	payload := []byte("exit 0\n")
	outer := "nfpm_NfpmPostInstall_.ps1 [Convert]::FromBase64String('" + base64.StdEncoding.EncodeToString(payload) + "')"
	oldArgs := os.Args
	oldRunHidden := runHidden
	t.Cleanup(func() {
		os.Args = oldArgs
		runHidden = oldRunHidden
	})
	os.Args = []string{"helper", "-EncodedCommand", encodeOuter(t, outer)}
	runHidden = func(string) ([]byte, int, error) { return nil, 0, nil }
	if code := run(); code != 1 {
		t.Fatalf("run() = %d, want 1", code)
	}
	data, err := os.ReadFile(filepath.Join(tempDir, "feicraft-ca-error.log"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "helper error=") {
		t.Fatalf("fallback log missing error: %s", data)
	}
}
