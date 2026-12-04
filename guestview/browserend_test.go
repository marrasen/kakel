package guestview

import (
	"slices"
	"testing"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/widget"

	"github.com/marrasen/kakel/guestconn"
	"github.com/marrasen/kakel/serve"
)

// A host of another version ends the page saying a browser may do what
// this cannot, as the browser runs the host's own kakel, and the key is
// kept, for the link to be used there. A share that ended otherwise
// says nothing of a browser. kakel offers Open in Browser on what it
// says.
func TestAnotherVersionSaysABrowserMay(t *testing.T) {
	quick(t)
	for _, c := range []struct {
		name    string
		err     error
		browser bool
	}{
		{"a newer host", &guestconn.VersionError{Host: serve.Protocol + 1, Guest: serve.Protocol}, true},
		{"an older host", &guestconn.VersionError{Host: 0, Guest: serve.Protocol}, true},
		{"refused", guestconn.ErrRefused, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			cr := newCourse(t, true, nil, c.err)
			cr.on(PageOver)
			if got := cr.state().Over.Browser; got != c.browser {
				t.Fatalf("the end says a browser may: %v", got)
			}
			if c.browser && !cr.keep.kept() {
				t.Error("the key went with the end")
			}
		})
	}
}

// The page in a browser offers no other browser at its end.
func TestABrowsersEndOffersNoBrowser(t *testing.T) {
	o := Over{Title: "The host runs a newer kakel", Text: "This kakel is older than the host's. Update kakel.", Browser: true}
	s := newStage(t, geom.Sz(800, 600), State{Page: PageWaiting})
	s.settle()
	s.show(func(st *State) { st.Page, st.Over = PageOver, o })
	s.settle()
	if b, _ := s.page.card.first.(*widget.Button); b != nil {
		t.Fatalf("a browser's page offers %q", b.Label)
	}
}

// Leaving from the window is told to the host.
func TestLeavingIsToldToTheHost(t *testing.T) {
	quick(t)
	host := newFake(in("p1"))
	cr := newCourse(t, true, nil, host)
	cr.on(PageWindow)
	cr.do(Leave{})
	cr.on(PageOver)
	cr.until("the host to be told", func() bool {
		host.mu.Lock()
		defer host.mu.Unlock()
		return host.left
	})
}

// The tab is named after the pane the guest is in.
func TestTheTabIsNamedAfterThePane(t *testing.T) {
	s := newStage(t, geom.Sz(800, 600), inWindow("p1"))
	s.settle()
	if s.page.title != "p1 — kakel" {
		t.Errorf("the title is %q", s.page.title)
	}
}

// Leave asks first.
func TestLeaveAsksFirst(t *testing.T) {
	s := newStage(t, geom.Sz(800, 600), inWindow("p1"))
	s.settle()
	s.intents()
	s.page.askLeave(s.u)
	s.settle()
	if s.page.dialog == nil {
		t.Fatal("nothing asks")
	}
	s.click(s.page.dialog.OK())
	s.settle()
	if in := s.intents(); !slices.Contains(in, gunim.Intent(Leave{})) {
		t.Errorf("Leave asked for %v", in)
	}
}
