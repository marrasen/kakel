package view

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/gunimtest"
	gi "github.com/marrasen/gunim/input"
	"github.com/marrasen/gunim/paint"
	"github.com/marrasen/gunim/widget"

	"github.com/marrasen/kakel/app"
	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/relay"
)

// testInviteLink is a kakel://network link as Add a computer makes one,
// for a kakel of role, its secret filled with fill.
func testInviteLink(role network.Role, fill byte) string {
	return testInviteUntil(role, fill, time.Date(2026, 12, 12, 14, 20, 0, 0, time.UTC))
}

// testInviteUntil is testInviteLink, good until until.
func testInviteUntil(role network.Role, fill byte, until time.Time) string {
	inv := network.Invite{
		Network:    "0123456789abcdef0123456789abcdef",
		Relays:     []network.Relay{{Address: "kakelrelay.example.net:45923", Pin: bytes.Repeat([]byte{0x5a}, 32)}},
		RosterHash: bytes.Repeat([]byte{0x33}, 32),
		Role:       role,
		Secret:     bytes.Repeat([]byte{fill}, 32),
		Expires:    until.Unix(),
	}
	return relay.NetworkLink{Invite: inv.String(), Name: "Home"}.String()
}

// inviteState is Settings › Network on a kakel in a network, with an
// invite open for link.
func inviteState(link, role string) app.State {
	now := time.Date(2026, 12, 12, 14, 5, 0, 0, time.Local)
	st := app.State{Panes: []app.Pane{{ID: "p1", Kind: app.KindSettings, Title: "Settings"}}, Layout: boxLayout(&app.Box{Pane: "p1"}),
		Focus: "p1", SettingsTab: app.SettingsTabNetwork, SettingsAsked: 1}
	st.Network = app.NetworkState{In: true, ID: "n1", Name: "Home", Role: "admin", Admin: true, Fingerprint: "SHA256:Lp7…",
		KeysKept: "in the system keyring", Relay: "kakelrelay.example.net:45923", Reached: true,
		Devices: []app.NetDevice{{ID: "d1", Name: "laptop", Role: "admin", Fingerprint: "SHA256:Lp7xQ2…", This: true, Online: true}},
		Invite:  app.NetInvite{Link: link, Role: role, Expires: now.Add(15 * time.Minute)}}
	return st
}

// qrInks returns the alphas of the QR code's dark blocks drawn in the
// window's last frame, in the order drawn.
func qrInks(w *gunim.Window) []uint8 {
	ink := widget.QRInk.Default()
	var as []uint8
	for _, op := range w.Offscreen().Ops() {
		if r, ok := op.(*paint.RRectOp); ok {
			c := r.Fill.Solid
			if c.R == ink.R && c.G == ink.G && c.B == ink.B && r.Radius == 0 {
				as = append(as, c.A)
			}
		}
	}
	return as
}

// The invite page shows the invite's link as a QR code beside it, named
// for a screen reader. A new invite, for a server, fades in over the
// code before it on every frame, and the code ends whole.
func TestTheInvitePageShowsTheLinkAsAQRCode(t *testing.T) {
	win, _, publish := windowStageOf(t, geom.Sz(1000, 720))
	admin := testInviteLink(network.RoleAdmin, 0x11)
	publish(inviteState(admin, "admin"))
	settle()
	var code *widget.QRCode
	walkNodes(win.settings.network.pages, func(n gunim.Node) {
		if q, ok := n.(*widget.QRCode); ok {
			code = q
		}
	})
	if code == nil {
		t.Fatal("the invite page shows no QR code")
	}
	if code.Text != admin || code.Err() != nil || code.Access().Name != "Invite as a QR code" {
		t.Fatalf("the QR code holds %q (%v), named %q", code.Text, code.Err(), code.Access().Name)
	}
	for _, a := range qrInks(lastWindow) {
		if a != 0xff {
			t.Fatalf("the settled code is drawn at %d, want whole", a)
		}
	}

	server := testInviteLink(network.RoleServer, 0x22)
	publish(inviteState(server, "server"))
	if code.Text != server {
		t.Fatalf("the QR code holds %q after a new invite", code.Text)
	}
	// While the codes cross, the old one's blocks come first and the
	// new one's after them, each code in one ink.
	var last uint8
	var mid bool
	for range movingFrames {
		frames(1)
		as := qrInks(lastWindow)
		if len(as) == 0 {
			t.Fatal("a frame drew no QR code")
		}
		cur := as[len(as)-1]
		if as[0] == cur {
			continue
		}
		if cur < last {
			t.Fatalf("the new code faded back from %d to %d", last, cur)
		}
		if cur > 0x20 && cur < 0xe0 {
			mid = true
		}
		last = cur
	}
	settle()
	if !mid {
		t.Fatal("the new code never showed midway: it jumped in")
	}
	for _, a := range qrInks(lastWindow) {
		if a != 0xff {
			t.Fatalf("the code ends at %d, want only the new one, whole", a)
		}
	}
}

