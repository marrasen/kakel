package app

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"github.com/marrasen/kakel/netmember"
	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/relay"
	"github.com/marrasen/kakel/remote"
)

// pushHub pushes a version of the roster lap holds, edited and signed by
// lap's admin key or by code, to the desktop's hub.
func pushHub(t *testing.T, lap *app, code *network.RecoveryCode, edit func(*network.Relay)) error {
	t.Helper()
	was := lap.net.roster
	n := was.Next()
	edit(&n.Relays[0])
	key := adminOf(t, lap)
	if code != nil {
		key = code.AdminKey()
	}
	sr, _, err := network.Sign(n, key)
	if err != nil {
		t.Fatal(err)
	}
	c := lap.net.m.ClientOf(was.Relays[0])
	defer c.Close()
	_, err = c.PushRosters(t.Context(), relay.RosterPush{Base: was.Version, Rosters: []network.SignedRoster{sr}})
	return err
}

// reaches reports whether every app reaches the hub, and all hold one roster.
func reaches(apps ...*app) bool {
	for _, a := range apps {
		a.showNetwork()
		if !a.st.Network.Reached || !sameRoster(a, apps[0]) {
			return false
		}
	}
	return true
}

// A stolen laptop's key changes nothing about how the desktop's hub is
// reached. The desktop runs on with it, also when kakel starts again, and
// removes the laptop.
func TestAStolenLaptopCutsNobodyOffTheHub(t *testing.T) {
	desk, lap, port := hubAndLaptop(t)
	was := lap.net.roster
	for what, edit := range map[string]func(*network.Relay){
		"the port":            func(r *network.Relay) { r.Hub.Port = 4242 },
		"the port and name":   func(r *network.Relay) { r.Hub.Port, r.Address = 4242, network.HubAddress() },
		"the public name":     func(r *network.Relay) { r.Hub.Hosts = []string{"127.0.0.9"} },
		"the key for phones":  func(r *network.Relay) { r.WireGuard.Key[0] ^= 8 },
		"the port for phones": func(r *network.Relay) { r.WireGuard.Port = 4242 },
		"nothing for phones":  func(r *network.Relay) { r.WireGuard = nil },
	} {
		if err := pushHub(t, lap, nil, edit); err == nil {
			t.Errorf("the hub took a change of %s", what)
		}
	}
	if len(desk.st.Asks) > 0 || !bytes.Equal(desk.net.roster.Hash(), was.Hash()) {
		t.Errorf("the desktop asks %+v, and holds v%d", desk.st.Asks, desk.net.roster.Version)
	}
	admin := adminOf(t, desk)
	desk.hubClose()
	desk.net.stop()
	woke := wokenUp(t, desk)
	waitAll(t, "the hub again", func() bool { return woke.hub.srv != nil && reaches(woke) }, woke, lap)
	if rl := woke.net.roster.Relays[0]; rl.Hub.Port != port || woke.hub.port != port {
		t.Errorf("the network has port %d, and the hub runs on %d, not %d", rl.Hub.Port, woke.hub.port, port)
	}
	thief := lap.net.info.Device
	// In turn with the syncs under way, as the app does it.
	if err := woke.net.mu.DoNow(t.Context(), func(ctx context.Context) error {
		_, err := woke.net.m.Remove(ctx, netmember.RemoveRequest{Device: thief, Admin: admin})
		return err
	}); err != nil {
		t.Fatalf("the desktop can't remove the stolen laptop: %v", err)
	}
}

