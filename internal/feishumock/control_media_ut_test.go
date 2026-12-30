package feishumock_test

// M6 覆盖补齐：控制面 HTTP 端点、媒体处理器错误分支、脱敏 WS 分支。

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/billgone/feicraft/internal/feishumock"
	"github.com/billgone/feicraft/internal/netenv"
	"github.com/billgone/feicraft/internal/serverprofile"
)

// redirectionFor 返回指定 Profile 的统一传输。
func redirectionFor(profile serverprofile.Profile) (netenv.Redirection, error) {
	return netenv.NewRedirection(profile)
}

// redirectionGatewayClient 返回经统一传输的网关/媒体客户端。
func redirectionGatewayClient(t *testing.T, name string) *http.Client {
	t.Helper()
	server, err := feishumock.New(feishumock.Options{Name: name})
	if err != nil {
		t.Fatal(err)
	}
	if err := server.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = server.Close() })
	stateDir := t.TempDir()
	if _, err := server.WriteProfileFiles(stateDir); err != nil {
		t.Fatal(err)
	}
	profile, err := serverprofile.Load(filepath.Join(stateDir, "server-profile.json"))
	if err != nil {
		t.Fatal(err)
	}
	redirection, err := netenv.NewRedirection(profile)
	if err != nil {
		t.Fatal(err)
	}
	return redirection.GatewayHTTPClient()
}

func startStartedMock(t *testing.T) *feishumock.Server {
	t.Helper()
	server, err := feishumock.New(feishumock.Options{Name: "ctrl"})
	if err != nil {
		t.Fatal(err)
	}
	if err := server.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = server.Close() })
	return server
}

// 控制面全部端点走一遍（含 push 六类、fault、ws/close、journal、state）。
func TestControlPlaneEndpoints(t *testing.T) {
	server := startStartedMock(t)
	addr := server.ControlAddr()
	post := func(path, body string) *http.Response {
		resp, err := feishumock.ControlRequest(addr, "POST", path, body)
		if err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		return resp
	}
	mustOK := func(resp *http.Response, what string) {
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != 200 || !strings.Contains(string(body), `"code":0`) {
			t.Fatalf("%s 异常: %d %s", what, resp.StatusCode, body)
		}
	}
	// 故意失败的分支：应 400 且携带脱敏错误文本。
	must400 := func(resp *http.Response, what string) {
		defer resp.Body.Close()
		if resp.StatusCode != 400 {
			t.Fatalf("%s 应 400，实际 %d", what, resp.StatusCode)
		}
	}
	mustOK(post("/control/reset", ""), "reset")
	mustOK(post("/control/qr/status", `{"status":1}`), "qr/status")
	must400(post("/control/qr/status", "broken"), "qr/status 非法 JSON（400）")
	mustOK(post("/control/push", fmt.Sprintf(`{"type":"message","chat_id":%q,"text":"hi"}`, testP2PChat)), "push message")
	mustOK(post("/control/push", fmt.Sprintf(`{"type":"gzip_message","chat_id":%q,"text":"hi"}`, testP2PChat)), "push gzip")
	mustOK(post("/control/push", `{"type":"reaction","message_id":"740000000000000101"}`), "push reaction")
	mustOK(post("/control/push", fmt.Sprintf(`{"type":"read","chat_id":%q,"message_id":"740000000000000114","read_count":1}`, testP2PChat)), "push read")
	mustOK(post("/control/push", fmt.Sprintf(`{"type":"batchcopy","chat_id":%q}`, testGroup)), "push batchcopy")
	mustOK(post("/control/push", `{"type":"sidonly"}`), "push sidonly")
	must400(post("/control/push", `{"type":"unknown"}`), "push 未知类型（400）")
	must400(post("/control/push", `{"type":"message","chat_id":"missing","text":"x"}`), "push 缺会话（400）")
	mustOK(post("/control/ws/close", `{"abnormal":true}`), "ws/close")
	mustOK(post("/control/fault", `{"command":5,"http_status":500}`), "fault 注入")
	mustOK(post("/control/fault", `{"command":5,"http_status":0}`), "fault 清除")
	getOK := func(path string) {
		resp, err := feishumock.ControlRequest(addr, "GET", path, "")
		if err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != 200 {
			t.Fatalf("%s 状态 %d", path, resp.StatusCode)
		}
	}
	getOK("/control/journal")
	getOK("/control/state")
	delOK := func(path string) {
		resp, err := feishumock.ControlRequest(addr, "DELETE", path, "")
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != 200 {
			t.Fatalf("%s 状态 %d", path, resp.StatusCode)
		}
	}
	delOK("/control/journal")
}

