package netmember

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"fmt"
	"log"
	"maps"
	"slices"
	"time"

	"github.com/marrasen/kakel/network"
)

// Who may open the synced secrets (review/network-from-nothing-plan.md, "Who
// can open them"; network/secrets.go has the rules). Nothing in the app turns
// syncing on yet. This is what the records of the secrets (#473) and the pages
// (#474) call:
//
//   - A laptop or desktop has a vault key: a secrets.VaultKey item in its own
//     secrets store, named in Info.VaultItem. A join makes one (JoinRequest),
//     and one that joined before makes it as its user turns syncing on
//     (SetVaultItem). Who opens the store reads it and the admin key, and hands
//     both over as Unlocked.
//   - SecretsNow says, also while the store is locked, whether syncing is on,
//     and who is let in. A page is made of one SecretsStand, and hands that same
//     one in with what its user clicks (TurnOnSecrets, AskSecrets, AgreeSecrets):
//     a yes is for what was on the screen. Where that isn't so any more nothing
//     is done (ErrSecretsLook): the page shows what there is now, and asks anew.
//     So never hand in a fresh SecretsNow() in place of the one shown.
//   - TurnOnSecrets starts it. On a second computer it fails with ErrSecretsOn:
//     that one asks (AskSecrets), shows the four words, and one that is let in
//     lists the question (SecretsAsks), shows the same words, and says yes
//     (GiveSecrets), with the very Vault of the SecretsAsk whose words were
//     shown. Who joins now is let in as it is approved (ApproveWithSecrets).
//   - TurnOffSecrets takes this computer out.
//   - MendSecrets makes the new key that is due. Call it at each unlock, after
//     each sync while the store is open, and before anything is sealed. It
//     costs nothing when none is.
//   - SecretsKeys gives the keys: seal with the first one only while it returns
//     no error, and open with any of them. SettleSecrets (secretrecords.go)
//     seals a record sealed with an older key again with the newest.
//   - ErrSecretsNew, from that or from MendSecrets, says that this computer can't
//     tell whether its user agreed to the key there is. That may be a thief's
//     work, and may be the user's own: the page must not say that it is the one
//     or the other. Name who may open them now, with a way to remove each, and
//     AgreeSecrets for a yes (secretstrust.go). To ask (AskSecrets) is such a yes
//     too, so that page names them as well.
//   - ErrSecretsClosed says that the key doesn't open here: TurnOnSecrets makes
//     another where that is the way on, and else this computer asks again.
//   - Remove, ReplaceKeysWith, UseSheet and Rescue.Sign do their part of it by
//     themselves, given the vault key. On a server the sheet ends syncing, once
//     its user said so (ErrSecretsServer, SheetUse.EndSecrets). Where the sheet
//     would leave nobody let in, it says so first (ErrSecretsNobody).
//
// Each of these is one version of the roster, which has the wrapped keys in it.
// So there is no half-done change to keep: one that was cut short is in the
// network, or it isn't, and the same call again goes on from there.

