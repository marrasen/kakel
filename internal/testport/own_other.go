//go:build !unix

package testport

import (
	"fmt"
	"os"
)

// ownDir makes the folder of the locks, in this user's own temp folder.
func ownDir() error {
	if err := os.MkdirAll(lockDir, 0o700); err != nil {
		return fmt.Errorf("make the folder of the test ports' locks: %w", err)
	}
	return nil
}
