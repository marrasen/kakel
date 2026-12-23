package netmember

import (
	"crypto/ed25519"
	"errors"
	"fmt"
	"maps"
	"strings"
	"time"

	"github.com/marrasen/kakel/network"
)

// TakeOver takes over the records the device removed wrote last, as
// this admin kakel removes it: each is signed again one revision up as
// this kakel's, kept as the copy held and put in the outbox, for Sync to
// send. before is the roster version that still lists removed, and
// after the one without it, held already.
//
// It goes ahead without the records removed's head names that no copy
// here holds: a stolen device can name records that never were. It
// returns them, to say as a warning (TakeOverWarning).
func (m *Member) TakeOver(before, after *network.Roster, removed string) ([]string, error) {
	ring, err := m.Store.Keyring(m.keys().Box)
	if err != nil {
		return nil, err
	}
	key, err := m.dataKey(after)
	if err != nil {
		return nil, err
	}
	return m.takeOver(before, after, removed, ring, key, m.Info.Device, m.keys().Device)
}

// takeOver is TakeOver with the keys given: ring opens the records
// held, key is after's data key, and dev, with its device key devKey,
// the admin device taking them over. Replacing this kakel's keys takes
// its old device's records over as its new one, before the new box key
// can open what the old one did.
func (m *Member) takeOver(before, after *network.Roster, removed string, ring network.Keyring, key network.DataKey,
	dev string, devKey ed25519.PrivateKey) ([]string, error) {
	return m.takeOverOnly(before, after, removed, ring, key, dev, devKey, "")
}

// takeOverOnly is takeOver for the one record only, or for every record
// removed wrote last when only is "".
func (m *Member) takeOverOnly(before, after *network.Roster, removed string, ring network.Keyring, key network.DataKey,
	dev string, devKey ed25519.PrivateKey, only string) ([]string, error) {
	recs, err := m.Store.Records()
	if err != nil {
		return nil, err
	}
	var held []network.Record
	// Synced secrets are settled by their own rules, with the secrets open
	// (secretrecords.go): a copy the removed kakel wrote waits beside until
	// then, and is taken as its last head says. So no head holds the rest up
	// over one, or names one as lost.
	secret := map[string]bool{}
	for _, sl := range recs {
		if sl.Kind == network.KindSecret {
			secret[sl.ID] = true
		}
		if only != "" && sl.ID != only {
			continue
		}
		if _, rec, err := network.Unseal(after.Network, sl, ring); err == nil {
			held = append(held, rec)
		}
	}
	if beside, err := m.Store.Beside(); err == nil {
		for id := range beside {
			secret[id] = true
		}
	}
	signed, err := m.Store.Heads()
	if err != nil {
		return nil, err
	}
	heads := network.Heads{}
	for _, sh := range signed {
		// The removed device's head checks only against the version that
		// still lists it.
		h, err := network.OpenHead(after, sh)
		if err != nil {
			h, err = network.OpenHead(before, sh)
		}
		if err == nil {
			h.Revisions = maps.Clone(h.Revisions)
			maps.DeleteFunc(h.Revisions, func(id string, _ uint64) bool { return secret[id] })
			_ = heads.Add(h)
		}
	}
	out, err := network.TakeOver(after, removed, held, heads, dev, devKey, time.Now())
	if err != nil {
		return nil, err
	}
	for _, sr := range out {
		sl, err := network.Seal(after, sr, key, dev, devKey)
		if err != nil {
			return nil, err
		}
		if _, err := m.Store.Edit(sl.ID, func(held network.Sealed, _ bool) (network.Sealed, error) {
			if held.Revision >= sl.Revision {
				// Another process on this copy did it meanwhile.
				return network.Sealed{}, network.ErrOlder
			}
			return sl, nil
		}); err != nil && !errors.Is(err, network.ErrOlder) {
			return nil, err
		}
	}
	return network.TakeOverMissing(removed, held, heads), nil
}

// TakeOverWarning says, as a warning, the records the removed kakel
// name's last head names that no copy here holds: "" when there are
// none. A head says only what its writer claims: a stolen device can
// name records that never were.
func TakeOverWarning(name string, missing []string) string {
	switch len(missing) {
	case 0:
		return ""
	case 1:
		return fmt.Sprintf("%s's last head names a record this kakel doesn't hold (%s). It may be lost, or may never have existed.", name, shortID(missing[0]))
	}
	short := make([]string, 0, len(missing))
	for _, id := range missing {
		short = append(short, shortID(id))
	}
	return fmt.Sprintf("%s's last head names %d records this kakel doesn't hold (%s). They may be lost, or may never have existed.",
		name, len(missing), strings.Join(short, ", "))
}
