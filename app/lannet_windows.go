package app

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

// lanGateway names the network the interface with index ifIndex is on
// beyond its prefix: its default gateway's address, and the GUID Windows
// gives the network it is connected to, the one its network profiles
// (private or public) are kept by. "" when Windows says neither.
func lanGateway(_ string, ifIndex int) string {
	size := uint32(15 << 10)
	for range 3 {
		buf := make([]byte, size)
		first := (*windows.IpAdapterAddresses)(unsafe.Pointer(&buf[0]))
		err := windows.GetAdaptersAddresses(windows.AF_UNSPEC, windows.GAA_FLAG_INCLUDE_GATEWAYS, 0, first, &size)
		if err == windows.ERROR_BUFFER_OVERFLOW {
			continue
		}
		if err != nil {
			return ""
		}
		for a := first; a != nil; a = a.Next {
			if int(a.IfIndex) != ifIndex {
				continue
			}
			out := ""
			if g := a.FirstGatewayAddress; g != nil {
				if ip := g.Address.IP(); ip != nil {
					out = ip.String()
				}
			}
			if a.NetworkGuid != (windows.GUID{}) {
				out += " " + a.NetworkGuid.String()
			}
			return out
		}
		return ""
	}
	return ""
}
