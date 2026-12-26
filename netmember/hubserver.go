package netmember

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"slices"

	"github.com/marrasen/kakel/internal/keyseal"
	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/relay"
)

// The hub on a server (review/network-from-nothing-plan.md, "The hub on
// a server"). kakel -serve -hub runs a hub before it is in any network,
// and prints its line, kakelhub1., with the keys this kakel will have in
// the network. Claiming the hub with the line puts this kakel in the
// roster, as a server and the hub's kakel: JoinOwnHub then makes it a
// member, from its own hub. A second hub is added the same way to a
// network that has one already: AddHub.

// hubKeysFile keeps, in the hub's folder, the keys of the kakel that
// runs a hub no network has claimed yet: the keys its line names. Sealed
// as a member's are; they go once the kakel is a member.
const hubKeysFile = "kakel_key"

// hubKeysID names the keys at path in the keyring, which every folder of
// kakel's shares: each path has a name of its own there.
func hubKeysID(path string) string {
	if abs, err := filepath.Abs(path); err == nil {
		path = abs
	}
	sum := sha256.Sum256([]byte(path))
	return "kakel-hub-kakel-" + hex.EncodeToString(sum[:16])
}

// HubKeys are the keys of the kakel that runs the hub kept in dir, while
// it is in no network: made the first time, and the same at every start
// after, so the hub's line stays the same.
func HubKeys(dir string) (Keys, error) {
	path := filepath.Join(dir, hubKeysFile)
	raw, _, err := keyseal.Read(path, hubKeysID(path))
	if err == nil {
		k, err := decodeKeys(raw)
		if err != nil {
			return Keys{}, fmt.Errorf("%s: %w", path, err)
		}
		return k, nil
	}
	if _, serr := os.Stat(path); !errors.Is(serr, fs.ErrNotExist) {
		return Keys{}, fmt.Errorf("couldn't read the keys of this kakel's hub: %w", err)
	}
	k, err := NewKeys()
	if err != nil {
		return Keys{}, err
	}
	if raw, err = k.encode(); err != nil {
		return Keys{}, err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return Keys{}, err
	}
	if _, err := keyseal.Write(path, hubKeysID(path), raw); err != nil {
		return Keys{}, fmt.Errorf("couldn't keep the keys of this kakel's hub: %w", err)
	}
	return k, nil
}

// dropHubKeys takes the keys HubKeys kept away: the member holds them
// now.
func dropHubKeys(dir string) {
	path := filepath.Join(dir, hubKeysFile)
	_ = keyseal.Remove(path, hubKeysID(path))
}

// OwnHub is the hub this kakel runs, which a network claimed: what
// JoinOwnHub reaches it by.
type OwnHub struct {
	// Dir is the hub's folder, where HubKeys kept this kakel's keys.
	Dir string
	// Pin is the hub's certificate's, Door the door key it knocks with
	// now, and At where this kakel alone reaches it, as on loopback.
	Pin  []byte
	Door []byte
	At   []string
	// Genesis is the hash of the first roster version the hub took, with
	// its claim token: trusted, as the hub runs here.
	Genesis []byte
	// DeviceName is what this kakel is called in the network.
	DeviceName string
}

// ErrNotNamedYet says the hub's roster doesn't list this kakel yet: a
// laptop or desktop claimed the hub with another line, or the roster that
// names this kakel is on its way.
var ErrNotNamedYet = errors.New("the hub belongs to a network that doesn't list this kakel: claim it with the line this kakel printed")

