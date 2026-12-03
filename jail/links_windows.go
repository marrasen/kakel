package jail

import (
	"io/fs"
	"os"
	"syscall"
)

// links is how many names the open file f has.
func links(f *os.File, _ fs.FileInfo) uint64 {
	var d syscall.ByHandleFileInformation
	if err := syscall.GetFileInformationByHandle(syscall.Handle(f.Fd()), &d); err != nil {
		// Not known is taken as shared: a write is refused, not let out.
		return 2
	}
	return uint64(d.NumberOfLinks)
}
