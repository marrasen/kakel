//go:build windows

package conpty

import (
	"crypto/rand"
	"errors"
	"fmt"
	"log"
	"os"
	"time"

	"golang.org/x/sys/windows"
)

// pipeBuffer is the room Windows is asked to give a pipe, what os.Pipe
// gets.
const pipeBuffer = 4096

// pipe makes a pipe to a console: near is kakel's end, which reads when
// fromConsole is set and writes otherwise, and far is the console's.
//
// kakel's end is overlapped, which an end os.Pipe makes is not. A read
// of an end that is not holds its thread in Windows until output comes,
// which in a quiet pane may be never, and Windows can deliver nothing to
// the thread meanwhile. Closing another pipe, or a socket, calls
// CancelIoEx, which can have something to deliver to that very thread:
// one quiet pane then held up the closing of another for good. See
// https://go.dev/issue/64482. Go waits for an overlapped read without a
// thread.
//
// The console's end stays an ordinary one, as a console host expects.
//
// Another program can list the pipes and take the far end before kakel
// opens it. The pipe has one far end only, so kakel's own open then says
// the pipe is busy, and nothing has been written to it. pipe makes
// another, under a new name.
func pipe(fromConsole bool) (near *os.File, far windows.Handle, err error) {
	for range pipeTries {
		near, far, err = pipeOnce(fromConsole)
		if !errors.Is(err, windows.ERROR_PIPE_BUSY) {
			break
		}
	}
	return near, far, err
}

// pipeTries is how many pipes pipe makes before it gives up, when other
// programs take their far ends.
const pipeTries = 5

// pipeOnce makes a pipe as pipe does, and fails with ERROR_PIPE_BUSY when
// another program took its far end.
func pipeOnce(fromConsole bool) (near *os.File, far windows.Handle, err error) {
	// Windows makes no overlapped pipe without a name.
	path := `\\.\pipe\kakel-conpty-` + rand.Text()
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, 0, err
	}
	way, farAccess := uint32(windows.PIPE_ACCESS_OUTBOUND), uint32(windows.GENERIC_READ)
	if fromConsole {
		way, farAccess = windows.PIPE_ACCESS_INBOUND, windows.GENERIC_WRITE
	}
	// One instance, so one far end, and the first of its name.
	h, err := windows.CreateNamedPipe(name,
		way|windows.FILE_FLAG_OVERLAPPED|windows.FILE_FLAG_FIRST_PIPE_INSTANCE,
		windows.PIPE_TYPE_BYTE|windows.PIPE_READMODE_BYTE|windows.PIPE_WAIT|windows.PIPE_REJECT_REMOTE_CLIENTS,
		1, pipeBuffer, pipeBuffer, 0, nil)
	if err != nil {
		return nil, 0, fmt.Errorf("pipe for a pseudoconsole: %w", err)
	}
	far, err = windows.CreateFile(name, farAccess, 0, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		_ = windows.CloseHandle(h)
		return nil, 0, fmt.Errorf("pipe for a pseudoconsole: open its far end: %w", err)
	}
	return os.NewFile(uintptr(h), path), far, nil
}

// slowClose is how long a pipe may take to close before the log says so.
const slowClose = 10 * time.Second

// closePipe closes kakel's end of a pipe, and says in the log if that
// fails or does not end.
func closePipe(f *os.File) {
	slow := time.AfterFunc(slowClose, func() {
		log.Printf("A pipe to the console of a closed pane has not closed in %v, and may stay open until kakel ends", slowClose)
	})
	defer slow.Stop()
	if err := f.Close(); err != nil && !errors.Is(err, os.ErrClosed) {
		log.Printf("Close a pipe to the console of a closed pane: %v", err)
	}
}
