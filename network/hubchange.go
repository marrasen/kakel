package network

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/x509"
	json "encoding/json/v2"
	"errors"
	"slices"
	"strings"
)

// HubYes is a hub's word on a roster version that puts another hub in its
// place, takes it off, or changes what is said of it: its certificate, which the version before
// pins, and that certificate's signature over the hash of the version, so
// over all it says. With it, a kakel takes a planned move by itself: an
// admin key alone, a thief's say, can't (see HubChangeOf).
//
// It is made only for a version the hub itself took and keeps
// (relay/hubnew.go), so it can't be signed as the version is: it travels
// beside it, in SignedRoster. Without it the version is as good as any.
type HubYes struct {
	// Cert is the old hub's certificate, as DER.
	Cert []byte `json:"cert"`
	Sig  []byte `json:"sig"`
}

// mostYesCert is the largest certificate a yes holds.
const mostYesCert = 4 << 10

// HubChange says what a version does to the hubs and relays of the one
// before, and so who has to have said yes to it.
type HubChange int

// What a version does to the hubs, least first.
const (
	// HubSame leaves them as they were: it needs nobody's yes.
	HubSame HubChange = iota
	// HubWidened adds one, takes a plain relay off, or says that a plain
	// relay runs a hub. It is taken from a hub or relay the version before
	// names. Each kakel says it in a notice when it is about a hub.
	HubWidened
	// HubReplaced takes a hub off, with another in its place or not, or
	// says anything else of it: whose it is, or how it is reached. Only
	// that hub itself (HubYes), the recovery code, or the user says yes
	// to that, whoever it comes from.
	HubReplaced
)

// ErrNoYes says a hub's yes can't be made for a version.
var ErrNoYes = errors.New("network: the hub can say yes only to a version that changes it or takes it off")

// HubEditKind is what a version did to one hub or relay, in words for a
// person (netmember.HubNews).
type HubEditKind int

// What a version does to one hub or relay.
const (
	// HubAdded is one more, or a plain relay that became a hub.
	HubAdded HubEditKind = iota
	// HubDropped is one taken off, or made a plain relay.
	HubDropped
	// HubTaken is one in the place of another: with another certificate, or
	// with the same one and said to be another computer's.
	HubTaken
	// HubCert is a new certificate of the same kakel's hub.
	HubCert
	// HubElsewhere is the same one, reached another way.
	HubElsewhere
)

// HubEdit is one hub or relay a version changed.
type HubEdit struct {
	Kind HubEditKind
	// Change is how big it is: who has to have said yes.
	Change HubChange
	// Old is the entry before, nil for one added, and New the one after, nil
	// for one that is gone.
	Old, New *Relay
}

// Hub reports whether e is about a hub: one that is, was, or becomes one.
func (e HubEdit) Hub() bool {
	return e.Old != nil && e.Old.Hub != nil || e.New != nil && e.New.Hub != nil
}

// RelayChange says how big the change from old to now is, two entries with
// one certificate. Each hub speaks for itself: whatever a version says of
// one that is a hub already is big, also how it is reached. A wrong port or
// key for phones cuts everyone off as surely as another hub in its place.
// Only what is listed here is small, all of it about a plain relay: its
// WireGuard, a hub it starts itself, which is no kakel's, and what this
// kakel doesn't know.
func RelayChange(old, now Relay) HubChange {
	switch {
	case sameEntry(old, now):
		return HubSame
	case old.Hub != nil, old.Address != now.Address, now.Hub != nil && now.Hub.Device != "":
		return HubReplaced
	}
	return HubWidened
}

// sameEntry compares two entries in full, as the roster's bytes have them.
func sameEntry(a, b Relay) bool {
	x, xerr := json.Marshal(a)
	y, yerr := json.Marshal(b)
	return xerr == nil && yerr == nil && bytes.Equal(x, y)
}

