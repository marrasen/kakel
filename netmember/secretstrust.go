package netmember

import (
	"bytes"
	"crypto/ed25519"
	"errors"
	"log"
	"reflect"
	"slices"

	"github.com/marrasen/kakel/network"
)

// Which secrets key this computer seals with, and for whom it makes one
// (secrets.go). The rules of the roster (network.CheckSecrets) keep a thief with an
// admin key alone from being let in to secrets that somebody has. But where nobody
// is let in, anybody may turn syncing on, and then let the others in: their vault
// keys are in the versions from before. And a thief can have nobody let in, by
// removing those that are. A roster can't show whether the user of this computer
// agreed to that. So that is kept here, beside the roster (secretsyes.go).
//
// A yes is to one version of the roster, by its hash: so to who signed it, and to
// all that may open the secrets in it. It isn't to a key's check value, which
// anybody who saw the version can put in another one, with themselves let in. It is
// kept once the version is signed, and before anybody is given it.
//
// What a version says of the secrets counts for one of these reasons, and for no
// other:
//
//  1. The user of this computer agreed to the version, as they turned syncing on
//     here, asked to be let in, joined with a vault key, used the recovery sheet
//     here, or said so (AgreeSecrets).
//  2. It follows one that counts, signed by who may do that: one that is let in made
//     it. That is a removal, replaced keys, and the key that is due.
//  3. The recovery code signed it, with a key that was made as it was signed. Its
//     user had the list of who may open the secrets.
//  4. The last one let in turned all of it off by itself, and turned it on again. It
//     has been in the network, with the same admin key, all the time between. So no
//     other computer had a part in it. Where a sheet ended it (a server's, or that
//     of an older kakel), its user was told that syncing is off, and nobody goes on.
//
// A yes ends as this computer is taken out by its own admin key, or by the recovery
// code: its user turned syncing off here, or the list said that it loses them. It ends
// on each computer as a sheet ends all of it, whoever was let in just then. Then
// none of the rules 2 to 4 brings it back, only another yes.
//
// What has the key before sealed in it does not count for that: whoever turned
// syncing off, or was removed, has that key too, and may help a thief, or be in
// their hands. So where somebody started anew in another way than 4, each
// computer asks its user (ErrSecretsNew), and until a yes nothing is sealed, nobody
// is let in, and no new key is made there. It asks nothing where it is the only
// one let in: it makes a new key then, for itself alone (mends).
//
// # What must have been true
//
// This computer seals with a key only where the newest version counts (SecretsKeys).
// And it wraps one for a computer only where that one was let in by the last version
// that counts here and never left since, or was named in the question that its user
// just answered. That is checked in one place, just before the key is wrapped (secretsTrust.lets), by the
// only two that wrap one: makeKey and handKey. Each call of them says whom the
// question named. TestKeysAreWrappedInOnePlace finds any other.
//
//	where                 the question that was answered        whom it named             what may have changed since, and then                                                  test
//	SecretsKeys           any below, in a version that counts  all let in by it          one is let in by another: that one's user named it (2). Started anew: it asks         TestAnAgreedKeyThatNeverStoodLetsNobodyIn
//	TurnOnSecrets         turn syncing on here?                this computer alone       another turned it on first: nothing is done, and it has to ask                        TestTurningOnIsForThisComputerAlone
//	  its key is junk     the same                             this computer             the others stay, as the last version that counts let them in                         TestTurningItOnAgainMakesAKeyThatOpens
//	AskSecrets            ask these to let this one in?        those that are let in     another is let in, or it was started anew: nothing is done, look again                TestAskingIsForThoseThatWereNamed
//	GiveSecrets           do the words on that one agree?      it, by its vault key      its line has another admin key: the vault key's word doesn't fit. This one asks itself  TestAYesToOneIsForItsVaultKey
//	ApproveWithSecrets    do the words on that one agree?      it, by its vault key      the same                                                                               TestAYesToOneIsForItsVaultKey
//	Join                  do the words here agree?             whoever lets it in        it was started anew between the invite and the yes: it asks once                      TestAJoinCountsFromItsInviteOn
//	AgreeSecrets          do you know all these?               those that are let in     another is let in, or it was started anew: nothing is done, look again                TestAYesIsForThoseThatWereNamed
//	MendSecrets           none: the key is due                 nobody                    all were let in by the last version that counts                                       TestMendingLetsNobodyNewIn
//	  started anew        none: whoever did that is gone       nobody                    the same, and this computer didn't leave since                                        TestMendingLetsNobodyNewIn
//	Remove, admin key     remove that one?                     nobody                    as for MendSecrets. Where it isn't so, the key is due for another                      TestARemovalMakesNoKeyForAThief
//	ReplaceKeysWith       new keys for this computer?          this computer's new self  the others stay, as the last version that counts let them in                         TestNewKeysMakeNoKeyForAThief
//	UseSheet, of all      use the list like this?              each row that says so,    whoever is let in since isn't in the list, and goes                                   TestTheSheetLetsInWhoTheListNames
//	kinds, and a          (removal, split, new hub)            and this computer where   those let in were told that they are removed: this one is let in, and it says so      TestTheListSaysThatThisComputerIsLetIn
//	recovery                                                   none of them stays
//	TurnOffSecrets        stop syncing here?                   this computer             the answer is lost: the yes is taken back all the same                                TestTurnedOffAndStoppedItIsOff
//
// Who has the key before, and what the others do, for each way that a key comes to
// be:
//
//	turned on first                  nobody            who asks to be let in agrees (1)
//	let in, or joined                who lets in       the same key: goes on (2)
//	one turned it off, or is gone    that one too      one let in makes the next (2)
//	keys replaced                    the old keys      goes on (2)
//	a new sheet, or a recovery       who isn't in the  goes on (3)
//	                                 list any more
//	the sheet of v0.12.2-beta.31     who was removed   due: one let in makes it (2)
//	the sheet of v0.12.2-beta.32,    who was let in    off, and then asked
//	or of a server
//	the last one off, and on again   that one          goes on (4)
//	off, and another turns it on     those who left    asked
//	a thief takes off all let in,    those taken off,  asked
//	and starts anew                  and who left
//	an old part of the roster back   who had it        asked
//	the network went two ways        both sides        the code's side wins: goes on
//	                                                   from the last version that counted
//	                                                   there
//	what is kept here is lost        all let in        asked
//
// One thing is left to the user. A question to be let in stands until it is
// answered or taken back. Where the only computer let in was turned off, and then
// on again, its yes answers that question by rule 4, also when somebody stole it in
// between, with its secrets open. A roster can't tell the two apart.
//
// None of it needs the store open, and none of it is a secret.

