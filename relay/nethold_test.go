//go:build !js

package relay

import (
	"bytes"
	"crypto/ed25519"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/marrasen/kakel/network"
)

// newCode has fresh take the old recovery code's place, as each use does.
func newCode(r *network.Roster, fresh network.RecoveryCode) {
	r.RecoveryKey, r.RecoveryBoxKey = fresh.AdminKey().Public().(ed25519.PublicKey), fresh.BoxKey().PublicKey().Bytes()
}

// Who has the recovery code has the relay hold others' pushes back while it
// signs on top of what it read, so nobody is faster. Nobody else can ask for
// it, and it ends by itself.
func TestTheRecoveryCodeHasOtherPushesWait(t *testing.T) {
	n := newTestNet(t)
	n.pushed()
	laptop, desktop, code := n.client(n.laptop.key), n.client(n.desktop.key), n.client(n.code.AdminKey())
	if p, err := laptop.RostersHeld(ctx(t), 0); err != nil || p.Held || p.Top == nil || p.Top.Version != 1 {
		t.Fatalf("a laptop's key asks the relay to hold: %+v, %v", p, err)
	}
	if p, err := code.Rosters(ctx(t), 0); err != nil || p.Held {
		t.Fatalf("it holds unasked: %v, %v", p.Held, err)
	}
	p, err := code.RostersHeld(ctx(t), 0)
	if err != nil || !p.Held || !bytes.Equal(p.Top.Hash, n.r1.Hash()) {
		t.Fatalf("the code asks the relay to hold: %+v, %v", p, err)
	}
	// The thief pushes first, and waits.
	thiefs, _ := n.next(n.r1, n.admin, func(r *network.Roster) { r.PhoneNames = true })
	done := make(chan error, 1)
	go func() {
		_, err := desktop.PushRosters(ctx(t), RosterPush{Base: 1, Rosters: []network.SignedRoster{thiefs}})
		done <- err
	}()
	select {
	case err := <-done:
		t.Fatalf("a push went past the hold: %v", err)
	case <-time.After(500 * time.Millisecond):
	}
	// What only reads goes on.
	if _, err := laptop.Rosters(ctx(t), 0); err != nil {
		t.Errorf("a read waits too: %v", err)
	}
	fresh, err := network.NewRecoveryCode()
	if err != nil {
		t.Fatal(err)
	}
	sheets, _ := n.next(n.r1, n.code.AdminKey(), func(r *network.Roster) {
		r.Drop(n.desktop.dev.ID)
		newCode(r, fresh)
	})
	if _, err := code.PushRosters(ctx(t), RosterPush{Base: 1, Rosters: []network.SignedRoster{sheets}}); err != nil {
		t.Fatalf("the sheet's version: %v", err)
	}
	if err := <-done; err == nil {
		t.Error("the thief's push was taken after the sheet's")
	}
	if p, err := laptop.Rosters(ctx(t), 0); err != nil || p.Top.Version != 2 || !bytes.Equal(p.Rosters[1].Data, sheets.Data) {
		t.Errorf("the relay holds %+v, %v", p.Top, err)
	}
}

// A push begun before the hold, its last byte held back until the sheet's user
// has read the roster, isn't taken before what the sheet signs.
func TestAPushHeldBackDoesNotPassTheHold(t *testing.T) {
	for _, door := range []string{netRoster, netTold} {
		n := newTestNet(t)
		n.pushed()
		thief, code := n.client(n.desktop.key), n.client(n.code.AdminKey())
		v2, _ := n.next(n.r1, n.admin, func(r *network.Roster) { r.PhoneNames = true })
		push := RosterPush{Base: 1, Rosters: []network.SignedRoster{n.v1, v2}}
		method := http.MethodPost
		if door == netRoster {
			method, push.Rosters = http.MethodPut, push.Rosters[1:]
		}
		body, err := json.Marshal(push)
		if err != nil {
			t.Fatal(err)
		}
		if err := thief.setup(); err != nil {
			t.Fatal(err)
		}
		pr, pw := io.Pipe()
		req, err := http.NewRequestWithContext(ctx(t), method, thief.to(door), pr)
		if err != nil {
			t.Fatal(err)
		}
		done := make(chan int, 1)
		go func() {
			res, err := thief.client.Do(req)
			if err != nil {
				t.Errorf("%s: %v", door, err)
				done <- 0
				return
			}
			_ = res.Body.Close()
			done <- res.StatusCode
		}()
		if _, err := pw.Write(body[:len(body)-1]); err != nil {
			t.Fatal(err)
		}
		// It reads the body by now.
		for start := time.Now(); ; time.Sleep(5 * time.Millisecond) {
			s, _ := n.running()
			if len(s.heavy) > 0 {
				break
			}
			if time.Since(start) > 5*time.Second {
				t.Fatalf("%s: the push never began", door)
			}
		}
		if p, err := code.RostersHeld(ctx(t), 0); err != nil || !p.Held {
			t.Fatalf("%+v, %v", p, err)
		}
		_, _ = pw.Write(body[len(body)-1:])
		_ = pw.Close()
		if status := <-done; status == http.StatusOK {
			t.Errorf("%s: a push held back got past the hold", door)
		}
		fresh, err := network.NewRecoveryCode()
		if err != nil {
			t.Fatal(err)
		}
		sheets, _ := n.next(n.r1, n.code.AdminKey(), func(r *network.Roster) { r.Drop(n.desktop.dev.ID); newCode(r, fresh) })
		if _, err := code.PushRosters(ctx(t), RosterPush{Base: 1, Rosters: []network.SignedRoster{sheets}}); err != nil {
			t.Fatalf("%s: the sheet's version: %v", door, err)
		}
		if p, err := n.client(n.laptop.key).Rosters(ctx(t), 1); err != nil || len(p.Rosters) != 1 || !bytes.Equal(p.Rosters[0].Data, sheets.Data) {
			t.Errorf("%s: the relay holds %d versions after the first, %v", door, len(p.Rosters), err)
		}
	}
}

