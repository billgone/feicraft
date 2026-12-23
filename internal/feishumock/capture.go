package feishumock

// fcap 录制格式（迭代 021 M4）：
//   capture.fcap/manifest.json   — 区域、格式版本、来源模式、时间范围
//   capture.fcap/events.jsonl    — HTTP/WS 事件流（含 blob 引用）
//   capture.fcap/blobs/<sha256>  — 请求/响应/帧正文，流式落盘
//
// 纪律：原始录制只写调用方显式选择的本机目录（0700/0600），不入库；
// journal 与日志不落 cookie/ticket/query（testing.md §9）。回放匹配使用
// 协议感知归一化：Packet 清 sid/cid 后重编码再哈希，query 不参与匹配。

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/qiangyt/FeiCraft/internal/proto"
)

// CaptureFormatVersion 是 fcap 格式版本。
const CaptureFormatVersion = 1

// CaptureManifest 是 capture.fcap/manifest.json。
type CaptureManifest struct {
	Version   int       `json:"version"`
	Mode      Mode      `json:"mode"`
	CreatedAt time.Time `json:"created_at"`
	Events    int64     `json:"events"`
	// RegionHosts 记录录制期间出现过的官方主机（诊断用，不含凭据）。
	RegionHosts []string `json:"region_hosts,omitempty"`
}

// HTTPEvent 是一次 HTTP 交换的事件记录。
type HTTPEvent struct {
	Seq          int64            `json:"seq"`
	Time         time.Time        `json:"time"`
	Method       string           `json:"method"`
	Host         string           `json:"host"`
	Path         string           `json:"path"`
	Command      string           `json:"command,omitempty"`
	Status       int              `json:"status"`
	ReqHeaders   map[string]any   `json:"req_headers,omitempty"`
	RespHeaders  map[string][]any `json:"resp_headers,omitempty"`
	ReqBodyRef   string           `json:"req_body_ref,omitempty"`
	ReqBodySHA   string           `json:"req_body_sha,omitempty"`
	RespBodyRef  string           `json:"resp_body_ref,omitempty"`
	RespBodySHA  string           `json:"resp_body_sha,omitempty"`
	DurationMS   int64            `json:"duration_ms"`
	Error        string           `json:"error,omitempty"`
	// MatchKey 是回放匹配键（协议感知归一化后的摘要）。
	MatchKey     string           `json:"match_key,omitempty"`
}

// recordedResponseHeaders 提取需要回放的响应头。
func recordedResponseHeaders(header http.Header) map[string][]any {
	out := map[string][]any{}
	for _, name := range []string{"Content-Type", "Set-Cookie", "X-Flow-Key", "Location"} {
		values := header.Values(name)
		if len(values) == 0 {
			continue
		}
		list := make([]any, 0, len(values))
		for _, v := range values {
			list = append(list, v)
		}
		out[name] = list
	}
	return out
}

// WSEvent 是一帧 WS 通信的事件记录。
type WSEvent struct {
	Seq         int64     `json:"seq"`
	Time        time.Time `json:"time"`
	Dir         string    `json:"dir"` // out=服务端→客户端，in=客户端→服务端
	Host        string    `json:"host"`
	Encoding    string    `json:"encoding,omitempty"`
	PayloadType string    `json:"payload_type,omitempty"`
	Command     int32     `json:"command,omitempty"`
	SID         string    `json:"sid,omitempty"`
	PayloadRef  string    `json:"payload_ref,omitempty"`
	PayloadSHA  string    `json:"payload_sha,omitempty"`
	Bytes       int       `json:"bytes"`
}

// recorder 写一个 capture.fcap 目录；并发安全。
type recorder struct {
	mu      sync.Mutex
	dir     string
	events  *os.File
	seq     int64
	hosts   map[string]bool
	closed  bool
}

