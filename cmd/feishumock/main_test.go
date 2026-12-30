package main

// feishumock CLI 测试：参数解析、Profile 落盘与启动横幅（进程内驱动）。

import (
	"bytes"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/billgone/feicraft/internal/feishumock"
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

// run() 错误分支：replay 缺 cassette、record 缺 capture 目录均启动失败。
func TestRunModeErrorBranches(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := run([]string{"--not-a-flag"}, &stdout, &stderr); code != 2 {
		t.Fatalf("非法命令行参数应退出 2，实际 %d", code)
	}
	if code := run([]string{"--state-dir", t.TempDir(), "--mode", "replay"}, &stdout, &stderr); code != 1 {
		t.Fatalf("replay 缺 cassette 应退出 1，实际 %d stderr=%s", code, stderr.String())
	}
	if code := run([]string{"--state-dir", t.TempDir(), "--mode", "record"}, &stdout, &stderr); code != 1 {
		t.Fatalf("record 缺 capture 应退出 1，实际 %d stderr=%s", code, stderr.String())
	}
	if code := run([]string{"--state-dir", t.TempDir(), "--mode", "unknown"}, &stdout, &stderr); code != 2 {
		t.Fatalf("未知模式必须显式拒绝（退出 2），实际 %d", code)
	}
}

// run() Profile 落盘失败：state-dir 指向普通文件时，启动成功的 Mock 必须
// 被关闭并返回 1，不得继续打印成功横幅（纯本地 Mock，不连接真实服务器）。
func TestRunProfileWriteFailure(t *testing.T) {
	stateFile := filepath.Join(t.TempDir(), "state-file")
	if err := os.WriteFile(stateFile, []byte("not a directory"), 0o600); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	if code := run([]string{"--state-dir", stateFile}, &stdout, &stderr); code != 1 {
		t.Fatalf("Profile 写入失败应退出 1，实际 %d stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}
	if !strings.Contains(stderr.String(), "写 Profile 失败") || strings.Contains(stdout.String(), "feishumock 已启动") {
		t.Fatalf("失败反馈不明确: stdout=%q stderr=%q", stdout.String(), stderr.String())
	}
}

// mockOptions 各模式映射与 stateAbs 相对路径解析。
func TestMockOptionsMapping(t *testing.T) {
	options := &runOptions{stateDir: "rel"}
	if err := options.stateAbs(); err != nil {
		t.Fatal(err)
	}
	if !filepath.IsAbs(options.stateDir) {
		t.Fatalf("stateDir 未绝对化: %s", options.stateDir)
	}
	cases := []struct{ mode, capture, replay string }{
		{"", "", ""},
		{"offline", "", ""},
		{"record", "cap", ""},
		{"passthrough", "", ""},
		{"replay", "", "dir"},
	}
	for _, tc := range cases {
		options := &runOptions{stateDir: t.TempDir(), mode: tc.mode, capture: tc.capture, replayDir: tc.replay}
		opts := options.mockOptions()
		switch tc.mode {
		case "", "offline":
			if opts.Mode != feishumock.ModeOffline {
				t.Fatalf("offline 映射错误: %+v", opts)
			}
		case "record":
			if opts.Mode != feishumock.ModeRecord || opts.CaptureDir != "cap" {
				t.Fatalf("record 映射错误: %+v", opts)
			}
		case "replay":
			if opts.Mode != feishumock.ModeReplay || opts.ReplayDir != "dir" {
				t.Fatalf("replay 映射错误: %+v", opts)
			}
		case "passthrough":
			if opts.Mode != feishumock.ModePassthrough {
				t.Fatalf("passthrough 映射错误: %+v", opts)
			}
		}
	}
}

// run() 启动后必须保持监听（此前 Start+ServeUntil 双启动导致启动即退出的
// 缺陷，AC-2 生产验收发现）：Profile 落盘后控制面端口必须可连通。
func TestRunKeepsServing(t *testing.T) {
	stateDir := t.TempDir()
	done := make(chan int, 1)
	go func() { done <- run([]string{"--state-dir", stateDir}, &bytes.Buffer{}, &bytes.Buffer{}) }()
	profilePath := filepath.Join(stateDir, "server-profile.json")
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(profilePath); err == nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	var profile struct {
		NativeHTTPS string `json:"native_https"`
	}
	body, err := os.ReadFile(profilePath)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(body, &profile); err != nil {
		t.Fatal(err)
	}
	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		conn, err := net.DialTimeout("tcp", profile.NativeHTTPS, time.Second)
		if err == nil {
			_ = conn.Close()
			return // 监听保持，缺陷已修复
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("启动后原生入口不可连通：Mock 进程提前退出")
}
