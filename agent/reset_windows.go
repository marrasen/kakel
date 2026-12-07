package agent

import (
	"errors"
	"syscall"
)

// isReset reports whether err is the other end's connection being torn
// down rather than closed. Windows resets the connections of a program
// that exits without closing them, and Go does not turn its codes for
// that into syscall.ECONNRESET.
func isReset(err error) bool {
	return errors.Is(err, syscall.WSAECONNRESET) || errors.Is(err, syscall.WSAECONNABORTED) ||
		errors.Is(err, syscall.ECONNRESET)
}
