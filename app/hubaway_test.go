package app

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/relay"
)

// hubAtHomeNamed is the hub of a network found at home.example.com, whose router
// showed 8.8.4.4. Who came in last is what came says, and where the name leads
// what leads says, each changed by the test.
func hubAtHomeNamed(t *testing.T) (a *app, came *relay.AwayIn, leads *[]netip.Addr) {
	t.Helper()
	came, leads = &relay.AwayIn{}, &[]netip.Addr{netip.MustParseAddr("8.8.4.4")}
	last, reached, by := lastFromAway, reachedFromAway, lastFromAwayBy
	out := func(in relay.AwayIn) bool {
		// As the hub does: home's own address is nobody from outside.
		return in.From.IsValid() && (a == nil || !homeHas(a, in.From))
	}
	lastFromAway = func(*relay.NetworkServer) (relay.AwayIn, bool) { return *came, out(*came) }
	reachedFromAway = func(*relay.NetworkServer) bool { return out(*came) && !came.V6() }
	lastFromAwayBy = func(*relay.NetworkServer) (relay.AwayIn, bool) {
		return *came, out(*came) && !came.V6() && came.By.IsValid()
	}
	t.Cleanup(func() { lastFromAway, reachedFromAway, lastFromAwayBy = last, reached, by })
	a = stepsApp(t)
	network.LookupHost = func(context.Context, string) ([]netip.Addr, error) {
		if *leads == nil {
			return nil, errors.New("no internet")
		}
		return *leads, nil
	}
	toShare(t, a)
	madeBySteps(t, a)
	onPaperNow(t, a)
	if a.hub.srv == nil || !a.st.Network.Hub.Named {
		t.Fatalf("no hub with a name: %+v", a.st.Network.Hub)
	}
	waitFor(t, a, "the name to be looked up", func() bool { return !a.hub.homeLooked.IsZero() })
	return a, came, leads
}

// homeHas reports whether at is among what a told its hub of home's addresses.
func homeHas(a *app, at netip.Addr) bool {
	for _, h := range publicIn(a.hub.homeAt, true) {
		if h == at {
			return true
		}
	}
	return JudgeWAN(a.hubKept().WAN, "", "").Addr == at
}

// A visitor over IPv6 is told of, and doesn't count as proof of the port forward,
// also after a restart. One over IPv4 is the proof.
func TestAVisitOverIPv6IsNotTheForward(t *testing.T) {
	a, came, _ := hubAtHomeNamed(t)
	*came = relay.AwayIn{ID: a.net.info.Device, At: time.Now(), From: netip.MustParseAddr("2001:4860:4860::8888")}
	a.showNetwork()
	h := a.st.Network.Hub
	if h.Away || !h.Away6 || h.AwayBy == "" || !h.AwayAt.Equal(came.At) {
		t.Errorf("after a visit over IPv6: %+v", h)
	}
	if k := a.hubKept(); k.Away || !k.Away6 {
		t.Errorf("it is kept as %+v", k)
	}
	*came = relay.AwayIn{ID: a.net.info.Device, At: time.Now(), From: netip.MustParseAddr("8.8.8.8")}
	a.showNetwork()
	if h := a.st.Network.Hub; !h.Away || h.Away6 {
		t.Errorf("after a visit over IPv4: %+v", h)
	}
}

