package netmember

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/ed25519"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/marrasen/kakel/internal/keyseal"
	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/relay"
)

// Replacing keys. A kakel's device ID is its device key's (network.
// DeviceID), so new keys make it a new device in the roster: the old
// line goes, with its admin key, and the new one comes in the same
// version, in a new epoch, as a removal. The old keys are refused from
// then on, by the relay and by every kakel. The relay's certificate is
// replaced by pinning the new one in the roster (relay/networkcert.go).

// nextKeysFile holds the new keys from before the roster naming them is
// pushed until this kakel uses them: one that stops in between is not
// locked out by a roster that names keys it lost.
const nextKeysFile = "device_key.next"

// nextKeyID names the new keys in the keyring.
func nextKeyID(network string) string { return keyID(network) + "-next" }

// ErrServerKeys says a server kakel can't replace its own keys.
var ErrServerKeys = errors.New("a server can't sign the roster to replace its keys: remove it from a laptop or desktop, then add it again with a new invite")

// ReplaceKeys gives this admin kakel new device, network host and box
// keys, and newAdmin in place of admin as its admin key (the caller
// keeps newAdmin in the vault first, as the item newItem). It is signed
// with admin. The records it wrote are taken over by its new device,
// every record is sealed again under a new data key, and its own
// records move to its new device ID. It reports whether the roster
// names the new keys: from then on newAdmin is the admin key, even when
// it says what went wrong after. On ErrUnsure the new keys and newItem
// are kept, and a later refresh finishes the replacement or lets it go
// (TakeLeftovers).
//
// A kakel with a vault key replaces that too: see ReplaceKeysWith.
func (m *Member) ReplaceKeys(ctx context.Context, admin, newAdmin ed25519.PrivateKey, newItem string) (bool, error) {
	return m.ReplaceKeysWith(ctx, KeyReplacement{Unlocked: Unlocked{Admin: admin}, Admin: newAdmin, AdminItem: newItem})
}

// KeyReplacement is what replacing a kakel's keys takes.
type KeyReplacement struct {
	// Unlocked are the admin key and the vault key now.
	Unlocked
	// Admin and Vault are those that take their place, and AdminItem and
	// VaultItem where the vault keeps them already. Without a new vault key this
	// kakel is let in to the synced secrets no more, and asks again.
	Admin     ed25519.PrivateKey
	AdminItem string
	Vault     *ecdh.PrivateKey
	VaultItem string
}

