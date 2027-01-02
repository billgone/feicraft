//go:build linux

package screencapture

import (
	"context"
	"encoding/binary"
	"errors"
	"image"
	"strings"

	"github.com/jezek/xgb"
	"github.com/jezek/xgb/xproto"
)

type x11Window struct {
	Window
}

// X11Recognizer resolves top-level X11 windows from EWMH stacking order.
type X11Recognizer struct{}

func NewX11Recognizer() *X11Recognizer { return &X11Recognizer{} }

func (*X11Recognizer) Windows(ctx context.Context) ([]Window, error) {
	windows, err := x11Windows(ctx)
	if err != nil {
		return nil, err
	}
	result := make([]Window, 0, len(windows))
	for _, window := range windows {
		result = append(result, window.Window)
	}
	return result, nil
}

func (*X11Recognizer) WindowAt(ctx context.Context, point image.Point) (Window, error) {
	windows, err := x11Windows(ctx)
	if err != nil {
		return Window{}, err
	}
	return x11WindowAt(windows, point)
}

func x11Windows(ctx context.Context) ([]x11Window, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	connection, err := xgb.NewConn()
	if err != nil {
		return nil, ErrUnsupported
	}
	defer connection.Close()
	setup := xproto.Setup(connection)
	screen := setup.DefaultScreen(connection)
	if screen == nil {
		return nil, ErrUnsupported
	}
	ids, err := x11Stacking(connection, screen.Root)
	if err != nil {
		return nil, err
	}
	windows := make([]x11Window, 0, len(ids))
	for _, id := range ids {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		geometry, err := xproto.GetGeometry(connection, xproto.Drawable(id)).Reply()
		if err != nil || geometry == nil || geometry.Width == 0 || geometry.Height == 0 {
			continue
		}
		title := x11WindowTitle(connection, id)
		if title == "" {
			continue
		}
		bounds := image.Rect(int(geometry.X), int(geometry.Y), int(geometry.X)+int(geometry.Width), int(geometry.Y)+int(geometry.Height))
		windows = append(windows, x11Window{Window: Window{
			ID: uintptr(id), Title: title, Bounds: bounds, Scale: 1, Visible: true,
		}})
	}
	for index := range windows {
		center := windows[index].Bounds.Min.Add(windows[index].Bounds.Size().Div(2))
		for earlier := 0; earlier < index; earlier++ {
			if center.In(windows[earlier].Bounds) {
				windows[index].Occluded = true
				break
			}
		}
	}
	if len(windows) == 0 {
		return nil, ErrUnsupported
	}
	return windows, nil
}

func x11Stacking(connection *xgb.Conn, root xproto.Window) ([]xproto.Window, error) {
	atom, err := xproto.InternAtom(connection, true, uint16(len("_NET_CLIENT_LIST_STACKING")), "_NET_CLIENT_LIST_STACKING").Reply()
	if err != nil {
		return nil, ErrCaptureFailed
	}
	if atom.Atom != 0 {
		property, err := xproto.GetProperty(connection, false, root, atom.Atom, 0, 0, 0).Reply()
		if err == nil && property != nil && property.Format == 32 {
			if ids := x11WindowIDs(property.Value); len(ids) > 0 {
				return ids, nil
			}
		}
	}
	tree, err := xproto.QueryTree(connection, root).Reply()
	if err != nil || tree == nil {
		return nil, ErrCaptureFailed
	}
	ids := make([]xproto.Window, len(tree.Children))
	for index := range tree.Children {
		ids[len(tree.Children)-1-index] = tree.Children[index]
	}
	return ids, nil
}

func x11WindowTitle(connection *xgb.Conn, window xproto.Window) string {
	for _, name := range []string{"_NET_WM_NAME", "WM_NAME"} {
		atom, err := xproto.InternAtom(connection, true, uint16(len(name)), name).Reply()
		if err != nil || atom.Atom == 0 {
			continue
		}
		property, err := xproto.GetProperty(connection, false, window, atom.Atom, 0, 0, 0).Reply()
		if err == nil && property != nil && len(property.Value) > 0 {
			return strings.TrimRight(string(property.Value), "\x00")
		}
	}
	return ""
}

func x11WindowIDs(value []byte) []xproto.Window {
	if len(value) == 0 || len(value)%4 != 0 {
		return nil
	}
	ids := make([]xproto.Window, 0, len(value)/4)
	for offset := 0; offset < len(value); offset += 4 {
		ids = append(ids, xproto.Window(binary.NativeEndian.Uint32(value[offset:offset+4])))
	}
	return ids
}

func x11WindowAt(windows []x11Window, point image.Point) (Window, error) {
	for _, window := range windows {
		if point.In(window.Bounds) {
			return window.Window, nil
		}
	}
	return Window{}, errors.New("screencapture: no X11 window at point")
}