// Where the provider changed the home's address and the router sends a connection
// from home back in with it, the hub hears of the new address before anybody
// counts as from outside.
func TestAVisitorCountsOnceHomesAddressIsKnown(t *testing.T) {
	a, came, leads := hubAtHomeNamed(t)
	*leads = []netip.Addr{netip.MustParseAddr("8.8.8.8")}
	a.hub.homeLooked = time.Now().Add(-time.Hour)
	*came = relay.AwayIn{ID: a.net.info.Device, At: time.Now(), From: netip.MustParseAddr("8.8.8.8")}
	a.showNetwork()
	if a.st.Network.Hub.Away {
		t.Fatal("it counts before the name is looked up")
	}
	waitFor(t, a, "the name to be looked up again", func() bool { return a.hub.homeLooked.After(came.At) })
	a.showNetwork()
	if a.st.Network.Hub.Away || a.hubKept().Away {
		t.Error("home's own address counts as from outside")
	}
	// One from elsewhere does.
	*came = relay.AwayIn{ID: a.net.info.Device, At: time.Now(), From: netip.MustParseAddr("1.1.1.1")}
	a.showNetwork()
	if !a.st.Network.Hub.Away {
		t.Error("somebody from outside doesn't count")
	}
}

// After somebody came in, the page goes on saying that the home's name leads
// elsewhere, until somebody comes in by the name's new address. One that comes in by
// the old address, as their kakel knows that still, or that doesn't say which they
// called, as a phone, is no proof of the new one.
func TestTheNameIsDoubtedAfterAVisitToo(t *testing.T) {
	a, came, leads := hubAtHomeNamed(t)
	visit := func(by string) {
		*came = relay.AwayIn{ID: a.net.info.Device, At: time.Now(), From: netip.MustParseAddr("1.1.1.1")}
		if by != "" {
			came.By = netip.MustParseAddr(by)
		}
		a.showNetwork()
	}
	look := func() {
		t.Helper()
		a.hub.doubtLooked = time.Time{}
		was := a.hub.homeLooked
		a.handle(NetworkShown{})
		waitFor(t, a, "the name to be looked up", func() bool { return a.hub.homeLooked.After(was) })
	}
	visit("8.8.4.4")
	if h := a.st.Network.Hub; !h.Away || h.Doubt.Text != "" {
		t.Fatalf("after the visit: %+v", h)
	}
	*leads = []netip.Addr{netip.MustParseAddr("8.8.8.8")}
	look()
	if h := a.st.Network.Hub; !h.Away || !strings.Contains(h.Doubt.Text, "leads to 8.8.8.8, but your computers last came in at 8.8.4.4") {
		t.Errorf("the name leads elsewhere: %+v", h.Doubt)
	}
	// Off the internet, nothing is known of the name.
	*leads = nil
	look()
	if d := a.st.Network.Hub.Doubt; d.Text != "" {
		t.Errorf("with no internet: %+v", d)
	}
	// The provider changed the address, and the name followed.
	*leads = []netip.Addr{netip.MustParseAddr("8.8.8.8")}
	look()
	for _, by := range []string{"8.8.4.4", ""} {
		visit(by)
		look()
		if d, p := a.st.Network.Hub.Doubt, a.hubKept().Proven; d.Text == "" || p != "8.8.4.4" {
			t.Errorf("after a visit by %q home was last reached at %q, and the page says %+v", by, p, d)
		}
	}
	visit("8.8.8.8")
	look()
	if d := a.st.Network.Hub.Doubt; d.Text != "" {
		t.Errorf("somebody came in by the name: %+v", d)
	}
	if p := a.hubKept().Proven; p != "8.8.8.8" {
		t.Errorf("home was last reached at %q", p)
	}
}

// Home known by an address that nobody outside can reach is said on the page, with
// nothing looked up.
func TestAHomeKnownByAPrivateAddressIsSaid(t *testing.T) {
	a := stepsApp(t)
	network.LookupHost = func(_ context.Context, host string) ([]netip.Addr, error) {
		t.Errorf("%s is looked up", host)
		return nil, errors.New("no")
	}
	a.handle(NetworkStepsOpen{})
	next(a, same)
	next(a, same)
	next(a, func(d *NetDraft) { d.WAN = "10.20.0.7" })
	next(a, func(d *NetDraft) { d.Host = "192.168.1.5" })
	next(a, same)
	madeBySteps(t, a)
	onPaperNow(t, a)
	if h := a.st.Network.Hub; h == nil || !strings.Contains(h.Doubt.Text, "Nobody can come in from outside by it") {
		t.Errorf("the page says %+v", h)
	}
}

