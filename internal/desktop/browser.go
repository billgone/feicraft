package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/qiangyt/FeiCraft/internal/auth"
	"github.com/qiangyt/FeiCraft/internal/model"

	"github.com/egoist/mygo"
)

// browserObserver owns one named persistent session shared by the login window
// and every in-app SSO popup. It never exposes cookie values to page JavaScript.
type browserObserver struct {
	session *mygo.Session
	events  chan string
}

func newBrowserObserver() *browserObserver {
	return &browserObserver{session: mygo.NewSession("feishu-login-v1"), events: make(chan string, 32)}
}

func (o *browserObserver) notify() {
	select {
	case o.events <- "ready":
	default:
	}
}

func (o *browserObserver) attach(win *mygo.Window) {
	page := win.Page()
	page.OnDOMReady(func() { o.notify() })
	page.OnDidNavigate(func(string) { o.notify() })
	page.SetWindowOpenHandler(func(req mygo.WindowOpenRequest) *mygo.WindowOptions {
		if !auth.AllowedLoginOrigin(req.URL) {
			return nil
		}
		return &mygo.WindowOptions{
			Title: "Feishu sign-in", Width: req.Width, Height: req.Height,
			Page: mygo.PageOptions{Session: o.session, PreloadScript: popupReadyScript},
		}
	})
}

// Ready is bound so SSO popup documents can notify the main login observer.
// The URL is used only to check the origin and is never logged or retained.
func (o *browserObserver) Ready(rawURL string) {
	if auth.AllowedLoginOrigin(rawURL) {
		o.notify()
	}
}

const popupReadyScript = `if (window.mygo && window.mygo.call) {
  const ready = () => window.mygo.call("browserObserver.Ready", location.href).catch(() => {});
  if (document.readyState === "loading") document.addEventListener("DOMContentLoaded", ready, {once:true});
  else ready();
}`

type sessionBrowser struct {
	page     *mygo.Page
	observer *browserObserver
}

func (b sessionBrowser) URL() string           { return b.page.URL() }
func (b sessionBrowser) Events() <-chan string { return b.observer.events }
func (b sessionBrowser) Navigate(ctx context.Context, raw string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if raw != "about:blank" && !auth.AllowedLoginOrigin(raw) {
		return errors.New("navigation denied: non-Feishu origin")
	}
	if err := b.page.LoadURL(raw); err != nil {
		return fmt.Errorf("navigate login window: %w", err)
	}
	return nil
}
func (b sessionBrowser) ListCookies() ([]model.StoredCookie, error) {
	cookies, err := b.observer.session.Cookies.List(mygo.CookieFilter{})
	if err != nil {
		return nil, err
	}
	out := make([]model.StoredCookie, 0, len(cookies))
	for _, c := range cookies {
		out = append(out, model.StoredCookie{Name: c.Name, Value: c.Value, Domain: c.Domain, Path: c.Path,
			Expires: c.Expires, Secure: c.Secure, HTTPOnly: c.HTTPOnly, SameSite: string(c.SameSite)})
	}
	return out, nil
}
func (b sessionBrowser) ReadLocalStorage(ctx context.Context, keys []string) (map[string]string, error) {
	if !auth.CanReadStorage(b.URL()) {
		return nil, errors.New("localStorage read denied by origin policy")
	}
	encodedKeys, _ := json.Marshal(keys)
	code := `const keys = ` + string(encodedKeys) + `; const out = {};
	for (const key of keys) { const value = localStorage.getItem(key); if (value !== null) out[key] = value; }
	return JSON.stringify(out);`
	value, err := b.page.EvalContext(ctx, code)
	if err != nil {
		return nil, err
	}
	text, ok := value.(string)
	if !ok {
		return nil, errors.New("localStorage response was not a string")
	}
	var out map[string]string
	if err := json.Unmarshal([]byte(text), &out); err != nil {
		return nil, err
	}
	return out, nil
}

// popupBindingName lets the observer be registered without exporting its fields.
const popupBindingName = "browserObserver"

type secretVault struct{ store mygo.SecretsModule }

func newSecretVault() secretVault { return secretVault{store: mygo.Secrets.Service("feicraft")} }
func (v secretVault) Get(ctx context.Context, key string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return v.store.Get(key)
}
func (v secretVault) Set(ctx context.Context, key string, value []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if strings.ContainsRune(key, 0) {
		return errors.New("invalid credential key")
	}
	return v.store.Set(key, value)
}
func (v secretVault) Delete(ctx context.Context, key string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return v.store.Delete(key)
}