// ReplaceKeysWith is ReplaceKeys with a new vault key too. In the same version
// of the roster the new one is let in in place of the old, with a new secrets
// key that the old one doesn't open.
func (m *Member) ReplaceKeysWith(ctx context.Context, req KeyReplacement) (took bool, err error) {
	admin, newAdmin, newItem := req.Unlocked.Admin, req.Admin, req.AdminItem
	if !m.Joined() {
		return false, errors.New("this kakel is not in the network yet")
	}
	if m.Info.Role != network.RoleAdmin {
		return false, ErrServerKeys
	}
	if len(admin) != ed25519.PrivateKeySize || len(newAdmin) != ed25519.PrivateKeySize {
		return false, errors.New("replacing the keys needs the admin key and a new one")
	}
	// The first relay that answers takes the change; the others are
	// given it once it stands (useNewKeys).
	c, err := m.answering(ctx)
	if err != nil {
		return false, err
	}
	defer c.Close()
	defer func() {
		// Given up at a later try, which left the items of the one before.
		if !took && !errors.Is(err, ErrUnsure) && newItem != "" && m.Info.NextAdminItem == newItem {
			m.letNextKeysGo()
		}
	}()
	through := m.relayAt(c.Addr, c.Pin)
	for try := 1; ; try++ {
		if _, _, err := m.Sync(ctx, c, 0); err != nil {
			return false, fmt.Errorf("couldn't sync with the hub first: %w", err)
		}
		m.finishRotation(ctx, c)
		before, err := m.Roster()
		if err != nil {
			return false, err
		}
		old, ok := before.Device(m.Info.Device)
		if !ok {
			return false, ErrNotListed
		}
		pub, newPub := admin.Public().(ed25519.PublicKey), newAdmin.Public().(ed25519.PublicKey)
		if !before.IsAdminKey(pub) {
			return false, errors.New("the admin key in your secrets is not one the roster names")
		}
		keys, err := NewKeys()
		if err != nil {
			return false, err
		}
		line := keys.Line(network.RoleAdmin)
		line.Admin = slices.Clone(newPub)
		next := before.Next()
		next.Drop(old.ID)
		next.Admins = slices.DeleteFunc(next.Admins, func(a ed25519.PublicKey) bool { return bytes.Equal(a, pub) })
		next.Admins = append(next.Admins, slices.Clone(newPub))
		next.Devices = append(next.Devices, line)
		for i := range next.Relays {
			// The hub this kakel runs is its new ID's.
			if h := next.Relays[i].Hub; h != nil && h.Device == old.ID {
				h.Device = line.ID
			}
		}
		m.tidyAdmins(&next, newPub)
		if err := m.replaceVault(before, &next, req, keys); err != nil {
			return false, err
		}
		key, err := network.NewEpoch(&next)
		if err != nil {
			return false, err
		}
		sr, after, err := network.Sign(next, admin)
		if err != nil {
			return false, err
		}
		wrapped, err := network.WrapForAll(after, key)
		if err != nil {
			return false, err
		}
		if err := m.saveNextKeys(keys); err != nil {
			return false, err
		}
		if old := m.Info.NextAdminItem; old != "" && old != newItem {
			// An earlier replacement not settled yet: its key will
			// never be the roster's once this one goes, so it leaves
			// the vault too.
			m.Change(func(i *Info) { i.DropAdminItems = append(slices.Clone(i.DropAdminItems), old) })
		}
		if old := m.Info.NextVaultItem; old != "" && old != req.VaultItem {
			m.Change(func(i *Info) { i.DropAdminItems = append(slices.Clone(i.DropAdminItems), old) })
		}
		m.Change(func(i *Info) { i.NextAdminItem, i.NextVaultItem = newItem, req.VaultItem })
		if err := m.Save(); err != nil {
			m.dropNextKeys()
			return false, err
		}
		if err := m.saveRotation(rotation{Roster: sr, Keys: relay.KeysOf(after.Epoch, wrapped)}); err != nil {
			m.letNextKeysGo()
			return false, err
		}
		push := relay.RosterPush{Base: before.Version, Rosters: []network.SignedRoster{sr}}
		if own := network.DroppedHubs(before, after); len(own) == 1 {
			// The hub this kakel runs says yes to its own kakel's new ID, so
			// nobody else is asked. Its answer may be cut off, as it lets the
			// old key go: the new one asks again.
			yes, again, _ := m.yesOf(ctx, own[0], push)
			if again && try < removeTries {
				m.dropRotation()
				m.dropNextKeys()
				continue
			}
			if yes == nil {
				oc := m.clientAs(own[0], keys.Device)
				if holds(ctx, oc, sr) {
					yes, _ = oc.MoveHub(ctx, push)
				}
				oc.Close()
			}
			sr.Yes = yes
			push.Rosters[0] = sr
		}
		nc := m.clientAs(through, keys.Device)
		// The relay lets the old key go as it takes the roster, and may
		// cut the push before it answers: the new key asks, then the old
		// one, which still answers when the relay didn't take it.
		if err := pushRoster(c, ctx, push); err != nil {
			done, again, err := m.pushFailed(ctx, err, sr, through, try, nc, c)
			if !done {
				nc.Close()
				if errors.Is(err, ErrUnsure) {
					// The new keys and the item stay: finishKeys uses
					// them, or lets them go, once the relay answers.
					return false, err
				}
				if again {
					// The next try has new keys, and the same items: those stay in
					// the vault.
					m.dropNextKeys()
					continue
				}
				m.letNextKeysGo()
				return false, err
			}
		}
		defer nc.Close()
		return true, m.useNewKeys(ctx, nc, before, after, sr, keys, key)
	}
}