// What is doubted of the home's name, by what is known.
func TestWhatIsDoubtedOfTheName(t *testing.T) {
	ips := func(s ...string) (out []netip.Addr) {
		for _, a := range s {
			out = append(out, netip.MustParseAddr(a))
		}
		return out
	}
	gone := &net.DNSError{IsNotFound: true}
	for _, c := range []struct {
		what string
		at   []netip.Addr
		err  error
		k    hubKept
		says string
	}{
		{"as the router showed", ips("8.8.4.4"), nil, hubKept{WAN: "8.8.4.4"}, ""},
		{"elsewhere", ips("8.8.8.8"), nil, hubKept{WAN: "8.8.4.4"}, "but your router showed 8.8.4.4. If your router shows the name's address now"},
		{"elsewhere, reached before", ips("8.8.8.8"), nil, hubKept{WAN: "8.8.4.4", Away: true}, "but your router showed 8.8.4.4"},
		{"where they came in", ips("8.8.8.8"), nil, hubKept{WAN: "8.8.4.4", Away: true, Proven: "8.8.8.8"}, ""},
		{"gone, reached before", nil, gone, hubKept{WAN: "8.8.4.4", Away: true, Proven: "8.8.4.4"}, "has no address"},
		{"no internet", nil, errors.New("timeout"), hubKept{WAN: "8.8.4.4"}, "couldn't look up"},
		{"no internet, reached before", nil, errors.New("timeout"), hubKept{WAN: "8.8.4.4", Away: true}, ""},
		{"at home", ips("192.168.1.20"), nil, hubKept{Away: true, Proven: "8.8.4.4"}, "Nobody outside"},
		{"behind another router, reached", ips("8.8.4.4"), nil, hubKept{WAN: "10.20.0.7", Away: true, Proven: "8.8.4.4"}, ""},
	} {
		got := homeDoubt("home.example.com", c.at, c.err, c.k)
		if (got.Text == "") != (c.says == "") || !strings.Contains(got.Text, c.says) {
			t.Errorf("%s: %+v", c.what, got)
		}
	}
}

// A visit by an address from before the name led elsewhere and back proves nothing
// of where it leads now.
func TestAVisitFromBeforeTheNameChangedProvesNothing(t *testing.T) {
	a, came, leads := hubAtHomeNamed(t)
	look := func(at string) {
		t.Helper()
		*leads = []netip.Addr{netip.MustParseAddr(at)}
		was := a.hub.homeLooked
		a.hub.doubtLooked = time.Time{}
		a.handle(NetworkShown{})
		waitFor(t, a, "the name to be looked up", func() bool { return a.hub.homeLooked.After(was) })
	}
	in := relay.AwayIn{ID: a.net.info.Device, At: time.Now(), From: netip.MustParseAddr("1.1.1.1"), By: netip.MustParseAddr("8.8.8.8")}
	time.Sleep(20 * time.Millisecond)
	look("9.9.9.9")
	time.Sleep(20 * time.Millisecond)
	look("8.8.8.8")
	*came = in
	a.showNetwork()
	if p := a.hubKept().Proven; p != "" {
		t.Errorf("home is said to be reached at %q", p)
	}
	in.At = time.Now()
	*came = in
	a.showNetwork()
	if p := a.hubKept().Proven; p != "8.8.8.8" {
		t.Errorf("after a visit by the name's address home was last reached at %q", p)
	}
}

