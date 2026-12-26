//go:build !linux

package agentsock

import "net"

// peerOf is the program at the other end of c, which only Linux tells:
// elsewhere the zero Peer, and the host a program signs in to is told by
// the server's host key alone.
func peerOf(net.Conn) Peer { return Peer{} }
