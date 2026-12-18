package netmember

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/serve"
)

// Your kakels reach each other: who the roster lets in to this kakel,
// how this kakel signs in to another, and what two kakels of the network
// say as they meet over serve.

// LetIn are the kakels the roster r lets in to this one, self: every
// admin device, laptops and desktops, which get Everything. A server
// device gets nothing on the user's other kakels by default.
func LetIn(r *network.Roster, self string) []network.Device {
	if r == nil {
		return nil
	}
	var out []network.Device
	for _, d := range r.Devices {
		if d.ID != self && d.Role == network.RoleAdmin {
			out = append(out, d)
		}
	}
	return out
}

// Allowed are the keys of the kakels r lets in to self, named by names
// (device ID to name) where it has one, for serve.
func Allowed(r *network.Roster, self string, names map[string]string) *serve.Allowed {
	var lines []string
	for _, d := range LetIn(r, self) {
		pub, err := ssh.NewPublicKey(d.DeviceKey)
		if err != nil {
			continue
		}
		name := strings.Join(strings.Fields(names[d.ID]), " ")
		if name == "" {
			name = "kakel " + network.IDPrefix(d.ID)
		}
		lines = append(lines, strings.TrimSpace(string(ssh.MarshalAuthorizedKey(pub)))+" "+name)
	}
	a, err := serve.ParseAllowed([]byte(strings.Join(lines, "\n")), "the network's roster")
	if err != nil {
		return &serve.Allowed{}
	}
	return a
}

// LetsIn reports whether key, an SSH public key as its wire bytes, is
// the device key of a kakel the roster held lets in to this one.
func (m *Member) LetsIn(key []byte) bool {
	r, err := m.Roster()
	if err != nil {
		return false
	}
	for _, d := range LetIn(r, m.Info.Device) {
		pub, err := ssh.NewPublicKey(d.DeviceKey)
		if err == nil && bytes.Equal(pub.Marshal(), key) {
			return true
		}
	}
	return false
}

// DeviceSigner is this kakel's device key, to sign in to another kakel
// of the network with.
func (m *Member) DeviceSigner() (ssh.Signer, error) { return ssh.NewSignerFromKey(m.Keys.Device) }

// HostSigner is this kakel's network host key, which it shows the kakels
// of its network that reach it through the relay.
func (m *Member) HostSigner() (ssh.Signer, error) { return ssh.NewSignerFromKey(m.Keys.Host) }

// HostKeyOf is the network host key the roster lists for device, as an
// SSH key.
func HostKeyOf(r *network.Roster, device string) (ssh.PublicKey, error) {
	if r == nil {
		return nil, network.ErrNoRoster
	}
	d, ok := r.Device(device)
	if !ok {
		return nil, fmt.Errorf("the network's roster no longer lists the kakel %s", network.IDPrefix(device))
	}
	return ssh.NewPublicKey(ed25519.PublicKey(d.HostKey))
}

// Hello is where this kakel stands in its network, to say to another as
// they meet: the roster version and the record heads held. It is false
// while it holds no roster.
func (m *Member) Hello() (serve.NetHello, bool) {
	r, err := m.Roster()
	if err != nil {
		return serve.NetHello{}, false
	}
	h := serve.NetHello{Network: r.Network, Roster: r.Version, Hash: r.Hash()}
	if heads, err := m.Store.Heads(); err == nil && len(heads) > 0 {
		h.Heads, _ = json.Marshal(heads)
	}
	return h, true
}

// After are the signed roster versions held after v, for a kakel that is
// behind.
func (m *Member) After(v uint64) json.RawMessage {
	rs, err := m.Store.Rosters(v)
	if err != nil || len(rs) == 0 {
		return nil
	}
	raw, _ := json.Marshal(rs)
	return raw
}

// heardWithin is how long Heard asks the relays about a fork the
// recovery key signed.
const heardWithin = 30 * time.Second

// mostHandedOver is how many roster versions one kakel takes from
// another in one meeting. Each is checked along the whole chain held,
// so it stays small: one further behind than this catches up from the
// relays.
const mostHandedOver = 128

