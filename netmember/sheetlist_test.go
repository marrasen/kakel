package netmember

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/hex"
	"errors"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/relay"
)

// plantKeys has h's network hold n admin keys that belong to no computer, as
// one made before keys were tied to computers may. No hub takes such a key
// from an admin key any more, so the recovery sheet's own signs it.
func plantKeys(t *testing.T, h *hubHome, n int) []ed25519.PrivateKey {
	t.Helper()
	syncOK(t, h.laptop)
	cur := roster(t, h.laptop)
	var keys []ed25519.PrivateKey
	sr := signedBy(t, cur, h.code.AdminKey(), func(r *network.Roster) {
		for range n {
			k := adminKey(t)
			keys = append(keys, k)
			r.Admins = append(r.Admins, k.Public().(ed25519.PublicKey))
		}
	})
	c := h.laptop.ClientOf(h.laptop.Current(cur.Relays[0]))
	defer c.Close()
	if _, err := c.PushRosters(ctxOf(t), relay.RosterPush{Base: cur.Version, Rosters: []network.SignedRoster{sr}}); err != nil {
		t.Fatal(err)
	}
	h.syncAll()
	return keys
}

// isList fails when r isn't the network that look says, row by row, and
// nothing else: its computers, its phones, its hubs and its admin keys.
func isList(t *testing.T, look SheetLook, r *network.Roster) {
	t.Helper()
	var want, got []string
	off := map[string]bool{}
	for _, w := range look.Rows {
		off[w.ID] = !w.Keep
	}
	for _, w := range look.Rows {
		// The hub on a computer that goes does too.
		if w.Keep && !(w.Kind == SheetHub && w.Hub.Hub != nil && off[w.Hub.Hub.Device]) {
			want = append(want, w.ID)
		}
	}
	admins := 0
	for _, d := range r.Devices {
		got = append(got, d.ID)
		if len(d.Admin) > 0 {
			admins++
			if !r.IsAdminKey(d.Admin) {
				t.Errorf("the admin key of %s doesn't count", d.ID)
			}
		}
	}
	for _, p := range r.Phones {
		got = append(got, p.ID)
	}
	for _, rl := range r.Relays {
		got = append(got, rl.Address)
	}
	for _, pa := range r.PhoneAddrs {
		got = append(got, addrRowID(pa))
	}
	if r.PhoneNames {
		got = append(got, namesRowID)
	}
	for _, k := range r.LooseKeys() {
		admins++
		got = append(got, hex.EncodeToString(k))
	}
	slices.Sort(want)
	slices.Sort(got)
	if !slices.Equal(want, got) {
		t.Errorf("the network isn't the list:\nthe list    %q\nthe network %q", want, got)
	}
	if admins != len(r.Admins) {
		t.Errorf("%d admin keys count, and %d belong to somebody in the list", len(r.Admins), admins)
	}
}

// However many laptops were stolen, and however many admin keys belong to no
// computer, one use of the sheet, the first, gives the list the user was
// shown, though all of them sign without pause since.
func TestTheSheetBeatsAnyNumberOfAdminKeys(t *testing.T) {
	for _, tc := range []struct {
		name      string
		two, busy bool
		bare      int
	}{
		{"one bare key, quiet", false, false, 1},
		{"one bare key, busy", false, true, 1},
		{"two laptops, busy", true, true, 0},
		{"two laptops and twenty bare keys, busy", true, true, 20},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHubHome(t)
			own := h.old.joinOwn(t, t.TempDir())
			thieves, keys := []*Member{h.desktop}, []ed25519.PrivateKey{h.admin2}
			if tc.two {
				third, key := joinAdmin(t, h.laptop, h.admin, "third")
				thieves, keys = append(thieves, third), append(keys, key)
			}
			var bare []ed25519.PrivateKey
			if tc.bare > 0 {
				bare = plantKeys(t, h, tc.bare)
			}
			h.syncAll()
			hub := roster(t, h.laptop).Relays[0]
			var stops []func() int
			work := func(n uint64) {
				t.Helper()
				for from, at := roster(t, own).Version, time.Now(); roster(t, own).Version < from+n; {
					if time.Since(at) > time.Minute {
						t.Fatal("the thieves get nothing in")
					}
					_ = byHub(t, own, hub)
				}
			}
			if tc.busy {
				for i, m := range thieves {
					stops = append(stops, busyWith(t, m, hub, append(slices.Clone(bare), keys[i])...))
				}
				work(6)
			}
			look := shownTo(t, h.laptop)
			for _, k := range bare {
				if w := look.Row(hex.EncodeToString(k.Public().(ed25519.PublicKey))); w == nil || w.Keep {
					t.Fatalf("a key that belongs to nobody has the row %+v", w)
				}
			}
			strangers := 0
			for _, w := range look.Rows {
				if w.Kind == SheetKakel && w.LetIn.Known && (w.LetIn.Stranger || slices.ContainsFunc(thieves, func(m *Member) bool { return w.LetIn.Through(m.Info.Device) })) {
					look.Drop(w.ID)
					strangers++
				}
			}
			for _, m := range thieves {
				look.Drop(m.Info.Device)
			}
			if tc.busy {
				if strangers == 0 {
					t.Error("whom the thieves let in isn't marked")
				}
				// The user reads, and they go on.
				work(6)
			}
			at := time.Now()
			out, err := h.laptop.Remove(ctxOf(t), RemoveRequest{Device: h.desktop.Info.Device, Code: &h.code, Look: look})
			if err != nil {
				t.Fatalf("the first use of the sheet: %v", err)
			}
			took := time.Since(at)
			for _, stop := range stops {
				stop()
			}
			r := roster(t, h.laptop)
			look.Drop(h.desktop.Info.Device)
			isList(t, *look, r)
			if len(r.LooseKeys()) > 0 {
				t.Errorf("%d keys that belong to nobody are left", len(r.LooseKeys()))
			}
			if tc.busy && len(out.Lost.Undone) == 0 {
				t.Error("nothing is said of what they did since")
			}
			for _, m := range thieves {
				outOf(t, h.old, m, h.laptop, own)
			}
			t.Logf("in %v", took)
		})
	}
}

