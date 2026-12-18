package netmember

import (
	"bytes"
	"crypto/ed25519"
	"slices"
	"time"

	"github.com/marrasen/kakel/network"
)

// NewsKind is what a version did to the network that its user is told.
type NewsKind int

// The kinds of news.
const (
	// NewsHub is a change of a hub, and NewsRelay one of a relay that is no
	// hub: Hub, Old and Edit say which.
	NewsHub NewsKind = iota
	NewsRelay
	// NewsLetIn is a kakel let in, and NewsRemoved one taken off.
	NewsLetIn
	NewsRemoved
	// NewsKeys is a kakel with new keys in place of its old ones: the same
	// computer, under another ID.
	NewsKeys
	// NewsPhones is phones let in, NewsPhonesOff phones taken off, and
	// NewsPhoneKeys phones whose old codes were made useless.
	NewsPhones
	NewsPhonesOff
	NewsPhoneKeys
)

// News is one thing a version did that touches the user. An admin key alone
// can do it, and whoever has a computer of the user's has one, so each laptop
// and desktop says it all, with who signed it.
type News struct {
	Kind NewsKind
	// Hub is the hub or relay now, or the one that went, and Old the one
	// before it, empty for one that is new. Edit is what was done to it.
	Hub, Old network.Relay
	Edit     network.HubEditKind
	// Device is the kakel it is about, Was its ID before it replaced its
	// keys, and Phones the phones' IDs.
	Device network.Device
	Was    string
	Phones []string
	// By is the device that signed it, by the ID it has now, "" when the
	// roster ties its key to none. ByCode says the recovery code did, and
	// Here that it was used on this kakel, since it started.
	By     string
	ByCode bool
	Here   bool
}

// News is what the versions after was did, each said on its own, as the steps
// of one change may come at different times. Every change network.HubEdits
// finds is in it, so none goes unsaid. When was lost to another version, it is
// what is different now.
func (m *Member) News(was *network.Roster) []News {
	held, rs, err := m.chain()
	if err != nil || was == nil {
		return nil
	}
	top := len(rs) - 1
	now := sameKakels(rs, held)
	var out []News
	if i := slices.IndexFunc(rs, func(r *network.Roster) bool { return bytes.Equal(r.Hash(), was.Hash()) }); i >= 0 {
		for ; i < top; i++ {
			out = append(out, news(rs[i], rs[i+1], rs[i], held[i+1].Signer, now)...)
		}
	} else {
		// The newest was signed on the one before it here, not on was.
		out = news(was, rs[top], rs[max(top-1, 0)], held[top].Signer, now)
	}
	for i := range out {
		if out[i].ByCode {
			out[i].Here = m.usedHere(held, rs)
		}
	}
	return out
}

// usedHere reports whether the newest version held that a recovery code
// signed was signed on this kakel since it started.
func (m *Member) usedHere(held []network.SignedRoster, rs []*network.Roster) bool {
	m.usedMu.Lock()
	defer m.usedMu.Unlock()
	for i := len(rs) - 1; i > 0; i-- {
		if rs[i-1].IsRecoveryKey(held[i].Signer) {
			return slices.ContainsFunc(m.used, func(h []byte) bool { return bytes.Equal(h, rs[i].Hash()) })
		}
	}
	return false
}

// usedCode notes that this kakel signed r with the recovery code.
func (m *Member) usedCode(r *network.Roster) {
	m.usedMu.Lock()
	defer m.usedMu.Unlock()
	m.used = append(m.used, r.Hash())
}

// newKeysOf says whether the version now, signed by signer on was, is a kakel
// replacing its own keys (ReplaceKeys): its ID before, and after.
func newKeysOf(was, now *network.Roster, signer ed25519.PublicKey) (old, fresh string, ok bool) {
	for _, d := range was.Devices {
		if _, in := now.Device(d.ID); in {
			continue
		}
		if old != "" || len(d.Admin) == 0 || !bytes.Equal(d.Admin, signer) {
			return "", "", false
		}
		old = d.ID
	}
	for _, d := range now.Devices {
		if _, in := was.Device(d.ID); in {
			continue
		}
		if fresh != "" || d.Role != network.RoleAdmin {
			return "", "", false
		}
		fresh = d.ID
	}
	return old, fresh, old != "" && fresh != ""
}

// sameKakels is, by the ID a kakel had in one of rs before it replaced its
// keys, the one it has after.
func sameKakels(rs []*network.Roster, held []network.SignedRoster) map[string]string {
	out := map[string]string{}
	for i := 1; i < len(rs); i++ {
		if old, fresh, ok := newKeysOf(rs[i-1], rs[i], held[i].Signer); ok {
			out[old] = fresh
		}
	}
	return out
}

// nowCalled is the ID that the kakel id goes by now.
func nowCalled(same map[string]string, id string) string {
	for range len(same) {
		next, ok := same[id]
		if !ok {
			break
		}
		id = next
	}
	return id
}

// signerOf is the kakel of r whose admin key signer is, "" for none.
func signerOf(r *network.Roster, signer ed25519.PublicKey) string {
	for _, d := range r.Devices {
		if len(d.Admin) > 0 && bytes.Equal(d.Admin, signer) {
			return d.ID
		}
	}
	return ""
}

