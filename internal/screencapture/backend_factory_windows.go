//go:build windows

package screencapture

func NewBackend() (Backend, WindowRecognizer, error) {
	return NewKbinaniBackend(), NewWindowsRecognizer(), nil
}
