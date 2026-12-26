package awake

import (
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

// inhibit runs caffeinate -s, which holds the computer awake only while
// it has mains power, and ends by itself when kakel does (-w). lost is
// told when caffeinate ends before it is let go.
func inhibit(why string, lost func(error)) (func(), error) {
	_ = why
	cmd := exec.Command("/usr/bin/caffeinate", "-s", "-w", strconv.Itoa(os.Getpid()))
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("caffeinate: %w", err)
	}
	var letGo atomic.Bool
	ended := make(chan struct{})
	go func() {
		err := cmd.Wait()
		close(ended)
		if !letGo.Load() {
			lost(fmt.Errorf("caffeinate ended: %v", err))
		}
	}()
	return func() {
		letGo.Store(true)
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
