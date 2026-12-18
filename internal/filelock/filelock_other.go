//go:build !unix && !windows

package filelock

import "os"

// Try takes the lock on f. There are none here.
func Try(*os.File) (bool, error) { return false, ErrUnsupported }

// Unlock lets go of the lock on f.
func Unlock(*os.File) error { return nil }
