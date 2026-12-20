package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/qiangyt/FeiCraft/internal/auth"
	"github.com/qiangyt/FeiCraft/internal/logging"
)

func TestRunParsesLogLevel(t *testing.T) {
	for _, args := range [][]string{{"--log-level=debug"}, {"--log-level", "warn"}} {
		_, level, rest, err := parseGlobalArgs(args)
		if err != nil || level == "" || len(rest) != 0 {
			t.Fatalf("%v: level = %q, rest = %v, err = %v", args, level, rest, err)
		}
	}
	if _, _, _, err := parseGlobalArgs([]string{"--log-level=verbose"}); err == nil {
		t.Fatal("非法日志级别应报错")
	}
}

func TestRunHelpDocumentsLogging(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := run([]string{"--help"}, &stdout, &stderr, func(auth.Region) error { return nil }); code != 0 {
		t.Fatal(code)
	}
	for _, marker := range []string{"--log-level", "FEICRAFT_LOG_LEVEL", "FEICRAFT_LOGIN_DEBUG"} {
		if !strings.Contains(stdout.String(), marker) {
			t.Fatalf("帮助缺少 %s: %s", marker, stdout.String())
		}
	}
}

func TestRunLoggedCreatesAndClosesApplicationLog(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("FEICRAFT_LOG_DIR", dir)
	t.Setenv("FEICRAFT_LOG_LEVEL", "invalid-env-level")
	old := logging.Default()
	t.Cleanup(func() { logging.SetDefault(old) })
	var stdout, stderr bytes.Buffer
	code := runLogged([]string{"--log-level=info"}, &stdout, &stderr, func(auth.Region) error {
		logging.Component("main-test").Info("启动成功", "ticket", "must-not-leak")
		return nil
	}, nil)
	if code != 0 {
		t.Fatalf("exit code = %d, stderr = %q", code, stderr.String())
	}
	raw, err := os.ReadFile(filepath.Join(dir, "feicraft.log"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "must-not-leak") {
		t.Fatalf("启动日志泄露秘密: %s", raw)
	}
	var record map[string]any
	if err := json.Unmarshal([]byte(strings.TrimSpace(string(raw))), &record); err != nil {
		t.Fatalf("启动日志不是 JSON: %v\n%s", err, raw)
	}
	if record["component"] != "main-test" || record["ticket"] != "[已脱敏]" {
		t.Fatalf("启动日志字段不正确: %#v", record)
	}
}

func TestRunLoggedRejectsInvalidEnvironmentLevel(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "logs")
	t.Setenv("FEICRAFT_LOG_DIR", dir)
	t.Setenv("FEICRAFT_LOG_LEVEL", "invalid-env-level")
	var stdout, stderr bytes.Buffer
	code := runLogged(nil, &stdout, &stderr, func(auth.Region) error {
		t.Fatal("非法日志级别不得启动应用")
		return nil
	}, nil)
	if code != 2 {
		t.Fatalf("exit code = %d, want 2; stderr = %q", code, stderr.String())
	}
	if !strings.Contains(stderr.String(), "未知日志级别") {
		t.Fatalf("非法级别错误不明确: %q", stderr.String())
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("非法级别不应创建日志目录: %v", err)
	}
}

func TestRunLoggedFallsBackOnlyForLogDirectoryFailure(t *testing.T) {
	blocked := filepath.Join(t.TempDir(), "not-a-directory")
	if err := os.WriteFile(blocked, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FEICRAFT_LOG_DIR", blocked)
	t.Setenv("FEICRAFT_LOG_LEVEL", "info")
	old := logging.Default()
	t.Cleanup(func() { logging.SetDefault(old) })
	var stdout, stderr bytes.Buffer
	code := runLogged(nil, &stdout, &stderr, func(auth.Region) error {
		logging.Component("main-test").Info("控制台降级仍可启动")
		return nil
	}, nil)
	if code != 0 {
		t.Fatalf("目录失败应降级启动，exit code = %d, stderr = %q", code, stderr.String())
	}
	if !strings.Contains(stderr.String(), "改用控制台日志") || !strings.Contains(stderr.String(), "控制台降级仍可启动") {
		t.Fatalf("目录失败降级不完整: %q", stderr.String())
	}
}

func TestRunLoggedHelpDoesNotCreateLogDirectory(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "logs")
	t.Setenv("FEICRAFT_LOG_DIR", dir)
	var stdout, stderr bytes.Buffer
	if code := runLogged([]string{"--help"}, &stdout, &stderr, func(auth.Region) error {
		t.Fatal("帮助不得启动应用")
		return nil
	}, nil); code != 0 {
		t.Fatalf("exit code = %d, stderr = %q", code, stderr.String())
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("帮助命令不应创建日志目录: %v", err)
	}
}

