//go:build unix

package jail

import (
	"io/fs"
	"os"
	"syscall"
)

// links is how many names the open file f has, is as it was read.
func links(_ *os.File, is fs.FileInfo) uint64 {
	if st, ok := is.Sys().(*syscall.Stat_t); ok {
		return uint64(st.Nlink) //nolint:unconvert // Nlink is 16 bits on some systems.
	}
	return 1
}
