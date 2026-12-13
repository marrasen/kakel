package agentsock

import (
	"io"
	"os"

	"golang.org/x/sys/windows"
)

// dial opens the pipe for overlapped reads and writes, as a program
// must for one goroutine to write while another waits in a read: on a
// handle opened without, Windows makes the write wait for the read.
func dial(path string) (io.ReadWriteCloser, error) {
	return os.OpenFile(path, os.O_RDWR|windows.FILE_FLAG_OVERLAPPED, 0)
}
