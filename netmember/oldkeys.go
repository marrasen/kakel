package netmember

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"

	"github.com/marrasen/kakel/internal/keyseal"
	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/relay"
)

// Old keys after a replacement (#384). A relay that was away while this
// kakel replaced its keys never took the roster version naming the new
// ones, so it turns the new keys away. It still lets the old keys in:
// they are the ones the roster it holds names. So the old device key is
// kept, sealed as the keys in use are, until every relay in the roster
// let the new keys in. A relay that turns the new keys away is signed in
// to with the old key once, only to be given the roster versions it
// missed, in order, as a full sync gives a relay that lost versions
// (refillRoster). The relay checks each version against the one before,
// as it checks every push (network.Verify), so the old key gets nothing
// in that the roster's own signatures don't allow. Once the relay takes
// the version that names the new keys, it turns the old key away, as
// every other relay already does, and lets the new keys in.
//
// Keeping the old key that long opens nothing new: only a relay that
// still names it lets it in, and that relay would let it in whether this
// kakel kept it or not.

// oldKeysFile holds the device keys of this kakel replaced while a relay
// in the roster had not yet let the new ones in, newest first.
const oldKeysFile = "device_key.old"

// oldKeyID names the old device keys in the keyring.
func oldKeyID(network string) string { return keyID(network) + "-old" }

// mostOldKeys is how many replaced device keys are kept at once: one
// for each replacement made while the same relay stayed away.
const mostOldKeys = 4

// oldKeysJSON is how the old device keys are written, before they are
// sealed: their seeds, newest first.
type oldKeysJSON struct {
	Devices [][]byte `json:"devices"`
}

// readOldKeys reads the device keys keepOldKey kept, newest first; none
// when there are none, or they can't be read.
func (m *Member) readOldKeys() []ed25519.PrivateKey {
	path := filepath.Join(m.Dir, oldKeysFile)
	if _, err := os.Stat(path); err != nil {
		return nil
	}
	raw, _, err := keyseal.Read(path, oldKeyID(m.Info.Network))
	if err != nil {
		log.Printf("network: read the old keys kept for the relays that were away during a key replacement: %v", err)
		return nil
	}
	var j oldKeysJSON
	if json.Unmarshal(raw, &j) != nil {
		return nil
	}
	var out []ed25519.PrivateKey
	for _, seed := range j.Devices {
		if len(seed) == ed25519.SeedSize {
			out = append(out, ed25519.NewKeyFromSeed(seed))
		}
	}
	return out
}

// keepOldKey keeps old, the device key being replaced, before the old
// keys go, and notes every relay in the roster as not yet known to let
// the new keys in (Info.OldKeysFor). The caller saves member.json.
func (m *Member) keepOldKey(old ed25519.PrivateKey) error {
	keys := m.readOldKeys()
	if !slices.ContainsFunc(keys, func(k ed25519.PrivateKey) bool { return bytes.Equal(k, old) }) {
		keys = append([]ed25519.PrivateKey{old}, keys...)
	}
	keys = keys[:min(len(keys), mostOldKeys)]
	j := oldKeysJSON{}
	for _, k := range keys {
		j.Devices = append(j.Devices, k.Seed())
	}
	raw, err := json.Marshal(j)
	if err != nil {
		return err
	}
	path := filepath.Join(m.Dir, oldKeysFile)
	if err := keyseal.Remove(path, oldKeyID(m.Info.Network)); err != nil {
		return fmt.Errorf("couldn't keep the old keys for the relays that were away: %w", err)
	}
	if _, err := keyseal.Write(path, oldKeyID(m.Info.Network), raw); err != nil {
		return fmt.Errorf("couldn't keep the old keys for the relays that were away: %w", err)
	}
	if rls, err := m.Relays(); err == nil {
		for _, rl := range rls {
			if !slices.Contains(m.Info.OldKeysFor, rl.Address) {
				m.Change(func(i *Info) { i.OldKeysFor = append(slices.Clone(i.OldKeysFor), rl.Address) })
			}
		}
	}
	return nil
}

// OldKeysFor are the relays in the roster not yet known to let this
// kakel's new keys in, after a key replacement: each still lets the old
// device key in until it is reached.
func (m *Member) OldKeysFor() []string { return slices.Clone(m.Told().OldKeysFor) }

// dropOldKeys forgets the old device keys keepOldKey kept.
func (m *Member) dropOldKeys() {
	_ = keyseal.Remove(filepath.Join(m.Dir, oldKeysFile), oldKeyID(m.Info.Network))
	m.Change(func(i *Info) { i.OldKeysFor = nil })
}

// letsNewKeysIn notes that the relay at addr let the keys in use in:
// it holds the roster naming them, and the old keys are no longer
// needed there. Once no relay in the roster waits for them, they go.
func (m *Member) letsNewKeysIn(addr string) {
	if len(m.Info.OldKeysFor) == 0 {
		return
	}
	rls, err := m.Relays()
	if err != nil {
		return
	}
	was := len(m.Info.OldKeysFor)
	left := slices.DeleteFunc(slices.Clone(m.Info.OldKeysFor), func(a string) bool {
		// A relay taken off the roster waits for nothing.
		return a == addr || !slices.ContainsFunc(rls, func(rl network.Relay) bool { return rl.Address == a })
	})
	m.Change(func(i *Info) { i.OldKeysFor = left })
	if len(m.Info.OldKeysFor) == was {
		return
	}
	if len(m.Info.OldKeysFor) == 0 {
		m.dropOldKeys()
	}
	_ = m.Save()
}

// catchUpWithOld gives the relay c reaches, which turned the keys in use
// away, the roster versions it missed while it was away during a key
// replacement: signed in with an old key it still lets in, as a full
// sync of the roster does. It reports whether it tried, so the caller
// asks with the keys in use again, and why the last try failed. Lines
// for the Window Log go in rep.
func (m *Member) catchUpWithOld(ctx context.Context, c *relay.NetworkClient, rep *SyncReport) (bool, error) {
	if !bytes.Equal(c.Key, m.Keys.Device) || !slices.Contains(m.Info.OldKeysFor, c.Addr) {
		return false, nil
	}
	keys := m.readOldKeys()
	var why error
	for _, k := range keys {
		oc := &relay.NetworkClient{Addr: c.Addr, Pin: slices.Clone(c.Pin), Key: k, Dial: c.Dial, Proxy: c.Proxy, Hub: c.Hub, Verified: c.Verified}
		var got SyncReport
		why = m.syncRoster(ctx, oc, true, &got)
		oc.Close()
		rep.Problems = append(rep.Problems, got.Problems...)
		if why == nil || !relay.KeyRefused(why) {
			break
		}
		// Not this one: the relay may have been away for more than one
		// replacement. Or it took the version that lets this key go and
		// cut the push: the keys in use are asked again either way.
	}
	// Whether the relay took the versions is known only by asking with
	// the keys in use: it may cut the push as it takes the version that
	// lets the old key go.
	return len(keys) > 0, why
}
