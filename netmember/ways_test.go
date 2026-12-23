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
	for _, w := range []relay.HubAway{{}, {By: by}, {By: "no\nID", At: now.Unix()}} {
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
	// A hub that started again may know of an older visit only.
	if m.SetHubAway("hub", relay.HubAway{By: by, At: now.Add(-time.Hour).Unix()}, now) {
		t.Error("it goes back in time")
	}
	// Its clock may be a little ahead.
	if !m.SetHubAway("hub", relay.HubAway{By: by, At: now.Add(4 * time.Minute).Unix()}, now) {
		t.Error("a clock four minutes ahead is refused")
	}
	// One further ahead is kept as made at the most it may be ahead: this computer's
	// clock may be behind.
	if !m.SetHubAway("hub", relay.HubAway{By: by, At: now.Add(48 * time.Hour).Unix()}, now) {
		t.Error("a clock two days ahead is refused")
	}
	if got, _ := m.HubAway("hub"); got.At != now.Add(clocksApart).Unix() {
		t.Errorf("a visit two days ahead is kept at %v", time.Unix(got.At, 0))
	}
	// One from a time when the clocks were wrong doesn't hold up the next.
	early := now.Add(-24 * time.Hour)
	if !m.SetHubAway("hub", relay.HubAway{By: by, At: early.Unix()}, early) {
		t.Error("with the clocks put right, nothing is taken")
	}
}
