// Package media 提供受限、可取消的媒体下载与应用缓存，不执行远端内容。
package media

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/billgone/feicraft/internal/feishu"
)

var (
	ErrInvalidMetadata  = errors.New("媒体元数据无效")
	ErrUnsupportedMedia = errors.New("暂不支持该媒体预览")
	ErrTooLarge         = errors.New("媒体文件超过大小上限")
	ErrNotFound         = errors.New("媒体缓存不存在")
)

const (
	defaultMaxBytes        int64 = 512 * 1024 * 1024
	defaultMaxFileBytes    int64 = 100 * 1024 * 1024
	maxConcurrentDownloads       = 4
)

// downloadSlots 是进程级实际下载边界；缓存命中与 flight follower 不获取槽位。
var downloadSlots = make(chan struct{}, maxConcurrentDownloads)

// Downloader 是飞书媒体下载边界；测试可替换为假实现。
type Downloader interface {
	DownloadMedia(context.Context, *feishu.MediaMetadata, int64) (*feishu.MediaDownload, error)
}

// Config 限定缓存位置、账号分区与容量。Now 用于确定性 LRU 测试。
type Config struct {
	Dir          string
	AccountID    string
	MaxBytes     int64
	MaxFileBytes int64
	Now          func() time.Time
}

// Entry 是缓存或保存后的本地文件信息。
type Entry struct {
	Path     string
	FileName string
	Size     int64
}

// Stats 是当前缓存容量快照。
type Stats struct {
	Files int
	Bytes int64
}

type cacheRecord struct {
	FileName string    `json:"file_name"`
	Size     int64     `json:"size"`
	SHA256   string    `json:"sha256"`
	Accessed time.Time `json:"accessed"`
}

type downloadFlight struct {
	done  chan struct{}
	once  sync.Once
	entry Entry
	err   error
}

func (f *downloadFlight) finish(entry Entry, err error) {
	f.once.Do(func() {
		f.entry = entry
		f.err = err
		close(f.done)
	})
}

// Service 按账号和完整消息身份隔离缓存；磁盘操作由 mu 串行化，flight 表由
// flightMu 独立保护，网络与等待均不持锁。
type Service struct {
	mu       sync.Mutex
	dir      string
	account  string
	maxBytes int64
	maxFile  int64
	now      func() time.Time
	download Downloader

	flightMu sync.Mutex
	flights  map[string]*downloadFlight
}

// New 创建应用自有缓存目录，拒绝无下载器和无效容量配置。
func New(config Config, downloader Downloader) (*Service, error) {
	if downloader == nil {
		return nil, errors.New("媒体下载器不能为空")
	}
	if config.MaxBytes <= 0 {
		config.MaxBytes = defaultMaxBytes
	}
	if config.MaxFileBytes <= 0 {
		config.MaxFileBytes = defaultMaxFileBytes
	}
	if config.MaxFileBytes > config.MaxBytes || config.MaxFileBytes > 100*1024*1024 {
		return nil, errors.New("媒体单文件上限无效")
	}
	if config.Dir == "" {
		base, err := os.UserCacheDir()
		if err != nil {
			return nil, fmt.Errorf("获取应用缓存目录失败: %w", err)
		}
		config.Dir = filepath.Join(base, "FeiCraft", "media")
	}
	if config.Now == nil {
		config.Now = time.Now
	}
	service := &Service{dir: config.Dir, account: config.AccountID, maxBytes: config.MaxBytes, maxFile: config.MaxFileBytes, now: config.Now, download: downloader, flights: make(map[string]*downloadFlight)}
	for _, name := range []string{"objects", "tmp"} {
		if err := os.MkdirAll(filepath.Join(service.dir, name), 0700); err != nil {
			return nil, fmt.Errorf("创建媒体缓存目录失败: %w", err)
		}
	}
	if err := service.removeTemps(); err != nil {
		return nil, err
	}
	return service, nil
}

