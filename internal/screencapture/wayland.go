//go:build linux

package screencapture

import (
	"context"
	"fmt"
	"image"
	"net/url"
	"os"
	"sync/atomic"

	"github.com/godbus/dbus/v5"
)

// WaylandBackend uses the XDG Desktop Portal Screenshot API. Portal capture is
// intentionally explicit: unsupported portals and user cancellation are errors.
type WaylandBackend struct {
	token atomic.Uint64
}

func NewWaylandBackend() *WaylandBackend { return &WaylandBackend{} }

func (*WaylandBackend) Displays(context.Context) ([]Display, error) {
	return nil, ErrUnsupported
}

func (b *WaylandBackend) CaptureRect(ctx context.Context, bounds image.Rectangle) (*image.RGBA, error) {
	data, err := b.capturePortal(ctx, false)
	if err != nil {
		return nil, err
	}
	return decodeAndCrop(data, bounds)
}

func (b *WaylandBackend) CaptureInteractive(ctx context.Context) (*image.RGBA, error) {
	data, err := b.capturePortal(ctx, true)
	if err != nil {
		return nil, err
	}
	decoded, err := pngRGBA(data)
	if err != nil {
		return nil, err
	}
	return decoded, nil
}

func (b *WaylandBackend) capturePortal(ctx context.Context, interactive bool) ([]byte, error) {
	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnsupported, err)
	}
	defer conn.Close()
	options := map[string]dbus.Variant{
		"modal":        dbus.MakeVariant(false),
		"interactive":  dbus.MakeVariant(interactive),
		"handle_token": dbus.MakeVariant(b.token.Add(1)),
	}
	object := conn.Object("org.freedesktop.portal.Desktop", dbus.ObjectPath("/org/freedesktop/portal/desktop"))
	call := object.CallWithContext(ctx, "org.freedesktop.portal.Screenshot.Screenshot", 0, "", options)
	var requestPath dbus.ObjectPath
	if err := call.Store(&requestPath); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnsupported, err)
	}
	messages := make(chan *dbus.Message, 8)
	conn.Eavesdrop(messages)
	for {
		select {
		case message := <-messages:
			if message == nil {
				return nil, ErrCaptureFailed
			}
			path, ok := message.Headers[dbus.FieldPath]
			if !ok {
				continue
			}
			value, ok := path.Value().(dbus.ObjectPath)
			if !ok || value != requestPath {
				continue
			}
			for _, body := range message.Body {
				fields, ok := body.(map[string]dbus.Variant)
				if !ok {
					continue
				}
				uriValue, ok := fields["uri"]
				if !ok {
					return nil, ErrCancelled
				}
				uri, ok := uriValue.Value().(string)
				if !ok {
					return nil, ErrCaptureFailed
				}
				return readPortalFile(uri)
			}
		case <-ctx.Done():
			return nil, portalContextError(ctx)
		}
	}
}

func portalContextError(ctx context.Context) error {
	if ctx.Err() == context.DeadlineExceeded {
		return ErrTimeout
	}
	return ctx.Err()
}

func readPortalFile(uri string) ([]byte, error) {
	parsed, err := url.Parse(uri)
	if err != nil || parsed.Scheme != "file" {
		return nil, ErrCaptureFailed
	}
	data, err := os.ReadFile(parsed.Path)
	if err != nil {
		return nil, ErrCaptureFailed
	}
	_ = os.Remove(parsed.Path)
	return data, nil
}
