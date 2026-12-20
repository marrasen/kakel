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
// a key. So that is kept here, in Info.SecretsAgreed:
//
//   - Its user agrees as they turn syncing on here, ask to be let in, join with a
//     vault key, use the recovery sheet here, or say so (AgreeSecrets). Turning
//     it off takes that back.
//   - From an agreed key on, each version is followed. A key after it counts when
//     one that was let in made it, or the recovery code did. So nobody is asked
//     about a removal, replaced keys, a new sheet or a recovery.
//   - Where somebody started anew in between, a key counts only when the newest
//     one that counted is sealed in it: so whoever made it had that. This is how
//     the computers that are left go on by themselves, once the thief is gone
//     (MendSecrets).
//   - With any other key nothing is sealed, nobody is let in, and no new key is
//     made: ErrSecretsNew.
//
// None of it is a secret: a check value says nothing of its key.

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
}

// trusts goes through the versions held, as the top of this file says. with are
// this kakel's vault keys: without them it can't tell whether a key that somebody
// started anew with has the one from before in it.
func (m *Member) trusts(with []*ecdh.PrivateKey) (t secretsTrust, err error) {
	srs, rs, err := m.chain()
	if err != nil {
		return t, err
	}
	agreed := m.Told().SecretsAgreed
	var seen []*SecretsSeal
	for i, r := range rs {
		s := sealOf(r)
		// A key is begun with where it first was. Somebody may put an old version
		// of the secrets back, with themselves let in.
		first := s != nil && !slices.ContainsFunc(seen, s.is)
		if i > 0 && t.last != nil {
			if t.ok {
				t.ok = secretsFollow(rs[i-1], r, srs[i].Signer)
			} else {
				t.ok = secretsRestored(rs[i-1], t.last, r, srs[i].Signer)
			}
		}
		if !t.ok && s != nil {
			t.ok = slices.ContainsFunc(agreed, func(a SecretsSeal) bool { return s.is(&a) && (first || a.From == r.Version) })
		}
		if !t.ok && first && len(with) > 0 {
			has := network.SecretsKeysOf([]*network.Roster{r}, with...)
			if t.last != nil {
				t.ok = s.inRing(has) && t.top.inRing(has)
			} else {
				t.ok = s.inRing(has) && slices.ContainsFunc(agreed, func(a SecretsSeal) bool { return a.inRing(has) })
			}
		}
		if first {
			seen = append(seen, s)
		}
		if t.ok {
			if t.last = r; s != nil {
				t.top = s
			}
		}
		if t.ok || t.last == nil {
			t.sound = append(t.sound, r)
		}
		// With syncing off there is nothing to follow.
		t.ok = t.ok && s != nil
	}
	return t, nil
}

// secretsFollow reports whether next, which signer signed after cur, goes on with
// the secrets of cur: nobody started them anew.
func secretsFollow(cur, next *network.Roster, signer []byte) bool {
	switch {
	case next.Secrets == nil:
		return true
	case cur.IsRecoveryKey(signer):
		return secretsBySheet(cur, next) || secretsCarried(cur, next)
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

// secretsRestored reports whether next, which signer signed after cur, goes on
// with the secrets of last, where cur and others after last don't count.
func secretsRestored(cur, last, next *network.Roster, signer []byte) bool {
	return next.Secrets != nil && last.Secrets != nil && cur.IsRecoveryKey(signer) && (secretsBySheet(cur, next) || secretsCarried(last, next))
}

// secretsBySheet reports whether next, which the recovery code signed, has a key
// that was made as it was signed: its user had the list before them.
func secretsBySheet(cur, next *network.Roster) bool {
	return !sealOf(next).is(sealOf(cur)) && bytes.Equal(next.Secrets.RecoveryFor, next.RecoveryBoxKey)
}

// secretsCarried reports whether next has the secrets of last with nobody more let
// in. An older kakel's sheet carries what it doesn't know, whoever wrote it.
func secretsCarried(last, next *network.Roster) bool {
	return sealOf(next).is(sealOf(last)) && readersWithin(next.SecretsReaders(), last.SecretsReaders())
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
// doesn't count: it has the newest that did, and all that are let in with it were
// let in then too, so whoever started anew is gone.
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
// the secrets anew, and isn't among them, can't. The others go on with that key
// with no question, when they had the one before.
func (m *Member) AgreeSecrets(ctx context.Context, u Unlocked) error {
	_, err := m.changeSecrets(ctx, u, func(next *network.Roster) (bool, error) {
		if !m.readsIn(next) {
			return false, ErrNotReader
		}
		t, err := m.trusts(u.vaults())
		if err != nil || t.ok {
			return false, err
		}
		if _, t.sound, err = m.chain(); err != nil {
			return false, err
		}
		if err := m.renewSecrets(next, u, t); err != nil {
			return false, err
		}
		return true, m.agree(sealOf(next), false)
	})
	return err
}

// sheetReaders are the lines of those who the recovery sheet, used here, keeps as
// readers of the secrets of the newest version. Where somebody started them anew
// after others had them, and this computer can't tell that its user did, only
// those let in before stay: the sheet opens all there ever was, and hands it to
// each. The others ask again.
func (m *Member) sheetReaders(srs []network.SignedRoster, rs []*network.Roster) []network.SecretsReader {
	top := rs[len(rs)-1]
	readers := top.SecretsReaders()
	if len(readers) == 0 {
		return nil
	}
	t, err := m.trusts(nil)
	if err != nil {
		log.Printf("network: tell who may open the synced secrets for the recovery sheet's list: %v", err)
		return nil
	}
	start := len(rs) - 1
	for start > 0 && rs[start-1].Secrets != nil && secretsFollow(rs[start-1], rs[start], srs[start].Signer) {
		start--
	}
	if t.ok || !slices.ContainsFunc(rs[:start], func(r *network.Roster) bool { return r.Secrets != nil }) {
		return readers
	}
	var before []network.SecretsReader
	if t.last != nil {
		before = t.last.SecretsReaders()
	}
	return slices.DeleteFunc(readers, func(r network.SecretsReader) bool { return !readersWithin([]network.SecretsReader{r}, before) })
}