// Metadata 从结构化消息构造下载元数据；卡片和音视频只保留占位语义。
func Metadata(messageID, chatID string, kind, key, name, mime string, size int64) (*feishu.MediaMetadata, error) {
	metadata := &feishu.MediaMetadata{MessageID: messageID, ChatID: chatID, Kind: kind, Key: key, FileName: name, MIME: mime, Size: size}
	if err := validateMetadata(metadata); err != nil {
		return nil, err
	}
	return metadata, nil
}

// PreviewImageMetadata 构造链接预览缩略图下载元数据（Kind=preview_image）：
// key 为 preview_id（缓存隔离键），SourceURL 与解密参数来自服务端预览
// 实体 DOC_IMAGE 组件；地址与长度由下载层再次校验。
func PreviewImageMetadata(messageID, chatID, key, sourceURL, decryptKey string, cipherType int32, nonce string) (*feishu.MediaMetadata, error) {
	metadata := &feishu.MediaMetadata{
		MessageID: messageID, ChatID: chatID, Kind: "preview_image", Key: key,
		FileName: key, MIME: "image/*",
		SourceURL: sourceURL, DecryptKey: decryptKey, CipherType: cipherType, DecryptNonce: nonce,
	}
	if err := validateMetadata(metadata); err != nil {
		return nil, err
	}
	return metadata, nil
}

func validateMetadata(metadata *feishu.MediaMetadata) error {
	if metadata == nil || metadata.Kind != "image" && metadata.Kind != "file" && metadata.Kind != "preview_image" {
		return ErrUnsupportedMedia
	}
	if !safeSegment(metadata.MessageID) || !safeSegment(metadata.ChatID) || !safeSegment(metadata.Key) {
		return ErrInvalidMetadata
	}
	if metadata.Kind == "preview_image" {
		if strings.TrimSpace(metadata.SourceURL) == "" || strings.IndexFunc(metadata.SourceURL, unicode.IsControl) >= 0 {
			return ErrInvalidMetadata
		}
		if len(metadata.DecryptKey) > 512 || len(metadata.DecryptNonce) > 256 {
			return ErrInvalidMetadata
		}
		return nil
	}
	if metadata.Size < 0 {
		return ErrInvalidMetadata
	}
	return nil
}