// A kakel ties each admin key to a computer, so no hub and no kakel takes a
// version, signed with one, that adds a key which belongs to none.
func TestNobodyTakesAnAdminKeyThatBelongsToNoComputer(t *testing.T) {
	h := newHubHome(t)
	was := roster(t, h.laptop)
	pub := adminKey(t).Public().(ed25519.PublicKey)
	for what, edit := range map[string]func(*network.Roster){
		"added": func(r *network.Roster) { r.Admins = append(r.Admins, pub) },
		"the thief's own, untied": func(r *network.Roster) {
			i := slices.IndexFunc(r.Devices, func(d network.Device) bool { return d.ID == h.desktop.Info.Device })
			r.Devices[i].Admin = nil
		},
		"left by a computer taken off": func(r *network.Roster) {
			r.Devices = slices.DeleteFunc(r.Devices, func(d network.Device) bool { return d.ID == h.desktop.Info.Device })
		},
	} {
		sr := h.byThief(was, edit)
		for door, push := range gates {
			c := h.desktop.ClientOf(was.Relays[0])
			if err := push(c, t, was.Version, []network.SignedRoster{sr}); err == nil {
				t.Errorf("%s: the hub took a key that is %s", door, what)
			}
			c.Close()
		}
		_ = h.laptop.HandRosters(ctxOf(t), []network.SignedRoster{sr})
		if now := roster(t, h.laptop); now.Version != was.Version {
			t.Errorf("handed over, the laptop took a key that is %s", what)
		}
	}
}

// One that came in by the sheet's own key is told, and the list for the sheet
// says who added it. The admin key alone removes a computer, and leaves it.
func TestAKeyThatBelongsToNoComputerIsTold(t *testing.T) {
	h := newHubHome(t)
	was := roster(t, h.desktop)
	k := plantKeys(t, h, 1)[0].Public().(ed25519.PublicKey)
	if !slices.ContainsFunc(h.desktop.News(was, nil), func(n News) bool { return n.Kind == NewsAdminKey && bytes.Equal(n.Key, k) }) {
		t.Errorf("the desktop is told %+v", h.desktop.News(was, nil))
	}
	if _, err := h.laptop.Remove(ctxOf(t), RemoveRequest{Device: h.desktop.Info.Device, Admin: h.admin}); err != nil {
		t.Fatal(err)
	}
	if !roster(t, h.laptop).IsAdminKey(k) {
		t.Error("the admin key took it off, with nobody asked")
	}
}