// Errors about the synced secrets, for the user.
var (
	// ErrSecretsOff says that nobody syncs any.
	ErrSecretsOff = errors.New("passwords, notes and SSH keys aren't synced in this network")
	// ErrSecretsOn says that syncing was turned on before, on another computer:
	// this one has to ask to be let in.
	ErrSecretsOn = errors.New("your other computers sync their passwords, notes and SSH keys already: ask one of them to let this one in")
	// ErrNotReader says that this computer isn't let in.
	ErrNotReader = errors.New("this computer isn't let in to the synced passwords, notes and SSH keys yet")
	// ErrSecretsClosed says that this computer is let in, and that the key put
	// there for it doesn't open: it asks again.
	ErrSecretsClosed = errors.New("the key to the synced passwords, notes and SSH keys doesn't open on this computer: " +
		"turn syncing on again here, or have another computer let it in again")
	// ErrSecretsNew says that this computer is let in, and can't tell whether its
	// user agreed to the key there is: somebody started the synced secrets anew,
	// the user or a thief, or what this computer kept of it is gone. Nothing is
	// sealed with it (secretstrust.go), until its user says yes (AgreeSecrets).
	ErrSecretsNew = errors.New("this computer can't tell whether you agreed to how your passwords, notes and SSH keys are synced now, so it syncs none. " +
		"That happens when syncing was stopped and started again, when stopping it here wasn't finished, and when kakel's folder here was put back from an older copy. " +
		"Look at which computers may open them. If you know them all, say yes here. If not, first remove those that you don't know")
	// ErrSecretsDue says that a new key has to be made before anything is sealed
	// (MendSecrets): somebody who could open them left, or an older kakel made a
	// new recovery sheet, which can't open them yet.
	ErrSecretsDue = errors.New("the synced passwords, notes and SSH keys need a new key first, as a computer stopped syncing them or a new recovery sheet was made. " +
		"kakel makes it on the next of your computers that syncs them and has its secrets unlocked")
	// ErrSecretsLook says that who may open the secrets, or whose they are, isn't
	// as the user was shown when they said yes: nothing was done.
	ErrSecretsLook = errors.New("who may open your synced passwords, notes and SSH keys changed while you were looking, so nothing was done. Look again at who may open them now")
	// ErrSecretsNobody says that nobody who may open the secrets stays in the list
	// that the sheet is to sign, and that this computer's vault key, to let it in,
	// wasn't given. SheetUse.Nobody goes on all the same.
	ErrSecretsNobody = errors.New("none of the computers that stay could open your synced passwords, notes and SSH keys after this: " +
		"unlock the secrets on this computer, so that it can, or go on without them")
	// ErrSecretsServer says that the recovery sheet can't be used on a server
	// now, as it would have to open the secrets there. EndSecrets goes on all the
	// same, and syncing ends.
	ErrSecretsServer = errors.New("this network has synced passwords, notes and SSH keys, and a server may not open them. " +
		"Use the recovery sheet on a laptop or desktop, or go on without them here")
	// ErrNoVaultKey says that a kakel that joins brought no vault key.
	ErrNoVaultKey = errors.New("that computer's kakel is older and can't sync passwords, notes and SSH keys yet: update it, and it asks itself")

	errSecretsRole  = errors.New("only a laptop or desktop syncs passwords, notes and SSH keys")
	errOtherAdmin   = errors.New("the network has another admin key for this computer than your secrets do: remove it on another computer, and invite it again")
	errNoVaultGiven = errors.New("this computer's vault key is needed for that: unlock the secrets first")
)

// Unlocked is what an open secrets store gives: this kakel's admin key and its
// vault key. Old are vault keys it had before (Info.OldVaultItems), which may
// open earlier secrets keys.
type Unlocked struct {
	Admin ed25519.PrivateKey
	Vault *ecdh.PrivateKey
	Old   []*ecdh.PrivateKey
}

// vaults are the vault keys of u, the newest first.
func (u Unlocked) vaults() []*ecdh.PrivateKey {
	if u.Vault == nil {
		return u.Old
	}
	return append([]*ecdh.PrivateKey{u.Vault}, u.Old...)
}

// SecretsStand is how it stands with the synced secrets.
type SecretsStand struct {
	// On says that somebody syncs them.
	On bool
	// Here says that this kakel is let in, and Readers are all that are, by
	// their device IDs.
	Here    bool
	Readers []string
	// Unagreed says that it is let in, and that this kakel can't tell that its
	// user agreed to the key there is. Once the store is open, MendSecrets or
	// SecretsKeys says what it is.
	Unagreed bool
	// Due says that a new key is due: the next one let in that is unlocked makes
	// it (MendSecrets).
	Due bool
	// Orphaned says that they are sealed, and that nobody who could open them is
	// left but whoever has the recovery sheet.
	Orphaned bool

	// top is the version that this was made of, for asShown.
	top *network.Roster
}

// SecretsNow says how it stands, with the store locked too.
func (m *Member) SecretsNow() SecretsStand {
	var out SecretsStand
	r, err := m.Roster()
	if err != nil {
		return out
	}
	if out.top = r; r.Secrets == nil {
		return out
	}
	for _, rd := range r.SecretsReaders() {
		out.Readers = append(out.Readers, rd.Device)
	}
	out.Here = slices.Contains(out.Readers, m.Info.Device)
	out.On, out.Orphaned = len(out.Readers) > 0, len(out.Readers) == 0
	out.Due = out.On && r.SecretsDue()
	if out.Here {
		t, err := m.trusts()
		out.Unagreed = err != nil || !t.ok
	}
	return out
}

