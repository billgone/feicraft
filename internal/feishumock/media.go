package feishumock

// 媒体面（M3c）：文件主机（internal-api-lark-file.*）的上传/下载与头像 CDN。
// 上传三段式（/api/image、/upload/create|part|complete）与生产 media.go 的
// 协议一致；下载按 key 返回上传时的字节；头像按通配 CDN 主机返回 PNG。

import (
	"fmt"
	"hash/crc32"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"

	pbpan "github.com/qiangyt/FeiCraft/internal/pb/pan/pan"
	goproto "google.golang.org/protobuf/proto"
)

const uploadPartSize = 4 << 20

type mediaState struct {
	mu    sync.Mutex
	blobs map[string][]byte // key → 字节
	seq   int64
	// uploadParts: upload_id → 已收分片（part_id → 字节），complete 校验用
	uploadParts map[string]map[uint32][]byte
}

func newMediaState() *mediaState {
	return &mediaState{blobs: map[string][]byte{}, uploadParts: map[string]map[uint32][]byte{}}
}

func (m *mediaState) reset() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.blobs = map[string][]byte{}
	m.uploadParts = map[string]map[uint32][]byte{}
}

func (s *Server) installMediaRoutes() {
	for _, domain := range []string{"feishu.cn", "larksuite.com"} {
		s.route.add("internal-api-lark-file."+domain, "/api/image", http.MethodPost, s.handleUploadImage)
		s.route.add("internal-api-lark-file."+domain, "/upload/create", http.MethodPost, s.handleUploadCreate)
		s.route.add("internal-api-lark-file."+domain, "/upload/part", http.MethodPost, s.handleUploadPart)
		s.route.add("internal-api-lark-file."+domain, "/upload/complete", http.MethodPost, s.handleUploadComplete)
		// 下载路径含消息 ID/key 段，前缀匹配。
		s.route.addPrefix("internal-api-lark-file."+domain, "/download/messages/", http.MethodGet, s.handleMediaDownload)
	}
	// 头像 CDN：任意 *.feishucdn.com / *.larksuitecdn.com 主机，任意路径。
	s.route.addPrefix(".feishucdn.com", "/", "", s.handleAvatar)
	s.route.addPrefix(".larksuitecdn.com", "/", "", s.handleAvatar)
}

// handleUploadImage 处理 POST /api/image（multipart 字段 image）。
func (s *Server) handleUploadImage(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseMultipartForm(uploadPartSize); err != nil {
		http.Error(w, "feishumock: 非法 multipart", http.StatusBadRequest)
		return
	}
	file, _, err := r.FormFile("image")
	if err != nil {
		http.Error(w, "feishumock: 缺少 image 字段", http.StatusBadRequest)
		return
	}
	defer file.Close()
	data, err := io.ReadAll(file)
	if err != nil || len(data) == 0 {
		http.Error(w, "feishumock: 图片为空", http.StatusBadRequest)
		return
	}
	key := s.storeMedia(data)
	w.Header().Set("Content-Type", "application/x-protobuf")
	body, _ := goproto.Marshal(&pbpan.PutFileResponse{Key: goproto.String(key)})
	_, _ = w.Write(body)
}

// handleUploadCreate 处理 POST /upload/create。
func (s *Server) handleUploadCreate(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		http.Error(w, "feishumock: 读取失败", http.StatusBadRequest)
		return
	}
	var request pbpan.CreateFileUploadRequest
	if err := goproto.Unmarshal(body, &request); err != nil || request.GetFileSize() <= 0 {
		http.Error(w, "feishumock: 非法 CreateFileUploadRequest", http.StatusBadRequest)
		return
	}
	uploadID := s.nextMediaKey("upload")
	s.state.media.mu.Lock()
	s.state.media.uploadParts[uploadID] = map[uint32][]byte{}
	s.state.media.mu.Unlock()
	w.Header().Set("Content-Type", "application/x-protobuf")
	resp, _ := goproto.Marshal(&pbpan.CreateFileUploadResponse{UploadId: goproto.String(uploadID)})
	_, _ = w.Write(resp)
}

// handleUploadPart 处理 POST /upload/part?upload_id=&part_id=。
func (s *Server) handleUploadPart(w http.ResponseWriter, r *http.Request) {
	uploadID := r.URL.Query().Get("upload_id")
	partID, _ := strconv.Atoi(r.URL.Query().Get("part_id"))
	if uploadID == "" || partID <= 0 {
		http.Error(w, "feishumock: 缺少 upload_id/part_id", http.StatusBadRequest)
		return
	}
	chunk, err := io.ReadAll(r.Body)
	if err != nil || len(chunk) == 0 {
		http.Error(w, "feishumock: 分片为空", http.StatusBadRequest)
		return
	}
	s.state.media.mu.Lock()
	parts, ok := s.state.media.uploadParts[uploadID]
	if !ok {
		s.state.media.mu.Unlock()
		http.Error(w, "feishumock: upload_id 不存在", http.StatusBadRequest)
		return
	}
	parts[uint32(partID)] = chunk
	s.state.media.mu.Unlock()
	w.Header().Set("Content-Type", "application/x-protobuf")
	resp, _ := goproto.Marshal(&pbpan.UploadFilePartResponse{
		PartId: goproto.Uint32(uint32(partID)),
		Crc32:  goproto.Uint32(crc32.ChecksumIEEE(chunk)),
	})
	_, _ = w.Write(resp)
}