// replaceVault puts this kakel's new vault key in next, as the line of keys,
// where before let the old one in. When the old one doesn't open the secrets
// key, the new one is made by another computer, and this one asks again.
func (m *Member) replaceVault(before, next *network.Roster, req KeyReplacement, keys Keys) error {
	if next.Secrets == nil {
		return nil
	}
	if m.readsIn(before) && req.Vault != nil && req.Unlocked.Vault != nil {
		t, err := m.trusts()
		if err != nil {
			return err
		}
		if _, err = network.SecretsKeyOf(before, req.Unlocked.Vault); err == nil && !t.ok {
			err = ErrSecretsNew
		}
		if err == nil {
			ring := network.SecretsKeysOf(t.sound, req.vaults()...)
			vk, err := network.SignVaultKey(next.Network, req.Vault.PublicKey(), req.Admin.Public().(ed25519.PublicKey), keys.Device)
			if err != nil {
				return err
			}
			me := network.SecretsReader{Device: keys.Line(network.RoleAdmin).ID, Vault: vk}
			_, rs, err := m.chain()
			if err != nil {
				return err
			}
			return t.makeKey(next, keyMade{readers: append(next.SecretsReaders(), me), named: []network.SecretsReader{me},
				before: ring, above: network.SecretsAbove(next.Secrets, rs)})
		}
		log.Printf("network: the new vault key isn't let in to the synced secrets until another computer says yes: %v", err)
	}
	next.DropSecretsReaders()
	return nil
}

// useNewKeys carries on once the relay holds sr, the roster version
// after before that names keys in place of this kakel's: it keeps the
// version, takes over the old device's records as the new one and seals
// every record again with key, under the old box key, which alone opens
// the epochs before; then it puts the new keys in place of the old,
// moves this kakel's own records to its new ID and says its name again.
func (m *Member) useNewKeys(ctx context.Context, nc *relay.NetworkClient, before, after *network.Roster, sr network.SignedRoster,
	keys Keys, key network.DataKey) error {
	oldID := m.Info.Device
	newID := keys.Line(network.RoleAdmin).ID
	if err := m.Store.PutRoster(sr); err != nil && !errors.Is(err, network.ErrOlder) {
		return fmt.Errorf("the hub took the new keys, but this kakel couldn't keep the roster naming them: %w", err)
	}
	// The other relays take the roster naming the new keys now, while
	// the old keys, which they still know, give it to them. One that
	// doesn't answer is given it by the next sync with it.
	m.spread(ctx, nc.Addr, true)
	ring, err := m.Store.Keyring(m.keys().Box)
	if err != nil {
		return err
	}
	ring[after.Epoch] = key
	var errs []error
	if _, err := m.takeOver(before, after, oldID, ring, key, newID, keys.Device); err != nil {
		errs = append(errs, fmt.Errorf("couldn't take over the old keys' records: %w", err))
	}
	for _, p := range m.resealAll(after, ring, key, newID, keys.Device) {
		errs = append(errs, errors.New(p))
	}
	if err := m.swapKeys(keys); err != nil {
		return errors.Join(append(errs, err)...)
	}
	m.finishRotation(ctx, nc)
	if err := m.moveOwn(oldID); err != nil {
		errs = append(errs, err)
	}
	if err := m.PushName(ctx); err != nil {
		errs = append(errs, fmt.Errorf("couldn't send the records to the hub yet; they go on the next sync: %w", err))
	}
	return errors.Join(errs...)
}

// saveNextKeys keeps new keys beside the ones in use, sealed as they
// are.
func (m *Member) saveNextKeys(k Keys) error {
	raw, err := k.encode()
	if err != nil {
		return err
	}
	_, err = keyseal.Write(filepath.Join(m.Dir, nextKeysFile), nextKeyID(m.Info.Network), raw)
	return err
}

// dropNextKeys forgets the new keys saveNextKeys kept.
func (m *Member) dropNextKeys() {
	_ = keyseal.Remove(filepath.Join(m.Dir, nextKeysFile), nextKeyID(m.Info.Network))
}

