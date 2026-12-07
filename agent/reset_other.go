//go:build !windows

package agent

import (
	"errors"
	"syscall"
)

// isReset reports whether err is the other end's connection being torn
// down rather than closed.
func isReset(err error) bool {
	return errors.Is(err, syscall.ECONNRESET) || errors.Is(err, syscall.ECONNABORTED)
}
