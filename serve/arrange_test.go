package serve

import (
	"errors"
	"slices"
	"testing"

	"github.com/marrasen/kakel/session"
)

// A window that reaches the whole of the other has one of its windows arranged as it asks, and what the other
// refuses is told.
func TestAWindowIsArrangedAsTheClientAsks(t *testing.T) {
	type asked struct {
		window int
		root   *Node
		known  []string
		by     string
	}
	got := make(chan asked, 2)
	refuse := false
	_, w := takenOverServing(t, Config{Arrange: func(window int, root *Node, known []string, by string) error {
		got <- asked{window, root, known, by}
		if refuse {
			return errors.New("no window 9 here")
		}
		return nil
	}})
	root := &Node{Kind: NodeGroup, Front: "p2", Kids: []*Node{{ID: "p2", Kind: NodeItem}, {ID: "p1", Kind: NodeItem}}}
	if err := w.Arrange(3, root, []string{"p1", "p3"}, "b1"); err != nil {
		t.Fatal(err)
	}
	a := <-got
	if a.window != 3 || a.root == nil || len(a.root.Kids) != 2 || a.root.Kids[0].ID != "p2" || a.root.Front != "p2" || !slices.Equal(a.known, []string{"p1", "p3"}) || a.by != "b1" {
		t.Fatalf("asked to arrange window %d as %+v, knowing of %v, by %q", a.window, a.root, a.known, a.by)
	}
	refuse = true
	if err := w.Arrange(9, root, nil, "b2"); !errors.Is(err, ErrNotArranged) {
		t.Fatalf("a refusal gave %v", err)
	}
	<-got
}

// A window that cannot arrange its windows for another says no, as one of an older build does.
func TestAWindowThatCannotArrangeSaysSo(t *testing.T) {
	_, w := takenOverServing(t, Config{})
	if err := w.Arrange(1, &Node{ID: "p1", Kind: NodeItem}, nil, "b"); !errors.Is(err, ErrNotArranged) {
		t.Fatalf("asked of a window that cannot, it gave %v", err)
	}
	if _, err := w.OpenInWindow(1, "", 80, 24, nil); !errors.Is(err, ErrCannotOpenInWindow) {
		t.Fatalf("a terminal asked of a window that cannot gave %v", err)
	}
	if err := w.EndPane("p1"); !errors.Is(err, ErrNotEnded) {
		t.Fatalf("a pane closed by a window that cannot gave %v", err)
	}
}

// A window that reaches the whole of the other has the pane it names closed there, and hears when it was not.
func TestAPaneIsEndedAsTheClientAsks(t *testing.T) {
	got := make(chan string, 2)
	_, w := takenOverServing(t, Config{EndPane: func(pane string) error {
		got <- pane
		if pane != "p1" {
			return errors.New("no such pane")
		}
		return nil
	}})
	if err := w.EndPane("p1"); err != nil {
		t.Fatal(err)
	}
	if p := <-got; p != "p1" {
		t.Fatalf("asked to close %q", p)
	}
	if err := w.EndPane("p9"); !errors.Is(err, ErrNotEnded) {
		t.Fatalf("a refusal gave %v", err)
	}
	<-got
}

// A new terminal is opened in the window asked, beside the pane asked.
func TestATerminalIsOpenedInAWindow(t *testing.T) {
	type asked struct {
		window int
		beside string
	}
	got := make(chan asked, 1)
	_, w := takenOverServing(t, Config{OpenInWindow: func(window int, beside string, cols, rows int) (session.Session, Attached, error) {
		got <- asked{window, beside}
		return newEchoSession(cols, rows), Attached{ID: "p9", Kind: "Terminal"}, nil
	}})
	named := make(chan Attached, 1)
	sess, err := w.OpenInWindow(2, "p1", 90, 30, func(a Attached) { named <- a })
	if err != nil {
		t.Fatal(err)
	}
	defer sess.Close()
	read(t, sess, "started at 90x30")
	if a := <-got; a != (asked{2, "p1"}) {
		t.Fatalf("the other window was asked for %+v", a)
	}
	if a := <-named; a.ID != "p9" {
		t.Fatalf("named %+v", a)
	}
}

// A share, even of everything, neither arranges the windows nor opens terminals in them.
func TestAShareNeitherArrangesNorOpensInAWindow(t *testing.T) {
	called := make(chan string, 2)
	r := serveShares(t, []Share{{ID: "all", Ask: true}}, Config{
		Arrange: func(int, *Node, []string, string) error { called <- "arrange"; return nil },
		EndPane: func(string) error { called <- "end"; return nil },
		OpenInWindow: func(int, string, int, int) (session.Session, Attached, error) {
			called <- "open"
			return nil, Attached{}, errors.New("opened")
		},
	})
	w, _ := r.link(t, "all")
	a := r.question(t)
	waitFor(t, "the caller to be told it waits", w.Waiting)
	a.answer <- true
	reaches(t, w, "p1", "p2", "p3")
	if err := w.Arrange(0, &Node{ID: "p1", Kind: NodeItem}, nil, "b"); !errors.Is(err, ErrNotArranged) {
		t.Fatalf("a share arranged: %v", err)
	}
	if _, err := w.OpenInWindow(0, "", 80, 24, nil); err == nil {
		t.Fatal("a share opened a terminal in a window")
	}
	if err := w.EndPane("p1"); !errors.Is(err, ErrNotEnded) {
		t.Fatalf("a share closed a pane: %v", err)
	}
	select {
	case what := <-called:
		t.Fatalf("a share was let %s", what)
	default:
	}
}