// SetVaultItem notes the secrets store's item that holds this kakel's vault
// key. Call it before the key is used.
func (m *Member) SetVaultItem(item string) error {
	m.Change(func(i *Info) {
		if i.VaultItem != "" && i.VaultItem != item {
			i.OldVaultItems = append(slices.Clone(i.OldVaultItems), i.VaultItem)
		}
		i.VaultItem = item
	})
	return m.Save()
}

// SecretsKeys are the secrets keys that u opens, the one there is now first. What
// is sealed, is sealed with the first, and only when the error is nil: else the
// ring has the earlier ones, to open with.
func (m *Member) SecretsKeys(u Unlocked) (network.SecretsRing, error) {
	r, err := m.Roster()
	if err != nil {
		return nil, err
	}
	t, err := m.trusts()
	if err != nil {
		return nil, err
	}
	reads := m.readsIn(r)
	if reads && !t.ok && t.last == nil {
		// Nobody agreed to anything here, so none of it counts.
		t.sound = nil
	}
	ring := network.SecretsKeysOf(t.sound, u.vaults()...)
	switch {
	case r.Secrets == nil:
		return ring, ErrSecretsOff
	case !reads:
		return ring, ErrNotReader
	case u.Vault == nil:
		return ring, errNoVaultGiven
	case !t.ok:
		return ring, ErrSecretsNew
	}
	key, err := network.SecretsKeyOf(r, u.Vault)
	if err != nil {
		return ring, ErrSecretsClosed
	}
	// An earlier one may have a higher number.
	now := network.NumberedKey{Epoch: r.Secrets.Epoch, Key: key}
	ring = append(network.SecretsRing{now}, slices.DeleteFunc(ring, func(k network.NumberedKey) bool { return k == now })...)
	if r.SecretsDue() {
		return ring, ErrSecretsDue
	}
	return ring, nil
}

// readsIn reports whether this kakel is let in in r.
func (m *Member) readsIn(r *network.Roster) bool {
	return slices.ContainsFunc(r.SecretsReaders(), func(rd network.SecretsReader) bool { return rd.Device == m.Info.Device })
}

// secretsStep checks what each change takes.
func (m *Member) secretsStep(u Unlocked) error {
	switch {
	case !m.Joined():
		return errors.New("this kakel is not in the network yet")
	case m.Info.Role != network.RoleAdmin:
		return errSecretsRole
	case len(u.Admin) != ed25519.PrivateKeySize:
		return ErrNoSigner
	case u.Vault == nil:
		return errNoVaultGiven
	}
	return nil
}

// secretsDid says what an edit of changeSecrets did.
type secretsDid int

const (
	// secretsSame is nothing.
	secretsSame secretsDid = iota
	// secretsWent is a change that goes on from what counts here, or takes this
	// computer out.
	secretsWent
	// secretsAgreed is one that this computer's user agreed to: the version made of
	// it counts from then on.
	secretsAgreed
	// secretsLeft is one that takes this computer out, so it agrees to nothing more.
	secretsLeft
)

// changeSecrets is changeRoster for a change of who opens the secrets.
func (m *Member) changeSecrets(ctx context.Context, u Unlocked, edit func(next *network.Roster) (secretsDid, error)) (bool, error) {
	if err := m.secretsStep(u); err != nil {
		return false, err
	}
	var did secretsDid
	var yeses secretsYeses
	after, err := m.changeRosterSaying(ctx, u.Admin, nil, func(next *network.Roster) (changed bool, err error) {
		// A vault key is good only beside its computer's admin key.
		m.tidyAdmins(next, u.Admin.Public().(ed25519.PublicKey))
		did, err = edit(next)
		return did != secretsSame, err
	}, func(after *network.Roster) error {
		switch did {
		case secretsAgreed:
			return m.agree(after)
		case secretsLeft:
			// Before the hub is asked: it may take it, and its answer be lost.
			was, err := m.disagree()
			if len(was) > 0 {
				yeses = was
			}
			return err
		}
		return nil
	})
	if err != nil && len(yeses) > 0 && !MayStand(err) {
		if err := m.agreeAgain(yeses); err != nil {
			log.Printf("network: syncing the passwords, notes and SSH keys goes on here, and this computer asks its user about it first: %v", err)
		}
	}
	return after != nil && err == nil, err
}

// VaultKeyOf is the public half of u's vault key, signed as this kakel's own,
// with its admin key.
func (m *Member) VaultKeyOf(u Unlocked) (network.VaultKey, error) {
	switch {
	case len(u.Admin) != ed25519.PrivateKeySize:
		return network.VaultKey{}, ErrNoSigner
	case u.Vault == nil:
		return network.VaultKey{}, errNoVaultGiven
	}
	return network.SignVaultKey(m.Info.Network, u.Vault.PublicKey(), u.Admin.Public().(ed25519.PublicKey), m.keys().Device)
}

