package netmember

import (
	"bytes"
	"crypto/ed25519"
	"net/netip"
	"slices"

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
	// NewsAdminKey is an admin key that belongs to no kakel
	// (network.LooseKeysAdded): Key says which.
	NewsAdminKey
	// NewsAdminKeyOff is such a key taken off.
	NewsAdminKeyOff
	// NewsAddrs is addresses that phones open, added, NewsAddrsOff such taken
	// off, and NewsAddrsChanged such that go elsewhere, have another name, or
	// are carried by other hubs: Addrs, and AddrsWas as they were.
	NewsAddrs
	NewsAddrsOff
	NewsAddrsChanged
	// NewsNames is that phones may open them by name now, and NewsNamesOff that
	// they may not any more.
	NewsNames
	NewsNamesOff
	// NewsLine is a kakel with another key in its line, though it is the same
	// one: no kakel does that, but a newer one might.
	NewsLine
	// NewsSheet is a recovery sheet in place of the old one.
	NewsSheet
	// NewsSecrets is a laptop or desktop that may open the synced secrets now, or
	// with another vault key, and NewsSecretsOff one that may not any more, and
	// is still in the network: Device, and Vault is its key.
	NewsSecrets
	NewsSecretsOff
	// NewsOther is something that this kakel doesn't know, as a newer one wrote
	// it.
	NewsOther
	// NewsPhoneUse is a phone that may use other computers in its browser
	// now, or none, or that may open kakel there at all: Phones, and Use as it
	// is now, nil for none (newskakel.go).
	NewsPhoneUse
	// NewsPhoneBrowsers is browsers paired with a phone, and
	// NewsPhoneBrowsersOff such removed: Phones, and Browsers.
	NewsPhoneBrowsers
	NewsPhoneBrowsersOff
	// NewsPhonePIN is a phone's PIN set, changed or cleared, and
	// NewsPhonePINOff one that asks for no PIN now: Phones, and Use.
	NewsPhonePIN
	NewsPhonePINOff
	// NewsKakelHub is a hub that shows kakel on the phones now, at
	// KakelAddr, and NewsKakelHubOff one that no longer does: Hub.
	NewsKakelHub
	NewsKakelHubOff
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
	Key    ed25519.PublicKey
	Vault  []byte
	// Addrs are the phones' addresses it is about, and AddrsWas what each was.
	Addrs, AddrsWas []network.PhoneAddr
	// Use is what the phone may use in its browser now, nil for nothing,
	// and Browsers the browsers' keys it is about.
	Use      *network.PhoneKakel
	Browsers []network.PhoneBrowser
	// KakelAddr is where the hub shows kakel.
	KakelAddr netip.Addr
	// Follows says that it only goes with another change of the same version,
	// which is told: it is for the log.
	Follows bool
	// Before says, in Lost, that it was done before the list was shown, on
	// another side of the network.
	Before bool
	// Version is the one that did it.
	Version uint64
	// By is the device that signed it, by the ID it has now, "" when the
	// roster ties its key to none. ByCode says the recovery code did, and
	// Here that it was used on this kakel, since it started.
	By     string
	ByCode bool
	Here   bool
}