func safeSegment(value string) bool {
	return value != "" && value != "." && value != ".." && !strings.ContainsAny(value, `/\`) && strings.IndexFunc(value, unicode.IsControl) < 0
}

// SafeFileName 去除服务端文件名中的路径和控制字符，并兼容 Windows 保留名。
func SafeFileName(name, kind, key string) string {
	name = strings.ReplaceAll(name, `\`, "/")
	if index := strings.LastIndex(name, "/"); index >= 0 {
		name = name[index+1:]
	}
	name = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, strings.TrimSpace(name))
	if name == "" || name == "." || name == ".." {
		name = key
		if kind == "image" {
			name += ".img"
		} else {
			name += ".bin"
		}
	}
	stem, extension := name, ""
	if index := strings.LastIndex(name, "."); index > 0 {
		stem, extension = name[:index], name[index:]
	}
	base := strings.ToUpper(strings.TrimRight(stem, " ."))
	if base == "CON" || base == "PRN" || base == "AUX" || base == "NUL" || len(base) == 4 && (strings.HasPrefix(base, "COM") || strings.HasPrefix(base, "LPT")) && base[3] >= '1' && base[3] <= '9' {
		stem = "_" + stem
	}
	if len(extension) > 20 {
		extension = extension[:20]
	}
	stem = truncateUTF8(stem, 110)
	return strings.TrimRight(stem+extension, " .")
}

func truncateUTF8(value string, limit int) string {
	if len(value) <= limit {
		return value
	}
	runes := []rune(value)
	length := 0
	for i, r := range runes {
		length += len(string(r))
		if length > limit {
			return string(runes[:i])
		}
	}
	return value
}

func (s *Service) cachePath(metadata *feishu.MediaMetadata) string {
	name := SafeFileName(metadata.FileName, metadata.Kind, metadata.Key)
	extension := filepath.Ext(name)
	hash := sha256.Sum256([]byte(s.account + "\x00" + metadata.ChatID + "\x00" + metadata.MessageID + "\x00" + metadata.Key + "\x00" + metadata.Kind + "\x00" + extension))
	return filepath.Join(s.dir, "objects", hex.EncodeToString(hash[:])+extension)
}

// CachedPath 校验存在性、大小和校验和；损坏缓存被删除且报告未命中。
func (s *Service) CachedPath(metadata *feishu.MediaMetadata) (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	path, record, ok := s.cached(metadata)
	if ok {
		record.Accessed = s.now()
		if err := writeRecord(path+".json", record); err == nil {
			return path, true
		}
	}
	return "", false
}

func (s *Service) cached(metadata *feishu.MediaMetadata) (string, cacheRecord, bool) {
	if validateMetadata(metadata) != nil {
		return "", cacheRecord{}, false
	}
	path := s.cachePath(metadata)
	record, err := readRecord(path + ".json")
	if err != nil || record.Size > s.maxFile {
		s.remove(path)
		return "", cacheRecord{}, false
	}
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() != record.Size {
		s.remove(path)
		return "", cacheRecord{}, false
	}
	digest, err := hashFile(path)
	if err != nil || digest != record.SHA256 {
		s.remove(path)
		return "", cacheRecord{}, false
	}
	return path, record, true
}

// hashFile 流式计算文件 SHA-256；返回前必须关闭句柄（关闭错误并入返回
// error），保证调用方随后删除损坏缓存时不再被本进程的打开句柄阻塞——
// Windows 上对打开中的文件 os.Remove 会因共享冲突失败，导致坏缓存删不掉。
func hashFile(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	hash := sha256.New()
	_, copyErr := io.Copy(hash, file)
	closeErr := file.Close()
	if copyErr != nil {
		return "", copyErr
	}
	if closeErr != nil {
		return "", closeErr
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

// Download 返回校验完成的缓存；同键并发请求共享一次下载。缓存命中不获取
// 进程级下载槽位，follower 只等待 flight，不持有网络或信号量资源。
func (s *Service) Download(ctx context.Context, metadata *feishu.MediaMetadata) (Entry, error) {
	if err := validateMetadata(metadata); err != nil {
		return Entry{}, err
	}
	if err := ctx.Err(); err != nil {
		return Entry{}, err
	}
	if metadata.Size > s.maxFile {
		return Entry{}, ErrTooLarge
	}
	s.mu.Lock()
	if path, record, ok := s.cached(metadata); ok {
		record.Accessed = s.now()
		_ = writeRecord(path+".json", record)
		s.mu.Unlock()
		return Entry{Path: path, FileName: record.FileName, Size: record.Size}, nil
	}
	s.mu.Unlock()

	key := s.cachePath(metadata)
	s.flightMu.Lock()
	if flight, ok := s.flights[key]; ok {
		s.flightMu.Unlock()
		return s.waitFlight(ctx, key, flight, false)
	}
	flight := &downloadFlight{done: make(chan struct{})}
	s.flights[key] = flight
	s.flightMu.Unlock()

	go s.runFlight(ctx, metadata, key, flight)
	return s.waitFlight(ctx, key, flight, true)
}

func (s *Service) waitFlight(ctx context.Context, key string, flight *downloadFlight, leader bool) (Entry, error) {
	select {
	case <-flight.done:
		return flight.entry, flight.err
	case <-ctx.Done():
		if leader {
			s.abandonFlight(key, flight, ctx.Err())
		}
		return Entry{}, ctx.Err()
	}
}

func (s *Service) abandonFlight(key string, flight *downloadFlight, err error) {
	s.flightMu.Lock()
	if s.flights[key] == flight {
		delete(s.flights, key)
	}
	s.flightMu.Unlock()
	flight.finish(Entry{}, err)
}

func (s *Service) runFlight(ctx context.Context, metadata *feishu.MediaMetadata, key string, flight *downloadFlight) {
	if err := acquireDownload(ctx); err != nil {
		s.completeFlight(key, flight, Entry{}, err)
		return
	}
	func() {
		defer func() { <-downloadSlots }()
		entry, err := s.downloadAndPublish(ctx, metadata)
		// 先完成 flight 再释放槽位，确保迟到完成不会删除后续 replacement。
		s.completeFlight(key, flight, entry, err)
	}()
}

func (s *Service) completeFlight(key string, flight *downloadFlight, entry Entry, err error) {
	flight.finish(entry, err)
	s.flightMu.Lock()
	if s.flights[key] == flight {
		delete(s.flights, key)
	}
	s.flightMu.Unlock()
}

func acquireDownload(ctx context.Context) error {
	select {
	case downloadSlots <- struct{}{}:
		if err := ctx.Err(); err != nil {
			<-downloadSlots
			return err
		}
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *Service) downloadAndPublish(ctx context.Context, metadata *feishu.MediaMetadata) (Entry, error) {
	download, err := s.download.DownloadMedia(ctx, metadata, s.maxFile)
	if err != nil {
		if ctx.Err() != nil {
			return Entry{}, ctx.Err()
		}
		return Entry{}, errors.New("媒体下载失败")
	}
	if err := ctx.Err(); err != nil {
		return Entry{}, err
	}
	if download == nil || len(download.Data) == 0 {
		return Entry{}, errors.New("媒体内容为空")
	}
	if int64(len(download.Data)) > s.maxFile || metadata.Size > 0 && int64(len(download.Data)) != metadata.Size {
		return Entry{}, ErrTooLarge
	}
	name := SafeFileName(download.FileName, metadata.Kind, metadata.Key)
	s.mu.Lock()
	defer s.mu.Unlock()
	// 二次缓存检查：并发下载可能已发布同键内容。
	if path, record, ok := s.cached(metadata); ok {
		record.Accessed = s.now()
		_ = writeRecord(path+".json", record)
		return Entry{Path: path, FileName: record.FileName, Size: record.Size}, nil
	}
	path := s.cachePath(metadata)
	record := cacheRecord{FileName: name, Size: int64(len(download.Data)), SHA256: hashBytes(download.Data), Accessed: s.now()}
	if err := s.evictLocked(int64(len(download.Data))); err != nil {
		return Entry{}, err
	}
	if err := atomicWrite(ctx, path, download.Data); err != nil {
		return Entry{}, err
	}
	if err := writeRecord(path+".json", record); err != nil {
		s.remove(path)
		return Entry{}, err
	}
	return Entry{Path: path, FileName: name, Size: record.Size}, nil
}

// Save 将缓存内容原子保存到用户选择的目录，不直接采用服务端文件名作为路径。
// 读盘在互斥锁外进行，不阻塞其他媒体条目。
func (s *Service) Save(ctx context.Context, metadata *feishu.MediaMetadata, destination string) (Entry, error) {
	if destination == "" {
		return Entry{}, errors.New("保存路径不能为空")
	}
	entry, err := s.Download(ctx, metadata)
	if err != nil {
		return Entry{}, err
	}
	data, err := os.ReadFile(entry.Path)
	if err != nil {
		return Entry{}, err
	}
	clean := filepath.Clean(destination)
	if info, err := os.Stat(clean); err == nil && info.IsDir() {
		return Entry{}, errors.New("保存目标是目录")
	}
	if err := os.MkdirAll(filepath.Dir(clean), 0700); err != nil {
		return Entry{}, err
	}
	if err := atomicWrite(ctx, clean, data); err != nil {
		return Entry{}, err
	}
	entry.Path = clean
	return entry, nil
}

// Stats 返回对象文件数与总字节数。
func (s *Service) Stats(ctx context.Context) (Stats, error) {
	if err := ctx.Err(); err != nil {
		return Stats{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	entries, err := os.ReadDir(filepath.Join(s.dir, "objects"))
	if err != nil {
		return Stats{}, err
	}
	stats := Stats{}
	for _, entry := range entries {
		if entry.IsDir() || strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		info, err := entry.Info()
		if err == nil && info.Mode().IsRegular() {
			stats.Files++
			stats.Bytes += info.Size()
		}
	}
	return stats, nil
}

// Clear 仅清理本服务缓存目录，不触碰用户另存的下载文件。
func (s *Service) Clear(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, name := range []string{"objects", "tmp"} {
		if err := os.RemoveAll(filepath.Join(s.dir, name)); err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Join(s.dir, name), 0700); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) evictLocked(incoming int64) error {
	entries, err := os.ReadDir(filepath.Join(s.dir, "objects"))
	if err != nil {
		return err
	}
	type item struct {
		path   string
		size   int64
		record cacheRecord
	}
	items := make([]item, 0, len(entries))
	total := int64(0)
	for _, entry := range entries {
		if entry.IsDir() || strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		path := filepath.Join(s.dir, "objects", entry.Name())
		info, err := entry.Info()
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		record, _ := readRecord(path + ".json")
		total += info.Size()
		items = append(items, item{path: path, size: info.Size(), record: record})
	}
	for total+incoming > s.maxBytes && len(items) > 0 {
		oldest := 0
		for i := 1; i < len(items); i++ {
			if items[i].record.Accessed.Before(items[oldest].record.Accessed) {
				oldest = i
			}
		}
		total -= items[oldest].size
		s.remove(items[oldest].path)
		items = append(items[:oldest], items[oldest+1:]...)
	}
	return nil
}

func (s *Service) remove(path string) {
	_ = os.Remove(path)
	_ = os.Remove(path + ".json")
}

func (s *Service) removeTemps() error {
	entries, err := os.ReadDir(filepath.Join(s.dir, "tmp"))
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if err := os.RemoveAll(filepath.Join(s.dir, "tmp", entry.Name())); err != nil {
			return err
		}
	}
	return nil
}

func atomicWrite(ctx context.Context, path string, data []byte) error {
	file, err := os.CreateTemp(filepath.Dir(path), ".feicraft-*.tmp")
	if err != nil {
		return err
	}
	temporary := file.Name()
	defer os.Remove(temporary)
	if _, err := file.Write(data); err != nil {
		file.Close()
		return err
	}
	if err := file.Sync(); err != nil {
		file.Close()
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return os.Rename(temporary, path)
}

func writeRecord(path string, record cacheRecord) error {
	data, err := json.Marshal(record)
	if err != nil {
		return err
	}
	return atomicWrite(context.Background(), path, data)
}

func readRecord(path string) (cacheRecord, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return cacheRecord{}, err
	}
	var record cacheRecord
	err = json.Unmarshal(data, &record)
	return record, err
}

func hashBytes(data []byte) string {
	hash := sha256.Sum256(data)
	return hex.EncodeToString(hash[:])
}

// DetectMIME 只信任受限图片签名的解码结果，绝不把远端声明当作 HTML 执行。
func DetectMIME(data []byte) string {
	if len(data) >= 8 && string(data[:8]) == "\x89PNG\r\n\x1a\n" {
		return "image/png"
	}
	if len(data) >= 3 && data[0] == 0xff && data[1] == 0xd8 && data[2] == 0xff {
		return "image/jpeg"
	}
	if len(data) >= 6 && (string(data[:6]) == "GIF87a" || string(data[:6]) == "GIF89a") {
		return "image/gif"
	}
	if len(data) >= 12 && string(data[:4]) == "RIFF" && string(data[8:12]) == "WEBP" {
		return "image/webp"
	}
	return http.DetectContentType(data)
}