// TurnOnSecrets lets this computer in as the first, with a new secrets key. Of
// two that do it at once one is first, and the other is told ErrSecretsOn, as is
// any later one: it asks then (AskSecrets). Where syncing was on before, the
// keys that this computer can open from then go along, and where nobody is left
// who can open them, those before stay for the recovery sheet alone. Called
// again it does nothing, where the key opens.
//
// Where it doesn't, it makes a new one, when that is the way on: somebody wrote a
// junk key for this computer, or this is the only one let in, and its store was
// put back as it was. What the old key sealed is sealed again by whoever has it.
//
// shown is what the user was shown as they said yes to it (SecretsNow): where others
// could open the secrets then, and they are gone, it is ErrSecretsLook.
func (m *Member) TurnOnSecrets(ctx context.Context, u Unlocked, shown SecretsStand) error {
	_, err := m.changeSecrets(ctx, u, func(next *network.Roster) (secretsDid, error) {
		t, err := m.trusts()
		if err != nil {
			return secretsSame, err
		}
		if m.readsIn(next) {
			if _, err := network.SecretsKeyOf(next, u.Vault); !t.ok {
				return secretsSame, ErrSecretsNew
			} else if err == nil {
				return secretsSame, nil
			}
			if !m.opensItself(next, u) && len(next.SecretsReaders()) > 1 {
				return secretsSame, ErrSecretsClosed
			}
			return secretsWent, m.renewSecrets(next, u, t, nil)
		}
		if len(next.SecretsReaders()) > 0 {
			return secretsSame, ErrSecretsOn
		}
		if shown.top == nil || len(readersBut(shown.top.SecretsReaders(), m.Info.Device)) > 0 {
			return secretsSame, ErrSecretsLook
		}
		vk, err := m.VaultKeyOf(u)
		if err != nil {
			return secretsSame, err
		}
		_, rs, err := m.chain()
		if err != nil {
			return secretsSame, err
		}
		// This one alone, as that is what its user was asked.
		me := []network.SecretsReader{{Device: m.Info.Device, Vault: vk}}
		if err := t.makeKey(next, keyMade{readers: me, named: me, before: network.SecretsKeysOf(t.sound, u.vaults()...),
			above: network.SecretsAbove(next.Secrets, rs)}); err != nil {
			return secretsSame, err
		}
		if len(next.Secrets.Readers) == 0 {
			return secretsSame, errOtherAdmin
		}
		return secretsAgreed, nil
	})
	return err
}

// TurnOffSecrets takes this computer out: its items stay its own. The others
// need a new key then, which the next one of them that is unlocked makes: this
// one would know it. The last one out turns syncing off for the network. The yes of
// its user ends before the hub is asked, and is back only where nothing changed for
// certain.
func (m *Member) TurnOffSecrets(ctx context.Context, u Unlocked) error {
	_, err := m.changeSecrets(ctx, u, func(next *network.Roster) (secretsDid, error) {
		if _, in := next.Secrets.Reader(m.Info.Device); !in {
			return secretsSame, nil
		}
		if !m.readsIn(next) {
			return secretsSame, errOtherAdmin
		}
		if len(next.SecretsReaders()) == 1 {
			next.Secrets = nil
		} else {
			next.DropSecretsReaders(m.Info.Device)
		}
		return secretsLeft, nil
	})
	if err != nil {
		return err
	}
	// Also where it was out already, as after a try that was cut short.
	_, err = m.disagree()
	return err
}

