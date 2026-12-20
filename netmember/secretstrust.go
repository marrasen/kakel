package netmember

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/ed25519"
	"log"
	"reflect"
	"slices"

	"github.com/marrasen/kakel/network"
)

// Which secrets key this computer seals with (secrets.go). The rules of the
// roster (network.CheckSecrets) keep a thief with an admin key alone from being
// let in to secrets that somebody has. But where nobody is let in, anybody may
// turn syncing on, and then let the others in: their vault keys are in the
// versions from before. And a thief can have nobody let in, by removing those
// that are. A roster can't show whether the user of this computer agreed to such
// a key. So that is kept here, in Info.SecretsAgreed.
//
// A key counts for one of these reasons, and for no other:
//
//  1. The user of this computer agreed to it, as they turned syncing on here,
//     asked to be let in, joined with a vault key, used the recovery sheet here,
//     or said so (AgreeSecrets). Turning it off takes that back.
//  2. It follows one that counts, with each version between them signed by who may
//     do that: one that is let in made it. That is a removal, replaced keys, and
//     the key that is due.
//  3. The recovery code signed it, as it was made. Its user had the list of who
//     may open the secrets.
//  4. All was turned off in one step, by the last one let in or by a sheet that
//     left the secrets out (an older kakel's, or a server's), and one that was let
//     in until that step turned it on again. It has been in the network, with the
//     same admin key, all the time between. So no other computer had a part in it.
//
// What has the key before sealed in it does not count for that: whoever turned
// syncing off, or was removed, has that key too, and may help a thief, or be in
// their hands. So where somebody started anew in another way than 4, each
// computer asks its user (ErrSecretsNew), and until a yes nothing is sealed, nobody
// is let in, and no new key is made there. It asks nothing where it is the only
// one let in: it makes a new key then, for itself alone (mends).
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
//	the sheet of v0.12.2-beta.32     who was let in    off, and goes on when one of
//	                                                   those turns it on (4)
//	the last one off, and on again   that one          goes on (4)
//	off, and another turns it on     those who left    asked
//	a thief takes off all let in,    those taken off,  asked
//	and starts anew                  and who left
//	an old part of the roster back   who had it        asked
//	the network went two ways        both sides        the code's side wins: goes on
//	                                                   from the last key that counted
//	                                                   there
//	what is kept here is lost        all let in        asked
//
// One thing is left to the user. A question to be let in stands until it is
// answered or taken back. Where the only computer let in was turned off, and then
// on again, its yes answers that question by rule 4, also when somebody stole it in
// between, with its secrets open. A roster can't tell the two apart.
//
// None of it needs the store open, and none of it is a secret: a check value says
// nothing of its key.

// SecretsSeal names a secrets key by its number and check value.
type SecretsSeal struct {
	Epoch uint64 `json:"epoch"`
	Check []byte `json:"check"`
	// From is the version it was agreed to in, 0 for a key made here.
	From uint64 `json:"from,omitzero"`
}

// sealOf names the key of r's secrets, nil when it has none.
func sealOf(r *network.Roster) *SecretsSeal {
	if r == nil || r.Secrets == nil {
		return nil
	}
	return &SecretsSeal{Epoch: r.Secrets.Epoch, Check: slices.Clone(r.Secrets.KeyCheck), From: r.Version}
}

// is reports whether s and o name one key.
func (s *SecretsSeal) is(o *SecretsSeal) bool {
	return s != nil && o != nil && s.Epoch == o.Epoch && bytes.Equal(s.Check, o.Check)
}

// inRing reports whether g has the key that s names.
func (s *SecretsSeal) inRing(g network.SecretsRing) bool {
	return s != nil && slices.ContainsFunc(g.Of(s.Epoch), func(k network.SecretsKey) bool { return bytes.Equal(k.Check(), s.Check) })
}

// mostAgreed is how many keys SecretsAgreed has at most. The first is the newest
// that counted. The others are those before it, as a network that went two ways
// may go back to one, and those made here that may not have reached the network.
const mostAgreed = 16

// agree keeps that this computer's user agrees to the key s, beside the others,
// or with only instead of them. It is called before a key made here is given to
// anybody, so that a crash loses nothing.
func (m *Member) agree(s *SecretsSeal, only bool) error {
	if s == nil {
		return nil
	}
	return m.keepAgreed(func(was []SecretsSeal) []SecretsSeal {
		if only || len(was) == 0 {
			return []SecretsSeal{*s}
		}
		return slices.Insert(was, 1, *s)
	}, s)
}

// keepAgreed puts s in SecretsAgreed where into says, given the others.
func (m *Member) keepAgreed(into func(was []SecretsSeal) []SecretsSeal, s *SecretsSeal) error {
	m.Change(func(i *Info) {
		i.SecretsAgreed = into(slices.DeleteFunc(slices.Clone(i.SecretsAgreed), func(o SecretsSeal) bool { return o.is(s) }))
		i.SecretsAgreed = i.SecretsAgreed[:min(len(i.SecretsAgreed), mostAgreed)]
	})
	return m.Save()
}

// disagree takes back all that this computer's user agreed to.
func (m *Member) disagree() error {
	if len(m.Told().SecretsAgreed) == 0 {
		return nil
	}
	m.Change(func(i *Info) { i.SecretsAgreed = nil })
	return m.Save()
}

