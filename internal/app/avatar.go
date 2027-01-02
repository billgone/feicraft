package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"

	"github.com/egoist/mygo/ui"
)

const (
	maxAvatarBytes     = 2 << 20
	maxAvatarDownloads = 4
	maxCachedAvatars   = 32
	// maxAvatarSide 是头像解码最大边（像素）：显示 32/40 DIP，2.5x DPI 约
	// 80/100 物理像素，128 留足余量。
	maxAvatarSide = 128
	// maxCachedAvatarBytes 是头像解码缓存的总字节预算（w*h*4 近似）：32 张
	// 128² 满额约 2MB，预算留余量并防止上限调整后无界增长（2026-12-30）。
	maxCachedAvatarBytes int64 = 8 << 20
)

// AvatarDownloader 是头像字节下载边界；生产实现限制 HTTPS/CDN，测试可注入假实现。
type AvatarDownloader interface {
	DownloadAvatar(context.Context, string) ([]byte, error)
}

type avatarEntry struct {
	source  ui.ImageSource
	loading bool
	failed  bool
}

type avatarLoader struct {
	downloader   AvatarDownloader
	mu           sync.Mutex
	entries      map[string]*avatarEntry
	order        []string
	decodedBytes map[string]int64
	decodedTotal int64
	avatarBudget int64
	sem          chan struct{}
	invalidate   func()
	ctx          context.Context
	cancel       context.CancelFunc
}

func newAvatarLoader(downloader AvatarDownloader) *avatarLoader {
	ctx, cancel := context.WithCancel(context.Background())
	if downloader == nil {
		downloader = newHTTPSAvatarDownloader(http.DefaultClient)
	}
	return &avatarLoader{
		downloader: downloader, entries: map[string]*avatarEntry{},
		decodedBytes: map[string]int64{}, avatarBudget: maxCachedAvatarBytes,
		sem: make(chan struct{}, maxAvatarDownloads), ctx: ctx, cancel: cancel,
	}
}

func avatarCacheKey(accountID, rawURL string) string {
	return accountID + "\x00" + rawURL
}

// source 触发异步下载并返回已缓存图片；加载中、失败或并发已满时返回 nil，
// 由调用方立即渲染首字回退，下载完成后再无效化重绘。
func (l *avatarLoader) source(accountID, rawURL string, invalidate func()) ui.ImageSource {
	if l == nil || strings.TrimSpace(rawURL) == "" {
		return nil
	}
	rawURL = strings.TrimSpace(rawURL)
	key := avatarCacheKey(accountID, rawURL)
	l.mu.Lock()
	if invalidate != nil {
		l.invalidate = invalidate
	}
	if entry := l.entries[key]; entry != nil {
		l.mu.Unlock()
		return entry.source
	}
	l.mu.Unlock()

	select {
	case l.sem <- struct{}{}:
	default:
		return nil
	}

	l.mu.Lock()
	if entry := l.entries[key]; entry != nil {
		l.mu.Unlock()
		<-l.sem
		return entry.source
	}
	l.entries[key] = &avatarEntry{loading: true}
	invalidate = l.invalidate
	l.mu.Unlock()
	go l.fetch(key, rawURL, invalidate)
	return nil
}

func (l *avatarLoader) fetch(key, rawURL string, invalidate func()) {
	defer func() { <-l.sem }()
	data, err := l.downloader.DownloadAvatar(l.ctx, rawURL)
	if err == nil {
		// 真实头像 640×640~776×776（单张解码 1.6~2.4MB），显示仅 40 DIP
		// （2.5x DPI 约 100px）；缩放到 maxAvatarSide 解码，32 张缓存从
		// ~150MB 降到 ~2MB（2026-12-30 内存优化）。
		var source ui.ImageSource
		source, err = ui.DecodeBitmapScaled(data, maxAvatarSide)
		if err != nil {
			source, err = ui.DecodeImage(data)
		}
		if err == nil {
			width, height := ui.ImageSize(source)
			bytes := int64(width) * int64(height) * 4
			l.mu.Lock()
			entry := l.entries[key]
			if entry != nil {
				entry.source, entry.loading, entry.failed = source, false, false
			}
			l.order = append(l.order, key)
			l.decodedBytes[key] = bytes
			l.decodedTotal += bytes
			l.evictLocked()
			l.mu.Unlock()
			if invalidate != nil {
				invalidate()
			}
			return
		}
	}
	l.mu.Lock()
	if entry := l.entries[key]; entry != nil {
		entry.loading, entry.failed = false, true
	}
	// 失败项同样计入淘汰队列：避免大量失败 URL 永久驻留 entries。
	l.order = append(l.order, key)
	l.evictLocked()
	l.mu.Unlock()
	if invalidate != nil {
		invalidate()
	}
}

