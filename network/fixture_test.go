package network

import (
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"testing"
	"time"

	"github.com/marrasen/kakel/internal/sealbox"
)

// member is a device with its private keys, as a kakel holds them.
type member struct {
	dev Device
	key ed25519.PrivateKey
	box *ecdh.PrivateKey
}

func newMember(t testing.TB, role Role) member {
	t.Helper()
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	host, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	box, err := NewBoxKey()
	if err != nil {
		t.Fatal(err)
	}
	return member{
		dev: Device{ID: DeviceID(pub), Role: role, DeviceKey: pub, HostKey: host, BoxKey: box.PublicKey().Bytes()},
		key: key,
		box: box,
	}
}

func newAdminKey(t testing.TB) ed25519.PrivateKey {
	t.Helper()
	_, k, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func pubOf(k ed25519.PrivateKey) ed25519.PublicKey { return k.Public().(ed25519.PublicKey) }

// nw is a small network: a laptop and a desktop (admins) and a server,
// two admin keys, a recovery code, the data key of epoch 1, and version
// 1 of the roster.
type nw struct {
	laptop, desktop, server member
	adminA, adminB          ed25519.PrivateKey
	code                    RecoveryCode
	key                     DataKey
	v1                      SignedRoster
	r1                      *Roster
}

func newNet(t testing.TB) *nw {
	t.Helper()
	n := &nw{
		laptop:  newMember(t, RoleAdmin),
		desktop: newMember(t, RoleAdmin),
		server:  newMember(t, RoleServer),
		adminA:  newAdminKey(t),
		adminB:  newAdminKey(t),
	}
	var err error
	if n.code, err = NewRecoveryCode(); err != nil {
		t.Fatal(err)
	}
	if n.key, err = NewDataKey(); err != nil {
		t.Fatal(err)
	}
	pin := sha256.Sum256([]byte("relay cert"))
	r := Roster{
		Network:        NewID(),
		Version:        1,
		Devices:        []Device{n.laptop.dev, n.desktop.dev, n.server.dev},
		Admins:         []ed25519.PublicKey{pubOf(n.adminA), pubOf(n.adminB)},
		RecoveryKey:    pubOf(n.code.AdminKey()),
		RecoveryBoxKey: n.code.BoxKey().PublicKey().Bytes(),
		Epoch:          1,
		KeyCheck:       n.key.Check(),
		Relays:         []Relay{{Address: "home.example:7443", Pin: pin[:]}},
	}
	if n.v1, n.r1, err = Sign(r, n.adminA); err != nil {
		t.Fatal(err)
	}
	return n
}

// next signs the version after cur, edited by edit, with key.
func next(t testing.TB, cur *Roster, key ed25519.PrivateKey, edit func(*Roster)) (SignedRoster, *Roster) {
	t.Helper()
	r := cur.Next()
	if edit != nil {
		edit(&r)
	}
	s, back, err := Sign(r, key)
	if err != nil {
		t.Fatal(err)
	}
	return s, back
}

func without[T any](xs []T, drop func(T) bool) []T {
	var out []T
	for _, x := range xs {
		if !drop(x) {
			out = append(out, x)
		}
	}
	return out
}

// atEpoch is r as it would be at another epoch with another data key,
// for sealing records in tests. It is not signed.
func atEpoch(r *Roster, epoch uint64, key DataKey) *Roster {
	c := *r
	c.Epoch, c.KeyCheck = epoch, key.Check()
	return &c
}

var sealboxSeal = sealbox.Seal

var timeZero = time.Unix(0, 0)
