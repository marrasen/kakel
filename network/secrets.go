package network

import (
	"bytes"
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/hkdf"
	"crypto/hpke"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/binary"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"slices"

	"github.com/marrasen/kakel/internal/sealbox"
)

// Who may open the synced secrets (review/network-from-nothing-plan.md, "Who
// can open them"). The network's data key is not enough, as every kakel has it,
// servers too, and it works while the secrets are locked. So there is a secrets
// key of its own, and the roster says, signed with an admin key, for whom it is
// wrapped: the laptops and desktops let in, each by its vault key, and the
// recovery code.
//
// The wrapped keys are in the roster itself. So whoever holds a version holds
// all that it names: no kakel can stop, and no hub can be lost, between a
// version that names a code or a vault key and the wrapped key for it. An older
// hub or kakel, which doesn't know the field, carries it on too.
//
// Whoever opens the newest secrets key opens all before it as well, as they are
// sealed with it (Secrets.Past).

// SecretsKey is the key that the synced secrets are sealed with.
type SecretsKey [32]byte

// Secrets is the part of a roster about the synced secrets. A network where
// syncing was never turned on, or was turned off everywhere, has none.
type Secrets struct {
	// Epoch numbers the secrets key, and only goes up. It is not the number of
	// the data key.
	Epoch uint64 `json:"epoch"`
	// KeyCheck is the secrets key's check value: a key is taken only when it
	// fits.
	KeyCheck []byte `json:"keyCheck"`
	// Readers are the laptops and desktops let in. There may be none, as when
	// the last one was stolen: the recovery code still opens the key then.
	Readers []SecretsReader `json:"readers"`
	// Recovery is the key wrapped for the recovery code whose box key is
	// RecoveryFor. An older kakel may replace the code and leave this as it is.
	// Then RecoveryFor isn't the roster's RecoveryBoxKey, and the key is due.
	Recovery    []byte `json:"recovery"`
	RecoveryFor []byte `json:"recoveryFor"`
	// Past are the secrets keys before this one, sealed with it.
	Past []byte `json:"past,omitempty"`
	// Due says that somebody who can open the key is let in no more, so the
	// next kakel that holds it makes a new one. Nothing is sealed until then.
	// Ask SecretsDue, which knows of more reasons.
	Due bool `json:"due,omitzero"`
	// Unknown holds fields this kakel does not know, as on Device.
	Unknown jsontext.Value `json:",embed"`
}

// SecretsReader is a laptop or desktop that may open the synced secrets.
type SecretsReader struct {
	Device string   `json:"device"`
	Vault  VaultKey `json:"vault"`
	// Box is the secrets key wrapped for the vault key.
	Box []byte `json:"box"`
	// Unknown holds fields this kakel does not know, as on Device.
	Unknown jsontext.Value `json:",embed"`
}

// VaultKey is the public half of a laptop's or desktop's vault key, an X25519
// key whose private half is in that computer's secrets store and nowhere else.
// Sig is the computer's device key's word that the vault key is its own, and
// which admin key is. Without the first, a thief who may let computers in could
// put a key of their own in the name of one that stays, and go on reading after
// they are removed. Without the second, a thief who may not could give one that
// is let in an admin key of their own, as its device key is public, and let
// themselves in with it.
type VaultKey struct {
	Key []byte `json:"key"`
	Sig []byte `json:"sig"`
}

// Errors about the synced secrets.
var (
	// ErrSecretsRule says that a version changes who may open the secrets in a
	// way its signer may not.
	ErrSecretsRule = errors.New("network: the roster changes who may open the synced secrets, and who signed it may not do that")
	// ErrVaultKey says that a vault key isn't the computer's.
	ErrVaultKey = errors.New("network: that vault key is not the computer's own")
)

const (
	// mostPastKeys is how many earlier secrets keys go with the newest. There is
	// a new one for each computer that leaves, so no network comes near. Of more
	// the first of the ring stay (SecretsRing).
	mostPastKeys = 2048
	pastKeySize  = 8 + 32
	mostPast     = mostPastKeys*pastKeySize + 64
	// mostBox is the largest wrapped key taken.
	mostBox = 512
	// mostReaders is how many laptops and desktops may be let in.
	mostReaders = 256
	// highEpoch is the highest number that a new key may have at once. Past it
	// each is at most epochStep above the last: whoever uses them up needs
	// billions of versions.
	highEpoch = MaxRevision / 2
	epochStep = 1 << 20
)

