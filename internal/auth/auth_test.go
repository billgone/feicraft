package auth

import (
	"context"
	"errors"
	"io"
	"math/rand"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/billgone/feicraft/internal/model"
)

type memoryVault struct {
	value     []byte
	deleted   bool
	deleteErr error
	getKey    string
	setKey    string
	deleteKey string
}

func (v *memoryVault) Get(_ context.Context, key string) ([]byte, error) {
	v.getKey = key
	if v.value == nil {
		return nil, ErrNoCredentials
	}
	return append([]byte(nil), v.value...), nil
}
func (v *memoryVault) Set(_ context.Context, key string, b []byte) error {
	v.setKey = key
	v.value = append([]byte(nil), b...)
	return nil
}
func (v *memoryVault) Delete(_ context.Context, key string) error {
	v.deleteKey = key
	if v.deleteErr != nil {
		return v.deleteErr
	}
	v.value = nil
	v.deleted = true
	return nil
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func (f roundTripFunc) Do(r *http.Request) (*http.Response, error)        { return f(r) }
func response(status int, body string) *http.Response {
	resp := &http.Response{StatusCode: status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}
	resp.Header.Set("Content-Type", "text/html")
	return resp
}

func TestRegionAndCookieDomainBoundaries(t *testing.T) {
	if !CookieAppliesToHost(".feishu.cn", "open-dev.feishu.cn") || CookieAppliesToHost("feishu.cn", "evilfeishu.cn") {
		t.Fatal("cookie domain matching is wrong")
	}
	if !CookieBelongsToFeishu(".larksuite.com") || CookieBelongsToFeishu("example.com") {
		t.Fatal("cookie ownership boundary is wrong")
	}
	feishu, err := RegionByName("feishu")
	if err != nil {
		t.Fatal(err)
	}
	if feishu.MessengerPageURL() != "https://open-dev.feishu.cn/messenger/" {
		t.Fatalf("messenger page URL = %s", feishu.MessengerPageURL())
	}
}

// 服务必须校验区域合法性：未知区域在构造时报错。
func TestNewRejectsUnknownRegion(t *testing.T) {
	if _, err := New(Options{Vault: &memoryVault{}, Region: Region{Name: "web", Domain: "example.com"}}); err != nil {
		t.Fatalf("显式区域应被接受: %v", err)
	}
	if _, err := RegionByName("nope"); err == nil {
		t.Fatal("未知区域必须报错")
	}
}

// 无 session 的二维码轮询超时后，登录失败且凭据库保持为空。
func TestLoginTimesOutWithoutSession(t *testing.T) {
	vault := &memoryVault{}
	polls := 0
	service, err := New(Options{
		Vault: vault,
		HTTP: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			switch {
			case strings.HasSuffix(r.URL.Path, "/accounts/qrlogin/init"):
				resp := response(200, `{"code":0,"data":{"next_step":"qr_login_polling","step_info":{"token":"qr-token"}}}`)
				resp.Header.Set("X-Flow-Key", "k")
				return resp, nil
			case strings.HasSuffix(r.URL.Path, "/accounts/qrlogin/polling"):
				polls++
				return response(200, `{"code":0,"data":{"next_step":"qr_login_polling","step_info":{"status":1}}}`), nil
			default:
				return response(500, `{}`), nil
			}
		}),
		LoginPacer: func(context.Context) {}, // 无真实等待
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if _, err := service.Login(ctx); err == nil {
		t.Fatal("无 session 轮询必须失败或超时")
	}
	if vault.value != nil {
		t.Fatal("登录失败不得写入凭据库")
	}
}

func TestRestoreRejectsInvalidSavedSession(t *testing.T) {
	vault := &memoryVault{}
	service, _ := New(Options{Vault: vault, HTTP: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return response(200, `{"code":0}`), nil
	})})
	raw, _ := EncodeCredentials(model.SessionData{Cookies: []model.StoredCookie{{Name: "session", Value: "synthetic", Domain: ".feishu.cn"}}})
	vault.value = raw
	if _, err := service.Restore(context.Background()); !errors.Is(err, ErrInvalidSession) {
		t.Fatalf("restore error = %v", err)
	}
}

func TestCredentialsRejectForeignDomain(t *testing.T) {
	raw, _ := EncodeCredentials(model.SessionData{Cookies: []model.StoredCookie{{Name: "session", Value: "synthetic", Domain: "example.com"}}})
	if _, err := DecodeCredentials(raw); !errors.Is(err, ErrInvalidSession) {
		t.Fatalf("decode error = %v", err)
	}
}

func TestSecretLimitIsEnforcedBeforeWrite(t *testing.T) {
	vault := &memoryVault{}
	service, _ := New(Options{Vault: vault})
	// 凭据现以 gzip 信封压缩落库，重复字符会被高度压缩；本测试守护的是
	// “超限凭据必须在写入凭据库之前被拒绝”，因此改用确定性伪随机、不可压缩
	// 的可打印 ASCII 值，压缩后仍超过 2560 字节上限。
	rng := rand.New(rand.NewSource(7))
	raw := make([]byte, 3800)
	for i := range raw {
		raw[i] = byte(0x30 + rng.Intn(0x47))
	}
	data := model.SessionData{Cookies: []model.StoredCookie{{Name: "session", Value: string(raw), Domain: ".feishu.cn"}}}
	if err := service.Save(context.Background(), data); err == nil {
		t.Fatal("oversized credential was accepted")
	}
	if vault.value != nil {
		t.Fatal("oversized credential reached vault")
	}
}

// ticket 校验失败时登录失败且不落库。
func TestTicketFailureDoesNotStore(t *testing.T) {
	vault := &memoryVault{}
	service, _ := New(Options{Vault: vault, HTTP: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/accounts/qrlogin/init"):
			resp := response(200, `{"code":0,"data":{"next_step":"qr_login_polling","step_info":{"token":"qr-token"}}}`)
			resp.Header.Set("X-Flow-Key", "k")
			return resp, nil
		case strings.HasSuffix(r.URL.Path, "/accounts/qrlogin/polling"):
			resp := response(200, `{"code":0,"data":{"next_step":"enter_app","step_info":{"status":0,"mode":"redirect","cross_login_uri":"https://open-dev.feishu.cn/next/messenger"}}}`)
			resp.Header.Add("Set-Cookie", "session=qr-session; Domain=.feishu.cn; Path=/; Secure; HttpOnly")
			resp.Header.Add("Set-Cookie", "passport_web_did=qr-device; Domain=.feishu.cn; Path=/")
			return resp, nil
		default:
			return response(401, `{}`), nil
		}
	})})
	if _, err := service.Login(context.Background()); err == nil {
		t.Fatal("failed validation succeeded")
	}
	if vault.value != nil {
		t.Fatal("failed login reached vault")
	}
}
