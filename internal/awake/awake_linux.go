package awake

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// inhibit asks logind, through systemd-inhibit, to block sleep and the
// idle action while a child runs: cat, which ends when its input
// closes. kakel holds that input, and the system closes it as kakel
// ends, however it ends, so the hold goes with kakel. lost is told when
// systemd-inhibit ends before it is let go, as when logind restarts.
func inhibit(why string, lost func(error)) (func(), error) {
	path, err := exec.LookPath("systemd-inhibit")
	if err != nil {
		return nil, fmt.Errorf("%w: systemd-inhibit isn't installed", ErrUnsupported)
	}
	cmd := exec.Command(path, "--what=sleep:idle", "--who=kakel", "--why="+why, "--mode=block", "cat")
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	var errs lockedBuffer
	cmd.Stderr = &errs
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("systemd-inhibit: %w", err)
	}
	// said is why it ended, in words.
	said := func(err error) error {
		why := strings.TrimSpace(errs.String())
		if why == "" && err != nil {
			why = err.Error()
		}
		if why == "" {
			why = "it ended"
		}
		return fmt.Errorf("systemd-inhibit: %s", why)
	}
	var letGo atomic.Bool
	ended := make(chan error, 1)
	early := make(chan struct{})
	go func() {
		err := cmd.Wait()
		ended <- err
		select {
		case <-early:
			if !letGo.Load() {
				lost(said(err))
			}
		default:
		}
	}()
	select {
	case err := <-ended:
		// It said no at once, as with no system bus to ask.
		return nil, said(err)
	case <-time.After(300 * time.Millisecond):
	}
	close(early)
	return func() {
		letGo.Store(true)
		_ = in.Close()
		select {
		case <-ended:
		case <-time.After(5 * time.Second):
			_ = cmd.Process.Kill()
			<-ended
		}
	}, nil
}

// lockedBuffer is what a child writes to its error output, read while it
// may still write.
type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// powerSupplies is where Linux lists the power supplies.
var powerSupplies = "/sys/class/power_supply"

// onMains reports whether the computer has mains power: a supply of type
// Mains online, or no battery at all.
func onMains() (bool, error) {
	dirs, err := filepath.Glob(filepath.Join(powerSupplies, "*"))
	if err != nil {
		return true, err
	}
	battery, mains := false, false
	for _, d := range dirs {
		kind := readTrim(filepath.Join(d, "type"))
		switch kind {
		case "Battery":
			// A mouse's or a pen's battery says scope Device.
			if readTrim(filepath.Join(d, "scope")) != "Device" {
				battery = true
			}
		case "Mains", "USB":
			if readTrim(filepath.Join(d, "online")) == "1" {
				mains = true
			}
		}
	}
	if !battery {
		return true, nil
	}
	return mains, nil
}

// hasBattery reports whether a battery of the computer's own is listed.
func hasBattery() bool {
	dirs, _ := filepath.Glob(filepath.Join(powerSupplies, "*"))
	for _, d := range dirs {
		if readTrim(filepath.Join(d, "type")) == "Battery" && readTrim(filepath.Join(d, "scope")) != "Device" {
			return true
		}
	}
	return false
}

func readTrim(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}
