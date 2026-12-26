//go:build !js

package relay

import (
	"context"
	"crypto/ed25519"
	"os"
	"slices"
	"testing"
	"time"
)

// quickBeats has kakels beat, and the hub ask a silent kakel, each a fraction
// of a second, so a test needn't wait 15 seconds for a beat.
func quickBeats(t *testing.T) {
	t.Helper()
	if os.Getenv("KAKEL_REAL_BEATS") != "" {
		// To measure: as kakel runs.
		return
	}
	b, a := beatEvery.get(), hubAskAfter.get()
	beatEvery.set(200 * time.Millisecond)
	hubAskAfter.set(500 * time.Millisecond)
	t.Cleanup(func() { beatEvery.set(b); hubAskAfter.set(a) })
}

// presence waits for who the hub says is online to be as want says, and
// returns when.
func presence(t *testing.T, ctl *NetControl, want func(online []string) bool) time.Time {
	t.Helper()
	in, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	for {
		e, err := ctl.Next(in)
		if err != nil {
			t.Fatalf("waiting for who is online: %v", err)
		}
		if e.Event == EventPresence && want(e.Online) {
			return time.Now()
		}
	}
}

// A kakel switched off says nothing. Its beat is overdue, the hub asks it
// whether it is there, and with no answer the others see it offline, long
// before the hub would drop its connection (hubIdle). Heard again, it is online
// again (#577, 2).
func TestAKakelThatGoesQuietIsOfflineSoon(t *testing.T) {
	quickBeats(t)
	n := newHubNet(t)
	way := newUDPWay(t, n.bound)
	lap, err := n.over(way.name, n.laptop.key, nil).Control(ctx(t))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = lap.Close() }()
	desk, err := n.quic(n.desktop.key).Control(ctx(t))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = desk.Close() }()
	has := func(on []string) bool { return slices.Contains(on, n.laptop.dev.ID) }
	presence(t, desk, has)
	start := time.Now()
	way.quiet(true)
	took := presence(t, desk, func(on []string) bool { return !has(on) }).Sub(start)
	t.Logf("offline after %v", took.Round(10*time.Millisecond))
	if most := hubAskAfter.get() + (hubAsks+2)*hubBeatAgain; took > most {
		t.Errorf("the others saw it offline after %v, not within %v", took, most)
	}
	way.quiet(false)
	presence(t, desk, has)
}

// Kakel and hub are far apart, as over a slow line: the answer to a beat
// comes late, and the hub isn't taken for quiet for it. Cut off, it is, a few
// seconds after its first beat isn't answered, with the connection left open;
// heard again, it isn't.
func TestTheHubThatGoesQuietIsSaidSoon(t *testing.T) {
	quickBeats(t)
	n := newHubNet(t)
	way := newUDPWay(t, n.bound)
	pool := &HubPool{}
	said := make(chan HubQuiet, 16)
	defer pool.WatchQuiet(func(q HubQuiet) { said <- q })()
	c := n.over(way.name, n.laptop.key, pool)
	ctl, err := c.Control(ctx(t))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ctl.Close() }()
	way.set(func() { way.delay = 1500 * time.Millisecond })
	select {
	case q := <-said:
		t.Fatalf("over a slow line, said %+v", q)
	case <-time.After(hubBeatQuiet + time.Second):
	}
	way.set(func() { way.delay = 0 })
	time.Sleep(4 * time.Second)
	start := time.Now()
	way.quiet(true)
	var q HubQuiet
	select {
	case q = <-said:
	case <-time.After(hubIdle):
		t.Fatal("the hub went quiet, and nobody was told")
	}
	took := time.Since(start)
	t.Logf("quiet after %v", took.Round(10*time.Millisecond))
	if !q.Quiet || !q.Key.Equal(n.laptop.key.Public()) || took > beatEvery.get()+hubBeatQuiet+time.Second {
		t.Fatalf("after %v, said %+v", took, q)
	}
	if l := link(t, pool, laneTyping); l.c.Context().Err() != nil {
		t.Fatal("quiet, the connection was closed")
	}
	way.quiet(false)
	select {
	case q = <-said:
	case <-time.After(5 * time.Second):
		t.Fatal("heard again, nobody was told")
	}
	if q.Quiet {
		t.Fatalf("heard again, said %+v", q)
	}
	ctx, cancel := context.WithTimeout(ctx(t), 5*time.Second)
	defer cancel()
	if _, err := c.Rosters(ctx, 0); err != nil {
		t.Fatalf("the hub after: %v", err)
	}
}

// A kakel that quits, also as its computer is switched off, says goodbye
// (CloseKey): the others see it offline at once. The connections of another
// key in the same pool stay.
func TestAKakelThatQuitsIsOfflineAtOnce(t *testing.T) {
	n := newHubNet(t)
	pool := &HubPool{}
	lap, err := n.over(n.bound.String(), n.laptop.key, pool).Control(ctx(t))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = lap.Close() }()
	desk, err := n.over(n.bound.String(), n.desktop.key, pool).Control(ctx(t))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = desk.Close() }()
	presence(t, desk, func(on []string) bool { return slices.Contains(on, n.laptop.dev.ID) })
	start := time.Now()
	pool.CloseKey(n.laptop.key.Public().(ed25519.PublicKey))
	took := presence(t, desk, func(on []string) bool { return !slices.Contains(on, n.laptop.dev.ID) }).Sub(start)
	t.Logf("offline after %v", took.Round(time.Millisecond))
	if took > 2*time.Second {
		t.Errorf("the others saw it offline after %v", took)
	}
	if l := link(t, pool, laneTyping); l.k.key != string(n.desktop.key.Public().(ed25519.PublicKey)) || l.c.Context().Err() != nil {
		t.Error("the other kakel's connection went too")
	}
}

// A laptop changes networks, as from Wi-Fi to a cable (#577, 2): its old
// connection to the hub goes quiet, and the hub tells the others it is offline.
// Then it comes in again over a new connection, before the old one has been
// silent for hubIdle. It must be online for the others at once: quietChanged
// was called only when a connection's own quiet changed, and the new one starts
// heard, so the hub went on telling the laptop offline until the old connection
// ends, up to hubIdle after it went silent. A connection that comes in has
// it online again at once.
func TestAKakelBackOverANewConnectionIsOnlineAtOnce(t *testing.T) {
	quickBeats(t)
	n := newHubNet(t)
	way := newUDPWay(t, n.bound)
	old, err := n.over(way.name, n.laptop.key, &HubPool{}).Control(ctx(t))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = old.Close() }()
	desk, err := n.quic(n.desktop.key).Control(ctx(t))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = desk.Close() }()
	has := func(on []string) bool { return slices.Contains(on, n.laptop.dev.ID) }
	presence(t, desk, has)
	way.quiet(true)
	presence(t, desk, func(on []string) bool { return !has(on) })

	start := time.Now()
	back, err := n.over(n.bound.String(), n.laptop.key, &HubPool{}).Control(ctx(t))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = back.Close() }()
	took := presence(t, desk, has).Sub(start)
	t.Logf("online again after %v", took.Round(10*time.Millisecond))
	if took > 3*time.Second {
		t.Fatalf("back over a new connection, the laptop was told as offline for %v more: until the old connection ended", took.Round(time.Second))
	}
}
