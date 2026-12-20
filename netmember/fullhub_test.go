package netmember

import (
	"context"
	"crypto/ed25519"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/relay"
)

// longCtx is for what reads or gives all that a full hub holds: with the race
// detector it takes far longer than ctxOf gives.
func longCtx(t *testing.T) context.Context {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	t.Cleanup(cancel)
	return ctx
}

// largest is the version after cur with as many of one thing as a hub
// takes, up to most, where add puts the n-th, and how many that is.
func largest(t *testing.T, cur *network.Roster, key ed25519.PrivateKey, most int, add func(r *network.Roster, n int)) (network.SignedRoster, int) {
	t.Helper()
	base := cur.Next()
	best, low, high := network.SignedRoster{}, 0, most
	for n := high; high-low > 20; n = (low + high) / 2 {
		nx := base
		nx.Devices, nx.Phones, nx.PhoneAddrs = slices.Clone(base.Devices), slices.Clone(base.Phones), slices.Clone(base.PhoneAddrs)
		for i := range n {
			add(&nx, i)
		}
		sr, _, err := network.Sign(nx, key)
		if err != nil {
			t.Fatal(err)
		}
		if len(sr.Data) > network.MostRoster {
			high = n
			continue
		}
		best, low = sr, n
	}
	return best, low
}

// A thief fills the hub with whatever it takes, thousands of computers that
// don't exist among it. The sheet still removes it, at the first try, the
// computers left go on, and one the sheet drops too learns why.
func TestTheSheetFitsWhateverFillsTheHub(t *testing.T) {
	made := make([]network.Device, 12000)
	for i := range made {
		k, err := NewKeys()
		if err != nil {
			t.Fatal(err)
		}
		made[i] = k.Line(network.RoleServer)
	}
	phone := func(r *network.Roster, n int) {
		r.Phones = append(r.Phones, network.Phone{ID: fmt.Sprintf("%032x", n+1), WireGuard: made[n].BoxKey, Addr: netip.AddrFrom4([4]byte{10, 98, 98, byte(1 + n)})})
	}
	for _, way := range []struct {
		what string
		// add puts the n-th of them in version round.
		add     func(round int) func(r *network.Roster, n int)
		records bool
	}{
		{what: "computers", add: func(round int) func(*network.Roster, int) {
			return func(r *network.Roster, n int) {
				r.Devices = append(r.Devices, made[(round*1500+n)%len(made)])
			}
		}},
		{what: "phones and the longest names", add: func(int) func(*network.Roster, int) {
			return func(r *network.Roster, n int) {
				if n < 200 {
					phone(r, n)
					return
				}
				r.PhoneAddrs = append(r.PhoneAddrs, network.PhoneAddr{Addr: netip.AddrPortFrom(netip.AddrFrom4([4]byte{10, 98, 99, 2}), uint16(1000+n)),
					Device: r.Devices[0].ID, Port: strings.Repeat("w", 60), Name: strings.Repeat("n", 60) + fmt.Sprint(n)})
			}
		}},
		{what: "records", records: true},
	} {
		t.Run(way.what, func(t *testing.T) {
			h := newHubHome(t)
			own := h.old.joinOwn(t, t.TempDir())
			late, _ := joinAdmin(t, h.laptop, h.admin, "late")
			h.syncAll()
			hub := roster(t, h.laptop).Relays[0]
			c := h.desktop.ClientOf(h.desktop.Current(hub))
			defer c.Close()
			if way.records {
				fillRecords(t, h, c)
			}
			cur := roster(t, h.desktop)
			for round, many := 0, 4000; way.add != nil; round++ {
				bare := *cur
				bare.Devices = roster(t, h.laptop).Devices
				bare.Phones, bare.PhoneAddrs = nil, nil
				sr, n := largest(t, &bare, h.admin2, many, way.add(round))
				many = n
				_, err := c.PushRosters(longCtx(t), relay.RosterPush{Base: cur.Version, Rosters: []network.SignedRoster{sr}})
				if refused, ok := errors.AsType[*relay.NetRefusedError](err); ok && round > 40 {
					t.Logf("version %d: %v", cur.Version+1, refused)
					break
				}
				if err != nil {
					t.Fatalf("round %d: %v", round, err)
				}
				if cur, err = network.Verify(cur, sr); err != nil {
					t.Fatal(err)
				}
			}
			if i, err := os.Stat(filepath.Join(h.old.dir, relay.RosterFile)); err != nil || !way.records && i.Size() < 31<<20 {
				t.Fatalf("the hub isn't full: %v, %v", i.Size(), err)
			}
			oc, err := own.Client()
			if err != nil {
				t.Fatal(err)
			}
			defer oc.Close()
			if _, _, err := own.Sync(longCtx(t), oc, 0); err != nil {
				t.Fatal(err)
			}
			look, err := h.laptop.Look(t.Context(), "")
			if err != nil {
				t.Fatal(err)
			}
			look.Drop(h.desktop.Info.Device)
			look.Drop(late.Info.Device)
			if _, err := h.laptop.Remove(t.Context(), RemoveRequest{Device: h.desktop.Info.Device, Code: &h.code, Look: &look}); err != nil {
				t.Fatalf("the sheet doesn't remove it: %v", err)
			}
			if way.records {
				// The laptop offers each record again, and the hub has it slow
				// down for a minute: only that the thief is out is seen here.
				if _, err := c.Rosters(longCtx(t), 0); err == nil {
					t.Error("removed, the stolen computer is let in by the hub")
				}
				return
			}
			outOf(t, h.old, h.desktop, h.laptop, own)
			lc := late.ClientOf(late.Current(hub))
			defer lc.Close()
			proof, err := lc.Removal(longCtx(t))
			if err != nil || len(proof) == 0 {
				t.Errorf("the computer that the sheet dropped isn't told why: %d versions, %v", len(proof), err)
			}
			if _, err := h.laptop.Invite(longCtx(t), network.RoleServer, time.Now()); err != nil {
				t.Errorf("nobody can join after it: %v", err)
			}
		})
	}
}

