package relay

import (
	"errors"
	"syscall"
)

// connResetOS reports whether err is Windows' own words for a
// connection the other end cut, which syscall.ECONNRESET doesn't match.
func connResetOS(err error) bool {
	return errors.Is(err, syscall.WSAECONNRESET) || errors.Is(err, syscall.WSAECONNABORTED)
}
