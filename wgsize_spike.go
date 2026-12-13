// Throwaway, spike for #405 only: never merge. It links WireGuard and its
// gVisor netstack into the real kakel binary, so the size and build time
// they add can be measured before issue 4 imports them for real.

package main

import (
	_ "golang.zx2c4.com/wireguard/conn"
	_ "golang.zx2c4.com/wireguard/device"
	_ "golang.zx2c4.com/wireguard/tun/netstack"
)
