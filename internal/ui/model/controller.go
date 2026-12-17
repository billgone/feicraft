// Package model contains the headless presentation controller shared by the
// native desktop shell and deterministic integration tests.
package model

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/qiangyt/FeiCraft/internal/auth"
	"github.com/qiangyt/FeiCraft/internal/feishu"
	coremodel "github.com/qiangyt/FeiCraft/internal/model"
)

const (
	initialStatus     = "Restoring session…"
	initialIdentity   = "Not signed in"
	initialTranscript = "Chat messages will appear here."
)

// Authenticator is the auth.Service surface used by the controller.
type Authenticator interface {
	Restore(context.Context) (coremodel.SessionData, error)
	Login(context.Context) (coremodel.SessionData, error)
	SignOut(context.Context) error
}

// Client is the protocol surface used by the controller. feishu.Client directly
// satisfies it; keeping this boundary narrow makes UI tests independent of I/O.
type Client interface {
	Run(context.Context) error
	Disconnect() error
	SendText(context.Context, string, string) (string, error)
	Messages() <-chan coremodel.TextMessage
	State() coremodel.ConnectionState
}

// ControllerConfig accepts explicit adapters. NewServiceController supplies the
// production auth and protocol clients used by the desktop application.
type ControllerConfig struct {
	Authenticator Authenticator
	NewClient     func(coremodel.SessionData) (Client, error)
	OnChange      func(State)
}

// State is an immutable, safe-to-display snapshot. It never contains cookies,
// tickets, endpoint URLs, or other credentials.
type State struct {
	Status       string
	Identity     string
	Transcript   string
	Draft        string
	Busy         bool
	SignedIn     bool
	Connection   coremodel.ConnectionState
	ActiveChatID string
}

// Controller serializes session and presentation transitions. Network work runs
// outside its mutex, and notifications are delivered after state is committed.
type Controller struct {
	auth     Authenticator
	factory  func(coremodel.SessionData) (Client, error)
	onChange func(State)

	ctx       context.Context
	cancel    context.CancelFunc
	runCancel context.CancelFunc

	mu         sync.Mutex
	state      State
	session    coremodel.SessionData
	client     Client
	closed     bool
	connecting bool
}

func NewController(cfg ControllerConfig) *Controller {
	ctx, cancel := context.WithCancel(context.Background())
	c := &Controller{
		auth: cfg.Authenticator, factory: cfg.NewClient, onChange: cfg.OnChange,
		ctx: ctx, cancel: cancel,
		state: State{Status: initialStatus, Identity: initialIdentity, Transcript: initialTranscript, Connection: coremodel.Disconnected},
	}
	return c
}

// NewServiceController constructs the completed auth and Feishu clients. HTTP,
// Dial, and other options are injection points for deterministic local gateways.
func NewServiceController(authOptions auth.Options, clientOptions feishu.Options) (*Controller, error) {
	service, err := auth.New(authOptions)
	if err != nil {
		return nil, err
	}
	if clientOptions.Tickets == nil {
		clientOptions.Tickets = service
	}
	if clientOptions.HTTP == nil {
		clientOptions.HTTP = authOptions.HTTP
	}
	return NewController(ControllerConfig{
		Authenticator: service,
		NewClient: func(session coremodel.SessionData) (Client, error) {
			options := clientOptions
			options.Session = session
			return feishu.New(options)
		},
	}), nil
}

// State returns the current presentation snapshot.
func (c *Controller) State() State {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.state
}

// SetChangeListener installs the native shell's notification callback.
func (c *Controller) SetChangeListener(listener func(State)) {
	c.mu.Lock()
	c.onChange = listener
	c.mu.Unlock()
}

func (c *Controller) changed() {
	c.mu.Lock()
	state, listener := c.state, c.onChange
	c.mu.Unlock()
	if listener != nil {
		listener(state)
	}
}

func (c *Controller) update(change func(*State)) {
	c.mu.Lock()
	change(&c.state)
	c.mu.Unlock()
	c.changed()
}

// Restore loads and validates persisted credentials without starting a session.
func (c *Controller) Restore(ctx context.Context) error {
	if c.auth == nil {
		c.update(func(s *State) {
			s.Busy = false
			s.Status = "Sign in to connect. Saved credentials are unavailable or expired."
		})
		return errors.New("authentication is unavailable")
	}
	c.update(func(s *State) { s.Busy = true; s.Status = "Restoring session…" })
	data, err := c.auth.Restore(ctx)
	if err != nil {
		c.update(func(s *State) {
			s.Busy = false
			s.SignedIn = false
			s.Identity = initialIdentity
			s.Status = "Sign in to connect. Saved credentials are unavailable or expired."
		})
		return err
	}
	return c.install(data)
}

