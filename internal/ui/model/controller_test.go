package model

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	coremodel "github.com/qiangyt/FeiCraft/internal/model"
)

type fakeAuth struct {
	mu        sync.Mutex
	data      coremodel.SessionData
	restore   error
	login     error
	saved     coremodel.SessionData
	signedOut bool
}

func (f *fakeAuth) Restore(context.Context) (coremodel.SessionData, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.data, f.restore
}
func (f *fakeAuth) Login(context.Context) (coremodel.SessionData, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.login == nil {
		f.saved = f.data
	}
	return f.data, f.login
}
func (f *fakeAuth) SignOut(context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.signedOut = true
	f.data = coremodel.SessionData{}
	return nil
}

type fakeChat struct {
	messages     chan coremodel.TextMessage
	state        coremodel.ConnectionState
	mu           sync.Mutex
	ran          chan struct{}
	done         chan struct{}
	once         sync.Once
	sent         []string
	disconnected bool
}

func newFakeChat() *fakeChat {
	return &fakeChat{messages: make(chan coremodel.TextMessage, 4), ran: make(chan struct{}), done: make(chan struct{})}
}
func (f *fakeChat) Run(context.Context) error {
	f.once.Do(func() { close(f.ran) })
	<-f.done
	return context.Canceled
}
func (f *fakeChat) Disconnect() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.disconnected = true
	f.state = coremodel.Disconnected
	select {
	case <-f.done:
	default:
		close(f.done)
	}
	return nil
}
func (f *fakeChat) SendText(_ context.Context, chatID, text string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sent = append(f.sent, chatID+"|"+text)
	return "om_sent", nil
}
func (f *fakeChat) Messages() <-chan coremodel.TextMessage { return f.messages }
func (f *fakeChat) State() coremodel.ConnectionState {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.state
}

func validSession() coremodel.SessionData {
	return coremodel.SessionData{User: coremodel.User{ID: "ou_self", Name: "Test User"}}
}

func TestRestoreMissingCredentialsShowsSignedOutState(t *testing.T) {
	a := &fakeAuth{restore: errors.New("missing")}
	c := NewController(ControllerConfig{Authenticator: a})
	defer c.Close()
	if err := c.Restore(context.Background()); err == nil {
		t.Fatal("Restore succeeded with missing credentials")
	}
	s := c.State()
	if s.SignedIn || s.Busy || s.Identity != "Not signed in" {
		t.Fatalf("unexpected signed-out state: %+v", s)
	}
	if s.Status != "Sign in to connect. Saved credentials are unavailable or expired." {
		t.Fatalf("status = %q", s.Status)
	}
}

func TestRestoreAndLoginInstallUsableClients(t *testing.T) {
	for _, tc := range []struct {
		name  string
		login bool
	}{
		{name: "restore"},
		{name: "login", login: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			chat := newFakeChat()
			a := &fakeAuth{data: validSession()}
			c := NewController(ControllerConfig{Authenticator: a, NewClient: func(coremodel.SessionData) (Client, error) { return chat, nil }})
			defer c.Close()
			var err error
			if tc.login {
				err = c.Login(context.Background())
			} else {
				err = c.Restore(context.Background())
			}
			if err != nil {
				t.Fatal(err)
			}
			s := c.State()
			if !s.SignedIn || s.Identity != "Test User" || s.Status != "Signed in. Connect when ready." {
				t.Fatalf("signed-in state = %+v", s)
			}
		})
	}
}

func TestReceiveSendDisconnectAndSignOutLifecycle(t *testing.T) {
	ctx := context.Background()
	chat := newFakeChat()
	a := &fakeAuth{data: validSession()}
	c := NewController(ControllerConfig{Authenticator: a, NewClient: func(coremodel.SessionData) (Client, error) { return chat, nil }})
	defer c.Close()
	if err := c.Restore(ctx); err != nil {
		t.Fatal(err)
	}
	if err := c.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	chat.mu.Lock()
	chat.state = coremodel.Connected
	chat.mu.Unlock()
	waitFor(t, c, func(s State) bool { return s.Connection == coremodel.Connected && !s.Busy })
	chat.messages <- coremodel.TextMessage{SenderID: "ou_friend", ChatID: "oc_active", Text: "hello"}
	waitFor(t, c, func(s State) bool { return s.ActiveChatID == "oc_active" })
	if err := c.SetDraft("reply"); err != nil {
		t.Fatal(err)
	}
	if err := c.Send(ctx); err != nil {
		t.Fatal(err)
	}
	chat.mu.Lock()
	got := append([]string(nil), chat.sent...)
	chat.mu.Unlock()
	if len(got) != 1 || got[0] != "oc_active|reply" {
		t.Fatalf("sent = %v", got)
	}
	s := c.State()
	if s.Draft != "" || s.Status != "Message sent." || s.Transcript != "ou_friend: hello\nYou: reply" {
		t.Fatalf("state after send = %+v", s)
	}
	if err := c.Disconnect(); err != nil {
		t.Fatal(err)
	}
	if s := c.State(); s.Connection != coremodel.Disconnected || s.Status != "Disconnected." {
		t.Fatalf("state after disconnect = %+v", s)
	}
	if err := c.SignOut(ctx); err != nil {
		t.Fatal(err)
	}
	if s := c.State(); s.SignedIn || s.Identity != "Not signed in" || s.Transcript == "" {
		t.Fatalf("state after sign out = %+v", s)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.signedOut {
		t.Fatal("auth SignOut was not called")
	}
}

func TestSendRequiresActiveConversationAndConnectedClient(t *testing.T) {
	c := NewController(ControllerConfig{Authenticator: &fakeAuth{data: validSession()}, NewClient: func(coremodel.SessionData) (Client, error) { return newFakeChat(), nil }})
	defer c.Close()
	if err := c.Restore(context.Background()); err != nil {
		t.Fatal(err)
	}
	_ = c.SetDraft("hello")
	if err := c.Send(context.Background()); err == nil {
		t.Fatal("Send succeeded while disconnected")
	}
}

func TestSmokeTestDoesNotTouchAuthenticator(t *testing.T) {
	a := &fakeAuth{restore: errors.New("must not be called")}
	c := NewController(ControllerConfig{Authenticator: a})
	defer c.Close()
	if err := c.SmokeTest(); err != nil {
		t.Fatal(err)
	}
}

func waitFor(t *testing.T, c *Controller, predicate func(State) bool) {
	t.Helper()
	deadline := time.NewTimer(3 * time.Second)
	defer deadline.Stop()
	ticker := time.NewTicker(time.Millisecond)
	defer ticker.Stop()
	for {
		if predicate(c.State()) {
			return
		}
		select {
		case <-deadline.C:
			t.Fatalf("condition not reached; last state: %+v", c.State())
		case <-ticker.C:
		}
	}
}
