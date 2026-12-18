package netmember

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"

	"github.com/marrasen/kakel/internal/keyseal"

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
	// ErrUnsure says the relay's answer to a roster push was lost, and
	// it couldn't be asked after whether it took the version. What was
	// made for it is kept: kakel finishes the change, or lets it go,
	// once it reaches the relay again.
	ErrUnsure = errors.New("the relay's answer was lost, so it isn't known yet whether the change went through: kakel finishes it, or lets it go, once it reaches the relay again")
)

// pushRoster sends a roster version for Remove and ReplaceKeys. Tests
// swap it to lose the relay's answer.
var pushRoster = func(c *relay.NetworkClient, ctx context.Context, p relay.RosterPush) error {
	_, err := c.PushRosters(ctx, p)
	return err
}

// askHolds is holdsKnown. Tests swap it to play a relay that can't be
// asked.
var askHolds = holdsKnown

// pushFailed says what the push of sr failing with err means, asking the
// relay rl through each of cs whether it holds sr. done says it does,
// all the same. Otherwise out is the error to return, and again says
// another admin was first, to sign again on top of it. Only a definite
// refusal lets the rotation kept for sr go; when the relay can't say,
// the answer is ErrUnsure, and finishRotation finishes it later.
func (m *Member) pushFailed(ctx context.Context, err error, sr network.SignedRoster, rl network.Relay, try int,
	cs ...*relay.NetworkClient) (done, again bool, out error) {
	for _, c := range cs {
		if took, _ := askHolds(ctx, c, sr); took {
			return true, false, nil
		}
	}
	var ref *relay.NetRefusedError
	if errors.As(err, &ref) {
		m.dropRotation()
		return false, ref.Conflict() && try < removeTries, relayWords(err, rl)
	}
	return false, false, fmt.Errorf("%w (%v)", ErrUnsure, relayWords(err, rl))
}