// handleUploadComplete 处理 POST /upload/complete：按分片 CRC 拼装落库。
func (s *Server) handleUploadComplete(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		http.Error(w, "feishumock: 读取失败", http.StatusBadRequest)
		return
	}
	var request pbpan.CompleteFileUploadRequest
	if err := goproto.Unmarshal(body, &request); err != nil || request.GetUploadId() == "" {
		http.Error(w, "feishumock: 非法 CompleteFileUploadRequest", http.StatusBadRequest)
		return
	}
	uploadID := request.GetUploadId()
	s.state.media.mu.Lock()
	parts, ok := s.state.media.uploadParts[uploadID]
	if !ok {
		s.state.media.mu.Unlock()
		http.Error(w, "feishumock: upload_id 不存在", http.StatusBadRequest)
		return
	}
	var assembled []byte
	for partID := 1; ; partID++ {
		wantCRC, declared := request.GetPartToCrc32()[uint32(partID)]
		chunk, stored := parts[uint32(partID)]
		if !declared && !stored {
			break
		}
		if !declared || !stored || crc32.ChecksumIEEE(chunk) != wantCRC {
			s.state.media.mu.Unlock()
			http.Error(w, fmt.Sprintf("feishumock: 分片 %d CRC 校验失败", partID), http.StatusBadRequest)
			return
		}
		assembled = append(assembled, chunk...)
	}
	delete(s.state.media.uploadParts, uploadID)
	s.state.media.blobs[uploadID] = assembled
	s.state.media.mu.Unlock()

	w.Header().Set("Content-Type", "application/x-protobuf")
	resp, _ := goproto.Marshal(&pbpan.CompleteFileUploadResponse{
		Code:        pbpan.CompleteFileUploadResponse_SUCCESS.Enum(),
		CryptoToken: goproto.String("mock-crypto-" + uploadID),
	})
	_, _ = w.Write(resp)
}

// handleMediaDownload 处理 GET /download/messages/{msgID}/keys/{key}?chat_id=。
func (s *Server) handleMediaDownload(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/download/messages/")
	seg := strings.SplitN(rest, "/keys/", 2)
	if len(seg) != 2 || seg[0] == "" || seg[1] == "" {
		http.Error(w, "feishumock: 非法下载路径", http.StatusBadRequest)
		return
	}
	key := seg[1]
	if r.URL.Query().Get("chat_id") == "" {
		http.Error(w, "feishumock: 缺少 chat_id", http.StatusBadRequest)
		return
	}
	s.state.media.mu.Lock()
	data, ok := s.state.media.blobs[key]
	s.state.media.mu.Unlock()
	if !ok {
		http.Error(w, "feishumock: 媒体不存在", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	_, _ = w.Write(data)
}

// handleAvatar 返回一张确定性 1x1 PNG（头像字节，任意 CDN 主机/路径）。
func (s *Server) handleAvatar(w http.ResponseWriter, r *http.Request) {
	// 透明 1x1 PNG。
	const png = "\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01\x00\x00\x00\x01\x08\x06\x00\x00\x00\x1f\x15\xc4\x89\x00\x00\x00\nIDATx\x9cc\x00\x01\x00\x00\x05\x00\x01\r\n-\xb4\x00\x00\x00\x00IEND\xaeB`\x82"
	w.Header().Set("Content-Type", "image/png")
	_, _ = w.Write([]byte(png))
}

// storeMedia 落库并返回 key（图片 key 前缀 v2_ 与官方形态一致）。
func (s *Server) storeMedia(data []byte) string {
	key := s.nextMediaKey("v2_")
	s.state.media.mu.Lock()
	s.state.media.blobs[key] = append([]byte(nil), data...)
	s.state.media.mu.Unlock()
	return key
}

func (s *Server) nextMediaKey(prefix string) string {
	s.state.media.mu.Lock()
	defer s.state.media.mu.Unlock()
	s.state.media.seq++
	return fmt.Sprintf("%smock%08d", prefix, s.state.media.seq)
}

// StoreMediaBytes 控制面辅助：预置一个可下载媒体。
func (s *Server) StoreMediaBytes(data []byte) string { return s.storeMedia(data) }

