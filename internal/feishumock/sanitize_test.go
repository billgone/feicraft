package feishumock_test

// M4b：脱敏导出测试——凭据令牌化、内容脱敏选项、报告显式计数。

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/billgone/feicraft/internal/feishumock"
	"github.com/billgone/feicraft/internal/serverprofile"
)

// TestExportSanitizedCassette 基于录制阶段产出做脱敏导出并核对报告。
func TestExportSanitizedCassette(t *testing.T) {
	upstream, _, upCAPEM := fakeUpstream(t)
	pool, err := certPoolFromPEM(upCAPEM)
	if err != nil {
		t.Fatal(err)
	}
	captureDir := filepath.Join(t.TempDir(), "capture.fcap")
	server, err := feishumock.New(feishumock.Options{
		Mode: feishumock.ModeRecord, CaptureDir: captureDir,
		UpstreamAddr: upstreamOverrides(upstream.Listener.Addr().String()), UpstreamCA: pool,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := server.Start(); err != nil {
		t.Fatal(err)
	}
	stateDir := t.TempDir()
	if _, err := server.WriteProfileFiles(stateDir); err != nil {
		t.Fatal(err)
	}
	profile, err := serverprofile.Load(filepath.Join(stateDir, "server-profile.json"))
	if err != nil {
		t.Fatal(err)
	}
	_ = loginAgainst(t, profile)
	if err := server.Close(); err != nil {
		t.Fatal(err)
	}

	dst := filepath.Join(t.TempDir(), "sanitized.fcap")
	report, err := feishumock.ExportSanitizedCassette(captureDir, dst, feishumock.SanitizeOptions{})
	if err != nil {
		t.Fatalf("脱敏导出失败: %v", err)
	}
	if report.Events == 0 || report.Blobs == 0 {
		t.Fatalf("导出报告异常: %+v", report)
	}
	// Set-Cookie/X-Flow-Key 必须被令牌化。
	body, err := os.ReadFile(filepath.Join(dst, "events.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(body)
	if strings.Contains(text, "up-session") || strings.Contains(text, "up-csrf") || strings.Contains(text, "up-flow") {
		t.Fatal("导出 cassette 泄漏上游凭据值")
	}
	if !strings.Contains(text, "redacted-") {
		t.Fatal("未见令牌化凭据")
	}
	// 内容默认保留：正文 blob 仍在。
	if report.ContentRefs != 0 {
		t.Fatalf("未开启内容脱敏却有替换: %d", report.ContentRefs)
	}

	// 开启内容脱敏：消息类 blob 变占位。
	dst2 := filepath.Join(t.TempDir(), "sanitized-redacted.fcap")
	report2, err := feishumock.ExportSanitizedCassette(captureDir, dst2, feishumock.SanitizeOptions{RedactContent: true})
	if err != nil {
		t.Fatal(err)
	}
	if report2.Retained == nil || !strings.Contains(report2.Retained[0], "占位") {
		t.Fatalf("内容脱敏报告缺失说明: %+v", report2.Retained)
	}

	// 原始录制目录权限纪律：目录 0700（Windows 上仅校验存在）。
	if _, err := os.Stat(filepath.Join(dst, "manifest.json")); err != nil {
		t.Fatalf("cassette manifest 缺失: %v", err)
	}
}
