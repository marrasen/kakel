package netmember

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"time"

	"github.com/marrasen/kakel/network"
)

// kakel on the phones (review/phone-kakel-plan.md, network/phonekakel.go).
// What a phone may use, its browsers' keys, its PIN and the hubs that show
// kakel are in the roster, so only a laptop or desktop changes them, each in a
// version of its own. A lock after too many wrong PINs is a record, which any
// computer of the network writes for itself.

// errNotKakel says the phone has no settings for kakel in its browser yet.
func errNotKakel(name string) error {
	return fmt.Errorf("%s doesn't open kakel in its browser: choose which computers it may use first", name)
}

// errKakelNewer says the phone's settings for kakel are of a newer kakel.
func errKakelNewer(name string) error {
	return fmt.Errorf("a newer kakel wrote what %s may use: update kakel here to change it", name)
}

// phoneCalled is what the phone id is called, for an error.
func (m *Member) phoneCalled(id string) string {
	if n := m.Phones()[id].Name; n != "" {
		return n
	}
	return "phone " + network.IDPrefix(id)
}

// changeKakel changes the phone id's settings for kakel by edit, in a version
// signed with admin. edit is given the entry, nil for none, and returns it as
// it is to be, and whether it changed.
func (m *Member) changeKakel(ctx context.Context, admin ed25519.PrivateKey, id string,
	edit func(next *network.Roster, k *network.PhoneKakel) (*network.PhoneKakel, bool, error)) error {
	if err := m.phonesAdmin(); err != nil {
		return err
	}
	name := m.phoneCalled(id)
	_, err := m.changeRoster(ctx, admin, nil, func(next *network.Roster) (bool, error) {
		i := slices.IndexFunc(next.Phones, func(p network.Phone) bool { return p.ID == id })
		if i < 0 {
			return false, fmt.Errorf("%s is not in the network any more", name)
		}
		k := next.Phones[i].Kakel
		if k != nil && !k.Read() {
			return false, errKakelNewer(name)
		}
		out, changed, err := edit(next, k.Clone())
		if err != nil || !changed {
			return false, err
		}
		next.Phones[i].Kakel = out
		return true, nil
	})
	return err
}

// SetPhoneUse sets which computers the phone id may use in its browser,
// signed with admin: all, also ones added later, or those of devices, by
// device ID. None of either is none: its browsers' keys and its PIN stay. A
// phone that had no settings for kakel gets them, with a PIN asked for.
func (m *Member) SetPhoneUse(ctx context.Context, admin ed25519.PrivateKey, id string, all bool, devices []string) error {
	if len(devices) > network.MostPhoneDevices {
		return fmt.Errorf("a phone may use %d computers at most, not %d: choose all of them instead", network.MostPhoneDevices, len(devices))
	}
	var list []string
	for _, d := range devices {
		if !slices.Contains(list, d) {
			list = append(list, d)
		}
	}
	if all {
		list = nil
	}
	return m.changeKakel(ctx, admin, id, func(next *network.Roster, k *network.PhoneKakel) (*network.PhoneKakel, bool, error) {
		for _, d := range list {
			if _, in := next.Device(d); !in {
				return nil, false, fmt.Errorf("computer %s is not in the network any more", network.IDPrefix(d))
			}
		}
		if k == nil {
			return &network.PhoneKakel{All: all, Devices: list}, true, nil
		}
		if k.All == all && slices.Equal(k.Devices, list) {
			return k, false, nil
		}
		k.All, k.Devices = all, list
		return k, true, nil
	})
}