// Every kakel of the network says who came in from outside last, as the hub's own page
// does: at once, and after a restart without the hub.
func TestEverybodySeesTheHubReachedFromOutside(t *testing.T) {
	came := relay.AwayIn{}
	last, reached := lastFromAway, reachedFromAway
	lastFromAway = func(*relay.NetworkServer) (relay.AwayIn, bool) { return came, came.ID != "" }
	reachedFromAway = func(*relay.NetworkServer) bool { return came.ID != "" }
	t.Cleanup(func() { lastFromAway, reachedFromAway = last, reached })
	a, b := wordsJoin(t, NetworkJoin{Passphrase: "four small boats", Use: true})
	a.handle(AskAnswered{ID: letInAsked(a).ID, Yes: true, Answers: []string{b.st.Network.Join.Words}})
	waitAll(t, "it to be in", func() bool { return b.st.Network.In && len(b.st.Network.Relays) == 1 && b.st.Network.Relays[0].Reached }, a, b)
	if rl := b.st.Network.Relays[0]; rl.Away || rl.Away6 {
		t.Fatalf("nobody came, and it says %+v", rl)
	}
	came = relay.AwayIn{ID: b.net.info.Device, At: time.Now().Truncate(time.Second), From: netip.MustParseAddr("8.8.8.8")}
	a.showNetwork()
	says := func(a *app) bool {
		rl := a.st.Network.Relays[0]
		return rl.Away && !rl.Away6 && rl.AwayBy != "" && rl.AwayAt.Equal(came.At)
	}
	waitAll(t, "the other page to say it", func() bool { return says(b) }, a, b)
	if here, there := a.st.Network.Hub, b.st.Network.Relays[0]; !here.Away || !here.AwayAt.Equal(there.AwayAt) {
		t.Errorf("the hub's page says %+v, and the other one %+v", here, there)
	}
	_ = b.stopServing()
	c := stepsAgain(t, b)
	waitAll(t, "its network", func() bool { return len(c.st.Network.Relays) == 1 }, c)
	if !says(c) {
		t.Errorf("after a restart it says %+v", c.st.Network.Relays[0])
	}
}

// Who came in from outside last, and when, doesn't go back in time as the hub's
// computer starts again: not on its own page, and not on the others'.
func TestTheLastVisitDoesNotGoBackWithARestart(t *testing.T) {
	came := relay.AwayIn{}
	last, reached := lastFromAway, reachedFromAway
	lastFromAway = func(*relay.NetworkServer) (relay.AwayIn, bool) { return came, came.ID != "" }
	reachedFromAway = func(*relay.NetworkServer) bool { return came.ID != "" }
	t.Cleanup(func() { lastFromAway, reachedFromAway = last, reached })
	a, b := wordsJoin(t, NetworkJoin{Passphrase: "four small boats", Use: true})
	a.handle(AskAnswered{ID: letInAsked(a).ID, Yes: true, Answers: []string{b.st.Network.Join.Words}})
	waitAll(t, "it to be in", func() bool { return b.st.Network.In && len(b.st.Network.Relays) == 1 && b.st.Network.Relays[0].Reached }, a, b)
	says := func(at time.Time) func() bool {
		return func() bool { return b.st.Network.Relays[0].AwayAt.Equal(at) }
	}
	now := time.Now().Truncate(time.Second)
	for _, at := range []time.Time{now.Add(-50 * time.Minute), now} {
		came = relay.AwayIn{ID: b.net.info.Device, At: at, From: netip.MustParseAddr("8.8.8.8")}
		a.showNetwork()
		waitAll(t, "the other page to say it", says(at), a, b)
	}
	came = relay.AwayIn{}
	c := stepsAgain(t, a)
	waitAll(t, "the hub again", func() bool { return c.hub.srv != nil && b.st.Network.Relays[0].Reached }, c, b)
	end := time.Now().Add(3 * time.Second)
	waitAll(t, "a moment", func() bool { return time.Now().After(end) }, c, b)
	if got := b.st.Network.Relays[0].AwayAt; !got.Equal(now) {
		t.Errorf("it said %s, and after the hub's restart it says %s", now.Format("15:04"), got.Format("15:04"))
	}
}
