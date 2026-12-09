//go:build unix

package hold

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
)

// spawn starts exe -hold for dir, in a session of its own so that it outlives kakel, writing to a log in dir. The
// channel it returns is closed when that process ends.
func spawn(exe, dir string) (<-chan struct{}, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	logf, err := os.OpenFile(filepath.Join(dir, "log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(exe, "-hold", dir)
	cmd.Dir = "/"
	cmd.Stdout, cmd.Stderr = logf, logf
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return nil, errors.Join(err, logf.Close())
	}
	gone := make(chan struct{})
	// Reaped when it ends, while kakel runs
	go func() {
		_ = cmd.Wait()
		close(gone)
	}()
	return gone, logf.Close()
}
