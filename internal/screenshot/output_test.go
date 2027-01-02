package screenshot

import (
	"bytes"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

func TestWritePNGAtomicCreatesAndReplacesFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "shot.png")
	first := testPNG(t, image.Rect(0, 0, 2, 2))
	if err := WritePNGAtomic(path, first); err != nil {
		t.Fatal(err)
	}
	second := testPNG(t, image.Rect(0, 0, 3, 3))
	if err := WritePNGAtomic(path, second); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(data, second) {
		t.Fatal("file was not replaced")
	}
}

func TestWritePNGAtomicRejectsInvalidPNG(t *testing.T) {
	path := filepath.Join(t.TempDir(), "shot.png")
	if err := WritePNGAtomic(path, []byte("not png")); err == nil {
		t.Fatal("expected invalid PNG error")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("invalid PNG created a file: %v", err)
	}
}

func testPNG(t *testing.T, bounds image.Rectangle) []byte {
	t.Helper()
	var data bytes.Buffer
	if err := png.Encode(&data, image.NewRGBA(bounds)); err != nil {
		t.Fatal(err)
	}
	return data.Bytes()
}
