package network

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func TestTheDataKeyIsWrappedForDevicesAndRecovery(t *testing.T) {
	n := newNet(t)
	key, _ := epochKeys(t, 1)
	for name, to := range map[string]member{"laptop": n.laptop, "server": n.server} {
		w, err := WrapDataKey(n.r1.Network, 1, key, to.dev.BoxKey)
		if err != nil {
			t.Fatal(err)
		}
		got, err := UnwrapDataKey(n.r1.Network, 1, w, to.box)
		if err != nil || got != key {
			t.Errorf("%s: unwrap %v", name, err)
		}
		if _, err := UnwrapDataKey(n.r1.Network, 2, w, to.box); !errors.Is(err, ErrNoKey) {
			t.Errorf("%s: a key wrapped for epoch 1 opened as epoch 2: %v", name, err)
		}
		if _, err := UnwrapDataKey(n.r1.Network, 1, w, n.desktop.box); !errors.Is(err, ErrNoKey) {
			t.Errorf("%s: another device's box key opened it: %v", name, err)
		}
	}
}

func TestRecoveryOpensTheDataKey(t *testing.T) {
	n := newNet(t)
	key, _ := epochKeys(t, 1)
	w, err := WrapDataKey(n.r1.Network, 1, key, n.r1.RecoveryBoxKey)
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
	got, err := UnwrapDataKey(n.r1.Network, 1, w, code.BoxKey())
	if err != nil {
		t.Fatal(err)
	}
	rec, err := OpenRecord(n.r1, Keyring{1: got}, nil, s)
	if err != nil || string(rec.Body) != `{"name":"nas"}` {
		t.Fatalf("read the config back: %v", err)
	}
	if !n.r1.IsAdminKey(pubOf(code.AdminKey())) {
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
	inv, err := NewInvite(n.r1, 15*time.Minute, now)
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
	sealed, err := got.Enrol("nas", joiner.dev, joiner.key)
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
	held, err := s.UseInvite(inv.ID(), now.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	e, err := held.OpenEnrolment(sealed, now.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if e.Name != "nas" || e.Device.Fingerprint() != joiner.dev.Fingerprint() {
		t.Fatalf("enrolment %+v", e)
	}
	if _, err := s.UseInvite(inv.ID(), now.Add(2*time.Minute)); !errors.Is(err, ErrInviteUsed) {
		t.Fatalf("a reused invite: %v", err)
	}

	// Late.
	late, _ := NewInvite(n.r1, 15*time.Minute, now)
	if err := s.AddInvite(late); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UseInvite(late.ID(), now.Add(16*time.Minute)); !errors.Is(err, ErrInviteExpired) {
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
	if _, err := inv.Enrol("nas", joiner.dev, n.server.key); err == nil {
		t.Fatal("enrolled with a device key that does not match")
	}
}