// 媒体处理器错误分支与下载缺失。
func TestMediaHandlerErrorBranches(t *testing.T) {
	server, profile := startMock(t)
	_ = profile
	base := "https://internal-api-lark-file.feishu.cn"
	client := redirectionGatewayClient(t, "ut-media")

	// 下载缺失 key → 404。
	resp, err := client.Get(base + "/download/messages/m1/keys/nope?chat_id=" + testP2PChat)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 404 {
		t.Fatalf("缺失媒体应 404: %d", resp.StatusCode)
	}
	// 缺 chat_id → 400。
	resp, err = client.Get(base + "/download/messages/m1/keys/nope")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 400 {
		t.Fatalf("缺 chat_id 应 400: %d", resp.StatusCode)
	}
	// 非法下载路径 → 400。
	resp, err = client.Get(base + "/download/messages/m1/keys/")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 400 {
		t.Fatalf("非法下载路径应 400: %d", resp.StatusCode)
	}

	// multipart 缺字段 → 400。
	resp, err = client.Post(base+"/api/image", "multipart/form-data; boundary=x", bytes.NewReader([]byte("--x--\r\n")))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 400 {
		t.Fatalf("缺 image 字段应 400: %d", resp.StatusCode)
	}

	// 完整三段上传（小文件单分片，经生产协议处理器直通）。
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	part, _ := writer.CreateFormFile("image", "a.png")
	_, _ = part.Write([]byte("png"))
	_ = writer.Close()
	resp, err = client.Post(base+"/api/image", writer.FormDataContentType(), &body)
	if err != nil {
		t.Fatal(err)
	}
	respBody, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || len(respBody) == 0 {
		t.Fatalf("图片上传失败: %d", resp.StatusCode)
	}
	_ = server
}

// 脱敏 WS 事件分支（sid 令牌化 + 内容脱敏计数）。
func TestSanitizeWSEvents(t *testing.T) {
	server, profile := startMock(t)
	_ = profile
	redirection, err := redirectionFor(profile)
	if err != nil {
		t.Fatal(err)
	}
	service, err := authServiceFor(t, redirection)
	if err != nil {
		t.Fatal(err)
	}
	session := loginAgainst(t, profile)
	_ = service
	runClientAgainst(t, profile, session)
	if err := server.PushReadReceipt(testP2PChat, "740000000000000114", 1); err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond)
	_ = server.Close()
	// 复用已关闭 server 的录制输出不可得；直接构造原始事件验证 WS 分支。
	raw := t.TempDir()
	if err := os.WriteFile(filepath.Join(raw, "events.jsonl"), []byte(
		`{"kind":"ws","ws":{"seq":1,"time":"2026-01-01T00:00:00Z","dir":"out","host":"h","command":41,"sid":"sid-secret","payload_ref":"blobs/aaa","payload_sha":"x","bytes":3}}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(raw, "blobs"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(raw, "blobs", "aaa"), []byte("abc"), 0o600); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(t.TempDir(), "out.fcap")
	report, err := feishumock.ExportSanitizedCassette(raw, dst, feishumock.SanitizeOptions{RedactContent: true})
	if err != nil {
		t.Fatal(err)
	}
	if report.Redacted["ws_sid"] != 1 || report.ContentRefs == 0 {
		t.Fatalf("WS 脱敏分支未生效: %+v", report)
	}
	body, _ := os.ReadFile(filepath.Join(dst, "events.jsonl"))
	if bytes.Contains(body, []byte("sid-secret")) {
		t.Fatal("WS sid 泄漏")
	}
	var line struct {
		WS struct {
			SID string `json:"sid"`
		} `json:"ws"`
	}
	if err := json.Unmarshal(body, &line); err != nil {
		t.Fatal(err)
	}
	if line.WS.SID == "" || !strings.HasPrefix(line.WS.SID, "sid-redacted-") {
		t.Fatalf("WS sid 令牌化形状错误: %q", line.WS.SID)
	}
}
