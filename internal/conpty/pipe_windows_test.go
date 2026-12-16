//go:build windows

package conpty

import (
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

// A pipe closes while the reads of others wait for output that does not
// come, as those of quiet panes do. With an end that is not overlapped,
// a close waited for one of those reads to end, and all of these were
// stuck within a second.
func TestAPipeClosesBesideQuietOnes(t *testing.T) {
	const workers, each, quiet = 8, 3000, 3
	type end struct {
		close func() error
		far   windows.Handle
		read  chan struct{}
	}
	closed := make(chan error, workers)
	for range workers {
		go func() {
			closed <- func() error {
				// The newest wait for output while the oldest closes.
				open := make(chan end, quiet+1)
				for n := range each + quiet {
					near, far, err := pipe(true)
					if err != nil {
						return err
					}
					e := end{near.Close, far, make(chan struct{})}
					go func() {
						defer close(e.read)
						_, _ = near.Read(make([]byte, 64))
					}()
					open <- e
					if n < quiet {
						continue
					}
					// Its console lets go as kakel does.
					old := <-open
					go func() { _ = windows.CloseHandle(old.far) }()
					if err := old.close(); err != nil {
						return err
					}
					<-old.read
				}
				close(open)
				for e := range open {
					_ = windows.CloseHandle(e.far)
					<-e.read
					if err := e.close(); err != nil {
						return err
					}
				}
				return nil
			}()
		}()
	}
	limit := time.After(time.Minute)
	for range workers {
		select {
		case err := <-closed:
			if err != nil {
				t.Fatal(err)
			}
		case <-limit:
			t.Fatal("a pipe did not close in a minute")
		}
	}
}