// letNextKeysGo forgets the new keys, as the roster will never name
// them, and leaves the vault item of the admin key made with them for
// the program to remove (Leftovers).
func (m *Member) letNextKeysGo() {
	m.dropNextKeys()
	m.Change(func(i *Info) {
		for _, item := range []string{i.NextAdminItem, i.NextVaultItem} {
			if item != "" {
				i.DropAdminItems = append(slices.Clone(i.DropAdminItems), item)
			}
		}
		i.NextAdminItem, i.NextVaultItem = "", ""
	})
	_ = m.Save()
}

// Leftovers is what a key replacement or a removal that was cut short,
// and finished later, leaves for the program to do.
type Leftovers struct {
	// KeysReplaced says this kakel moved to its new keys: it is served
	// and reached again with them.
	KeysReplaced bool
	// DropAdminItems are vault items of admin keys and vault keys the roster
	// no longer names, or never will, to remove.
	DropAdminItems []string
	// Code is a new recovery code to show until the user saved it
	// (ForgetNewCode); HasCode says there is one.
	Code    network.RecoveryCode
	HasCode bool
}

// TakeLeftovers hands out the Leftovers, each once.
func (m *Member) TakeLeftovers() Leftovers {
	// Another kakel on the folder may have moved to new keys, which this one
	// takes on then (takeKeys), and serves with.
	m.readOthers()
	// None that is in use is ever among them: that key would be gone for good.
	// Read as it is now: the program changes it beside (SetVaultItem).
	info := m.Told()
	used := append([]string{info.AdminItem, info.NextAdminItem, info.VaultItem, info.NextVaultItem}, info.OldVaultItems...)
	out := Leftovers{KeysReplaced: m.swapped.Swap(false), DropAdminItems: slices.DeleteFunc(slices.Clone(info.DropAdminItems), func(item string) bool {
		return slices.Contains(used, item)
	})}
	if len(info.DropAdminItems) > 0 {
		m.Change(func(i *Info) { i.DropAdminItems = nil })
		_ = m.Save()
	}
	out.Code, out.HasCode = m.NewCode()
	return out
}

// readNextKeys reads the new keys saveNextKeys kept, false when none.
func (m *Member) readNextKeys() (Keys, bool) {
	path := filepath.Join(m.Dir, nextKeysFile)
	if _, err := os.Stat(path); err != nil {
		return Keys{}, false
	}
	raw, _, err := keyseal.Read(path, nextKeyID(m.Info.Network))
	if err != nil {
		return Keys{}, false
	}
	k, err := decodeKeys(raw)
	return k, err == nil
}

// swapKeys puts k in place of the keys in use, on disk and here, and
// this kakel's device ID with them.
func (m *Member) swapKeys(k Keys) error {
	raw, err := k.encode()
	if err != nil {
		return err
	}
	// The old device key stays while a relay may not yet know the new
	// one (catchUpWithOld). None when Open finishes a swap cut short
	// after the old keys went.
	if m.keys().Device != nil {
		if err := m.keepOldKey(m.keys().Device); err != nil {
			// The roster names the new keys already: they go in place
			// all the same, or this kakel is locked out everywhere. Only
			// a relay that was away may turn it away after.
			log.Printf("network: %v; a hub that was away may turn this kakel away until it is mended", err)
		} else if err := m.Save(); err != nil {
			// Saved before the old keys go, so a swap cut short and
			// finished by Open still knows which relays wait for them.
			log.Printf("network: note the hubs that wait for this kakel's old keys: %v", err)
		}
	}
	// The new keys stay in nextKeysFile until the old are gone and the
	// new in their place: Open finishes a swap cut short in between.
	if err := keyseal.Remove(filepath.Join(m.Dir, keysFile), keyID(m.Info.Network)); err != nil {
		return fmt.Errorf("the roster names this kakel's new keys, but the old ones couldn't be taken away: %w", err)
	}
	how, err := keyseal.Write(filepath.Join(m.Dir, keysFile), keyID(m.Info.Network), raw)
	if err != nil {
		return fmt.Errorf("the roster names this kakel's new keys, but they couldn't be kept: %w", err)
	}
	dropVault := m.vaultDone(k.Line(m.Info.Role).ID)
	m.keysMu.Lock()
	m.Keys, m.KeysHow = k, how
	m.keysMu.Unlock()
	m.Change(func(i *Info) {
		i.Device = k.Line(i.Role).ID
		i.DeviceRecord, i.DeviceRev = "", 0
		if i.NextAdminItem != "" {
			// The roster names the admin key made with these keys.
			if i.AdminItem != "" {
				i.DropAdminItems = append(slices.Clone(i.DropAdminItems), i.AdminItem)
			}
			i.AdminItem, i.NextAdminItem = i.NextAdminItem, ""
		}
		i.SecretsAsk = nil
		if i.NextVaultItem != "" {
			if old := i.VaultItem; old != "" && dropVault {
				i.DropAdminItems = append(slices.Clone(i.DropAdminItems), old)
			} else if old != "" {
				i.OldVaultItems = append(slices.Clone(i.OldVaultItems), old)
			}
			i.VaultItem, i.NextVaultItem = i.NextVaultItem, ""
		}
	})
	if err := m.Save(); err != nil {
		return err
	}
	m.dropNextKeys()
	return nil
}