func TestRunVersion(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := run([]string{"-version"}, &stdout, &stderr, func(auth.Region) error {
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
	if code := run([]string{"--help"}, &stdout, &stderr, func(auth.Region) error {
		t.Fatal("help must not start the GUI")
		return nil
	}); code != 0 {
		t.Fatalf("exit code = %d, stderr = %q", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "Usage: feicraft") {
		t.Fatalf("help output = %q", stdout.String())
	}
	if !strings.Contains(stdout.String(), "--region") {
		t.Fatalf("帮助未说明 --region 参数: %q", stdout.String())
	}
}

func TestRunRejectsUnknownArguments(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := run([]string{"--unknown"}, &stdout, &stderr, func(auth.Region) error {
		t.Fatal("invalid arguments must not start the GUI")
		return nil
	}); code != 2 {
		t.Fatalf("exit code = %d, want 2", code)
	}
	if !strings.Contains(stderr.String(), "unknown option") {
		t.Fatalf("stderr = %q", stderr.String())
	}
}

// 省略 --region 时必须默认飞书区域并正常启动。
func TestRunDefaultsToFeishuRegion(t *testing.T) {
	var stdout, stderr bytes.Buffer
	var got auth.Region
	if code := run(nil, &stdout, &stderr, func(region auth.Region) error {
		got = region
		return nil
	}); code != 0 {
		t.Fatalf("exit code = %d, stderr = %q", code, stderr.String())
	}
	if got.Name != "feishu" {
		t.Fatalf("默认区域 = %q，期望 feishu", got.Name)
	}
}

// --region=lark 必须解析为 Lark 区域；等号与空格两种写法都要支持。
func TestRunParsesRegionFlag(t *testing.T) {
	cases := [][]string{{"--region=lark"}, {"--region", "lark"}}
	for _, args := range cases {
		var stdout, stderr bytes.Buffer
		var got auth.Region
		if code := run(args, &stdout, &stderr, func(region auth.Region) error {
			got = region
			return nil
		}); code != 0 {
			t.Fatalf("%v: exit code = %d, stderr = %q", args, code, stderr.String())
		}
		if got.Name != "lark" {
			t.Fatalf("%v: 区域 = %q，期望 lark", args, got.Name)
		}
	}
}

// 未知区域必须以简体中文报错且不启动应用。
func TestRunRejectsUnknownRegionInChinese(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := run([]string{"--region=bogus"}, &stdout, &stderr, func(auth.Region) error {
		t.Fatal("invalid region must not start the GUI")
		return nil
	}); code != 2 {
		t.Fatalf("exit code = %d, want 2", code)
	}
	if !strings.Contains(stderr.String(), "未知区域") || !strings.Contains(stderr.String(), "feishu, lark") {
		t.Fatalf("stderr = %q", stderr.String())
	}
}

// --region 缺少取值必须以简体中文报错且不启动应用。
func TestRunRejectsRegionWithoutValue(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := run([]string{"--region"}, &stdout, &stderr, func(auth.Region) error {
		t.Fatal("invalid region must not start the GUI")
		return nil
	}); code != 2 {
		t.Fatalf("exit code = %d, want 2", code)
	}
	if !strings.Contains(stderr.String(), "--region") {
		t.Fatalf("stderr = %q", stderr.String())
	}
}

func TestRunSmokeTestDoesNotStartGUI(t *testing.T) {
	var stdout, stderr bytes.Buffer
	smoked := false
	if code := runWithSmoke([]string{"--smoke-test"}, &stdout, &stderr, func(auth.Region) error {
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
	if code := run(nil, &stdout, &stderr, func(auth.Region) error { return want }); code != 1 {
		t.Fatalf("exit code = %d, want 1", code)
	}
	if !strings.Contains(stderr.String(), want.Error()) {
		t.Fatalf("stderr = %q", stderr.String())
	}
}

// T8：诊断 pprof 入口——FEICRAFT_PPROF=<addr> 设置时启动、未设置/空白时
// 不监听任何端口；辅助函数可注入，便于最小化测试。

func TestPprofAddrFromEnv(t *testing.T) {
	cases := []struct {
		name   string
		getenv func(string) string
		want   string
	}{
		{name: "未设置", getenv: func(string) string { return "" }, want: ""},
		{name: "空白", getenv: func(string) string { return "   " }, want: ""},
		{name: "设置并去空白", getenv: func(string) string { return " 127.0.0.1:16181 " }, want: "127.0.0.1:16181"},
	}
	for _, tc := range cases {
		if got := pprofAddrFromEnv(tc.getenv); got != tc.want {
			t.Fatalf("%s: pprofAddrFromEnv = %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestStartPprofDelegatesToListen(t *testing.T) {
	var got string
	// 生产 ListenAndServe 成功时不返回（服务常驻）；这里以注入桩断言地址
	// 透传与错误上抛。
	err := startPprof("127.0.0.1:16181", func(addr string, handler http.Handler) error {
		got = addr
		return errors.New("listen refused")
	})
	if got != "127.0.0.1:16181" {
		t.Fatalf("监听地址 = %q", got)
	}
	if err == nil || !strings.Contains(err.Error(), "listen refused") {
		t.Fatalf("错误未上抛: %v", err)
	}
}
