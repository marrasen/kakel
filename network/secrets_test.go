package network

import (
	"bytes"
	"crypto/ecdh"
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
)

// vaulted is a network where the laptop and the desktop, each with an admin key
// of its own, have vault keys. r is the version held, before syncing is on.
type vaulted struct {
	*nw
	r           *Roster
	lapV, deskV *ecdh.PrivateKey
	// third is a third laptop, in the network, with its admin key and vault key.
	third  member
	adminC ed25519.PrivateKey
	thirdV *ecdh.PrivateKey
}

func newVaulted(t testing.TB) *vaulted {
	t.Helper()
	n := &vaulted{nw: newNet(t), third: newMember(t, RoleAdmin), adminC: newAdminKey(t)}
	for _, k := range []**ecdh.PrivateKey{&n.lapV, &n.deskV, &n.thirdV} {
		v, err := NewVaultKey()
		if err != nil {
			t.Fatal(err)
		}
		*k = v
	}
	n.laptop.dev.Admin, n.desktop.dev.Admin = pubOf(n.adminA), pubOf(n.adminB)
	_, n.r = next(t, n.r1, n.adminA, func(r *Roster) {
		r.Devices[0].Admin, r.Devices[1].Admin = pubOf(n.adminA), pubOf(n.adminB)
		n.third.dev.Admin = pubOf(n.adminC)
		r.Devices, r.Admins = append(r.Devices, n.third.dev), append(r.Admins, pubOf(n.adminC))
	})
	return n
}

// vk is v's public half with the word of m, for the admin key it has.
func (n *vaulted) vk(t testing.TB, m member, v *ecdh.PrivateKey) VaultKey {
	t.Helper()
	admin := m.dev.Admin
	if admin == nil {
		admin = pubOf(n.adminB) // a server has none
	}
	vk, err := SignVaultKey(n.r1.Network, v.PublicKey(), admin, m.key)
	if err != nil {
		t.Fatal(err)
	}
	return vk
}

func (n *vaulted) line(t testing.TB, m member, v *ecdh.PrivateKey) SecretsReader {
	return SecretsReader{Device: m.dev.ID, Vault: n.vk(t, m, v)}
}

// on signs the version that turns syncing on from the laptop, and lets the
// desktop in with the one after.
func (n *vaulted) on(t testing.TB) SecretsKey {
	t.Helper()
	var key SecretsKey
	n.sign(t, n.adminA, func(r *Roster) {
		var err error
		if key, err = NewSecrets(r, []SecretsReader{n.line(t, n.laptop, n.lapV)}, nil, 0); err != nil {
			t.Fatal(err)
		}
	})
	n.sign(t, n.adminA, func(r *Roster) {
		if err := LetInSecrets(r, key, n.desktop.dev.ID, n.vk(t, n.desktop, n.deskV)); err != nil {
			t.Fatal(err)
		}
	})
	return key
}

// try is what everybody says of the version after r, edited, signed by key.
func (n *vaulted) try(t testing.TB, key ed25519.PrivateKey, edit func(*Roster)) (*Roster, error) {
	t.Helper()
	sr, _ := next(t, n.r, key, edit)
	got, err := Verify(n.r, sr)
	if err == nil {
		err = CheckOwn(n.r, got, sr)
	}
	return got, err
}

// sign is try for a version that is good: it is held then.
func (n *vaulted) sign(t testing.TB, key ed25519.PrivateKey, edit func(*Roster)) {
	t.Helper()
	got, err := n.try(t, key, edit)
	if err != nil {
		t.Fatal(err)
	}
	n.r = got
}

func opens(r *Roster, with *ecdh.PrivateKey, key SecretsKey) bool {
	got, err := SecretsKeyOf(r, with)
	return err == nil && got == key
}