// MendSecrets makes the new key that is due, when this kakel is let in, and one
// in place of a key that somebody started anew with, once they are gone. It
// reports whether it did. Of several that do it at once one is first, and the
// others find it made.
func (m *Member) MendSecrets(ctx context.Context, u Unlocked) (bool, error) {
	r, err := m.Roster()
	if err != nil {
		return false, err
	}
	m.settleAsk(r, u.Vault)
	// due reports whether there is something to make for r, the newest version.
	due := func(r *network.Roster) (bool, error) {
		if !m.readsIn(r) {
			return false, nil
		}
		t, err := m.trusts()
		if err != nil {
			return false, err
		}
		if t.ok {
			return r.SecretsDue(), nil
		}
		if !t.mends(m.Info.Device, r.SecretsReaders(), network.SecretsKeysOf(t.sound, u.vaults()...)) {
			return false, ErrSecretsNew
		}
		return true, nil
	}
	if is, err := due(r); !is || err != nil {
		return false, err
	}
	did, err := m.changeSecrets(ctx, u, func(next *network.Roster) (secretsDid, error) {
		if is, err := due(next); !is || err != nil {
			return secretsSame, err
		}
		return m.newSecrets(next, u)
	})
	if did {
		log.Printf("network: the synced secrets have a new key, as a computer left them, or a new recovery sheet was made")
	}
	return did, err
}

// newSecrets gives next, which follows the newest version, a new secrets key for
// those that are let in now, and for its recovery code. u's vault key has to open
// the one before, or that has to be no fault of this computer's: then the next
// key is made without it. Where the version it follows doesn't count here, the new
// one does once it is agreed to: it is for this computer, and those let in before.
func (m *Member) newSecrets(next *network.Roster, u Unlocked) (secretsDid, error) {
	if u.Vault == nil {
		return secretsSame, errNoVaultGiven
	}
	t, err := m.trusts()
	if err != nil {
		return secretsSame, err
	}
	did := secretsWent
	if !t.ok {
		if !t.mends(m.Info.Device, next.SecretsReaders(), network.SecretsKeysOf(t.sound, u.vaults()...)) {
			return secretsSame, ErrSecretsNew
		}
		did = secretsAgreed
	} else if _, err := network.SecretsKeyOf(next, u.Vault); err != nil {
		if !m.opensItself(next, u) {
			return secretsSame, ErrSecretsClosed
		}
		log.Printf("network: the key to the synced secrets that another computer made doesn't open here, so the next one is made without it")
	}
	return did, m.renewSecrets(next, u, t, nil)
}

// opensItself reports whether the line of this kakel in next is for the vault key
// it has: when that doesn't open the secrets key, whoever made it wrote junk.
func (m *Member) opensItself(next *network.Roster, u Unlocked) bool {
	rd, in := next.Secrets.Reader(m.Info.Device)
	return in && u.Vault != nil && bytes.Equal(rd.Vault.Key, u.Vault.PublicKey().Bytes())
}

// renewSecrets makes a new key for those let in in next, with all that this kakel
// opens of what counts. named are those of them that its user just said yes to,
// beside this computer itself.
func (m *Member) renewSecrets(next *network.Roster, u Unlocked, t secretsTrust, named []network.SecretsReader) error {
	readers := next.SecretsReaders()
	if i := slices.IndexFunc(readers, func(r network.SecretsReader) bool { return r.Device == m.Info.Device }); i >= 0 && len(u.Admin) > 0 {
		// Its line may have an older vault key.
		vk, err := m.VaultKeyOf(u)
		if err != nil {
			return err
		}
		readers[i].Vault = vk
		named = append(slices.Clone(named), readers[i])
	}
	_, rs, err := m.chain()
	if err != nil {
		return err
	}
	return t.makeKey(next, keyMade{readers: readers, named: named, before: network.SecretsKeysOf(t.sound, u.vaults()...),
		above: network.SecretsAbove(next.Secrets, rs)})
}

// AgreeSecrets is this computer's user's yes to the synced secrets as they are,
// after SecretsKeys said ErrSecretsNew. Ask for it with a question that names all
// that may open them (Readers of shown), as each can read what this computer seals
// from then on, and hand in that shown: where others may open them by now, or
// somebody started them anew again, it is ErrSecretsLook, and the page asks anew.
// It makes a new key for them, so whoever started the secrets anew, and isn't among
// them, can't open it. Others that can't tell either ask their user too: they can't
// know that this yes isn't a thief's.
func (m *Member) AgreeSecrets(ctx context.Context, u Unlocked, shown SecretsStand) error {
	_, err := m.changeSecrets(ctx, u, func(next *network.Roster) (secretsDid, error) {
		if !m.readsIn(next) {
			return secretsSame, ErrNotReader
		}
		t, err := m.trusts()
		if err != nil || t.ok {
			return secretsSame, err
		}
		if err := m.asShown(shown); err != nil {
			return secretsSame, err
		}
		if _, t.sound, err = m.chain(); err != nil {
			return secretsSame, err
		}
		return secretsAgreed, m.renewSecrets(next, u, t, shown.top.SecretsReaders())
	})
	return err
}

