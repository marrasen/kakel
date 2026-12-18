package network

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/x509"
	"errors"
	"fmt"
	"slices"
	"strings"
)

// HubConsent is the old hub's word on a version that puts another hub in
// its place: the certificate the version before pins, and that
// certificate's signature over the version before and the hubs of this
// one. With it, a kakel takes a planned move by itself: an admin key
// alone, a thief's say, can't name a hub (see HubChangeOf).
//
// It is for this version only: Next leaves it out.
type HubConsent struct {
	// Cert is the old hub's certificate, as DER.
	Cert []byte `json:"cert"`
	Sig  []byte `json:"sig"`
}

// mostConsentCert is the largest certificate a consent holds.
const mostConsentCert = 4 << 10

// HubChange says what a version does to the hubs and relays of the one
// before, and so who has to have said yes to it.
type HubChange int

// What a version does to the hubs, least first.
const (
	// HubSame leaves them as they were: it needs nobody's yes.
	HubSame HubChange = iota
	// HubWidened adds one, takes one off with another still there, or
	// changes how one is reached. It is taken from a hub or relay the
	// version before names.
	HubWidened
	// HubReplaced puts a new one in the place of an old one, or leaves
	// none of the old. Only the old hub (HubConsent), the recovery code,
	// or the user says yes to that, whoever it comes from.
	HubReplaced
)

// ErrConsent says a hub's yes can't be made for a version.
var ErrConsent = errors.New("network: the hub can say yes only to the version after the one it holds")

// HubChangeOf says what next, which follows cur, does to cur's hubs.
// The relays are told apart by their pins: the certificate is what a
// kakel knows one by.
func HubChangeOf(cur, next *Roster) HubChange {
	var gone, fresh, kept, hubs int
	moved := false
	for _, rl := range cur.Relays {
		i := slices.IndexFunc(next.Relays, func(x Relay) bool { return bytes.Equal(x.Pin, rl.Pin) })
		if i < 0 {
			gone++
			if rl.Hub != nil {
				hubs++
			}
			continue
		}
		kept++
		moved = moved || !sameWay(rl, next.Relays[i])
	}
	for _, rl := range next.Relays {
		if cur.RelayByPin(rl.Pin) == nil {
			fresh++
			if rl.Hub != nil {
				hubs++
			}
		}
	}
	switch {
	case fresh > 0 && gone > 0 && (hubs > 0 || cur.Hubs()), gone > 0 && kept == 0 && cur.Hubs():
		return HubReplaced
	case fresh > 0, gone > 0, moved:
		return HubWidened
	}
	return HubSame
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

// consentOver is what a hub signs: the hash of the version before, and
// the pins of every relay of the new one, in order.
func consentOver(prev []byte, pins [][]byte) []byte {
	return slices.Concat(append([][]byte{prev}, pins...)...)
}

// Pins are the certificates of r's relays, in order.
func (r *Roster) Pins() [][]byte {
	out := make([][]byte, len(r.Relays))
	for i, rl := range r.Relays {
		out[i] = slices.Clone(rl.Pin)
	}
	return out
}

// ConsentTo is the yes of the hub that holds cur, with the certificate
// cert and its key, to the version after cur whose relays have pins.
func ConsentTo(cur *Roster, cert []byte, key ed25519.PrivateKey, pins [][]byte) (*HubConsent, error) {
	sum := sha256.Sum256(cert)
	if cur == nil || len(cur.hash) == 0 || cur.RelayByPin(sum[:]) == nil {
		return nil, ErrConsent
	}
	for _, p := range pins {
		if len(p) != sha256.Size {
			return nil, ErrMalformed
		}
	}
	sig, err := sign(key, domainHubConsent, cur.Network, consentOver(cur.hash, pins))
	if err != nil {
		return nil, err
	}
	return &HubConsent{Cert: slices.Clone(cert), Sig: sig}, nil
}

// Consented reports whether a hub or relay of cur said yes to next,
// which follows it, with the key of the certificate cur pins.
func Consented(cur, next *Roster) bool {
	return len(ConsentBy(cur, next)) > 0
}

// ConsentBy is the pin of the hub of cur that said yes to next, or nil.
func ConsentBy(cur, next *Roster) []byte {
	c := next.HubConsent
	if c == nil || !bytes.Equal(next.Prev, cur.hash) {
		return nil
	}
	sum := sha256.Sum256(c.Cert)
	if cur.RelayByPin(sum[:]) == nil {
		return nil
	}
	crt, err := x509.ParseCertificate(c.Cert)
	if err != nil {
		return nil
	}
	pub, ok := crt.PublicKey.(ed25519.PublicKey)
	if !ok || verify(pub, domainHubConsent, cur.Network, consentOver(cur.hash, next.Pins()), c.Sig) != nil {
		return nil
	}
	return sum[:]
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

// HubGate decides whether next, signed by signer and following cur, may
// be kept. It is called by Store.PutRosterIf after Verify, with the
// store's lock held, so nothing comes between the look and the write.
type HubGate func(cur, next *Roster, signer ed25519.PublicKey) error

// SettledHubs reports whether the hubs of next need no yes from the
// user: next leaves them alone, or the recovery code or a hub of cur
// said yes, or they only widen and from, the pin of the relay it came
// from, is one cur names.
func SettledHubs(cur, next *Roster, signer ed25519.PublicKey, from []byte) bool {
	ch := HubChangeOf(cur, next)
	return ch == HubSame || cur.IsRecoveryKey(signer) || Consented(cur, next) ||
		ch == HubWidened && cur.RelayByPin(from) != nil
}

func (c *HubConsent) check() error {
	if len(c.Cert) == 0 || len(c.Cert) > mostConsentCert || len(c.Sig) != ed25519.SignatureSize {
		return fmt.Errorf("%w: the old hub's yes", ErrMalformed)
	}
	return nil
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
