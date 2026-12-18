//go:build !windows

package app

import (
	"context"
	"os"
	"runtime"
	"strconv"
	"strings"
)

// hubFirewallAhead is said just before the hub first starts: nothing
// here, where the firewall asks nobody.
func hubFirewallAhead() string { return "" }

// ufwConf is where ufw says whether it is on, readable by anybody.
var ufwConf = "/etc/ufw/ufw.conf"

// hubFirewallCheck says what may keep the others from the hub at UDP
// port: on Linux, ufw, with the line that lets them in. kakel never
// changes a firewall itself, and can't read ufw's rules without root,
// so it says the line whenever ufw is on.
func hubFirewallCheck(_ context.Context, port int) []string {
	if runtime.GOOS != "linux" {
		return nil
	}
	b, err := os.ReadFile(ufwConf)
	if err != nil {
		return nil
	}
	for l := range strings.Lines(string(b)) {
		k, v, ok := strings.Cut(strings.TrimSpace(l), "=")
		if ok && strings.TrimSpace(k) == "ENABLED" && strings.EqualFold(strings.Trim(strings.TrimSpace(v), `"'`), "yes") {
			return []string{"The firewall ufw is on. If it keeps your other computers out, let them in with: sudo ufw allow " +
				strconv.Itoa(port) + "/udp"}
		}
	}
	return nil
}
