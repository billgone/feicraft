//go:build darwin

package screencapture

func NewBackend() (Backend, WindowRecognizer, error) {
	return NewDarwinBackend(), NewDarwinRecognizer(), nil
}