// mostEpoch is the highest number that the secrets key after c may have.
func mostEpoch(c *Secrets) uint64 {
	if c == nil {
		return highEpoch
	}
	return max(highEpoch, c.Epoch+epochStep)
}

// SecretsAbove is what NewSecrets takes as above for a key after top, the
// secrets of the newest version: the highest number that a key has in rs, the
// versions seen. So none gets the number of an earlier one, also where somebody
// started anew with a low number. One of highEpoch or more counts only where top
// has such a number too, as a thief may have chosen it.
func SecretsAbove(top *Secrets, rs []*Roster) uint64 {
	high := top != nil && top.Epoch >= highEpoch
	var above uint64
	for _, r := range rs {
		if s := r.Secrets; s != nil && (high || s.Epoch < highEpoch) {
			above = max(above, s.Epoch)
		}
	}
	if high {
		above = max(top.Epoch, min(above, mostEpoch(top)-1))
	}
	return above
}

// NewVaultKey returns a fresh vault key.
func NewVaultKey() (*ecdh.PrivateKey, error) { return NewBoxKey() }

// SignVaultKey is the public half of vault with the word of the device key of
// the computer it belongs to, whose admin key is admin. Take that from the
// computer's own store, never from a roster.
func SignVaultKey(network string, vault *ecdh.PublicKey, admin ed25519.PublicKey, device ed25519.PrivateKey) (VaultKey, error) {
	sig, err := sign(device, domainVaultKey, network, vaultWord(vault.Bytes(), admin))
	return VaultKey{Key: vault.Bytes(), Sig: sig}, err
}

// vaultWord is what a device key signs of its computer's vault key and admin
// key: each has one length, so nothing can move from the one to the other.
func vaultWord(vault []byte, admin ed25519.PublicKey) []byte { return slices.Concat(vault, admin) }

// Check says whether the vault key is that of the laptop or desktop d, with the
// admin key it has there, and one that a key can be wrapped for. One whose admin
// key the roster ties to no computer has to have it tied first.
func (v VaultKey) Check(network string, d Device) error {
	if d.Role != RoleAdmin || len(v.Key) != 32 || len(d.Admin) != ed25519.PublicKeySize ||
		verify(d.DeviceKey, domainVaultKey, network, vaultWord(v.Key, d.Admin), v.Sig) != nil || bytes.Equal(v.Key, d.BoxKey) {
		return ErrVaultKey
	}
	// A few public keys lead to a secret that anybody knows. Go refuses those.
	if _, err := wrapSecret(v.Key, []byte("test"), make([]byte, 32)); err != nil {
		return ErrVaultKey
	}
	return nil
}

func (v VaultKey) clone() VaultKey {
	return VaultKey{Key: slices.Clone(v.Key), Sig: slices.Clone(v.Sig)}
}

// newSecretsKey returns a fresh secrets key.
func newSecretsKey() (SecretsKey, error) {
	var k SecretsKey
	if _, err := rand.Read(k[:]); err != nil {
		return k, fmt.Errorf("network: create a secrets key: %w", err)
	}
	return k, nil
}

func (k SecretsKey) derive(info string) []byte {
	out, err := hkdf.Key(sha256.New, k[:], nil, info, 32)
	if err != nil {
		panic(err) // 32 bytes is always a length HKDF makes.
	}
	return out
}

// Check is the key's check value, for Secrets.KeyCheck.
func (k SecretsKey) Check() []byte { return k.derive("kakel-network-secrets-key-check-v1") }

func (k SecretsKey) fits(check []byte) bool {
	return len(check) == keyCheckSize && subtle.ConstantTimeCompare(k.Check(), check) == 1
}

// secretsInfo binds a wrapped secrets key, and the past keys, to the network,
// the epoch and what they are for, so neither can be handed over as another's.
func secretsInfo(purpose, network string, epoch uint64) []byte {
	return slices.Concat([]byte("kakel-network-secrets-"+purpose+"-v1\x00"), []byte(network),
		[]byte{0}, binary.BigEndian.AppendUint64(nil, epoch))
}