// Login runs the QR sign-in flow and persists the validated session.
func (c *Controller) Login(ctx context.Context) error {
	if c.auth == nil {
		return errors.New("authentication is unavailable")
	}
	return c.LoginWith(ctx, c.auth.Login)
}

// LoginWith lets the desktop adapter supply the QR login flow while its
// dedicated native login window shows the QR code and status transitions.
func (c *Controller) LoginWith(ctx context.Context, login func(context.Context) (coremodel.SessionData, error)) error {
	if login == nil {
		return errors.New("login flow is unavailable")
	}
	c.update(func(s *State) { s.Busy = true; s.Status = "Scan the QR code in the login window to sign in." })
	data, err := login(ctx)
	if err != nil {
		c.update(func(s *State) {
			s.Busy = false
			if ctx.Err() == nil {
				s.Status = "Sign-in did not complete. Please try again."
			}
		})
		return err
	}
	return c.install(data)
}

func (c *Controller) install(data coremodel.SessionData) error {
	client, err := c.newClient(data)
	if err != nil {
		c.update(func(s *State) { s.Busy = false; s.Status = "Session needs a fresh sign-in." })
		return err
	}
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		_ = client.Disconnect()
		return context.Canceled
	}
	c.session = data
	c.client = client
	identity := strings.TrimSpace(data.User.Name)
	if identity == "" {
		identity = "Signed in"
	}
	c.state.SignedIn = true
	c.state.Identity = identity
	c.state.Busy = false
	c.state.Status = "Signed in. Connect when ready."
	c.state.Connection = coremodel.Disconnected
	c.state.ActiveChatID = ""
	c.mu.Unlock()
	c.changed()
	go c.consume(client)
	return nil
}

func (c *Controller) newClient(data coremodel.SessionData) (Client, error) {
	if c.factory == nil {
		return nil, errors.New("message client is unavailable")
	}
	client, err := c.factory(data)
	if err != nil {
		return nil, err
	}
	if client == nil {
		return nil, errors.New("message client is unavailable")
	}
	return client, nil
}

func (c *Controller) consume(client Client) {
	for {
		select {
		case <-c.ctx.Done():
			return
		case msg, ok := <-client.Messages():
			if !ok {
				return
			}
			c.mu.Lock()
			if c.client != client {
				c.mu.Unlock()
				continue
			}
			state := client.State()
			if msg.ChatID != "" {
				c.state.ActiveChatID = msg.ChatID
			}
			prefix := ""
			if c.state.Transcript != initialTranscript {
				prefix = c.state.Transcript + "\n"
			}
			c.state.Transcript = prefix + msg.SenderID + ": " + msg.Text
			c.state.Connection = state
			c.mu.Unlock()
			c.changed()
		}
	}
}

// Connect creates a fresh protocol client because Disconnect is terminal for a
// feishu.Client. Run remains active until disconnect, sign-out, or application exit.
func (c *Controller) Connect(ctx context.Context) error {
	c.mu.Lock()
	if !c.state.SignedIn || c.client == nil {
		c.mu.Unlock()
		return errors.New("sign in first")
	}
	if c.state.Connection == coremodel.Connected || c.state.Connection == coremodel.Connecting {
		c.mu.Unlock()
		return nil
	}
	session := c.session
	c.mu.Unlock()
	client, err := c.newClient(session)
	if err != nil {
		c.update(func(s *State) { s.Busy = false; s.Status = "Session needs a fresh sign-in." })
		return err
	}
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		_ = client.Disconnect()
		return context.Canceled
	}
	if c.client != nil && c.client != client {
		_ = c.client.Disconnect()
	}
	if c.runCancel != nil {
		c.runCancel()
	}
	runCtx, cancel := context.WithCancel(c.ctx)
	c.runCancel = cancel
	c.client = client
	c.state.Busy = true
	c.state.Status = "Connecting to Feishu…"
	c.state.Connection = coremodel.Connecting
	c.connecting = true
	c.mu.Unlock()
	c.changed()
	go c.consume(client)
	go c.monitor(runCtx, client)

	go func() {
		err := client.Run(runCtx)
		cancel()
		if runCtx.Err() != nil {
			return
		}
		c.mu.Lock()
		current := c.client == client
		if current {
			c.connecting = false
			c.state.Busy = false
			c.state.Connection = coremodel.Disconnected
			c.state.Status = "Disconnected. You can reconnect."
		}
		c.mu.Unlock()
		if current {
			c.changed()
		}
		_ = err // Protocol errors are intentionally not exposed as raw strings.
	}()
	return nil
}

