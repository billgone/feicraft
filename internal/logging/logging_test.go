package logging

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestNewWritesJSONLinesFileAndReadableConsole(t *testing.T) {
	dir := t.TempDir()
	var console bytes.Buffer
	logger, err := New(Options{Level: "debug", Dir: dir, Console: &console})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(func() { _ = logger.Close() })
	logger.Debug("协议细节", "command", int32(64), "cookie", "secret-cookie", "device_id", "secret-device")
	logger.Info("启动", "version", "0.1.0")

	raw, err := os.ReadFile(filepath.Join(dir, "feicraft.log"))
	if err != nil {
		t.Fatalf("读取日志: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	if len(lines) != 2 {
		t.Fatalf("JSON Lines 行数 = %d, want 2: %s", len(lines), raw)
	}
	var first map[string]any
	if err := json.Unmarshal([]byte(lines[0]), &first); err != nil {
		t.Fatalf("文件不是有效 JSON: %v\n%s", err, raw)
	}
	if first["level"] != "DEBUG" || first["msg"] != "协议细节" || first["command"] != float64(64) {
		t.Fatalf("结构化字段不正确: %#v", first)
	}
	if first["cookie"] != "[已脱敏]" || first["device_id"] != "[已脱敏]" {
		t.Fatalf("秘密字段未脱敏: %#v", first)
	}
	if strings.Contains(string(raw), "secret-cookie") || strings.Contains(string(raw), "secret-device") {
		t.Fatalf("文件泄露秘密: %s", raw)
	}
	text := console.String()
	if !strings.Contains(text, "level=INFO") || !strings.Contains(text, "msg=启动") || !strings.Contains(text, "level=DEBUG") {
		t.Fatalf("控制台不是可读文本日志: %q", text)
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(filepath.Join(dir, "feicraft.log"))
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0o600 {
			t.Fatalf("日志权限 = %o, want 600", info.Mode().Perm())
		}
		dirInfo, err := os.Stat(dir)
		if err != nil {
			t.Fatal(err)
		}
		if dirInfo.Mode().Perm() != 0o700 {
			t.Fatalf("日志目录权限 = %o, want 700", dirInfo.Mode().Perm())
		}
	}
}

func TestLevelFilteringAndEnvironment(t *testing.T) {
	t.Setenv("FEICRAFT_LOG_LEVEL", "warn")
	logger, err := New(Options{Dir: t.TempDir(), DisableFile: true, Console: &bytes.Buffer{}})
	if err != nil {
		t.Fatal(err)
	}
	if logger.Enabled(nil, slog.LevelInfo) {
		t.Fatal("环境变量 WARN 应过滤 INFO")
	}
	if !logger.Enabled(nil, slog.LevelWarn) || !logger.Enabled(nil, slog.LevelError) || logger.Enabled(nil, slog.LevelDebug) {
		t.Fatal("WARN 级别过滤不正确")
	}
	if err := logger.SetLevel("debug"); err != nil {
		t.Fatal(err)
	}
	if !logger.Enabled(nil, slog.LevelDebug) {
		t.Fatal("显式 DEBUG 未生效")
	}
}

func TestNewRejectsInvalidLevel(t *testing.T) {
	if _, err := New(Options{Level: "verbose", DisableFile: true}); err == nil {
		t.Fatal("非法级别应报错")
	}
}

func TestSizeRotationKeepsBackups(t *testing.T) {
	dir := t.TempDir()
	logger, err := New(Options{Level: "info", Dir: dir, DisableConsole: true, MaxSizeMB: 1, MaxBackups: 2})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = logger.Close() })
	payload := strings.Repeat("x", 64*1024)
	for i := 0; i < 18; i++ {
		logger.Info("轮转测试", "payload", payload)
	}
	info, err := os.Stat(filepath.Join(dir, "feicraft.log"))
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("当前日志大小=%d", info.Size())
	matches, err := filepath.Glob(filepath.Join(dir, "feicraft*.log"))
	if err != nil {
		t.Fatal(err)
	}
	if len(matches) != 2 {
		t.Fatalf("当前日志与备份总数 = %d, want 2: %v", len(matches), matches)
	}
	for _, match := range matches {
		info, err := os.Stat(match)
		if err != nil {
			t.Fatal(err)
		}
		if info.Size() > 1024*1024 {
			t.Fatalf("轮转后文件仍超过 1 MiB: %s (%d)", match, info.Size())
		}
	}
}

func TestRedactTextAndStructuredValues(t *testing.T) {
	secrets := []string{"short", "sess-qr-50chars-000000000000000000000"}
	cases := []string{
		"Cookie: session=abc; other=def",
		"Authorization: Bearer abc.def.ghi",
		"https://example.test/messenger?ticket=abc&device_id=did&safe=1",
		"wss://example.test/gateway?ticket=abc&device_id=did",
		`{"ticket":"abc","safe":"ok"}`,
		`{"cookie":"json-cookie-secret","safe":"ok"}`,
		"ticket=abc&token=def&device_id=did&csrf=xyz",
		"shape short and sess-qr-50chars-000000000000000000000",
	}
	for _, input := range cases {
		got := RedactText(input, secrets...)
		for _, forbidden := range []string{"abc.def.ghi", "ticket=abc", "device_id=did", "session=abc", `"ticket":"abc"`, "token=def", "csrf=xyz", "json-cookie-secret"} {
			if strings.Contains(got, forbidden) {
				t.Errorf("RedactText(%q) = %q, 仍含 %q", input, got, forbidden)
			}
		}
		if strings.Contains(got, "short") || strings.Contains(got, "sess-qr-50chars-000000000000000000000") {
			t.Errorf("已知会话秘密未脱敏: %q", got)
		}
	}
	got := RedactText("https://example.test/path?ticket=abc")
	if !strings.Contains(got, "https://example.test") || strings.Contains(got, "ticket=abc") {
		t.Fatalf("URL 脱敏应保留来源但移除参数: %q", got)
	}

	value := RedactValue(slog.GroupValue(slog.String("token", "abc"), slog.String("safe", "ok")), secrets...)
	group := value.Group()
	if group[0].Value.String() != "[已脱敏]" {
		t.Fatalf("结构化分组未脱敏: %#v", group)
	}
}

