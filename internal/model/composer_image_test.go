package model

import (
	"bytes"
	"image"
	"image/png"
	"testing"
)

func TestComposerImageValidate(t *testing.T) {
	pngData := composerTestPNG(t, 3, 2)
	image := ComposerImage{
		PNG: pngData, Name: "shot.png", MIME: "image/png", Width: 3, Height: 2,
		Source: ComposerSource{AccountID: "a", ChatID: "c", EditorKind: "main"},
	}
	if err := image.Validate(); err != nil {
		t.Fatal(err)
	}
	image.MIME = "image/jpeg"
	if err := image.Validate(); err == nil {
		t.Fatal("expected MIME mismatch")
	}
}

func TestComposerImageValidateRejectsDimensionsMismatch(t *testing.T) {
	image := ComposerImage{
		PNG: composerTestPNG(t, 3, 2), Name: "shot.png", MIME: "image/png", Width: 4, Height: 2,
		Source: ComposerSource{AccountID: "a", ChatID: "c", EditorKind: "main"},
	}
	if err := image.Validate(); err == nil {
		t.Fatal("expected dimension mismatch")
	}
}

func TestComposerSourceKeySeparatesEditors(t *testing.T) {
	base := ComposerSource{AccountID: "a", ChatID: "c", EditorKind: "main"}
	reply := base
	reply.EditorKind = "reply"
	reply.ReplyID = "m"
	if base.Key() == reply.Key() {
		t.Fatal("main and reply sources must differ")
	}
}

func composerTestPNG(t *testing.T, width, height int) []byte {
	t.Helper()
	var data bytes.Buffer
	if err := png.Encode(&data, image.NewRGBA(image.Rect(0, 0, width, height))); err != nil {
		t.Fatal(err)
	}
	return data.Bytes()
}
