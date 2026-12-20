package network

import (
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestTheDataKeyIsWrappedForDevicesAndRecovery(t *testing.T) {
	n := newNet(t)
	key := n.key
	for name, to := range map[string]member{"laptop": n.laptop, "server": n.server} {
		w, err := WrapDataKey(n.r1, key, to.dev.BoxKey)
		if err != nil {
			t.Fatal(err)
		}
		got, err := UnwrapDataKey(n.r1, w, to.box)
		if err != nil || got != key {
			t.Errorf("%s: unwrap %v", name, err)
		}
		if _, err := UnwrapDataKey(atEpoch(n.r1, 2, key), w, to.box); !errors.Is(err, ErrNoKey) {
			t.Errorf("%s: a key wrapped for epoch 1 opened as epoch 2: %v", name, err)
		}
		if _, err := UnwrapDataKey(n.r1, w, n.desktop.box); !errors.Is(err, ErrNoKey) {
			t.Errorf("%s: another device's box key opened it: %v", name, err)
		}
	}
}

func TestRecoveryOpensTheDataKey(t *testing.T) {
	n := newNet(t)
	key := n.key
	w, err := WrapDataKey(n.r1, key, n.r1.RecoveryBoxKey)
	if err != nil {
		t.Fatal(err)
	}
	s := write(t, n, n.laptop, machine(NewID(), 1, `{"name":"nas"}`), 1, key)

	// A fresh kakel with only the code typed in from paper.
	typed := strings.ToLower(strings.ReplaceAll(n.code.String(), "-", " "))
	code, err := ParseRecoveryCode(typed)
	if err != nil {
		t.Fatal(err)
	}
	got, err := UnwrapDataKey(n.r1, w, code.BoxKey())
	if err != nil {
		t.Fatal(err)
	}
	rec, err := OpenRecord(n.r1, Keyring{1: got}, nil, s)
	if err != nil || string(rec.Body) != `{"name":"nas"}` {
		t.Fatalf("read the config back: %v", err)
	}
	if !n.r1.IsRecoveryKey(pubOf(code.AdminKey())) || !n.r1.IsAdminKey(pubOf(code.AdminKey())) {
		t.Fatal("the code's admin key is not an admin of the network")
	}
}

func TestARecoveryCodeIsLongAndCatchesTypos(t *testing.T) {
	c, err := NewRecoveryCode()
	if err != nil {
		t.Fatal(err)
	}
	if bits := 8 * len(c.secret); bits < 128 {
		t.Fatalf("the code has %d bits", bits)
	}
	s := c.String()
	if len(s) != 39 || strings.Count(s, "-") != 7 {
		t.Fatalf("the code reads %q", s)
	}
	back, err := ParseRecoveryCode(s)
	if err != nil || back != c {
		t.Fatalf("read back: %v", err)
	}
	typo := []byte(s)
	if typo[0] == 'A' {
		typo[0] = 'B'
	} else {
		typo[0] = 'A'
	}
	if _, err := ParseRecoveryCode(string(typo)); !errors.Is(err, ErrBadCode) {
		t.Fatalf("a typo: %v", err)
	}
	if _, err := ParseRecoveryCode(s[:20]); !errors.Is(err, ErrBadCode) {
		t.Fatalf("half a code: %v", err)
	}
	other, _ := NewRecoveryCode()
	if pubOf(other.AdminKey()).Equal(pubOf(c.AdminKey())) {
		t.Fatal("two codes gave one admin key")
	}
}

func TestAnInviteEnrolsOnce(t *testing.T) {
	n := newNet(t)
	now := time.Unix(1_800_000_000, 0)
	inv, err := NewInvite(n.r1, RoleServer, 15*time.Minute, now)
	if err != nil {
		t.Fatal(err)
	}
	// It travels as one line of text.
	got, err := ParseInvite(inv.String())
	if err != nil || got.ID() != inv.ID() {
		t.Fatalf("parse invite: %v", err)
	}
	if strings.Contains(inv.String(), "secret") {
		t.Fatal("the invite text is readable JSON")
	}
	if _, err := ParseInvite("kakelnet9.abc"); !errors.Is(err, ErrNewerInvite) {
		t.Fatalf("a newer invite: %v", err)
	}
	if _, err := Trust(n.v1, got.RosterHash); err != nil {
		t.Fatalf("the invite's roster: %v", err)
	}

	joiner := newMember(t, RoleServer)
	sealed, err := got.Enrol("nas", joiner.dev, joiner.key, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(sealed), "nas") {
		t.Fatal("the relay can read the joining kakel's name")
	}

	s, err := OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AddInvite(inv); err != nil {
		t.Fatal(err)
	}
	e, err := s.Enrol(inv.ID(), sealed, now.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if e.Name != "nas" || e.Device.Fingerprint() != joiner.dev.Fingerprint() {
		t.Fatalf("enrolment %+v", e)
	}
	if _, err := s.Enrol(inv.ID(), sealed, now.Add(2*time.Minute)); !errors.Is(err, ErrInviteUsed) {
		t.Fatalf("a reused invite: %v", err)
	}

	// Late.
	late, _ := NewInvite(n.r1, RoleServer, 15*time.Minute, now)
	if err := s.AddInvite(late); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Invite(late.ID(), now.Add(16*time.Minute)); !errors.Is(err, ErrInviteExpired) {
		t.Fatalf("a late invite: %v", err)
	}
	if _, err := inv.OpenEnrolment(sealed, now.Add(16*time.Minute)); !errors.Is(err, ErrInviteExpired) {
		t.Fatalf("a late enrolment: %v", err)
	}
	// Sealed for another invite, or changed on the way.
	if _, err := late.OpenEnrolment(sealed, now); !errors.Is(err, ErrForged) {
		t.Fatalf("an enrolment for another invite: %v", err)
	}
	bent := append([]byte(nil), sealed...)
	bent[len(bent)-1] ^= 1
	if _, err := inv.OpenEnrolment(bent, now); !errors.Is(err, ErrForged) {
		t.Fatalf("a changed enrolment: %v", err)
	}
	// The device key must be the one held.
	if _, err := inv.Enrol("nas", joiner.dev, n.server.key, nil, nil); err == nil {
		t.Fatal("enrolled with a device key that does not match")
	}
}

func TestARelayCannotHandOverADataKeyOfItsOwn(t *testing.T) {
	n := newNet(t)
	// An admin starts epoch 2 with a new key, named by its check.
	k2, _ := NewDataKey()
	v2, r2 := next(t, n.r1, n.adminA, func(r *Roster) { r.Epoch, r.KeyCheck = 2, k2.Check() })

	// The relay knows the laptop's box key, and wraps a key of its own
	// for it as epoch 2's. HPKE base mode does not say who wrapped it.
	evil, _ := NewDataKey()
	forged, err := WrapDataKey(atEpoch(r2, 2, evil), evil, n.laptop.dev.BoxKey)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := UnwrapDataKey(r2, forged, n.laptop.box); !errors.Is(err, ErrKeyCheck) {
		t.Fatalf("the relay's key: %v", err)
	}
	if _, err := WrapDataKey(r2, evil, n.laptop.dev.BoxKey); !errors.Is(err, ErrKeyCheck) {
		t.Fatalf("wrapping a key the roster does not name: %v", err)
	}
	// Nothing is sealed with it, and Seal takes the roster's epoch.
	r := machine(NewID(), 1, `{}`)
	r.Writer = n.laptop.dev.ID
	sr, _ := SignRecord(n.r1.Network, r, n.laptop.key)
	if _, err := Seal(r2, sr, evil, n.laptop.dev.ID, n.laptop.key); !errors.Is(err, ErrKeyCheck) {
		t.Fatalf("sealing with the relay's key: %v", err)
	}
	if s, err := Seal(r2, sr, k2, n.laptop.dev.ID, n.laptop.key); err != nil || s.Epoch != 2 {
		t.Fatalf("sealing with epoch 2's key: epoch %d, %v", s.Epoch, err)
	}

	// The store refuses the relay's key, and does not keep the first
	// key it was handed for good: a bad one held is replaced.
	s, err := OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := s.StartRoster(n.v1, n.r1); err != nil {
		t.Fatal(err)
	}
	if err := s.PutRoster(v2); err != nil {
		t.Fatal(err)
	}
	if err := s.PutWrappedKey(r2, forged, n.laptop.box); !errors.Is(err, ErrKeyCheck) {
		t.Fatalf("the store took the relay's key: %v", err)
	}
	s.mu.Lock()
	err = s.held(func() error { return s.writeNext(dirKeys, "2", forged) }) // as held before the check
	s.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	if kr, _ := s.Keyring(n.laptop.box); len(kr) != 0 {
		t.Fatalf("the keyring took the relay's key: %v", kr)
	}
	all, err := WrapForAll(r2, k2)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.PutWrappedKey(r2, all.Devices[n.laptop.dev.ID], n.laptop.box); err != nil {
		t.Fatal(err)
	}
	if kr, err := s.Keyring(n.laptop.box); err != nil || len(kr) != 1 || kr[2] != k2 {
		t.Fatalf("the keyring after the real key: %v %v", kr, err)
	}

	// The roster cannot swap the key without a new epoch, or go back.
	swap, _ := next(t, r2, n.adminA, func(r *Roster) { r.KeyCheck = evil.Check() })
	if _, err := Verify(r2, swap); !errors.Is(err, ErrKeyChanged) {
		t.Fatalf("a new key in the same epoch: %v", err)
	}
	back, _ := next(t, r2, n.adminA, func(r *Roster) { r.Epoch, r.KeyCheck = 1, n.key.Check() })
	if _, err := Verify(r2, back); !errors.Is(err, ErrEpochBack) {
		t.Fatalf("back to epoch 1: %v", err)
	}
}

func TestTheInviteSetsTheRole(t *testing.T) {
	n := newNet(t)
	now := time.Unix(1_800_000_000, 0)
	inv, err := NewInvite(n.r1, RoleServer, 15*time.Minute, now)
	if err != nil {
		t.Fatal(err)
	}
	got, err := ParseInvite(inv.String())
	if err != nil || got.Role != RoleServer {
		t.Fatalf("the parsed invite's role: %q %v", got.Role, err)
	}
	// The joining kakel asks to be an admin.
	joiner := newMember(t, RoleAdmin)
	sealed, err := got.Enrol("nas", joiner.dev, joiner.key, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	e, err := inv.OpenEnrolment(sealed, now)
	if err != nil {
		t.Fatal(err)
	}
	if e.Device.Role != RoleServer {
		t.Fatalf("the joining kakel chose its role: %q", e.Device.Role)
	}
	if _, err := NewInvite(n.r1, "root", time.Minute, now); !errors.Is(err, ErrRole) {
		t.Fatalf("an invite for a made-up role: %v", err)
	}
}

func TestAnEnrolmentCannotAddFieldsToTheRoster(t *testing.T) {
	n := newNet(t)
	now := time.Unix(1_800_000_000, 0)
	inv, _ := NewInvite(n.r1, RoleServer, 15*time.Minute, now)
	joiner := newMember(t, RoleServer)
	joiner.dev.Unknown = []byte(`{"relayAdmin":true}`)
	sealed, err := inv.Enrol("nas", joiner.dev, joiner.key, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	e, err := inv.OpenEnrolment(sealed, now)
	if err != nil {
		t.Fatal(err)
	}
	if len(e.Device.Unknown) != 0 {
		t.Fatalf("the enrolment carried %s into the device", e.Device.Unknown)
	}
}

func TestABadEnrolmentDoesNotBurnTheInvite(t *testing.T) {
	n := newNet(t)
	now := time.Unix(1_800_000_000, 0)
	inv, _ := NewInvite(n.r1, RoleServer, 15*time.Minute, now)
	s, err := OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AddInvite(inv); err != nil {
		t.Fatal(err)
	}
	joiner := newMember(t, RoleServer)
	sealed, _ := inv.Enrol("nas", joiner.dev, joiner.key, nil, nil)
	bent := append([]byte(nil), sealed...)
	bent[len(bent)-1] ^= 1
	if _, err := s.Enrol(inv.ID(), bent, now); !errors.Is(err, ErrForged) {
		t.Fatalf("a changed enrolment: %v", err)
	}
	// Reading the invite does not use it either.
	if _, err := s.Invite(inv.ID(), now); err != nil {
		t.Fatalf("the invite after a bad enrolment: %v", err)
	}
	if _, err := s.Invite(inv.ID(), now); err != nil {
		t.Fatalf("the invite read twice: %v", err)
	}
	if _, err := s.Enrol(inv.ID(), sealed, now); err != nil {
		t.Fatalf("the real enrolment: %v", err)
	}
	if _, err := s.Invite(inv.ID(), now); !errors.Is(err, ErrInviteUsed) {
		t.Fatalf("the invite once used: %v", err)
	}
}

func TestANewEpochIsWrappedForEveryoneAndRecovery(t *testing.T) {
	n := newNet(t)
	k2, _ := NewDataKey()
	_, r2 := next(t, n.r1, n.adminA, func(r *Roster) { r.Epoch, r.KeyCheck = 2, k2.Check() })
	w, err := WrapForAll(r2, k2)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range []member{n.laptop, n.desktop, n.server} {
		if got, err := UnwrapDataKey(r2, w.Devices[m.dev.ID], m.box); err != nil || got != k2 {
			t.Errorf("%s: %v", m.dev.ID, err)
		}
	}
	if got, err := UnwrapDataKey(r2, w.Recovery, n.code.BoxKey()); err != nil || got != k2 {
		t.Errorf("the recovery code: %v", err)
	}
	if len(w.Devices) != 3 {
		t.Errorf("wrapped for %d devices", len(w.Devices))
	}
	if _, err := WrapForAll(r2, n.key); !errors.Is(err, ErrKeyCheck) {
		t.Errorf("wrapping a key the roster does not name: %v", err)
	}
}

// A kakel joining as an admin brings its own admin key, inside what it
// signs; a server brings none, whatever it sends.
func TestAnAdminEnrolmentCarriesItsAdminKey(t *testing.T) {
	n := newNet(t)
	now := time.Unix(1_800_000_000, 0)
	joiner := newMember(t, RoleAdmin)
	adminPub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	inv, _ := NewInvite(n.r1, RoleAdmin, 15*time.Minute, now)
	if _, err := inv.Enrol("desk", joiner.dev, joiner.key, nil, nil); err == nil {
		t.Fatal("an admin enrolled with no admin key")
	}
	sealed, err := inv.Enrol("desk", joiner.dev, joiner.key, adminPub, nil)
	if err != nil {
		t.Fatal(err)
	}
	e, err := inv.OpenEnrolment(sealed, now)
	if err != nil {
		t.Fatal(err)
	}
	if !e.Admin.Equal(adminPub) {
		t.Fatalf("the enrolment's admin key is %x, want %x", e.Admin, adminPub)
	}
	srv, _ := NewInvite(n.r1, RoleServer, 15*time.Minute, now)
	sealed, err = srv.Enrol("nas", joiner.dev, joiner.key, adminPub, nil)
	if err != nil {
		t.Fatal(err)
	}
	if e, err = srv.OpenEnrolment(sealed, now); err != nil || e.Admin != nil {
		t.Fatalf("a server's enrolment carries admin key %x, %v", e.Admin, err)
	}
}