// Who is let in opens the key, and the recovery code does, and nobody else: not
// a third laptop of the network, nor a server, nor with their box keys.
func TestOnlyThoseLetInOpenTheSecretsKey(t *testing.T) {
	n := newVaulted(t)
	key := n.on(t)
	for who, with := range map[string]*ecdh.PrivateKey{"the laptop": n.lapV, "the desktop": n.deskV, "the recovery code": n.code.BoxKey()} {
		if !opens(n.r, with, key) {
			t.Errorf("%s doesn't open the key", who)
		}
	}
	for who, with := range map[string]*ecdh.PrivateKey{"a third laptop": n.thirdV, "the laptop's box key": n.laptop.box, "the server": n.server.box} {
		if _, err := SecretsKeyOf(n.r, with); err == nil {
			t.Errorf("%s opens the key", who)
		}
	}
	// A box moved to another line, number or network opens nothing.
	for what, bend := range map[string]func(r *Roster){
		"another number":  func(r *Roster) { r.Secrets.Epoch++ },
		"another network": func(r *Roster) { r.Network = NewID() },
		"another box":     func(r *Roster) { r.Secrets.Readers[0].Box = r.Secrets.Readers[1].Box },
		"another check":   func(r *Roster) { r.Secrets.KeyCheck = n.key.Check() },
	} {
		c := n.r.Next()
		bend(&c)
		if k, err := SecretsKeyOf(&c, n.lapV); err == nil || k != (SecretsKey{}) {
			t.Errorf("with %s the key opens", what)
		}
	}
}

// The newest key opens every one before it, for the code and for one let in
// later too, also when only the newest version is at hand. One that left opens
// none made after.
func TestTheNewestSecretsKeyOpensTheEarlier(t *testing.T) {
	n := newVaulted(t)
	keys := []SecretsKey{n.on(t)}
	with := *n.r
	n.sign(t, n.adminB, func(r *Roster) { r.DropSecretsReaders(n.desktop.dev.ID) })
	for range 3 {
		n.sign(t, n.adminA, func(r *Roster) {
			k, err := NewSecrets(r, []SecretsReader{n.line(t, n.laptop, n.lapV)}, SecretsKeysOf([]*Roster{n.r}, n.lapV), 0)
			if err != nil {
				t.Fatal(err)
			}
			keys = append(keys, k)
		})
	}
	n.sign(t, n.adminA, func(r *Roster) {
		if err := LetInSecrets(r, keys[3], n.third.dev.ID, n.vk(t, n.third, n.thirdV)); err != nil {
			t.Fatal(err)
		}
	})
	for who, k := range map[string]*ecdh.PrivateKey{"the code": n.code.BoxKey(), "the one let in last": n.thirdV, "the laptop": n.lapV} {
		ring := SecretsKeysOf([]*Roster{n.r}, k)
		for i, key := range keys {
			if !slices.Contains(ring.Of(uint64(i)+1), key) {
				t.Errorf("%s doesn't open key %d", who, i+1)
			}
		}
		if len(ring) != 4 || ring[0].Key != keys[3] {
			t.Errorf("%s opens %d keys, the first %d", who, len(ring), ring[0].Epoch)
		}
	}
	if ring := SecretsKeysOf([]*Roster{&with, n.r}, n.deskV); len(ring) != 1 || ring[0].Key != keys[0] {
		t.Errorf("the desktop, which left, opens %d keys", len(ring))
	}
}

