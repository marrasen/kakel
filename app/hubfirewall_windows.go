package app

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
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

// hubFirewallCheck looks for what in Windows keeps the others from the
// hub at UDP port, after it started: a home network that Windows calls
// Public, or a No given to the firewall earlier, block it with no new
// question. Each cause is said with the setting to change.
func hubFirewallCheck(ctx context.Context, port int) []string {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	var out []string
	if publicNetwork(ctx) {
		out = append(out, "Windows calls this computer's network Public, and lets nothing in from it. If it is your home's, "+
			"open Settings › Network & internet › its connection, and set the network profile to Private.")
	}
	if blockedByRule(ctx) {
		out = append(out, "Windows Firewall blocks kakel: a No was given earlier. Open Windows Security › Firewall & network protection › "+
			"Allow an app through firewall, and tick kakel for Private networks.")
	}
	_ = port
	return out
}

// powershell runs script, and is what it printed; "" when it failed.
func powershell(ctx context.Context, script string) string {
	cmd := exec.CommandContext(ctx, "powershell.exe", "-NoProfile", "-NonInteractive", "-Command", script)
	quiet.Hide(cmd)
	b, err := cmd.Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

// publicNetwork reports whether a network this computer is on, with a
// way out to the internet, is one Windows calls Public.
func publicNetwork(ctx context.Context) bool {
	got := powershell(ctx, "Get-NetConnectionProfile | Where-Object { $_.IPv4Connectivity -eq 'Internet' -or $_.IPv6Connectivity -eq 'Internet' } | "+
		"ForEach-Object { $_.NetworkCategory }")
	for l := range strings.Lines(got) {
		if strings.TrimSpace(l) == "Public" {
			return true
		}
	}
	return false
}

// blockedByRule reports whether an inbound firewall rule that is on
// blocks this program: what a No to Windows' question leaves.
func blockedByRule(ctx context.Context) bool {
	exe, err := os.Executable()
	if err != nil {
		return false
	}
	if p, err := filepath.EvalSymlinks(exe); err == nil {
		exe = p
	}
	q := strconv.Quote(exe)
	q = "'" + strings.ReplaceAll(q[1:len(q)-1], "'", "''") + "'"
	got := powershell(ctx, "Get-NetFirewallApplicationFilter -Program "+q+" -ErrorAction SilentlyContinue | Get-NetFirewallRule | "+
		"Where-Object { $_.Enabled -eq 'True' -and $_.Direction -eq 'Inbound' -and $_.Action -eq 'Block' } | Measure-Object | "+
		"ForEach-Object { $_.Count }")
	n, err := strconv.Atoi(strings.TrimSpace(got))
	return err == nil && n > 0
}
