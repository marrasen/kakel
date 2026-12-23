package secrets

import "golang.org/x/sys/unix"

// machineID is the Mac's hardware UUID, "" where it isn't given.
func machineID() string {
	id, err := unix.Sysctl("kern.uuid")
	if err != nil {
		return ""
	}
	return id
}
