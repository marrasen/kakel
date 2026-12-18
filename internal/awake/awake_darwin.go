package awake

import (
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// inhibit runs caffeinate -s, which holds the computer awake only while
// it has mains power, and ends by itself when kakel does (-w).
func inhibit(why string) (func(), error) {
	_ = why
	cmd := exec.Command("/usr/bin/caffeinate", "-s", "-w", strconv.Itoa(os.Getpid()))
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("caffeinate: %w", err)
	}
	ended := make(chan error, 1)
	go func() { ended <- cmd.Wait() }()
	return func() {
		_ = cmd.Process.Kill()
		select {
		case <-ended:
		case <-time.After(5 * time.Second):
		}
	}, nil
}

// hasBattery reports whether pmset lists the computer's own battery.
func hasBattery() bool {
	out, err := exec.Command("/usr/bin/pmset", "-g", "batt").Output()
	return err == nil && strings.Contains(string(out), "InternalBattery")
}

// onMains is true: caffeinate -s holds only on mains power by itself.
func onMains() (bool, error) { return true, nil }
