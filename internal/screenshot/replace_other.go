//go:build !windows

package screenshot

import "os"

func replaceFile(source, destination string) error {
	return os.Rename(source, destination)
}
