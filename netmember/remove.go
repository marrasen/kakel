package netmember

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"time"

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
	ErrUnsure = errors.New("the hub's answer was lost, so it isn't known yet whether the change went through: kakel finishes it, or lets it go, once it reaches the hub again")
)

// pushRoster sends a roster version for Remove and ReplaceKeys. Tests
// swap it to lose the relay's answer.
var pushRoster = func(c *relay.NetworkClient, ctx context.Context, p relay.RosterPush) error {
	_, err := c.PushRosters(ctx, p)
	return err
}

// LosePushes has the answer to each roster pushed be lost, with then called
// before anybody asks again, for the tests of other packages. undo ends it.
func LosePushes(then func()) (undo func()) {
	was := pushRoster
	pushRoster = func(c *relay.NetworkClient, ctx context.Context, p relay.RosterPush) error {
		_ = was(c, ctx, p)
		then()
		return errors.New("the answer was lost")
	}
	return func() { pushRoster = was }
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
// laptop or desktop, and from a server, and it always works (sheet.go).
type RemoveRequest struct {
	Device string
	Admin  ed25519.PrivateKey
	Code   *network.RecoveryCode
	// Also are computers to remove with it, as those it let in, and Relays
	// the addresses of hubs and relays to take off with it (CameBy).
	Also, Relays []string
	// Look is, for the code, the list its user was shown, with whom they
	// keep: that is what is signed. Without one it is made now. Device, Also
	// and Relays go, whatever it says of them.
	Look *SheetLook
	// PhoneKeys are new WireGuard public keys, by phone ID, for the
	// phones whose keys the kakel removed kept (PhonesKeptBy): given in
	// the same roster version, so their codes are shown here after, and
	// their records say this kakel keeps them. Only a laptop or desktop
	// gives them. A phone no longer in the roster is left out.
	PhoneKeys map[string][]byte
	// Vault is this kakel's vault key, and OldVaults those it had before
	// (Unlocked), when its secrets are open and it has one. With it the synced
	// secrets get their new key in the same step, and with the recovery code and
	// Admin beside it this kakel is let in to them when nobody else is left.
	// Without it the roster says that the new key is due, and the next computer
	// that can makes it (MendSecrets).
	Vault     *ecdh.PrivateKey
	OldVaults []*ecdh.PrivateKey
	// EndSecrets is, with the code on a server, the user's word that the synced
	// secrets aren't to be kept for the new recovery sheet (SheetUse).
	EndSecrets bool
	// Nobody is, with the code and no Vault, the user's word to go on where nobody
	// who may open the synced secrets stays (SheetUse).
	Nobody bool
}

// Removal is what Remove did.
type Removal struct {
	// Device is the roster's line for the kakel removed, and Gone those of
	// all that went, it first. Back are the kakels put back with the code.
	Device     network.Device
	Gone, Back []network.Device
	// Lost is what others did since the list was shown, and isn't in the
	// network any more. An admin key alone loses nothing.
	Lost Lost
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

// An admin key tries for adminWithin, and for contestedWithin once somebody
// was first. Then the recovery sheet is asked for: whoever signs without pause
// can't have it go on for minutes. A test shortens adminWithin.
const contestedWithin = 10 * time.Second

var adminWithin = 30 * time.Second

// Remove takes a kakel out of the network (see the top of this file).
// When the push fails, nothing has changed; once the relay holds the
// new roster, the removal stands, and what fails after it is said in
// Removal.Problems and made good on the next refresh where it can.
//
// With an admin key it may fail: somebody with another admin key, as a
// thief has, may sign faster, or have the hub hold other changes than this
// kakel. With the recovery code it doesn't, while one live hub is reached.
func (m *Member) Remove(ctx context.Context, req RemoveRequest) (out Removal, err error) {
	if !m.Joined() {
		return out, errors.New("this kakel is not in the network yet")
	}
	if req.Device == m.Info.Device {
		return out, ErrRemoveSelf
	}
	req.Also = slices.DeleteFunc(slices.Clone(req.Also), func(id string) bool { return id == m.Info.Device || id == req.Device })
	if req.Code == nil && len(req.Admin) != ed25519.PrivateKeySize {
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
	rls, err := m.Relays()
	if err != nil {
		return out, err
	}
	if req.Code != nil {
		look := SheetLook{}
		if req.Look != nil {
			look = *req.Look
			look.Rows = slices.Clone(look.Rows)
		} else if look, err = m.Look(ctx, ""); err != nil {
			return out, err
		}
		if w := look.Row(req.Device); w == nil || !w.In {
			return out, ErrNotListed
		}
		look.Drop(slices.Concat([]string{req.Device}, req.Also, req.Relays)...)
		return m.UseSheet(ctx, SheetUse{Look: look, Code: *req.Code, Device: req.Device, PhoneKeys: req.PhoneKeys,
			Admin: m.ownAdmin(req.Admin), IfNobody: m.ownVault(Unlocked{Admin: req.Admin, Vault: req.Vault}),
			Vaults: Unlocked{Vault: req.Vault, Old: req.OldVaults}.vaults(), EndSecrets: req.EndSecrets, Nobody: req.Nobody})
	}
	// The first relay that answers takes the change; the others are
	// given it once it stands (spread).
	// One that the kakel removed runs goes with it, so it is asked last.
	its := func(x network.Relay) bool { return x.Hub != nil && x.Hub.Device == req.Device }
	whole := ctx
	ctx, stop := context.WithTimeout(whole, adminWithin)
	defer stop()
	started := time.Now()
	// late says the time is up, and why: somebody else signs without pause,
	// or the hub is slow. The sheet needs neither.
	contested := false
	late := func(c *relay.NetworkClient) error {
		err := fmt.Errorf("the hub at %s didn't take the removal within %d seconds. The recovery sheet removes the computer whatever others sign",
			m.relayAt(c.Addr, c.Pin).Where(), int(time.Since(started).Round(time.Second)/time.Second))
		if contested {
			return contestedError{err}
		}
		return err
	}
	c, err := m.removesThrough(ctx, rls, its)
	if err != nil {
		return out, err
	}
	defer func() { c.Close() }()
	// Those that answered, but hold another version than this kakel.
	var apart []string
	for try := 1; ; try++ {
		since, _, err := m.Sync(ctx, c, 0)
		if err != nil && ctx.Err() != nil && whole.Err() == nil {
			return out, late(c)
		}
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
			return out, contestedError{fmt.Errorf(anotherWords, m.relayAt(c.Addr, c.Pin).Where())}
		}
		if err != nil {
			return out, fmt.Errorf("couldn't sync with the hub first: %w", err)
		}
		// One cut short before is finished first: after a full sync, one
		// left is one the relay never took.
		m.finishRotation(ctx, c)
		before, err := m.Roster()
		if err != nil {
			return out, err
		}
		pub := req.Admin.Public().(ed25519.PublicKey)
		if !before.IsAdminKey(pub) {
			return out, errors.New("the admin key in your secrets is not one the roster names")
		}
		next := before.Next()
		t := &removing{req: req, before: before, since: since}
		if err := m.takeOff(&next, t, pub); err != nil {
			return out, err
		}
		sr, push, err := m.signOff(next, req.Admin, before.Version, t)
		if err != nil {
			return out, err
		}
		gone := network.DroppedHubs(before, t.after)
		if len(gone) == 1 {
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
		if sr.Yes == nil {
			// No other hub takes a server's hub off without its yes.
			if i := slices.IndexFunc(gone, func(rl network.Relay) bool {
				d, _ := before.Device(hubDevice(rl))
				return rl.Hub != nil && d.Role != network.RoleAdmin
			}); i >= 0 {
				m.dropRotation()
				return out, &hubDeadError{gone[i]}
			}
		}
		if said := pushRoster(c, ctx, push); said != nil {
			if done, again, err := m.pushFailed(ctx, said, sr, m.relayAt(c.Addr, c.Pin), try, c); !done {
				var ref *relay.NetRefusedError
				if again {
					// Another admin was first: sign again on top of it.
					if contested = true; try == 1 {
						soon := time.AfterFunc(contestedWithin, stop)
						defer soon.Stop()
					}
					continue
				}
				if ctx.Err() != nil && whole.Err() == nil && !errors.Is(err, ErrUnsure) {
					return out, late(c)
				}
				if errors.As(said, &ref) && ref.Conflict() {
					return out, contestedError{fmt.Errorf(anotherWords, m.relayAt(c.Addr, c.Pin).Where())}
				}
				return out, err
			}
		}
		// It stands: what is left to do has the time it takes.
		defer m.relaysGone(before, t.after)
		return m.tookOff(whole, c, sr, push.Vouch, t), nil
	}
}

// ErrHubDead says that a server to remove runs a hub that gave no yes to
// that, as it is dead: nobody has to work against its user for that.
var ErrHubDead = errors.New("a hub that gave no yes")

// ErrContested says that others signed changes of the network faster than
// this kakel could, or that a hub holds changes it doesn't: somebody may be
// working against its user.
var ErrContested = errors.New("others changed the network first")

// contestedError is ErrContested in the words of an error.
type contestedError struct{ error }

func (e contestedError) Is(target error) bool { return target == ErrContested }

// hubDevice is the ID of the kakel that runs the hub rl, "" for none.
func hubDevice(rl network.Relay) string {
	if rl.Hub == nil {
		return ""
	}
	return rl.Hub.Device
}

// hubDeadError is ErrHubDead of the hub hub.
type hubDeadError struct{ hub network.Relay }

func (e *hubDeadError) Error() string {
	return "a hub goes with it, " + e.hub.Where() + ", which doesn't answer, so it can't say yes to that itself. The recovery sheet takes it off"
}

func (e *hubDeadError) Is(target error) bool { return target == ErrHubDead }

// removing is a removal under way.
type removing struct {
	req RemoveRequest
	// before is the version it goes on from, and after the one it signed.
	before, after *network.Roster
	// gone are the lines of those that go, req.Device's first, and back of
	// those put back. phones are the phones that go, and rekeyed those given
	// new keys.
	gone, back      []network.Device
	phones, rekeyed []string
	// run are the versions this one follows and this kakel may not hold yet:
	// it takes them with it, in one step.
	run []network.SignedRoster
	// leaves has the new code left to show (NewCode).
	leaves bool
	// key is the new data key, fresh the new recovery code, when the code
	// signed, and old the data keys this kakel had before, then too.
	key   network.DataKey
	fresh network.RecoveryCode
	old   network.Keyring
	// secrets are the secrets keys up to now that the code, or a vault key,
	// opened, and secretsAbove the highest number seen of one.
	secrets      network.SecretsRing
	secretsAbove uint64
	// named are those that the sheet's list says may open the secrets, and agrees
	// says that the version counts here once it is signed (secretstrust.go).
	named  []network.SecretsReader
	agrees bool
	// since is the revision the relay's records were read up to before.
	since    uint64
	problems []string
}

func (t *removing) problem(format string, args ...any) {
	t.problems = append(t.problems, fmt.Sprintf(format, args...))
}

// takeOff takes the computers of t off next, with the hubs they run, the
// relays asked for and their admin keys, gives phones their new keys, and
// notes in t whom it took off. pub is the admin key that signs.
func (m *Member) takeOff(next *network.Roster, t *removing, pub ed25519.PublicKey) error {
	gone, ok := next.Drop(t.req.Device)
	if !ok {
		return ErrNotListed
	}
	t.gone = []network.Device{gone}
	for _, id := range t.req.Also {
		if d, ok := next.Drop(id); ok {
			t.gone = append(t.gone, d)
		}
	}
	// The hub one runs goes with it: without this, a kakel removed would
	// go on as the network's hub.
	dropRelays(next, func(x network.Relay) bool {
		return x.Hub != nil && slices.ContainsFunc(t.gone, func(d network.Device) bool { return d.ID == x.Hub.Device }) ||
			x.Hub == nil && slices.Contains(t.req.Relays, x.Address)
	})
	if len(next.Relays) == 0 {
		return ErrIsHub
	}
	m.tidyAdmins(next, pub)
	if err := giveKeys(next, t); err != nil {
		return err
	}
	if next.AdminDevices() == 0 {
		return ErrLastAdmin
	}
	t.agrees = m.secretsGone(next, Unlocked{Admin: t.req.Admin, Vault: t.req.Vault, Old: t.req.OldVaults}) == secretsAgreed
	return nil
}

// signOff signs next, the removal t, with signer, in a new epoch with a new
// data key, and with the recovery code replaced when that signs: the kakel
// it was typed on has seen it. The keys and the code are kept before
// anybody is given the version, which follows the one numbered base.
func (m *Member) signOff(next network.Roster, signer ed25519.PrivateKey, base uint64, t *removing) (network.SignedRoster, relay.RosterPush, error) {
	var none relay.RosterPush
	byCode := t.req.Code != nil
	var err error
	if byCode {
		if t.fresh, err = network.NewRecoveryCode(); err != nil {
			return network.SignedRoster{}, none, err
		}
		next.RecoveryKey = t.fresh.AdminKey().Public().(ed25519.PublicKey)
		next.RecoveryBoxKey = t.fresh.BoxKey().PublicKey().Bytes()
		if next.Secrets != nil {
			// In the same version, so there is never a code that opens nothing.
			// For those that the list named, and nobody else.
			if err := (secretsTrust{}).makeKey(&next, keyMade{readers: next.SecretsReaders(), named: t.named, before: t.secrets, above: t.secretsAbove}); err != nil {
				return network.SignedRoster{}, none, err
			}
			_, t.agrees = next.Secrets.Reader(m.Info.Device)
		}
	}
	if t.key, err = network.NewEpoch(&next); err != nil {
		return network.SignedRoster{}, none, err
	}
	sr, after, err := network.Sign(next, signer)
	if err != nil {
		return sr, none, err
	}
	m.keepRemovedHubs(t.before, after)
	if t.after = after; t.agrees {
		switch err := m.agree(after); {
		case err == nil:
		case byCode:
			// The sheet always works. At worst its user is asked once more.
			log.Printf("network: %v", err)
		default:
			return sr, none, err
		}
	}
	push := relay.RosterPush{Base: base, Rosters: []network.SignedRoster{sr}}
	if byCode {
		vouch, err := t.fresh.Vouch(after)
		if err != nil {
			return sr, none, err
		}
		push.Vouch = &network.RecoveryVouch{Version: after.Version, Sig: vouch}
	}
	wrapped, err := network.WrapForAll(after, t.key)
	if err != nil {
		return sr, none, err
	}
	// Kept before the push, with the new code: a kakel that stops,
	// or loses the relay's answer, after the relay took the roster
	// still has the new key to hand on and the code to show
	// (finishRotation).
	rot := rotation{Roster: sr, Keys: relay.KeysOf(after.Epoch, wrapped)}
	if byCode {
		rot.Code = t.fresh.String()
		m.usedCode(after)
	}
	if m.Told().Recovering {
		rot.Run, rot.Vouch = t.run, push.Vouch
	}
	if m.Info.Role == network.RoleAdmin {
		rot.Reseal = true
		for _, d := range t.gone {
			rot.Also = append(rot.Also, d.ID)
		}
	}
	return sr, push, m.saveRotation(rot)
}

// tookOff does what is left of the removal t once the relay c reaches took
// it, as the version sr: the removal stands, whatever fails now. c is nil for
// a version that stands here first, as this kakel is the hub now: each relay
// is given the rest by the next sync with it, and the new code is left to show
// (NewCode).
func (m *Member) tookOff(ctx context.Context, c *relay.NetworkClient, sr network.SignedRoster, vouch *network.RecoveryVouch, t *removing) (out Removal) {
	byCode := t.req.Code != nil
	was, kept := m.readRotation()
	if rot := was; kept {
		// Taken over below, and shown by the caller: not again when the
		// rotation is finished.
		rot.Shown, rot.Reseal, rot.Removed, rot.Also = rot.Shown || c != nil && !t.leaves, false, "", nil
		_ = m.saveRotation(rot)
	}
	out.Gone, out.Back, out.Code = t.gone, t.back, t.fresh
	if len(t.gone) > 0 {
		out.Device = t.gone[0]
	}
	// The other relays take the roster, the new data key and the records
	// sealed again too, as it returns.
	defer func() {
		out.Problems = t.problems
		if c != nil {
			m.spread(ctx, c.Addr, false)
			out.Problems = append(out.Problems, m.leftBehind(ctx, c.Addr, sr)...)
		}
	}()
	if _, err := m.Store.PutRun(append(slices.Clone(t.run), sr), nil); err != nil {
		t.problem("The hub took the new roster, but this kakel couldn't keep it: %v.", err)
		if kept && m.Told().Recovering {
			// It is tried again, and then all of it is to do still.
			_ = m.saveRotation(was)
		}
		return out
	}
	if vouch != nil {
		if err := m.Store.PutVouch(vouch.Version, vouch.Sig); err != nil {
			t.problem("Couldn't keep the new recovery code's vouch: %v.", err)
		}
	}
	if c == nil {
		m.settleRotation()
	} else if !m.finishRotation(ctx, c) {
		t.problem("The hub took the new roster, but not the new data key yet: kakel sends it again on the next refresh.")
	}
	if m.Info.Role != network.RoleAdmin {
		// Only a laptop or desktop takes records over and seals
		// another's again; what this kakel can't stays as it was
		// sealed, for a laptop or desktop to do after recovering.
		t.problem("The records stay sealed as they were: only a laptop or desktop seals them again.")
		return out
	}
	if byCode && c != nil {
		// Nothing was synced before it was signed, as that may never end:
		// what the others wrote is fetched now, to seal it again.
		if _, _, err := m.Sync(ctx, c, 0); err != nil {
			log.Printf("network: fetch the records before they are sealed again: %v", err)
		}
	}
	// What they pushed while this kakel signed the roster, before the
	// relay refused them: taken over too, not lost.
	if c != nil {
		for _, d := range t.gone {
			m.catchUp(ctx, c, t.before, d.ID, t.since)
		}
	}
	ring, err := m.Store.Keyring(m.keys().Box)
	if err != nil {
		t.problem("Couldn't read the data keys: %v.", err)
		return out
	}
	for epoch, k := range t.old {
		if _, ok := ring[epoch]; !ok {
			ring[epoch] = k
		}
	}
	ring[t.after.Epoch] = t.key
	for i, d := range t.gone {
		missing, err := m.takeOver(t.before, t.after, d.ID, ring, t.key, m.Info.Device, m.keys().Device)
		if i == 0 {
			out.Missing = missing
		}
		if err != nil {
			t.problem("Couldn't take over the records %s wrote: %v.", m.called()(d.ID), err)
		}
	}
	t.problems = append(t.problems, m.resealAll(t.after, ring, t.key, m.Info.Device, m.keys().Device)...)
	bodies := m.Phones()
	for _, id := range t.rekeyed {
		name := bodies[id].Name
		if name == "" {
			name = "phone " + network.IDPrefix(id)
		}
		p, _ := t.after.Phone(id)
		if err := m.writePhone(id, name, p.WireGuard, t.after.PhoneNames, nil); err != nil {
			t.problem("%s has its new key, but its record doesn't say this kakel keeps it yet: %v.", name, err)
		}
	}
	if c == nil {
		return out
	}
	if _, rep, err := m.Sync(ctx, c, 0); err != nil {
		t.problem("Couldn't send the records sealed again yet; they go on the next sync: %v.", err)
	} else {
		t.problems = append(t.problems, rep.Problems...)
	}
	return out
}

// relaysGone takes the relays of was that now hasn't off those that carry new
// phone addresses, and forgets a move of a hub that can't be made any more.
func (m *Member) relaysGone(was, now *network.Roster) {
	for _, rl := range was.Relays {
		if now.RelayByPin(rl.Pin) != nil {
			continue
		}
		var key []byte
		if rl.WireGuard != nil {
			key = rl.WireGuard.Key
		}
		if slices.ContainsFunc(now.Relays, func(x network.Relay) bool { return x.WireGuard != nil && bytes.Equal(x.WireGuard.Key, key) }) {
			key = nil
		}
		if err := m.phoneRelayGone(key, rl.Address); err != nil {
			log.Printf("network: take the hub at %s off those that carry new phone addresses: %v", rl.Where(), err)
		}
	}
	m.dropDeadMove()
}

// anotherWords is why the hub or relay at %s takes no removal signed with an
// admin key, and what does.
const anotherWords = "the hub at %s was given other changes of the network before this one, " +
	"so an admin key doesn't remove the computer now. The recovery sheet does"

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
		c := m.clientAs(rl, m.keys().Device)
		each, cancel := context.WithTimeout(ctx, answerWithin)
		p, err := c.Rosters(each, 0)
		cancel()
		c.Close()
		// One that doesn't answer, or is only behind, is given it by the
		// next sync.
		if err == nil && len(p.Rosters) > 0 && !has(p.Rosters, sr) && !has(held, p.Rosters[len(p.Rosters)-1]) {
			out = append(out, fmt.Sprintf("The hub at %s holds another change of the network, which this kakel didn't take, so it still lets the removed kakel in. "+
				"Take that hub off the network, or use the recovery sheet, which settles it there too.", rl.Where()))
		}
	}
	return out
}

// tidyAdmins ties signer, the admin key signing next, to this kakel in next
// when the roster tied it to no device. Other admin keys tied to no device
// stay: a network made before keys were tied has only such keys, and each is
// known by the kakel it was made on. Only the recovery sheet takes one off.
func (m *Member) tidyAdmins(next *network.Roster, signer ed25519.PublicKey) {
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
	ring, err := m.Store.Keyring(m.keys().Box)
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
	// Also are those it takes out beside Removed, or all of them with Reseal,
	// which says the same of the records when nobody may go.
	Also   []string `json:"also,omitempty"`
	Reseal bool     `json:"reseal,omitempty"`
	// Done are the addresses of the relays that took Keys, or were past
	// their epoch: the rotation goes once every relay in the roster is.
	Done []string `json:"done,omitempty"`
	// Run and Vouch are, in a recovery, the versions before Roster that aren't
	// held, and the new code's vouch, to go on with after a crash.
	Run   []network.SignedRoster `json:"run,omitempty"`
	Vouch *network.RecoveryVouch `json:"vouch,omitempty"`
	// Given are, in a recovery, the pins of the hubs and relays that were given
	// Roster, or were about to be: none when that isn't known.
	Given [][]byte `json:"given,omitempty"`
}

func (m *Member) saveRotation(r rotation) error {
	b, err := json.Marshal(r)
	if err != nil {
		return err
	}
	// In its place in one step: it may be all there is of a new recovery code
	// that a hub took, and the disk may be full.
	_, err = keyseal.Replace(filepath.Join(m.Dir, rotationFile), rotationID(m.Info.Network), b)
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
	_, err := keyseal.Replace(filepath.Join(m.Dir, codeFile), codeID(m.Info.Network), []byte(code))
	return err
}

// NewCode is a recovery code to show: the first, of a network made here
// that nobody said is on paper yet, or one a removal with the code
// made, whose push lost the relay's answer, and that the relay was
// found to hold later. It is kept, and handed out again after a
// restart, until the user saved it (ForgetNewCode): the old code no
// longer works, so this one must not be lost unseen. One that the roster
// held no longer names is not handed out: a newer code replaced it, and
// showing it would put a sheet that works no more in place of the one
// that does. The file is left alone, for keepCode may have just put that
// newer code in it, and the next keepCode or ForgetNewCode replaces it.
func (m *Member) NewCode() (network.RecoveryCode, bool) {
	raw, _, err := keyseal.Read(filepath.Join(m.Dir, codeFile), codeID(m.Told().Network))
	if err != nil {
		return network.RecoveryCode{}, false
	}
	code, err := network.ParseRecoveryCode(string(raw))
	if err != nil {
		return code, false
	}
	if r, err := m.Roster(); err == nil && !r.IsRecoveryKey(code.AdminKey().Public().(ed25519.PublicKey)) {
		return network.RecoveryCode{}, false
	}
	return code, true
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
		_ = m.Store.PutWrappedKey(r, w, m.keys().Box)
	}
	if (rot.Removed != "" || rot.Reseal) && m.Info.Role == network.RoleAdmin {
		// Remove lost the relay's answer before it took over the
		// removed kakel's records: done now. The next sync sends them.
		if before, err := m.versionBefore(v); err == nil {
			if ring, err := m.Store.Keyring(m.keys().Box); err == nil {
				if key, ok := ring[r.Epoch]; ok {
					for _, id := range append([]string{rot.Removed}, rot.Also...) {
						if id == "" {
							continue
						}
						_, _ = m.takeOver(before, r, id, ring, key, m.Info.Device, m.keys().Device)
					}
					_ = m.resealAll(r, ring, key, m.Info.Device, m.keys().Device)
					rot.Removed, rot.Reseal, rot.Also = "", false, nil
					_ = m.saveRotation(rot)
				}
			}
		}
	}
	return rot, true
}