// RemoveRequest is what removing a kakel takes: the device to remove,
// and what signs the roster without it, this kakel's admin key from the
// vault or the recovery code. The code is needed to remove the last
// laptop or desktop, and from a server.
type RemoveRequest struct {
	Device string
	Admin  ed25519.PrivateKey
	Code   *network.RecoveryCode
	// PhoneKeys are new WireGuard public keys, by phone ID, for the
	// phones whose keys the kakel removed kept (PhonesKeptBy): given in
	// the same roster version, so their codes are shown here after, and
	// their records say this kakel keeps them. Only a laptop or desktop
	// gives them. A phone no longer in the roster is left out.
	PhoneKeys map[string][]byte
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

// removesThrough is a client of the first of rls that answers and takes a
// removal. One that the kakel to remove runs (its) goes with it, and is asked
// last.
func (m *Member) removesThrough(ctx context.Context, rls []network.Relay, its func(network.Relay) bool) (*relay.NetworkClient, error) {
	if stay := slices.DeleteFunc(slices.Clone(rls), its); len(stay) > 0 && len(stay) < len(rls) {
		c, err := m.answeringOf(ctx, stay)
		if err == nil {
			return c, nil
		}
		log.Printf("network: only the hub of the kakel to remove may answer: %v", err)
	}
	return m.answeringOf(ctx, rls)
}

// removeTries is how many times Remove signs again when another admin
// pushed a roster version first.
const removeTries = 4

// Remove takes a kakel out of the network (see the top of this file).
// When the push fails, nothing has changed; once the relay holds the
// new roster, the removal stands, and what fails after it is said in
// Removal.Problems and made good on the next refresh where it can.
//
// A relay that holds a change this kakel's user turned down takes no removal
// signed without it: another one takes it (answeringOf), and Removal.Problems
// says what to do about the first.
func (m *Member) Remove(ctx context.Context, req RemoveRequest) (out Removal, err error) {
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
	if len(req.PhoneKeys) > 0 && m.Info.Role != network.RoleAdmin {
		return out, errPhonesAdmin
	}
	for _, k := range req.PhoneKeys {
		if err := checkWGKey(k); err != nil {
			return out, err
		}
	}
	// The first relay that answers takes the change; the others are
	// given it once it stands (spread).
	// One that the kakel removed runs goes with it, so it is asked last.
	rls, err := m.Relays()
	if err != nil {
		return out, err
	}
	its := func(x network.Relay) bool { return x.Hub != nil && x.Hub.Device == req.Device }
	c, err := m.removesThrough(ctx, rls, its)
	if err != nil {
		return out, err
	}
	defer func() { c.Close() }()
	// Those that answered, but hold another version than this kakel.
	var apart []string
	for try := 1; ; try++ {
		since, _, err := m.Sync(ctx, c, 0)
		if errors.Is(err, network.ErrRosterFork) {
			// It went another way, and takes nothing signed here: one that
			// is behind shows it only now. Another relay takes the removal.
			apart = append(apart, c.Addr)
			left := slices.DeleteFunc(slices.Clone(rls), func(x network.Relay) bool { return slices.Contains(apart, x.Address) })
			if len(left) > 0 {
				if other, oerr := m.removesThrough(ctx, left, its); oerr == nil {
					log.Printf("network: %v: the removal goes through %s instead", err, m.relayAt(other.Addr, other.Pin).Where())
					c.Close()
					c, try = other, 0
					continue
				}
			}
			return out, fmt.Errorf(turnedDownWords, m.relayAt(c.Addr, c.Pin).Where())
		}
		if err != nil {
			return out, fmt.Errorf("couldn't sync with the relay first: %w", err)
		}
		// One cut short before is finished first: after a full sync, one
		// left is one the relay never took.
		m.finishRotation(ctx, c)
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
		// The hub it runs goes with it: without this, a kakel removed
		// would go on as the network's hub.
		if i := slices.IndexFunc(next.Relays, its); i >= 0 {
			if !slices.ContainsFunc(next.Relays, func(x network.Relay) bool { return !its(x) }) {
				return out, ErrIsHub
			}
			if wg := next.Relays[i].WireGuard; wg != nil {
				next.PhoneAddrs = PhoneAddrsWithout(next.PhoneAddrs, wg.Key)
			}
			next.Relays = slices.DeleteFunc(next.Relays, its)
		}
		m.tidyAdmins(&next, pub, req.Code != nil)
		var rekeyed []string
		for i, p := range next.Phones {
			if k, ok := req.PhoneKeys[p.ID]; ok && !bytes.Equal(p.WireGuard, k) {
				if who := wgKeyUsed(&next, k); who != "" {
					return out, fmt.Errorf("that WireGuard key is %s's already", who)
				}
				next.Phones[i].WireGuard = slices.Clone(k)
				rekeyed = append(rekeyed, p.ID)
			}
		}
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
		// Kept before the push, with the new code: a kakel that stops,
		// or loses the relay's answer, after the relay took the roster
		// still has the new key to hand on and the code to show
		// (finishRotation).
		rot := rotation{Roster: sr, Keys: relay.KeysOf(after.Epoch, wrapped)}
		if req.Code != nil {
			rot.Code = fresh.String()
		}
		if m.Info.Role == network.RoleAdmin {
			rot.Removed = gone.ID
		}
		if err := m.saveRotation(rot); err != nil {
			return out, err
		}
		if gone := network.DroppedHubs(before, after); len(gone) == 1 && req.Code == nil {
			// Its hub is asked for its yes first. A stolen one needn't give
			// it: each other kakel asks its user then.
			yes, again, _ := m.yesOf(ctx, gone[0], push)
			if again && try < removeTries {
				m.dropRotation()
				continue
			}
			sr.Yes = yes
			push.Rosters[0] = sr
		}
		if err := pushRoster(c, ctx, push); err != nil {
			if done, again, err := m.pushFailed(ctx, err, sr, m.relayAt(c.Addr, c.Pin), try, c); !done {
				if again {
					// Another admin was first: sign again on top of it.
					continue
				}
				if m.holdsBack(ctx, c) {
					m.dropRotation()
					return out, fmt.Errorf(turnedDownWords, m.relayAt(c.Addr, c.Pin).Where())
				}
				return out, err
			}
		}
		if rot.Code != "" || rot.Removed != "" {
			// Shown now, by the caller, and taken over below: not again
			// when the rotation is finished.
			rot.Shown, rot.Removed = true, ""
			_ = m.saveRotation(rot)
		}
		// The removal stands: the other relays take the roster, the new
		// data key and the records sealed again too, as Remove returns.
		defer func() {
			m.spread(ctx, c.Addr, false)
			out.Problems = append(out.Problems, m.leftBehind(ctx, c.Addr, sr)...)
		}()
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
		if !m.finishRotation(ctx, c) {
			problem("The relay took the roster without %s, but not the new data key yet: kakel sends it again on the next refresh.", shortID(gone.ID))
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
		bodies := m.Phones()
		for _, id := range rekeyed {
			name := bodies[id].Name
			if name == "" {
				name = "phone " + network.IDPrefix(id)
			}
			p, _ := after.Phone(id)
			if err := m.writePhone(id, name, p.WireGuard, after.PhoneNames); err != nil {
				problem("%s has its new key, but its record doesn't say this kakel keeps it yet: %v.", name, err)
			}
		}
		if _, rep, err := m.Sync(ctx, c, 0); err != nil {
			problem("Couldn't send the records sealed again yet; they go on the next sync: %v.", err)
		} else {
			out.Problems = append(out.Problems, rep.Problems...)
		}
		return out, nil
	}
}

// turnedDownWords is why a removal can't go through the only relay that
// answers, at %s.
const turnedDownWords = "the relay at %s holds a change of the network that this kakel didn't take, as you said No to it or haven't answered yet, " +
	"so it takes nothing signed without it. Remove the computer with the code on your recovery sheet: that beats the change"

// holdsBack reports whether the relay c reaches holds a version this kakel
// doesn't take (hubWaits), or went another way than its roster.
func (m *Member) holdsBack(ctx context.Context, c *relay.NetworkClient) bool {
	ctx, cancel := context.WithTimeout(ctx, answerWithin)
	defer cancel()
	r, err := m.Roster()
	if err != nil {
		return false
	}
	p, err := c.Rosters(ctx, r.Version)
	if err != nil {
		return false
	}
	_, waits, err := m.keepPulled(p, c.Pin)
	return waits || errors.Is(err, network.ErrRosterFork)
}

// leftBehind says, a sentence each, which relays but the one at done hold
// another version where they should hold sr, and what to do:
// they go on letting in who was removed.
func (m *Member) leftBehind(ctx context.Context, done string, sr network.SignedRoster) []string {
	rls, err := m.Relays()
	if err != nil {
		return nil
	}
	held, err := m.Store.Rosters(0)
	if err != nil {
		return nil
	}
	has := func(rs []network.SignedRoster, sr network.SignedRoster) bool {
		return slices.ContainsFunc(rs, func(x network.SignedRoster) bool { return bytes.Equal(x.Data, sr.Data) })
	}
	var out []string
	for _, rl := range rls {
		if rl.Address == done {
			continue
		}
		c := m.clientAs(rl, m.Keys.Device)
		each, cancel := context.WithTimeout(ctx, answerWithin)
		p, err := c.Rosters(each, 0)
		cancel()
		c.Close()
		// One that doesn't answer, or is only behind, is given it by the
		// next sync.
		if err == nil && len(p.Rosters) > 0 && !has(p.Rosters, sr) && !has(held, p.Rosters[len(p.Rosters)-1]) {
			out = append(out, fmt.Sprintf("The relay at %s holds another change of the network, which this kakel didn't take, so it still lets the removed kakel in. "+
				"Take that relay off the network, or use the recovery sheet, which settles it there too.", rl.Where()))
		}
	}
	return out
}

// tidyAdmins ties signer, the admin key signing next, to this kakel
// in next when the roster tied it to no device (byCode says signer is
// the recovery key, tied to nothing). Admin keys tied to no device stay
// admins: a network made before keys were tied has only such keys, and
// each is known by the kakel it was made on. Only the removed device's
// own admin key goes, and Drop takes it.
func (m *Member) tidyAdmins(next *network.Roster, signer ed25519.PublicKey, byCode bool) {
	if byCode {
		return
	}
	if i := slices.IndexFunc(next.Devices, func(d network.Device) bool { return d.ID == m.Info.Device }); i >= 0 &&
		next.Devices[i].Role == network.RoleAdmin && len(next.Devices[i].Admin) == 0 &&
		!slices.ContainsFunc(next.Devices, func(d network.Device) bool { return bytes.Equal(d.Admin, signer) }) {
		next.Devices[i].Admin = slices.Clone(signer)
	}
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
	problems, changed := m.resealOnce(r, ring, key, dev, devKey)
	for try := 0; changed && try < 3; try++ {
		// Another process on this copy made an edit meanwhile.
		problems, changed = m.resealOnce(r, ring, key, dev, devKey)
	}
	return problems
}

// resealOnce is resealAll, but for the records another process changed
// meanwhile, which changed says there are.
func (m *Member) resealOnce(r *network.Roster, ring network.Keyring, key network.DataKey, dev string, devKey ed25519.PrivateKey) (problems []string, changed bool) {
	recs, err := m.Store.Records()
	if err != nil {
		return []string{fmt.Sprintf("Couldn't read this kakel's copy to seal it again: %v.", err)}, false
	}
	var what []string
	var sealed []network.Sealed
	var over [][]byte
	for _, sl := range recs {
		if sl.Epoch >= r.Epoch {
			continue
		}
		sr, rec, err := network.Unseal(r.Network, sl, ring)
		if err != nil {
			problems = append(problems, fmt.Sprintf("This kakel's copy of %s won't open here, so it wasn't sealed again: %v.", recordWords(sl.Kind, sl.ID), err))
			continue
		}
		if _, ok := r.Device(rec.Writer); !ok {
			// A removed kakel's, not taken over: nobody can open it now.
			continue
		}
		again, err := network.Seal(r, sr, key, dev, devKey)
		if err != nil {
			problems = append(problems, fmt.Sprintf("Couldn't seal %s again: %v.", whatRecord(rec), err))
			continue
		}
		sealed, what, over = append(sealed, again), append(what, whatRecord(rec)), append(over, sl.Sig)
	}
	for i, err := range m.Store.PutRecordsOver(sealed, over) {
		if errors.Is(err, network.ErrChanged) || errors.Is(err, network.ErrOlder) {
			changed = true
		}
		if err != nil {
			problems = append(problems, fmt.Sprintf("Couldn't seal %s again: %v.", what[i], err))
		}
	}
	return problems, changed
}

// rotationFile keeps a new epoch's data key, wrapped, from before the
// roster that starts the epoch is pushed until the relay and the local
// copy keep it: a kakel that stops in between, or loses the relay's
// answer, hands it on later. It holds the new recovery code too, when
// the removal replaced it, so it is sealed as the keys are.
const rotationFile = "rotation.json"

// rotationID names rotationFile in the keyring.
func rotationID(network string) string { return keyID(network) + "-rotation" }

// rotation is rotationFile.
type rotation struct {
	Roster network.SignedRoster `json:"roster"`
	Keys   relay.WrappedKeys    `json:"keys"`
	// Code is the recovery code the roster names in place of the one
	// typed, "" when the removal kept the code. Its key puts Keys on
	// the relay.
	Code string `json:"code,omitempty"`
	// Shown says Code was shown already.
	Shown bool `json:"shown,omitempty"`
	// Removed is the device the roster takes out, while its records
	// are still to take over and every record to seal again: "" once
	// done, or when this kakel can't (a server).
	Removed string `json:"removed,omitempty"`
	// Done are the addresses of the relays that took Keys, or were past
	// their epoch: the rotation goes once every relay in the roster is.
	Done []string `json:"done,omitempty"`
}

func (m *Member) saveRotation(r rotation) error {
	b, err := json.Marshal(r)
	if err != nil {
		return err
	}
	path := filepath.Join(m.Dir, rotationFile)
	if err := keyseal.Remove(path, rotationID(m.Info.Network)); err != nil {
		return err
	}
	_, err = keyseal.Write(path, rotationID(m.Info.Network), b)
	return err
}

func (m *Member) dropRotation() {
	_ = keyseal.Remove(filepath.Join(m.Dir, rotationFile), rotationID(m.Info.Network))
}

// readRotation reads rotationFile, false when there is none or it can't
// be opened now (a locked keyring): it stays for a later try.
func (m *Member) readRotation() (rotation, bool) {
	var r rotation
	b, _, err := keyseal.Read(filepath.Join(m.Dir, rotationFile), rotationID(m.Info.Network))
	if err != nil {
		return r, false
	}
	if json.Unmarshal(b, &r) != nil {
		m.dropRotation()
		return r, false
	}
	return r, true
}

// codeFile keeps a new recovery code that a removal cut short left to
// show, once the relay is known to hold the roster naming it, until the
// program shows it (NewCode).
const codeFile = "recovery_code.new"

func codeID(network string) string { return keyID(network) + "-code" }

func (m *Member) keepCode(code string) error {
	path := filepath.Join(m.Dir, codeFile)
	if err := keyseal.Remove(path, codeID(m.Info.Network)); err != nil {
		return err
	}
	_, err := keyseal.Write(path, codeID(m.Info.Network), []byte(code))
	return err
}

// NewCode is a new recovery code to show: one a removal with the code
// made, whose push lost the relay's answer, and that the relay was
// found to hold later. It is kept, and handed out again after a
// restart, until the user saved it (ForgetNewCode): the old code no
// longer works, so this one must not be lost unseen.
func (m *Member) NewCode() (network.RecoveryCode, bool) {
	raw, _, err := keyseal.Read(filepath.Join(m.Dir, codeFile), codeID(m.Info.Network))
	if err != nil {
		return network.RecoveryCode{}, false
	}
	code, err := network.ParseRecoveryCode(string(raw))
	return code, err == nil
}

// ForgetNewCode lets go of the new recovery code NewCode handed out, as
// the user saved it.
func (m *Member) ForgetNewCode() error {
	path := filepath.Join(m.Dir, codeFile)
	if _, err := os.Stat(path); err != nil {
		return nil
	}
	return keyseal.Remove(path, codeID(m.Info.Network))
}

// finishRotation hands on a new epoch's key that a removal kept before
// its push: into the local copy, and to the relay c reaches, once the
// chain held has the roster that starts the epoch. A new recovery code
// it made is left to show (NewCode). One whose roster lost to another at
// its height is let go. It is kept until every relay in the roster took
// the key: each refresh, with each relay, tries again. It reports
// whether the relay at c holds the key, or none waits for it.
func (m *Member) finishRotation(ctx context.Context, c *relay.NetworkClient) bool {
	rot, ok := m.settleRotation()
	if !ok {
		_, waits := m.readRotation()
		return !waits
	}
	if slices.Contains(rot.Done, c.Addr) {
		return true
	}
	kc := c
	switch {
	case rot.Code != "":
		// The new code's key keeps keys on the relay, as a server may
		// not.
		code, err := network.ParseRecoveryCode(rot.Code)
		if err != nil {
			m.dropRotation()
			return true
		}
		kc = m.clientAs(m.relayAt(c.Addr, c.Pin), code.AdminKey())
		defer kc.Close()
	case m.Info.Role != network.RoleAdmin:
		// A server keeps no keys on the relay.
		m.dropRotation()
		return true
	}
	if err := putKeys(ctx, kc, rot.Keys); err != nil {
		var ref *relay.NetRefusedError
		if !errors.As(err, &ref) || !ref.Conflict() {
			return false
		}
		// The relay is past that epoch: what it lacks of it is gone.
	}
	rot.Done = append(rot.Done, c.Addr)
	if r, err := m.Roster(); err == nil && !slices.ContainsFunc(r.Relays, func(rl network.Relay) bool {
		return !slices.Contains(rot.Done, rl.Address)
	}) {
		m.dropRotation()
		return true
	}
	_ = m.saveRotation(rot)
	return true
}

// settleRotation does finishRotation's part that needs no relay: once
// the chain held has the rotation's roster, this kakel's own wrapped
// key goes in the local copy and a new recovery code is left to show.
// It returns the rotation, false when there is none or it waits.
func (m *Member) settleRotation() (rotation, bool) {
	rot, ok := m.readRotation()
	if !ok {
		return rot, false
	}
	v, err := rot.Roster.Version()
	if err != nil {
		m.dropRotation()
		return rot, false
	}
	held, err := m.Store.Rosters(v - 1)
	if err != nil || len(held) == 0 {
		// Not held yet: the push may still land, or a sync bring it.
		return rot, false
	}
	if !bytes.Equal(held[0].Data, rot.Roster.Data) {
		// Another version won that height: this key and code were never
		// used.
		m.dropRotation()
		return rot, false
	}
	if rot.Code != "" && !rot.Shown {
		if err := m.keepCode(rot.Code); err != nil {
			return rot, false
		}
		rot.Shown = true
		_ = m.saveRotation(rot)
	}
	r, ok, err := m.Store.RosterOf(rot.Keys.Epoch)
	if err != nil || !ok {
		return rot, false
	}
	if w := rot.Keys.Devices[m.Info.Device]; len(w) > 0 {
		// One that won't open is not this kakel's to keep; the relay
		// still gets the others.
		_ = m.Store.PutWrappedKey(r, w, m.Keys.Box)
	}
	if rot.Removed != "" && m.Info.Role == network.RoleAdmin {
		// Remove lost the relay's answer before it took over the
		// removed kakel's records: done now. The next sync sends them.
		if before, ok, err := m.Store.RosterOf(r.Epoch - 1); err == nil && ok && before.Version+1 == v {
			if ring, err := m.Store.Keyring(m.Keys.Box); err == nil {
				if key, ok := ring[r.Epoch]; ok {
					_, _ = m.takeOver(before, r, rot.Removed, ring, key, m.Info.Device, m.Keys.Device)
					_ = m.resealAll(r, ring, key, m.Info.Device, m.Keys.Device)
					rot.Removed = ""
					_ = m.saveRotation(rot)
				}
			}
		}
	}
	return rot, true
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
	if _, in := r.Device(m.Info.Device); in {
		return false
	}
	// Mid key replacement the roster names this kakel's next keys, not
	// the ones in use: it is still in.
	if next, ok := m.readNextKeys(); ok {
		if _, in := r.Device(next.Line(m.Info.Role).ID); in {
			return false
		}
	}
	return true
}

// TakeRemoval takes the roster versions the relay sends with its last
// event to a kakel it removed (relay.EventRemoved), each checked along
// the chain held, and reports whether they take this kakel out. The
// relay cannot make one up: only a version an admin signed counts.
func (m *Member) TakeRemoval(ctx context.Context, proof []network.SignedRoster) (bool, error) {
	// Only a relay of the roster brings it.
	from := m.knownPin()
	for _, sr := range proof {
		if err := m.takeRoster(ctx, sr, from, false); err != nil {
			return m.Removed(), fmt.Errorf("the relay's word that this kakel was removed doesn't check: %w", err)
		}
	}
	return m.Removed(), nil
}

// RemovalProof asks the relays, which refuse this kakel, for the roster
// versions that took it out, when that is why (relay.NetworkClient.
// Removal), each in the roster's order until one gives them: a relay
// that is away, or didn't take the removal yet, has none. TakeRemoval
// checks them.
func (m *Member) RemovalProof(ctx context.Context) ([]network.SignedRoster, error) {
	if !m.Joined() {
		return nil, nil
	}
	rls, err := m.Relays()
	if err != nil {
		return nil, err
	}
	var errs []error
	for _, rl := range rls {
		c := m.ClientOf(rl)
		var proof []network.SignedRoster
		err := Part(ctx, answerWithin, rl.Address, func(ctx context.Context) (err error) {
			proof, err = c.Removal(ctx)
			return err
		})
		c.Close()
		if err == nil && len(proof) > 0 {
			return proof, nil
		}
		if err != nil {
			errs = append(errs, err)
		}
		if ctx.Err() != nil {
			break
		}
	}
	return nil, errors.Join(errs...)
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
