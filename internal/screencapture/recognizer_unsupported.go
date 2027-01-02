package screencapture

import (
	"context"
	"image"
)

type unsupportedRecognizer struct{}

func (unsupportedRecognizer) Windows(context.Context) ([]Window, error) {
	return nil, ErrUnsupported
}

func (unsupportedRecognizer) WindowAt(context.Context, image.Point) (Window, error) {
	return Window{}, ErrUnsupported
}
