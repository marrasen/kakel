//go:build unix

package app

import (
	"fmt"
	"io"
	"os"
	"syscall"
)

// toJournal reports whether what is printed on out is kept in a service's
// log, where others may read it: systemd's journal, which JOURNAL_STREAM
// names by its device and inode, or anything that is no terminal in a
// service of systemd's, as a file or a pipe to a logger.
func toJournal(out io.Writer) bool {
	f, ok := out.(*os.File)
	if !ok {
		return false
	}
	st, err := f.Stat()
	if err != nil {
		return false
	}
	if s, ok := st.Sys().(*syscall.Stat_t); ok && os.Getenv("JOURNAL_STREAM") == fmt.Sprintf("%d:%d", s.Dev, s.Ino) {
		return true
	}
	return os.Getenv("INVOCATION_ID") != "" && st.Mode()&os.ModeCharDevice == 0
}