// What the network says of the hub here is wrong all the same, as the
// recovery code may sign anything. The desktop reaches its own hub where it
// runs, and puts the network right by itself, with a notice; with its
// secrets locked it says so, and does it once they are open.
func TestTheHubsComputerPutsTheNetworkRight(t *testing.T) {
	was := hubRightAgain
	hubRightAgain = 100 * time.Millisecond
	t.Cleanup(func() { hubRightAgain = was })
	for name, c := range map[string]struct {
		locked bool
		says   string
		edit   func(*network.Relay)
	}{
		"its port":    {false, "It says UDP port 4242", func(r *network.Relay) { r.Hub.Port, r.Address = 4242, network.HubAddress() }},
		"for phones":  {false, "another key for phones", func(r *network.Relay) { r.WireGuard.Key[0] ^= 8 }},
		"with a lock": {true, "It says UDP port 4242", func(r *network.Relay) { r.Hub.Port, r.WireGuard.Port = 4242, 4242; r.WireGuard.Key[0] ^= 8 }},
	} {
		t.Run(name, func(t *testing.T) {
			desk, lap, port := hubAndLaptop(t)
			code, err := network.ParseRecoveryCode(desk.st.Network.Code)
			if err != nil {
				t.Fatal(err)
			}
			v, err := desk.vault()
			if err != nil {
				t.Fatal(err)
			}
			had := desk.ring
			if c.locked {
				// With no key in hand, the secrets don't open by themselves.
				desk.ring = remote.NewRing()
				v.Lock()
			}
			before := desk.net.roster.Version
			if err := pushHub(t, lap, &code, c.edit); err != nil {
				t.Fatal(err)
			}
			if c.locked {
				waitAll(t, "what to do to be said", func() bool {
					return strings.Contains(lastSaid(desk, "wrong about the hub here").Body, "Unlock your secrets")
				}, desk, lap)
				forAWhile(t, 500*time.Millisecond, desk, lap)
				n := 0
				for _, x := range desk.st.Notices {
					if strings.HasSuffix(x.Title, "wrong about the hub here") {
						n++
					}
				}
				if n != 1 || desk.net.roster.Relays[0].Hub.Port != 4242 {
					t.Fatalf("locked, it is said %d times, and the network has %+v", n, desk.net.roster.Relays[0])
				}
				desk.ring = had
			}
			right := func() bool {
				rl := desk.net.roster.Relays[0]
				key, _ := desk.hub.srv.WireGuardKey()
				return desk.net.roster.Version > before+1 && rl.Hub.Port == port && rl.WireGuard.Port == port && bytes.Equal(rl.WireGuard.Key, key[:])
			}
			waitAll(t, "the network put right", func() bool { return right() && lastSaid(desk, "hub here is right again").Title != "" }, desk, lap)
			if n := lastSaid(desk, "hub here is right again"); !strings.Contains(n.Body, c.says) {
				t.Errorf("it is said as %+v", n)
			}
			waitAll(t, "the desktop at its hub", func() bool { return reaches(desk) }, desk, lap)
			if name != "its port" {
				// With another address too, the laptop has to find the hub
				// anew, by the search at home, which isn't on here.
				waitAll(t, "both at the hub", func() bool { return reaches(desk, lap) }, desk, lap)
			}
		})
	}
}

// A stolen laptop signs one version after the other that gives the hub away,
// and hands them over at home. They are one question in one dialog. A yes to
// the words read isn't a yes to other ones, which are asked about; after a no
// the next opens no dialog.
func TestAFloodOfVersionsOpensOneDialog(t *testing.T) {
	desk, lap, _ := hubAndLaptop(t)
	was := lap.net.roster
	give := func(port int) {
		t.Helper()
		n := was.Next()
		n.Relays[0] = network.Relay{Address: network.HubAddress(), Pin: bytes.Repeat([]byte{7}, 32), Hub: &network.Hub{Device: lap.net.info.Device, Port: port}}
		sr, _, err := network.Sign(n, adminOf(t, lap))
		if err != nil {
			t.Fatal(err)
		}
		desk.netHanded(t.Context(), desk.net.m, []network.SignedRoster{sr})
	}
	one := func() Ask {
		t.Helper()
		waitAll(t, "the question", func() bool { return len(desk.st.Asks) > 0 }, desk, lap)
		return desk.st.Asks[0]
	}
	give(24001)
	q := one()
	for i := range 5 {
		give(24002 + i)
		forAWhile(t, 100*time.Millisecond, desk, lap)
	}
	if len(desk.st.Asks) != 1 {
		t.Fatalf("%d dialogs are open", len(desk.st.Asks))
	}
	desk.handle(AskAnswered{ID: q.ID, Yes: true})
	waitAll(t, "the newest asked about", func() bool { return len(desk.st.Asks) == 1 && desk.st.Asks[0].ID != q.ID }, desk, lap)
	if !bytes.Equal(desk.net.roster.Hash(), was.Hash()) {
		t.Fatal("the yes to one version took another")
	}
	desk.handle(AskAnswered{ID: one().ID})
	waitAll(t, "the no taken", func() bool { return desk.st.Network.HubNo != nil }, desk, lap)
	give(24010)
	waitAll(t, "the next on the page", func() bool { return desk.st.Network.HubAsk != nil }, desk, lap)
	forAWhile(t, 300*time.Millisecond, desk, lap)
	if len(desk.st.Asks) > 0 {
		t.Errorf("after a no it asks again: %+v", desk.st.Asks[0])
	}
}