// Limits on what is read of another kakel's side of a fork (Back): as many
// versions, and as many bytes of them, at the most.
const (
	mostReadBack      = 4096
	mostReadBackBytes = 16 << 20
)

// readBackFirst is how many versions before the newest both may hold the two
// are looked for a shared one in first.
const readBackFirst = 64

// Back says whether the kakel standing at they is on another side of a fork,
// and reads that side with ask, which hands over the other's versions after
// one, from where the two parted on. It returns the number of the newest
// version both hold, and the other's from that one on: fewer, or what it
// handed over first, when they can't be had (splitSide.Short,
// splitKept.Unread). With ask nil it only says whether they are apart.
func (m *Member) Back(they serve.NetHello, ask func(after uint64) (json.RawMessage, error)) (rosters json.RawMessage, parted uint64, apart bool) {
	held, rs, err := m.chain()
	if err != nil || they.Network != rs[0].Network || len(they.Hash) == 0 {
		return nil, 0, false
	}
	read := func(raw json.RawMessage) (out []network.SignedRoster) {
		_ = json.Unmarshal(raw, &out)
		return out
	}
	// shared is the index here of the newest version the run page goes on
	// from or holds, -1 for none.
	shared := func(page []network.SignedRoster) int {
		if k := partedAt(held, page); k >= 0 || len(page) == 0 {
			return k
		}
		first, err := openSigned(page[0])
		if err != nil {
			return -1
		}
		return slices.IndexFunc(rs, func(r *network.Roster) bool { return bytes.Equal(r.Hash(), first.Prev) })
	}
	top := rs[len(rs)-1]
	handed := read(they.Rosters)
	switch {
	case they.Roster < rs[0].Version:
		// Further behind than this kakel's first version: it can't tell.
		return nil, 0, false
	case they.Roster <= top.Version:
		if bytes.Equal(rs[they.Roster-rs[0].Version].Hash(), they.Hash) {
			return nil, 0, false
		}
	case len(handed) == 0 || shared(handed) == len(rs)-1:
		// Ahead, and it goes on from this kakel's newest.
		return nil, 0, false
	}
	if ask == nil {
		return nil, 0, true
	}
	run := handed
	for back, low := uint64(readBackFirst), min(they.Roster, top.Version); shared(run) < 0; back *= 8 {
		after := low - min(low, back)
		raw, err := ask(after)
		if err != nil {
			return they.Rosters, 0, true
		}
		if run = read(raw); after == 0 {
			break
		}
	}
	k := shared(run)
	if k < 0 {
		return they.Rosters, 0, true
	}
	size := 0
	for _, sr := range run {
		size += len(sr.Data)
	}
	for len(run) < mostReadBack && size < mostReadBackBytes {
		last, err := run[len(run)-1].Version()
		if err != nil || last >= they.Roster {
			break
		}
		raw, err := ask(last)
		if err != nil {
			break
		}
		more := read(raw)
		if len(more) == 0 {
			break
		}
		if v, err := more[0].Version(); err != nil || v != last+1 {
			break
		}
		for _, sr := range more {
			size += len(sr.Data)
		}
		run = append(run, more...)
	}
	if i := slices.IndexFunc(run, func(sr network.SignedRoster) bool { return bytes.Equal(sr.Data, held[k].Data) }); i >= 0 {
		run = run[i+1:]
	}
	raw, err := json.Marshal(append([]network.SignedRoster{held[k]}, run...))
	if err != nil {
		return they.Rosters, 0, true
	}
	return raw, rs[k].Version, true
}

