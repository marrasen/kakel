package view

import (
	"slices"
	"testing"

	"github.com/marrasen/kakel/app"
	"github.com/marrasen/kakel/machines"
	"github.com/marrasen/kakel/settings"
)

// The Relays page names the network's relays for your kakels only, the
// first first, and lists none outside a network.
func TestTheNetworksRelaysAreForYourKakelsOnly(t *testing.T) {
	n := app.NetworkState{In: true, Name: "Home", Relays: []app.NetRelay{{Address: "home.example.net:7443"}, {Address: "picard.example.net:7443"}}}
	rows := netRelayRows(n)
	if len(rows) != 2 || rows[0].name != "Home (your computers only)" || rows[0].sub != "First hub · home.example.net:7443" ||
		rows[1].sub != "Second hub · picard.example.net:7443" {
		t.Fatalf("the rows are %+v", rows)
	}
	n.In = false
	if rows := netRelayRows(n); len(rows) != 0 {
		t.Fatalf("outside a network the rows are %+v", rows)
	}
}

// A kakel's card with a folder, as a saved kakel moved to its card
// keeps, is in that folder and not under YOUR COMPUTERS; one with none
// stays there.
func TestAKakelWithAFolderIsFiledThere(t *testing.T) {
	filed, free := machines.NetID("d3"), machines.NetID("d2")
	in := outlineIn{
		folders: settings.MachineFolders{Folders: []settings.MachineFolder{{ID: "f1", Name: "Home lab"}},
			In: map[string]string{string(filed): "f1"}},
		ms:   []machines.ID{free, filed},
		info: map[machines.ID]cardInfo{free: {section: sectionKakels}, filed: {section: sectionKakels}},
		busy: map[machines.ID]bool{},
	}
	var kakels, lab []machines.ID
	for _, g := range outline(in) {
		switch {
		case g.key == groupKakels:
			kakels = append(kakels, g.cards...)
		case g.folder == "f1":
			lab = append(lab, append(g.cards, g.small...)...)
		}
	}
	if !slices.Equal(kakels, []machines.ID{free}) || !slices.Equal(lab, []machines.ID{filed}) {
		t.Fatalf("YOUR COMPUTERS holds %v and Home lab %v", kakels, lab)
	}
}
