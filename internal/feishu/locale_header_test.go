package feishu

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"testing"

	"github.com/billgone/feicraft/internal/auth"
)

// TestGatewayRequestsSendRegionLocaleHeader 缺陷复现（2026-12-30 官方卡片
// 精确复刻）：官方网关按 HTTP locale 头本地化组件/卡片内容（URL 预览已实证
// 仅该头生效）；此前 gatewayPostWithHeaders 未发送 locale，服务端返回英文
// 卡片原文。断言默认区域发 zh-CN、Lark 区域发 en-US，且显式 headers 可覆盖。
func TestGatewayRequestsSendRegionLocaleHeader(t *testing.T) {
	cases := []struct {
		name   string
		region auth.Region
		want   string
	}{
		{"feishu", auth.Regions["feishu"], "zh-CN"},
		{"lark", auth.Regions["lark"], "en-US"},
	}
	for _, tc := range cases {
		var got http.Header
		client, err := New(Options{Region: tc.region, Session: testSession(), Tickets: fakeTickets{},
			HTTP: roundTripFunc(func(r *http.Request) (*http.Response, error) {
				got = r.Header.Clone()
				return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(bytes.NewReader(nil))}, nil
			})})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := client.gatewayPost(context.Background(), 24, nil); err != nil {
			t.Fatal(err)
		}
		if tcGot := got.Get("locale"); tcGot != tc.want {
			t.Fatalf("%s locale 头 = %q，期望 %q", tc.name, tcGot, tc.want)
		}
	}
	// 显式 headers 覆盖默认 locale（如预览请求自定义上下文）。
	var override string
	client, err := New(Options{Session: testSession(), Tickets: fakeTickets{},
		HTTP: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			override = r.Header.Get("locale")
			return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(bytes.NewReader(nil))}, nil
		})})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.gatewayPostWithHeaders(context.Background(), 24, nil, map[string]string{"locale": "en-US"}); err != nil {
		t.Fatal(err)
	}
	if override != "en-US" {
		t.Fatalf("显式 locale 头未覆盖默认值: %q", override)
	}
}