// The sheet is used on two computers at the same moment. One use counts, and
// the other is told so, or both agree on one in the end, and one new sheet
// counts: never two.
func TestTheSheetUsedOnTwoComputersAtOnce(t *testing.T) {
	h := newHubHome(t)
	third, _ := joinAdmin(t, h.laptop, h.admin, "third")
	server := join(t, h.laptop, h.admin, network.RoleServer, "server")
	h.syncAll()
	syncOK(t, third)
	hub := roster(t, h.laptop).Relays[0]
	looks := []*SheetLook{shownTo(t, h.laptop), shownTo(t, third)}
	outs, errs := make([]Removal, 2), make([]error, 2)
	var wg sync.WaitGroup
	wg.Go(func() {
		outs[0], errs[0] = h.laptop.Remove(ctxOf(t), RemoveRequest{Device: h.desktop.Info.Device, Code: &h.code, Look: looks[0]})
	})
	wg.Go(func() {
		outs[1], errs[1] = third.Remove(ctxOf(t), RemoveRequest{Device: server.Info.Device, Code: &h.code, Look: looks[1]})
	})
	wg.Wait()
	for range 2 {
		_, _ = byHub(t, h.laptop, hub), byHub(t, third, hub)
	}
	a, b := roster(t, h.laptop), roster(t, third)
	if !bytes.Equal(a.Hash(), b.Hash()) {
		t.Fatalf("they hold versions %d and %d", a.Version, b.Version)
	}
	counts := 0
	for i, err := range errs {
		switch {
		case err == nil && a.IsRecoveryKey(outs[i].Code.AdminKey().Public().(ed25519.PublicKey)):
			counts++
		case err != nil && !errors.Is(err, ErrSheetUsed):
			t.Errorf("computer %d is told %v", i, err)
		}
	}
	if counts != 1 {
		t.Errorf("%d new sheets count, with the errors %v", counts, errs)
	}
	// Looked at again, the new sheet does the rest at once.
	for i, dev := range []string{h.desktop.Info.Device, server.Info.Device} {
		if errs[i] == nil && a.IsRecoveryKey(outs[i].Code.AdminKey().Public().(ed25519.PublicKey)) {
			m, other := []*Member{h.laptop, third}[i], []string{server.Info.Device, h.desktop.Info.Device}[i]
			if _, in := a.Device(dev); in {
				t.Error("the use that counts didn't remove its computer")
			}
			if _, err := m.Remove(ctxOf(t), RemoveRequest{Device: other, Code: &outs[i].Code, Look: shownTo(t, m)}); err != nil {
				t.Errorf("the new sheet: %v", err)
			}
		}
	}
}

// kakel stops as the hub is given what the sheet signed, before the hub takes
// it or after. Started again, it has the sheet that counts: the old one with
// the stolen laptop still in, or the new one, to show, with it out.
func TestAStopWhileTheSheetIsUsed(t *testing.T) {
	for _, when := range []string{"before the hub takes it", "after it did"} {
		t.Run(when, func(t *testing.T) {
			h := newHubHome(t)
			hub := roster(t, h.laptop).Relays[0]
			was := pushRoster
			t.Cleanup(func() { pushRoster = was })
			pushed := make(chan struct{})
			pushRoster = func(c *relay.NetworkClient, ctx context.Context, p relay.RosterPush) error {
				if when == "after it did" {
					if err := was(c, ctx, p); err != nil {
						t.Errorf("the push: %v", err)
					}
				}
				close(pushed)
				// Nothing more happens in this process.
				select {}
			}
			look := shownTo(t, h.laptop)
			go func() {
				_, _ = h.laptop.Remove(t.Context(), RemoveRequest{Device: h.desktop.Info.Device, Code: &h.code, Look: look})
			}()
			select {
			case <-pushed:
			case <-time.After(30 * time.Second):
				t.Fatal("nothing was pushed")
			}
			pushRoster = was
			again, err := Find(filepath.Dir(filepath.Dir(h.laptop.Dir)))
			if err != nil || again == nil {
				t.Fatalf("started again: %v %v", again, err)
			}
			again.SetHubAt(h.oldAddr(), h.old.at)
			for range 2 {
				if err := byHub(t, again, hub); err != nil {
					t.Fatal(err)
				}
				if _, err := again.MendKeys(ctxOf(t)); err != nil {
					t.Fatal(err)
				}
			}
			r := roster(t, again)
			code, shows := again.NewCode()
			_, in := r.Device(h.desktop.Info.Device)
			if taken := when == "after it did"; in == taken || shows != taken {
				t.Fatalf("the stolen laptop is in: %v, and a new sheet waits: %v", in, shows)
			}
			if !shows {
				code = h.code
			}
			if !r.IsRecoveryKey(code.AdminKey().Public().(ed25519.PublicKey)) {
				t.Fatal("the sheet it has doesn't count")
			}
			dev := h.desktop.Info.Device
			if !in {
				dev = h.old.line.Kakel().ID
				if _, has := r.Device(dev); !has {
					return
				}
			}
			if _, err := again.Remove(ctxOf(t), RemoveRequest{Device: dev, Code: &code, Look: shownTo(t, again)}); err != nil && !errors.Is(err, ErrIsHub) {
				t.Errorf("the sheet that counts: %v", err)
			}
		})
	}
}

