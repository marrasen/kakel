package relay

import (
	"cmp"
	"net"
	"net/netip"
	"slices"
	"strings"

	"github.com/marrasen/kakel/network"
)

// The relay's LAN addresses. A kakel marks a network home when it
// reaches the relay there at a private address (see app/netlan.go). A
// relay the roster names by a public name, as USAGE.md has the user set
// it up, is reached at a public address even from inside the house, so
// the relay says on each control socket where it listens on its own
// LANs too: a kakel that reaches it at one of those, with the pin
// checked, is on the relay's LAN.

// lanIfc is one network interface of this computer: its name, and its
// addresses.
type lanIfc struct {
	name  string
	addrs []net.Addr
}

// lanInterfaces are this computer's interfaces. A test sets others.
var lanInterfaces = func() ([]lanIfc, error) {
	ifcs, err := net.Interfaces()
	if err != nil {
		return nil, err
	}
	var out []lanIfc
	for _, ifc := range ifcs {
		if ifc.Flags&net.FlagUp == 0 {
			continue
		}
		addrs, err := ifc.Addrs()
		if err != nil {
			continue
		}
		out = append(out, lanIfc{name: ifc.Name, addrs: addrs})
	}
	return out, nil
}

// virtualIfc names the interfaces that containers and virtual machines
// make on this computer: Docker's bridges, libvirt's, LXC's and the like.
// Their addresses are private, but no other computer of the house is on
// them, so they come after the real ones.
var virtualIfc = []string{"docker", "br-", "veth", "virbr", "vnet", "lxcbr", "lxdbr", "cni", "flannel", "cali", "podman", "vboxnet", "vmnet", "vEthernet", "zt", "tun", "tap", "wg"}

// lanRank is how likely a kakel of the house reaches this computer at ip
// on interface name: lower is likelier. A home router's 192.168 comes
// first, then 10, then 172.16/12 (where Docker takes its bridges), then
// IPv6 ULAs; an interface of a container or virtual machine comes last.
func lanRank(name string, ip netip.Addr) int {
	r := 0
	switch {
	case ip.Is4() && ip.As4()[0] == 192:
		r = 0
	case ip.Is4() && ip.As4()[0] == 10:
		r = 1
	case ip.Is4():
		r = 2
	default:
		r = 3
	}
	if slices.ContainsFunc(virtualIfc, func(p string) bool { return strings.HasPrefix(name, p) }) {
		r += 10
	}
	return r
}

// lanPrivate reports whether a is an address a kakel may reach the relay
// at on a LAN: private (RFC 1918, or an IPv6 ULA), and not loopback or
// link-local.
func lanPrivate(a netip.Addr) bool {
	return a.IsValid() && a.IsPrivate() && !a.IsLoopback() && !a.IsLinkLocalUnicast()
}

// LANAddrs is lanAddrs, for a hub run inside kakel.
func LANAddrs(bound net.Addr) []string { return lanAddrs(bound) }

// lanAddrs are where a relay listening at bound answers on its LANs, as
// host:port: the private address it is bound to, or each private
// address of this computer when it listens on all of them. None for one
// bound to a public or loopback address. They are the likeliest first,
// network.MostInviteLAN at most, as a kakel takes no more: a computer
// with many Docker bridges has more private addresses than that.
func lanAddrs(bound net.Addr) []string {
	var port uint16
	var ip net.IP
	switch t := bound.(type) {
	case *net.TCPAddr:
		port, ip = uint16(t.Port), t.IP
	case *net.UDPAddr:
		port, ip = uint16(t.Port), t.IP
	}
	if port == 0 {
		return nil
	}
	at, _ := netip.AddrFromSlice(ip)
	at = at.Unmap()
	if at.IsValid() && !at.IsUnspecified() {
		if lanPrivate(at) {
			return []string{netip.AddrPortFrom(at, port).String()}
		}
		return nil
	}
	ifcs, err := lanInterfaces()
	if err != nil {
		return nil
	}
	type ranked struct {
		at   string
		rank int
	}
	var all []ranked
	for _, ifc := range ifcs {
		for _, a := range ifc.addrs {
			n, ok := a.(*net.IPNet)
			if !ok {
				continue
			}
			ip, ok := netip.AddrFromSlice(n.IP)
			if !ok {
				continue
			}
			ip = ip.Unmap()
			// One bound to 0.0.0.0 alone takes no IPv6.
			if !lanPrivate(ip) || (at.Is4() && !ip.Is4()) {
				continue
			}
			all = append(all, ranked{netip.AddrPortFrom(ip, port).String(), lanRank(ifc.name, ip)})
		}
	}
	slices.SortFunc(all, func(a, b ranked) int {
		return cmp.Or(cmp.Compare(a.rank, b.rank), strings.Compare(a.at, b.at))
	})
	var out []string
	for _, r := range all {
		if !slices.Contains(out, r.at) && len(out) < network.MostInviteLAN {
			out = append(out, r.at)
		}
	}
	return out
}
