package network

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json/jsontext"
	"fmt"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"strings"
)

// DoorKeySize is how long the network's door key is: 80 random bits, 16
// letters on the recovery sheet. Nobody can try them all, and the key is
// a door and not a lock, so the sheet needs no longer one to type.
const DoorKeySize = 10

// MostHubHosts is how many public names or addresses a hub may have.
const MostHubHosts = 8

// Hub is a relay's way in over QUIC: one UDP port, WireGuard's too.
type Hub struct {
	// Device is the kakel that runs the hub; empty for one on its own,
	// as a relay on a server.
	Device string `json:"device,omitempty"`
	// Port is the one UDP port.
	Port int `json:"port"`
	// Hosts are the hub's public names or addresses, best first. A name
	// is looked up again at each try, so a home whose address changes
	// keeps one name.
	Hosts []string `json:"hosts,omitempty"`
	// TCP says it also listens on TCP, at the relay's Address. A kakel
	// tries that a moment after UDP, and an older kakel uses only it.
	TCP bool `json:"tcp,omitzero"`
	// Moves rises each time the hub moves to another kakel.
	Moves int `json:"moves,omitzero"`
	// Unknown holds fields this kakel does not know, as on Device.
	Unknown jsontext.Value `json:",embed"`
}

func (h *Hub) clone() *Hub {
	if h == nil {
		return nil
	}
	c := *h
	c.Hosts = slices.Clone(h.Hosts)
	c.Unknown = slices.Clone(h.Unknown)
	return &c
}

// check reports whether a hub is shaped as a roster needs.
func (h *Hub) check() error {
	bad := func(why string) error { return fmt.Errorf("%w: %s", ErrMalformed, why) }
	switch {
	case h.Port < 1 || h.Port > 65535:
		return bad("hub port")
	case h.Device != "" && !ValidID(h.Device):
		return bad("hub device")
	case h.Moves < 0:
		return bad("hub moves")
	case len(h.Hosts) > MostHubHosts:
		return bad("too many hub hosts")
	}
	for i, host := range h.Hosts {
		if !hostShaped(host) {
			return bad("hub host")
		}
		if slices.Contains(h.Hosts[:i], host) {
			return bad("hub host twice")
		}
	}
	return nil
}

// hostShaped reports whether host is a name or an address, with no port.
func hostShaped(host string) bool {
	if _, err := netip.ParseAddr(host); err == nil {
		return true
	}
	if host == "" || len(host) > 253 {
		return false
	}
	for _, l := range strings.Split(strings.TrimSuffix(host, "."), ".") {
		if l == "" || len(l) > 63 || l[0] == '-' || l[len(l)-1] == '-' {
			return false
		}
		for _, c := range l {
			if (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') && (c < '0' || c > '9') && c != '-' {
				return false
			}
		}
	}
	return true
}

// CheckHubHost says, in words, what is wrong with host as a hub's public
// name or address; nil when nothing is.
func CheckHubHost(host string) error {
	if hostShaped(host) {
		return nil
	}
	if _, _, err := net.SplitHostPort(host); err == nil {
		return fmt.Errorf("%q has a port: give the name or address alone, as home.example.net", host)
	}
	return fmt.Errorf("%q isn't a host name or address: give it as home.example.net or 203.0.113.7", host)
}

// madeUpSuffix ends each made-up relay address: a name under .invalid
// is never looked up anywhere (RFC 6761).
const madeUpSuffix = ".invalid"

// HubAddress makes the fixed made-up name a new hub goes by in the
// roster, as hub-3fa29c01.invalid:1. It is the key for the outbox, the
// control sockets, old keys and phones' Carried by, so it never changes
// when the hub's own name does. Nothing dials it.
func HubAddress() string {
	b := make([]byte, 4)
	_, _ = rand.Read(b)
	return "hub-" + hex.EncodeToString(b) + madeUpSuffix + ":1"
}

// MadeUp reports whether a relay's Address is a made-up name, which is
// never dialled.
func MadeUp(address string) bool {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		host = address
	}
	return strings.HasSuffix(strings.ToLower(strings.TrimSuffix(host, ".")), madeUpSuffix)
}

// HubAddrs are the UDP host:port the relay's hub is reached at from
// anywhere, best first; none for a relay with no hub.
func (rl Relay) HubAddrs() []string {
	if rl.Hub == nil {
		return nil
	}
	out := make([]string, 0, len(rl.Hub.Hosts))
	for _, h := range rl.Hub.Hosts {
		out = append(out, net.JoinHostPort(h, strconv.Itoa(rl.Hub.Port)))
	}
	return out
}

// Where says where the relay is, for a person: its Address, or for a hub
// with a made-up one its first public host with the UDP port, as
// home.example.net, UDP port 51820. A made-up Address with no hub
// beside it, as a copy kept from a roster since gone, is "the hub": the
// made-up name is never said.
func (rl Relay) Where() string {
	if !MadeUp(rl.Address) {
		return rl.Address
	}
	if rl.Hub == nil {
		return "the hub"
	}
	if len(rl.Hub.Hosts) == 0 {
		return fmt.Sprintf("UDP port %d at home", rl.Hub.Port)
	}
	return fmt.Sprintf("%s, UDP port %d", rl.Hub.Hosts[0], rl.Hub.Port)
}

// HasTCP reports whether the relay takes kakels over TCP at its Address:
// a relay with no hub, and a hub that says so.
func (rl Relay) HasTCP() bool { return (rl.Hub == nil || rl.Hub.TCP) && !MadeUp(rl.Address) }

// HubTCPAt are where a hub with a made-up Address takes kakels over TCP
// too, as host:port: its public hosts at its one port, when Hub.TCP says
// it listens there. None for any other relay: one with a real Address
// takes TCP there (HasTCP).
func (rl Relay) HubTCPAt() []string {
	if !MadeUp(rl.Address) || rl.Hub == nil || !rl.Hub.TCP {
		return nil
	}
	return rl.HubAddrs()
}

// TakesTCP reports whether kakels may reach the relay over TCP at all:
// at its Address (HasTCP), or a hub's at its public hosts (HubTCPAt).
func (rl Relay) TakesTCP() bool { return rl.HasTCP() || len(rl.HubTCPAt()) > 0 }

// Hubs reports whether any relay of r is a hub.
func (r *Roster) Hubs() bool {
	return slices.ContainsFunc(r.Relays, func(rl Relay) bool { return rl.Hub != nil })
}

// OlderReach reports whether a kakel that knows nothing of hubs can
// reach the network: some relay takes it over TCP.
func OlderReach(relays []Relay) bool { return slices.ContainsFunc(relays, Relay.HasTCP) }