// news is what is different in now from was. signer signed now, on from.
func news(was, now, from *network.Roster, signer ed25519.PublicKey, same map[string]string) (out []News) {
	by := signerOf(from, signer)
	if by == "" {
		by = signerOf(was, signer)
	}
	who := News{By: nowCalled(same, by), ByCode: by == "" && (from.IsRecoveryKey(signer) || was.IsRecoveryKey(signer))}
	say := func(kind NewsKind, fill func(n *News)) {
		n := who
		n.Kind = kind
		fill(&n)
		out = append(out, n)
	}
	old, fresh, keys := newKeysOf(was, now, signer)
	for _, e := range network.HubEdits(was, now) {
		kind := NewsRelay
		if e.Hub() {
			kind = NewsHub
		}
		if keys && e.Kind == network.HubTaken && e.Old != nil && e.New != nil && bytes.Equal(e.Old.Pin, e.New.Pin) &&
			e.Old.Hub != nil && e.New.Hub != nil && e.Old.Hub.Device == old && e.New.Hub.Device == fresh {
			// The same hub, of the same computer.
			a, b := *e.Old, *e.New
			h := *a.Hub
			h.Device = fresh
			h.Moves = b.Hub.Moves
			a.Hub = &h
			if network.RelayChange(a, b) == network.HubSame {
				continue
			}
		}
		say(kind, func(n *News) {
			n.Edit = e.Kind
			if e.Old != nil {
				n.Old, n.Hub = *e.Old, *e.Old
			}
			if e.New != nil && e.Kind != network.HubDropped {
				n.Hub = *e.New
			}
		})
	}
	for _, d := range was.Devices {
		if _, in := now.Device(d.ID); !in && !keys {
			say(NewsRemoved, func(n *News) { n.Device = d })
		}
	}
	for _, d := range now.Devices {
		if _, in := was.Device(d.ID); !in {
			kind := NewsLetIn
			if keys {
				kind = NewsKeys
			}
			say(kind, func(n *News) { n.Device, n.Was = d, old })
		}
	}
	var in, off, codes []string
	for _, p := range was.Phones {
		if q, still := now.Phone(p.ID); !still {
			off = append(off, p.ID)
		} else if !bytes.Equal(p.WireGuard, q.WireGuard) {
			codes = append(codes, p.ID)
		}
	}
	for _, p := range now.Phones {
		if _, before := was.Phone(p.ID); !before {
			in = append(in, p.ID)
		}
	}
	for _, x := range []struct {
		kind NewsKind
		ids  []string
	}{{NewsPhones, in}, {NewsPhonesOff, off}, {NewsPhoneKeys, codes}} {
		if len(x.ids) > 0 {
			say(x.kind, func(n *News) { n.Phones = x.ids })
		}
	}
	return out
}

// Came is a kakel, a hub or a relay that another kakel added to the network,
// and that is in it still.
type Came struct {
	// Device is the kakel, and Relay the hub or relay, the one or the other.
	Device network.Device
	Relay  *network.Relay
	// At is when this kakel heard of it, zero when unknown.
	At time.Time
}

// CameBy are the kakels, hubs and relays that the kakel device added, and
// those that any of them added, as they may be whoever has device: what to
// look at as it is removed. phones are the phones it let in or gave their
// keys. What this kakel did itself isn't in it, nor is this kakel.
func (m *Member) CameBy(device string) (out []Came, phones []string) {
	held, rs, err := m.chain()
	if err != nil {
		return nil, nil
	}
	now := rs[len(rs)-1]
	same := sameKakels(rs, held)
	its := newClan(device)
	for old := range same {
		if nowCalled(same, old) == device {
			its.ids[old] = true
		}
	}
	its.knows(rs[0])
	at := map[string]time.Time{}
	var pins [][]byte
	for i := 1; i < len(rs); i++ {
		if !its.signed(held[i]) {
			its.knows(rs[i])
			continue
		}
		when := m.Store.RosterAt(rs[i].Version)
		for _, n := range news(rs[i-1], rs[i], rs[i-1], held[i].Signer, nil) {
			switch {
			case n.Kind == NewsLetIn || n.Kind == NewsKeys:
				if nowCalled(same, n.Device.ID) != m.Info.Device {
					its.ids[n.Device.ID] = true
					at[nowCalled(same, n.Device.ID)] = when
				}
			case (n.Kind == NewsHub || n.Kind == NewsRelay) && (n.Edit == network.HubAdded || n.Edit == network.HubTaken):
				pins = append(pins, n.Hub.Pin)
				at[string(n.Hub.Pin)] = when
			case n.Kind == NewsPhones || n.Kind == NewsPhoneKeys:
				for _, id := range n.Phones {
					if p, ok := now.Phone(id); ok && !slices.Contains(phones, id) {
						if q, _ := rs[i].Phone(id); bytes.Equal(p.WireGuard, q.WireGuard) {
							phones = append(phones, id)
						}
					}
				}
			}
		}
		its.knows(rs[i])
	}
	for _, d := range now.Devices {
		if when, ok := at[d.ID]; ok && d.ID != device && d.ID != m.Info.Device {
			out = append(out, Came{Device: d, At: when})
		}
	}
	for i, rl := range now.Relays {
		runs := ""
		if rl.Hub != nil {
			runs = rl.Hub.Device
		}
		_, listed := at[runs]
		if runs == device && runs != "" || runs == m.Info.Device || listed ||
			!slices.ContainsFunc(pins, func(p []byte) bool { return bytes.Equal(p, rl.Pin) }) {
			// One that its kakel runs goes with that.
			continue
		}
		out = append(out, Came{Relay: &now.Relays[i], At: at[string(rl.Pin)]})
	}
	return out, phones
}
