package app

import (
	"bytes"
	"crypto/ed25519"
	"strings"
	"testing"
	"time"

	"github.com/marrasen/kakel/netmember"
	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/relay"
)

// adminOf is the admin key in a's vault.
func adminOf(t *testing.T, a *app) ed25519.PrivateKey {
	t.Helper()
	v, err := a.vault()
	if err != nil {
		t.Fatal(err)
	}
	raw, err := v.Secret(a.net.info.AdminItem)
	if err != nil {
		t.Fatal(err)
	}
	admin, err := decodeAdmin(raw)
	if err != nil {
		t.Fatal(err)
	}
	return admin
}

// forAWhile pumps apps for d.
func forAWhile(t *testing.T, d time.Duration, apps ...*app) {
	t.Helper()
	end := time.Now().Add(d)
	waitAll(t, "a while", func() bool { return time.Now().After(end) }, apps...)
}

// A stolen laptop says that the desktop's hub is its own, or no hub, and keeps
// its certificate. The hub refuses it, and the desktop asks when it is handed
// it. After a No the hub runs on, also when kakel starts again.
func TestAStolenLaptopDoesNotTakeTheHubDown(t *testing.T) {
	for what, edit := range map[string]func(*network.Relay, string){
		"given away":   func(r *network.Relay, thief string) { r.Hub.Device = thief },
		"made a relay": func(r *network.Relay, _ string) { r.Hub = nil },
	} {
		t.Run(what, func(t *testing.T) {
			desk, lap, _ := hubAndLaptop(t)
			was := lap.net.roster
			n := was.Next()
			edit(&n.Relays[0], lap.net.info.Device)
			sr, _, err := network.Sign(n, adminOf(t, lap))
			if err != nil {
				t.Fatal(err)
			}
			c := lap.net.m.ClientOf(was.Relays[0])
			_, err = c.PushRosters(t.Context(), relay.RosterPush{Base: was.Version, Rosters: []network.SignedRoster{sr}})
			c.Close()
			if err == nil {
				t.Fatal("the hub took it")
			}
			desk.netHanded(t.Context(), desk.net.m, []network.SignedRoster{sr})
			waitAll(t, "the question", func() bool { return len(desk.st.Asks) > 0 }, desk, lap)
			q := desk.st.Asks[0]
			if title := map[string]string{"given away": "A new hub for Home?", "made a relay": "Take a hub off Home?"}[what]; q.Title != title || !q.Wide {
				t.Errorf("it asks %+v", q)
			}
			desk.handle(AskAnswered{ID: q.ID})
			waitAll(t, "the no taken", func() bool { return desk.st.Network.HubNo != nil }, desk, lap)
			if desk.hub.srv == nil || !bytes.Equal(desk.net.roster.Hash(), was.Hash()) {
				t.Fatal("after a No the hub doesn't run, or the desktop follows")
			}
			desk.hubClose()
			desk.net.stop()
			woke := wokenUp(t, desk)
			waitAll(t, "the hub to run again", func() bool { return woke.hub.srv != nil && woke.hub.srv.Owned() }, woke, lap)
		})
	}
}

// The new version reaches the old hub, which runs, as a push before its own
// kakel hears of it. The hub said yes to nothing, so it waits for nobody: it
// stands down, and doesn't start again with kakel.
func TestAnOldHubPushedTheNewOneStandsDown(t *testing.T) {
	desk, lap, _ := hubAndLaptop(t)
	old := lap.net.roster.Relays[0]
	pin, err := lap.hubFolderFor(old)
	if err != nil {
		t.Fatal(err)
	}
	code, err := network.ParseRecoveryCode(desk.st.Network.Code)
	if err != nil {
		t.Fatal(err)
	}
	m, base := lap.net.m, lap.net.roster.Version
	lap.net.stop()
	rl := network.Relay{Address: network.HubAddress(), Pin: pin, Hub: &network.Hub{Device: lap.net.info.Device, Port: lap.hubKept().Port}}
	if err := m.TakeOverHub(t.Context(), netmember.TakeOverHub{Old: old.Address, Hub: rl, Code: &code}); err != nil {
		t.Fatal(err)
	}
	rs, err := m.Store.Rosters(base)
	if err != nil {
		t.Fatal(err)
	}
	c := m.ClientOf(old)
	_, err = c.PushRosters(t.Context(), relay.RosterPush{Base: base, Rosters: rs})
	c.Close()
	if err != nil {
		t.Logf("the push said %v", err)
	}
	lap.hubKeepQuietly(func(k *hubKept) { k.On = true })
	again := wokenUp(t, lap)
	waitAll(t, "the old hub to stand down", func() bool {
		if desk.hub.handing {
			t.Fatal("the old hub waits for the new one to read it")
		}
		return desk.hub.srv == nil && sameRoster(desk, again)
	}, desk, again)
	desk.net.stop()
	woke := wokenUp(t, desk)
	waitAll(t, "the old hub's kakel at the new hub", func() bool { woke.showNetwork(); return woke.st.Network.Reached }, woke, again)
	if woke.hub.srv != nil || woke.hubKept().On {
		t.Error("the old hub runs again")
	}
}