// A vault key is the computer's own word, and a computer's that can be wrapped
// for. A server has none.
func TestAVaultKeyIsItsComputersOwn(t *testing.T) {
	n := newVaulted(t)
	net := n.r.Network
	good := n.vk(t, n.laptop, n.lapV)
	if err := good.Check(net, n.laptop.dev); err != nil {
		t.Fatal(err)
	}
	low := func(b []byte) VaultKey {
		sig, err := sign(n.laptop.key, domainVaultKey, net, vaultWord(b, n.laptop.dev.Admin))
		if err != nil {
			t.Fatal(err)
		}
		return VaultKey{Key: b, Sig: sig}
	}
	one := make([]byte, 32)
	one[0] = 1
	boxed := low(n.laptop.dev.BoxKey)
	swapped, loose := n.laptop.dev, n.laptop.dev
	swapped.Admin, loose.Admin = pubOf(n.adminC), nil
	for what, c := range map[string]struct {
		net string
		vk  VaultKey
		d   Device
	}{
		"another computer's": {net, good, n.desktop.dev},
		"another network's":  {NewID(), good, n.laptop.dev},
		"a server's":         {net, n.vk(t, n.server, n.deskV), n.server.dev},
		"with another admin key in the line, its": {net, good, swapped},
		"with no admin key in the line, its":      {net, good, loose},
		"a zero key":                              {net, low(make([]byte, 32)), n.laptop.dev},
		"a low-order key":                         {net, low(one), n.laptop.dev},
		"a short key":                             {net, low(good.Key[:31]), n.laptop.dev},
		"its box key":                             {net, boxed, n.laptop.dev},
		"nothing":                                 {net, VaultKey{}, n.laptop.dev},
	} {
		if err := c.vk.Check(c.net, c.d); !errors.Is(err, ErrVaultKey) {
			t.Errorf("%s vault key is taken: %v", what, err)
		}
	}
	// None of them is wrapped for.
	key := n.on(t)
	r := n.r.Next()
	if err := LetInSecrets(&r, key, n.third.dev.ID, good); err == nil {
		t.Error("the laptop's key is let in as the third's")
	}
	if err := LetInSecrets(&r, key, n.server.dev.ID, n.vk(t, n.server, n.thirdV)); err == nil {
		t.Error("a server is let in")
	}
	if _, err := NewSecrets(&r, []SecretsReader{n.line(t, n.laptop, n.lapV), n.line(t, n.server, n.thirdV)}, nil, 0); err != nil || len(r.Secrets.Readers) != 1 {
		t.Errorf("a new key is wrapped for %d, with a server among them: %v", len(r.Secrets.Readers), err)
	}
}