// errSecretsUnnamed says that a key would be wrapped for a computer that nobody let
// in. The checks before it say why in better words, so this is seen only where one
// of them is missing.
var errSecretsUnnamed = errors.New("a computer that nobody let in would be given the key to the synced passwords, notes and SSH keys, so nothing was done")

// secretsSeal names a secrets key by its number and check value.
type secretsSeal struct {
	epoch uint64
	check []byte
}

// sealOf names the key of r's secrets, nil when it has none.
func sealOf(r *network.Roster) *secretsSeal {
	if r == nil || r.Secrets == nil {
		return nil
	}
	return &secretsSeal{epoch: r.Secrets.Epoch, check: r.Secrets.KeyCheck}
}

// is reports whether s and o name one key.
func (s *secretsSeal) is(o *secretsSeal) bool {
	return s != nil && o != nil && s.epoch == o.epoch && bytes.Equal(s.check, o.check)
}

// inRing reports whether g has the key that s names.
func (s *secretsSeal) inRing(g network.SecretsRing) bool {
	return s != nil && slices.ContainsFunc(g.Of(s.epoch), func(k network.SecretsKey) bool { return bytes.Equal(k.Check(), s.check) })
}

// joinedWith is the version that this kakel was let in with as it joined, to agree
// to: its user compared the four words then. It counts only where it goes on from
// the version of the invite, which came from the computer that the user stood at.
// Nil for none.
func (m *Member) joinedWith() *network.Roster {
	srs, rs, err := m.chain()
	if err != nil {
		return nil
	}
	i := slices.IndexFunc(rs, func(r *network.Roster) bool { _, in := r.Device(m.Info.Device); return in })
	if i < 1 || !m.readsIn(rs[i]) || !followSecrets(srs[:i+1], rs[:i+1], secretsYeses{yesTo(rs[0])}, "", false).ok {
		return nil
	}
	return rs[i]
}

// ownAdmin is the public half of this kakel's admin key, nil for none.
func (m *Member) ownAdmin(admin ed25519.PrivateKey) ed25519.PublicKey {
	if m.Info.Role != network.RoleAdmin || len(admin) != ed25519.PrivateKeySize {
		return nil
	}
	return admin.Public().(ed25519.PublicKey)
}

