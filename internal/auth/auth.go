// Package auth owns the WebView-assisted Feishu login and its credential lifecycle.
// It has no dependency on a GUI toolkit; the desktop package supplies Browser and Vault.
package auth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/qiangyt/FeiCraft/internal/model"
)

const (
	CredentialKey = "feishu.web-session.v1"
	maxJSONBytes  = 2 << 20
	maxSecretSize = 2560 // mygo.Secrets.MaxSecretSize
)

var (
	ErrInvalidSession = errors.New("Feishu session is invalid or expired")
	ErrNoCredentials  = errors.New("no saved Feishu credentials")
	ErrNotReady       = errors.New("Feishu login is not ready yet")
)

// Browser is the subset of the dedicated persistent WebView session needed by auth.
// Implementations must serialize native calls as required by their GUI toolkit.
type Browser interface {
	URL() string
	ListCookies() ([]model.StoredCookie, error)
	ReadLocalStorage(context.Context, []string) (map[string]string, error)
	Events() <-chan string // non-blocking notifications for DOMReady/didNavigate
	Navigate(context.Context, string) error
}

// Vault stores one small JSON credential in the OS credential manager.
type Vault interface {
	Get(context.Context, string) ([]byte, error)
	Set(context.Context, string, []byte) error
	Delete(context.Context, string) error
}

// TicketProvider decouples the protocol client from login validation.
type TicketProvider interface {
	Ticket(context.Context, model.SessionData) (string, error)
}

// HTTPDoer permits deterministic tests without making network calls.
type HTTPDoer interface {
	Do(*http.Request) (*http.Response, error)
}

type Options struct {
	Browser     Browser
	Vault       Vault
	HTTP        HTTPDoer
	LoginURL    string
	Now         func() time.Time
	StorageKeys []string
}

type Service struct {
	browser     Browser
	vault       Vault
	http        HTTPDoer
	loginURL    string
	now         func() time.Time
	storageKeys []string
}

