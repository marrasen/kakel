package netmember

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"

	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/relay"
)

// Removing a kakel from the network, as an admin kakel does it, or any
// kakel holding the recovery code:
//
//  1. Sync in full, so the copy held is not behind (TakeOver needs it).
//  2. Sign the next roster version without it, and without its admin
//     key, in a new epoch with a new data key.
//  3. Push it. The relay refuses the removed kakel from then on and cuts
//     what it holds open; every kakel that takes the version hangs up
//     on it (serve.SetAllowed).
//  4. Keep the new data key, wrapped for every kakel left and for the
//     recovery code (network.WrapForAll), here and on the relay.
//  5. Take over the records it wrote last, and seal every record held
//     again under the new epoch, then send them.
//
// What the removed kakel copied before stays with it: Remove can't take
// that back, and the dialog says so. What is written after is sealed
// with a key it never gets.

// Removal errors, each a whole sentence.
var (
	// ErrLastAdmin says removing a kakel would leave no laptop or
	// desktop to sign the roster: only the recovery code may.
	ErrLastAdmin = errors.New("that is the last laptop or desktop in the network: removing it needs the recovery code")
	// ErrRemoveSelf says a kakel was asked to remove itself.
	ErrRemoveSelf = errors.New("a kakel can't remove itself: remove it from another kakel of yours")
	// ErrNotListed says the kakel to remove is not in the roster.
	ErrNotListed = errors.New("that kakel is not in the network any more")
	// ErrNoSigner says this kakel holds nothing that may sign the
	// roster: a server needs the recovery code.
	ErrNoSigner = errors.New("this kakel holds no admin key: removing a kakel from here needs the recovery code")
)

// RemoveRequest is what removing a kakel takes: the device to remove,
// and what signs the roster without it, this kakel's admin key from the
// vault or the recovery code. The code is needed to remove the last
// laptop or desktop, and from a server.
type RemoveRequest struct {
	Device string
	Admin  ed25519.PrivateKey
	Code   *network.RecoveryCode
}

// Removal is what Remove did.
type Removal struct {
	// Device is the roster's line for the kakel removed.
	Device network.Device
	// Missing are the records its last head names that no copy here
	// holds (TakeOverWarning).
	Missing []string
	// Problems are what went wrong after the roster changed, a sentence
	// each, for the Window Log: the removal stands all the same.
	Problems []string
	// Code is the recovery code that replaces the one Remove was given,
	// to show once. It is zero when no code was given.
	Code network.RecoveryCode
}

// removeTries is how many times Remove signs again when another admin
// pushed a roster version first.
const removeTries = 4