// secretsGone is the part of a removal about the secrets, once next doesn't
// list who goes: a new key when one that could open them is among those and
// this kakel can make it, and else the word that it is due. It says which.
func (m *Member) secretsGone(next *network.Roster, u Unlocked) secretsDid {
	if !next.SecretsDue() {
		return secretsSame
	}
	if u.Vault != nil && m.readsIn(next) {
		did, err := m.newSecrets(next, u)
		if err == nil {
			return did
		}
		log.Printf("network: couldn't make the new key to the synced secrets, so another computer does: %v", err)
	}
	next.DropSecretsReaders()
	return secretsWent
}

// GiveSecrets lets the laptop or desktop device open the synced secrets with
// vault, the key whose four words its user compared (SecretsAsk), or whose
// computer they let in before. Only one that is let in itself can, with its
// store open.
func (m *Member) GiveSecrets(ctx context.Context, u Unlocked, device string, vault network.VaultKey) error {
	_, err := m.changeSecrets(ctx, u, func(next *network.Roster) (secretsDid, error) {
		rd, in := next.Secrets.Reader(device)
		if in && bytes.Equal(rd.Vault.Key, vault.Key) && !slices.ContainsFunc(m.SecretsAsks(), func(a SecretsAsk) bool { return a.Device == device }) {
			return secretsSame, nil
		}
		return secretsWent, m.letIn(next, u, device, vault)
	})
	return err
}

// letIn lets device in in next.
func (m *Member) letIn(next *network.Roster, u Unlocked, device string, vault network.VaultKey) error {
	switch {
	case next.Secrets == nil:
		return ErrSecretsOff
	case !m.readsIn(next):
		return ErrNotReader
	}
	t, err := m.trusts()
	if err != nil {
		return err
	}
	if !t.ok {
		return ErrSecretsNew
	}
	if next.SecretsDue() {
		if _, err := m.newSecrets(next, u); err != nil {
			return err
		}
	}
	return t.handKey(next, u, device, vault)
}

// ApproveWithSecrets is Approve for a laptop or desktop that is let in to the
// synced secrets too, in the same step: what its user compared before they let
// it in covers its vault key. It fails before anything is signed when this
// kakel can't give them.
func (m *Member) ApproveWithSecrets(ctx context.Context, e network.Enrolment, u Unlocked) error {
	if err := m.secretsStep(u); err != nil {
		return err
	}
	if e.Vault == nil {
		return ErrNoVaultKey
	}
	if err := m.approve(ctx, e, u.Admin, func(next *network.Roster) error { return m.letIn(next, u, e.Device.ID, *e.Vault) }); err != nil {
		return err
	}
	r, err := m.Roster()
	if err != nil {
		return err
	}
	if _, in := r.Secrets.Reader(e.Device.ID); in {
		return nil
	}
	// It was in the network before, as another computer let it in meanwhile.
	return m.GiveSecrets(ctx, u, e.Device.ID, *e.Vault)
}

// knowVaultKey keeps the vault key of a computer that its user let in here, so
// that it needs no four words when it asks for the secrets later.
func (m *Member) knowVaultKey(e network.Enrolment) {
	if e.Vault == nil || e.Device.Role != network.RoleAdmin {
		return
	}
	m.Change(func(i *Info) {
		i.VaultKeys = maps.Clone(i.VaultKeys)
		if i.VaultKeys == nil {
			i.VaultKeys = map[string][]byte{}
		}
		i.VaultKeys[e.Device.ID] = slices.Clone(e.Vault.Key)
	})
	if err := m.Save(); err != nil {
		log.Printf("network: keep the vault key of the kakel let in: %v", err)
	}
}

// VaultAsk is a laptop's or desktop's question to be let in to the synced
// secrets, in its device record.
type VaultAsk struct {
	Vault network.VaultKey `json:"vault"`
	// Nonce is made for each question, so nobody can look for a key with the
	// same words before it is asked.
	Nonce []byte `json:"nonce"`
	// At is when it was asked, in Unix seconds.
	At int64 `json:"at"`
	// Closed says that it is let in, and can't open its key.
	Closed bool `json:"closed,omitzero"`
}

// words are the four words that both computers show for the question.
func (a VaultAsk) words(networkID, device string) string {
	return network.FourWords("let in to the synced secrets", []byte(networkID), []byte(device), a.Vault.Key, a.Nonce)
}