func New(opts Options) (*Service, error) {
	if opts.Browser == nil || opts.Vault == nil {
		return nil, errors.New("auth: browser and vault are required")
	}
	if opts.HTTP == nil {
		opts.HTTP = &http.Client{Timeout: 15 * time.Second}
	}
	if opts.LoginURL == "" {
		opts.LoginURL = LoginURL
	}
	if !AllowedLoginOrigin(opts.LoginURL) {
		return nil, errors.New("auth: login URL must be an HTTPS Feishu/Lark origin")
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if len(opts.StorageKeys) == 0 {
		// Only named keys are read; never dump all localStorage into the vault.
		opts.StorageKeys = []string{"LARK_WEB_CLIENT_STORAGE", "LARK_SESSION_STORAGE", "lark_session"}
	}
	return &Service{opts.Browser, opts.Vault, opts.HTTP, opts.LoginURL, opts.Now, opts.StorageKeys}, nil
}

// Capture collects cookies (including HttpOnly) from the named browser session.
// localStorage is an optional fallback and failures never discard valid cookies.
func (s *Service) Capture(ctx context.Context) (model.SessionData, error) {
	if err := validateStorageOrigin(s.browser.URL()); err != nil {
		return model.SessionData{}, ErrNotReady
	}
	cookies, err := s.browser.ListCookies()
	if err != nil {
		return model.SessionData{}, fmt.Errorf("read login cookies: %w", err)
	}
	filtered := make([]model.StoredCookie, 0, len(cookies))
	now := s.now()
	hasSession := false
	for _, c := range cookies {
		if !CookieBelongsToFeishu(c.Domain) || strings.TrimSpace(c.Name) == "" || strings.TrimSpace(c.Value) == "" || (!c.Expires.IsZero() && !c.Expires.After(now)) {
			continue
		}
		if c.Path != "" && !strings.HasPrefix(c.Path, "/") {
			continue
		}
		filtered = append(filtered, c)
		if c.Name == "session" && CookieAppliesToHost(c.Domain, webHost) && cookiePathMatches(c.Path, "/messenger/") {
			hasSession = true
		}
	}
	if !hasSession {
		return model.SessionData{}, ErrNotReady
	}
	sort.Slice(filtered, func(i, j int) bool {
		a, b := filtered[i], filtered[j]
		if a.Domain != b.Domain {
			return a.Domain < b.Domain
		}
		if a.Path != b.Path {
			return a.Path < b.Path
		}
		return a.Name < b.Name
	})
	data := model.SessionData{Cookies: filtered, SavedAt: now}
	data.DeviceID = cookieValueForPath(filtered, "passport_web_did", webHost, "/messenger/")
	data.CSRFToken = cookieValueForPath(filtered, "swp_csrf_token", webHost, "/messenger/")
	if storage, err := s.browser.ReadLocalStorage(ctx, s.storageKeys); err == nil {
		data.Storage = filterStorage(storage, s.storageKeys)
	}
	return data, nil
}

// Login waits for DOMReady/navigation notifications, validates the session with
// Feishu, and persists it only after both ticket and user-info checks succeed.
func (s *Service) Login(ctx context.Context) (model.SessionData, error) {
	if err := s.browser.Navigate(ctx, s.loginURL); err != nil {
		return model.SessionData{}, err
	}
	events := s.browser.Events()
	var lastErr error
	for {
		data, err := s.Capture(ctx)
		if err == nil {
			data, err = s.Validate(ctx, data)
			if err == nil {
				if err := s.Save(ctx, data); err != nil {
					return model.SessionData{}, err
				}
				return data, nil
			}
		}
		if err != nil && !errors.Is(err, ErrNotReady) {
			lastErr = err
		}
		select {
		case <-ctx.Done():
			if lastErr != nil {
				return model.SessionData{}, fmt.Errorf("%w: %v", ctx.Err(), lastErr)
			}
			return model.SessionData{}, ctx.Err()
		case _, ok := <-events:
			if !ok {
				if lastErr != nil {
					return model.SessionData{}, lastErr
				}
				return model.SessionData{}, ErrNotReady
			}
		}
	}
}

// Restore loads and revalidates saved credentials. Missing credentials are a
// normal state; invalid or unreachable sessions are reported to the caller.
func (s *Service) Restore(ctx context.Context) (model.SessionData, error) {
	raw, err := s.vault.Get(ctx, CredentialKey)
	if err != nil {
		return model.SessionData{}, fmt.Errorf("%w: %v", ErrNoCredentials, err)
	}
	data, err := DecodeCredentials(raw)
	if err != nil {
		return model.SessionData{}, err
	}
	return s.Validate(ctx, data)
}

// Validate performs a fresh ticket check followed by the web user-info check.
func (s *Service) Validate(ctx context.Context, data model.SessionData) (model.SessionData, error) {
	var err error
	data, err = sanitizeSession(data, s.now())
	if err != nil {
		return data, err
	}
	if deviceID := cookieValueForPath(data.Cookies, "passport_web_did", webHost, "/messenger/"); deviceID != "" {
		data.DeviceID = deviceID
	}
	if csrfToken := cookieValueForPath(data.Cookies, "swp_csrf_token", webHost, "/messenger/"); csrfToken != "" {
		data.CSRFToken = csrfToken
	}
	if strings.TrimSpace(data.DeviceID) == "" {
		return data, fmt.Errorf("%w: missing device identity", ErrInvalidSession)
	}
	if _, err := s.Ticket(ctx, data); err != nil {
		return data, err
	}
	user, err := s.UserInfo(ctx, data)
	if err != nil {
		return data, err
	}
	data.User = user
	data.AppKey, data.WebAppID = s.gatewayIdentity(ctx, data)
	data.SavedAt = s.now()
	return data, nil
}

// Ticket returns a short-lived gateway ticket. It is never persisted or logged.
func (s *Service) Ticket(ctx context.Context, data model.SessionData) (string, error) {
	deviceID := strings.TrimSpace(data.DeviceID)
	if deviceID == "" {
		return "", fmt.Errorf("%w: missing device identity", ErrInvalidSession)
	}
	u := "https://login.feishu.cn/suite/passport/frontier_ticket/?" + url.Values{"local_device_id": {deviceID}}.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Accept", "application/json")
	s.applyWebHeaders(req, data, "https://open-dev.feishu.cn/")
	var out struct {
		Code    *int   `json:"code"`
		Ticket  string `json:"ticket"`
		Message string `json:"message"`
	}
	if err := s.doJSON(req, &out); err != nil {
		return "", err
	}
	if out.Code == nil || (*out.Code != 0 && *out.Code != 200) || strings.TrimSpace(out.Ticket) == "" {
		return "", fmt.Errorf("%w: ticket rejected", ErrInvalidSession)
	}
	return strings.TrimSpace(out.Ticket), nil
}

func (s *Service) UserInfo(ctx context.Context, data model.SessionData) (model.User, error) {
	u := "https://internal-api-lark-api.feishu.cn/accounts/web/user?" + url.Values{"app_id": {"12"}, "_t": {fmt.Sprint(s.now().UnixMilli())}}.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return model.User{}, err
	}
	s.applyWebHeaders(req, data, "https://open-dev.feishu.cn/")
	var out struct {
		Code *int `json:"code"`
		Data struct {
			User model.User `json:"user"`
		} `json:"data"`
	}
	if err := s.doJSON(req, &out); err != nil {
		return model.User{}, err
	}
	if out.Code == nil || (*out.Code != 0 && *out.Code != 200) {
		return model.User{}, fmt.Errorf("%w: user-info rejected", ErrInvalidSession)
	}
	if strings.TrimSpace(out.Data.User.ID) == "" {
		return model.User{}, fmt.Errorf("%w: user-info missing identity", ErrInvalidSession)
	}
	out.Data.User.ID = strings.TrimSpace(out.Data.User.ID)
	return out.Data.User, nil
}

