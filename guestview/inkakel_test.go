package guestview

import (
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/widget"

	"github.com/marrasen/kakel/guestconn"
	"github.com/marrasen/kakel/serve"
)

// In kakel's own window, a host of another version is met with the link
// to open in a browser, which runs the host's own kakel. A share that
// ended otherwise offers no browser.
func TestAnotherVersionOffersTheBrowser(t *testing.T) {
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
			opened := make(chan struct{}, 4)
			cr := newCourse(t, true, func(cfg *Config) { cfg.OpenInBrowser = func() { opened <- struct{}{} } }, c.err)
			cr.on(PageOver)
			if got := cr.state().Over.Browser; got != c.browser {
				t.Fatalf("the end offers the browser: %v", got)
			}
			cr.do(InBrowser{})
			select {
			case <-opened:
				if !c.browser {
					t.Fatal("the link opened in a browser from an end that offers none")
				}
			case <-time.After(200 * time.Millisecond):
				if c.browser {
					t.Fatal("Open in Browser opened nothing")
				}
			}
			if !c.browser {
				return
			}
			// The link is unused: the browser can join with it.
			if !cr.keep.kept() {
				t.Error("the key went with the end")
			}
		})
	}
}

// The end of another version has Open in Browser in kakel's window, which
// asks for it, and nothing of it in a browser. It comes with the page,
// sliding in as the page before goes.
func TestOpenInBrowserShowsInKakelAlone(t *testing.T) {
	o := Over{Title: "The host runs a newer kakel", Text: "This kakel is older than the host's. Update kakel.", Browser: true}
	for _, inKakel := range []bool{true, false} {
		t.Run("in kakel "+strconv.FormatBool(inKakel), func(t *testing.T) {
			s := newStage(t, geom.Sz(800, 600), State{Page: PageWaiting}, func(c *Config) {
				if inKakel {
					c.OpenInBrowser = func() {}
				}
			})
			s.settle()
			s.intents()
			s.show(func(st *State) { st.Page, st.Over = PageOver, o })
			var tops []float32
			for i := range 30 {
				s.frames(1)
				if b := s.page.card.first; b != nil {
					if box, ok := s.u.Bounds(b); ok {
						tops = append(tops, box.Min.Y)
					}
				}
				if inKakel && i%5 == 0 {
					s.shot("guest-browser-in-" + strconv.Itoa(i))
				}
			}
			s.settle()
			b, _ := s.page.card.first.(*widget.Button)
			if !inKakel {
				if b != nil {
					t.Fatalf("a browser's page offers %q", b.Label)
				}
				return
			}
			s.shot("guest-browser")
			if b == nil || b.Label != "Open in Browser" {
				t.Fatalf("the end offers %v", s.page.card.first)
			}
			if len(tops) < 2 || tops[0] == tops[len(tops)-1] {
				t.Errorf("the button stood still as the page came: %v", tops)
			}
			s.click(b)
			if in := s.intents(); !slices.Contains(in, gunim.Intent(InBrowser{})) {
				t.Errorf("Open in Browser sent %v", in)
			}
		})
	}
}

// In kakel's own window the page says the host sees the guest's kakel,
// not its browser.
func TestTheJoinPageNamesKakel(t *testing.T) {
	s := newStage(t, geom.Sz(800, 600), State{Page: PageJoin}, func(c *Config) { c.OpenInBrowser = func() {} })
	s.settle()
	if got := s.page.card.text.Text; got != joinSaysHere {
		t.Fatalf("the page says %q", got)
	}
}

// Closing the window asks first, as Leave does, and leaving then closes
// the window too.
func TestClosingTheWindowAsksToLeave(t *testing.T) {
	s := newStage(t, geom.Sz(800, 600), inWindow("p1"))
	s.settle()
	s.intents()
	s.page.askLeaving(true, s.u)
	s.settle()
	s.shot("guest-close-asks")
	if s.page.dialog == nil {
		t.Fatal("nothing asks")
	}
	s.click(s.page.dialog.OK())
	s.settle()
	if in := s.intents(); !slices.Contains(in, gunim.Intent(Leave{Close: true})) {
		t.Errorf("Leave asked for %v", in)
	}
}

// Asked to close the window, a guest not yet in leaves at once, and one
// leaving is told to the host.
func TestClosingBeforeJoiningLeavesAtOnce(t *testing.T) {
	quick(t)
	s := joinsFirst()
	cr := newCourse(t, false, nil, s)
	cr.on(PageJoin)
	cr.do(CloseAsked{})
	cr.on(PageOver)

	host := newFake(in("p1"))
	cr = newCourse(t, true, nil, host)
	cr.on(PageWindow)
	cr.do(Leave{Close: true})
	cr.on(PageOver)
	cr.until("the host to be told", func() bool {
		host.mu.Lock()
		defer host.mu.Unlock()
		return host.left
	})
}

// In kakel's own window the title, which the taskbar shows, names the
// host and never a pane's title, which the host's program sets; in a
// browser the tab is named after the pane.
func TestTheWindowTitleNamesTheHost(t *testing.T) {
	for inKakel, want := range map[bool]string{true: "Shared by Anna — kakel", false: "p1 — kakel"} {
		s := newStage(t, geom.Sz(800, 600), inWindow("p1"), func(c *Config) {
			if inKakel {
				c.OpenInBrowser = func() {}
			}
		})
		s.settle()
		if s.page.title != want {
			t.Errorf("in kakel %v, the title is %q", inKakel, s.page.title)
		}
	}
}