// A computer that joined got all versions at once. It doesn't say when the
// others came, and does of one that came since.
func TestWhenIsSaidOnlyWhenKnown(t *testing.T) {
	h := newHubHome(t)
	nas := join(t, h.desktop, h.admin2, network.RoleServer, "nas")
	h.syncAll()
	third, _ := joinAdmin(t, h.laptop, h.admin, "third")
	syncOK(t, h.desktop)
	late := join(t, h.desktop, h.admin2, network.RoleServer, "late")
	syncOK(t, third)
	came, _ := third.CameBy(h.desktop.Info.Device)
	at := map[string]time.Time{}
	for _, c := range came {
		at[c.Device.ID] = c.LetIn.At
	}
	if len(at) != 2 || !at[nas.Info.Device].IsZero() || at[late.Info.Device].IsZero() {
		t.Errorf("it says %+v, of nas %s and late %s", at, nas.Info.Device, late.Info.Device)
	}
}

// A thief lets in a laptop with no key tied to it, as those of a network made
// before keys were tied, and a key beside it. Both are in the list as one, and
// the key goes with the laptop.
func TestAKeyGoesWithTheLaptopItCameWith(t *testing.T) {
	h := newHubHome(t)
	k, err := NewKeys()
	if err != nil {
		t.Fatal(err)
	}
	pub, _, _ := ed25519.GenerateKey(nil)
	was := roster(t, h.laptop)
	if err := h.thiefPushes(was.Version, h.byThief(was, func(r *network.Roster) {
		r.Devices, r.Admins = append(r.Devices, k.Line(network.RoleAdmin)), append(r.Admins, pub)
	})); err != nil {
		t.Fatal(err)
	}
	h.syncAll()
	look := shownTo(t, h.laptop)
	dev := k.Line(network.RoleAdmin).ID
	if w := look.Row(hex.EncodeToString(pub)); w == nil || w.Of != dev || !w.LetIn.Through(h.desktop.Info.Device) {
		t.Fatalf("the key has the row %+v", w)
	}
	look.Drop(h.desktop.Info.Device, dev)
	if _, err := h.laptop.Remove(ctxOf(t), RemoveRequest{Device: h.desktop.Info.Device, Code: &h.code, Look: look}); err != nil {
		t.Fatal(err)
	}
	if r := roster(t, h.laptop); r.IsAdminKey(pub) || len(r.LooseKeys()) > 0 {
		t.Error("the key is still an admin key")
	}
}

// Somebody who signs without pause leaves a great many versions. They are read
// in one go, and the sheet beats them all the same. That a version costs no
// more the more there are is network's TestAVersionMoreReadsNoOther.
func TestTheSheetBeatsAGreatManyVersions(t *testing.T) {
	h := newHubHome(t)
	hub := roster(t, h.laptop).Relays[0]
	c := h.desktop.ClientOf(h.desktop.Current(hub))
	defer c.Close()
	cur := roster(t, h.desktop)
	const most = 250
	for pushed := 0; pushed < most; {
		p := relay.RosterPush{Base: cur.Version}
		for range 50 {
			next := cur.Next()
			next.PhoneNames = !next.PhoneNames
			sr, after, err := network.Sign(next, h.admin2)
			if err != nil {
				t.Fatal(err)
			}
			p.Rosters, cur = append(p.Rosters, sr), after
		}
		if _, err := c.PushRosters(ctxOf(t), p); err != nil {
			t.Fatalf("after %d: %v", pushed, err)
		}
		pushed += len(p.Rosters)
	}
	at := time.Now()
	if err := byHub(t, h.laptop, hub); err != nil {
		t.Fatal(err)
	}
	if v := roster(t, h.laptop).Version; v != cur.Version {
		t.Fatalf("the laptop holds v%d, not v%d", v, cur.Version)
	}
	t.Logf("%d versions are read in %v", most, time.Since(at))
	at = time.Now()
	look := shownTo(t, h.laptop)
	if _, err := h.laptop.Remove(ctxOf(t), RemoveRequest{Device: h.desktop.Info.Device, Code: &h.code, Look: look}); err != nil {
		t.Fatal(err)
	}
	t.Logf("the sheet took %v", time.Since(at))
}