// What an admin key may change of who opens the secrets, one thing at a time.
// The laptop and the desktop are let in, and the third isn't.
func TestWhoMayChangeWhoOpensTheSecrets(t *testing.T) {
	n := newVaulted(t)
	none := *n.r
	key := n.on(t)
	ring := SecretsKeysOf([]*Roster{n.r}, n.lapV)
	fresh := func(r *Roster, readers ...SecretsReader) {
		if _, err := NewSecrets(r, readers, ring, 0); err != nil {
			t.Fatal(err)
		}
	}
	lap, desk, third := n.line(t, n.laptop, n.lapV), n.line(t, n.desktop, n.deskV), n.line(t, n.third, n.thirdV)
	let := func(r *Roster, m member, v *ecdh.PrivateKey) {
		if err := LetInSecrets(r, key, m.dev.ID, n.vk(t, m, v)); err != nil {
			t.Fatal(err)
		}
	}
	other, err := NewVaultKey()
	if err != nil {
		t.Fatal(err)
	}
	drop := func(r *Roster, m member) { r.Drop(m.dev.ID) }
	type change struct {
		by   ed25519.PrivateKey
		edit func(r *Roster)
		want error // nil for one that is good
	}
	due := *n.r
	due.Secrets = due.Secrets.clone()
	due.Secrets.Due = true
	orphan := *n.r
	orphan.Secrets = orphan.Secrets.clone()
	orphan.Secrets.Readers, orphan.Secrets.Due = nil, true
	one := *n.r
	one.Secrets = one.Secrets.clone()
	one.Secrets.Readers = one.Secrets.Readers[:1]
	// gone is n.r with the desktop removed and its line left, as an older kakel
	// leaves it.
	gone := *n.r
	gone.Devices, gone.Admins = slices.Clone(gone.Devices), slices.Clone(gone.Admins)
	gone.Drop(n.desktop.dev.ID)
	gone.Admins = slices.DeleteFunc(gone.Admins, func(a ed25519.PublicKey) bool { return bytes.Equal(a, pubOf(n.adminB)) })
	back := func(r *Roster, admin ed25519.PrivateKey) {
		d := n.desktop.dev
		d.Admin = pubOf(admin)
		r.Devices = append(r.Devices, d)
		if !r.IsAdminKey(d.Admin) {
			r.Admins = append(r.Admins, d.Admin)
		}
	}
	adminD := newAdminKey(t)
	// loose is r with those lines' admin keys not on them.
	loose := func(r *Roster, at ...int) *Roster {
		c := *r
		c.Devices = slices.Clone(r.Devices)
		for _, i := range at {
			c.Devices[i].Admin = nil
		}
		return &c
	}
	above := func(r *Roster, above uint64, readers ...SecretsReader) {
		if _, err := NewSecrets(r, readers, ring, above); err != nil {
			t.Fatal(err)
		}
	}
	high := *n.r
	above(&high, highEpoch-1, lap, desk)
	for _, c := range []struct {
		what string
		from *Roster
		change
	}{
		{"nothing", n.r, change{n.adminC, func(*Roster) {}, nil}},
		{"turned on", &none, change{n.adminC, func(r *Roster) { fresh(r, third) }, nil}},
		{"turned on for another", &none, change{n.adminC, func(r *Roster) { fresh(r, lap) }, ErrSecretsRule}},
		{"turned on for two", &none, change{n.adminC, func(r *Roster) { fresh(r, lap, third) }, ErrSecretsRule}},
		{"turned on for nobody", &none, change{n.adminC, func(r *Roster) { fresh(r) }, ErrSecretsRule}},
		{"turned on at a high number", &none, change{n.adminC, func(r *Roster) {
			if _, err := NewSecrets(r, []SecretsReader{third}, nil, MaxRevision-1); err != nil {
				t.Fatal(err)
			}
		}, ErrEpochJump}},
		{"turned on with a key that is another's", &none, change{n.adminC, func(r *Roster) {
			fresh(r, third)
			r.Secrets.Readers[0].Vault = n.vk(t, n.laptop, other)
		}, ErrSecretsRule}},
		{"a reader lets the third in", n.r, change{n.adminB, func(r *Roster) { let(r, n.third, n.thirdV) }, nil}},
		{"the third lets itself in", n.r, change{n.adminC, func(r *Roster) { let(r, n.third, n.thirdV) }, ErrSecretsRule}},
		{"the third makes a new key", n.r, change{n.adminC, func(r *Roster) { fresh(r, lap, desk, third) }, ErrSecretsRule}},
		{"a reader makes a new key for all", n.r, change{n.adminB, func(r *Roster) { fresh(r, lap, desk) }, nil}},
		{"a reader makes a new key for itself alone", n.r, change{n.adminB, func(r *Roster) { fresh(r, desk) }, ErrSecretsRule}},
		{"a reader makes a new key, and isn't let in with it", n.r, change{n.adminB, func(r *Roster) { fresh(r, lap) }, ErrSecretsRule}},
		{"a reader makes a new key for those left, and leaves", n.r, change{n.adminB, func(r *Roster) { drop(r, n.desktop); fresh(r, lap) }, ErrSecretsRule}},
		{"a reader takes the other out", n.r, change{n.adminB, func(r *Roster) { r.DropSecretsReaders(n.laptop.dev.ID) }, ErrSecretsRule}},
		{"a reader takes itself out, due", n.r, change{n.adminB, func(r *Roster) { r.DropSecretsReaders(n.desktop.dev.ID) }, nil}},
		{"a reader takes itself out, unsaid", n.r, change{n.adminB, func(r *Roster) {
			r.DropSecretsReaders(n.desktop.dev.ID)
			r.Secrets.Due = false
		}, ErrSecretsRule}},
		{"a reader takes all away", n.r, change{n.adminB, func(r *Roster) { r.Secrets = nil }, ErrSecretsRule}},
		{"the third takes all away", n.r, change{n.adminC, func(r *Roster) { r.Secrets = nil }, ErrSecretsRule}},
		{"the last reader takes all away", &one, change{n.adminA, func(r *Roster) { r.Secrets = nil }, nil}},
		{"another takes all away from the last", &one, change{n.adminB, func(r *Roster) { r.Secrets = nil }, ErrSecretsRule}},
		{"a removal, new key", n.r, change{n.adminA, func(r *Roster) { drop(r, n.desktop); fresh(r, lap) }, nil}},
		{"a removal by the third, due", n.r, change{n.adminC, func(r *Roster) { drop(r, n.desktop); r.DropSecretsReaders() }, nil}},
		{"a removal by the third, unsaid", n.r, change{n.adminC, func(r *Roster) {
			drop(r, n.desktop)
			r.DropSecretsReaders()
			r.Secrets.Due = false
		}, ErrSecretsRule}},
		{"a removal by an older kakel, the line left", n.r, change{n.adminC, func(r *Roster) { drop(r, n.desktop) }, nil}},
		{"due is taken back", &due, change{n.adminA, func(r *Roster) { r.Secrets.Due = false }, ErrSecretsRule}},
		{"due is settled", &due, change{n.adminA, func(r *Roster) { fresh(r, lap, desk) }, nil}},
		{"due is settled by the third", &due, change{n.adminC, func(r *Roster) { fresh(r, lap, desk) }, ErrSecretsRule}},
		{"a new key that is due", n.r, change{n.adminA, func(r *Roster) { fresh(r, lap, desk); r.Secrets.Due = true }, ErrSecretsRule}},
		{"a new key for another code", n.r, change{n.adminA, func(r *Roster) {
			was := r.RecoveryBoxKey
			r.RecoveryBoxKey = other.PublicKey().Bytes()
			fresh(r, lap, desk)
			r.RecoveryBoxKey = was
		}, ErrSecretsRule}},
		// One that starts anew knows of keys with higher numbers than the last.
		{"a number skipped", n.r, change{n.adminA, func(r *Roster) { above(r, 5, lap, desk) }, nil}},
		{"the highest number", n.r, change{n.adminA, func(r *Roster) { above(r, highEpoch-1, lap, desk) }, nil}},
		{"a higher one", n.r, change{n.adminA, func(r *Roster) { above(r, highEpoch, lap, desk) }, ErrEpochJump}},
		{"the one after the highest", &high, change{n.adminA, func(r *Roster) { above(r, 0, lap, desk) }, nil}},
		{"one far after the highest", &high, change{n.adminA, func(r *Roster) { above(r, highEpoch+epochStep, lap, desk) }, ErrEpochJump}},
		{"nobody is left, and the third starts with a higher number", &orphan, change{n.adminC, func(r *Roster) { above(r, 9, third) }, nil}},
		{"a number back", n.r, change{n.adminA, func(r *Roster) { fresh(r, lap, desk); r.Secrets.Epoch = 1; r.Secrets.KeyCheck = key.Check() }, ErrKeyChanged}},
		{"another key with the number", n.r, change{n.adminA, func(r *Roster) { r.Secrets.KeyCheck = n.key.Check() }, ErrKeyChanged}},
		{"the code's box is replaced", n.r, change{n.adminA, func(r *Roster) { r.Secrets.Recovery = []byte("nothing") }, ErrSecretsRule}},
		{"the code's box is another's", n.r, change{n.adminA, func(r *Roster) { r.Secrets.RecoveryFor = other.PublicKey().Bytes() }, ErrSecretsRule}},
		{"the third bends a box", n.r, change{n.adminC, func(r *Roster) { r.Secrets.Readers[0].Box = []byte("nothing") }, ErrSecretsRule}},
		{"a reader's key changes by the third", n.r, change{n.adminC, func(r *Roster) { let(r, n.desktop, other) }, ErrSecretsRule}},
		{"a reader's key changes by a reader", n.r, change{n.adminA, func(r *Roster) { let(r, n.desktop, other) }, nil}},
		{"a key planted for one that stays", n.r, change{n.adminA, func(r *Roster) {
			let(r, n.desktop, n.deskV)
			i := slices.IndexFunc(r.Secrets.Readers, func(x SecretsReader) bool { return x.Device == n.desktop.dev.ID })
			r.Secrets.Readers[i].Vault = n.vk(t, n.laptop, other)
		}, ErrSecretsRule}},
		{"nobody is left, and the third starts anew", &orphan, change{n.adminC, func(r *Roster) { fresh(r, third) }, nil}},
		{"nobody is left, and the third lets another in", &orphan, change{n.adminC, func(r *Roster) { fresh(r, lap) }, ErrSecretsRule}},
		{"nobody is left, and it is taken away", &orphan, change{n.adminC, func(r *Roster) { r.Secrets = nil }, ErrSecretsRule}},
		// Its key is tied to no line yet, as from before they were.
		{"a loose key turns it on", loose(&none, 3), change{n.adminC, func(r *Roster) { r.Devices[3].Admin = pubOf(n.adminC); fresh(r, third) }, nil}},
		{"a loose key turns it on, and says not whose it is", loose(&none, 3), change{n.adminC, func(r *Roster) { fresh(r, third) }, ErrSecretsRule}},
		{"a loose key removes a reader", loose(n.r, 3), change{n.adminC, func(r *Roster) { drop(r, n.desktop); r.DropSecretsReaders() }, nil}},
		{"a loose key says it is a reader, for a new key", loose(n.r, 3, 1), change{n.adminC, func(r *Roster) { r.Devices[1].Admin = pubOf(n.adminC); fresh(r, lap, desk) }, ErrSecretsRule}},
		{"a loose key says it is a reader, to let itself in", loose(n.r, 3, 1), change{n.adminC, func(r *Roster) {
			r.Devices[1].Admin, r.Devices[3].Admin = pubOf(n.adminC), pubOf(n.adminC)
			let(r, n.third, n.thirdV)
		}, ErrSecretsRule}},
		// The line of one that left doesn't count again.
		{"one that left is put back, with its line", &gone, change{n.adminC, func(r *Roster) { back(r, n.adminB) }, ErrSecretsRule}},
		{"one that left is put back, with its line and a thief's admin key", &gone, change{n.adminC, func(r *Roster) { back(r, adminD) }, ErrSecretsRule}},
		{"one that left is put back, with its line off", &gone, change{n.adminC, func(r *Roster) { r.DropSecretsReaders(); back(r, n.adminB) }, nil}},
		{"one that left is put back, and let in by a reader", &gone, change{n.adminA, func(r *Roster) {
			back(r, n.adminB)
			let(r, n.desktop, n.deskV)
		}, nil}},
		{"the line of one that left stays", &gone, change{n.adminC, func(*Roster) {}, nil}},
		// Nor does a line with an admin key that its computer didn't name.
		{"a reader's line gets the third's admin key, for a new key", n.r, change{n.adminC, func(r *Roster) {
			r.Devices[1].Admin = pubOf(n.adminC)
			fresh(r, lap, third)
		}, ErrSecretsRule}},
	} {
		t.Run(c.what, func(t *testing.T) {
			was := n.r
			defer func() { n.r = was }()
			n.r = c.from
			if _, err := n.try(t, c.by, c.edit); c.want == nil && err != nil || c.want != nil && !errors.Is(err, c.want) {
				t.Errorf("got %v, want %v", err, c.want)
			}
		})
	}
}

