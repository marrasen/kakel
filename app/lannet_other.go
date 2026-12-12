//go:build !linux && !windows

package app

// lanGateway names the network an interface is on beyond its prefix.
// Here nothing more is read: the prefix alone names it.
func lanGateway(string, int) string { return "" }
