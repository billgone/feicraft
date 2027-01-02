//go:build linux

package screencapture

import "os"

func NewBackend() (Backend, WindowRecognizer, error) {
	if os.Getenv("XDG_SESSION_TYPE") == "wayland" {
		return NewWaylandBackend(), unsupportedRecognizer{}, nil
	}
	return NewKbinaniBackend(), NewX11Recognizer(), nil
}
