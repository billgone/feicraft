package auth

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/qiangyt/FeiCraft/internal/model"
)

func TestOriginPolicyRejectsUserInfoAndNonDefaultPorts(t *testing.T) {
	for _, raw := range []string{
		"https://user@open-dev.feishu.cn/messenger/",
		"https://open-dev.feishu.cn:444/messenger/",
		"https://open-dev.feishu.cn:444@feishu.cn/messenger/",
	} {
		if AllowedLoginOrigin(raw) {
			t.Errorf("unsafe login origin accepted: %s", raw)
		}
	}
	if !AllowedLoginOrigin("https://open-dev.feishu.cn:443/messenger/") {
		t.Fatal("default HTTPS port was rejected")
	}
	for _, raw := range []string{
		"https://user@open-dev.feishu.cn/messenger/",
		"https://open-dev.feishu.cn:444/messenger/",
	} {
		if CanReadStorage(raw) {
			t.Errorf("unsafe storage origin accepted: %s", raw)
		}
	}
	if !CanReadStorage("https://open-dev.feishu.cn:443/messenger/") {
		t.Fatal("default HTTPS storage port was rejected")
	}
}

func TestCookiePathMatchFollowsRFCBoundary(t *testing.T) {
	tests := []struct {
		cookiePath  string
		requestPath string
		want        bool
	}{
		{"", "/anything", true},
		{"/", "/anything", true},
		{"/foo", "/foo", true},
		{"/foo", "/foo/bar", true},
		{"/foo", "/foobar", false},
		{"/foo", "/", false},
		{"/foo/", "/foo/bar", true},
		{"/foo/", "/foo", false},
	}
	for _, tt := range tests {
		if got := cookiePathMatches(tt.cookiePath, tt.requestPath); got != tt.want {
			t.Errorf("cookiePathMatches(%q, %q) = %v, want %v", tt.cookiePath, tt.requestPath, got, tt.want)
		}
	}
}

func TestCaptureRejectsInapplicableSessionCookies(t *testing.T) {
	tests := []struct {
		name   string
		cookie model.StoredCookie
	}{
		{"path", model.StoredCookie{Name: "session", Value: "synthetic", Domain: ".feishu.cn", Path: "/other"}},
		{"empty value", model.StoredCookie{Name: "session", Value: "", Domain: ".feishu.cn", Path: "/"}},
		{"foreign tenant", model.StoredCookie{Name: "session", Value: "synthetic", Domain: ".larksuite.com", Path: "/"}},
		{"expired", model.StoredCookie{Name: "session", Value: "synthetic", Domain: ".feishu.cn", Path: "/", Expires: time.Unix(1, 0)}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			browser := validBrowser()
			browser.cookies = []model.StoredCookie{tt.cookie}
			service, err := New(Options{Browser: browser, Vault: &memoryVault{}, HTTP: validHTTP()})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := service.Capture(context.Background()); !errors.Is(err, ErrNotReady) {
				t.Fatalf("Capture error = %v, want ErrNotReady", err)
			}
		})
	}
}

func TestCaptureAcceptsDefaultPathAndIgnoresStorageFailure(t *testing.T) {
	browser := validBrowser()
	browser.cookies[0].Path = ""
	browser.storageErr = errors.New("synthetic storage failure")
	service, err := New(Options{Browser: browser, Vault: &memoryVault{}, HTTP: validHTTP(), StorageKeys: []string{"one", "two"}})
	if err != nil {
		t.Fatal(err)
	}
	data, err := service.Capture(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(data.Cookies) != 3 || !data.Cookies[2].HTTPOnly {
		t.Fatal("valid HttpOnly cookies were discarded with the storage fallback")
	}
	if len(data.Storage) != 0 {
		t.Fatal("failed storage read produced data")
	}
	if len(browser.readKeys) != 2 || browser.readKeys[0] != "one" || browser.readKeys[1] != "two" {
		t.Fatal("storage fallback did not use the configured key allowlist")
	}
}

func TestValidateFiltersCookiesBeforeRequests(t *testing.T) {
	data := model.SessionData{Cookies: []model.StoredCookie{
		{Name: "session", Value: "synthetic-session", Domain: ".feishu.cn", Path: "/", Secure: true, HTTPOnly: true},
		{Name: "session", Value: "expired-session", Domain: ".feishu.cn", Path: "/", Expires: time.Unix(1, 0)},
		{Name: "foreign", Value: "foreign-value", Domain: "example.com", Path: "/"},
		{Name: "passport_web_did", Value: "synthetic-device", Domain: ".feishu.cn", Path: "/"},
	}}
	service, err := New(Options{Browser: validBrowser(), Vault: &memoryVault{}, HTTP: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		if strings.Contains(req.Header.Get("Cookie"), "expired-session") || strings.Contains(req.Header.Get("Cookie"), "foreign-value") {
			return nil, errors.New("invalid cookie reached validation request")
		}
		if strings.Contains(req.URL.Path, "frontier_ticket") {
			return response(200, `{"code":0,"ticket":"synthetic-ticket"}`), nil
		}
		return response(200, `{"code":0,"data":{"user":{"id":"ou_synthetic"}}}`), nil
	}), Now: func() time.Time { return time.Unix(1000, 0) }})
	if err != nil {
		t.Fatal(err)
	}
	validated, err := service.Validate(context.Background(), data)
	if err != nil {
		t.Fatal(err)
	}
	if validated.DeviceID != "synthetic-device" {
		t.Fatal("device ID was not recovered from an applicable cookie")
	}
	if len(validated.Cookies) != 2 {
		t.Fatalf("Validate retained %d cookies, want 2", len(validated.Cookies))
	}
}