// wrapSecret wraps key for the X25519 public key to, as WrapDataKey does.
func wrapSecret(to, info, key []byte) ([]byte, error) {
	pub, err := ecdh.X25519().NewPublicKey(to)
	if err != nil {
		return nil, fmt.Errorf("network: the vault key: %w", err)
	}
	pk, err := hpke.NewDHKEMPublicKey(pub)
	if err != nil {
		return nil, fmt.Errorf("network: the vault key: %w", err)
	}
	box, err := hpke.Seal(pk, hpke.HKDFSHA256(), hpke.ChaCha20Poly1305(), info, key)
	if err != nil {
		return nil, fmt.Errorf("network: wrap the secrets key: %w", err)
	}
	return box, nil
}

// open is the secrets key of s in the network with that ID, opened with a vault
// key or a recovery code's box key.
func (s *Secrets) open(network string, with *ecdh.PrivateKey) (SecretsKey, error) {
	var k SecretsKey
	var box []byte
	pub := with.PublicKey().Bytes()
	if bytes.Equal(s.RecoveryFor, pub) {
		box = s.Recovery
	} else if i := slices.IndexFunc(s.Readers, func(r SecretsReader) bool { return bytes.Equal(r.Vault.Key, pub) }); i >= 0 {
		box = s.Readers[i].Box
	} else {
		return k, ErrNoKey
	}
	sk, err := hpke.NewDHKEMPrivateKey(with)
	if err != nil {
		return k, fmt.Errorf("network: the vault key: %w", err)
	}
	plain, err := hpke.Open(sk, hpke.HKDFSHA256(), hpke.ChaCha20Poly1305(), secretsInfo("key", network, s.Epoch), box)
	if err != nil || len(plain) != len(k) {
		return k, ErrNoKey
	}
	copy(k[:], plain)
	if !k.fits(s.KeyCheck) {
		return SecretsKey{}, ErrKeyCheck
	}
	return k, nil
}

// NumberedKey is a secrets key and its epoch.
type NumberedKey struct {
	Epoch uint64
	Key   SecretsKey
}

// SecretsRing are secrets keys, in the order of what they are worth, as only the
// first ones go along with a new key when there are too many. Anybody let in may
// seal made-up keys in theirs, at no cost, with whatever numbers. So first come
// those that a version of the roster names, the newest first, and then the others
// in the order in which they were first seen: what somebody made up came after
// what there was. Two may have one number, when the network went two ways, or a
// thief chose it: try each.
type SecretsRing []NumberedKey

// Of are the keys with the number epoch.
func (g SecretsRing) Of(epoch uint64) []SecretsKey {
	var out []SecretsKey
	for _, k := range g {
		if k.Epoch == epoch {
			out = append(out, k.Key)
		}
	}
	return out
}

// Join is g with the keys of more after its own, each once.
func (g SecretsRing) Join(more SecretsRing) SecretsRing {
	out, had := make(SecretsRing, 0, len(g)+len(more)), map[NumberedKey]bool{}
	for _, k := range slices.Concat(g, more) {
		if !had[k] {
			had[k], out = true, append(out, k)
		}
	}
	return out
}

// SecretsKeyOf opens r's secrets key with a vault key, or with a recovery
// code's box key. It takes the key only when it fits the check that an admin
// key signed.
func SecretsKeyOf(r *Roster, with *ecdh.PrivateKey) (SecretsKey, error) {
	if r.Secrets == nil {
		return SecretsKey{}, ErrNoKey
	}
	return r.Secrets.open(r.Network, with)
}