// Remove takes a kakel out of the network (see the top of this file).
// When the push fails, nothing has changed; once the relay holds the
// new roster, the removal stands, and what fails after it is said in
// Removal.Problems and made good on the next refresh where it can.
func (m *Member) Remove(ctx context.Context, req RemoveRequest) (Removal, error) {
	var out Removal
	if !m.Joined() {
		return out, errors.New("this kakel is not in the network yet")
	}
	if req.Device == m.Info.Device {
		return out, ErrRemoveSelf
	}
	signer := req.Admin
	if req.Code != nil {
		signer = req.Code.AdminKey()
	}
	if len(signer) != ed25519.PrivateKeySize {
		return out, ErrNoSigner
	}
	c, err := m.Client()
	if err != nil {
		return out, err
	}
	defer c.Close()
	m.finishRotation(ctx, c)
	for try := 1; ; try++ {
		since, _, err := m.Sync(ctx, c, 0)
		if err != nil {
			return out, fmt.Errorf("couldn't sync with the relay first: %w", err)
		}
		before, err := m.Roster()
		if err != nil {
			return out, err
		}
		gone, ok := before.Device(req.Device)
		if !ok {
			return out, ErrNotListed
		}
		pub := signer.Public().(ed25519.PublicKey)
		if !before.IsAdminKey(pub) {
			if req.Code != nil {
				return out, errors.New("that recovery code is not this network's, or was replaced by a newer one")
			}
			return out, errors.New("the admin key in your secrets is not one the roster names")
		}
		next := before.Next()
		next.Drop(req.Device)
		m.tidyAdmins(&next, pub, req.Code != nil)
		if next.AdminDevices() == 0 && req.Code == nil {
			return out, ErrLastAdmin
		}
		var fresh network.RecoveryCode
		if req.Code != nil {
			// A code typed in is replaced: the kakel it was typed on has
			// seen it.
			if fresh, err = network.NewRecoveryCode(); err != nil {
				return out, err
			}
			next.RecoveryKey = fresh.AdminKey().Public().(ed25519.PublicKey)
			next.RecoveryBoxKey = fresh.BoxKey().PublicKey().Bytes()
		}
		key, err := network.NewEpoch(&next)
		if err != nil {
			return out, err
		}
		sr, after, err := network.Sign(next, signer)
		if err != nil {
			return out, err
		}
		push := relay.RosterPush{Base: before.Version, Rosters: []network.SignedRoster{sr}}
		if req.Code != nil {
			vouch, err := fresh.Vouch(after)
			if err != nil {
				return out, err
			}
			push.Vouch = &network.RecoveryVouch{Version: after.Version, Sig: vouch}
		}
		wrapped, err := network.WrapForAll(after, key)
		if err != nil {
			return out, err
		}
		// Kept before the push: a kakel that stops after the relay took
		// the roster still has the new key to hand on (finishRotation).
		if err := m.saveRotation(rotation{Roster: sr, Keys: relay.KeysOf(after.Epoch, wrapped)}); err != nil {
			return out, err
		}
		if _, err := c.PushRosters(ctx, push); err != nil && !holds(ctx, c, sr) {
			m.dropRotation()
			var ref *relay.NetRefusedError
			if errors.As(err, &ref) && ref.Conflict() && try < removeTries {
				// Another admin was first: sign again on top of it.
				continue
			}
			return out, relayWords(err, before.Relays[0])
		}
		out.Device, out.Code = gone, fresh
		problem := func(format string, args ...any) { out.Problems = append(out.Problems, fmt.Sprintf(format, args...)) }
		if err := m.Store.PutRoster(sr); err != nil {
			problem("The relay took the roster without %s, but this kakel couldn't keep it: %v.", shortID(gone.ID), err)
			return out, nil
		}
		if push.Vouch != nil {
			if err := m.Store.PutVouch(push.Vouch.Version, push.Vouch.Sig); err != nil {
				problem("Couldn't keep the new recovery code's vouch: %v.", err)
			}
		}
		m.finishRotation(ctx, c)
		if req.Code != nil {
			// The new code's key may keep keys on the relay, as a server
			// may not.
			kc := clientFor(before.Relays[0], fresh.AdminKey())
			if err := putKeys(ctx, kc, relay.KeysOf(after.Epoch, wrapped)); err != nil {
				problem("The relay took the roster but not the new data key: %v.", err)
			}
			kc.Close()
		}
		if m.Info.Role != network.RoleAdmin {
			// Only a laptop or desktop takes records over and seals
			// another's again; what this kakel can't stays as it was
			// sealed, for a laptop or desktop to do after recovering.
			problem("%s's records and the others stay sealed as they were: only a laptop or desktop seals them again.", shortID(gone.ID))
			return out, nil
		}
		// What it pushed while this kakel signed the roster, before the
		// relay refused it: taken over too, not lost.
		m.catchUp(ctx, c, before, gone.ID, since)
		ring, err := m.Store.Keyring(m.Keys.Box)
		if err != nil {
			problem("Couldn't read the data keys: %v.", err)
			return out, nil
		}
		ring[after.Epoch] = key
		if out.Missing, err = m.takeOver(before, after, gone.ID, ring, key, m.Info.Device, m.Keys.Device); err != nil {
			problem("Couldn't take over the records %s wrote: %v.", shortID(gone.ID), err)
		}
		out.Problems = append(out.Problems, m.resealAll(after, ring, key, m.Info.Device, m.Keys.Device)...)
		if _, rep, err := m.Sync(ctx, c, 0); err != nil {
			problem("Couldn't send the records sealed again yet; they go on the next sync: %v.", err)
		} else {
			out.Problems = append(out.Problems, rep.Problems...)
		}
		return out, nil
	}
}