// versionBefore is the version held before v.
func (m *Member) versionBefore(v uint64) (*network.Roster, error) {
	_, rs, err := m.chain()
	if err != nil {
		return nil, err
	}
	if i := slices.IndexFunc(rs, func(r *network.Roster) bool { return r.Version+1 == v }); i >= 0 {
		return rs[i], nil
	}
	return nil, network.ErrNoRoster
}

// Removed reports whether the roster held no longer lists this kakel,
// once it was in: an admin kakel took it out.
func (m *Member) Removed() bool {
	if !m.Joined() {
		return false
	}
	// Another kakel on the folder may have moved to new keys: the roster takes
	// the old ID out then, and names this computer by the new one (takeKeys).
	m.readOthers()
	r, err := m.Roster()
	return err == nil && m.outOf(r)
}

// outOf reports whether r doesn't list this kakel, also as member.json names
// it now. Another kakel on the folder that replaces the keys writes the new
// ID there first and lets the next keys go after (swapKeys): one that read
// member.json just before, and looked for the next keys just after, would see
// neither, take itself for removed, and delete the folder both use.
func (m *Member) outOf(r *network.Roster) bool {
	if m.listedIn(r) {
		return false
	}
	m.readOthers()
	return !m.listedIn(r)
}

// listedIn reports whether r lists this kakel.
func (m *Member) listedIn(r *network.Roster) bool {
	if _, in := r.Device(m.Info.Device); in {
		return true
	}
	// Mid key replacement the roster names this kakel's next keys, not
	// the ones in use: it is still in.
	if next, ok := m.readNextKeys(); ok {
		if _, in := r.Device(next.Line(m.Info.Role).ID); in {
			return true
		}
	}
	return false
}

