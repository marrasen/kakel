package app

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/marrasen/kakel/internal/quiet"
)

// hubFirewallAhead is said just before the hub first starts: Windows'
// firewall asks then whether kakel may take calls, and the answer
// matters.
func hubFirewallAhead() string {
	return "Windows may now ask whether kakel may use networks. Allow it on private networks: " +
		"without it, your other computers can't reach this one."
}

// hubFirewallWait is the longest PowerShell may take to answer.
const hubFirewallWait = 30 * time.Second

// hubFirewallCheck looks for what in Windows keeps the others from the
// hub, after it started: a home network that Windows calls Public, or a
// No given to the firewall earlier, block it with no new question. Each
// cause is said with the setting to change. PowerShell missing, slow or
// blocked is logged, and says nothing: no warning that may be false.
func hubFirewallCheck(ctx context.Context, port int, _ bool) []string {
	exe, err := os.Executable()
	if err != nil {
		log.Printf("hub: couldn't look at Windows Firewall: %v", err)
		return nil
	}
	if p, err := filepath.EvalSymlinks(exe); err == nil {
		exe = p
	}
	ctx, cancel := context.WithTimeout(ctx, hubFirewallWait)
	defer cancel()
	// The connection the router forwards to: only its category says
	// whether the others are let in.
	out, err := powershell(ctx, firewallScript(exe, hubAtHome(port)))
	if err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			err = fmt.Errorf("PowerShell didn't answer in %v", hubFirewallWait)
		}
		log.Printf("hub: couldn't look at Windows Firewall: %v", err)
		return nil
	}
	said, err := parseFirewall(out)
	if err != nil {
		log.Printf("hub: couldn't look at Windows Firewall: %v", err)
		return nil
	}
	return firewallWords(said)
}

// powershell runs script, and is what it printed.
func powershell(ctx context.Context, script string) (string, error) {
	cmd := exec.CommandContext(ctx, "powershell.exe", "-NoProfile", "-NonInteractive", "-Command", script)
	quiet.Hide(cmd)
	b, err := cmd.Output()
	if err != nil {
		if ee := (*exec.ExitError)(nil); errors.As(err, &ee) && len(ee.Stderr) > 0 {
			return "", fmt.Errorf("powershell: %v: %s", err, strings.TrimSpace(string(ee.Stderr)))
		}
		return "", fmt.Errorf("powershell: %w", err)
	}
	return strings.TrimSpace(string(b)), nil
}