// HubEdits is what next, which follows cur, does to each of cur's hubs and
// relays, one edit for each that isn't as it was. This is the one place
// that says how big a change is: what a hub takes (relay.NetworkServer),
// what a kakel asks its user about (SettledHubs), and what is said in a
// notice all go by it.
//
// The entries are told apart by their pins: the certificate is what a
// kakel knows one by.
func HubEdits(cur, next *Roster) []HubEdit {
	var out []HubEdit
	var gone, fresh []*Relay
	left := make([]bool, len(next.Relays))
	for i := range left {
		left[i] = true
	}
	for i := range cur.Relays {
		old := &cur.Relays[i]
		at := -1
		for j := range next.Relays {
			if left[j] && bytes.Equal(next.Relays[j].Pin, old.Pin) && (at < 0 || sameEntry(*old, next.Relays[j])) {
				at = j
			}
		}
		if at < 0 {
			gone = append(gone, old)
			continue
		}
		left[at] = false
		now := &next.Relays[at]
		e := HubEdit{Kind: HubElsewhere, Change: RelayChange(*old, *now), Old: old, New: now}
		if now.Hub != nil && e.gone(cur, next) {
			// The kakel that runs it is out of the network.
			e.Change = HubReplaced
		}
		switch {
		case e.Change == HubSame:
			continue
		case old.Hub == nil && now.Hub != nil:
			e.Kind = HubAdded
		case old.Hub != nil && now.Hub == nil:
			e.Kind = HubDropped
		case old.Hub != nil && (old.Hub.Device != now.Hub.Device || e.gone(cur, next)):
			e.Kind = HubTaken
		}
		out = append(out, e)
	}
	// A plain relay that goes is replaced too when a new one comes in its
	// place and either is, or stands beside, a hub.
	swaps := false
	for j := range next.Relays {
		if !left[j] {
			continue
		}
		now := &next.Relays[j]
		if old := cur.RelayByPin(now.Pin); old != nil {
			// A second entry with a certificate the network knows.
			e := HubEdit{Kind: HubTaken, Change: HubReplaced, Old: old, New: now}
			if old.Hub == nil {
				e = HubEdit{Kind: HubAdded, Change: HubWidened, New: now}
			}
			out = append(out, e)
			continue
		}
		fresh = append(fresh, now)
		swaps = swaps || now.Hub != nil || cur.Hubs()
	}
	// Each hub that goes is paired with one that comes: the same kakel's
	// first, as that is a new certificate.
	for _, now := range fresh {
		e := HubEdit{Kind: HubAdded, Change: HubWidened, New: now}
		if now.Hub != nil {
			i := slices.IndexFunc(gone, func(o *Relay) bool { return o.Hub != nil && o.Hub.Device == now.Hub.Device })
			kind := HubCert
			if i < 0 {
				i, kind = slices.IndexFunc(gone, func(o *Relay) bool { return o.Hub != nil }), HubTaken
			}
			if i >= 0 {
				e.Kind, e.Change, e.Old = kind, HubReplaced, gone[i]
				gone = slices.Delete(gone, i, i+1)
			}
		}
		out = append(out, e)
	}
	for _, old := range gone {
		e := HubEdit{Kind: HubDropped, Change: HubWidened, Old: old}
		if old.Hub != nil || swaps {
			e.Change = HubReplaced
		}
		out = append(out, e)
	}
	return out
}

// HubChangeOf says what next, which follows cur, does to cur's hubs: the
// biggest of its edits.
func HubChangeOf(cur, next *Roster) HubChange {
	most := HubSame
	for _, e := range HubEdits(cur, next) {
		most = max(most, e.Change)
	}
	return most
}

// gone reports whether the kakel that ran e's hub leaves the network.
func (e HubEdit) gone(cur, next *Roster) bool {
	if e.Old == nil || e.Old.Hub == nil || e.Old.Hub.Device == "" {
		return false
	}
	_, was := cur.Device(e.Old.Hub.Device)
	_, is := next.Device(e.Old.Hub.Device)
	return was && !is
}

// DroppedHubs are cur's hubs and relays that next takes off, puts another
// in the place of, or changes, each of which has to have said yes.
func DroppedHubs(cur, next *Roster) []Relay {
	var out []Relay
	for _, e := range HubEdits(cur, next) {
		if e.Change == HubReplaced && e.Old != nil {
			out = append(out, *e.Old)
		}
	}
	return out
}

// RelayByPin is the relay whose certificate pin names, nil when r has none.
func (r *Roster) RelayByPin(pin []byte) *Relay {
	for i := range r.Relays {
		if len(pin) > 0 && bytes.Equal(r.Relays[i].Pin, pin) {
			return &r.Relays[i]
		}
	}
	return nil
}

// SayYes is the yes of the hub with the certificate cert, and its key, to
// next, which follows cur and takes it off.
func SayYes(cur, next *Roster, cert []byte, key ed25519.PrivateKey) (*HubYes, error) {
	sum := sha256.Sum256(cert)
	if len(next.hash) == 0 || !bytes.Equal(next.Prev, cur.hash) ||
		!slices.ContainsFunc(DroppedHubs(cur, next), func(rl Relay) bool { return bytes.Equal(rl.Pin, sum[:]) }) {
		return nil, ErrNoYes
	}
	sig, err := sign(key, domainHubConsent, next.Network, next.hash)
	if err != nil {
		return nil, err
	}
	return &HubYes{Cert: slices.Clone(cert), Sig: sig}, nil
}