func TestRedactValueRecursesMapsAndSlices(t *testing.T) {
	value := RedactValue(slog.AnyValue(map[string]string{"ticket": "map-secret", "safe": "ok"}))
	object, ok := value.Any().(map[string]any)
	if !ok || object["ticket"] != redacted || object["safe"] != "ok" {
		t.Fatalf("map 脱敏结果 = %#v", value.Any())
	}
	slice := RedactValue(slog.AnyValue([]string{"Cookie: session=slice-secret", "https://example.test/?token=url-secret", "safe"}))
	items, ok := slice.Any().([]any)
	if !ok || len(items) != 3 || items[2] != "safe" {
		t.Fatalf("slice 脱敏结果 = %#v", slice.Any())
	}
	text := fmt.Sprint(items)
	if strings.Contains(text, "slice-secret") || strings.Contains(text, "url-secret") {
		t.Fatalf("slice 中秘密未脱敏: %s", text)
	}
}

func TestRedactValueRedactsCompositeSensitiveKeysAndHTTPHeaders(t *testing.T) {
	headers := http.Header{
		"Authorization": {"Bearer header-secret"},
		"Cookie":        {"session=header-cookie"},
		"X-Safe":        {"ok"},
	}
	value := RedactValue(slog.AnyValue(headers))
	object, ok := value.Any().(map[string]any)
	if !ok {
		t.Fatalf("HTTP Header 脱敏结果类型 = %T", value.Any())
	}
	if object["Authorization"] != redacted || object["Cookie"] != redacted {
		t.Fatalf("HTTP 秘密头未脱敏: %#v", object)
	}
	if fmt.Sprint(object["X-Safe"]) != "[ok]" {
		t.Fatalf("安全头被误伤: %#v", object)
	}
	for _, key := range []string{"cookies", "requestCookie", "authCookie", "requestAuthorization", "credentialValue"} {
		group := RedactValue(slog.GroupValue(slog.String(key, "composite-secret"))).Group()
		if group[0].Value.String() != redacted {
			t.Errorf("复合敏感键 %q 未脱敏: %#v", key, group)
		}
	}
	if !RedactValue(slog.GroupValue(slog.String("cookieCount", "3"))).Group()[0].Value.Equal(slog.StringValue("3")) {
		t.Fatal("非秘密计数字段不应被遮蔽")
	}
}

func TestLogDirByPlatform(t *testing.T) {
	home := func() (string, error) { return `/home/alice`, nil }
	env := map[string]string{"LOCALAPPDATA": `C:\Users\alice\AppData\Local`, "XDG_STATE_HOME": `/state/alice`}
	getenv := func(key string) string { return env[key] }
	cases := []struct {
		goos string
		want string
	}{
		{"windows", filepath.Join(`C:\Users\alice\AppData\Local`, "FeiCraft", "logs")},
		{"darwin", filepath.Join("/home/alice", "Library", "Logs", "FeiCraft")},
		{"linux", filepath.Join("/state/alice", "FeiCraft", "logs")},
	}
	for _, tc := range cases {
		got, err := LogDir(tc.goos, getenv, home)
		if err != nil {
			t.Fatalf("%s: %v", tc.goos, err)
		}
		if got != tc.want {
			t.Errorf("%s LogDir = %q, want %q", tc.goos, got, tc.want)
		}
	}
	delete(env, "XDG_STATE_HOME")
	got, err := LogDir("linux", getenv, home)
	if err != nil || got != filepath.Join("/home/alice", ".local", "state", "FeiCraft", "logs") {
		t.Fatalf("Linux 回退目录 = %q, %v", got, err)
	}
	if _, err := LogDir("windows", func(string) string { return "" }, home); err == nil {
		t.Fatal("Windows 缺少 LOCALAPPDATA 应报错")
	}
	if _, err := LogDir("darwin", getenv, func() (string, error) { return "", nil }); err == nil || strings.Contains(err.Error(), "%!w") {
		t.Fatalf("空 home 应返回明确错误：%v", err)
	}
	if _, err := LogDir("linux", getenv, func() (string, error) { return "", nil }); err == nil || strings.Contains(err.Error(), "%!w") {
		t.Fatalf("Linux 空 home 应返回明确错误：%v", err)
	}
	if _, err := LogDir("plan9", getenv, home); !errors.Is(err, errUnsupportedOS) {
		t.Fatalf("未知系统错误 = %v", err)
	}
}

func TestDefaultLogDirUsesRuntime(t *testing.T) {
	t.Setenv("FEICRAFT_LOG_DIR", t.TempDir())
	got, err := DefaultLogDir()
	if err != nil {
		t.Fatal(err)
	}
	if got != os.Getenv("FEICRAFT_LOG_DIR") {
		t.Fatalf("显式目录覆盖 = %q", got)
	}
}
