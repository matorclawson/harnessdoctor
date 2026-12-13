package main

import (
	"fmt"
	"os"
)

// refuseLegacyDirectory is an unwired preflight. It performs no migration and
// cannot fence old binaries or a path replaced after this check.
func refuseLegacyDirectory(path string) error {
	if path == "" {
		return fmt.Errorf("legacy configuration path is empty")
	}
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		// A link requires separate target and identity validation before use.
		return fmt.Errorf("legacy configuration link requires validation: %s", path)
	}
	if !info.IsDir() {
		return fmt.Errorf("legacy configuration path is not a directory: %s", path)
	}
	return fmt.Errorf("legacy configuration directory requires externally fenced migration: %s", path)
}
