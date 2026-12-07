package view

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/gunimtest"
	gi "github.com/marrasen/gunim/input"
	"github.com/marrasen/gunim/theme"
	"github.com/marrasen/gunim/widget"

	"github.com/marrasen/kakel/app"
	"github.com/marrasen/kakel/look"
	"github.com/marrasen/kakel/serve"
	"github.com/marrasen/kakel/settings"
	"github.com/marrasen/kakel/themes"
)

// TestShotsSharingLook writes every page of the Sharing pane whole, in a
// window tall enough to hold each, on the dark theme with a light
// accent as well as the usual one: for looking at the room and the
// colours. Run it as TestShotsSharing is, with KAKEL_SHOTS.
func TestShotsSharingLook(t *testing.T) {
	dir := os.Getenv("KAKEL_SHOTS")
	if dir == "" {
		t.Skip("KAKEL_SHOTS names no folder to write the screenshots to")
	}
	on := app.Serving{On: true, Port: 2222, Host: "desk", Relays: twoRelays, RelayOn: true, Relayed: true, Reached: true,
		RelayHost: "relay.example.com", Code: "7KQ2-M9XD", Addr: "0.0.0.0:2222",
		Fingerprint: "SHA256:q3Hc0yZb5mXl8vJ2nTq1wEe4rRt6yUu7iIo9pPaAsSd"}
	dark, _ := themes.Named(themes.Built(), "Dark")
	yellow := dark
	yellow.Name = "Yellow"
	yellow.ANSI = append([]string(nil), dark.ANSI...)
	yellow.ANSI[12] = "#f5c45e"
	for _, th := range []themes.Theme{yellow, dark} {
		for _, size := range []geom.Size{geom.Sz(1400, 1900), geom.Sz(480, 2400)} {
			win, _, publish := windowStageOf(t, size)
			made, err := look.Of(th)
			if err != nil {
				t.Fatal(err)
			}
			lastWindow.RegisterTheme(made.Theme)
			if err := lastWindow.Client().SetTheme(made.Name); err != nil {
				t.Fatal(err)
			}
			win.onStage.Use(made.Content)
			st := sharingShotState(on)
			phone := app.ShareState{Share: settings.Share{ID: "s3", Name: "Phone", On: true,
				Where: settings.ShareWhere{OnRelay: true, Relay: "r1"},
				Who:   settings.ShareWho{Links: true},
				What:  settings.ShareWhat{Everything: true}},
				Live: true, RelayHost: "relay.example.com", Reached: true,
				Link: "https://relay.example.com/k/one#7KQ2-M9XD/s3/mfrggzdfmztwq2lknnwg23tpobyxe43uov3ho6dzpiyteojrgu2dmnzz", LinkUntil: time.Now().Add(15 * time.Minute),
				In: []app.Guest{{ID: "g9", Name: "Kim Lind", From: "relay", Via: serve.ViaLink, Since: time.Now().Add(-2 * time.Minute)}}}
			st.Sharing.Shares = append(st.Sharing.Shares, phone)
			st.Panes = []app.Pane{{ID: "sp", Kind: app.KindSharing, Title: "Sharing", Row: app.SharingRowOverview, RowAt: 1}}
			st.Layout, st.Focus = boxLayout(&app.Box{Pane: "sp"}), "sp"
			publish(st)
			settle()
			p := win.sharePane
			if p == nil {
				t.Fatal("no Sharing pane")
			}
			name := func(page string) string {
				return filepath.Join(dir, "look-"+th.Name+"-"+itoa(int(size.W))+"-"+page+".png")
			}
			shot := func(page string) { gunimtest.WritePNG(t, name(page), gunimtest.Pixels(t, lastWindow)) }
			shot("overview")
			for _, pg := range []struct{ row, name string }{
				{app.SharingRowShare + "s3", "phone"},
				{app.SharingRowShare + "s1", "pair"},
				{app.SharingRowShare + "s2", "demo"},
				{app.SharingRowShare + settings.EverythingID, "remote"},
				{app.SharingRowPerson + "SHA256:anna", "person"},
				{app.SharingRowAddPerson, "add-person"},
				{app.SharingRowAddShare, "add-share"},
				{app.SharingRowRelays, "relays"},
				{app.SharingRowSSH, "ssh"},
				{app.SharingRowLinks, "links"},
				{app.SharingRowAgent, "agent"},
			} {
				p.pick(pg.row, lastUI)
				settle()
				shot(pg.name)
			}
			lastWindow.RegisterTheme(theme.Make("plain"))
		}
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	s := ""
	for ; n > 0; n /= 10 {
		s = string(rune('0'+n%10)) + s
	}
	return s
}

// TestShotsSharingLookMoves writes frames of a share's page moving: Save
// sliding in beside the name as it is changed, and a link made folding
// open under One-time links.
func TestShotsSharingLookMoves(t *testing.T) {
	dir := os.Getenv("KAKEL_SHOTS")
	if dir == "" {
		t.Skip("KAKEL_SHOTS names no folder to write the screenshots to")
	}
	win, _, publish := windowStageOf(t, geom.Sz(1100, 1000))
	st := sharingShotState(app.Serving{On: true, Relays: twoRelays})
	st.Panes = []app.Pane{{ID: "sp", Kind: app.KindSharing, Title: "Sharing", Row: app.SharingRowShare + "s1", RowAt: 1}}
	st.Layout, st.Focus = boxLayout(&app.Box{Pane: "sp"}), "sp"
	publish(st)
	settle()
	p := win.sharePane
	n := 0
	film := func(what string, count int) {
		for range count {
			frames(2)
			n++
			gunimtest.WritePNG(t, filepath.Join(dir, "moves-"+itoa(100+n)+"-"+what+".png"), gunimtest.Pixels(t, lastWindow))
		}
	}
	var name *widget.TextField
	for _, f := range fieldsIn(p.page.node) {
		if f.Placeholder == "Name" {
			name = f
		}
	}
	if name == nil {
		t.Fatal("no name field")
	}
	lastUI.Focus(name)
	lastWindow.Input(gi.TextInput{Text: " too"})
	film("save-in", 8)
	st.Sharing.Shares[1].Link = "https://relay.example.com/k/one#QW7P-3XKD/s1/mfrggzdfmztwq2lknnwg23tpobyxe43u"
	st.Sharing.Shares[1].LinkUntil = time.Now().Add(15 * time.Minute)
	publish(st)
	film("link-in", 8)
}
