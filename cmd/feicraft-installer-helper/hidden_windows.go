//go:build windows

package main

import (
	"errors"
	"os/exec"
	"strings"
	"syscall"
)

func runHiddenProcess(script string) ([]byte, int, error) {
	name := "powershell.exe"
	arguments := []string{"-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-File", script}
	if strings.HasSuffix(strings.ToLower(script), ".bat") {
		name = "cmd.exe"
		arguments = []string{"/c", script}
	}
	command := exec.Command(name, arguments...)
	command.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: 0x08000000, // CREATE_NO_WINDOW
	}
	output, err := command.CombinedOutput()
	if err == nil {
		return output, 0, nil
	}
	var exitError *exec.ExitError
	if errors.As(err, &exitError) {
		return output, exitError.ExitCode(), nil
	}
	return output, 1, err
}
