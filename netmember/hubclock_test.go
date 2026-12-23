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