// Consented reports whether the hub that next takes off said yes to next,
// which follows cur, with the key of the certificate cur pins. Another
// hub's or relay's yes is none. Nor is one yes enough for two hubs.
func Consented(cur, next *Roster, yes *HubYes) bool {
	gone := DroppedHubs(cur, next)
	if yes == nil || len(gone) != 1 || len(yes.Cert) > mostYesCert || !bytes.Equal(next.Prev, cur.hash) {
		return false
	}
	if sum := sha256.Sum256(yes.Cert); !bytes.Equal(gone[0].Pin, sum[:]) {
		return false
	}
	crt, err := x509.ParseCertificate(yes.Cert)
	if err != nil {
		return false
	}
	pub, ok := crt.PublicKey.(ed25519.PublicKey)
	return ok && verify(pub, domainHubConsent, next.Network, next.hash, yes.Sig) == nil
}

// withYes is sr, which opens as next and follows cur, without a yes that
// isn't the old hub's to it: what is kept is handed on.
func (s SignedRoster) withYes(cur, next *Roster) SignedRoster {
	if s.Yes != nil && !Consented(cur, next, s.Yes) {
		s.Yes = nil
	}
	return s
}

// NewHubs are next's relays cur doesn't name.
func NewHubs(cur, next *Roster) []Relay {
	var out []Relay
	for _, rl := range next.Relays {
		if cur.RelayByPin(rl.Pin) == nil {
			out = append(out, rl)
		}
	}
	return out
}

// HubGate decides whether next, which is sr opened and follows cur, may
// be kept. It is called by Store.PutRosterIf after Verify, with the
// store's lock held, so nothing comes between the look and the write.
type HubGate func(cur, next *Roster, sr SignedRoster) error

// SettledHubs reports whether the hubs of next, which is sr opened, need
// no yes from the user: next leaves them alone, or the recovery code or
// the hub it takes off said yes, or it only widens and from, the pin of
// the relay it came from, is one cur names.
func SettledHubs(cur, next *Roster, sr SignedRoster, from []byte) bool {
	ch := HubChangeOf(cur, next)
	return ch == HubSame || cur.IsRecoveryKey(sr.Signer) || Consented(cur, next, sr.Yes) ||
		ch == HubWidened && cur.RelayByPin(from) != nil
}

// Why a hub or relay keeps a version out that an admin key alone signed.
var (
	ErrHubUnasked = errors.New("that roster changes a hub of the network, or takes it off, and neither that hub nor the recovery code said yes")
	ErrNotItsOwn  = errors.New("network: the roster changes what is said of another laptop, desktop or server, which only that one does")
	ErrEpochJump  = errors.New("network: the roster skips a data key")
	ErrSameRelay  = errors.New("network: the roster lists two relays at one address")
	ErrTooLarge   = errors.New("network: the roster is far larger than any network needs")
	ErrLooseKey   = errors.New("network: the roster adds an admin key that belongs to no computer")
)

// MostRoster is how large a version an admin key signed may be. One with 60
// computers, 40 phones, 60 phone addresses on three relays each and six hubs
// and relays comes to some 40 KiB; this is about ten times that. A hub keeps
// every version, so a stolen computer fills it with few that are larger.
const MostRoster = 448 << 10

// Keeps says why a hub or relay keeps next out, which is sr opened and
// follows cur; nil when it takes it. A stolen laptop's admin key signs
// whatever it likes, and what a hub holds is what everybody gets. So a hub
// holds no version its own kakels would have to ask about: it takes a
// change of a hub only with that hub's yes or the recovery code. Without
// this, one that a user turned down would stay there, and bar the way to the
// version that removes the stolen laptop.
//
// The exception is a laptop's or desktop's own hub, which goes when that
// kakel is removed: else a stolen one could make itself a hub, and never be
// removed again.
func Keeps(cur, next *Roster, sr SignedRoster) error {
	if err := CheckOwn(cur, next, sr); err != nil || cur.IsRecoveryKey(sr.Signer) || Consented(cur, next, sr.Yes) {
		return err
	}
	for _, e := range HubEdits(cur, next) {
		if e.Change == HubReplaced && (e.New != nil || !e.gone(cur, next) || !cur.isAdminDevice(e.Old.Hub.Device)) {
			return ErrHubUnasked
		}
	}
	return nil
}

