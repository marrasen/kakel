//go:build !js

package relay

import (
	"crypto/ed25519"
	"crypto/rand"
	"net/netip"
	"testing"
	"time"

	"github.com/marrasen/kakel/network"
)

// A device of a role the relay doesn't know (a phone, one day), and a
// phone's WireGuard key used as a TLS key, open no door of the relay.
func TestAPhoneOpensNoDoor(t *testing.T) {
	n := newTestNet(t)
	n.pushed()
	phoneDev := newNetMember(t, "phone")
	wgPub, wgKey, _ := ed25519.GenerateKey(rand.Reader)
	v2, _ := n.next(n.r1, n.admin, func(r *network.Roster) {
		r.Devices = append(r.Devices, phoneDev.dev)
		r.Phones = []network.Phone{{ID: network.NewID(), WireGuard: []byte(wgPub), Addr: netip.MustParseAddr("10.98.98.2")}}
	})
	if _, err := n.client(n.laptop.key).PushRosters(ctx(t), RosterPush{Base: 1, Rosters: []network.SignedRoster{v2}}); err != nil {
		t.Fatal(err)
	}
	if _, err := n.client(n.laptop.key).Rosters(ctx(t), 0); err != nil {
		t.Fatalf("the laptop is refused too: %v", err)
	}
	for who, key := range map[string]ed25519.PrivateKey{"the phone device": phoneDev.key, "the phone's WireGuard key": wgKey} {
		c := n.client(key)
		doors := map[string]func() error{
			"roster": func() error { _, err := c.Rosters(ctx(t), 0); return err },
			"roster push": func() error {
				_, err := c.PushRosters(ctx(t), RosterPush{Base: 2, Rosters: []network.SignedRoster{v2}})
				return err
			},
			"removed":  func() error { _, err := c.Removal(ctx(t)); return err },
			"records":  func() error { _, err := c.Records(ctx(t), 0); return err },
			"push":     func() error { return c.PushRecords(ctx(t), RecordPush{}) },
			"keys":     func() error { _, err := c.Keys(ctx(t)); return err },
			"put keys": func() error { return c.PutKeys(ctx(t), WrappedKeys{Epoch: 1}) },
			"invite": func() error {
				return c.OpenInvite(ctx(t), phoneDev.dev.DeviceKey, time.Now().Add(time.Minute))
			},
			"enrol":   func() error { _, err := c.Enrolment(ctx(t), network.NewID()); return err },
			"control": func() error { ctl, err := c.Control(ctx(t)); closeCtl(ctl); return err },
			"join":    func() error { conn, err := c.Join(ctx(t), n.laptop.dev.ID); closeConn(conn); return err },
			"accept":  func() error { conn, err := c.Accept(ctx(t), "x", n.laptop.dev.ID); closeConn(conn); return err },
			"cert":    func() error { _, err := c.NewCert(ctx(t)); return err },
		}
		for door, try := range doors {
			if err := try(); err == nil {
				t.Errorf("%s opened the %s door", who, door)
			}
		}
	}
}

func closeCtl(c *NetControl) {
	if c != nil {
		_ = c.Close()
	}
}

func closeConn(c interface{ Close() error }) {
	if c != nil {
		_ = c.Close()
	}
}