// One of two hubs is off while a thief fills the other and the sheet is used.
// Back again, it is given all of that, and lets the thief in no more.
func TestAHubThatWasOffTakesTheSheetAfterAFullOne(t *testing.T) {
	h := newHubHome(t)
	second := twoHubs(t, h)
	r := roster(t, h.laptop)
	hub, off := r.Relays[0], r.Relays[1]
	// The sheet's first code vouched for what both hold: they let nothing from
	// there on go until the next one vouches.
	sig, err := h.code.Vouch(r)
	if err != nil {
		t.Fatal(err)
	}
	for _, rl := range r.Relays {
		lc := h.laptop.ClientOf(h.laptop.Current(rl))
		defer lc.Close()
		if _, err := lc.PushRosters(longCtx(t), relay.RosterPush{Base: r.Version, Vouch: &network.RecoveryVouch{Version: r.Version, Sig: sig}}); err != nil {
			t.Fatal(err)
		}
	}
	door := second.srv.DoorKey()
	_ = second.srv.Close()
	c := h.desktop.ClientOf(h.desktop.Current(hub))
	defer c.Close()
	cur := r
	// Less and less, until there is no room for the sheet's version.
	for size := 400 << 10; size > 64; {
		next := cur.Next()
		next.PhoneNames = !next.PhoneNames
		next.Unknown = jsontext.Value(`{"later":"` + strings.Repeat("x", size) + `"}`)
		sr, _, err := network.Sign(next, h.admin2)
		if err != nil {
			t.Fatal(err)
		}
		_, err = c.PushRosters(longCtx(t), relay.RosterPush{Base: cur.Version, Rosters: []network.SignedRoster{sr}})
		if _, full := errors.AsType[*relay.NetRefusedError](err); full && cur.Version > 40 {
			size /= 2
			continue
		}
		if err != nil {
			t.Fatalf("version %d: %v", next.Version, err)
		}
		if cur, err = network.Verify(cur, sr); err != nil {
			t.Fatal(err)
		}
	}
	look, err := h.laptop.Look(t.Context(), "")
	if err != nil {
		t.Fatal(err)
	}
	look.Drop(h.desktop.Info.Device)
	if _, err := h.laptop.Remove(t.Context(), RemoveRequest{Device: h.desktop.Info.Device, Code: &h.code, Look: &look}); err != nil {
		t.Fatal(err)
	}
	again, err := relay.NewNetworkServer(second.dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = again.Close() })
	if _, err := again.StartHub(second.at[0], door); err != nil {
		t.Fatal(err)
	}
	h.laptop.SetHubAt(off.Address, second.at)
	h.desktop.SetHubAt(off.Address, second.at)
	there := h.desktop.ClientOf(h.desktop.Current(off))
	defer there.Close()
	// One that didn't answer is asked again after a while.
	for end := time.Now().Add(time.Minute); ; time.Sleep(time.Second) {
		said := h.laptop.SyncAll(longCtx(t))
		_, err := there.Rosters(longCtx(t), 0)
		if relay.KeyRefused(err) {
			return
		}
		if time.Now().After(end) {
			t.Fatalf("the hub that was off answers the thief still: %v, and the laptop's sync says %v", err, said)
		}
	}
}

// fillRecords has the desktop push records until the hub takes no more.
func fillRecords(t *testing.T, h *hubHome, c *relay.NetworkClient) {
	t.Helper()
	ro := roster(t, h.desktop)
	keys, err := h.desktop.Store.Keyring(h.desktop.Keys.Box)
	if err != nil {
		t.Fatal(err)
	}
	many := 20
	for size := 180 << 10; size > 64; {
		var p relay.RecordPush
		for range many {
			sr, err := network.SignRecord(ro.Network, network.Record{ID: network.NewID(), Kind: network.KindMachine, Revision: 1, Time: 1,
				Writer: h.desktop.Info.Device, Body: fmt.Appendf(nil, `{"zz":%q}`, strings.Repeat("n", size))}, h.desktop.Keys.Device)
			if err != nil {
				t.Fatal(err)
			}
			s, err := network.Seal(ro, sr, keys[ro.Epoch], h.desktop.Info.Device, h.desktop.Keys.Device)
			if err != nil {
				t.Fatal(err)
			}
			p.Records = append(p.Records, relay.PushedRecord{Sealed: s})
		}
		err := c.PushRecords(longCtx(t), p)
		if refused, ok := errors.AsType[*relay.NetRefusedError](err); ok && refused.Status == http.StatusInsufficientStorage {
			if many > 1 {
				many = 1
			} else {
				size /= 4
			}
		} else if err != nil {
			t.Fatalf("%d records of %d bytes: %v", many, size, err)
		}
	}
}
