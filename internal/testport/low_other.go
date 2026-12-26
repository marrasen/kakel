//go:build !linux && !darwin && !freebsd

package testport

// systemLow is the first port of the system's own range: not known here.
func systemLow() (int, bool) { return 0, false }