// tidyAdmins keeps the admins of next, a roster being edited by the
// holder of the admin key signer, to the keys tied to a device in it:
// an admin key tied to no device left is the key of one gone, unless it
// is signer's own, which is tied to this kakel if it was not (byCode
// says signer is the recovery key, tied to nothing).
func (m *Member) tidyAdmins(next *network.Roster, signer ed25519.PublicKey, byCode bool) {
	if !byCode {
		if i := slices.IndexFunc(next.Devices, func(d network.Device) bool { return d.ID == m.Info.Device }); i >= 0 &&
			next.Devices[i].Role == network.RoleAdmin && len(next.Devices[i].Admin) == 0 &&
			!slices.ContainsFunc(next.Devices, func(d network.Device) bool { return bytes.Equal(d.Admin, signer) }) {
			next.Devices[i].Admin = slices.Clone(signer)
		}
	}
	next.Admins = slices.DeleteFunc(next.Admins, func(a ed25519.PublicKey) bool {
		if !byCode && bytes.Equal(a, signer) {
			return false
		}
		return !slices.ContainsFunc(next.Devices, func(d network.Device) bool { return bytes.Equal(d.Admin, a) })
	})
}

// catchUp keeps what the device removed pushed after revision since,
// opened with before, the roster that still lists it: the records it
// wrote while this kakel signed the version without it. A sync can no
// longer open them, as their writer has left.
func (m *Member) catchUp(ctx context.Context, c *relay.NetworkClient, before *network.Roster, removed string, since uint64) {
	ring, err := m.Store.Keyring(m.Keys.Box)
	if err != nil {
		return
	}
	for {
		p, err := c.Records(ctx, since)
		if err != nil {
			return
		}
		for _, sl := range p.Records {
			if sl.Sealer != removed {
				continue
			}
			var prev *network.Record
			if held, ok, err := m.Store.Record(sl.ID); err == nil && ok {
				if _, h, err := network.Unseal(before.Network, held, ring); err == nil {
					prev = &h
				}
			}
			rec, err := network.OpenRecord(before, ring, prev, sl)
			if err != nil || (prev != nil && !network.Newer(rec, *prev)) {
				continue
			}
			_ = m.Store.PutRecord(sl)
		}
		since = p.Revision
		if !p.More {
			return
		}
	}
}

// resealAll seals every record held again under r's epoch, with key,
// as the admin device dev: an own record of another device too, which
// stays signed by its writer inside (network.CheckSealed). ring opens
// them. The next full sync sends them (the relay takes a copy at the
// same revision under a newer epoch). It returns what went wrong, a
// sentence each.
func (m *Member) resealAll(r *network.Roster, ring network.Keyring, key network.DataKey, dev string, devKey ed25519.PrivateKey) []string {
	recs, err := m.Store.Records()
	if err != nil {
		return []string{fmt.Sprintf("Couldn't read this kakel's copy to seal it again: %v.", err)}
	}
	var problems []string
	for _, sl := range recs {
		if sl.Epoch >= r.Epoch {
			continue
		}
		sr, rec, err := network.Unseal(r.Network, sl, ring)
		if err != nil {
			problems = append(problems, fmt.Sprintf("Record %s won't open here, so it wasn't sealed again: %v.", shortID(sl.ID), err))
			continue
		}
		if _, ok := r.Device(rec.Writer); !ok {
			// A removed kakel's, not taken over: nobody can open it now.
			continue
		}
		again, err := network.Seal(r, sr, key, dev, devKey)
		if err == nil {
			err = m.Store.PutRecord(again)
		}
		if err != nil {
			problems = append(problems, fmt.Sprintf("Couldn't seal %s again: %v.", whatRecord(rec), err))
		}
	}
	return problems
}

// rotationFile keeps a new epoch's data key, wrapped, from before the
// roster that starts the epoch is pushed until the relay and the local
// copy keep it: a kakel that stops in between hands it on later.
const rotationFile = "rotation.json"

// rotation is rotationFile.
type rotation struct {
	Roster network.SignedRoster `json:"roster"`
	Keys   relay.WrappedKeys    `json:"keys"`
}

func (m *Member) saveRotation(r rotation) error {
	b, err := json.Marshal(r)
	if err != nil {
		return err
	}
	return writeWhole(filepath.Join(m.Dir, rotationFile), b)
}

func (m *Member) dropRotation() { _ = os.Remove(filepath.Join(m.Dir, rotationFile)) }

