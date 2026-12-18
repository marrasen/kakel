package app

import (
	"io"
	"os"

	"golang.org/x/sys/windows"
)

// keptSomewhere reports whether what is printed on out is kept where
// others may read it: anything but a terminal, as a file. A writer that
// is no file is the program's own, and keeps nothing.
func keptSomewhere(out io.Writer) bool {
	f, ok := out.(*os.File)
	if !ok {
		return false
	}
	var mode uint32
	return windows.GetConsoleMode(windows.Handle(f.Fd()), &mode) != nil
}
