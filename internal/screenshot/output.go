package screenshot

import (
	"bytes"
	"fmt"
	"image/png"
	"os"
	"path/filepath"
)

// WritePNGAtomic validates and writes PNG bytes through a same-directory
// temporary file, then atomically replaces the destination.
func WritePNGAtomic(path string, data []byte) error {
	if path == "" {
		return fmt.Errorf("screenshot: output path is empty")
	}
	if _, err := png.Decode(bytes.NewReader(data)); err != nil {
		return fmt.Errorf("screenshot: invalid PNG: %w", err)
	}
	dir := filepath.Dir(path)
	temp, err := os.CreateTemp(dir, ".screenshot-*.png")
	if err != nil {
		return err
	}
	tempPath := temp.Name()
	defer os.Remove(tempPath)
	if err := temp.Chmod(0o600); err != nil {
		_ = temp.Close()
		return err
	}
	if _, err := temp.Write(data); err != nil {
		_ = temp.Close()
		return err
	}
	if err := temp.Sync(); err != nil {
		_ = temp.Close()
		return err
	}
	if err := temp.Close(); err != nil {
		return err
	}
	return replaceFile(tempPath, path)
}