// SetPhoneKakel sets what the phone id may use in its browser, and whether a
// PIN is asked for, in one version signed with admin, as What it can use…
// saves it: all, the computers of devices, or none of either. With none, a
// phone that has no settings for kakel gets none, and one that has keeps its
// browsers' keys and its PIN. A PIN turned off is taken off; turned on, one it
// has stays. hubs are ticked to show kakel in the same version, where the
// phone then uses a computer, as AddPhoneWith ticks them: so its codes, shown
// again after, hold their addresses at once.
func (m *Member) SetPhoneKakel(ctx context.Context, admin ed25519.PrivateKey, id string, all bool, devices []string, ask bool, hubs []string) error {
	if len(devices) > network.MostPhoneDevices {
		return fmt.Errorf("a phone may use %d computers at most, not %d: choose all of them instead", network.MostPhoneDevices, len(devices))
	}
	var list []string
	for _, d := range devices {
		if !all && !slices.Contains(list, d) {
			list = append(list, d)
		}
	}
	return m.changeKakel(ctx, admin, id, func(next *network.Roster, k *network.PhoneKakel) (*network.PhoneKakel, bool, error) {
		for _, d := range list {
			if _, in := next.Device(d); !in {
				return nil, false, fmt.Errorf("computer %s is not in the network any more", network.IDPrefix(d))
			}
		}
		ticked := false
		if all || len(list) > 0 {
			for _, h := range hubs {
				_, did, err := tickHub(next, h, true)
				if err != nil {
					return nil, false, err
				}
				ticked = ticked || did
			}
		}
		if k == nil {
			if !all && len(list) == 0 {
				return nil, false, nil
			}
			return &network.PhoneKakel{All: all, Devices: list, NoPIN: !ask}, true, nil
		}
		changed := ticked || k.All != all || !slices.Equal(k.Devices, list) || k.NoPIN == ask || !ask && k.PIN != nil
		k.All, k.Devices, k.NoPIN = all, list, !ask
		if !ask {
			k.PIN = nil
		}
		return k, changed, nil
	})
}

// StopPhoneKakel takes the phone id's settings for kakel off, signed with
// admin: its browsers' keys and its PIN with them. It does what it did before
// kakel opened in its browser.
func (m *Member) StopPhoneKakel(ctx context.Context, admin ed25519.PrivateKey, id string) error {
	return m.changeKakel(ctx, admin, id, func(_ *network.Roster, k *network.PhoneKakel) (*network.PhoneKakel, bool, error) {
		return nil, k != nil, nil
	})
}

// AddPhoneBrowser adds the key of a browser on the phone id, signed with
// admin, for the hub whose address for kakel is b.Hub. A key the phone has
// already, for any hub, is no error when it is the same, and refused when it
// isn't.
func (m *Member) AddPhoneBrowser(ctx context.Context, admin ed25519.PrivateKey, id string, b network.PhoneBrowser) error {
	return m.PairPhoneBrowser(ctx, admin, id, b, "")
}

// PairPhoneBrowser is AddPhoneBrowser, and makes pin the phone's PIN in the
// same change of the roster, as a browser that pairs chooses it: so no
// computer ever holds the key without the PIN. "" leaves the PIN as it is.
func (m *Member) PairPhoneBrowser(ctx context.Context, admin ed25519.PrivateKey, id string, b network.PhoneBrowser, pin string) error {
	switch {
	case len(b.Key) != ed25519.PublicKeySize:
		return fmt.Errorf("a browser's key is %d bytes, not %d", ed25519.PublicKeySize, len(b.Key))
	case !network.BrowserNameOK(b.Browser):
		return fmt.Errorf("a browser's name is 1 to %d bytes, with no control characters", network.MostBrowserName)
	case b.At <= 0:
		return errors.New("say when the browser paired")
	}
	var hash *network.PhonePIN
	if pin != "" {
		if err := CheckPIN(pin); err != nil {
			return err
		}
		// Slow on purpose: made once, not on each try of the version.
		h := network.HashPIN(id, pin)
		hash = &h
	}
	name := m.phoneCalled(id)
	add := network.PhoneBrowser{Hub: b.Hub, Key: slices.Clone(b.Key), Browser: b.Browser, At: b.At}
	return m.changeKakel(ctx, admin, id, func(next *network.Roster, k *network.PhoneKakel) (*network.PhoneKakel, bool, error) {
		if k == nil {
			return nil, false, errNotKakel(name)
		}
		if !slices.ContainsFunc(next.LiveKakelHubs(), func(h network.KakelHub) bool { return h.Addr == b.Hub }) {
			return nil, false, errors.New("that hub doesn't show kakel on the phones: tick it under Phones reach kakel through")
		}
		changed := false
		// Always a new salt, even for the PIN it had: a new pairing ends the
		// phone's locks (LockPhone), which name the salt.
		if hash != nil {
			h := *hash
			h.Hash, h.Salt = slices.Clone(hash.Hash), slices.Clone(hash.Salt)
			k.PIN, k.NoPIN, changed = &h, false, true
		}
		if i := slices.IndexFunc(k.Keys, func(x network.PhoneBrowser) bool { return x.Read() && bytes.Equal(x.Key, b.Key) }); i >= 0 {
			if k.Keys[i].Hub == b.Hub {
				return k, changed, nil
			}
			return nil, false, fmt.Errorf("%s has that browser's key for another hub already", name)
		}
		if len(k.Keys) >= network.MostPhoneBrowsers {
			return nil, false, fmt.Errorf("%s has %d browsers, the most it takes: remove one first", name, network.MostPhoneBrowsers)
		}
		k.Keys = append(k.Keys, add)
		return k, true, nil
	})
}

