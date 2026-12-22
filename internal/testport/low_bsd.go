//go:build darwin || freebsd

package testport

import "golang.org/x/sys/unix"

// systemLow is the first port of the system's own range, as it says.
func systemLow() (int, bool) {
	n, err := unix.SysctlUint32("net.inet.ip.portrange.first")
	return int(n), err == nil
}