// vaultDone reports whether this kakel's old vault key opens nothing that the
// new one, of the device ID now, doesn't: it goes then. When in doubt it stays.
func (m *Member) vaultDone(now string) bool {
	if m.Store == nil {
		return false // Open finishes a replacement before it opens the store.
	}
	_, rs, err := m.chain()
	if err != nil || len(rs) == 0 {
		return false
	}
	if _, in := rs[len(rs)-1].Secrets.Reader(now); in {
		return true
	}
	return !slices.ContainsFunc(rs, func(r *network.Roster) bool { _, in := r.Secrets.Reader(m.Info.Device); return in })
}

// moveOwn moves the own records of old, this kakel's device ID before
// its keys were replaced, to its new one: each is written again with a
// new ID of the new device's, and the old one deleted. Its device
// record is only deleted: PushName writes the new one. The phones whose
// keys it keeps say the new ID too, or their codes would seem lost.
func (m *Member) moveOwn(old string) error {
	r, err := m.Roster()
	if err != nil {
		return err
	}
	ring, err := m.Store.Keyring(m.keys().Box)
	if err != nil {
		return err
	}
	recs, err := m.Store.Records()
	if err != nil {
		return err
	}
	var errs []error
	for id, b := range m.Phones() {
		if _, in := r.Phone(id); in && b.KeptBy == old {
			if err := m.changePhoneRecord(id, func(b *PhoneBody) { b.KeptBy = m.Info.Device }); err != nil {
				errs = append(errs, fmt.Errorf("couldn't say that this kakel still keeps %s's key: %w", b.Name, err))
			}
		}
	}
	for _, sl := range recs {
		_, rec, err := network.Unseal(r.Network, sl, ring)
		if err != nil || rec.Owner != old || rec.Deleted {
			continue
		}
		if rec.Kind != network.KindDevice {
			if _, err := m.Write(network.NewOwnID(m.Info.Device), rec.Kind, m.Info.Device, rec.Body, false); err != nil {
				errs = append(errs, fmt.Errorf("couldn't move %s to the new keys: %w", whatRecord(rec), err))
				continue
			}
		}
		if _, err := m.Write(rec.ID, rec.Kind, old, nil, true); err != nil {
			errs = append(errs, fmt.Errorf("couldn't delete %s of the old keys: %w", whatRecord(rec), err))
		}
	}
	return errors.Join(errs...)
}

// FinishKeys finishes a key replacement that stopped half way, as
// finishKeys does: for a kakel whose old keys the relay refuses, so it
// syncs no more until it moves to its new ones. TakeLeftovers tells
// when it did.
func (m *Member) FinishKeys(ctx context.Context) {
	if m.Joined() {
		m.finishKeys(ctx)
	}
}