// evictLocked 按条数与字节预算淘汰最旧项；单张超预算时保留最新一张。
func (l *avatarLoader) evictLocked() {
	for len(l.order) > maxCachedAvatars || (l.decodedTotal > l.avatarBudget && len(l.order) > 1) {
		oldest := l.order[0]
		l.order = l.order[1:]
		l.decodedTotal -= l.decodedBytes[oldest]
		delete(l.decodedBytes, oldest)
		delete(l.entries, oldest)
	}
}

func (l *avatarLoader) cachedImage(accountID, rawURL string) (ui.ImageSource, bool) {
	if l == nil {
		return nil, false
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	entry := l.entries[avatarCacheKey(accountID, rawURL)]
	if entry == nil || entry.source == nil {
		return nil, false
	}
	return entry.source, true
}

func (l *avatarLoader) failedImage(accountID, rawURL string) (ui.ImageSource, bool) {
	if l == nil {
		return nil, false
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	entry := l.entries[avatarCacheKey(accountID, rawURL)]
	return entry.source, entry != nil && entry.failed
}

func (l *avatarLoader) Close() {
	if l == nil {
		return
	}
	l.cancel()
	l.mu.Lock()
	l.entries = map[string]*avatarEntry{}
	l.order = nil
	l.decodedBytes = map[string]int64{}
	l.decodedTotal = 0
	l.mu.Unlock()
}

// httpsAvatarDownloader 只从飞书/Lark CDN 下载公开头像，不携带 Cookie 或
// 授权头；限制体积、重定向与并发，避免把资料 URL 变成任意网络访问入口。
// resolve 是主机校验函数（生产默认真实 DNS 公网校验）；Mock Profile 经
// NewAvatarDownloader 注入共享 Transport 与受控校验（迭代 021）。
type httpsAvatarDownloader struct {
	client  *http.Client
	resolve func(ctx context.Context, host string) error
}

func newHTTPSAvatarDownloader(client *http.Client) *httpsAvatarDownloader {
	if client == nil {
		client = http.DefaultClient
	}
	return &httpsAvatarDownloader{client: client, resolve: resolvePublicAvatarHost}
}

// AvatarHostResolver 在下载前校验主机是否允许；nil 使用生产默认。
type AvatarHostResolver func(ctx context.Context, host string) error

// NewAvatarDownloader 用显式客户端与主机校验函数构造头像下载器；两者为 nil
// 时等价生产默认（http.DefaultClient + 真实 DNS 公网校验）。URL 白名单、
// HTTPS 与端口校验始终保留，不受注入影响。
func NewAvatarDownloader(client *http.Client, resolve AvatarHostResolver) AvatarDownloader {
	if client == nil {
		client = http.DefaultClient
	}
	if resolve == nil {
		resolve = resolvePublicAvatarHost
	}
	return &httpsAvatarDownloader{client: client, resolve: resolve}
}

func (d *httpsAvatarDownloader) DownloadAvatar(ctx context.Context, rawURL string) ([]byte, error) {
	if err := validateAvatarURL(rawURL); err != nil {
		return nil, err
	}
	u, _ := url.Parse(rawURL)
	if err := d.resolve(ctx, u.Hostname()); err != nil {
		return nil, err
	}
	client := *d.client
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= 3 {
			return errors.New("头像重定向次数过多")
		}
		if err := validateAvatarURL(req.URL.String()); err != nil {
			return err
		}
		return d.resolve(req.Context(), req.URL.Hostname())
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, errors.New("构建头像请求失败")
	}
	req.Header.Set("Accept", "image/*")
	response, err := client.Do(req)
	if err != nil {
		return nil, errors.New("头像下载失败")
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return nil, fmt.Errorf("头像下载返回 HTTP %d", response.StatusCode)
	}
	if response.ContentLength > maxAvatarBytes {
		return nil, errors.New("头像文件超过大小上限")
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, maxAvatarBytes+1))
	if err != nil {
		return nil, errors.New("读取头像失败")
	}
	if len(data) > maxAvatarBytes {
		return nil, errors.New("头像文件超过大小上限")
	}
	return data, nil
}