// RemovePhoneBrowser takes the browser's key key off the phone id, signed
// with admin. A key it doesn't have is no error.
func (m *Member) RemovePhoneBrowser(ctx context.Context, admin ed25519.PrivateKey, id string, key []byte) error {
	return m.changeKakel(ctx, admin, id, func(_ *network.Roster, k *network.PhoneKakel) (*network.PhoneKakel, bool, error) {
		if k == nil {
			return nil, false, nil
		}
		was := len(k.Keys)
		k.Keys = slices.DeleteFunc(k.Keys, func(x network.PhoneBrowser) bool { return x.Read() && bytes.Equal(x.Key, key) })
		if len(k.Keys) == 0 {
			k.Keys = nil
		}
		return k, len(k.Keys) != was, nil
	})
}

// CheckPIN says what is wrong with pin as a phone's PIN, nil when nothing
// is: it is six digits.
func CheckPIN(pin string) error {
	if len(pin) != 6 || !isDigits(pin) {
		return errors.New("a PIN is six digits")
	}
	return nil
}

func isDigits(s string) bool {
	for _, c := range []byte(s) {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

// SetPhonePIN makes pin the phone id's PIN, signed with admin: the PIN is
// asked for after. Its hash, with a new salt, is what the roster keeps. A new
// PIN ends the phone's locks (LockPhone).
func (m *Member) SetPhonePIN(ctx context.Context, admin ed25519.PrivateKey, id, pin string) error {
	if err := CheckPIN(pin); err != nil {
		return err
	}
	// Slow on purpose: made once, not on each try of the version.
	hash := network.HashPIN(id, pin)
	name := m.phoneCalled(id)
	return m.changeKakel(ctx, admin, id, func(_ *network.Roster, k *network.PhoneKakel) (*network.PhoneKakel, bool, error) {
		if k == nil {
			return nil, false, errNotKakel(name)
		}
		h := hash
		h.Hash, h.Salt = slices.Clone(hash.Hash), slices.Clone(hash.Salt)
		k.PIN, k.NoPIN = &h, false
		return k, true, nil
	})
}

// AskPhonePIN says whether the phone id is asked for a PIN as kakel opens in
// its browser, signed with admin. Turned off, its PIN is taken off. Turned on,
// one it has stays; with none, nobody is let in until one is chosen.
func (m *Member) AskPhonePIN(ctx context.Context, admin ed25519.PrivateKey, id string, ask bool) error {
	name := m.phoneCalled(id)
	return m.changeKakel(ctx, admin, id, func(_ *network.Roster, k *network.PhoneKakel) (*network.PhoneKakel, bool, error) {
		if k == nil {
			return nil, false, errNotKakel(name)
		}
		if k.NoPIN == !ask && (ask || k.PIN == nil) {
			return k, false, nil
		}
		k.NoPIN = !ask
		if !ask {
			k.PIN = nil
		}
		return k, true, nil
	})
}

// TickKakelHub says whether the hub at address, the relay's Address in the
// roster, shows kakel on the phones, signed with admin. Ticked the first
// time, it is given an address of its own in network.KakelRange, which stays
// its own: unticked and ticked again, it has the same one, and no other hub is
// ever given it. It returns that address, invalid for a hub never ticked.
func (m *Member) TickKakelHub(ctx context.Context, admin ed25519.PrivateKey, address string, on bool) (netip.Addr, error) {
	if err := m.phonesAdmin(); err != nil {
		return netip.Addr{}, err
	}
	var at netip.Addr
	_, err := m.changeRoster(ctx, admin, nil, func(next *network.Roster) (changed bool, err error) {
		at, changed, err = tickHub(next, address, on)
		return changed, err
	})
	if err != nil {
		return netip.Addr{}, err
	}
	return at, nil
}

// tickHub ticks the hub at address in next, a roster being edited, or
// unticks it, as TickKakelHub says. It returns its address for kakel, and
// whether next changed.
func tickHub(next *network.Roster, address string, on bool) (netip.Addr, bool, error) {
	rl := slices.IndexFunc(next.Relays, func(x network.Relay) bool { return x.Address == address })
	if rl < 0 {
		return netip.Addr{}, false, fmt.Errorf("the roster lists no hub at %s", network.Relay{Address: address}.Where())
	}
	i := slices.IndexFunc(next.KakelHubs, func(h network.KakelHub) bool { return h.Read() && h.Hub == address })
	if i >= 0 {
		// A copy: the roster being edited may share its list with another.
		next.KakelHubs = slices.Clone(next.KakelHubs)
		h := &next.KakelHubs[i]
		if h.Off == !on {
			return h.Addr, false, nil
		}
		if on && !network.KakelAddrOK(h.Addr) {
			return netip.Addr{}, false, fmt.Errorf("the hub at %s has an address for kakel this kakel doesn't take: update kakel here", next.Relays[rl].Where())
		}
		h.Off = !on
		return h.Addr, true, nil
	}
	if !on {
		return netip.Addr{}, false, nil
	}
	addr, ok := next.NextKakelAddr()
	if !ok {
		return netip.Addr{}, false, fmt.Errorf("every address in %s was given to a hub already", network.KakelRange)
	}
	next.KakelHubs = append(next.KakelHubs, network.KakelHub{Hub: address, Addr: addr})
	return addr, true, nil
}

// PhoneKakel is the phone id's settings for kakel as readers take them
// (network.Roster.PhoneKakelOf), and false when it has none.
func (m *Member) PhoneKakel(id string) (network.PhoneKakel, bool) {
	r, err := m.Roster()
	if err != nil {
		return network.PhoneKakel{}, false
	}
	return r.PhoneKakelOf(id)
}

// KakelHubs are the hubs that show kakel on the phones now
// (network.Roster.LiveKakelHubs).
func (m *Member) KakelHubs() []network.KakelHub {
	r, err := m.Roster()
	if err != nil {
		return nil
	}
	return r.LiveKakelHubs()
}

// errNoPIN says the phone has no PIN that can lock it.
var errNoPIN = errors.New("the phone has no PIN to lock")

// LockPhone locks the phone id after too many wrong PINs, in this computer's
// own record, which every computer of the network reads. Any computer of the
// network writes it, a server too, and it stays until a laptop or desktop
// unlocks the phone (UnlockPhone) or gives it a new PIN.
func (m *Member) LockPhone(id string) error {
	_, err := m.lockPhone(id)
	return err
}

// lockPhone is LockPhone, and says which lock holds the phone here: the one
// it wrote, or the one there already.
func (m *Member) lockPhone(id string) (string, error) {
	if !m.Joined() {
		return "", errors.New("this kakel is in no network")
	}
	k, ok := m.PhoneKakel(id)
	if !ok || k.PIN == nil {
		return "", errNoPIN
	}
	// One that can't be told to be locked here is locked again: a lock
	// too many does no harm.
	if own, ok := m.ownLock(id); ok {
		if cleared, err := m.phoneUnlocked(id); err == nil && own.Locks(k, cleared) {
			// Locked here already.
			return own.Lock, nil
		}
	}
	lock := network.NewLockID()
	body, err := json.Marshal(network.PhoneLockBody{Phone: id, Lock: lock, Salt: k.PIN.Salt, At: time.Now().UnixMilli()})
	if err != nil {
		return "", err
	}
	if _, err := m.Write(network.PhoneLockID(m.Info.Device, id), network.KindPhoneLock, m.Info.Device, body, false); err != nil {
		return "", err
	}
	return lock, nil
}

// ownLock is this computer's lock of the phone id, and false for none.
func (m *Member) ownLock(id string) (network.PhoneLockBody, bool) {
	recs, _, err := m.Opened(network.KindPhoneLock)
	if err != nil {
		return network.PhoneLockBody{}, false
	}
	want := network.PhoneLockID(m.Info.Device, id)
	for _, rec := range recs {
		var b network.PhoneLockBody
		if rec.ID == want && json.Unmarshal(rec.Body, &b) == nil && b.Phone == id {
			return b, true
		}
	}
	return network.PhoneLockBody{}, false
}

// phoneLocks are the locks the computers of the network wrote for the phone
// id, each in its own record, by the writer's device ID.
func (m *Member) phoneLocks(id string) ([]network.PhoneLockBody, error) {
	recs, _, err := m.Opened(network.KindPhoneLock)
	if err != nil {
		return nil, err
	}
	var out []network.PhoneLockBody
	for _, rec := range recs {
		var b network.PhoneLockBody
		if json.Unmarshal(rec.Body, &b) != nil || b.Phone != id || rec.ID != network.PhoneLockID(rec.Owner, id) {
			continue
		}
		out = append(out, b)
	}
	return out, nil
}

// phoneUnlocked are the locks of the phone id that a laptop or desktop
// cleared, or why they can't be read.
func (m *Member) phoneUnlocked(id string) ([]string, error) {
	recs, _, err := m.Opened(network.KindPhoneUnlock)
	if err != nil {
		return nil, err
	}
	want := network.PhoneUnlockID(m.Info.Network, id)
	for _, rec := range recs {
		var b network.PhoneUnlockBody
		if rec.ID == want && json.Unmarshal(rec.Body, &b) == nil && b.Phone == id {
			return b.Locks, nil
		}
	}
	return nil, nil
}

// PhoneLocked reports whether a computer of the network locked the phone id,
// and no laptop or desktop unlocked it since, nor gave it a new PIN. A phone
// with no settings for kakel, or no PIN, is not locked. When the roster or the
// records can't be read it says why, and whoever asks takes the phone for
// locked.
func (m *Member) PhoneLocked(id string) (bool, error) {
	r, err := m.Roster()
	if err != nil {
		return false, err
	}
	k, ok := r.PhoneKakelOf(id)
	if !ok {
		return false, nil
	}
	locks, err := m.phoneLocks(id)
	if err != nil {
		return false, fmt.Errorf("read the phones' locks: %w", err)
	}
	cleared, err := m.phoneUnlocked(id)
	if err != nil {
		return false, fmt.Errorf("read the phones' unlocks: %w", err)
	}
	return slices.ContainsFunc(locks, func(l network.PhoneLockBody) bool { return l.Locks(k, cleared) }), nil
}

// UnlockPhone clears every lock of the phone id, in the network's unlock
// record of the phone. Only a laptop or desktop does. A lock written later is
// not cleared by it.
func (m *Member) UnlockPhone(id string) error {
	if err := m.phonesAdmin(); err != nil {
		return err
	}
	locks, err := m.phoneLocks(id)
	if err != nil {
		return err
	}
	was, err := m.phoneUnlocked(id)
	if err != nil {
		return err
	}
	var cleared []string
	for _, l := range locks {
		// Only locks still held: one gone needs no clearing.
		if !slices.Contains(cleared, l.Lock) {
			cleared = append(cleared, l.Lock)
		}
	}
	if len(cleared) > network.MostPhoneUnlocks {
		cleared = cleared[len(cleared)-network.MostPhoneUnlocks:]
	}
	if len(cleared) == 0 || slices.Equal(was, cleared) {
		return nil
	}
	body, err := json.Marshal(network.PhoneUnlockBody{Phone: id, Locks: cleared})
	if err != nil {
		return err
	}
	return m.WriteShared(network.PhoneUnlockID(m.Info.Network, id), network.KindPhoneUnlock, body)
}
