package screencapture

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"testing"
)

func TestDecodeAndCropUsesPhysicalRectangle(t *testing.T) {
	source := image.NewRGBA(image.Rect(0, 0, 4, 3))
	for y := 0; y < 3; y++ {
		for x := 0; x < 4; x++ {
			source.SetRGBA(x, y, color.RGBA{R: uint8(x * 40), G: uint8(y * 40), B: 0, A: 255})
		}
	}
	var encoded bytes.Buffer
	if err := png.Encode(&encoded, source); err != nil {
		t.Fatal(err)
	}
	cropped, err := decodeAndCrop(encoded.Bytes(), image.Rect(1, 1, 3, 3))
	if err != nil {
		t.Fatal(err)
	}
	if cropped.Bounds() != image.Rect(0, 0, 2, 2) {
		t.Fatalf("bounds = %v", cropped.Bounds())
	}
	if got := cropped.RGBAAt(0, 0); got != source.RGBAAt(1, 1) {
		t.Fatalf("pixel = %#v, want %#v", got, source.RGBAAt(1, 1))
	}
}

func TestDecodeAndCropRejectsOutsideImage(t *testing.T) {
	source := image.NewRGBA(image.Rect(0, 0, 2, 2))
	var encoded bytes.Buffer
	if err := png.Encode(&encoded, source); err != nil {
		t.Fatal(err)
	}
	if _, err := decodeAndCrop(encoded.Bytes(), image.Rect(1, 1, 3, 3)); err == nil {
		t.Fatal("expected crop error")
	}
}
