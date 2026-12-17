package auth

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/qiangyt/FeiCraft/internal/model"
)

type fakeBrowser struct {
	mu         sync.Mutex
	url        string
	cookies    []model.StoredCookie
	storage    map[string]string
	storageErr error
	readKeys   []string
	events     chan string
}

func (b *fakeBrowser) URL() string { b.mu.Lock(); defer b.mu.Unlock(); return b.url }
func (b *fakeBrowser) ListCookies() ([]model.StoredCookie, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]model.StoredCookie(nil), b.cookies...), nil
}
func (b *fakeBrowser) ReadLocalStorage(_ context.Context, keys []string) (map[string]string, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.readKeys = append([]string(nil), keys...)
	out := make(map[string]string, len(b.storage))
	for key, value := range b.storage {
		out[key] = value
	}
	return out, b.storageErr
}
func (b *fakeBrowser) Events() <-chan string { return b.events }
func (b *fakeBrowser) Navigate(_ context.Context, raw string) error {
	b.mu.Lock()
	b.url = raw
	b.mu.Unlock()
	return nil
}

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
	return &http.Response{StatusCode: status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}
}

func validBrowser() *fakeBrowser {
	return &fakeBrowser{url: LoginURL, events: make(chan string, 1), storage: map[string]string{"LARK_WEB_CLIENT_STORAGE": "synthetic-state"},
		cookies: []model.StoredCookie{
			{Name: "session", Value: "synthetic-session", Domain: ".feishu.cn", Path: "/", HTTPOnly: true, Secure: true},
			{Name: "passport_web_did", Value: "synthetic-device", Domain: ".feishu.cn", Path: "/"},
			{Name: "swp_csrf_token", Value: "synthetic-csrf", Domain: ".feishu.cn", Path: "/", HTTPOnly: true},
			{Name: "other", Value: "excluded", Domain: "example.com", Path: "/"},
			{Name: "old", Value: "expired", Domain: ".feishu.cn", Path: "/", Expires: time.Unix(1, 0)},
		}}
}

func validHTTP() HTTPDoer {
	return roundTripFunc(func(r *http.Request) (*http.Response, error) {
		switch {
		case strings.Contains(r.URL.Path, "frontier_ticket"):
			if r.URL.Query().Get("local_device_id") != "synthetic-device" {
				return nil, errors.New("missing synthetic device ID")
			}
			return response(200, `{"code":0,"ticket":"synthetic-ticket"}`), nil
		case strings.HasSuffix(r.URL.Path, "/accounts/web/user"):
			cookie, err := r.Cookie("session")
			if err != nil || cookie.Value != "synthetic-session" {
				return nil, errors.New("session cookie missing")
			}
			return response(200, `{"code":0,"data":{"user":{"id":"ou_synthetic","name":"Test User"}}}`), nil
		default:
			return response(200, `<script>appKey: "synthetic-app"; teaAppId: "161471"</script>`), nil
		}
	})
}

func TestOriginPolicy(t *testing.T) {
	for _, raw := range []string{"https://accounts.feishu.cn/login", "https://login.feishu.cn/", "https://open-dev.feishu.cn/messenger/"} {
		if !AllowedLoginOrigin(raw) {
			t.Errorf("allowed Feishu origin rejected: %s", raw)
		}
	}
	for _, raw := range []string{"http://open-dev.feishu.cn/", "https://feishu.cn.example.com/", "https://example.com/", "javascript:alert(1)"} {
		if AllowedLoginOrigin(raw) {
			t.Errorf("unsafe origin accepted: %s", raw)
		}
	}
	if !CanReadStorage(LoginURL) || CanReadStorage("https://accounts.feishu.cn/") {
		t.Fatal("storage origin boundary is wrong")
	}
	if !CookieAppliesToHost(".feishu.cn", "open-dev.feishu.cn") || CookieAppliesToHost("feishu.cn", "evilfeishu.cn") {
		t.Fatal("cookie domain matching is wrong")
	}
}

func TestLoginCapturesValidatesAndStores(t *testing.T) {
	vault := &memoryVault{}
	service, err := New(Options{Browser: validBrowser(), Vault: vault, HTTP: validHTTP(), Now: func() time.Time { return time.Unix(1000, 0) }})
	if err != nil {
		t.Fatal(err)
	}
	data, err := service.Login(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if data.User.ID != "ou_synthetic" || data.AppKey != "synthetic-app" || data.DeviceID != "synthetic-device" {
		t.Fatalf("unexpected non-secret identity: %+v", data.User)
	}
	if len(data.Cookies) != 3 {
		t.Fatalf("cookie filtering retained %d cookies", len(data.Cookies))
	}
	var sessionCookie *model.StoredCookie
	for i := range data.Cookies {
		if data.Cookies[i].Name == "session" {
			sessionCookie = &data.Cookies[i]
			break
		}
	}
	if sessionCookie == nil || !sessionCookie.HTTPOnly {
		t.Fatal("HttpOnly session cookie was not retained")
	}
	if vault.value == nil || !strings.Contains(string(vault.value), "synthetic-session") {
		t.Fatal("credential was not persisted")
	}
}

func TestCaptureRequiresSessionAndFeishuOrigin(t *testing.T) {
	b := validBrowser()
	b.url = "https://example.com/"
	s, _ := New(Options{Browser: b, Vault: &memoryVault{}, HTTP: validHTTP()})
	if _, err := s.Capture(context.Background()); !errors.Is(err, ErrNotReady) {
		t.Fatalf("origin error = %v", err)
	}
	b.url = LoginURL
	b.cookies = b.cookies[1:]
	if _, err := s.Capture(context.Background()); !errors.Is(err, ErrNotReady) {
		t.Fatalf("missing session error = %v", err)
	}
}

func TestRestoreRejectsInvalidSavedSession(t *testing.T) {
	vault := &memoryVault{}
	service, _ := New(Options{Browser: validBrowser(), Vault: vault, HTTP: roundTripFunc(func(*http.Request) (*http.Response, error) {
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
	service, _ := New(Options{Browser: validBrowser(), Vault: vault})
	data := model.SessionData{Cookies: []model.StoredCookie{{Name: "session", Value: strings.Repeat("x", maxSecretSize), Domain: ".feishu.cn"}}}
	if err := service.Save(context.Background(), data); err == nil {
		t.Fatal("oversized credential was accepted")
	}
	if vault.value != nil {
		t.Fatal("oversized credential reached vault")
	}
}

func TestTicketFailureDoesNotStore(t *testing.T) {
	vault := &memoryVault{}
	service, _ := New(Options{Browser: validBrowser(), Vault: vault, HTTP: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return response(401, `{}`), nil
	})})
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if _, err := service.Login(ctx); err == nil {
		t.Fatal("failed validation succeeded")
	}
	if vault.value != nil {
		t.Fatal("failed login reached vault")
	}
}
