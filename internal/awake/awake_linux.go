package awake

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// inhibit asks logind, through systemd-inhibit, to block sleep and the
// idle action while a child runs: cat, which ends when kakel closes its
// input, so the hold goes with kakel however it ends.
func inhibit(why string) (func(), error) {
	path, err := exec.LookPath("systemd-inhibit")
	if err != nil {
		return nil, fmt.Errorf("%w: systemd-inhibit isn't installed", ErrUnsupported)
	}
	cmd := exec.Command(path, "--what=sleep:idle", "--who=kakel", "--why="+why, "--mode=block", "cat")
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	var errs bytes.Buffer
	cmd.Stderr = &errs
	cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGTERM}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("systemd-inhibit: %w", err)
	}
	ended := make(chan error, 1)
	go func() { ended <- cmd.Wait() }()
	select {
	case err := <-ended:
		// It said no at once, as with no system bus to ask.
		why := strings.TrimSpace(errs.String())
		if why == "" && err != nil {
			why = err.Error()
		}
		return nil, fmt.Errorf("systemd-inhibit: %s", why)
	case <-time.After(300 * time.Millisecond):
	}
	return func() {
		_ = in.Close()
		select {
		case <-ended:
		case <-time.After(5 * time.Second):
			_ = cmd.Process.Kill()
			<-ended
		}
	}, nil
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
	if !mains && len(dirs) == 0 {
		return true, errors.New("no power supplies listed")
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