func (m *Member) readRotation() (rotation, bool) {
	var r rotation
	b, err := os.ReadFile(filepath.Join(m.Dir, rotationFile))
	if errors.Is(err, fs.ErrNotExist) || err != nil {
		return r, false
	}
	if json.Unmarshal(b, &r) != nil {
		m.dropRotation()
		return r, false
	}
	return r, true
}

// finishRotation hands on a new epoch's key that a removal kept before
// its push: into the local copy, and to the relay, once the chain held
// has the roster that starts the epoch. One whose roster lost to
// another at its height is let go. Until it is done it waits, and the
// next refresh tries again.
func (m *Member) finishRotation(ctx context.Context, c *relay.NetworkClient) {
	rot, ok := m.readRotation()
	if !ok {
		return
	}
	v, err := rot.Roster.Version()
	if err != nil {
		m.dropRotation()
		return
	}
	held, err := m.Store.Rosters(v - 1)
	if err != nil {
		return
	}
	if len(held) == 0 {
		// Not held yet: the push may still land, or a sync bring it.
		return
	}
	if !bytes.Equal(held[0].Data, rot.Roster.Data) {
		// Another version won that height: this key was never used.
		m.dropRotation()
		return
	}
	r, ok, err := m.Store.RosterOf(rot.Keys.Epoch)
	if err != nil || !ok {
		return
	}
	if w := rot.Keys.Devices[m.Info.Device]; len(w) > 0 {
		if err := m.Store.PutWrappedKey(r, w, m.Keys.Box); err != nil {
			m.dropRotation()
			return
		}
	}
	if m.Info.Role != network.RoleAdmin {
		// A server keeps no keys on the relay: Remove sent them with the
		// recovery code's key.
		m.dropRotation()
		return
	}
	if err := putKeys(ctx, c, rot.Keys); err != nil {
		var ref *relay.NetRefusedError
		if errors.As(err, &ref) && ref.Conflict() {
			// The relay is past that epoch: what it lacks of it is gone.
			m.dropRotation()
		}
		return
	}
	m.dropRotation()
}

// Removed reports whether the roster held no longer lists this kakel,
// once it was in: an admin kakel took it out.
func (m *Member) Removed() bool {
	if !m.Joined() {
		return false
	}
	r, err := m.Roster()
	if err != nil {
		return false
	}
	_, in := r.Device(m.Info.Device)
	return !in
}

// TakeRemoval takes the roster versions the relay sends with its last
// event to a kakel it removed (relay.EventRemoved), each checked along
// the chain held, and reports whether they take this kakel out. The
// relay cannot make one up: only a version an admin signed counts.
func (m *Member) TakeRemoval(ctx context.Context, proof []network.SignedRoster) (bool, error) {
	for _, sr := range proof {
		if err := m.takeRoster(ctx, sr, false); err != nil {
			return m.Removed(), fmt.Errorf("the relay's word that this kakel was removed doesn't check: %w", err)
		}
	}
	return m.Removed(), nil
}

// keysFrom fetches the wrapped keys for fetchKeys. Tests swap it to
// play a relay that hasn't the key yet.
var keysFrom = (*relay.NetworkClient).Keys

// fetchKeys takes, from the relay, the data key of the roster's epoch
// wrapped for this kakel, when it holds none yet: a removal started a
// new epoch, and the admin that did it put the key on the relay. Keys
// of epochs between, missed while away, come with it.
func (m *Member) fetchKeys(ctx context.Context, c *relay.NetworkClient) error {
	r, err := m.Roster()
	if err != nil {
		return err
	}
	ring, err := m.Store.Keyring(m.Keys.Box)
	if err != nil {
		return err
	}
	if _, ok := ring[r.Epoch]; ok {
		return nil
	}
	kp, err := keysFrom(c, ctx)
	if err != nil {
		return err
	}
	var errs []error
	for _, k := range kp.Keys {
		w := k.Devices[m.Info.Device]
		if _, have := ring[k.Epoch]; have || len(w) == 0 {
			continue
		}
		er, ok, err := m.Store.RosterOf(k.Epoch)
		if err != nil || !ok {
			continue
		}
		if err := m.Store.PutWrappedKey(er, w, m.Keys.Box); err != nil {
			errs = append(errs, fmt.Errorf("the data key of epoch %d on the relay doesn't open: %w", k.Epoch, err))
		}
	}
	return errors.Join(errs...)
}
