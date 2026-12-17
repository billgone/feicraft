// Package model contains shared, non-secret-bearing public application types.
package model

import (
	"context"
	"time"
)

// User is the identity returned by Feishu's web user endpoint.
type User struct {
	ID   string `json:"id"`
	Name string `json:"name,omitempty"`
}

// StoredCookie is one cookie of the signed-in web session (QR sign-in or
// restored credentials). It deliberately has no String or GoString method:
// credentials must never be logged.
type StoredCookie struct {
	Name     string    `json:"name"`
	Value    string    `json:"value"`
	Domain   string    `json:"domain"`
	Path     string    `json:"path"`
	Expires  time.Time `json:"expires,omitempty"`
	Secure   bool      `json:"secure"`
	HTTPOnly bool      `json:"http_only"`
	SameSite string    `json:"same_site,omitempty"`
}

// SessionData is the JSON payload persisted in the operating system's secret store.
type SessionData struct {
	Cookies   []StoredCookie    `json:"cookies"`
	Storage   map[string]string `json:"local_storage,omitempty"`
	DeviceID  string            `json:"device_id,omitempty"`
	CSRFToken string            `json:"csrf_token,omitempty"`
	AppKey    string            `json:"app_key,omitempty"`
	WebAppID  string            `json:"web_app_id,omitempty"`
	User      User              `json:"user"`
	SavedAt   time.Time         `json:"saved_at"`
}

// TextMessage is the only message kind supported by the Phase 0 web client.
type TextMessage struct {
	ID        string    `json:"id"`
	ChatID    string    `json:"chat_id"`
	SenderID  string    `json:"sender_id"`
	Text      string    `json:"text"`
	CreatedAt time.Time `json:"created_at"`
	P2P       bool      `json:"p2p"`
}

// ConnectionState is safe to display; it contains no endpoint query or credentials.
type ConnectionState string

const (
	Disconnected ConnectionState = "disconnected"
	Connecting   ConnectionState = "connecting"
	Connected    ConnectionState = "connected"
)

// ChatService is the UI-facing contract, kept small to make protocol and UI tests easy.
type ChatService interface {
	Restore(ctx context.Context) error
	Connect(ctx context.Context) error
	Disconnect() error
	SendText(ctx context.Context, chatID, text string) (string, error)
	Messages() <-chan TextMessage
	State() ConnectionState
}