func TestValidateRejectsSessionWithoutUsableCookieBeforeHTTP(t *testing.T) {
	var calls atomic.Int32
	service, err := New(Options{Browser: validBrowser(), Vault: &memoryVault{}, HTTP: roundTripFunc(func(*http.Request) (*http.Response, error) {
		calls.Add(1)
		return response(200, `{"code":0,"ticket":"synthetic-ticket"}`), nil
	}), Now: func() time.Time { return time.Unix(1000, 0) }})
	if err != nil {
		t.Fatal(err)
	}
	data := model.SessionData{Cookies: []model.StoredCookie{{Name: "session", Value: "expired", Domain: ".feishu.cn", Path: "/", Expires: time.Unix(1, 0)}}}
	if _, err := service.Validate(context.Background(), data); !errors.Is(err, ErrInvalidSession) {
		t.Fatalf("Validate error = %v, want ErrInvalidSession", err)
	}
	if calls.Load() != 0 {
		t.Fatal("invalid session caused a network request")
	}
}

func TestTicketRequiresExplicitSuccessAndNonBlankTicket(t *testing.T) {
	tests := []struct {
		name    string
		body    string
		wantErr bool
	}{
		{"code zero", `{"code":0,"ticket":"synthetic-ticket"}`, false},
		{"code 200", `{"code":200,"ticket":"synthetic-ticket"}`, false},
		{"missing code", `{"ticket":"synthetic-ticket"}`, true},
		{"null code", `{"code":null,"ticket":"synthetic-ticket"}`, true},
		{"blank ticket", `{"code":0,"ticket":"   "}`, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			service, err := New(Options{Browser: validBrowser(), Vault: &memoryVault{}, HTTP: roundTripFunc(func(*http.Request) (*http.Response, error) {
				return response(200, tt.body), nil
			})})
			if err != nil {
				t.Fatal(err)
			}
			ticket, err := service.Ticket(context.Background(), validSessionData())
			if tt.wantErr {
				if !errors.Is(err, ErrInvalidSession) {
					t.Fatalf("Ticket error = %v, want ErrInvalidSession", err)
				}
				return
			}
			if err != nil || ticket != "synthetic-ticket" {
				t.Fatalf("Ticket failed: %v", err)
			}
		})
	}
}

func TestUserInfoRequiresExplicitSuccessAndIdentity(t *testing.T) {
	tests := []struct {
		name    string
		body    string
		wantErr bool
	}{
		{"code zero", `{"code":0,"data":{"user":{"id":"ou_synthetic"}}}`, false},
		{"code 200", `{"code":200,"data":{"user":{"id":"ou_synthetic"}}}`, false},
		{"missing code", `{"data":{"user":{"id":"ou_synthetic"}}}`, true},
		{"null code", `{"code":null,"data":{"user":{"id":"ou_synthetic"}}}`, true},
		{"blank identity", `{"code":0,"data":{"user":{"id":"   "}}}`, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			service, err := New(Options{Browser: validBrowser(), Vault: &memoryVault{}, HTTP: roundTripFunc(func(*http.Request) (*http.Response, error) {
				return response(200, tt.body), nil
			})})
			if err != nil {
				t.Fatal(err)
			}
			user, err := service.UserInfo(context.Background(), validSessionData())
			if tt.wantErr {
				if !errors.Is(err, ErrInvalidSession) {
					t.Fatalf("UserInfo error = %v, want ErrInvalidSession", err)
				}
				return
			}
			if err != nil || user.ID != "ou_synthetic" {
				t.Fatalf("UserInfo failed: %v", err)
			}
		})
	}
}