// SecretsKeysOf are all the secrets keys that with, vault keys or recovery
// codes' box keys, open in the versions rs of one network. A version gives the
// keys before its own too. What doesn't open is passed over: whoever has an
// admin key may have written it.
func SecretsKeysOf(rs []*Roster, with ...*ecdh.PrivateKey) SecretsRing {
	name := func(epoch uint64, check []byte) string {
		return string(binary.BigEndian.AppendUint64(nil, epoch)) + string(check)
	}
	// seen are the keys as they came, from the oldest version on, and names those
	// keys by number and check. opened are the versions' own keys that were opened,
	// and tried what was tried to open, as most versions say the same as the one
	// before.
	var seen SecretsRing
	had, names := map[NumberedKey]bool{}, map[string]NumberedKey{}
	opened, tried := map[string]bool{}, map[string]bool{}
	for _, r := range rs {
		s := r.Secrets
		if s == nil || opened[name(s.Epoch, s.KeyCheck)] {
			continue
		}
		for _, w := range with {
			sum := sha256.New()
			sum.Write(w.PublicKey().Bytes())
			sum.Write(binary.BigEndian.AppendUint64(nil, s.Epoch))
			sum.Write(s.KeyCheck)
			sum.Write(s.Recovery)
			for _, rd := range s.Readers {
				sum.Write(rd.Box)
			}
			what := string(sum.Sum(nil))
			if tried[what] {
				continue
			}
			tried[what] = true
			k, err := s.open(r.Network, w)
			if err != nil {
				continue
			}
			opened[name(s.Epoch, s.KeyCheck)] = true
			for _, x := range append(s.past(r.Network, k), NumberedKey{s.Epoch, k}) {
				if !had[x] {
					had[x], names[name(x.Epoch, x.Key.Check())] = true, x
					seen = append(seen, x)
				}
			}
			break
		}
	}
	// Those that a version names first, also one whose own box didn't open: each
	// took a version of the roster, which a made-up key didn't.
	var named SecretsRing
	for _, r := range slices.Backward(rs) {
		if s := r.Secrets; s != nil {
			if k, ok := names[name(s.Epoch, s.KeyCheck)]; ok && had[k] {
				named, had[k] = append(named, k), false
			}
		}
	}
	if len(named) > mostPastKeys {
		// The newest half, and then from the oldest on: whoever fills it makes those
		// between.
		old := slices.Clone(named[mostPastKeys/2:])
		slices.Reverse(old)
		named = append(named[:mostPastKeys/2:mostPastKeys/2], old...)
	}
	return named.Join(seen)
}

// past are the keys before s's, which is key.
func (s *Secrets) past(network string, key SecretsKey) SecretsRing {
	const nonce = 24
	if len(s.Past) < nonce {
		return nil
	}
	b, err := sealbox.Open(key.derive("kakel-network-secrets-past-v1"), s.Past[:nonce], s.Past[nonce:], secretsInfo("past", network, s.Epoch))
	if err != nil || len(b)%pastKeySize != 0 {
		return nil
	}
	var out SecretsRing
	for at := range slices.Chunk(b, pastKeySize) {
		// Most have a lower number than s has, but not all: after a thief's high
		// one the next start goes back.
		if k := (NumberedKey{binary.BigEndian.Uint64(at), SecretsKey(at[8:])}); k.Epoch > 0 && k.Epoch <= MaxRevision && k.Key != key {
			out = append(out, k)
		}
	}
	return out
}

