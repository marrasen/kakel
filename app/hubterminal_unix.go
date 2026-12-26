//go:build unix

package app

import (
	"io"
	"os"

	"golang.org/x/sys/unix"
)

// keptSomewhere reports whether what is printed on out is kept where
// others may read it: anything but a terminal, as systemd's journal, a
// container's log, or a file. A writer that is no file is the program's
// own, and keeps nothing.
func keptSomewhere(out io.Writer) bool {
	f, ok := out.(*os.File)
	if !ok {
		return false
	}
	// Only a terminal has a size.
	_, err := unix.IoctlGetWinsize(int(f.Fd()), unix.TIOCGWINSZ)
	return err != nil
}
