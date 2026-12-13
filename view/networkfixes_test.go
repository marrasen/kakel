package view

import (
	"testing"
	"time"

	"github.com/marrasen/kakel/app"
)

// A port's problem keeps its words while its fold closes, as the stream
// line under it does, so the words go with the row rather than before it.
func TestAPortProblemKeepsItsWordsAsItFolds(t *testing.T) {
	r := newPortRow()
	p := app.NetPort{Kakel: "d2", KakelName: "desktop", Name: "web", Where: "localhost:8080", Local: "127.0.0.1:8080",
		Problem: "127.0.0.1:8080 is in use here"}
	r.show(p, nil)
	if !r.trouble.Open() || r.problem.Text != p.Problem {
		t.Fatalf("the problem shows %q, open %v", r.problem.Text, r.trouble.Open())
	}
	p.Problem, p.On = "", true
	r.show(p, nil)
	if r.trouble.Open() {
		t.Fatal("the problem gone, its fold is still open")
	}
	if r.problem.Text != "127.0.0.1:8080 is in use here" {
		t.Fatalf("the fold closing, the problem says %q", r.problem.Text)
	}
}

// Add key keeps a pasted line until the key is listed, so a bad paste is
// still there to fix when the toast says what is wrong; listed, the field
// empties.
func TestAddKeyKeepsTheLineUntilItIsListed(t *testing.T) {
	n := newNetKeys()
	st := app.NetworkState{In: true, Admin: true}
	n.show(st, nil)
	bad := "ssh-ed25519 AAAA-not-a-key me@laptop"
	n.line.SetText(bad, nil)
	if in, ok := n.add.OnClick(nil).(app.NetworkAddKey); !ok || in.Line != bad {
		t.Fatalf("Add key sent %#v", in)
	}
	n.show(st, nil)
	if got := n.line.Text(); got != bad {
		t.Fatalf("after a bad key the field holds %q", got)
	}
	good := "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIIm3xMZvMDnHpyP3HF0dUqGNdUQyVVeYI1PF3ZyNb5Cm me@laptop"
	n.line.SetText(good, nil)
	n.add.OnClick(nil)
	n.show(st, nil)
	if got := n.line.Text(); got != good {
		t.Fatalf("before the key is listed the field holds %q", got)
	}
	st.Keys.Listed = []app.NetListedKey{{Line: good, Fingerprint: app.KeyPrint(good), Comment: "me@laptop", Type: "ssh-ed25519"}}
	if st.Keys.Listed[0].Fingerprint == "" {
		t.Fatal("the good key has no fingerprint")
	}
	n.show(st, nil)
	if got := n.line.Text(); got != "" {
		t.Fatalf("the key listed, the field still holds %q", got)
	}
	// A key pasted that is listed already, with no Add key, stays put.
	n.line.SetText(good, nil)
	n.show(st, nil)
	if got := n.line.Text(); got != good {
		t.Fatalf("a listed key pasted with no Add key was cleared: %q", got)
	}
}

// The same problem twice flashes the form's line the second time, so a
// second failed click is seen; the first time it shows, and another form's
// problem, don't flash.
func TestTheSameProblemAgainFlashesTheLine(t *testing.T) {
	f := newFormNote()
	moves := func() bool { return f.says.Step(time.Millisecond) }
	st := app.NetworkState{Problem: "The relay can't be reached.", Form: "relay", Problems: 1}
	f.show("relay", st, nil)
	if !f.fold.Open() || moves() {
		t.Fatalf("the first problem: open %v, flashing %v", f.fold.Open(), moves())
	}
	f.show("relay", st, nil)
	if moves() {
		t.Fatal("the same state shown again flashed the line")
	}
	st.Problems++
	f.show("relay", st, nil)
	if !moves() {
		t.Fatal("the same problem again did not flash the line")
	}
	g := newFormNote()
	g.show("create", st, nil)
	st.Problems++
	g.show("create", st, nil)
	if g.says.Step(time.Millisecond) || g.fold.Open() {
		t.Fatal("another form's problem flashed or opened this form's line")
	}
}

// A card's words keep what stays the same while what changed fades.
func TestKeptLead(t *testing.T) {
	for _, c := range []struct{ a, b, want string }{
		{"laptop or desktop · online", "laptop or desktop · last seen just now", "laptop or desktop · "},
		{"server · last seen 1 min ago", "server · last seen 2 min ago", "server · "},
		{"nas is away · backup.lan", "through nas · backup.lan", ""},
		{"a · b · c", "a · b · d", "a · b · "},
	} {
		if got := keptLead(c.a, c.b); got != c.want {
			t.Errorf("keptLead(%q, %q) = %q, want %q", c.a, c.b, got, c.want)
		}
	}
}
