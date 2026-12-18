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

// HubYes is the old hub's word on a roster version that puts another hub
// in its place, or takes it off: its certificate, which the version before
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
	// HubWidened adds one, takes a plain relay off, or changes how one is
	// reached. It is taken from a hub or relay the version before names.
	// Each kakel says it in a notice when it is about a hub.
	HubWidened
	// HubReplaced takes a hub off, with another in its place or not, or
	// says that it is another computer's, or no hub any more. Only
	// that hub itself (HubYes), the recovery code, or the user says yes
	// to that, whoever it comes from.
	HubReplaced
)

// ErrNoYes says a hub's yes can't be made for a version.
var ErrNoYes = errors.New("network: the hub can say yes only to a version that takes it off")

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
// one certificate. Only what is listed here is small: how one is reached,
// its key for phones, and a plain relay that becomes a hub. Anything else
// is big, also what this kakel doesn't know, and a field added later that
// nobody thought of here.
func RelayChange(old, now Relay) HubChange {
	if sameEntry(old, now) {
		return HubSame
	}
	if old.Hub == nil && now.Hub == nil {
		// A plain relay is no hub, whatever is said of it.
		return HubWidened
	}
	if old.Hub != nil && now.Hub == nil {
		return HubReplaced
	}
	old.Address = now.Address
	if now.WireGuard != nil {
		w := RelayWG{}
		if old.WireGuard != nil {
			w = *old.WireGuard
		}
		w.Key, w.Port, w.Host = now.WireGuard.Key, now.WireGuard.Port, now.WireGuard.Host
		old.WireGuard = &w
	} else {
		old.WireGuard = nil
	}
	if old.Hub == nil {
		old.Hub = now.Hub
	} else {
		h := *old.Hub
		h.Port, h.Hosts, h.TCP = now.Hub.Port, now.Hub.Hosts, now.Hub.TCP
		old.Hub = &h
	}
	if sameEntry(old, now) {
		return HubWidened
	}
	return HubReplaced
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
		if h := old.Hub; h != nil && now.Hub != nil && h.Device != "" {
			_, was := cur.Device(h.Device)
			if _, is := next.Device(h.Device); was && !is {
				// The kakel that runs it is out of the network.
				e.Change = HubReplaced
			}
		}
		switch {
		case e.Change == HubSame:
			continue
		case old.Hub == nil && now.Hub != nil:
			e.Kind = HubAdded
		case old.Hub != nil && now.Hub == nil:
			e.Kind = HubDropped
		case e.Change == HubReplaced:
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

// DroppedHubs are cur's hubs and relays that next takes off, or puts
// another in the place of, each of which has to have said yes.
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