// gatewayIdentity reads the messenger HTML for the current web app key. A page
// layout change yields a clear, non-secret configuration error rather than a bad WS URL.
func (s *Service) gatewayIdentity(ctx context.Context, data model.SessionData) (appKey, webAppID string) {
	if data.AppKey != "" && data.WebAppID != "" {
		return data.AppKey, data.WebAppID
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://open-dev.feishu.cn/messenger/", nil)
	if err != nil {
		return "", ""
	}
	s.applyWebHeaders(req, data, "https://open-dev.feishu.cn/messenger/")
	resp, err := s.http.Do(req)
	if err != nil {
		return "", ""
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxJSONBytes))
	if err != nil || resp.StatusCode != http.StatusOK {
		return "", ""
	}
	appKeyRE := regexp.MustCompile(`appKey\s*:\s*["']([A-Za-z0-9_-]+)["']`)
	webAppRE := regexp.MustCompile(`teaAppId["']?\s*:\s*["']?([0-9]+)`)
	if m := appKeyRE.FindSubmatch(body); len(m) == 2 {
		appKey = string(m[1])
	}
	if m := webAppRE.FindSubmatch(body); len(m) == 2 {
		webAppID = string(m[1])
	}
	if webAppID == "" {
		webAppID = "161471"
	} // Feishu web SDK fallback, not a credential.
	return appKey, webAppID
}

func (s *Service) applyWebHeaders(req *http.Request, data model.SessionData, referer string) {
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/150.0.0.0 Safari/537.36")
	req.Header.Set("Accept", "application/json, text/plain, */*")
	req.Header.Set("Origin", "https://open-dev.feishu.cn")
	req.Header.Set("Referer", referer)
	req.Header.Set("X-App-Id", "12")
	req.Header.Set("X-Api-Version", "1.0.8")
	req.Header.Set("X-Device-Info", "platform=websdk")
	req.Header.Set("X-Lgw-Os-Type", "1")
	req.Header.Set("X-Lgw-Terminal-Type", "2")
	if data.CSRFToken != "" {
		req.Header.Set("X-Csrf-Token", data.CSRFToken)
	}
	u, err := url.Parse(req.URL.String())
	if err != nil {
		return
	}
	now := s.now()
	for _, c := range data.Cookies {
		if strings.TrimSpace(c.Name) == "" || strings.TrimSpace(c.Value) == "" || (!c.Expires.IsZero() && !c.Expires.After(now)) {
			continue
		}
		if !CookieAppliesToHost(c.Domain, u.Hostname()) || !cookiePathMatches(c.Path, u.Path) {
			continue
		}
		if c.Secure && u.Scheme != "https" {
			continue
		}
		req.AddCookie(&http.Cookie{Name: c.Name, Value: c.Value})
	}
}

func (s *Service) doJSON(req *http.Request, out any) error {
	resp, err := s.http.Do(req)
	if err != nil {
		if ctxErr := req.Context().Err(); ctxErr != nil {
			return ctxErr
		}
		if errors.Is(err, context.Canceled) {
			return context.Canceled
		}
		if errors.Is(err, context.DeadlineExceeded) {
			return context.DeadlineExceeded
		}
		// net/http transport errors include the full request URL. The ticket URL
		// contains a device identifier, so retain only a non-secret failure.
		return errors.New("Feishu validation request failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("Feishu validation returned HTTP %d", resp.StatusCode)
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxJSONBytes)).Decode(out); err != nil {
		return fmt.Errorf("decode Feishu validation response: %w", err)
	}
	return nil
}

func (s *Service) Save(ctx context.Context, data model.SessionData) error {
	if err := validateCredentialShape(data); err != nil {
		return err
	}
	data, err := sanitizeSession(data, s.now())
	if err != nil {
		return err
	}
	raw, err := EncodeCredentials(data)
	if err != nil {
		return err
	}
	if len(raw) > maxSecretSize {
		return fmt.Errorf("Feishu credentials exceed the %d-byte secure-store limit", maxSecretSize)
	}
	if err := s.vault.Set(ctx, CredentialKey, raw); err != nil {
		return fmt.Errorf("store Feishu credentials: %w", err)
	}
	return nil
}

