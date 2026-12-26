// Package filelock takes a lock on an open file that other processes, and
// other opens of the file in this one, see: one at a time holds it. The
// system lets go of it when the file is closed, however the process ends, so
// one that dies leaves nothing locked.
//
// It holds nobody up from reading or writing the file: only those who ask
// for the lock too.
package filelock

import "errors"

// ErrUnsupported says the system, or the disk the file is on, has no such
// locks.
var ErrUnsupported = errors.New("filelock: no locks here")