// Heard takes what another kakel of the network said as they met: the
// roster versions it handed over, each checked along the chain held, and
// the heads, each checked against the roster. It reports whether it took
// a newer roster, and, when it kept a newer head, the records some head
// names at a later revision than this kakel holds: a sync then finds out
// whether the relay holds them back (SyncReport.Stale). A version that
// does not follow, or a head that does not check, is left, and said in
// the error.
func (m *Member) Heard(ctx context.Context, h serve.NetHello) (took bool, behind []string, err error) {
	r, err := m.Roster()
	if err != nil {
		return false, nil, err
	}
	if h.Network != r.Network {
		return false, nil, errors.New("that kakel is in another network")
	}
	var errs []error
	if len(h.Rosters) > 0 {
		var rs []network.SignedRoster
		if err := json.Unmarshal(h.Rosters, &rs); err != nil {
			return false, nil, fmt.Errorf("the rosters handed over could not be read: %w", err)
		}
		if len(rs) > mostReadBack {
			rs = rs[:mostReadBack]
		}
		// A version the recovery key signed is checked against what every
		// relay holds first (takeRoster), which takes a moment.
		ctx, cancel := context.WithTimeout(ctx, heardWithin)
		defer cancel()
		all := rs
		if held, err := m.Store.Rosters(0); err == nil {
			// Those held are passed over, so what is new comes first.
			if k := partedAt(held, rs); k >= 0 {
				rs = rs[1+slices.IndexFunc(rs, func(sr network.SignedRoster) bool { return bytes.Equal(sr.Data, held[k].Data) }):]
			}
		}
		rs = rs[:min(len(rs), mostHandedOver)]
		rs, refused := m.hubFirst(ctx, rs)
		if refused != nil {
			errs = append(errs, refused)
		}
	taking:
		for _, sr := range rs {
			// One relay that keeps others waiting is taken as one that
			// can't be read: the fork waits, and the syncs try it again.
			err := part(ctx, heardWithin, false, "", func(ctx context.Context) error { return m.takeRoster(ctx, sr, nil, true) })
			var wait *forkWaitsError
			switch {
			case err == nil:
			case errors.As(err, &wait), hubWaits(err):
				// It waits for the relays, or for a yes, which
				// Settings › Network asks for. None after it can be taken.
				errs = append(errs, err)
				break taking
			case errors.Is(err, network.ErrRosterFork), errors.Is(err, network.ErrDropsCode), errors.Is(err, network.ErrRosterGap):
				// The other kakel's side of a fork.
				if m.sawUpTo(all, h.Roster, err) {
					errs = append(errs, fmt.Errorf("the roster versions handed over are on another side of a fork than this kakel's: %w", err))
				} else {
					errs = append(errs, fmt.Errorf("the roster versions handed over don't reach back to one this kakel holds, so that side can't be read in full: %w", err))
				}
				break taking
			default:
				errs = append(errs, fmt.Errorf("a roster handed over doesn't check: %w", err))
				break taking
			}
		}
		now, err := m.Roster()
		if err != nil {
			return false, nil, err
		}
		took = now.Version != r.Version || !slices.Equal(now.Hash(), r.Hash())
		r = now
	}
	newer := false
	if len(h.Heads) > 0 {
		var heads []network.SignedHead
		if err := json.Unmarshal(h.Heads, &heads); err != nil {
			errs = append(errs, fmt.Errorf("the heads handed over could not be read: %w", err))
		}
		for _, sh := range heads {
			if _, err := network.OpenHead(r, sh); err != nil {
				errs = append(errs, fmt.Errorf("a head handed over doesn't check: %w", err))
				continue
			}
			switch err := m.Store.PutHead(sh); {
			case err == nil:
				newer = true
			case !errors.Is(err, network.ErrHeadOld):
				errs = append(errs, err)
			}
		}
	}
	if newer {
		behind = m.behindHeads(r)
	}
	return took, behind, errors.Join(errs...)
}

// behindHeads lists the records the heads held name at a later revision
// than this kakel holds, by ID.
func (m *Member) behindHeads(r *network.Roster) []string {
	ring, err := m.Store.Keyring(m.Keys.Box)
	if err != nil {
		return nil
	}
	signed, err := m.Store.Heads()
	if err != nil {
		return nil
	}
	heads := network.Heads{}
	for _, sh := range signed {
		if h, err := network.OpenHead(r, sh); err == nil {
			_ = heads.Add(h)
		}
	}
	var out []string
	for _, l := range m.lags(r, ring, heads) {
		out = append(out, l.id)
	}
	return out
}