func validateAvatarURL(raw string) error {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil {
		return errors.New("头像 URL 必须为无凭据的 HTTPS 地址")
	}
	if u.Port() != "" && u.Port() != "443" {
		return errors.New("头像 URL 端口不被允许")
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	if !allowedAvatarHost(host) || net.ParseIP(host) != nil {
		return errors.New("头像 URL 主机不在飞书/Lark CDN 白名单")
	}
	return nil
}

func allowedAvatarHost(host string) bool {
	if host == "" || host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return false
	}
	for _, root := range []string{"feishucdn.com", "larksuitecdn.com"} {
		if host == root || strings.HasSuffix(host, "."+root) {
			return true
		}
	}
	return false
}

func resolvePublicAvatarHost(ctx context.Context, host string) error {
	ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	if err != nil {
		return errors.New("头像域名解析失败")
	}
	if len(ips) == 0 {
		return errors.New("头像域名没有可用地址")
	}
	for _, address := range ips {
		if !publicAvatarIP(address.IP) {
			return errors.New("头像域名不得指向私有或本地地址")
		}
	}
	return nil
}

func publicAvatarIP(ip net.IP) bool {
	return ip != nil && !ip.IsLoopback() && !ip.IsPrivate() && !ip.IsLinkLocalUnicast() &&
		!ip.IsLinkLocalMulticast() && !ip.IsMulticast() && !ip.IsUnspecified()
}

// avatarInitialWithFallback 返回名字首字；空名使用指定回退，纯数字 ID 统一
// 返回“友”，避免把 SenderID 的数字当成头像首字符。
func avatarInitialWithFallback(name, fallback string) string {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		if strings.TrimSpace(fallback) == "" {
			return "友"
		}
		return fallback
	}
	numeric := true
	for _, r := range trimmed {
		if r < '0' || r > '9' {
			numeric = false
			break
		}
	}
	if numeric {
		return "友"
	}
	for _, r := range trimmed {
		return string(r)
	}
	return "友"
}

// avatarBoxWithURL 优先渲染真实头像，URL 为空、下载中或失败时回退首字。
func avatarBoxWithURL(c *ui.Context, loader *avatarLoader, accountID, name, rawURL string, size float32, round bool) {
	radius := float32(RadiusAvatarSquare)
	if round {
		radius = size / 2
	}
	if source := loader.source(accountID, rawURL, c.Invalidate); source != nil {
		ui.Box(c).Size(size, size).Radius(radius).Clip().Shrink(0).Role(ui.RoleImage).Label(avatarAccessibleName(name)).Children(func() {
			ui.Image(c, source).Fit(ui.Cover).Fill()
		})
		return
	}
	// 首字回退分支同样带 RoleImage + 标签：头像区无论是否有真实图片，无障碍
	// 树与几何断言都以同一身份可访问（迭代 014 M2）。标签带"的头像"后缀与
	// 发送者名文本区分（无障碍惯例，且不干扰按名字计数的既有断言）。
	// 首字文本 Unselectable（iter-039）：官方头像为图片无文本，跨行选择
	// 不应把占位字母混进剪贴板。
	ui.Box(c).Size(size, size).Radius(radius).Background(avatarColor(c, name)).Center().Shrink(0).
		Role(ui.RoleImage).Label(avatarAccessibleName(name)).Children(func() {
		ui.Text(c, avatarInitialWithFallback(name, "友")).FontSize(size * 0.42).FontWeight(600).
			TextColor(ui.RGB(255, 255, 255)).SingleLine().Unselectable()
	})
}

// avatarAccessibleName 头像的无障碍名："X的头像"；空名回退"头像"。
func avatarAccessibleName(name string) string {
	if trimmed := strings.TrimSpace(name); trimmed != "" {
		return trimmed + "的头像"
	}
	return "头像"
}
