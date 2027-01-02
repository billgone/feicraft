package model

import (
	"bytes"
	"fmt"
	"image/png"
	"strings"
)

// ComposerSource identifies the exact editor that owns an image draft.
type ComposerSource struct {
	AccountID  string
	ChatID     string
	EditorKind string
	ReplyID    string
	Generation uint64
}

func (s ComposerSource) Key() string {
	return strings.Join([]string{s.AccountID, s.ChatID, s.EditorKind, s.ReplyID, fmt.Sprint(s.Generation)}, "\x00")
}

// ComposerImage is an in-memory PNG draft. It is intentionally not persisted.
type ComposerImage struct {
	PNG      []byte
	Name     string
	MIME     string
	Width    int
	Height   int
	Revision uint64
	Source   ComposerSource
}

func (i ComposerImage) Validate() error {
	if i.Source.AccountID == "" || i.Source.ChatID == "" || i.Source.EditorKind == "" {
		return fmt.Errorf("composer image source is incomplete")
	}
	if i.MIME != "image/png" {
		return fmt.Errorf("composer image MIME must be image/png")
	}
	if i.Name == "" || !strings.HasSuffix(strings.ToLower(i.Name), ".png") {
		return fmt.Errorf("composer image name must end in .png")
	}
	if len(i.PNG) == 0 {
		return fmt.Errorf("composer image is empty")
	}
	config, err := png.DecodeConfig(bytes.NewReader(i.PNG))
	if err != nil {
		return fmt.Errorf("composer image is not a PNG: %w", err)
	}
	if config.Width != i.Width || config.Height != i.Height {
		return fmt.Errorf("composer image dimensions do not match PNG")
	}
	return nil
}
