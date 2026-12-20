package netmember

import (
	"testing"
	"time"

	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/relay"
)

// What a hub says of who came in from outside is kept as it makes sense alone.
func TestWhoTheHubSaysCameFromOutside(t *testing.T) {
	m, now := &Member{Dir: t.TempDir()}, time.Now()
	by := network.NewID()
	for _, w := range []relay.HubAway{{}, {By: by}, {By: "no\nID", At: now.Unix()}, {By: by, At: now.Add(48 * time.Hour).Unix()}} {
		if m.SetHubAway("hub", w, now) {
			t.Errorf("%+v is taken", w)
		}
	}
	if _, ok := m.HubAway("hub"); ok {
		t.Error("it says somebody came")
	}
	w := relay.HubAway{By: by, At: now.Unix()}
	if !m.SetHubAway("hub", w, now) || m.SetHubAway("hub", w, now) {
		t.Error("it is news once")
	}
	if got, ok := m.HubAway("hub"); !ok || got != w {
		t.Errorf("kept %+v, %v", got, ok)
	}
}