// finishKeys finishes a key replacement that stopped half way: when a
// relay lets the new keys in, the roster names them, and they go in
// place of the old; when every relay lets the old ones in and none
// holds a roster naming the new, they never went out, and are
// forgotten. A relay that doesn't answer leaves it for a later try: it
// may be the one that took the change.
func (m *Member) finishKeys(ctx context.Context) {
	keys, ok := m.readNextKeys()
	if !ok {
		return
	}
	r, err := m.Roster()
	if err != nil || len(r.Relays) == 0 {
		return
	}
	newID := keys.Line(m.Info.Role).ID
	for _, rl := range r.Relays {
		nc := m.clientAs(rl, keys.Device)
		each, cancel := context.WithTimeout(ctx, answerWithin)
		p, err := nc.Rosters(each, r.Version)
		if err != nil {
			cancel()
			nc.Close()
			continue
		}
		if _, err := m.takeRun(each, p.Rosters, rl.Pin, false); err != nil {
			cancel()
			nc.Close()
			return
		}
		if now, err := m.Roster(); err != nil || !slices.ContainsFunc(now.Devices, func(d network.Device) bool { return d.ID == newID }) {
			cancel()
			nc.Close()
			return
		}
		if m.moveToNextKeys(keys) == nil {
			m.swapped.Store(true)
			m.finishRotation(each, nc)
		}
		cancel()
		nc.Close()
		return
	}
	// No relay lets the new keys in: each must let the old ones in, with
	// no newer roster, before they are let go.
	for _, rl := range r.Relays {
		oc := m.clientAs(rl, m.keys().Device)
		each, cancel := context.WithTimeout(ctx, answerWithin)
		p, err := oc.Rosters(each, r.Version)
		cancel()
		oc.Close()
		if err != nil {
			return
		}
		if len(p.Rosters) > 0 {
			last := p.Rosters[len(p.Rosters)-1]
			if lr, err := last.Version(); err == nil && lr > r.Version {
				// Newer versions to read first; the next refresh decides.
				return
			}
		}
	}
	m.letNextKeysGo()
	m.dropRotation()
}

// namesNext reports whether the roster held names keys as this kakel's
// line: the next keys of a replacement that the relay took.
func (m *Member) namesNext(keys Keys) bool {
	r, err := m.Roster()
	if err != nil {
		return false
	}
	_, in := r.Device(keys.Line(m.Info.Role).ID)
	return in
}

// moveToNextKeys puts keys, which the roster names, in place of the
// keys in use, and seals every record again under the newest epoch as
// far as the keys reach: what the old box key alone opened is sealed
// again now, while it still can be. What this kakel wrote with the old
// keys is signed again and moved to the new ones, as useNewKeys does: no
// kakel opens it once the roster doesn't name them.
func (m *Member) moveToNextKeys(keys Keys) error {
	oldID := m.Info.Device
	ring, _ := m.Store.Keyring(m.keys().Box)
	if err := m.swapKeys(keys); err != nil {
		return err
	}
	m.settleRotation()
	now, err := m.Roster()
	if err != nil {
		return nil
	}
	more, err := m.Store.Keyring(m.keys().Box)
	if err != nil {
		return nil
	}
	if ring == nil {
		ring = network.Keyring{}
	}
	for e, k := range more {
		ring[e] = k
	}
	if k, ok := ring[now.Epoch]; ok {
		if err := m.moveRecords(now, oldID, ring, k); err != nil {
			log.Printf("network: move what this kakel wrote with its old keys to its new ones: %s", strings.ReplaceAll(err.Error(), "\n", "; "))
		}
		_ = m.resealAll(now, ring, k, m.Info.Device, m.keys().Device)
		if oldID != m.Info.Device {
			if err := errors.Join(m.moveOwn(oldID), m.writeDevice()); err != nil {
				log.Printf("network: move this kakel's own records to its new keys: %s", strings.ReplaceAll(err.Error(), "\n", "; "))
			}
		}
	}
	return nil
}