// ownVault is VaultKeyOf, nil where u lacks a key, or this kakel is no laptop or
// desktop.
func (m *Member) ownVault(u Unlocked) *network.VaultKey {
	if m.Info.Role != network.RoleAdmin {
		return nil
	}
	vk, err := m.VaultKeyOf(u)
	if err != nil {
		return nil
	}
	return &vk
}

// secretsTrust is what this computer makes of the secrets there are.
type secretsTrust struct {
	// ok says that the newest version counts.
	ok bool
	// off says that this computer was taken out, by its user or with the sheet, and
	// that there was no yes since.
	off bool
	// last is the newest version that counted, nil for none, and top names the
	// newest key that did.
	last *network.Roster
	top  *secretsSeal
	// stayed are those that last let in, and that have been in the network ever
	// since, this computer always among them. One that left was removed, by the user
	// or by a thief, also in a version that doesn't count, and last doesn't show it.
	stayed []network.SecretsReader
	// sound are the versions whose keys may be opened and handed on: all but
	// those after last that don't count.
	sound []*network.Roster
	// back are, while all is turned off, those that may turn it on again and have
	// it go on: rule 4.
	back []network.Device
	// ended are, where a sheet ended syncing, those who were let in until then, and
	// have been in the network ever since. Nobody's yes goes on by that: it is for
	// another sheet's list (sheetReaders).
	ended []network.SecretsReader
}

// trusts goes through the versions held, as the top of this file says.
func (m *Member) trusts() (secretsTrust, error) {
	srs, rs, err := m.chain()
	if err != nil {
		return secretsTrust{}, err
	}
	yes, err := m.secretsYeses()
	if err != nil {
		return secretsTrust{}, err
	}
	return followSecrets(srs, rs, yes, m.Info.Device, false), nil
}

// followSecrets goes through the versions rs, signed as srs, with the versions that
// the user of the computer me agreed to. With no me nobody's yes ends as they are
// taken out, and with start the first key there ever was counts too.
func followSecrets(srs []network.SignedRoster, rs []*network.Roster, yes secretsYeses, me string, start bool) (t secretsTrust) {
	begun := false
	for i, r := range rs {
		if i > 0 && t.last != nil {
			if takenOut(rs[i-1], r, srs[i].Signer, me) {
				t.ok, t.off, t.back = false, true, nil
			} else {
				t.ok = !t.off && t.goesOn(rs[:i], r, srs[i].Signer)
			}
			left := func(rd network.SecretsReader) bool {
				d, in := r.Device(rd.Device)
				return !in || rd.Vault.Check(r.Network, d) != nil
			}
			t.ended = slices.DeleteFunc(t.ended, left)
			// Whether this one may go on is for takenOut to say.
			t.stayed = slices.DeleteFunc(t.stayed, func(rd network.SecretsReader) bool { return rd.Device != me && left(rd) })
		}
		if !t.ok && r.Secrets != nil && (start && !begun || yes.has(r)) {
			t.ok, t.off = true, false
		}
		begun = begun || r.Secrets != nil
		if t.ok {
			if t.last, t.stayed = r, slices.Clone(r.SecretsReaders()); r.Secrets != nil {
				t.top, t.back, t.ended = sealOf(r), nil, nil
			}
		}
		if t.ok || t.last == nil {
			t.sound = append(t.sound, r)
		}
		// With syncing off there is nothing to follow, but for rule 4.
		t.ok = t.ok && r.Secrets != nil
	}
	return t
}

// takenOut reports whether next, which signer signed after cur, ends the access of
// the computer me by its own hand, or by the recovery code's. A sheet that ends all of
// it does so for each computer, also for one that a thief had put out just before.
func takenOut(cur, next *network.Roster, signer ed25519.PublicKey, me string) bool {
	if me != "" && cur.IsRecoveryKey(signer) && cur.Secrets != nil && next.Secrets == nil {
		return true
	}
	if _, was := cur.Secrets.Reader(me); !was {
		return false
	}
	if _, is := next.Secrets.Reader(me); is {
		return false
	}
	d, _ := cur.Device(me)
	return cur.IsRecoveryKey(signer) || len(d.Admin) > 0 && bytes.Equal(d.Admin, signer)
}

