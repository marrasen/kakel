package app

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

// lanDirect says kakel listens for your kakels on a home LAN on this
// system.
const lanDirect = true

// lanGateway names the network the interface with index ifIndex is on
// beyond its prefix: its default gateway's address, and the GUID Windows
// gives the network it is connected to, the one its network profiles
// (private or public) are kept by. ok says Windows gave both: only then
// is the network told apart from others with the same prefix.
func lanGateway(_ string, ifIndex int) (id string, ok bool) {
	size := uint32(15 << 10)
	for range 3 {
		buf := make([]byte, size)
		first := (*windows.IpAdapterAddresses)(unsafe.Pointer(&buf[0]))
		err := windows.GetAdaptersAddresses(windows.AF_UNSPEC, windows.GAA_FLAG_INCLUDE_GATEWAYS, 0, first, &size)
		if err == windows.ERROR_BUFFER_OVERFLOW {
			continue
		}
		if err != nil {
			return "", false
		}
		for a := first; a != nil; a = a.Next {
			if int(a.IfIndex) != ifIndex {
				continue
			}
			gw := ""
			if g := a.FirstGatewayAddress; g != nil {
				if ip := g.Address.IP(); ip != nil && !ip.IsUnspecified() {
					gw = ip.String()
				}
			}
			if gw == "" || a.NetworkGuid == (windows.GUID{}) {
				return gw, false
			}
			return gw + " " + a.NetworkGuid.String(), true
		}
		return "", false
	}
	return "", false
}
