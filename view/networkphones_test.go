package view

import (
	"slices"
	"strings"
	"testing"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/widget"

	"github.com/marrasen/kakel/app"
)

// Add a phone opens with "phone" filled in and selected, shows one code
// at a time, goes to the next with its step, and leaves the phone in the
// list. A server's list has no button to add one.
func TestAddAPhonePage(t *testing.T) {
	win, _, publish := windowStageOf(t, geom.Sz(1000, 900))
	st := phonesState()
	publish(st)
	settle()
	tab := win.settings.network
	if !tab.phones.adds.Open() || !tab.phones.none.Open() {
		t.Fatal("an admin kakel with no phone shows no button, or no word that there is none")
	}

	codes := func() []string {
		var out []string
		walkNodes(tab.pages, func(n gunim.Node) {
			if q, ok := n.(*widget.QRCode); ok {
				out = append(out, q.Text)
			}
		})
		return out
	}
	show := func(add app.NetPhoneAdd) {
		st.Network.PhoneAdd = &add
		publish(st)
		settle()
	}
	add := app.NetPhoneAdd{Seq: 1, Steps: []app.NetPhoneStep{{Label: "Name"}, {Label: "home"}, {Label: "Start page"}},
		Relays: []app.NetPhoneRelay{{Address: "home.example.net:7443", Name: "home", AskHost: true}}}
	show(add)
	var name *widget.TextField
	walkNodes(tab.pages, func(n gunim.Node) {
		if f, ok := n.(*widget.TextField); ok && name == nil {
			name = f
		}
	})
	if from, to := name.Selection(); name.Text() != "phone" || from != 0 || to != 5 {
		t.Fatalf("the name field holds %q, selected %d to %d", name.Text(), from, to)
	}
	if lastUI.Focused() != gunim.Node(name) {
		t.Fatalf("the keyboard is at %T, not the name", lastUI.Focused())
	}
	if len(codes()) != 0 {
		t.Fatal("a code shows before the phone is named")
	}
	add.Step, add.Name, add.Code = 1, "pixel", app.NetPhoneCode{Text: testPhoneCode("home"), Relay: "home", Tunnel: "home", First: true}
	show(add)
	if got := codes(); !slices.Equal(got, []string{testPhoneCode("home").Text()}) {
		t.Fatalf("%d codes show at the first relay's step, not its one", len(got))
	}
	add.Step, add.Code = 2, app.NetPhoneCode{Start: true, Text: app.HidePhoneText("http://10.98.99.1")}
	show(add)
	if got := codes(); !slices.Equal(got, []string{"http://10.98.99.1"}) {
		t.Fatalf("the last step shows %d codes", len(got))
	}
	st.Network.PhoneAdd, st.Network.Phones = nil, []app.NetPhone{{ID: "f1", Name: "pixel", Here: true}}
	publish(st)
	// The row grows in a moment after the page.
	frames(60)
	settle()
	if len(codes()) != 0 || tab.phones.none.Open() || tab.phones.list.Children() == nil {
		t.Fatal("after Done the phone is not in the list, or a code still shows")
	}
	st.Network.Admin, st.Network.Role = false, "server"
	publish(st)
	settle()
	if tab.phones.adds.Open() {
		t.Fatal("a server shows Add a phone…")
	}
}

// The words under a code: what a rented relay carries, live, and
// nothing said of a lone relay's whereabouts.
func TestPhoneCodeWords(t *testing.T) {
	c := app.NetPhoneCode{Relay: "picard", Others: []string{"picard"}, Carries: []string{"SSH on nas"}, SSH: true}
	want := "Someone with control of picard could also open the addresses picard carries as if they were pixel. Today picard carries: SSH on nas. SSH stays safe: it signs in end to end."
	if got := phoneCarriesWords("pixel", c); got != want {
		t.Errorf("%q\nnot\n%q", got, want)
	}
	c.Carries, c.SSH = nil, false
	if got := phoneCarriesWords("pixel", c); !strings.HasSuffix(got, "Today picard carries nothing.") {
		t.Errorf("%q", got)
	}
	if got := phoneKeepWords("pixel", app.NetPhoneCode{Relay: "home", First: true, Others: []string{"picard"}}); !strings.HasSuffix(got, "Home is your own box. Picard is a server you rent.") {
		t.Errorf("%q", got)
	}
	if got := phoneKeepWords("pixel", app.NetPhoneCode{Relay: "picard", First: true}); strings.Contains(got, "box") || strings.Contains(got, "rent") {
		t.Errorf("a lone relay: %q", got)
	}
}