// goesOn reports whether next, which signer signed after rs, counts by the rules
// 2 to 4, where t is what rs came to.
func (t *secretsTrust) goesOn(rs []*network.Roster, next *network.Roster, signer ed25519.PublicKey) bool {
	cur, back := rs[len(rs)-1], t.back
	t.back = nil
	byCode := cur.IsRecoveryKey(signer)
	switch {
	case byCode && next.Secrets != nil && (secretsBySheet(cur, next) || secretsCarried(t.last, next)):
		return true
	case t.ok && next.Secrets == nil && byCode:
		// It ended, and nobody has it go on.
		t.ended = cur.SecretsReaders()
		return true
	case t.ok && next.Secrets == nil && network.CheckSecrets(cur, next, signer) == nil:
		for _, rd := range cur.SecretsReaders() {
			d, _ := cur.Device(rd.Device)
			t.back = append(t.back, d)
		}
		t.back = stillIn(t.back, next)
		return true
	case t.ok:
		return secretsFollow(cur, next, signer) && !(leftKey(cur, next, signer) && cameBack(rs, next))
	case cur.Secrets != nil:
		return false
	case next.Secrets == nil:
		t.back = stillIn(back, next)
		return false
	}
	return network.CheckSecrets(cur, next, signer) == nil && slices.ContainsFunc(stillIn(back, next), func(d network.Device) bool {
		_, reads := next.Secrets.Reader(d.ID)
		return reads && bytes.Equal(d.Admin, signer)
	})
}

// stillIn are those of ds that are in r with the same keys.
func stillIn(ds []network.Device, r *network.Roster) []network.Device {
	return slices.DeleteFunc(slices.Clone(ds), func(d network.Device) bool {
		now, in := r.Device(d.ID)
		return !in || len(d.Admin) == 0 || !bytes.Equal(now.Admin, d.Admin) || !bytes.Equal(now.DeviceKey, d.DeviceKey)
	})
}

// leftKey reports whether next has a new key, made by a computer that goes with
// next: its keys were replaced, or so it says.
func leftKey(cur, next *network.Roster, signer ed25519.PublicKey) bool {
	return !sealOf(next).is(sealOf(cur)) && !slices.ContainsFunc(next.Devices, func(d network.Device) bool { return bytes.Equal(d.Admin, signer) })
}

// cameBack reports whether one is let in in next that is new in it, and was in the
// network before. With leftKey that is no computer with new keys: it is another one
// that was put back, with a key that somebody who isn't let in any more made.
func cameBack(rs []*network.Roster, next *network.Roster) bool {
	return slices.ContainsFunc(next.SecretsReaders(), func(rd network.SecretsReader) bool {
		in := func(r *network.Roster) bool { _, is := r.Device(rd.Device); return is }
		return !in(rs[len(rs)-1]) && slices.ContainsFunc(rs, in)
	})
}

// secretsFollow reports whether next, which signer signed after cur with an admin
// key, goes on with the secrets of cur: nobody started them anew.
func secretsFollow(cur, next *network.Roster, signer ed25519.PublicKey) bool {
	if next.Secrets == nil || cur.IsRecoveryKey(signer) {
		return false
	}
	if secretsStay(cur, next) {
		return true
	}
	fresh := !sealOf(next).is(sealOf(cur))
	return network.CheckSecrets(cur, next, signer) == nil && !(fresh && len(cur.SecretsReaders()) == 0)
}

// secretsStay reports whether next changes nothing of the secrets of cur, nor the
// lines of those let in. Most versions don't, and this is quick.
func secretsStay(cur, next *network.Roster) bool {
	return reflect.DeepEqual(cur.Secrets, next.Secrets) && !slices.ContainsFunc(cur.Secrets.Readers, func(r network.SecretsReader) bool {
		a, was := cur.Device(r.Device)
		b, is := next.Device(r.Device)
		return was != is || !reflect.DeepEqual(a, b)
	})
}

// secretsBySheet reports whether next, which the recovery code signed, has a key
// that was made as it was signed: its user had the list before them.
func secretsBySheet(cur, next *network.Roster) bool {
	return !sealOf(next).is(sealOf(cur)) && bytes.Equal(next.Secrets.RecoveryFor, next.RecoveryBoxKey)
}

// secretsCarried reports whether next has the secrets of last with nobody more let
// in. An older kakel's sheet carries what it doesn't know, whoever wrote it.
func secretsCarried(last, next *network.Roster) bool {
	return last.Secrets != nil && sealOf(next).is(sealOf(last)) && readersWithin(next.SecretsReaders(), last.SecretsReaders())
}

// readersWithin reports whether each of rds is among of, with the same vault key.
func readersWithin(rds, of []network.SecretsReader) bool {
	return !slices.ContainsFunc(rds, func(r network.SecretsReader) bool {
		return !slices.ContainsFunc(of, func(o network.SecretsReader) bool {
			return o.Device == r.Device && bytes.Equal(o.Vault.Key, r.Vault.Key)
		})
	})
}

