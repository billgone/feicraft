package feishumock

// 脱敏导出（迭代 021 M4）：把原始 capture.fcap 导出为可回放、可评审的
// cassette：凭据类值（cookie/X-Flow-Key）与 WS sid 稳定令牌化；消息类正文
// 默认保留（回放保真需要），RedactContent=true 时替换为占位。导出报告按
// 类别显式计数，未脱敏的内容在 Retained 中列明——禁止把未脱敏数据标成
// "已脱敏"（AGENTS.md #19）。

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// SanitizeOptions 控制脱敏导出行为。
type SanitizeOptions struct {
	// RedactContent 把消息类命令（cmd 5/6/27/41/134/6000）的正文 blob 替换
	// 为占位说明；HTTP JSON 正文（登录面）不含消息正文，保持原样。
	RedactContent bool
}

// SanitizeReport 汇总导出结果。
type SanitizeReport struct {
	Events      int64             `json:"events"`
	Blobs       int               `json:"blobs"`
	Redacted    map[string]int    `json:"redacted"`
	Retained    []string          `json:"retained"`
	ContentRefs int               `json:"content_redacted_refs"`
}

// messageLikeCommands 是正文含消息内容的命令集合（内容脱敏对象）。
var messageLikeCommands = map[int32]bool{5: true, 6: true, 27: true, 41: true, 134: true, 6000: true}

// sanitizeHeaderValue 令牌化凭据头值。
func sanitizeHeaderValue(name, value string) (string, bool) {
	lower := strings.ToLower(name)
	switch {
	case strings.Contains(lower, "set-cookie"), strings.Contains(lower, "x-flow-key"),
		strings.Contains(lower, "authorization"):
		sum := sha256.Sum256([]byte(value))
		return "redacted-" + hex.EncodeToString(sum[:])[:12], true
	}
	return value, false
}

// sanitizeBlobCopy 复制 blob（按需内容替换），返回脱敏引用名。
func sanitizeBlobCopy(srcDir, dstDir, ref string, contentRedact bool, report *SanitizeReport) (string, error) {
	if ref == "" {
		return "", nil
	}
	data, err := os.ReadFile(filepath.Join(srcDir, filepath.FromSlash(ref)))
	if err != nil {
		return "", fmt.Errorf("feishumock: 读原始 blob 失败: %w", err)
	}
	if contentRedact {
		sum := sha256.Sum256(data)
		data = []byte(fmt.Sprintf("feishumock-redacted-content original_sha=%s", hex.EncodeToString(sum[:])[:16]))
		report.ContentRefs++
	}
	sum := sha256.Sum256(data)
	name := hex.EncodeToString(sum[:])
	target := filepath.Join(dstDir, "blobs", name)
	if _, err := os.Stat(target); err != nil {
		if err := os.WriteFile(target, data, 0o600); err != nil {
			return "", err
		}
		report.Blobs++
	}
	return "blobs/" + name, nil
}

