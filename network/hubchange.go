package network

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/x509"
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
	HubWidened
	// HubReplaced takes a hub off, with another in its place or not. Only
	// that hub itself (HubYes), the recovery code, or the user says yes
	// to that, whoever it comes from.
	HubReplaced
)

// ErrNoYes says a hub's yes can't be made for a version.
var ErrNoYes = errors.New("network: the hub can say yes only to a version that takes it off")

// HubChangeOf says what next, which follows cur, does to cur's hubs.
// The relays are told apart by their pins: the certificate is what a
// kakel knows one by.
func HubChangeOf(cur, next *Roster) HubChange {
	if len(DroppedHubs(cur, next)) > 0 {
		return HubReplaced
	}
	for _, rl := range cur.Relays {
		if now := next.RelayByPin(rl.Pin); now == nil || !sameWay(rl, *now) {
			return HubWidened
		}
	}
	if len(NewHubs(cur, next)) > 0 {
		return HubWidened
	}
	return HubSame
}

// DroppedHubs are cur's hubs that next doesn't name as hubs, each of which
// has to have said yes. A plain relay counts too when next puts a new one
// in its place and either is, or stands beside, a hub.
func DroppedHubs(cur, next *Roster) []Relay {
	fresh := NewHubs(cur, next)
	swaps := len(fresh) > 0 && (cur.Hubs() || slices.ContainsFunc(fresh, func(rl Relay) bool { return rl.Hub != nil }))
	var out []Relay
	for _, rl := range cur.Relays {
		in, hub := false, false
		for _, now := range next.Relays {
			if bytes.Equal(now.Pin, rl.Pin) {
				in, hub = true, hub || now.Hub != nil
			}
		}
		if rl.Hub != nil && !hub || rl.Hub == nil && !in && swaps {
			out = append(out, rl)
		}
	}
	return out
}

// sameWay reports whether a and b, one hub, are reached the same way.
func sameWay(a, b Relay) bool {
	if a.Address != b.Address || (a.Hub == nil) != (b.Hub == nil) {
		return false
	}
	return a.Hub == nil || a.Hub.Device == b.Hub.Device && a.Hub.Port == b.Hub.Port &&
		a.Hub.TCP == b.Hub.TCP && slices.Equal(a.Hub.Hosts, b.Hub.Hosts)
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