// NewSecrets starts a new secrets epoch on n, a roster being edited, with a
// fresh key: wrapped for readers, those of them that are good, and for the
// recovery code that n names, so call it once that is in place. before are the
// keys up to now, which go along, the first ones where there are too many, and above is a number that the new one is
// higher than, beside that of n's key now (SecretsAbove). A reader's Box is made
// here.
//
// Every change that lets somebody in no more goes through it, and the use of
// the recovery code.
func NewSecrets(n *Roster, readers []SecretsReader, before SecretsRing, above uint64) (SecretsKey, error) {
	key, err := newSecretsKey()
	if err != nil {
		return key, err
	}
	s := &Secrets{Epoch: above, KeyCheck: key.Check(), RecoveryFor: slices.Clone(n.RecoveryBoxKey), Readers: []SecretsReader{}}
	if n.Secrets != nil {
		s.Epoch, s.Unknown = max(above, n.Secrets.Epoch), slices.Clone(n.Secrets.Unknown)
	}
	if s.Epoch++; s.Epoch > MaxRevision {
		return key, fmt.Errorf("%w: no secrets epoch left", ErrMalformed)
	}
	info := secretsInfo("key", n.Network, s.Epoch)
	for _, rd := range readers {
		d, in := n.Device(rd.Device)
		if !in || rd.Vault.Check(n.Network, d) != nil || len(s.Readers) == mostReaders ||
			slices.ContainsFunc(s.Readers, func(x SecretsReader) bool { return x.Device == rd.Device || bytes.Equal(x.Vault.Key, rd.Vault.Key) }) {
			continue
		}
		rd.Vault, rd.Unknown = rd.Vault.clone(), slices.Clone(rd.Unknown)
		if rd.Box, err = wrapSecret(rd.Vault.Key, info, key[:]); err != nil {
			return key, err
		}
		s.Readers = append(s.Readers, rd)
	}
	if s.Recovery, err = wrapSecret(s.RecoveryFor, info, key[:]); err != nil {
		return key, err
	}
	before = before.Join(nil)
	before = before[:min(len(before), mostPastKeys)]
	if len(before) > 0 {
		var b []byte
		for _, k := range before {
			b = append(binary.BigEndian.AppendUint64(b, k.Epoch), k.Key[:]...)
		}
		nonce, box, err := sealbox.Seal(key.derive("kakel-network-secrets-past-v1"), b, secretsInfo("past", n.Network, s.Epoch))
		if err != nil {
			return key, fmt.Errorf("network: seal the earlier secrets keys: %w", err)
		}
		s.Past = append(nonce, box...)
	}
	n.Secrets = s
	return key, nil
}

// LetInSecrets lets the laptop or desktop device of n, a roster being edited,
// open the secrets with key, n's secrets key as it is now. It reads what is
// there, so no new key is needed. One that is in with another vault key, or
// whose box is bad, gets its new line.
func LetInSecrets(n *Roster, key SecretsKey, device string, vault VaultKey) error {
	s := n.Secrets
	if s == nil || !key.fits(s.KeyCheck) {
		return ErrKeyCheck
	}
	d, in := n.Device(device)
	if !in {
		return ErrVaultKey
	}
	if err := vault.Check(n.Network, d); err != nil {
		return err
	}
	box, err := wrapSecret(vault.Key, secretsInfo("key", n.Network, s.Epoch), key[:])
	if err != nil {
		return err
	}
	n.Secrets = s.clone()
	n.Secrets.drop(device)
	n.Secrets.Readers = append(n.Secrets.Readers, SecretsReader{Device: device, Vault: vault.clone(), Box: box})
	return nil
}

// drop takes device off the readers of s, and reports whether it was one.
func (s *Secrets) drop(device string) bool {
	was := len(s.Readers)
	s.Readers = slices.DeleteFunc(slices.Clone(s.Readers), func(r SecretsReader) bool { return r.Device == device })
	return len(s.Readers) < was
}

// Reader is the line of the laptop or desktop device, and false when it isn't
// let in.
func (s *Secrets) Reader(device string) (SecretsReader, bool) {
	if s != nil {
		for _, r := range s.Readers {
			if r.Device == device {
				return r, true
			}
		}
	}
	return SecretsReader{}, false
}

// SecretsReaders are the lines of those who may open r's secrets and that are in
// the network, each with a vault key that is its own.
func (r *Roster) SecretsReaders() []SecretsReader {
	if r.Secrets == nil {
		return nil
	}
	return slices.DeleteFunc(slices.Clone(r.Secrets.Readers), func(rd SecretsReader) bool {
		d, in := r.Device(rd.Device)
		return !in || rd.Vault.Check(r.Network, d) != nil
	})
}

// SecretsDue reports whether r's secrets need a new key before anything is
// sealed with it: one that can open the key now is let in no more, or the
// recovery code can't open it. An older kakel that removes a computer, replaces
// its own keys or uses the recovery code leaves them so.
func (r *Roster) SecretsDue() bool {
	s := r.Secrets
	return s != nil && (s.Due || !bytes.Equal(s.RecoveryFor, r.RecoveryBoxKey) || len(r.SecretsReaders()) < len(s.Readers))
}

