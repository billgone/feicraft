package app_test

// 迭代 021：Mock Profile 需要的两个 app 层注入点——
//  1. NewAvatarDownloader：显式客户端与主机校验（desktop 注入共享 Transport
//     与受控校验，消除真实 DNS 依赖）；
//  2. SetPersistenceDir：外观/缩放持久化目录覆盖（Profile 状态隔离）。

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/billgone/feicraft/internal/app"
)

type stubTransport func(*http.Request) (*http.Response, error)

func (f stubTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func imageResponse(body string) *http.Response {
	return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"image/png"}}, Body: io.NopCloser(strings.NewReader(body))}
}

func TestNewAvatarDownloaderUsesInjectedClientAndResolver(t *testing.T) {
	var resolvedHosts []string
	client := &http.Client{Transport: stubTransport(func(*http.Request) (*http.Response, error) {
		return imageResponse("png-bytes"), nil
	})}
	downloader := app.NewAvatarDownloader(client, func(_ context.Context, host string) error {
		resolvedHosts = append(resolvedHosts, host)
		return nil
	})
	data, err := downloader.DownloadAvatar(context.Background(), "https://s1-imfile.feishucdn.com/static/avatar.png")
	if err != nil {
		t.Fatalf("注入下载器失败: %v", err)
	}
	if string(data) != "png-bytes" {
		t.Fatalf("下载内容 = %q", data)
	}
	if len(resolvedHosts) != 1 || resolvedHosts[0] != "s1-imfile.feishucdn.com" {
		t.Fatalf("受控校验未按注入主机运行: %v", resolvedHosts)
	}
}

// URL 白名单与安全校验在 Mock 模式下必须原样保留。
func TestNewAvatarDownloaderKeepsURLPolicy(t *testing.T) {
	client := &http.Client{Transport: stubTransport(func(*http.Request) (*http.Response, error) {
		t.Fatal("非法 URL 不应发起请求")
		return nil, nil
	})}
	downloader := app.NewAvatarDownloader(client, func(context.Context, string) error { return nil })
	for _, raw := range []string{
		"http://s1-imfile.feishucdn.com/a.png",      // 非 HTTPS
		"https://evil.example.com/a.png",            // 非白名单主机
		"https://s1-imfile.feishucdn.com:8443/a.png", // 非默认端口
	} {
		if _, err := downloader.DownloadAvatar(context.Background(), raw); err == nil {
			t.Fatalf("非法 URL 必须被拒绝: %s", raw)
		}
	}
}

// 校验函数失败必须阻断下载。
func TestNewAvatarDownloaderResolverFailureBlocks(t *testing.T) {
	client := &http.Client{Transport: stubTransport(func(*http.Request) (*http.Response, error) {
		t.Fatal("校验失败不应发起请求")
		return nil, nil
	})}
	downloader := app.NewAvatarDownloader(client, func(context.Context, string) error {
		return errors.New("头像域名不得指向私有或本地地址")
	})
	if _, err := downloader.DownloadAvatar(context.Background(), "https://s1-imfile.feishucdn.com/a.png"); err == nil {
		t.Fatal("校验失败必须阻断下载")
	}
}

// 持久化目录覆盖：未设置为空（生产走 MyGo 用户数据目录），设置后返回该目录。
func TestSetPersistenceDirOverrides(t *testing.T) {
	shell, err := app.New(app.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if shell.PersistenceDir() != "" {
		t.Fatalf("默认持久化目录必须为空: %q", shell.PersistenceDir())
	}
	dir := t.TempDir()
	shell.SetPersistenceDir(dir)
	if shell.PersistenceDir() != dir {
		t.Fatalf("持久化目录覆盖失败: %q", shell.PersistenceDir())
	}
}
