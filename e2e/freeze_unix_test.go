//go:build !windows

package e2e_test

import (
	"os"
	"syscall"
)

// freeze stops p dead, as a laptop asleep stops, and thaw wakes it.
func freeze(p *os.Process) error { return p.Signal(syscall.SIGSTOP) }
func thaw(p *os.Process) error   { return p.Signal(syscall.SIGCONT) }