// moveRecords takes over the records this kakel wrote as oldID, which the
// roster now lists no more, as the device it is now. ring opens them, and
// key seals them.
func (m *Member) moveRecords(now *network.Roster, oldID string, ring network.Keyring, key network.DataKey) error {
	if oldID == m.Info.Device {
		return nil
	}
	past, err := m.Store.History()
	if err != nil {
		return err
	}
	for _, before := range slices.Backward(past) {
		if _, in := before.Device(oldID); in {
			_, err := m.takeOver(before, now, oldID, ring, key, m.Info.Device, m.keys().Device)
			return err
		}
	}
	return nil
}

// ReplaceRelayCert has the relay at addr make a new certificate,
// checks the relay answers on it, and signs, with admin, the roster
// version that pins it in place of the old one. The relay moves to it
// as it takes the version, and every kakel follows as it takes it too;
// the old certificate answers until they all have. The other relays are
// given the version after. It returns the new pin.
func (m *Member) ReplaceRelayCert(ctx context.Context, addr string, admin ed25519.PrivateKey) ([]byte, error) {
	if !m.Joined() || m.Info.Role != network.RoleAdmin {
		return nil, errors.New("only a laptop or desktop in the network replaces a hub's certificate")
	}
	r, err := m.Roster()
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(r.Relays, func(x network.Relay) bool { return x.Address == addr })
	if i < 0 {
		return nil, fmt.Errorf("the roster lists no hub at %s", network.Relay{Address: addr}.Where())
	}
	rl := r.Relays[i]
	c := m.ClientOf(rl)
	defer c.Close()
	pin, err := c.NewCert(ctx)
	if err != nil {
		return nil, relayWords(err, rl)
	}
	// The same ways, to the new certificate.
	nrl := rl
	nrl.Pin = pin
	nc := m.clientAs(nrl, m.keys().Device)
	defer nc.Close()
	if _, err := nc.Rosters(ctx, r.Version); err != nil {
		return nil, fmt.Errorf("the hub made a new certificate, but doesn't answer on it: %w", err)
	}
	for try := 1; ; try++ {
		if _, err := m.pullWith(ctx, c); err != nil {
			return nil, err
		}
		before, err := m.Roster()
		if err != nil {
			return nil, err
		}
		if !before.IsAdminKey(admin.Public().(ed25519.PublicKey)) {
			return nil, errors.New("the admin key in your secrets is not one the roster names")
		}
		next := before.Next()
		i := slices.IndexFunc(next.Relays, func(x network.Relay) bool { return x.Address == rl.Address && bytes.Equal(x.Pin, rl.Pin) })
		if i < 0 {
			if slices.ContainsFunc(next.Relays, func(x network.Relay) bool { return bytes.Equal(x.Pin, pin) }) {
				return pin, nil
			}
			return nil, errors.New("the roster changed its hub meanwhile: try again")
		}
		next.Relays[i].Pin = slices.Clone(pin)
		sr, after, err := network.Sign(next, admin)
		if err != nil {
			return nil, err
		}
		push := relay.RosterPush{Base: before.Version, Rosters: []network.SignedRoster{sr}}
		if len(network.DroppedHubs(before, after)) > 0 {
			// The hub says yes with its old certificate's key, so each
			// kakel takes the new one with no question.
			if sr.Yes, err = c.MoveHub(ctx, push); err != nil && holds(ctx, nc, sr) {
				sr.Yes, err = nc.MoveHub(ctx, push)
			}
			var st *relay.NetStatusError
			if errors.As(err, &st) && st.Status == 404 {
				return nil, errors.New("the hub is too old to say yes to its new certificate: update it first")
			}
		} else if _, err = c.PushRosters(ctx, push); err != nil && holds(ctx, nc, sr) {
			err = nil
		}
		if err != nil {
			var ref *relay.NetRefusedError
			if errors.As(err, &ref) && ref.Conflict() && try < removeTries {
				continue
			}
			return nil, relayWords(err, rl)
		}
		if err := m.Store.PutRoster(sr); err != nil && !errors.Is(err, network.ErrOlder) {
			return pin, fmt.Errorf("the hub pins the new certificate, but this kakel couldn't keep the roster: %w", err)
		}
		m.spread(ctx, rl.Address, false)
		return pin, nil
	}
}