// The wait for the new hub to read the old one goes on over a restart, and
// doesn't start over.
func TestTheWaitForTheNewHubGoesOnAfterARestart(t *testing.T) {
	a, _ := hubApp(t)
	t0 := time.Now()
	if left := a.hubHandingLeft(t0); left != hubHandLimit {
		t.Fatalf("at first it waits %v", left)
	}
	a.hubClose()
	a.net.stop()
	b, _ := freshApp(t)
	b.networkAt, b.secretsAt = a.networkAt, a.secretsAt
	t.Cleanup(b.hubClose)
	for after, want := range map[time.Duration]time.Duration{5 * time.Hour: hubHandLimit - 5*time.Hour, hubHandLimit + time.Hour: -time.Hour} {
		if left := b.hubHandingLeft(t0.Add(after)).Round(time.Second); left != want {
			t.Errorf("started again %v later, it waits %v, want %v", after, left, want)
		}
	}
	// A clock set back doesn't have it wait longer than from now.
	if left := b.hubHandingLeft(t0.Add(-time.Hour)); left != hubHandLimit {
		t.Errorf("with the clock set back, it waits %v", left)
	}
}

// A new hub that nobody vouched for isn't asked about at once: the old hub's
// yes may be on its way.
func TestAQuestionAboutAHubWaitsForTheYes(t *testing.T) {
	_, a, b := deadHub(t)
	a.net.stop()
	b.net.stop()
	hubAskWait = time.Minute
	a, b = wokenUp(t, a), wokenUp(t, b)
	goWithoutTheSheet(t, a, b)
	waitAll(t, "the other desktop to hear of it", func() bool { _, asks := b.net.m.HubAsks(); return asks }, a, b)
	forAWhile(t, 500*time.Millisecond, a, b)
	if len(b.st.Asks) > 0 || b.st.Network.HubAsk != nil {
		t.Fatalf("it asks at once: %+v", b.st.Asks)
	}
	t.Cleanup(netmember.SetNow(func() time.Time { return time.Now().Add(time.Minute) }))
	waitAll(t, "the question", func() bool { return len(b.st.Asks) > 0 && b.st.Network.HubAsk != nil }, a, b)
}

// The other side of a split went on between what the user saw and their
// answer: nothing is signed, and it is shown as it is now.
func TestASplitThatChangedIsShownAgain(t *testing.T) {
	l, a, b := deadHub(t)
	for i, x := range []*app{a, b} {
		rl := network.Relay{Address: network.HubAddress(), Pin: bytes.Repeat([]byte{byte(i + 1)}, 32),
			Hub: &network.Hub{Device: x.net.info.Device, Port: 24001 + i}}
		if err := x.net.m.TakeOverHub(t.Context(), netmember.TakeOverHub{Old: l.addr, Hub: rl, Admin: adminOf(t, x)}); err != nil {
			t.Fatal(err)
		}
	}
	give := func() {
		rs, err := b.net.m.Store.Rosters(0)
		if err != nil {
			t.Fatal(err)
		}
		_ = a.net.m.HandRosters(t.Context(), rs)
	}
	give()
	waitAll(t, "the split to be said", func() bool { return a.st.Network.Split != nil }, a, b)
	cur, err := b.net.m.Roster()
	if err != nil {
		t.Fatal(err)
	}
	n := cur.Next()
	n.Drop(l.m.Info.Device)
	n.Epoch++
	n.KeyCheck = bytes.Repeat([]byte{7}, len(n.KeyCheck))
	sr, _, err := network.Sign(n, adminOf(t, b))
	if err != nil {
		t.Fatal(err)
	}
	if err := b.net.m.Store.PutRoster(sr); err != nil {
		t.Fatal(err)
	}
	give()
	before, err := a.net.m.Roster()
	if err != nil {
		t.Fatal(err)
	}
	a.handle(NetworkHeal{Sheet: "Recovery code: " + l.code.String()})
	waitAll(t, "the answer", func() bool { return a.net.busy == "" }, a, b)
	if p := a.st.Network.Problem; a.st.Network.Form != "split" || p == "" {
		t.Errorf("it says %q at %q", p, a.st.Network.Form)
	}
	if sp := a.st.Network.Split; sp == nil || !strings.Contains(sp.Says, "laptop") {
		t.Errorf("shown again, it is %+v", sp)
	}
	if now, err := a.net.m.Roster(); err != nil || !bytes.Equal(now.Hash(), before.Hash()) {
		t.Errorf("something was signed: %v", err)
	}
	a.handle(NetworkHeal{Sheet: "Recovery code: " + l.code.String()})
	waitAll(t, "the new sheet", func() bool { return a.st.Network.Sheet != nil }, a, b)
}

// A code that was never shown, as kakel stopped, is said to be new whatever it
// was made for.
func TestACodeLeftOverIsSaidRight(t *testing.T) {
	a, _ := hubApp(t)
	code, err := network.NewRecoveryCode()
	if err != nil {
		t.Fatal(err)
	}
	a.netLeftovers(a.net.m, netmember.Leftovers{HasCode: true, Code: code})
	n := lastSaid(a, "Save the new recovery code")
	if !strings.Contains(n.Body, "the old recovery code no longer works") || strings.Contains(n.Body, "removal") || a.net.code != code.String() {
		t.Errorf("it says %+v", n)
	}
}

// Each question about a hub has a title short enough to show whole, and the
// whole question in its text.
func TestAHubQuestionsTitleIsShort(t *testing.T) {
	for _, q := range []netmember.HubAsk{{Drops: true}, {Replaces: true}, {}, {Moves: true}, {Moves: true, Stays: true, Name: "robin-laptop"}} {
		q.Where = "a-long-name-of-a-home.example.net, UDP port 24001"
		words := q.Question("Home")
		d := hubQuestion(q, "Home", words)
		if len(d.Title) > 30 || !strings.Contains(d.Text, words) || !d.Wide {
			t.Errorf("%+v asks %+v", q, d)
		}
	}
}