// A new key gets a number that no key had, also after a thief started with a low
// one, or with the highest. What was sealed before opens still, whatever its number.
func TestNoNumberIsUsedAgain(t *testing.T) {
	n := newVaulted(t)
	with := func(epochs ...uint64) (rs []*Roster) {
		for _, e := range epochs {
			r := *n.r
			if e > 0 {
				r.Secrets = &Secrets{Epoch: e}
			}
			rs = append(rs, &r)
		}
		return rs
	}
	for _, c := range []struct {
		seen []uint64
		want uint64
	}{
		{nil, 0}, {[]uint64{0}, 0}, {[]uint64{1, 2, 0}, 2}, {[]uint64{1, 2, 0, 1}, 2},
		{[]uint64{1, 2, highEpoch}, highEpoch}, {[]uint64{1, 2, highEpoch, 0}, 2},
		{[]uint64{1, highEpoch, highEpoch + 1, 0, highEpoch}, highEpoch + 1},
		{[]uint64{highEpoch + 3*epochStep, 0, highEpoch}, highEpoch + epochStep - 1},
	} {
		rs := with(c.seen...)
		var top *Secrets
		if len(rs) > 0 {
			top = rs[len(rs)-1].Secrets
		}
		if got := SecretsAbove(top, rs); got != c.want || got+1 > mostEpoch(top) {
			t.Errorf("after %d the next is above %d, not %d", c.seen, got, c.want)
		}
	}
	// A key with a higher number than the one it is sealed in.
	old := NumberedKey{highEpoch + 1, SecretsKey{1}}
	r := n.r.Next()
	key, err := NewSecrets(&r, []SecretsReader{n.line(t, n.laptop, n.lapV)}, SecretsRing{old}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if ring := SecretsKeysOf([]*Roster{&r}, n.lapV); len(ring) != 2 || !slices.Contains(ring, old) || !slices.Contains(ring, NumberedKey{1, key}) {
		t.Errorf("it opens %d keys", len(ring))
	}
}

// Who says that a new key is due: the word itself, one of the readers that isn't
// in the network, one with a key that isn't its own, and another recovery code.
func TestWhenANewSecretsKeyIsDue(t *testing.T) {
	n := newVaulted(t)
	if n.r.SecretsDue() {
		t.Error("due with syncing off")
	}
	n.on(t)
	if n.r.SecretsDue() {
		t.Error("due at once")
	}
	for what, edit := range map[string]func(r *Roster){
		"said":                 func(r *Roster) { r.Secrets.Due = true },
		"a reader left":        func(r *Roster) { r.Drop(n.desktop.dev.ID) },
		"another code":         func(r *Roster) { r.RecoveryBoxKey = n.lapV.PublicKey().Bytes() },
		"a key not its own":    func(r *Roster) { r.Secrets.Readers[1].Vault.Sig[0]++ },
		"a reader is a server": func(r *Roster) { r.Devices[1].Role = RoleServer },
	} {
		r := n.r.Next()
		if edit(&r); !r.SecretsDue() {
			t.Errorf("%s: not due", what)
		}
	}
}

// The recovery code may change all of it but the number, which never goes down.
func TestTheSheetOnTheSecrets(t *testing.T) {
	n := newVaulted(t)
	n.on(t)
	n.sign(t, n.adminA, func(r *Roster) {
		if _, err := NewSecrets(r, r.SecretsReaders(), nil, 0); err != nil {
			t.Fatal(err)
		}
	})
	code := n.code.AdminKey()
	for what, c := range map[string]struct {
		edit func(r *Roster)
		want error
	}{
		"taken away": {func(r *Roster) { r.Secrets = nil }, nil},
		"a new key, far up": {func(r *Roster) {
			if _, err := NewSecrets(r, []SecretsReader{n.line(t, n.laptop, n.lapV)}, nil, 1000); err != nil {
				t.Fatal(err)
			}
		}, nil},
		"a number back": {func(r *Roster) { r.Secrets.Epoch = 1 }, ErrEpochBack},
	} {
		sr, err := func() (SignedRoster, error) {
			r := n.r.Next()
			c.edit(&r)
			s, _, err := Sign(r, code)
			return s, err
		}()
		if err == nil {
			_, err = Verify(n.r, sr)
		}
		if !errors.Is(err, c.want) {
			t.Errorf("%s: %v", what, err)
		}
	}
}

func inviteFor(t *testing.T, r *Roster, role Role) Invite {
	t.Helper()
	inv, err := NewInvite(r, role, time.Hour, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return inv
}

// A join's sealed word has the vault key, and only the one that joins can name
// it. A server's is left out on both sides.
func TestAnEnrolmentCarriesTheVaultKey(t *testing.T) {
	n := newVaulted(t)
	joins, admin := newMember(t, RoleAdmin), newAdminKey(t)
	joins.dev.Admin = pubOf(admin)
	inv := inviteFor(t, n.r, RoleAdmin)
	good := n.vk(t, joins, n.thirdV)
	joins.dev.Admin = nil
	box, err := inv.Enrol("new", joins.dev, joins.key, pubOf(admin), &good)
	if err != nil {
		t.Fatal(err)
	}
	e, err := inv.OpenEnrolment(box, time.Now())
	if err != nil || e.Vault == nil || !bytes.Equal(e.Vault.Key, good.Key) {
		t.Fatalf("the enrolment has %v, %v", e.Vault, err)
	}
	if box, err = inv.Enrol("new", joins.dev, joins.key, pubOf(admin), nil); err != nil {
		t.Fatal(err)
	}
	if e, err := inv.OpenEnrolment(box, time.Now()); err != nil || e.Vault != nil {
		t.Errorf("without one it has %v, %v", e.Vault, err)
	}
	theirs := n.vk(t, n.desktop, n.thirdV)
	if box, err = inv.Enrol("new", joins.dev, joins.key, pubOf(admin), &theirs); err == nil {
		_, err = inv.OpenEnrolment(box, time.Now())
	}
	if err == nil {
		t.Error("another computer's vault key is taken")
	}
	srv := inviteFor(t, n.r, RoleServer)
	s := newMember(t, RoleServer)
	vk := n.vk(t, s, n.thirdV)
	if box, err = srv.Enrol("new", s.dev, s.key, nil, &vk); err != nil {
		t.Fatal(err)
	}
	if e, err := srv.OpenEnrolment(box, time.Now()); err != nil || e.Vault != nil {
		t.Errorf("a server's has %v, %v", e.Vault, err)
	}
}

// The words are the same on every computer, for good: two versions of kakel
// show them side by side.
func TestFourWordsStayTheSame(t *testing.T) {
	all := strings.Fields(wordList)
	if len(all) != 2048 || len(slices.Compact(slices.Sorted(slices.Values(all)))) != 2048 {
		t.Fatalf("%d words", len(all))
	}
	for _, c := range []struct {
		purpose string
		parts   [][]byte
		want    string
	}{
		{"a", [][]byte{[]byte("one"), []byte("two")}, "toy race brave help"},
		{"b", [][]byte{[]byte("one"), []byte("two")}, "chef range vacuum taste"},
		{"a", [][]byte{[]byte("onet"), []byte("wo")}, "regret program excite hill"},
	} {
		if got := FourWords(c.purpose, c.parts...); got != c.want {
			t.Errorf("%s %s: %q", c.purpose, base64.StdEncoding.EncodeToString(bytes.Join(c.parts, []byte("|"))), got)
		}
	}
}

// The most earlier keys and the most computers let in still fit in a version
// that an admin key signs.
func TestTheMostKeysAndReadersFitInAVersion(t *testing.T) {
	n := newVaulted(t)
	n.on(t)
	var before SecretsRing
	for i := range 5000 {
		k, err := newSecretsKey()
		if err != nil {
			t.Fatal(err)
		}
		before = append(before, NumberedKey{uint64(i + 1), k})
	}
	var sr SignedRoster
	for _, readers := range []int{2, mostReaders} {
		sr, _ = next(t, n.r, n.adminA, func(r *Roster) {
			lines := r.SecretsReaders()
			for len(lines) < readers {
				m, admin := newMember(t, RoleAdmin), newAdminKey(t)
				v, err := NewVaultKey()
				if err != nil {
					t.Fatal(err)
				}
				m.dev.Admin = pubOf(admin)
				r.Devices, r.Admins = append(r.Devices, m.dev), append(r.Admins, pubOf(admin))
				lines = append(lines, n.line(t, m, v))
			}
			if _, err := NewSecrets(r, lines, before, 0); err != nil {
				t.Fatal(err)
			}
		})
		t.Logf("%d let in and %d earlier keys of 5000: %d of %d bytes", readers, mostPastKeys, len(sr.Data), MostRoster)
		if len(sr.Data) > MostRoster {
			t.Errorf("a version with %d let in is too large: %d bytes", readers, len(sr.Data))
		}
	}
}
