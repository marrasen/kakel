//go:build !unix

package app

import "io"

// toJournal reports whether what is printed on out is kept in a service's
// log: systemd's, which this system doesn't have.
func toJournal(io.Writer) bool { return false }
