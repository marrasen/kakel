//go:build !windows

package relay

// connResetOS is cutShort's check for an OS whose own words for a cut
// connection syscall.ECONNRESET and syscall.EPIPE don't match: there is
// none here.
func connResetOS(error) bool { return false }
