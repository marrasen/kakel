package secrets

import "os"

// machineID is systemd's or D-Bus's machine ID, "" where there is none.
func machineID() string {
	for _, at := range []string{"/etc/machine-id", "/var/lib/dbus/machine-id"} {
		if b, err := os.ReadFile(at); err == nil && len(b) > 0 {
			return string(b)
		}
	}
	return ""
}