// monitor reflects protocol connection transitions even when no message arrives.
func (c *Controller) monitor(ctx context.Context, client Client) {
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			state := client.State()
			c.mu.Lock()
			current := c.client == client
			changed := current && (c.state.Connection != state || (state == coremodel.Connected && c.connecting))
			if changed {
				c.state.Connection = state
				if state == coremodel.Connected {
					c.connecting = false
					c.state.Busy = false
					c.state.Status = "Connected."
				}
			}
			c.mu.Unlock()
			if changed {
				c.changed()
			}
		}
	}
}

// SetDraft updates the native composer.
func (c *Controller) SetDraft(text string) error {
	c.update(func(s *State) { s.Draft = text })
	return nil
}

// Send transmits the trimmed draft to the active P2P conversation.
func (c *Controller) Send(ctx context.Context) error {
	c.mu.Lock()
	client := c.client
	chatID := c.state.ActiveChatID
	text := strings.TrimSpace(c.state.Draft)
	connected := client != nil && client.State() == coremodel.Connected && chatID != ""
	c.mu.Unlock()
	if !connected {
		return errors.New("connect and select a P2P conversation before sending")
	}
	if text == "" {
		return errors.New("message text is required")
	}
	c.mu.Lock()
	if c.state.Busy {
		c.mu.Unlock()
		return errors.New("another operation is in progress")
	}
	c.state.Busy = true
	c.state.Status = "Sending…"
	c.mu.Unlock()
	c.changed()
	if _, err := client.SendText(ctx, chatID, text); err != nil {
		c.update(func(s *State) { s.Busy = false; s.Status = "Message was not sent." })
		return errors.New("message was not sent")
	}
	c.update(func(s *State) {
		prefix := ""
		if s.Transcript != initialTranscript {
			prefix = s.Transcript + "\n"
		}
		s.Transcript = prefix + "You: " + text
		s.Draft = ""
		s.Busy = false
		s.Status = "Message sent."
	})
	return nil
}

// Disconnect closes the active websocket and records the terminal UI state.
func (c *Controller) Disconnect() error {
	c.mu.Lock()
	client := c.client
	cancel := c.runCancel
	c.runCancel = nil
	c.connecting = false
	c.state.Busy = false
	c.state.Connection = coremodel.Disconnected
	c.state.Status = "Disconnected."
	c.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	var err error
	if client != nil {
		err = client.Disconnect()
	}
	c.changed()
	return err
}

// SignOut disconnects, clears persisted credentials, and resets presentation.
func (c *Controller) SignOut(ctx context.Context) error {
	if err := c.Disconnect(); err != nil {
		return err
	}
	if c.auth == nil {
		return errors.New("authentication is unavailable")
	}
	if err := c.auth.SignOut(ctx); err != nil {
		c.update(func(s *State) { s.Status = "Could not clear saved credentials." })
		return err
	}
	c.mu.Lock()
	c.client = nil
	c.session = coremodel.SessionData{}
	c.state.SignedIn = false
	c.state.Identity = initialIdentity
	c.state.Transcript = initialTranscript
	c.state.Draft = ""
	c.state.ActiveChatID = ""
	c.state.Status = "Signed out."
	c.mu.Unlock()
	c.changed()
	return nil
}

// SmokeTest validates the controller without authentication or network access.
func (c *Controller) SmokeTest() error {
	if c == nil {
		return fmt.Errorf("application state is not initialized")
	}
	c.update(func(s *State) {
		prefix := ""
		if s.Transcript != initialTranscript {
			prefix = s.Transcript + "\n"
		}
		s.Transcript = prefix + "You: smoke"
		s.Draft = ""
	})
	return nil
}

// Close releases background work. It is safe to call more than once.
func (c *Controller) Close() error {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil
	}
	c.closed = true
	client := c.client
	cancel := c.runCancel
	c.runCancel = nil
	c.mu.Unlock()
	c.cancel()
	if cancel != nil {
		cancel()
	}
	if client != nil {
		return client.Disconnect()
	}
	return nil
}