// AskSecrets has this kakel ask the others to let it in, with its vault key,
// and returns the four words to show until one of them says yes (SecretsNow).
// Asked again it is the same question, unless the key is another.
//
// By asking its user agrees to the secrets as they are, so the page that asks names
// who may open them now (Readers of shown, a SecretsNow), and hands that in: where
// it isn't so any more it is ErrSecretsLook.
func (m *Member) AskSecrets(ctx context.Context, u Unlocked, shown SecretsStand) (words string, err error) {
	if err := m.secretsStep(u); err != nil {
		return "", err
	}
	if _, err := m.Pull(ctx); err != nil {
		log.Printf("network: ask to be let in to the synced secrets, from the roster held: %v", err)
	}
	r, err := m.Roster()
	if err != nil {
		return "", err
	}
	if len(r.SecretsReaders()) == 0 {
		return "", ErrSecretsOff
	}
	pub := u.Admin.Public().(ed25519.PublicKey)
	switch d, _ := r.Device(m.Info.Device); {
	case len(d.Admin) == 0:
		// Nobody can let it in before its admin key is tied to it.
		if _, err := m.changeRoster(ctx, u.Admin, nil, func(next *network.Roster) (bool, error) {
			m.tidyAdmins(next, pub)
			d, _ := next.Device(m.Info.Device)
			return bytes.Equal(d.Admin, pub), nil
		}); err != nil {
			return "", err
		}
		if r, err = m.Roster(); err != nil {
			return "", err
		}
	case !bytes.Equal(d.Admin, pub):
		return "", errOtherAdmin
	}
	t, err := m.trusts()
	if err != nil {
		return "", err
	}
	closed := false
	switch reads := m.readsIn(r); {
	case reads && !t.ok:
		return "", ErrSecretsNew
	case reads:
		if _, err := network.SecretsKeyOf(r, u.Vault); err == nil {
			return "", nil
		}
		closed = true
	default:
		if err := m.asShown(shown); err != nil {
			return "", err
		}
		if !t.ok {
			if err := m.agree(r); err != nil {
				return "", err
			}
		}
	}
	a := m.Told().SecretsAsk
	if a == nil || !bytes.Equal(a.Vault.Key, u.Vault.PublicKey().Bytes()) || a.Closed != closed {
		vk, err := m.VaultKeyOf(u)
		if err != nil {
			return "", err
		}
		a = &VaultAsk{Vault: vk, Nonce: make([]byte, 16), At: time.Now().Unix(), Closed: closed}
		if _, err := rand.Read(a.Nonce); err != nil {
			return "", fmt.Errorf("make the question: %w", err)
		}
	}
	if err := m.sayAsk(a); err != nil {
		return "", err
	}
	if err := m.SyncAll(ctx); err != nil {
		return "", err
	}
	return a.words(m.Info.Network, m.Info.Device), nil
}

// StopAsking takes the question back, and first the yes that came with it: stopped
// in between, this computer asks its user before it uses what it is given.
func (m *Member) StopAsking(ctx context.Context) error {
	if m.Told().SecretsAsk == nil {
		// No question, as one refused: the yes goes all the same, where
		// this computer isn't let in.
		if r, err := m.Roster(); err != nil || !m.readsIn(r) {
			if _, err := m.disagree(); err != nil {
				return err
			}
		}
		m.Change(func(i *Info) { i.SecretsRefused = false })
		return m.Save()
	}
	if r, err := m.Roster(); err != nil || !m.readsIn(r) {
		if _, err := m.disagree(); err != nil {
			return err
		}
	}
	if err := m.sayAsk(nil); err != nil {
		return err
	}
	return m.SyncAll(ctx)
}

// AskRefused takes the question back, as another computer refused it. Another
// may have let this one in at the same moment: so the yes that came with the
// question stays until a sync says whether one did (refusalSettles). If none
// did, it is taken back, so that no later let-in syncs without the user's
// say; a stop between leaves it to the next sync.
func (m *Member) AskRefused(ctx context.Context) error {
	if m.Told().SecretsAsk == nil {
		return nil
	}
	m.Change(func(i *Info) { i.SecretsRefused = true })
	if err := m.Save(); err != nil {
		return err
	}
	if err := m.sayAsk(nil); err != nil {
		return err
	}
	return m.SyncAll(ctx)
}