// CheckOwn says why nobody takes next, which is sr opened and follows cur,
// hubs aside: it does what no kakel does, and what would cut another one off
// or keep it from removing the one that signed. Each kakel's line, with its
// admin key, changes only by that key, or goes with the kakel; a new admin
// key is a kakel's (LooseKeysAdded); a new data key is the next one; an
// address is one relay's; who opens the synced secrets changes only as
// checkSecretsOwn says; and no version is larger than MostRoster.
func CheckOwn(cur, next *Roster, sr SignedRoster) error {
	if cur.IsRecoveryKey(sr.Signer) {
		return nil
	}
	if len(sr.Data) > MostRoster {
		return ErrTooLarge
	}
	if next.Epoch > cur.Epoch+1 {
		return ErrEpochJump
	}
	if err := checkSecretsOwn(cur, next, sr.Signer); err != nil {
		return err
	}
	tied := func(key ed25519.PublicKey) bool {
		return slices.ContainsFunc(cur.Devices, func(d Device) bool { return bytes.Equal(d.Admin, key) })
	}
	for _, old := range cur.Devices {
		now, in := next.Device(old.ID)
		if !in || sameLine(old, now) || len(old.Admin) > 0 && bytes.Equal(old.Admin, sr.Signer) {
			continue
		}
		// A kakel whose key was never tied to it ties it now.
		if tie := old; len(old.Admin) == 0 && !tied(sr.Signer) {
			if tie.Admin = sr.Signer; sameLine(tie, now) {
				continue
			}
		}
		return ErrNotItsOwn
	}
	for _, a := range cur.Admins {
		if bytes.Equal(a, sr.Signer) || slices.ContainsFunc(next.Admins, func(b ed25519.PublicKey) bool { return bytes.Equal(a, b) }) {
			continue
		}
		if !slices.ContainsFunc(cur.Devices, func(d Device) bool {
			_, in := next.Device(d.ID)
			return !in && bytes.Equal(d.Admin, a)
		}) {
			return ErrNotItsOwn
		}
	}
	if len(LooseKeysAdded(cur, next)) > 0 {
		return ErrLooseKey
	}
	at := func(r *Roster, addr string) (n int) {
		for _, rl := range r.Relays {
			if rl.Address == addr {
				n++
			}
		}
		return n
	}
	for _, rl := range next.Relays {
		if n := at(next, rl.Address); n > 1 && n > at(cur, rl.Address) {
			return ErrSameRelay
		}
	}
	return nil
}

// LooseKeys are the admin keys of r that belong to none of its kakels.
// Whoever has one changes the network, and removing a kakel doesn't take it
// off. Kakel ties each key to the kakel it is made on; only a network made
// before it did so, with a build of 12 or 13 December 2026, has any.
func (r *Roster) LooseKeys() []ed25519.PublicKey {
	var out []ed25519.PublicKey
	for _, a := range r.Admins {
		if !slices.ContainsFunc(r.Devices, func(d Device) bool { return bytes.Equal(d.Admin, a) }) {
			out = append(out, a)
		}
	}
	return out
}

// KeylessAdmins are the laptops and desktops of r whose admin key the roster
// never tied to them: each has one of LooseKeys.
func (r *Roster) KeylessAdmins() []Device {
	var out []Device
	for _, d := range r.Devices {
		if d.Role == RoleAdmin && len(d.Admin) == 0 {
			out = append(out, d)
		}
	}
	return out
}

// LooseKeysAdded are the admin keys that belong to no kakel in next, and did
// to one in cur, or weren't there. One that came with a laptop or desktop the
// roster ties no key to isn't among them: a kakel that joins a network made
// before keys were tied reads such versions.
func LooseKeysAdded(cur, next *Roster) []ed25519.PublicKey {
	was := cur.LooseKeys()
	added := slices.DeleteFunc(next.LooseKeys(), func(a ed25519.PublicKey) bool {
		return slices.ContainsFunc(was, func(b ed25519.PublicKey) bool { return bytes.Equal(a, b) })
	})
	theirs := 0
	for _, d := range next.KeylessAdmins() {
		if _, before := cur.Device(d.ID); !before {
			theirs++
		}
	}
	if len(added) <= theirs {
		return nil
	}
	return added
}

// sameLine compares two kakels' lines in full.
func sameLine(a, b Device) bool { return sameJSON(a, b) }

func sameJSON(a, b any) bool {
	x, xerr := json.Marshal(a)
	y, yerr := json.Marshal(b)
	return xerr == nil && yerr == nil && bytes.Equal(x, y)
}

// FindRecoveryCode reads the recovery code out of text: the code alone,
// as ParseRecoveryCode, or the whole recovery sheet, with the lines
// around it.
func FindRecoveryCode(text string) (RecoveryCode, error) {
	if c, err := ParseRecoveryCode(text); err == nil {
		return c, nil
	}
	for line := range strings.Lines(text) {
		// A label may stand before it, as "Code: ABCD-…".
		if c, err := ParseRecoveryCode(line[strings.LastIndex(line, ":")+1:]); err == nil {
			return c, nil
		}
	}
	// A field on one line turns the sheet's line ends to spaces: the code
	// is then a word, or eight words of four letters, among the others.
	words := strings.Fields(text)
	for i := range words {
		for _, n := range []int{1, 8} {
			if i+n > len(words) {
				break
			}
			if c, err := ParseRecoveryCode(strings.Join(words[i:i+n], "")); err == nil {
				return c, nil
			}
		}
	}
	return RecoveryCode{}, ErrBadCode
}