// leftByCode reports whether one of proof says that the recovery sheet settled
// the network without this kakel, where that doesn't follow what it holds: it
// was let in meanwhile, and the version that did is dropped. The newest roster
// held names the key that signed it, so it is the user's word, and no replaced
// code's.
func (m *Member) leftByCode(proof []network.SignedRoster) bool {
	now, err := m.Roster()
	if err != nil || !m.Joined() {
		return false
	}
	return slices.ContainsFunc(proof, func(sr network.SignedRoster) bool {
		r, err := openSigned(sr)
		return err == nil && r.Network == now.Network && now.IsRecoveryKey(sr.Signer) && m.outOf(r)
	})
}

// TakeRemoval takes the roster versions the relay sends with its last
// event to a kakel it removed (relay.EventRemoved), each checked along
// the chain held, and reports whether they take this kakel out. The
// relay cannot make one up: only a version an admin signed counts.
func (m *Member) TakeRemoval(ctx context.Context, proof []network.SignedRoster) (bool, error) {
	// The hub tells a kakel still on the old keys that they are out, where
	// another kakel on the folder replaced them: this one takes them on first,
	// and is in.
	m.readOthers()
	// Only a relay of the roster brings it.
	if m.leftByCode(proof) {
		return true, nil
	}
	if _, err := m.takeRun(ctx, proof, m.knownPin(), false); err != nil {
		return m.Removed(), fmt.Errorf("the hub's word that this kakel was removed doesn't check: %w", err)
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
	ring, err := m.Store.Keyring(m.keys().Box)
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
		if err := m.Store.PutWrappedKey(er, w, m.keys().Box); err != nil {
			errs = append(errs, fmt.Errorf("the data key of epoch %d on the hub doesn't open: %w", k.Epoch, err))
		}
	}
	return errors.Join(errs...)
}