// readersBut are those of rds but the computer id.
func readersBut(rds []network.SecretsReader, id string) []network.SecretsReader {
	return slices.DeleteFunc(slices.Clone(rds), func(r network.SecretsReader) bool { return r.Device == id })
}

// mends reports whether this computer may make a new key though the version there
// is doesn't count: it has the newest that did, and all that are let in with it were
// let in by the last version that counted too, and never left since. So whoever
// started anew is gone.
func (t secretsTrust) mends(me string, readers []network.SecretsReader, ring network.SecretsRing) bool {
	others := readersBut(readers, me)
	return !t.ok && !t.off && t.last != nil && t.top.inRing(ring) && len(others) < len(readers) && readersWithin(others, t.stayed)
}

// lets reports whether a key may be wrapped for each of readers: the last version
// that counts let it in and it never left since, or it is one of named, whom the
// question named that this computer's user just answered.
func (t secretsTrust) lets(readers, named []network.SecretsReader) bool {
	return readersWithin(readers, slices.Concat(named, t.stayed))
}

// keyMade is what makeKey takes.
type keyMade struct {
	// readers are those that the new key is wrapped for, and named those of them
	// that the question named.
	readers, named []network.SecretsReader
	// before are the keys up to now, and above is network.SecretsAbove.
	before network.SecretsRing
	above  uint64
}

// makeKey gives next, a version to be signed, a new secrets key. Every new one is
// made here.
func (t secretsTrust) makeKey(next *network.Roster, k keyMade) error {
	if !t.lets(k.readers, k.named) {
		return errSecretsUnnamed
	}
	_, err := network.NewSecrets(next, k.readers, k.before, k.above)
	return err
}

// handKey gives the computer device, whose vault key this computer's user said yes
// to, the key of next. Every one let in to the key there is, is let in here.
func (t secretsTrust) handKey(next *network.Roster, u Unlocked, device string, vault network.VaultKey) error {
	if !t.ok {
		return ErrSecretsNew
	}
	key, err := network.SecretsKeyOf(next, u.Vault)
	if err != nil {
		return ErrSecretsClosed
	}
	return network.LetInSecrets(next, key, device, vault)
}

// asShown returns ErrSecretsLook where the secrets aren't as they were when their
// user was shown: others may open them, or somebody started them anew.
func (m *Member) asShown(shown SecretsStand) error {
	srs, rs, err := m.chain()
	if err != nil {
		return err
	}
	if shown.top == nil {
		return ErrSecretsLook
	}
	was, is := readersBut(shown.top.SecretsReaders(), m.Info.Device), readersBut(rs[len(rs)-1].SecretsReaders(), m.Info.Device)
	if !readersWithin(was, is) || !readersWithin(is, was) || !followSecrets(srs, rs, secretsYeses{yesTo(shown.top)}, "", false).ok {
		return ErrSecretsLook
	}
	return nil
}

// sheetReaders are the lines of those who the recovery sheet, used here, keeps as
// readers of the secrets of the newest version. The sheet opens all there ever was,
// and hands it to each. So where somebody started them anew after others had them,
// and it isn't known here that the user did, only those let in before stay. The
// others ask again, and their rows say so (SheetRow.SecretsEnd). Who syncs since it
// was turned on first, or by the rules 2 to 4 at the top of this file, stays: most
// sheets are used on a computer that doesn't sync itself.
func (m *Member) sheetReaders(srs []network.SignedRoster, rs []*network.Roster) []network.SecretsReader {
	readers := rs[len(rs)-1].SecretsReaders()
	if len(readers) == 0 {
		return nil
	}
	yes, err := m.secretsYeses()
	if err != nil {
		// As a damaged file: it must not stop the sheet.
		log.Printf("network: what you agreed to for the synced passwords, notes and SSH keys can't be read, so the recovery sheet goes by the list alone: %v", err)
		yes = nil
	}
	// Of the others it isn't known here what they turned off, and that this one
	// did is nothing to them.
	t := followSecrets(srs, rs, yes, "", true)
	if t.ok {
		return readers
	}
	before := t.ended
	if t.last != nil {
		before = append(before, t.last.SecretsReaders()...)
	}
	return slices.DeleteFunc(readers, func(r network.SecretsReader) bool { return !readersWithin([]network.SecretsReader{r}, before) })
}
