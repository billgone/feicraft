package screencapture

import (
	"bytes"
	"image"
	"image/draw"
	"image/png"
)

func decodeAndCrop(data []byte, bounds image.Rectangle) (*image.RGBA, error) {
	source, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, ErrCaptureFailed
	}
	sourceBounds := source.Bounds()
	crop := intersect(bounds, sourceBounds)
	if crop.Empty() || crop != bounds {
		return nil, ErrCaptureFailed
	}
	output := image.NewRGBA(image.Rect(0, 0, crop.Dx(), crop.Dy()))
	draw.Draw(output, output.Bounds(), source, crop.Min, draw.Src)
	return output, nil
}

func pngRGBA(data []byte) (*image.RGBA, error) {
	source, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, ErrCaptureFailed
	}
	output := image.NewRGBA(source.Bounds())
	draw.Draw(output, output.Bounds(), source, source.Bounds().Min, draw.Src)
	return output, nil
}

func intersect(a, b image.Rectangle) image.Rectangle {
	if a.Empty() || b.Empty() {
		return image.Rectangle{}
	}
	rect := image.Rectangle{
		Min: image.Pt(max(a.Min.X, b.Min.X), max(a.Min.Y, b.Min.Y)),
		Max: image.Pt(min(a.Max.X, b.Max.X), min(a.Max.Y, b.Max.Y)),
	}
	if rect.Empty() {
		return image.Rectangle{}
	}
	return rect
}
