package main

import (
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode/utf16"
)

var payloadPattern = regexp.MustCompile(`FromBase64String\('([^']+)'\)`)
var runHidden = runHiddenProcess

func decodeUTF16LE(data []byte) (string, error) {
	if len(data)%2 != 0 {
		return "", fmt.Errorf("UTF-16LE 数据长度不是偶数")
	}
	units := make([]uint16, len(data)/2)
	for index := range units {
		units[index] = uint16(data[index*2]) | uint16(data[index*2+1])<<8
	}
	return string(utf16.Decode(units)), nil
}

func decodeEncodedScript(encoded string) ([]byte, string, error) {
	outerBytes, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return nil, "", fmt.Errorf("EncodedCommand 不是合法 Base64：%w", err)
	}
	outer, err := decodeUTF16LE(outerBytes)
	if err != nil {
		return nil, "", err
	}
	match := payloadPattern.FindStringSubmatch(outer)
	if len(match) != 2 {
		return nil, "", fmt.Errorf("EncodedCommand 中缺少内嵌脚本")
	}
	payload, err := base64.StdEncoding.DecodeString(match[1])
	if err != nil {
		return nil, "", fmt.Errorf("内嵌脚本不是合法 Base64：%w", err)
	}
	extension := ""
	for _, candidate := range []string{".ps1", ".bat"} {
		if strings.Contains(outer, candidate) {
			if extension != "" {
				return nil, "", fmt.Errorf("EncodedCommand 包含多种脚本扩展名")
			}
			extension = candidate
		}
	}
	if extension == "" {
		return nil, "", fmt.Errorf("EncodedCommand 缺少受支持的脚本扩展名")
	}
	return payload, extension, nil
}

func maintenanceAction(outer string) string {
	for _, action := range []string{"NfpmPostInstall", "NfpmPreInstall", "NfpmPreRemove"} {
		if strings.Contains(outer, action) {
			return action
		}
	}
	return "Unknown"
}

func localAppData() string {
	if value := os.Getenv("LOCALAPPDATA"); value != "" {
		return value
	}
	if value := os.Getenv("USERPROFILE"); value != "" {
		return filepath.Join(value, "AppData", "Local")
	}
	return os.TempDir()
}

func logPath(action string) string {
	name := "installer-helper.log"
	if action == "NfpmPostInstall" {
		name = "postinstall.log"
	} else if action == "NfpmPreRemove" {
		name = "installer.log"
	}
	return filepath.Join(localAppData(), "FeiCraft", name)
}

func appendLog(path, action string, exitCode int, output []byte, runErr error) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return err
	}
	defer file.Close()
	message := fmt.Sprintf("%s helper action=%s exit=%d\n", time.Now().Format(time.RFC3339Nano), action, exitCode)
	if runErr != nil {
		message += fmt.Sprintf("helper error=%v\n", runErr)
	}
	if len(output) > 0 {
		message += string(output)
		if !strings.HasSuffix(message, "\n") {
			message += "\n"
		}
	}
	_, err = file.WriteString(message)
	return err
}

func run() int {
	encoded := ""
	for index, argument := range os.Args[1:] {
		if argument == "-EncodedCommand" && index+2 < len(os.Args) {
			encoded = os.Args[index+2]
			break
		}
	}
	if encoded == "" {
		_ = appendLog(filepath.Join(os.TempDir(), "feicraft-ca-error.log"), "Unknown", 1, nil, fmt.Errorf("缺少 -EncodedCommand"))
		return 1
	}
	outerBytes, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		_ = appendLog(filepath.Join(os.TempDir(), "feicraft-ca-error.log"), "Unknown", 1, nil, err)
		return 1
	}
	outer, err := decodeUTF16LE(outerBytes)
	if err != nil {
		_ = appendLog(filepath.Join(os.TempDir(), "feicraft-ca-error.log"), "Unknown", 1, nil, err)
		return 1
	}
	action := maintenanceAction(outer)
	script, extension, err := decodeEncodedScript(encoded)
	if err != nil {
		_ = appendLog(logPath(action), action, 1, nil, err)
		return 1
	}
	file, err := os.CreateTemp("", "feicraft-ca-*"+extension)
	if err != nil {
		_ = appendLog(logPath(action), action, 1, nil, err)
		return 1
	}
	scriptPath := file.Name()
	defer os.Remove(scriptPath)
	if _, err = file.Write(script); err != nil {
		_ = file.Close()
		_ = appendLog(logPath(action), action, 1, nil, err)
		return 1
	}
	if err = file.Close(); err != nil {
		_ = appendLog(logPath(action), action, 1, nil, err)
		return 1
	}
	output, exitCode, runErr := runHidden(scriptPath)
	if runErr != nil && exitCode == 0 {
		exitCode = 1
	}
	if err = appendLog(logPath(action), action, exitCode, output, runErr); err != nil {
		_ = appendLog(filepath.Join(os.TempDir(), "feicraft-ca-error.log"), action, 1, nil, err)
		exitCode = 1
	}
	return exitCode
}

func main() {
	os.Exit(run())
}
