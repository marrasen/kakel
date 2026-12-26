package view

import (
	"testing"

	"github.com/marrasen/kakel/app"
)

// After Take over anyway (#577, 18) the old hub may answer still, as a thief's
// that keeps its address, and a computer away is to type the new hub's
// address. So The hub's new address… is there while the hub answers too,
// behind a quiet link that opens the field; while the hub can't be reached,
// the field is open, with why.
func TestTheHubsNewAddressCanBeTypedWhileTheOldHubAnswers(t *testing.T) {
	r := newRelayRow()
	in := app.NetRelay{Address: "hub.example.net:443", Hub: app.NetHubIn, HubUDP: 51820, Reached: true}
	r.showHub(in, relayCan{cert: true}, nil)
	if !r.lost.Open() || !r.atAsk.Open() || r.atOpen.Open() || r.lostWhy.Open() {
		t.Fatalf("while the old hub answers: shown %v, link %v, field %v, why %v", r.lost.Open(), r.atAsk.Open(), r.atOpen.Open(), r.lostWhy.Open())
	}
	r.typing = true
	r.showHub(in, relayCan{cert: true}, nil)
	if r.atAsk.Open() || !r.atOpen.Open() {
		t.Fatal("the link followed doesn't open the field")
	}

	lost := in
	lost.Reached, lost.Lost = false, "No answer over UDP."
	r = newRelayRow()
	r.showHub(lost, relayCan{cert: true}, nil)
	if !r.lostWhy.Open() || !r.atOpen.Open() || r.atAsk.Open() || r.lostSays.Text != lost.Lost {
		t.Fatalf("while the hub can't be reached: why %v, field %v, link %v", r.lostWhy.Open(), r.atOpen.Open(), r.atAsk.Open())
	}
	// Reached again, why folds away and keeps its words as it goes.
	r.showHub(in, relayCan{cert: true}, nil)
	if r.lostWhy.Open() || r.lostSays.Text != lost.Lost {
		t.Fatalf("reached again: why %v, %q", r.lostWhy.Open(), r.lostSays.Text)
	}
	// A relay that isn't a hub in the network has none of it.
	r.showHub(app.NetRelay{Address: "relay.example.net:443"}, relayCan{}, nil)
	if r.lost.Open() {
		t.Fatal("a plain relay shows The hub's new address")
	}
}
