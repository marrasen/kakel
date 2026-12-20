//go:build !js

package relay

import (
	"crypto/ed25519"
	"crypto/rand"
	"fmt"
	"slices"
	"testing"

	"github.com/marrasen/kakel/network"
)

// filled is a relay's versions where a stolen desktop let in fakes computers
// in each of many versions, with an honest one let in by the laptop before
// them, late, and one between them, later. The last version is the recovery
// sheet's, vouched for, without the desktop and all that came in since.
func filled(n *testNet, many, fakes int) (rs rosters, late, later netMember) {
	t := n.t
	t.Helper()
	_, laptop, _ := ed25519.GenerateKey(rand.Reader)
	_, desktop, _ := ed25519.GenerateKey(rand.Reader)
	late, later = newNetMember(t, network.RoleServer), newNetMember(t, network.RoleServer)
	cur := n.r1
	take := func(key ed25519.PrivateKey, edit func(*network.Roster)) {
		sr, r := n.next(cur, key, edit)
		rs.signed, rs.opened, cur = append(rs.signed, sr), append(rs.opened, r), r
	}
	take(n.admin, func(r *network.Roster) {
		r.Devices[0].Admin, r.Devices[1].Admin = laptop.Public().(ed25519.PublicKey), desktop.Public().(ed25519.PublicKey)
		r.Admins = []ed25519.PublicKey{r.Devices[0].Admin, r.Devices[1].Admin}
	})
	good := slices.Clone(cur.Devices)
	let := func(m netMember) {
		take(laptop, func(r *network.Roster) { r.Devices = append(slices.Clone(good), m.dev); good = r.Devices })
	}
	let(late)
	// Thousands of real keys take too long.
	made := 0
	for i := range many {
		take(desktop, func(r *network.Roster) {
			// Its own come first in the list.
			r.Devices = nil
			for range fakes {
				made++
				d := later.dev
				d.DeviceKey = fmt.Appendf(nil, "%032d", made)
				d.HostKey, d.BoxKey = d.DeviceKey, d.DeviceKey
				d.ID = network.DeviceID(d.DeviceKey)
				r.Devices = append(r.Devices, d)
			}
			r.Devices = append(r.Devices, good...)
		})
		if i == many/2 {
			let(later)
		}
	}
	fresh, err := network.NewRecoveryCode()
	if err != nil {
		t.Fatal(err)
	}
	take(n.code.AdminKey(), func(r *network.Roster) {
		r.Devices = []network.Device{good[0], n.server.dev}
		r.Admins = r.Admins[:1]
		newCode(r, fresh)
	})
	vouch, err := fresh.Vouch(cur)
	if err != nil {
		t.Fatal(err)
	}
	rs.vouch = &network.RecoveryVouch{Version: cur.Version, Sig: vouch}
	return rs, late, later
}

// The sheet's version fits whatever room it leaves in roster.json, also once
// the computers of the versions that made room are noted. And the relay still
// tells the user's own computers why they aren't let in, after a thief made
// up thousands.
func TestTheSheetsVersionAlwaysFits(t *testing.T) {
	full, late, later := filled(newTestNet(t), 24, 600)
	body, err := full.encode()
	if err != nil {
		t.Fatal(err)
	}
	for short := 1; short < len(body)/2; short += 7919 {
		rs := full
		most := len(body) - short
		got, err := rs.fit(most)
		if err != nil || len(got) > most {
			t.Fatalf("%d bytes too few of %d: it has %d, %v", short, len(body), len(got), err)
		}
	}
	rs := full
	if _, err := rs.fit(950 << 10); err != nil || len(rs.signed) != 1 {
		t.Fatalf("room for little more than the sheet's: %d versions are left, %v", len(rs.signed), err)
	}
	if len(rs.left) != mostLeftOut {
		t.Errorf("%d computers are noted, not %d", len(rs.left), mostLeftOut)
	}
	for what, m := range map[string]netMember{"before": late, "among": later} {
		if _, left := rs.leftOutProof(m.dev.ID); !left {
			t.Errorf("the computer let in %s the made-up ones isn't told", what)
		}
	}
}

// A relay that was off while a thief filled the network's other one, and while
// the recovery sheet was used, is given all of it at once by a kakel that
// comes back to it. It takes that, and the stolen computer is out there too.
func TestARelayThatWasOffTakesAllAThiefFilled(t *testing.T) {
	n := newTestNet(t)
	n.pushed()
	desktop := n.client(n.desktop.key)
	if _, err := desktop.Rosters(ctx(t), 0); err != nil {
		t.Fatal(err)
	}
	all, _, _ := filled(n, 100, 1100)
	if body, err := all.encode(); err != nil || len(body) < mostRosterBytes {
		t.Fatalf("%d bytes don't fill a relay: %v", len(body), err)
	}
	if _, err := n.client(n.laptop.key).PushRosters(longCtx(t), RosterPush{Base: 1, Rosters: all.signed, Vouch: all.vouch}); err != nil {
		t.Fatalf("it doesn't take them: %v", err)
	}
	if _, err := desktop.Rosters(ctx(t), 0); !KeyRefused(err) {
		t.Errorf("the stolen computer gets an answer still: %v", err)
	}
}