// ExportSanitizedCassette 从 srcDir（原始 fcap）导出脱敏 cassette 到 dstDir。
func ExportSanitizedCassette(srcDir, dstDir string, opts SanitizeOptions) (*SanitizeReport, error) {
	if srcDir == "" || dstDir == "" {
		return nil, fmt.Errorf("feishumock: 录制/导出目录为空")
	}
	if err := os.MkdirAll(filepath.Join(dstDir, "blobs"), 0o700); err != nil {
		return nil, fmt.Errorf("feishumock: 创建导出目录失败: %w", err)
	}
	src, err := os.Open(filepath.Join(srcDir, "events.jsonl"))
	if err != nil {
		return nil, fmt.Errorf("feishumock: 打开原始录制失败: %w", err)
	}
	defer src.Close()

	report := &SanitizeReport{Redacted: map[string]int{}}
	out, err := os.OpenFile(filepath.Join(dstDir, "events.jsonl"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return nil, err
	}
	defer out.Close()

	scanner := bufio.NewScanner(src)
	scanner.Buffer(make([]byte, 64<<10), 4<<20)
	for scanner.Scan() {
		var line map[string]json.RawMessage
		if err := json.Unmarshal(scanner.Bytes(), &line); err != nil {
			return nil, fmt.Errorf("feishumock: 原始事件损坏: %w", err)
		}
		switch string(line["kind"]) {
		case `"http"`:
			if err := sanitizeHTTPEvent(line, srcDir, dstDir, report, opts); err != nil {
				return nil, err
			}
		case `"ws"`:
			if err := sanitizeWSEvent(line, srcDir, dstDir, report, opts); err != nil {
				return nil, err
			}
		}
		report.Events++
		encoded, err := json.Marshal(line)
		if err != nil {
			return nil, err
		}
		if _, err := out.Write(append(encoded, '\n')); err != nil {
			return nil, err
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}

	manifest := CaptureManifest{Version: CaptureFormatVersion, Mode: ModeReplay, Events: report.Events}
	body, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(dstDir, "manifest.json"), body, 0o600); err != nil {
		return nil, err
	}
	report.Redacted["set_cookie"] = report.Redacted["set-cookie"]
	delete(report.Redacted, "set-cookie")
	report.Retained = append(report.Retained, "HTTP/WS 响应正文（RedactContent=false 时保留以保回放保真）")
	if opts.RedactContent {
		report.Retained = []string{"消息类正文已替换为占位；登录面 JSON 正文保留（不含消息内容）"}
	}
	sort.Strings(report.Retained)
	return report, nil
}

// sanitizeHTTPEvent 原地脱敏一条 HTTP 事件。
func sanitizeHTTPEvent(line map[string]json.RawMessage, srcDir, dstDir string, report *SanitizeReport, opts SanitizeOptions) error {
	var event HTTPEvent
	if err := json.Unmarshal(line["http"], &event); err != nil {
		return err
	}
	// 响应头凭据令牌化。
	if len(event.RespHeaders) > 0 {
		cleaned := map[string][]any{}
		for name, values := range event.RespHeaders {
			for _, raw := range values {
				text, _ := raw.(string)
				if replaced, redacted := sanitizeHeaderValue(name, text); redacted {
					cleaned[name] = append(cleaned[name], replaced)
					key := strings.ToLower(name)
					report.Redacted[key]++
				} else {
					cleaned[name] = append(cleaned[name], raw)
				}
			}
		}
		event.RespHeaders = cleaned
	}
	command, _ := strconv.Atoi(event.Command)
	contentRedact := opts.RedactContent && messageLikeCommands[int32(command)]
	if ref, err := sanitizeBlobCopy(srcDir, dstDir, event.ReqBodyRef, contentRedact, report); err != nil {
		return err
	} else {
		event.ReqBodyRef = ref
		event.ReqBodySHA = "" // 脱敏后与原始哈希不同，置空避免误导
	}
	if ref, err := sanitizeBlobCopy(srcDir, dstDir, event.RespBodyRef, contentRedact, report); err != nil {
		return err
	} else {
		event.RespBodyRef = ref
		event.RespBodySHA = ""
	}
	encoded, err := json.Marshal(event)
	if err != nil {
		return err
	}
	line["http"] = encoded
	return nil
}

// sanitizeWSEvent 原地脱敏一条 WS 事件。
func sanitizeWSEvent(line map[string]json.RawMessage, srcDir, dstDir string, report *SanitizeReport, opts SanitizeOptions) error {
	var event WSEvent
	if err := json.Unmarshal(line["ws"], &event); err != nil {
		return err
	}
	if event.SID != "" {
		sum := sha256.Sum256([]byte(event.SID))
		event.SID = "sid-redacted-" + hex.EncodeToString(sum[:])[:8]
		report.Redacted["ws_sid"]++
	}
	contentRedact := opts.RedactContent && messageLikeCommands[event.Command]
	ref, err := sanitizeBlobCopy(srcDir, dstDir, event.PayloadRef, contentRedact, report)
	if err != nil {
		return err
	}
	event.PayloadRef = ref
	event.PayloadSHA = ""
	encoded, err := json.Marshal(event)
	if err != nil {
		return err
	}
	line["ws"] = encoded
	return nil
}