// JoinOwnHub makes this kakel a member of the network that claimed the
// hub it runs: it reads the roster from its own hub, as the device the
// hub's line named, trusts it from the version the claim let in, and
// takes the data key, once the hub holds it for this kakel. It returns
// the member, which may still wait for its key (Approved).
func JoinOwnHub(ctx context.Context, root string, h OwnHub) (*Member, error) {
	if m, err := Find(root); err != nil || m != nil {
		if err == nil {
			err = ErrInNetwork
		}
		return nil, err
	}
	keys, err := HubKeys(h.Dir)
	if err != nil {
		return nil, err
	}
	if len(h.Genesis) == 0 {
		return nil, errors.New("the hub belongs to no network yet")
	}
	rl := network.Relay{Address: network.HubAddress(), Pin: slices.Clone(h.Pin), Hub: &network.Hub{Port: 1}}
	c := hubClient(rl, keys.Device, h.Door, h.At, false, nil)
	defer c.Close()
	each, cancel := context.WithTimeout(ctx, answerWithin)
	pull, err := c.Rosters(each, 0)
	cancel()
	if err != nil {
		if notHere(err) {
			return nil, ErrNotNamedYet
		}
		return nil, fmt.Errorf("this kakel's own hub didn't answer: %w", err)
	}
	var trusted *network.Roster
	var first network.SignedRoster
	for _, sr := range pull.Rosters {
		if r, err := network.Trust(sr, h.Genesis); err == nil {
			trusted, first = r, sr
			break
		}
	}
	if trusted == nil {
		return nil, errors.New("this kakel's own hub doesn't hold the roster it was claimed with")
	}
	dev := keys.Line(network.RoleServer)
	m, err := start(root, Info{Network: trusted.Network, Device: dev.ID, DeviceName: h.DeviceName, Role: network.RoleServer,
		// It never gives up: the roster lists it from the start.
		Joining: &Joining{Expires: math.MaxInt32}}, keys)
	if err != nil {
		return nil, err
	}
	if err := m.Store.StartRoster(first, trusted); err != nil {
		m.abandon()
		return nil, err
	}
	// Its own hub took them with the claim token this kakel made: the
	// versions before the one that names the hub are no news to ask about.
	if _, _, err := m.kept(m.Store.PutRun(pull.Rosters, nil)); err != nil {
		m.abandon()
		return nil, err
	}
	newest, err := m.Roster()
	if err != nil {
		m.abandon()
		return nil, err
	}
	d, in := newest.Device(dev.ID)
	if !in || d.Role != network.RoleServer || !bytes.Equal(d.BoxKey, dev.BoxKey) || !bytes.Equal(d.HostKey, dev.HostKey) {
		m.abandon()
		return nil, ErrNotNamedYet
	}
	for _, r := range newest.Relays {
		if r.Hub != nil && r.Hub.Device == dev.ID && len(h.At) > 0 {
			m.SetHubAt(r.Address, h.At)
		}
	}
	if err := m.settle(); err != nil {
		m.abandon()
		return nil, err
	}
	dropHubKeys(h.Dir)
	if _, err := m.Approved(ctx); err != nil {
		return m, err
	}
	return m, nil
}

// claimHub gives a hub its first network. Tests swap it to cut AddHub
// off between its two steps.
var claimHub = (*relay.NetworkClient).PushRosters