func TestTransportErrorsDoNotExposeRequestURL(t *testing.T) {
	const secretDevice = "synthetic-device-that-must-not-leak"
	service, err := New(Options{Browser: validBrowser(), Vault: &memoryVault{}, HTTP: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return nil, fmt.Errorf("Get \"https://login.feishu.cn/suite/passport/frontier_ticket/?local_device_id=%s\": dial failed", secretDevice)
	})})
	if err != nil {
		t.Fatal(err)
	}
	data := validSessionData()
	data.DeviceID = secretDevice
	_, err = service.Ticket(context.Background(), data)
	if err == nil {
		t.Fatal("transport failure was ignored")
	}
	for _, forbidden := range []string{secretDevice, "local_device_id", "login.feishu.cn"} {
		if strings.Contains(err.Error(), forbidden) {
			t.Fatal("transport error exposed request metadata")
		}
	}
}

func TestTransportErrorPreservesContextCancellation(t *testing.T) {
	service, err := New(Options{Browser: validBrowser(), Vault: &memoryVault{}, HTTP: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return nil, context.Canceled
	})})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.Ticket(context.Background(), validSessionData()); !errors.Is(err, context.Canceled) {
		t.Fatalf("Ticket error = %v, want context.Canceled", err)
	}
}

func TestSaveAndDecodeRejectMalformedCredentials(t *testing.T) {
	tests := []struct {
		name string
		data model.SessionData
	}{
		{"missing session", model.SessionData{Cookies: []model.StoredCookie{{Name: "other", Value: "value", Domain: ".feishu.cn", Path: "/"}}}},
		{"blank session", model.SessionData{Cookies: []model.StoredCookie{{Name: "session", Value: " ", Domain: ".feishu.cn", Path: "/"}}}},
		{"foreign domain", model.SessionData{Cookies: []model.StoredCookie{{Name: "session", Value: "value", Domain: "example.com", Path: "/"}}}},
		{"blank cookie name", model.SessionData{Cookies: []model.StoredCookie{{Name: "", Value: "value", Domain: ".feishu.cn", Path: "/"}}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			vault := &memoryVault{}
			service, err := New(Options{Browser: validBrowser(), Vault: vault, HTTP: validHTTP()})
			if err != nil {
				t.Fatal(err)
			}
			if err := service.Save(context.Background(), tt.data); !errors.Is(err, ErrInvalidSession) {
				t.Fatalf("Save error = %v, want ErrInvalidSession", err)
			}
			if vault.value != nil {
				t.Fatal("malformed credentials reached the vault")
			}
			raw, err := EncodeCredentials(tt.data)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := DecodeCredentials(raw); !errors.Is(err, ErrInvalidSession) {
				t.Fatalf("DecodeCredentials error = %v, want ErrInvalidSession", err)
			}
		})
	}
}

func TestDecodeRejectsOversizedPayload(t *testing.T) {
	if _, err := DecodeCredentials(make([]byte, maxSecretSize+1)); !errors.Is(err, ErrInvalidSession) {
		t.Fatalf("DecodeCredentials error = %v, want ErrInvalidSession", err)
	}
}

func TestLoginWaitsForNavigationEventBeforeStoring(t *testing.T) {
	browser := validBrowser()
	browser.cookies = nil
	vault := &memoryVault{}
	service, err := New(Options{Browser: browser, Vault: vault, HTTP: validHTTP()})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	type result struct {
		data model.SessionData
		err  error
	}
	done := make(chan result, 1)
	go func() {
		data, err := service.Login(ctx)
		done <- result{data, err}
	}()
	select {
	case got := <-done:
		t.Fatalf("Login returned before DOMReady: %v", got.err)
	case <-time.After(50 * time.Millisecond):
	}
	browser.mu.Lock()
	browser.cookies = validBrowser().cookies
	browser.mu.Unlock()
	browser.events <- "DOMReady"
	select {
	case got := <-done:
		if got.err != nil {
			t.Fatal(got.err)
		}
		if vault.value == nil {
			t.Fatal("successful login was not stored")
		}
	case <-ctx.Done():
		t.Fatal("Login did not observe DOMReady")
	}
}

func TestLoginStopsWhenBrowserEventsClose(t *testing.T) {
	browser := validBrowser()
	browser.cookies = nil
	close(browser.events)
	service, err := New(Options{Browser: browser, Vault: &memoryVault{}, HTTP: validHTTP()})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 250*time.Millisecond)
	defer cancel()
	if _, err := service.Login(ctx); !errors.Is(err, ErrNotReady) {
		t.Fatalf("Login error = %v, want ErrNotReady", err)
	}
}

