package view

import (
	"fmt"
	"testing"
	"time"

	"github.com/marrasen/gunim/geom"
	gi "github.com/marrasen/gunim/input"
	"github.com/marrasen/gunim/widget"

	"github.com/marrasen/kakel/app"
)

// hubFoldStage shows Settings › Network with two hub rows, in a window of the size given, and returns a way to
// publish the two relays and the rows.
func hubFoldStage(t *testing.T, size geom.Size) (show func(a, b app.NetRelay), rows func() [2]*relayRow, list *widget.List, page geom.Rect) {
	t.Helper()
	win, _, publish := windowStageOf(t, size)
	st := app.State{Panes: []app.Pane{{ID: "p1", Kind: app.KindSettings, Title: "Settings"}}, Layout: boxLayout(&app.Box{Pane: "p1"}),
		Focus: "p1", SettingsTab: app.SettingsTabNetwork, SettingsAsked: 1}
	st.Network = app.NetworkState{In: true, ID: "n1", Name: "Home", Role: "admin", Admin: true}
	show = func(a, b app.NetRelay) {
		st.Network.Relays = []app.NetRelay{a, b}
		publish(st)
	}
	show(hubA(), hubB())
	settle()
	l := win.settings.network.relays
	lastUI.Reveal(l.node)
	settle()
	rows = func() [2]*relayRow {
		var out [2]*relayRow
		for i, k := range []string{hubA().Address, hubB().Address} {
			r, ok := widget.RowOf[*relayRow](l.list, widget.Key(k))
			if !ok {
				t.Fatalf("no row for %s", k)
			}
			out[i] = r
		}
		return out
	}
	page, _ = lastUI.Bounds(win.settings.network.node)
	return show, rows, l.list, page
}

func hubA() app.NetRelay {
	return app.NetRelay{Address: "home.example.net:7443", Where: "home.example.net:7443",
		Fingerprint: "SHA256:mSpdUgWJFCZfN7RyHDwUnfZY1Sv2zgT3YPtyhmjZgjk", Reached: true, UDP: 51820}
}

func hubB() app.NetRelay {
	return app.NetRelay{Address: "picard.example.net:7443", Where: "picard.example.net:7443",
		Fingerprint: "SHA256:cW+WhP8D9Jeb5mxnguxKUplx6qjS+L3l7dRf/xE1RWc", Reached: true, UDP: 51820}
}

// keepsItsRoom runs frames, and fails on the first in which the second row does not start where it started at rest
// under the first, or the list does not end where the second row does: a row whose room trails what grows in it is
// clipped at its foot as it grows, and leaves a gap as it shrinks.
func keepsItsRoom(t *testing.T, when string, rows [2]*relayRow, list *widget.List, n int) {
	t.Helper()
	first, _ := lastUI.Bounds(rows[0])
	second, _ := lastUI.Bounds(rows[1])
	gap := second.Min.Y - first.Max.Y
	grew := false
	h := first.Size().H
	for i := range n {
		frames(1)
		first, _ := lastUI.Bounds(rows[0])
		second, _ := lastUI.Bounds(rows[1])
		all, _ := lastUI.Bounds(list)
		if d := second.Min.Y - first.Max.Y - gap; d > 0.5 || d < -0.5 {
			t.Fatalf("%s, frame %d: the second hub starts %v px off where it stands under the first (%v px of the first's foot %s)",
				when, i, d, max(d, -d), map[bool]string{true: "left as a gap", false: "clipped"}[d > 0])
		}
		if d := all.Max.Y - second.Max.Y; d > 0.5 || d < -0.5 {
			t.Fatalf("%s, frame %d: the list ends %v px off the second hub's foot", when, i, d)
		}
		grew = grew || first.Size().H != h || second.Size().H != h
	}
	if !grew {
		t.Fatalf("%s: neither row changed height", when)
	}
}

// As a fold opens and shuts inside a hub row, the list's room for the row grows and shrinks with it on every frame:
// the row below starts right under it, never over its buttons and never with a gap (#544). The sync words' fold, a
// hub's buttons, and the field for a lost hub's new address, one at a time and several at once in both rows.
func TestAHubRowsRoomFollowsItsFoldsOnEveryFrame(t *testing.T) {
	show, rows, list, _ := hubFoldStage(t, geom.Sz(1000, 900))
	a, b := hubA(), hubB()
	step := func(when string) {
		t.Helper()
		show(a, b)
		keepsItsRoom(t, when, rows(), list, 70)
	}
	a.Sync, a.SyncTone = "Synced", "synced"
	step("the sync words open")
	a.Sync = ""
	step("the sync words shut")
	a.Hub, a.HubUDP = app.NetHubWaits, 51820
	step("the hub's line and Let kakels in open")
	a.Hub, a.HubTCP, a.Reached = app.NetHubIn, true, false
	a.Lost = "No answer over UDP: the hub is off, or this network blocks UDP."
	b.Sync, b.SyncTone = "Synced", "synced"
	step("Let kakels in shuts as Stop using TCP and the lost hub's field open, and the second's sync words")
	a.Hub, a.Lost, a.HubTCP, b.Sync = "", "", false, ""
	step("all of them shut at once")
}

// A hub row scrolled half out of view at the top keeps its room as its folds open and shut, on every frame.
func TestAHubRowHalfScrolledOutFollowsItsFolds(t *testing.T) {
	show, rows, list, page := hubFoldStage(t, geom.Sz(1000, 500))
	r := rows()
	// Scroll until the first row's top half is over the top of the page.
	for range 120 {
		at, _ := lastUI.Bounds(r[0])
		if at.Center().Y <= page.Min.Y {
			break
		}
		lastWindow.Input(gi.Scroll{Pos: page.Center(), Delta: geom.Pt(0, -4), Time: time.Now()})
		frames(6)
	}
	at, _ := lastUI.Bounds(r[0])
	if at.Min.Y >= page.Min.Y || at.Max.Y <= page.Min.Y {
		t.Fatalf("the first hub row stands at %v, the page's top at %v: the test needs the row part out of view over it", at, page.Min.Y)
	}
	a, b := hubA(), hubB()
	for i, open := range []bool{true, false} {
		if open {
			a.Hub, a.HubUDP, a.Sync, a.SyncTone = app.NetHubWaits, 51820, "Synced", "synced"
		} else {
			a.Hub, a.Sync = "", ""
		}
		show(a, b)
		keepsItsRoom(t, fmt.Sprintf("turn %d", i), rows(), list, 70)
	}
}
