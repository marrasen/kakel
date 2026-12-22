package testport

import (
	"os"
	"strconv"
	"strings"
)

// systemLow is the first port of Linux's own range, as it says.
func systemLow() (int, bool) {
	b, err := os.ReadFile("/proc/sys/net/ipv4/ip_local_port_range")
	if err != nil {
		return 0, false
	}
	f := strings.Fields(string(b))
	if len(f) < 1 {
		return 0, false
	}
	n, err := strconv.Atoi(f[0])
	return n, err == nil
}