func (s *Service) SignOut(ctx context.Context) error {
	deleteErr := s.vault.Delete(ctx, CredentialKey)
	navigateErr := s.browser.Navigate(ctx, "about:blank")
	return errors.Join(deleteErr, navigateErr)
}

// EncodeCredentials and DecodeCredentials are separate so tests never need a vault.
func EncodeCredentials(data model.SessionData) ([]byte, error) {
	return json.Marshal(data)
}

func DecodeCredentials(raw []byte) (model.SessionData, error) {
	var data model.SessionData
	if len(raw) == 0 || len(raw) > maxSecretSize {
		return data, fmt.Errorf("%w: invalid credential size", ErrInvalidSession)
	}
	if err := json.Unmarshal(raw, &data); err != nil {
		return data, fmt.Errorf("decode saved credentials: %w", err)
	}
	if err := validateCredentialShape(data); err != nil {
		return model.SessionData{}, err
	}
	data, err := sanitizeSession(data, time.Now())
	if err != nil {
		return model.SessionData{}, err
	}
	return data, nil
}

func validateCredentialShape(data model.SessionData) error {
	if len(data.Cookies) == 0 {
		return fmt.Errorf("%w: empty cookie set", ErrInvalidSession)
	}
	hasSession := false
	seen := make(map[string]struct{}, len(data.Cookies))
	for _, c := range data.Cookies {
		if !CookieBelongsToFeishu(c.Domain) {
			return fmt.Errorf("%w: non-Feishu cookie domain", ErrInvalidSession)
		}
		if strings.TrimSpace(c.Name) == "" || strings.TrimSpace(c.Value) == "" {
			return fmt.Errorf("%w: empty cookie name or value", ErrInvalidSession)
		}
		if c.Path != "" && !strings.HasPrefix(c.Path, "/") {
			return fmt.Errorf("%w: invalid cookie path", ErrInvalidSession)
		}
		key := c.Domain + "\x00" + c.Path + "\x00" + c.Name
		if _, ok := seen[key]; ok {
			return fmt.Errorf("%w: duplicate cookie", ErrInvalidSession)
		}
		seen[key] = struct{}{}
		if c.Name == "session" && CookieAppliesToHost(c.Domain, webHost) && cookiePathMatches(c.Path, "/messenger/") {
			hasSession = true
		}
	}
	if !hasSession {
		return fmt.Errorf("%w: missing web session cookie", ErrInvalidSession)
	}
	return nil
}

func sanitizeSession(data model.SessionData, now time.Time) (model.SessionData, error) {
	filtered := make([]model.StoredCookie, 0, len(data.Cookies))
	hasSession := false
	for _, c := range data.Cookies {
		if !CookieBelongsToFeishu(c.Domain) || strings.TrimSpace(c.Name) == "" || strings.TrimSpace(c.Value) == "" || (!c.Expires.IsZero() && !c.Expires.After(now)) {
			continue
		}
		if c.Path != "" && !strings.HasPrefix(c.Path, "/") {
			continue
		}
		filtered = append(filtered, c)
		if c.Name == "session" && CookieAppliesToHost(c.Domain, webHost) && cookiePathMatches(c.Path, "/messenger/") {
			hasSession = true
		}
	}
	if !hasSession {
		return model.SessionData{}, fmt.Errorf("%w: missing usable web session cookie", ErrInvalidSession)
	}
	sort.Slice(filtered, func(i, j int) bool {
		a, b := filtered[i], filtered[j]
		if a.Domain != b.Domain {
			return a.Domain < b.Domain
		}
		if a.Path != b.Path {
			return a.Path < b.Path
		}
		return a.Name < b.Name
	})
	data.Cookies = filtered
	return data, nil
}

func cookieValueForPath(cookies []model.StoredCookie, name, host, requestPath string) string {
	for _, c := range cookies {
		if c.Name == name && c.Value != "" && CookieAppliesToHost(c.Domain, host) && cookiePathMatches(c.Path, requestPath) {
			return c.Value
		}
	}
	return ""
}

func filterStorage(storage map[string]string, allowed []string) map[string]string {
	if len(storage) == 0 {
		return nil
	}
	allow := make(map[string]struct{}, len(allowed))
	for _, key := range allowed {
		allow[key] = struct{}{}
	}
	out := make(map[string]string, len(storage))
	for key, value := range storage {
		if _, ok := allow[key]; ok {
			out[key] = value
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}