// DropSecretsReaders takes off r, a roster being edited, those that aren't in
// the network any more, and the ones of devices, and says then that a new key
// is due. It is for who can't make the key.
func (r *Roster) DropSecretsReaders(devices ...string) {
	if r.Secrets == nil {
		return
	}
	stay := r.SecretsReaders()
	stay = slices.DeleteFunc(stay, func(rd SecretsReader) bool { return slices.Contains(devices, rd.Device) })
	if len(stay) < len(r.Secrets.Readers) {
		s := r.Secrets.clone()
		s.Readers, s.Due = stay, true
		r.Secrets = s
	}
}

func (s *Secrets) clone() *Secrets {
	if s == nil {
		return nil
	}
	c := *s
	c.KeyCheck, c.Recovery, c.RecoveryFor = slices.Clone(s.KeyCheck), slices.Clone(s.Recovery), slices.Clone(s.RecoveryFor)
	c.Past, c.Unknown = slices.Clone(s.Past), slices.Clone(s.Unknown)
	c.Readers = make([]SecretsReader, 0, len(s.Readers))
	for _, r := range s.Readers {
		r.Vault, r.Box, r.Unknown = r.Vault.clone(), slices.Clone(r.Box), slices.Clone(r.Unknown)
		c.Readers = append(c.Readers, r)
	}
	return &c
}

func sameSecrets(a, b *Secrets) bool { return sameJSON(a, b) }

func sameReader(a, b SecretsReader) bool { return sameJSON(a, b) }

// check reports whether s is well formed. What an older kakel that carries it
// along brings about passes: a reader that left, or another recovery code.
func (s *Secrets) check() error {
	if s == nil {
		return nil
	}
	bad := func(why string) error { return fmt.Errorf("%w: secrets: %s", ErrMalformed, why) }
	switch {
	case s.Epoch == 0 || s.Epoch > MaxRevision:
		return bad("epoch")
	case len(s.KeyCheck) != keyCheckSize:
		return bad("key check")
	case len(s.RecoveryFor) != 32 || len(s.Recovery) == 0 || len(s.Recovery) > mostBox:
		return bad("nothing for the recovery code")
	case len(s.Past) > mostPast || len(s.Readers) > mostReaders:
		return bad("too large")
	}
	for i, r := range s.Readers {
		switch {
		case !ValidID(r.Device) || len(r.Vault.Key) != 32 || len(r.Vault.Sig) != ed25519.SignatureSize || len(r.Box) == 0 || len(r.Box) > mostBox:
			return bad("reader")
		case bytes.Equal(r.Vault.Key, s.RecoveryFor):
			return bad("a reader has the recovery box key")
		}
		for _, o := range s.Readers[:i] {
			if o.Device == r.Device || bytes.Equal(o.Vault.Key, r.Vault.Key) {
				return bad("reader twice")
			}
		}
	}
	return nil
}

// followsSecrets is the part of Verify about the secrets, which holds for the
// recovery code too: the epoch doesn't go down, and the key changes only with
// it.
func followsSecrets(cur, next *Secrets) error {
	switch {
	case cur == nil || next == nil || next.Epoch > cur.Epoch:
		return nil
	case next.Epoch < cur.Epoch:
		return ErrEpochBack
	case !bytes.Equal(cur.KeyCheck, next.KeyCheck) || !bytes.Equal(cur.Past, next.Past):
		return ErrKeyChanged
	}
	return nil
}

