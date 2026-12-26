package netmember

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"math"
	"net"
	"slices"

	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/relay"
)

// errHubAdmin says only an admin kakel changes how hubs are reached.
var errHubAdmin = errors.New("only a laptop or desktop in the network changes how a hub is reached")

// HubHosts are the public hosts a relay that runs already is reached at
// over UDP, best first: those it was started with (-network-host), the
// host phones are given for it, and its own address's, each once.
func HubHosts(rl network.Relay, given []string) []string {
	var out []string
	add := func(h string) {
		if h != "" && network.CheckHubHost(h) == nil && !slices.Contains(out, h) && len(out) < network.MostHubHosts {
			out = append(out, h)
		}
	}
	for _, h := range given {
		add(h)
	}
	if rl.WireGuard != nil {
		add(rl.WireGuard.Host)
	}
	if !network.MadeUp(rl.Address) {
		if h, _, err := net.SplitHostPort(rl.Address); err == nil {
			add(h)
		}
	}
	return out
}

// SetRelayHub writes into the roster that the relay at addr takes kakels
// over QUIC on UDP: hub, and door, the relay's door key, which becomes the
// network's when the roster holds none yet. A relay that has one of its
// own takes the network's once the roster names it. The relay's Address
// and pin stay as they are: a hub moves to another certificate only as a
// relay always did (ReplaceRelayCert). It is signed with admin, in a
// version of its own. Called again, it sets the hosts, port and TCP.
func (m *Member) SetRelayHub(ctx context.Context, admin ed25519.PrivateKey, addr string, hub network.Hub, door []byte) error {
	if !m.Joined() || m.Info.Role != network.RoleAdmin {
		return errHubAdmin
	}
	if len(door) != network.DoorKeySize {
		return errors.New("the hub gave no door key: it runs no QUIC. Start it with -wireguard-listen, and without -network-quic=false")
	}
	if hub.Port < 1 || hub.Port > 65535 {
		return fmt.Errorf("%d is no UDP port: give one from 1 to 65535", hub.Port)
	}
	for _, h := range hub.Hosts {
		if err := network.CheckHubHost(h); err != nil {
			return err
		}
	}
	_, err := m.changeRoster(ctx, admin, nil, func(next *network.Roster) (bool, error) {
		i := slices.IndexFunc(next.Relays, func(x network.Relay) bool { return x.Address == addr })
		if i < 0 {
			return false, fmt.Errorf("the roster lists no hub at %s", network.Relay{Address: addr}.Where())
		}
		rl := &next.Relays[i]
		if network.MadeUp(rl.Address) && hub.TCP && len(hub.Hosts) == 0 {
			return false, errNoTCPName
		}
		changed := false
		if len(next.DoorKey) == 0 {
			next.DoorKey = slices.Clone(door)
			changed = true
		}
		set := hub
		set.Hosts = slices.Clone(hub.Hosts)
		if rl.Hub != nil {
			set.Device, set.Moves, set.Unknown = rl.Hub.Device, rl.Hub.Moves, slices.Clone(rl.Hub.Unknown)
		}
		if rl.Hub == nil || rl.Hub.Port != set.Port || rl.Hub.TCP != set.TCP || !slices.Equal(rl.Hub.Hosts, set.Hosts) {
			rl.Hub = &set
			changed = true
		}
		return changed, nil
	})
	return err
}

// errNoTCPName is why a hub with no public name can't take kakels over
// TCP: with a made-up Address, TCP goes to its public names.
var errNoTCPName = errors.New("this hub has no public name, and kakels reach it over TCP at its public name: give it one first")

// SetRelayHubTCP says whether kakels also reach the hub of the relay at
// addr over TCP, at its Address: off once its TCP port is no longer
// forwarded, so no kakel waits for it, and invites say they need a kakel
// that knows hubs when no relay is left with TCP.
func (m *Member) SetRelayHubTCP(ctx context.Context, admin ed25519.PrivateKey, addr string, on bool) error {
	if !m.Joined() || m.Info.Role != network.RoleAdmin {
		return errHubAdmin
	}
	_, err := m.changeRoster(ctx, admin, nil, func(next *network.Roster) (bool, error) {
		i := slices.IndexFunc(next.Relays, func(x network.Relay) bool { return x.Address == addr })
		if i < 0 || next.Relays[i].Hub == nil {
			return false, fmt.Errorf("the roster lists no hub at %s", network.Relay{Address: addr}.Where())
		}
		h := next.Relays[i].Hub
		if on && network.MadeUp(addr) && len(h.Hosts) == 0 {
			return false, errNoTCPName
		}
		if h.TCP == on {
			return false, nil
		}
		h.TCP = on
		return true, nil
	})
	return err
}

