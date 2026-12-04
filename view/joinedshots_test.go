package view

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/gunimtest"
	"github.com/marrasen/gunim/widget/dock"

	"github.com/marrasen/kakel/app"
	"github.com/marrasen/kakel/guestconn"
	"github.com/marrasen/kakel/internal/filmtest"
)

// joinedShotState is the machines of shotsState with Anna's share
// joined as j says, its pane j1 open where j has it.
func joinedShotState(j app.JoinedShare) app.State {
	st := shotsState()
	st.Joined = []app.JoinedShare{j}
	if slices.ContainsFunc(j.Panes, func(p app.JoinedPane) bool { return p.Here == "j1" }) {
		st.Panes = append(slices.Clone(st.Panes), app.Pane{ID: "j1", Title: "make test", Kind: app.KindTerminal, Joined: j.Key, From: j.Host})
	}
	return st
}

// TestShotsJoinedShare writes the Machines pane with a share joined, and
// one that ended, for a person to look at, with KAKEL_SHOTS naming the
// folder.
func TestShotsJoinedShare(t *testing.T) {
	dir := os.Getenv("KAKEL_SHOTS")
	if dir == "" {
		t.Skip("KAKEL_SHOTS names no folder to write the screenshots to")
	}
	for _, width := range []float32{1300, 400} {
		_, _, publish := windowStageOf(t, geom.Sz(width, 900))
		st := joinedShotState(joinedAnna())
		ended := app.JoinedShare{Key: "relay.example.com/xyz", Host: "Erik", Relay: "relay.example.com", Stands: app.JoinedOver,
			Title: "Erik stopped sharing", Since: time.Now().Add(-time.Hour)}
		st.Joined = append(st.Joined, ended)
		publish(st)
		settle()
		gunimtest.WritePNG(t, filepath.Join(dir, "joined-"+strconv.Itoa(int(width))+".png"), gunimtest.Pixels(t, lastWindow))
	}
}

// TestFilmJoinAndLeave films a share joined, from the question to being
// in, and left: the card grows in, its words and tags change in place,
// the host's panes grow in under it, the switch glides off as it is
// left, and Remove takes the card away. It runs only with KAKEL_FILM
// naming a folder.
func TestFilmJoinAndLeave(t *testing.T) {
	dir := filmtest.Dir(t)
	_, _, publish := windowStageOf(t, geom.Sz(1100, 700))
	f := filmtest.New(t, dir, "kakel-joined")
	film := func(n int) {
		for i := range n {
			frames(1)
			if i%2 == 0 {
				f.Add(gunimtest.Pixels(t, lastWindow))
			}
		}
	}
	base := shotsState()
	publish(base)
	settle()
	film(20)
	j := app.JoinedShare{Key: shareKey, Host: "", Relay: "relay.example.com", Stands: app.JoinedAsking}
	for _, step := range []func(){
		func() {},
		func() { j.Stands = app.JoinedJoining },
		func() { j.Stands, j.Host = app.JoinedWaiting, "Anna" },
		func() {
			in := joinedAnna()
			in.Panes[0].Here = ""
			j = in
		},
		func() { j = joinedAnna() },
		func() { j.HostSizes = true },
		func() { j.Files = guestconn.FilesChange },
		func() {
			j.Stands, j.Title, j.Retry = app.JoinedOver, "You left Anna's share", true
			j.Panes[0].Here = ""
		},
	} {
		step()
		publish(joinedShotState(j))
		film(50)
	}
	publish(base)
	film(50)
	f.Done(30)
}

// followState is a window with the Machines pane, the user's own
// terminal t4 with the keyboard, and Anna's panes j1 and j2 as tabs
// beside it, front in front; with share nil, Anna's share is gone and
// so are its panes.
func followState(share *app.JoinedShare, front string) app.State {
	own := &dock.Node{ID: "#gt4", Kind: dock.Group, Front: "t4", Kids: []*dock.Node{{ID: "t4", Kind: dock.Item}}}
	root := own
	st := app.State{Focus: "t4", Panes: []app.Pane{{ID: "t4", Title: "~/src/kakel", Kind: app.KindTerminal}}}
	if share != nil {
		tabs := &dock.Node{ID: "#gj", Kind: dock.Group, Front: front, Kids: []*dock.Node{{ID: "j1", Kind: dock.Item}, {ID: "j2", Kind: dock.Item}}}
		root = &dock.Node{ID: "#work", Kind: dock.Column, Share: 0.5, Kids: []*dock.Node{own, tabs}}
		st.Panes = append(st.Panes,
			app.Pane{ID: "j1", Title: "make test", Kind: app.KindTerminal, Joined: share.Key, From: "Anna", Ended: share.Stands == app.JoinedOver},
			app.Pane{ID: "j2", Title: "logs", Kind: app.KindTerminal, Joined: share.Key, From: "Anna", Ended: share.Stands == app.JoinedOver})
		st.Joined = []app.JoinedShare{*share}
	}
	st.Layout = dock.Layout{Grouped: true, Windows: []dock.Window{{ID: 0, Keep: true, Root: root}}}
	return withServers(st)
}

// TestFilmFollowAndRemove films Follow and Remove on a share joined. The
// user works in a terminal of their own while following Anna: as Anna
// moves, her pane comes to the front of its tabs, and the keyboard stays
// in the user's terminal. Then Anna ends the share, and Remove on its
// card shrinks the card and the share's panes out. It runs only with
// KAKEL_FILM naming a folder.
func TestFilmFollowAndRemove(t *testing.T) {
	dir := filmtest.Dir(t)
	_, _, publish := windowStageOf(t, geom.Sz(1100, 700))
	f := filmtest.New(t, dir, "kakel-follow-remove")
	film := func(n int) {
		for i := range n {
			frames(1)
			if i%2 == 0 {
				f.Add(gunimtest.Pixels(t, lastWindow))
			}
		}
	}
	j := joinedAnna()
	j.Follows = true
	j.Panes[0].Here, j.Panes[1].Here = "j1", "j2"
	publish(followState(&j, "j1"))
	settle()
	film(30)
	for _, step := range []func() string{
		func() string { j.Panes[0].HostIn, j.Panes[1].HostIn = false, true; return "j2" },
		func() string { j.Panes[0].HostIn, j.Panes[1].HostIn = true, false; return "j1" },
		func() string {
			j.Stands, j.Title, j.Follows = app.JoinedOver, "Anna stopped sharing", false
			return "j1"
		},
	} {
		front := step()
		publish(followState(&j, front))
		film(50)
	}
	publish(followState(nil, ""))
	film(60)
	f.Done(30)
}
