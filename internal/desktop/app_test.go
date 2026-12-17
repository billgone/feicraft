package desktop

import (
	"context"
	"testing"
)

func TestRestoreBrowserAllowsOnlySignOutNavigation(t *testing.T) {
	b := restoreBrowser{observer: newBrowserObserver()}
	if err := b.Navigate(context.Background(), "about:blank"); err != nil {
		t.Fatalf("sign-out navigation failed: %v", err)
	}
	if err := b.Navigate(context.Background(), "https://open-dev.feishu.cn/messenger/"); err == nil {
		t.Fatal("restore browser allowed login navigation")
	}
	if _, err := b.ListCookies(); err == nil {
		t.Fatal("restore browser exposed cookies without a login window")
	}
}

func TestBrowserObserverAcceptsOnlyAllowedLoginOrigins(t *testing.T) {
	o := newBrowserObserver()
	defer close(o.events)
	o.Ready("https://open-dev.feishu.cn/messenger/")
	select {
	case <-o.events:
	default:
		t.Fatal("allowed Feishu origin did not notify observer")
	}
	o.Ready("https://example.com/")
	select {
	case <-o.events:
		t.Fatal("external origin notified observer")
	default:
	}
}
