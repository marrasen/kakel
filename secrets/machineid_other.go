//go:build !linux && !darwin && !windows

package secrets

// machineID is "" where kakel knows no machine ID: the computer's name
// stands in for it.
func machineID() string { return "" }
