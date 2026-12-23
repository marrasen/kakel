package netmember

import (
	"testing"
	"time"

	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/relay"
)

// A laptop whose clock is ten minutes behind the hub's still hears who came in from
// outside. Before #467's fix it took 24 hours of difference; now more than 5 minutes
// makes it drop every visit, so that laptop never says "Reached from outside".
func TestAVisitFromAHubTenMinutesAheadIsKept(t *testing.T) {
	m, now := &Member{Dir: t.TempDir()}, time.Now()
	w := relay.HubAway{By: network.NewID(), At: now.Add(10 * time.Minute).Unix()}
	m.SetHubAway("hub", w, now)
	if _, ok := m.HubAway("hub"); !ok {
		t.Error("a hub whose clock is 10 minutes ahead is never heard: this laptop never shows Reached from outside")
	}
}

// A hub whose clock is ahead says the same last visit again each time a kakel
// connects (relay: EventAway on every control). It isn't news, and keeps the time
// it was shown at first: else the page would say "Reached from outside: today at <a
// moment from now>" for a visit that may be days old, and never let it age.
func TestTheSameVisitFromAHubAheadKeepsTheTimeFirstShown(t *testing.T) {
	m, now := &Member{Dir: t.TempDir()}, time.Now()
	w := relay.HubAway{By: network.NewID(), At: now.Add(24 * time.Hour).Unix()}
	m.SetHubAway("hub", w, now)
	first, _ := m.HubAway("hub")
	if first.At > now.Unix() {
		t.Errorf("a visit is shown at %v, after now", time.Unix(first.At, 0))
	}
	later := now.Add(3 * time.Hour)
	if m.SetHubAway("hub", w, later) {
		t.Error("the same visit, said again on the next connect, is news")
	}
	if got, _ := m.HubAway("hub"); got.At != first.At {
		t.Errorf("the same visit said again 3 hours later is shown at %v, not %v as before",
			time.Unix(got.At, 0).Format(time.TimeOnly), time.Unix(first.At, 0).Format(time.TimeOnly))
	}
}
