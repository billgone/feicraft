package main

// feishumock CLI 测试：参数解析、Profile 落盘与启动横幅（进程内驱动）。

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestParseArgsDefaults(t *testing.T) {
	options, err := parseArgs([]string{"--state-dir", "x"}, &bytes.Buffer{})
	if err != nil {
		t.Fatal(err)
	}
	if options.mode != "offline" || filepath.Base(options.stateDir) != "x" || !filepath.IsAbs(options.stateDir) {
		t.Fatalf("默认参数错误: %+v", options)
	}
	if _, err := parseArgs([]string{}, &bytes.Buffer{}); err == nil {
		t.Fatal("缺 --state-dir 必须报错")
	}
}

// 启动横幅：Profile 落盘且打印各入口地址（不监听外部接口由 feishumock 保证）。
func TestRunStartsAndWritesProfile(t *testing.T) {
	var stdout, stderr bytes.Buffer
	stateDir := t.TempDir()
	code := make(chan int, 1)
	go func() { code <- run([]string{"--state-dir", stateDir}, &stdout, &stderr) }()
	// 等待 Profile 出现（进程内 run 阻塞在 ServeUntil）。
	profilePath := filepath.Join(stateDir, "server-profile.json")
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(profilePath); err == nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, err := os.Stat(profilePath); err != nil {
		t.Fatalf("Profile 未落盘: %v stderr=%s", err, stderr.String())
	}
	// 横幅在 Profile 落盘后立即打印；轮询等待调度完成。
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if strings.Contains(stdout.String(), "feishumock 已启动") {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if !strings.Contains(stdout.String(), "feishumock 已启动") {
		t.Fatalf("启动横幅缺失: stdout=%q stderr=%q", stdout.String(), stderr.String())
	}
}
