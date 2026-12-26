//go:build !linux && !windows

package app

// lanDirect says kakel listens for your kakels on a home LAN on this
// system. Not here yet: it can't read the gateway that tells one
// network from another, so every network goes through the relay.
const lanDirect = false

// lanGateway names the network an interface is on beyond its prefix.
// Here nothing more is read, so no network is told apart: none is home.
func lanGateway(string, int) (string, bool) { return "", false }