func TestSignOutClearsBrowserEvenWhenVaultDeleteFails(t *testing.T) {
	deleteErr := errors.New("synthetic delete failure")
	vault := &memoryVault{value: []byte(`{}`), deleteErr: deleteErr}
	browser := validBrowser()
	service, err := New(Options{Browser: browser, Vault: vault, HTTP: validHTTP()})
	if err != nil {
		t.Fatal(err)
	}
	if err := service.SignOut(context.Background()); !errors.Is(err, deleteErr) {
		t.Fatalf("SignOut error = %v, want delete failure", err)
	}
	if browser.URL() != "about:blank" {
		t.Fatal("browser session was not cleared after sign-out")
	}
}

func TestLocalHTTPServerEndToEndLoginRestoreAndSignOut(t *testing.T) {
	var ticketCalls, userCalls, gatewayCalls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.Contains(r.URL.Path, "frontier_ticket"):
			ticketCalls.Add(1)
			if r.URL.Query().Get("local_device_id") != "synthetic-device" {
				http.Error(w, `{"code":1}`, http.StatusUnauthorized)
				return
			}
			if cookie, err := r.Cookie("session"); err != nil || cookie.Value != "synthetic-session" {
				http.Error(w, `{"code":1}`, http.StatusUnauthorized)
				return
			}
			if r.Header.Get("X-Csrf-Token") != "synthetic-csrf" {
				http.Error(w, `{"code":1}`, http.StatusForbidden)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"code":0,"ticket":"synthetic-ticket"}`)
		case strings.HasSuffix(r.URL.Path, "/accounts/web/user"):
			userCalls.Add(1)
			if cookie, err := r.Cookie("session"); err != nil || cookie.Value != "synthetic-session" {
				http.Error(w, `{"code":1}`, http.StatusUnauthorized)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"code":0,"data":{"user":{"id":"ou_synthetic","name":"Synthetic User"}}}`)
		case strings.HasSuffix(r.URL.Path, "/messenger/"):
			gatewayCalls.Add(1)
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprint(w, `<script>appKey: "synthetic-app"; teaAppId: "161471"</script>`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	target, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	forwarder := localHTTPForwarder{client: server.Client(), target: target}
	browser := validBrowser()
	vault := &memoryVault{}
	service, err := New(Options{Browser: browser, Vault: vault, HTTP: forwarder, Now: func() time.Time { return time.Unix(1000, 0) }})
	if err != nil {
		t.Fatal(err)
	}
	data, err := service.Login(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if data.User.ID != "ou_synthetic" || data.AppKey != "synthetic-app" || data.WebAppID != "161471" {
		t.Fatal("local validation returned unexpected non-secret identity")
	}
	if vault.setKey != CredentialKey || vault.value == nil {
		t.Fatal("validated session was not stored under the credential key")
	}
	stored, err := DecodeCredentials(vault.value)
	if err != nil {
		t.Fatal(err)
	}
	if stored.User.ID != "ou_synthetic" || len(stored.Cookies) != 3 || !stored.Cookies[2].HTTPOnly {
		t.Fatal("stored session did not retain validated identity and HttpOnly cookies")
	}
	restored, err := service.Restore(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if restored.User.ID != "ou_synthetic" || vault.getKey != CredentialKey {
		t.Fatal("saved session was not restored and revalidated")
	}
	if ticketCalls.Load() != 2 || userCalls.Load() != 2 || gatewayCalls.Load() != 1 {
		t.Fatalf("unexpected validation calls: ticket=%d user=%d gateway=%d", ticketCalls.Load(), userCalls.Load(), gatewayCalls.Load())
	}
	if err := service.SignOut(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !vault.deleted || vault.deleteKey != CredentialKey || vault.value != nil || browser.URL() != "about:blank" {
		t.Fatal("sign-out did not remove the credential and clear the browser session")
	}
}

type localHTTPForwarder struct {
	client *http.Client
	target *url.URL
}

func (f localHTTPForwarder) Do(req *http.Request) (*http.Response, error) {
	clone := req.Clone(req.Context())
	clone.URL.Scheme = f.target.Scheme
	clone.URL.Host = f.target.Host
	clone.Host = f.target.Host
	return f.client.Do(clone)
}

func validSessionData() model.SessionData {
	return model.SessionData{
		Cookies: []model.StoredCookie{
			{Name: "session", Value: "synthetic-session", Domain: ".feishu.cn", Path: "/", Secure: true, HTTPOnly: true},
			{Name: "passport_web_did", Value: "synthetic-device", Domain: ".feishu.cn", Path: "/"},
			{Name: "swp_csrf_token", Value: "synthetic-csrf", Domain: ".feishu.cn", Path: "/", HTTPOnly: true},
		},
		DeviceID:  "synthetic-device",
		CSRFToken: "synthetic-csrf",
	}
}