// joinedWith names the key that this kakel was let in with as it joined: its user
// compared the four words then, and nobody else could let it in, as nobody knew of
// it. What came after it joined is followed from there. Nil for none.
func (m *Member) joinedWith() *SecretsSeal {
	_, rs, err := m.chain()
	if err != nil {
		return nil
	}
	i := slices.IndexFunc(rs, func(r *network.Roster) bool { _, in := r.Device(m.Info.Device); return in })
	if i < 1 || !m.readsIn(rs[i]) {
		return nil
	}
	return sealOf(rs[i])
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

// secretsTrust is what this computer makes of the secrets key there is.
type secretsTrust struct {
	// ok says that the newest version's key counts.
	ok bool
	// last is the newest version that counted, nil for none, and top names the
	// newest key that did.
	last *network.Roster
	top  *SecretsSeal
	// sound are the versions whose keys may be opened and handed on: all but
	// those after last that don't count.
	sound []*network.Roster
	// back are, while all is turned off, those that may turn it on again and have
	// it go on: rule 4.
	back []network.Device
}

// trusts goes through the versions held, as the top of this file says.
func (m *Member) trusts() (secretsTrust, error) {
	srs, rs, err := m.chain()
	if err != nil {
		return secretsTrust{}, err
	}
	return followSecrets(srs, rs, m.Told().SecretsAgreed, false), nil
}

// followSecrets goes through the versions rs, signed as srs, with the keys agreed to.
// With start the first key there ever was counts too.
func followSecrets(srs []network.SignedRoster, rs []*network.Roster, agreed []SecretsSeal, start bool) (t secretsTrust) {
	var seen []*SecretsSeal
	for i, r := range rs {
		s := sealOf(r)
		if i > 0 && t.last != nil {
			t.ok = t.goesOn(rs[:i], r, srs[i].Signer)
		}
		if !t.ok && s != nil {
			// An agreed key is begun with where it first was. Somebody may put an
			// old version of the secrets back, with themselves let in.
			first := !slices.ContainsFunc(seen, s.is)
			t.ok = start && len(seen) == 0 || slices.ContainsFunc(agreed, func(a SecretsSeal) bool { return s.is(&a) && (first || a.From == r.Version) })
		}
		if s != nil && !slices.ContainsFunc(seen, s.is) {
			seen = append(seen, s)
		}
		if t.ok {
			if t.last = r; s != nil {
				t.top, t.back = s, nil
			}
		}
		if t.ok || t.last == nil {
			t.sound = append(t.sound, r)
		}
		// With syncing off there is nothing to follow, but for rule 4.
		t.ok = t.ok && s != nil
	}
	return t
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
	case t.ok && next.Secrets == nil && (byCode || network.CheckSecrets(cur, next, signer) == nil):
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

// mends reports whether this computer may make a new key though the one there is
// doesn't count: it has the newest that did, and all that are let in with it are
// let in by the last version that counted too, so whoever started anew is gone.
func (t secretsTrust) mends(me string, readers []network.SecretsReader, ring network.SecretsRing) bool {
	others := slices.DeleteFunc(slices.Clone(readers), func(r network.SecretsReader) bool { return r.Device == me })
	return !t.ok && t.last != nil && t.top.inRing(ring) && len(others) < len(readers) && readersWithin(others, t.last.SecretsReaders())
}

// settleTrust keeps the key of r as the newest that counted, once it does and
// opens.
func (m *Member) settleTrust(r *network.Roster, t secretsTrust, vault *ecdh.PrivateKey) {
	s := sealOf(r)
	if had := m.Told().SecretsAgreed; !t.ok || vault == nil || len(had) > 0 && had[0].is(s) {
		return
	}
	if _, err := network.SecretsKeyOf(r, vault); err != nil {
		return
	}
	if err := m.keepAgreed(func(was []SecretsSeal) []SecretsSeal { return slices.Insert(was, 0, *s) }, s); err != nil {
		log.Printf("network: keep which key the synced secrets have: %v", err)
	}
}

// AgreeSecrets is this computer's user's yes to the synced secrets as they are
// now, after SecretsKeys said ErrSecretsNew. Ask for it with a question that names
// all that may open them (SecretsNow's Readers), as each can read what this
// computer seals from then on. It makes a new key for them, so whoever started
// the secrets anew, and isn't among them, can't. Others that can't tell either ask
// their user too: they can't know that this yes isn't a thief's.
func (m *Member) AgreeSecrets(ctx context.Context, u Unlocked) error {
	_, err := m.changeSecrets(ctx, u, func(next *network.Roster) (bool, error) {
		if !m.readsIn(next) {
			return false, ErrNotReader
		}
		t, err := m.trusts()
		if err != nil || t.ok {
			return false, err
		}
		if _, t.sound, err = m.chain(); err != nil {
			return false, err
		}
		return true, m.renewSecrets(next, u, t)
	})
	return err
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
	t := followSecrets(srs, rs, m.Told().SecretsAgreed, true)
	if t.ok {
		return readers
	}
	var before []network.SecretsReader
	if t.last != nil {
		before = t.last.SecretsReaders()
	}
	return slices.DeleteFunc(readers, func(r network.SecretsReader) bool { return !readersWithin([]network.SecretsReader{r}, before) })
}