// SetHubHostFirst puts host first among the public hosts of the hub of
// the relay at addr, in a roster version signed with admin: the hub's new
// address, once a connection to it showed the hub's certificate there.
func (m *Member) SetHubHostFirst(ctx context.Context, admin ed25519.PrivateKey, addr, host string) error {
	if !m.Joined() || m.Info.Role != network.RoleAdmin {
		return errHubAdmin
	}
	if err := network.CheckHubHost(host); err != nil {
		return err
	}
	_, err := m.changeRoster(ctx, admin, nil, func(next *network.Roster) (bool, error) {
		i := slices.IndexFunc(next.Relays, func(x network.Relay) bool { return x.Address == addr })
		if i < 0 || next.Relays[i].Hub == nil {
			return false, fmt.Errorf("the roster lists no hub at %s", network.Relay{Address: addr}.Where())
		}
		h := next.Relays[i].Hub
		if len(h.Hosts) > 0 && h.Hosts[0] == host {
			return false, nil
		}
		hosts := append([]string{host}, slices.DeleteFunc(slices.Clone(h.Hosts), func(x string) bool { return x == host })...)
		if len(hosts) > network.MostHubHosts {
			if h.Device != m.Info.Device {
				return false, fmt.Errorf("the hub has %d names or addresses already, as many as it may, and only the computer that runs it takes one away", network.MostHubHosts)
			}
			hosts = hosts[:network.MostHubHosts]
		}
		h.Hosts = hosts
		return true, nil
	})
	return err
}

// PutHubRight writes into the roster how this kakel's own hub, whose
// certificate is pin, really runs: on port, and with key for phones. A
// wrong port or key there cuts everybody else off from a hub that runs, and
// this kakel is the one that knows. The hub says yes to it. A hub with no
// key for phones in the roster gets none here. A key that changes changes in
// every address that names it too, as in ChangeRelayWireGuard.
func (m *Member) PutHubRight(ctx context.Context, admin ed25519.PrivateKey, pin []byte, port int, key []byte) error {
	if !m.Joined() || m.Info.Role != network.RoleAdmin {
		return errHubAdmin
	}
	var addr string
	newKey := false
	_, err := m.changeRoster(ctx, admin, nil, func(next *network.Roster) (bool, error) {
		rl := next.RelayByPin(pin)
		if rl == nil || rl.Hub == nil || rl.Hub.Device != m.Info.Device {
			return false, errors.New("the roster doesn't name this computer's hub any more")
		}
		addr = rl.Address
		wg := rl.WireGuard
		newKey = wg != nil && len(key) > 0 && !bytes.Equal(wg.Key, key)
		if rl.Hub.Port == port && (wg == nil || wg.Port == port) {
			return false, nil
		}
		rl.Hub.Port = port
		if wg != nil {
			wg.Port = port
		}
		return true, nil
	})
	if err != nil || !newKey {
		return err
	}
	return m.ChangeRelayWireGuard(ctx, admin, addr, key, port)
}

// TryHubAt reaches the hub of rl at at alone, host:port, over UDP: nil
// once its certificate answered there.
func TryHubAt(ctx context.Context, m *Member, rl network.Relay, at string) error {
	rl = m.current(rl)
	if rl.Hub == nil {
		return fmt.Errorf("the hub at %s takes your computers over TCP alone", rl.Where())
	}
	only := rl
	h := *rl.Hub
	h.Hosts, h.TCP = nil, false
	only.Hub = &h
	c := hubClient(only, m.keys().Device, m.doorKey(), []string{at}, false, nil)
	defer c.Close()
	if c.Hub == nil {
		return errors.New("the network has no door key for its hubs yet")
	}
	if _, err := c.Rosters(ctx, math.MaxUint64); err != nil {
		return fmt.Errorf("no hub of this network answered at %s: %w", at, err)
	}
	return nil
}

// HubOf is the relay at addr's hub as the roster has it, and the roster's
// door key; nil when it has none.
func (m *Member) HubOf(addr string) (*network.Hub, []byte) {
	r, err := m.Roster()
	if err != nil {
		return nil, nil
	}
	for _, rl := range r.Relays {
		if rl.Address == addr && rl.Hub != nil {
			h := *rl.Hub
			return &h, bytes.Clone(r.DoorKey)
		}
	}
	return nil, nil
}

// SearchHubLAN looks for the hub of rl on this computer's LANs, with one
// tagged datagram that only the hub with rl's certificate answers, and
// keeps where it answered for the next try. It reports whether that is
// new: the hub got another address at home.
func (m *Member) SearchHubLAN(ctx context.Context, rl network.Relay) (bool, error) {
	rl = m.current(rl)
	door := m.doorKey()
	if rl.Hub == nil || len(door) != network.DoorKeySize {
		return false, nil
	}
	found, err := relay.SearchHub(ctx, rl.Hub.Port, door, rl.Pin)
	if err != nil {
		return false, err
	}
	at := make([]string, 0, len(found))
	for _, a := range found {
		at = append(at, a.String())
	}
	known := m.HubLAN(rl.Address)
	fresh := slices.ContainsFunc(at, func(a string) bool { return !slices.Contains(known, a) })
	if fresh {
		// Those it answered at first, then those known before: one of
		// them may answer again later.
		for _, k := range known {
			if !slices.Contains(at, k) {
				at = append(at, k)
			}
		}
		m.SetHubLAN(rl.Address, at)
	}
	return fresh, nil
}