// AddHub adds the hub a kakelhub1. line names to the network, after the
// relays the roster lists: the roster names it, and the kakel that runs
// it as a server unless it is in the network already, in one version;
// the hub is given the network with its claim token, and then the rest
// of it with the network's door key, which it takes in place of its own.
// lan are where it answers at home, from the line.
//
// The hub is asked first whether it takes the line, so a wrong one leaves
// the roster as it is. Cut off after the roster named it, AddHub goes on
// from there when it is given the line again.
func (m *Member) AddHub(ctx context.Context, l relay.HubLine, admin ed25519.PrivateKey) error {
	if m.Info.Role != network.RoleAdmin {
		return ErrNotAdmin
	}
	r, err := m.Roster()
	if err != nil {
		return err
	}
	if len(r.DoorKey) != network.DoorKeySize {
		return errors.New("this network has no hub over UDP yet, so it has no door key for another: let its hub take kakels over UDP first")
	}
	kakel := l.Kakel()
	if d, in := r.Device(kakel.ID); in && d.Role != network.RoleServer {
		return errors.New("the hub's line names a laptop or desktop of the network as its kakel: print it again with kakel -hub-claim")
	}
	byPin := func(x network.Relay) bool { return bytes.Equal(x.Pin, l.Pin) }
	rl := network.Relay{Address: network.HubAddress(), Pin: slices.Clone(l.Pin),
		Hub:       &network.Hub{Device: kakel.ID, Port: l.Port, Hosts: slices.Clone(l.Hosts), TCP: l.TCP},
		WireGuard: &network.RelayWG{Key: slices.Clone(l.WireGuard), Port: l.Port}}
	listed := slices.IndexFunc(r.Relays, byPin)
	if listed >= 0 {
		rl.Address = r.Relays[listed].Address
	}
	// Its own door key first: it takes the network's only once it holds
	// the roster.
	own := hubClient(rl, m.keys().Device, l.Door, l.LAN, false, nil)
	defer own.Close()
	asked := []*relay.NetworkClient{own}
	if listed >= 0 {
		// Added before: to the end, and it knocks with the network's door
		// key, or cut off, and it still waits with its own.
		nc := m.clientAs(r.Relays[listed], m.keys().Device)
		defer nc.Close()
		asked = append(asked, nc)
	}
	theirs, err := firstRosters(ctx, asked)
	if err != nil {
		return hubLineWords(err, rl)
	}
	if len(theirs.Rosters) > 0 {
		if listed >= 0 {
			return fmt.Errorf("the hub at %s is in the network already", r.Relays[listed].Where())
		}
		return fmt.Errorf("the hub at %s belongs to a network already", rl.Where())
	}
	if _, err := own.PushRosters(ctx, relay.RosterPush{Claim: l.Token, Kakel: &kakel}); err != nil {
		return hubLineWords(err, rl)
	}
	if !hubListed(r, rl, kakel.ID) {
		if err := m.changeRelays(ctx, admin, nil, func(next *network.Roster) bool {
			if hubListed(next, rl, kakel.ID) {
				return false
			}
			if _, in := next.Device(kakel.ID); !in {
				next.Devices = append(next.Devices, kakel)
			}
			if slices.ContainsFunc(next.Relays, byPin) {
				// Cut off before, and the hub started anew since, as with
				// another -hub-name. It says yes to that once it holds the
				// network, below.
				return len(next.Devices) > len(r.Devices)
			}
			next.Relays = append(next.Relays, rl)
			return true
		}); err != nil {
			return err
		}
	}
	m.SetHubLAN(rl.Address, l.LAN)
	held, err := m.Store.Rosters(0)
	if err != nil {
		return err
	}
	push := relay.RosterPush{Rosters: held, Claim: l.Token}
	if v, ok, err := m.Store.Vouch(); err == nil && ok {
		push.Vouch = &v
	}
	if _, err := claimHub(own, ctx, push); err != nil && !holds(ctx, own, held[len(held)-1]) {
		return fmt.Errorf("the roster lists the hub at %s now, but it didn't take the network: %w. "+
			"Add it again with the same line", rl.Where(), hubLineWords(err, rl))
	}
	if err := m.hubFollowsLine(ctx, rl, kakel.ID, admin); err != nil {
		return fmt.Errorf("the hub at %s is in the network, but the network still says it is reached as before: %w", rl.Where(), hubLineWords(err, rl))
	}
	// From here on it knocks with the network's door key, as every kakel
	// does.
	nc := m.clientAs(rl, m.keys().Device)
	defer nc.Close()
	if _, _, err := m.Sync(ctx, nc, 0); err != nil {
		return fmt.Errorf("the hub at %s holds the network, but didn't take all of it yet; it is given the rest on the next sync: %w", rl.Where(), err)
	}
	if _, err := m.MendKeysOn(ctx, nc); err != nil {
		return fmt.Errorf("the hub at %s holds the network, but not its keys yet; they go on the next sync: %w", rl.Where(), err)
	}
	return nil
}

