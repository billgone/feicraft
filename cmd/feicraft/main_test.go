package main

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/qiangyt/FeiCraft/internal/auth"
)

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