// An invite pasted into the launcher is one line, "Join Home", which
// shows Join a network with the invite in it.
func TestTheLauncherJoinsANetwork(t *testing.T) {
	l, w := launcherStage(t)
	link := testInviteLink(network.RoleAdmin, 0x11)
	w.Input(gi.TextInput{Text: link})
	w.Frame(time.Second / 60)
	if len(l.found) != 1 {
		t.Fatalf("the launcher lists %d lines", len(l.found))
	}
	if title, note := l.line(l.found[0]); title != "Join Home" || note != "through kakelrelay.example.net" {
		t.Fatalf("the line is %q %q", title, note)
	}
	w.Input(gi.KeyPress{Key: gi.KeyEnter})
	w.Frame(time.Second / 60)
	if in := next(t, w); in != (app.NetworkJoinOpen{Invite: link}) {
		t.Fatalf("Enter sent %#v", in)
	}
}

// TestShotsNetworkInviteQR writes the invite page with its QR code,
// frames of a new invite's code fading in over the one before, and the
// launcher with the invite pasted in: run with
// KAKEL_SHOTS and DISPLAY set, as TestShots is. The links go beside the
// pictures, to check the codes read back to them.
func TestShotsNetworkInviteQR(t *testing.T) {
	dir := os.Getenv("KAKEL_SHOTS")
	if dir == "" {
		t.Skip("KAKEL_SHOTS names no folder to write the screenshots to")
	}
	shot := func(name string) {
		gunimtest.WritePNG(t, filepath.Join(dir, "invite-qr-"+name+".png"), gunimtest.Pixels(t, lastWindow))
	}
	_, _, publish := windowStageOf(t, geom.Sz(1000, 720))
	admin := testInviteLink(network.RoleAdmin, 0x11)
	server := testInviteLink(network.RoleServer, 0x22)
	if err := os.WriteFile(filepath.Join(dir, "invite-qr-links.txt"), []byte(admin+"\n"+server+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	publish(inviteState(admin, "admin"))
	settle()
	shot("admin")
	publish(inviteState(server, "server"))
	for i := 1; i <= movingFrames; i += 3 {
		frames(3)
		shot("fade-" + frameName(i))
	}
	settle()
	shot("server")

	// The launcher with the invite pasted: its one line shows, as a share link's does.
	_, w := launcherStage(t)
	w.Input(gi.TextInput{Text: admin})
	for i := 1; i <= 7; i += 3 {
		for range 3 {
			w.Frame(time.Second / 60)
		}
		gunimtest.WritePNG(t, filepath.Join(dir, "invite-qr-launcher-"+frameName(i)+".png"), gunimtest.Pixels(t, w))
	}
	for range 60 {
		w.Frame(time.Second / 60)
	}
	gunimtest.WritePNG(t, filepath.Join(dir, "invite-qr-launcher.png"), gunimtest.Pixels(t, w))
}