func openRecorder(dir string) (*recorder, error) {
	if dir == "" {
		return nil, fmt.Errorf("feishumock: 录制目录为空")
	}
	if err := os.MkdirAll(filepath.Join(dir, "blobs"), 0o700); err != nil {
		return nil, fmt.Errorf("feishumock: 创建录制目录失败: %w", err)
	}
	events, err := os.OpenFile(filepath.Join(dir, "events.jsonl"),
		os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return nil, fmt.Errorf("feishumock: 打开 events.jsonl 失败: %w", err)
	}
	return &recorder{dir: dir, events: events, hosts: map[string]bool{}}, nil
}

// writeBlob 落盘正文并返回 sha256 引用名。
func (r *recorder) writeBlob(data []byte) (string, string) {
	sum := sha256.Sum256(data)
	name := hex.EncodeToString(sum[:])
	path := filepath.Join(r.dir, "blobs", name)
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, err := os.Stat(path); err != nil {
		if err := os.WriteFile(path, data, 0o600); err != nil {
			return "", ""
		}
	}
	return "blobs/" + name, hex.EncodeToString(sum[:])
}

// RecordHTTP 记录一次 HTTP 交换。
func (r *recorder) RecordHTTP(e *HTTPEvent, reqBody, respBody []byte) {
	if r == nil {
		return
	}
	if reqBody != nil {
		e.ReqBodyRef, e.ReqBodySHA = r.writeBlob(reqBody)
	}
	if respBody != nil {
		e.RespBodyRef, e.RespBodySHA = r.writeBlob(respBody)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return
	}
	r.seq++
	e.Seq = r.seq
	e.Time = time.Now()
	r.hosts[e.Host] = true
	line, err := json.Marshal(map[string]any{"kind": "http", "http": e})
	if err == nil {
		_, _ = r.events.Write(append(line, '\n'))
	}
}

// RecordWS 记录一帧 WS 通信。
func (r *recorder) RecordWS(e *WSEvent, payload []byte) {
	if r == nil {
		return
	}
	if payload != nil {
		e.PayloadRef, e.PayloadSHA = r.writeBlob(payload)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return
	}
	r.seq++
	e.Seq = r.seq
	e.Time = time.Now()
	r.hosts[e.Host] = true
	line, err := json.Marshal(map[string]any{"kind": "ws", "ws": e})
	if err == nil {
		_, _ = r.events.Write(append(line, '\n'))
	}
}

// Close 落盘 manifest 并关闭事件文件。
func (r *recorder) Close(mode Mode) error {
	if r == nil {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return nil
	}
	r.closed = true
	_ = r.events.Close()
	hosts := make([]string, 0, len(r.hosts))
	for h := range r.hosts {
		hosts = append(hosts, h)
	}
	manifest := CaptureManifest{
		Version: CaptureFormatVersion, Mode: mode,
		CreatedAt: time.Now(), Events: r.seq, RegionHosts: hosts,
	}
	body, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(r.dir, "manifest.json"), body, 0o600)
}

// normalizedPacketBody 对 protobuf 网关请求做协议感知归一化：解析 Packet，
// 清除 sid/cid（易变关联值），重编码后返回字节；非 Packet 原样返回。
func normalizedPacketBody(body []byte, contentType string) ([]byte, bool) {
	if !isProtobufBody(contentType) {
		return body, false
	}
	packet, err := proto.ParsePacket(body)
	if err != nil {
		return body, false
	}
	packet.SID = ""
	packet.CID = ""
	out, err := proto.MarshalPacketE(packet)
	if err != nil {
		return body, false
	}
	return out, true
}

func isProtobufBody(contentType string) bool {
	return contentType != "" && contentType != "application/json"
}

// httpMatchKey 计算回放匹配键：method|host|path|command|normalized-body-sha。
func httpMatchKey(method, host, path, command string, body []byte, contentType string) string {
	norm, _ := normalizedPacketBody(body, contentType)
	sum := sha256.Sum256(norm)
	return method + "|" + host + "|" + path + "|" + command + "|" + hex.EncodeToString(sum[:])
}
