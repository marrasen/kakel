//go:build !linux

package shellsetup

// childrenAsleep says yes where there is no /proc to read the children from.
func childrenAsleep() (bool, error) { return true, nil }
