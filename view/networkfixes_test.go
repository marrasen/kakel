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

// The same problem twice flashes the form's line the second time, so a
// second failed click is seen; the first time it shows, and another form's
// problem, don't flash.
func TestTheSameProblemAgainFlashesTheLine(t *testing.T) {
	f := newFormNote()
	moves := func() bool { return f.says.Step(time.Millisecond) }
	st := app.NetworkState{Problem: "The hub can't be reached.", Form: "relay", Problems: 1}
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