// hubFollowsLine makes the entry of the hub rl, which holds the network
// now, say how its line has it, when it was started anew after AddHub named
// it and was cut off. The hub says yes to that itself, reached as the line
// says. The names it had stay after its new ones: it gives none up for
// another kakel.
func (m *Member) hubFollowsLine(ctx context.Context, rl network.Relay, kakel string, admin ed25519.PrivateKey) error {
	r, err := m.Roster()
	if err != nil || hubListed(r, rl, kakel) {
		return err
	}
	was := m.HubAt(rl.Address)
	m.SetHubAt(rl.Address, slices.Concat(was, rl.HubAddrs()))
	defer m.SetHubAt(rl.Address, was)
	return m.changeRelays(ctx, admin, nil, func(next *network.Roster) bool {
		i := slices.IndexFunc(next.Relays, func(x network.Relay) bool { return bytes.Equal(x.Pin, rl.Pin) })
		if i < 0 || hubListed(next, rl, kakel) {
			return false
		}
		set := next.Relays[i]
		h := *rl.Hub
		if set.Hub != nil {
			h.Moves, h.Unknown = set.Hub.Moves, set.Hub.Unknown
			for _, n := range set.Hub.Hosts {
				if !slices.Contains(h.Hosts, n) {
					h.Hosts = append(slices.Clone(h.Hosts), n)
				}
			}
		}
		set.Hub, set.WireGuard = &h, rl.WireGuard
		next.Relays[i] = set
		return true
	})
}

// hubListed reports whether r names the hub rl as it is now, its Address
// aside, and the kakel that runs it.
func hubListed(r *network.Roster, rl network.Relay, kakel string) bool {
	if _, in := r.Device(kakel); !in {
		return false
	}
	return slices.ContainsFunc(r.Relays, func(x network.Relay) bool {
		return bytes.Equal(x.Pin, rl.Pin) && x.Hub != nil && x.Hub.Device == rl.Hub.Device && x.Hub.Port == rl.Hub.Port &&
			x.Hub.TCP == rl.Hub.TCP && slices.Equal(x.Hub.Hosts, rl.Hub.Hosts) &&
			x.WireGuard != nil && x.WireGuard.Port == rl.WireGuard.Port && bytes.Equal(x.WireGuard.Key, rl.WireGuard.Key)
	})
}

// firstRosters asks cs, ways to one hub, for its rosters, and gives the
// first answer; the error is the first of cs's when none answers.
func firstRosters(ctx context.Context, cs []*relay.NetworkClient) (relay.RosterPull, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	type answer struct {
		i    int
		pull relay.RosterPull
		err  error
	}
	got := make(chan answer, len(cs))
	for i, c := range cs {
		go func() {
			pull, err := c.Rosters(ctx, 0)
			got <- answer{i, pull, err}
		}()
	}
	var first error
	for range cs {
		a := <-got
		if a.err == nil {
			return a.pull, nil
		}
		if a.i == 0 {
			first = a.err
		}
	}
	return relay.RosterPull{}, first
}

// hubLineWords is relayWords for a hub reached with its line. One
// claimed already lets in its network's kakels alone, and soon after the
// claim answers the line's door key no more: then it can't be told from
// a hub that is off.
func hubLineWords(err error, rl network.Relay) error {
	switch {
	case relay.KeyRefused(err) && !notHere(err):
		return errors.New("this hub was claimed already: a line works once. On the server, kakel -hub-claim says so too")
	case errors.Is(err, relay.ErrHubSilent):
		return fmt.Errorf("no answer from the hub at %s: it is off, its port isn't forwarded to it, or this network blocks UDP. "+
			"Or it was claimed already: then it doesn't answer to its line any more. On the server, kakel -hub-claim says which", rl.Where())
	}
	return relayWords(err, rl)
}