// refusalSettles takes back the yes of a refused question once the roster is
// as the relay has it: unless the roster lets this computer in, or its user
// asked again since.
func (m *Member) refusalSettles() {
	told := m.Told()
	if !told.SecretsRefused {
		return
	}
	r, err := m.Roster()
	if err != nil {
		return
	}
	if told.SecretsAsk == nil && !m.readsIn(r) {
		if _, err := m.disagree(); err != nil {
			log.Printf("network: take back the yes to a question that was refused: %v", err)
			return
		}
	}
	m.Change(func(i *Info) { i.SecretsRefused = false })
	if err := m.Save(); err != nil {
		log.Printf("network: note that the yes to a question that was refused is settled: %v", err)
	}
}

// sayAsk puts a in this kakel's device record, as the question it asks. Where the
// record isn't written, as this kakel lacks the data key just then, the question
// stays as it was: kept, this kakel would wait for a yes to a question that the
// others were never asked, and its user would see no way to ask again.
func (m *Member) sayAsk(a *VaultAsk) error {
	was := m.Told()
	m.Change(func(i *Info) { i.SecretsAsk = a })
	err := m.writeDevice()
	if err != nil {
		m.Change(func(i *Info) {
			// A record written, and member.json not saved, did go out.
			if i.SecretsAsk == a && i.DeviceRecord == was.DeviceRecord && i.DeviceRev == was.DeviceRev {
				// With the question as it was, the record owes no more than
				// it did before.
				i.SecretsAsk, i.DeviceOwed = was.SecretsAsk, was.DeviceOwed
			}
		})
		// writeDevice saved member.json with the question that didn't go out.
		err = errors.Join(err, m.Save())
	}
	return err
}

// settleAsk ends the question once vault opens the key: the next sync sends it.
func (m *Member) settleAsk(r *network.Roster, vault *ecdh.PrivateKey) {
	a := m.Told().SecretsAsk
	if a == nil || vault == nil || !m.readsIn(r) {
		return
	}
	if _, err := network.SecretsKeyOf(r, vault); err != nil {
		return
	}
	if err := m.sayAsk(nil); err != nil {
		log.Printf("network: take back the question to be let in to the synced secrets: %v", err)
	}
}

// SecretsAsk is a computer that asks to be let in.
type SecretsAsk struct {
	// Device is who asks, and Vault the key it asks with: what GiveSecrets
	// takes, once its user compared Words.
	Device string
	Vault  network.VaultKey
	At     time.Time
	// Known says that its user let that computer in on this one, and compared
	// this key then: no words are needed.
	Known bool
	// Another says that it showed another vault key before, here or to the
	// network. The question says then: if you did not just do this, remove it.
	Another bool

	words func() string
	// refusal names the question in a refusal (RefuseSecrets).
	refusal string
}

// ID names the question: another from the same computer, as it asks again,
// has another.
func (a SecretsAsk) ID() string { return a.refusal }

// Words are the four words to show beside those on the other screen. It takes a
// moment, so it isn't for the goroutine that draws.
func (a SecretsAsk) Words() string { return a.words() }

// SecretsAsks are the computers that ask to be let in, when this one could say
// yes. A server is never among them.
func (m *Member) SecretsAsks() []SecretsAsk {
	r, err := m.Roster()
	if err != nil || !m.readsIn(r) {
		return nil
	}
	known, refused := m.Told().VaultKeys, m.Told().SecretsNo
	var out []SecretsAsk
	for id, b := range m.devices() {
		d, in := r.Device(id)
		if a := b.SecretsAsk; a != nil && in && a.Vault.Check(r.Network, d) == nil {
			rd, reads := r.Secrets.Reader(id)
			if reads && bytes.Equal(rd.Vault.Key, a.Vault.Key) && !a.Closed {
				continue
			}
			no := a.refusal(r.Network, id)
			if slices.Contains(refused, no) {
				continue
			}
			had, before := known[id]
			out = append(out, SecretsAsk{refusal: no, Device: id, Vault: a.Vault, At: time.Unix(a.At, 0), Known: before && bytes.Equal(had, a.Vault.Key),
				Another: reads && !bytes.Equal(rd.Vault.Key, a.Vault.Key) || before && !bytes.Equal(had, a.Vault.Key),
				words:   func() string { return a.words(r.Network, id) }})
		}
	}
	slices.SortFunc(out, func(a, b SecretsAsk) int { return a.At.Compare(b.At) })
	return out
}