// CheckSecrets is the part of CheckOwn about the secrets: what an admin key
// may change of who opens them. signer is it.
//
//   - Turning syncing on lets in only the computer that signs.
//   - Only a reader lets others in, or makes a new key, so a stolen laptop that
//     may not open the secrets can't let itself in, or have the others seal them
//     with a key of its own. Where no reader is left, whoever turns syncing on
//     starts with a new key. The others don't use that by themselves, as their
//     user may not know of it: netmember/secretstrust.go.
//   - Nobody takes out another reader that is in the network, nor gives it
//     another key or number.
//   - A new key has a higher number than the last, and any up to highEpoch: one
//     that starts anew knows of keys from before, with higher numbers than the
//     last.
//   - Whoever makes a new key is let in with it, or replaces its keys and is let
//     in with the new ones. So when a computer isn't let in any more there is
//     always a new key to come that it didn't make.
//   - Whoever takes somebody out makes a new key with it, or says that it is
//     due, and that stays until there is one.
//   - Only the last reader takes the whole of it away, as it turns syncing off.
//   - Each vault key that comes is its computer's own, and is signed together
//     with its admin key (VaultKey).
//   - The line of a computer that left never counts again: one that comes back
//     is let in anew, with a line that a reader makes.
func CheckSecrets(cur, next *Roster, signer ed25519.PublicKey) error {
	c, n := cur.Secrets, next.Secrets
	if c != nil && n != nil {
		for _, r := range c.Readers {
			now, stays := n.Reader(r.Device)
			_, was := cur.Device(r.Device)
			if _, is := next.Device(r.Device); !was && is && stays && sameReader(r, now) {
				return ErrSecretsRule
			}
		}
	}
	if sameSecrets(c, n) {
		return nil
	}
	// mine reports whether the line id in r is the signer's. A thief may put its
	// public key on a line of their own making too, so it is asked of each.
	mine := func(r *Roster, id string) bool {
		d, in := r.Device(id)
		return in && d.Role == RoleAdmin && len(d.Admin) > 0 && bytes.Equal(d.Admin, signer)
	}
	// starts is mine for one that turns syncing on. A kakel from before admin
	// keys had a line says with this version which is its own. That is enough to
	// start, where nobody reads, and not to be taken for one that does.
	starts := func(id string) bool {
		if slices.ContainsFunc(cur.Devices, func(d Device) bool { return len(d.Admin) > 0 && bytes.Equal(d.Admin, signer) }) {
			return mine(cur, id)
		}
		return mine(next, id)
	}
	// left reports whether the computer of signer goes with this version, as when
	// its keys are replaced.
	left := func() bool {
		return slices.ContainsFunc(cur.Devices, func(d Device) bool {
			_, stays := next.Device(d.ID)
			return bytes.Equal(d.Admin, signer) && !stays
		})
	}
	good := cur.SecretsReaders()
	reader := slices.ContainsFunc(good, func(r SecretsReader) bool { return mine(cur, r.Device) })
	if n == nil {
		if len(good) == 1 && reader {
			return nil
		}
		return ErrSecretsRule
	}
	for _, r := range n.Readers {
		d, in := next.Device(r.Device)
		was, had := c.Reader(r.Device)
		switch {
		case had && n.Epoch == c.Epoch && sameReader(was, r):
			// As it was, also when an older kakel removed the computer, and left
			// its line.
		case !in, r.Vault.Check(next.Network, d) != nil:
			return ErrSecretsRule
		}
	}
	fresh := c == nil || n.Epoch != c.Epoch
	if fresh {
		switch {
		case n.Epoch > mostEpoch(c):
			return ErrEpochJump
		case n.Due || !bytes.Equal(n.RecoveryFor, next.RecoveryBoxKey):
			return ErrSecretsRule
		case len(good) == 0 && (len(n.Readers) != 1 || !starts(n.Readers[0].Device)):
			return ErrSecretsRule
		case len(good) > 0 && !reader:
			return ErrSecretsRule
		case !slices.ContainsFunc(n.Readers, func(r SecretsReader) bool {
			_, was := cur.Device(r.Device)
			return mine(next, r.Device) || !was && left()
		}):
			return ErrSecretsRule
		}
	} else if c.Due && !n.Due || !bytes.Equal(c.Recovery, n.Recovery) || !bytes.Equal(c.RecoveryFor, n.RecoveryFor) {
		return ErrSecretsRule
	}
	for _, r := range n.Readers {
		if was, had := c.Reader(r.Device); !fresh && !reader && !(had && sameReader(was, r)) {
			return ErrSecretsRule
		}
	}
	for _, r := range good {
		_, in := n.Reader(r.Device)
		if _, stays := next.Device(r.Device); !in && stays && !mine(cur, r.Device) {
			return ErrSecretsRule
		}
	}
	if !fresh && !n.Due && slices.ContainsFunc(c.Readers, func(r SecretsReader) bool { _, in := n.Reader(r.Device); return !in }) {
		return ErrSecretsRule
	}
	return nil
}
