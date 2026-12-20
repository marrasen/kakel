package view

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/gunimtest"

	"github.com/marrasen/kakel/app"
	"github.com/marrasen/kakel/network"
)

// TestShotsNetworkJoin writes Join a network, each state of it, with frames of
// every change, and the question on the computer that lets it in. Run as
// TestShotsNetworkSteps is, with the same settings.
func TestShotsNetworkJoin(t *testing.T) {
	dir := os.Getenv("KAKEL_SHOTS")
	if dir == "" {
		t.Skip("KAKEL_SHOTS names no folder to write the screenshots to")
	}
	wide := float32(1000)
	if w, err := strconv.Atoi(os.Getenv("KAKEL_SHOTS_WIDE")); err == nil {
		wide = float32(w)
	}
	win, _, publish := windowStageOf(t, geom.Sz(wide, 1080))
	lightShots(t, win)
	textShots(t, win)
	shot := func(name string) {
		gunimtest.WritePNG(t, filepath.Join(dir, "join-"+name+".png"), gunimtest.Pixels(t, lastWindow))
	}
	moving := func(name string) {
		for i := 1; i <= movingFrames; i += 3 {
			frames(3)
			shot(name + "-" + frameName(i))
		}
		settle()
		settle()
		shot(name)
	}
	outside := phonesState()
	outside.Network = app.NetworkState{}
	publish(outside)
	settle()
	shot("01-first-page")
	tab := win.settings.network
	st := joinOf("")
	publish(st)
	moving("02-page")
	typeJoin(t, tab, inviteField, "kakelnet1.AAAA")
	moving("03-not-an-invite")
	until := time.Now().Add(15 * time.Minute)
	link := testInviteUntil(network.RoleAdmin, 0x11, until)
	typeJoin(t, tab, inviteField, link)
	typeJoin(t, tab, "Passphrase", "four small boats")
	typeJoin(t, tab, "Passphrase again", "four small boats")
	moving("04-ready")
	typeJoin(t, tab, inviteField, testInviteUntil(network.RoleServer, 0x22, until))
	moving("05-for-a-server")
	typeJoin(t, tab, inviteField, link)
	settle()

	st.Network.Join.Draft.Invite = link
	st.Network.Busy, st.Network.Join.Asking = "Reaching Home…", true
	publish(st)
	moving("06-asking")
	st.Network.Busy, st.Network.Join.Asking, st.Network.Join.Locked = "", false, true
	st.Network.Form, st.Network.Problems = "join", 1
	st.Network.Problem = "Home didn't answer. Either its hub is off, its port isn't forwarded, or this network blocks UDP. " +
		"Try once with this computer on your phone's hotspot: if that works, this network blocks UDP. The invite is good until " + until.Format("15:04") + "."
	publish(st)
	moving("07-no-answer")
	st.Network.Problems++
	st.Network.Problem = "Home didn't answer. This invite works only on the network where its hub is, because the hub has no name or address on the internet yet. " +
		"Join while this computer is there. Or choose Set up away from home… on the hub's computer, and then make a new invite. The invite is good until " + until.Format("15:04") + "."
	publish(st)
	moving("08-home-only")

	waits := waitingOf("anchor lemon quiet stone")
	publish(waits)
	moving("09-waiting")
	openSection(t, tab, "Device key")
	moving("10-waiting-key")
	in := waits
	in.Network.Listed = true
	publish(in)
	moving("11-let-in")
	publish(waitingOf(""))
	settle()
	moving("12-waiting-older")
	late := waits
	late.Network.Join.Until = time.Now().Add(-time.Minute)
	publish(late)
	moving("15-ran-out")
	publish(outside)
	settle()
	st.Network.Join.Draft.Invite, st.Network.Join.Fills = "", 2
	st.Network.Problem, st.Network.Problems = "Home did not let this computer in. Somebody said no there, or closed the invite. If that wasn't meant, make a new invite and try again.", 3
	publish(st)
	moving("13-refused")
	filled := joinOf(link)
	filled.Network.Join.Fills, filled.Network.Join.Link, filled.Network.Join.Pass = 3, true, false
	filled.Network.Join.Everything = true
	publish(filled)
	moving("14-from-a-link")

	// The computer that lets it in.
	host := inviteState(link, "admin")
	publish(host)
	moving("20-invite")
	host.Network.Invite = app.NetInvite{}
	host.Asks = []app.Ask{wordsAsk()}
	publish(host)
	moving("21-which-words")
	host.Asks = nil
	host.Notices = []app.Notice{{ID: 900, Kind: app.NoticeFailed, Title: "Those are not the words that robin-laptop sent",
		Body: "To try again, make a new invite, and send it another way, as by phone. Somebody may have changed this one."}}
	publish(host)
	moving("22-wrong-words")
	host.Notices = nil
	host.Asks = []app.Ask{{ID: 8, Title: "Let nas in?", Icon: "key-round", Yes: "Let It In", No: "Refuse",
		Text: "It asks to join Home as a server, with the invite you made at 14:05. It has an older kakel, so compare its device key with the one that nas shows. " +
			"If nas shows four words instead, refuse: somebody may be in between the two.",
		Facts: []app.AskFact{{Label: "Device key", Name: "SHA256:+RtslJ1/QDKa7W648MCaX/ebMkBI8mQtc8PPkx4sWbE"}}}}
	publish(host)
	moving("23-older-kakel")

	// A computer that doesn't run the hub, as the hub tells that somebody came in.
	host.Asks = nil
	host.Network.Hub = nil
	host.Network.Relays = []app.NetRelay{{Address: "hub", Where: "home.example.net:51820", Hub: app.NetHubIn, Reached: true}}
	publish(host)
	moving("30-hub-elsewhere")
	host.Network.Relays = []app.NetRelay{host.Network.Relays[0]}
	rl := &host.Network.Relays[0]
	rl.Away, rl.AwayBy, rl.AwayAt = true, "cabin", time.Now()
	publish(host)
	moving("31-reached-from-outside")
}