// A hold with nothing signed ends, and the pushes go on.
func TestAHoldEndsByItself(t *testing.T) {
	n := newTestNet(t)
	n.pushed()
	if p, err := n.client(n.code.AdminKey()).RostersHeld(ctx(t), 0); err != nil || !p.Held {
		t.Fatalf("%+v, %v", p, err)
	}
	v2, _ := n.next(n.r1, n.admin, func(r *network.Roster) { r.PhoneNames = true })
	start := time.Now()
	if _, err := n.client(n.laptop.key).PushRosters(ctx(t), RosterPush{Base: 1, Rosters: []network.SignedRoster{v2}}); err != nil {
		t.Errorf("the push after it: %v", err)
	}
	if took := time.Since(start); took < holdFor/2 || took > holdMost {
		t.Errorf("the push waited %v", took)
	}
}

// One key keeps only a few pushes waiting: the rest are told to come back.
func TestOneKeyHasFewPushesWait(t *testing.T) {
	n := newTestNet(t)
	n.pushed()
	if p, err := n.client(n.code.AdminKey()).RostersHeld(ctx(t), 0); err != nil || !p.Held {
		t.Fatalf("%+v, %v", p, err)
	}
	v2, _ := n.next(n.r1, n.admin, func(r *network.Roster) { r.PhoneNames = true })
	errs := make(chan error, 2*mostHeldPer)
	for range cap(errs) {
		go func() {
			_, err := n.client(n.desktop.key).PushRosters(ctx(t), RosterPush{Base: 1, Rosters: []network.SignedRoster{v2}})
			errs <- err
		}()
	}
	for range mostHeldPer {
		select {
		case err := <-errs:
			refusedWith(t, err, http.StatusServiceUnavailable, "one more push")
		case <-time.After(holdFor - time.Second):
			t.Fatal("all of them wait")
		}
	}
}

// A kakel that only versions dropped since listed learns why it isn't let in,
// also once the relay started again. One that was told is said to the sheet's
// user, as it dropped its keys.
func TestADroppedKakelIsToldAfterARestart(t *testing.T) {
	n := newTestNet(t)
	n.pushed()
	late := newNetMember(t, network.RoleServer)
	v2, _ := n.next(n.r1, n.admin, func(r *network.Roster) { r.Devices = append(slices.Clone(r.Devices), late.dev) })
	laptop := n.client(n.laptop.key)
	if _, err := laptop.PushRosters(ctx(t), RosterPush{Base: 1, Rosters: []network.SignedRoster{v2}}); err != nil {
		t.Fatal(err)
	}
	fresh, err := network.NewRecoveryCode()
	if err != nil {
		t.Fatal(err)
	}
	// Signed beside it, as a relay of an older release leaves it.
	sheets, r2 := n.next(n.r1, n.code.AdminKey(), func(r *network.Roster) { newCode(r, fresh) })
	if _, err := n.client(n.code.AdminKey()).PushRosters(ctx(t), RosterPush{Base: 1, Rosters: []network.SignedRoster{sheets}}); err != nil {
		t.Fatal(err)
	}
	n.restart()
	if p, err := n.client(n.laptop.key).Rosters(ctx(t), 0); err != nil || !bytes.Equal(p.Top.Hash, r2.Hash()) || len(p.Told) > 0 {
		t.Fatalf("the relay holds %+v, %v", p, err)
	}
	proof, err := n.client(late.key).Removal(ctx(t))
	if err != nil || len(proof) != 1 || !bytes.Equal(proof[0].Data, sheets.Data) {
		t.Fatalf("it is told %d versions, %v", len(proof), err)
	}
	if _, err := n.client(late.key).Rosters(ctx(t), 0); !KeyRefused(err) {
		t.Errorf("it reads the roster: %v", err)
	}
	told := func() bool {
		p, err := n.client(n.laptop.key).Rosters(ctx(t), 0)
		return err == nil && slices.Equal(p.Told, []string{late.dev.ID})
	}
	for start := time.Now(); !told(); time.Sleep(20 * time.Millisecond) {
		if time.Since(start) > 5*time.Second {
			t.Fatal("nobody hears that it was told")
		}
	}
	n.restart()
	if !told() {
		t.Error("after a restart nobody hears that it was told")
	}
}