// News is what the versions after was did, up to now, each said on its own, as
// the steps of one change may come at different times. What came after now is
// left for the next time, or it would be said twice: another version may be
// held by then. With no now, or one that was lost, it goes up to the newest. Every change network.HubEdits
// finds is in it, so none goes unsaid. When was lost to another version, it is
// what is different now.
func (m *Member) News(was, now *network.Roster) []News {
	held, rs, err := m.chain()
	if err != nil || was == nil {
		return nil
	}
	at := func(x *network.Roster) int {
		return slices.IndexFunc(rs, func(r *network.Roster) bool { return x != nil && bytes.Equal(r.Hash(), x.Hash()) })
	}
	top := at(now)
	if top < 0 {
		top = len(rs) - 1
	}
	ids := sameKakels(rs, held)
	var out []News
	if i := at(was); i >= 0 {
		for ; i < top; i++ {
			out = append(out, news(rs[i], rs[i+1], rs[i], held[i+1].Signer, ids)...)
		}
	} else {
		// The newest was signed on the one before it here, not on was.
		out = news(was, rs[top], rs[max(top-1, 0)], held[top].Signer, ids)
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
	before, after := idsOf(was), idsOf(now)
	for _, d := range was.Devices {
		if after[d.ID] {
			continue
		}
		if old != "" || len(d.Admin) == 0 || !bytes.Equal(d.Admin, signer) {
			return "", "", false
		}
		old = d.ID
	}
	for _, d := range now.Devices {
		if before[d.ID] {
			continue
		}
		if fresh != "" || d.Role != network.RoleAdmin {
			return "", "", false
		}
		fresh = d.ID
	}
	return old, fresh, old != "" && fresh != ""
}

// idsOf are the IDs of r's kakels, to look up: a stolen computer can sign in
// thousands of them.
func idsOf(r *network.Roster) map[string]bool {
	ids := make(map[string]bool, len(r.Devices))
	for _, d := range r.Devices {
		ids[d.ID] = true
	}
	return ids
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
	who := News{Version: now.Version, By: nowCalled(same, by), ByCode: by == "" && (from.IsRecoveryKey(signer) || was.IsRecoveryKey(signer))}
	say := func(kind NewsKind, fill func(n *News)) {
		n := who
		n.Kind = kind
		fill(&n)
		out = append(out, n)
	}
	if who.ByCode {
		// The sheet leaves out what the kakel it is used on doesn't know. That
		// is one thing to say, and no change of the kakels and phones it was
		// written beside.
		if w, unknown := was.WithoutUnknown(); len(unknown) > 0 {
			if _, still := now.WithoutUnknown(); len(still) == 0 {
				was = w
				defer say(NewsOther, func(*News) {})
			}
		}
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
	before, after := idsOf(was), idsOf(now)
	for _, d := range was.Devices {
		if !after[d.ID] && !keys {
			say(NewsRemoved, func(n *News) { n.Device = d })
		}
	}
	for _, d := range now.Devices {
		if !before[d.ID] {
			kind := NewsLetIn
			if keys {
				kind = NewsKeys
			}
			say(kind, func(n *News) { n.Device, n.Was = d, old })
		}
	}
	for _, k := range network.LooseKeysAdded(was, now) {
		say(NewsAdminKey, func(n *News) { n.Key = k })
	}
	var in, off, codes []string
	for _, p := range was.Phones {
		if q, still := now.Phone(p.ID); !still {
			off = append(off, p.ID)
		} else if !samePhone(p, q) {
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
	addrsNews(was, now, len(network.HubEdits(was, now)) > 0, say)
	kakelNews(was, now, say)
	secretsNews(was, now, old, fresh, say)
	told := len(out) > 0
	otherNews(was, now, say)
	for i := range out {
		// Every use of the sheet makes a new one: that is news only when
		// nothing else says that it was used.
		out[i].Follows = out[i].Follows || out[i].Kind == NewsSheet && told
	}
	return out
}

// Came is a kakel, a hub or a relay that another kakel added to the network,
// and that is in it still.
type Came struct {
	// Device is the kakel, and Relay the hub or relay, the one or the other.
	Device network.Device
	Relay  *network.Relay
	// LetIn is who added it.
	LetIn SheetBy
}

// CameBy are the kakels, hubs and relays that the kakel device added, and
// those that any of them added, as they may be whoever has device: what to
// look at as it is removed. phones are the phones it let in or gave their
// keys. This kakel isn't in it, nor what it added itself.
func (m *Member) CameBy(device string) (out []Came, phones []string) {
	look, err := m.lookHeld()
	if err != nil {
		return nil, nil
	}
	listed := map[string]bool{device: true, m.Info.Device: true}
	for _, w := range look.Rows {
		by := w.LetIn.Through(device)
		switch {
		case !w.In:
		case w.Kind == SheetPhone:
			if by && !w.Changed.Known || w.Changed.Through(device) {
				phones = append(phones, w.ID)
			}
		case !by || listed[w.ID]:
		case w.Kind == SheetKakel:
			listed[w.ID] = true
			out = append(out, Came{Device: w.Device, LetIn: w.LetIn})
		case w.Kind == SheetHub && (w.Hub.Hub == nil || !listed[w.Hub.Hub.Device]):
			// One that a kakel listed runs goes with that.
			rl := w.Hub
			out = append(out, Came{Relay: &rl, LetIn: w.LetIn})
		}
	}
	return out, phones
}
