package guestview

import (
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/geom"
	gi "github.com/marrasen/gunim/input"
	"github.com/marrasen/gunim/widget"
)

// buttonOf is the card's button labelled word, or nil.
func buttonOf(c *card, word string) *widget.Button {
	if c == nil {
		return nil
	}
	for _, it := range c.body.items {
		if b, ok := it.node.(*widget.Button); ok && b.Label == word {
			return b
		}
	}
	return nil
}

// linkOf is the card's link, or nil.
func linkOf(c *card) *widget.Link {
	for _, it := range c.body.items {
		if l, ok := it.node.(*widget.Link); ok {
			return l
		}
	}
	return nil
}

// The join page has Open in kakel where the page is given the way to hand
// the link over, and nowhere else: not in kakel's own window, nor where
// the browser is not on a desktop kakel runs on. It comes with the page,
// sliding in as the page before goes.
func TestOpenInKakelShowsWhereOffered(t *testing.T) {
	for _, offered := range []bool{true, false} {
		t.Run("offered "+strconv.FormatBool(offered), func(t *testing.T) {
			s := newStage(t, geom.Sz(800, 600), State{Page: PageWaiting}, func(c *Config) {
				if offered {
					c.OpenInKakel = func(func(Handed)) {}
				}
			})
			s.settle()
			s.show(func(st *State) { st.Page = PageJoin })
			var tops []float32
			for i := range 30 {
				s.frames(1)
				if b := buttonOf(s.page.card, inKakelWord); b != nil {
					if box, ok := s.u.Bounds(b); ok {
						tops = append(tops, box.Min.Y)
					}
				}
				if offered && i%5 == 0 {
					s.shot("guest-kakel-join-in-" + strconv.Itoa(i))
				}
			}
			s.settle()
			b := buttonOf(s.page.card, inKakelWord)
			if !offered {
				if b != nil {
					t.Fatal("the page offers Open in kakel with no way to hand the link over")
				}
				return
			}
			s.shot("guest-kakel-join")
			if b == nil {
				t.Fatal("the page has no Open in kakel")
			}
			if len(tops) < 2 || tops[0] == tops[len(tops)-1] {
				t.Errorf("the button stood still as the page came: %v", tops)
			}
			s.intents()
			s.click(b)
			if in := s.intents(); !slices.Contains(in, gunim.Intent(ToKakel{})) {
				t.Errorf("Open in kakel sent %v", in)
			}
		})
	}
}

// Each step of the link on its way to kakel is a page of its own, which
// slides in as the one before goes: Opening, Opened, and, where nothing
// took the link, kakel may not be installed, with kakel's downloads. Join
// Here has the join page back from each, with the name as it was typed.
func TestTheLinkOnItsWayToKakel(t *testing.T) {
	s := newStage(t, geom.Sz(800, 600), State{Page: PageJoin}, func(c *Config) { c.OpenInKakel = func(func(Handed)) {} })
	s.settle()
	s.typing("Bo")
	join := s.page.card
	for _, c := range []struct {
		h     Handed
		title string
	}{
		{HandedOpening, openingTitle}, {HandedOpened, openedTitle}, {HandedMissing, missingTitle}, {HandedUnsure, unsureTitle},
	} {
		t.Run(c.title, func(t *testing.T) {
			if c.h != HandedOpening {
				s.show(func(st *State) { st.Kakel = HandedOpening })
				s.settle()
			}
			s.show(func(st *State) { st.Kakel = c.h })
			var tops []float32
			for i := range 30 {
				s.frames(1)
				if box, ok := s.u.Bounds(s.page.card.title); ok {
					tops = append(tops, box.Min.Y)
				}
				if i%5 == 0 {
					s.shot("guest-kakel-" + strconv.Itoa(int(c.h)) + "-in-" + strconv.Itoa(i))
				}
			}
			s.settle()
			s.shot("guest-kakel-" + strconv.Itoa(int(c.h)))
			if got := s.page.card.title.Text; got != c.title {
				t.Fatalf("the page says %q", got)
			}
			if len(tops) < 2 || tops[0] == tops[len(tops)-1] {
				t.Errorf("the page stood still as it came: %v", tops)
			}
			if got := linkOf(s.page.card) != nil; got != (c.h == HandedMissing) {
				t.Errorf("kakel's downloads are offered: %v", got)
			}
			s.intents()
			if l := linkOf(s.page.card); l != nil {
				s.click(l)
				if in := s.intents(); !slices.Contains(in, gunim.Intent(GetKakel{})) {
					t.Errorf("Download kakel sent %v", in)
				}
			}
			here := buttonOf(s.page.card, hereWord)
			if here == nil {
				t.Fatal("there is no Join Here")
			}
			s.click(here)
			if in := s.intents(); !slices.Contains(in, gunim.Intent(JoinHere{})) {
				t.Errorf("Join Here sent %v", in)
			}
			s.show(func(st *State) { st.Kakel = HandedNot })
			s.settle()
			if s.page.card != join {
				t.Fatal("the join page came back made anew")
			}
			f, ok := join.first.(*widget.TextField)
			if !ok || f.Text() != "Bo" {
				t.Fatalf("the name is %v", join.first)
			}
			// Picked whole again: what is typed takes its place.
			s.typing("Bo")
			if f.Text() != "Bo" {
				t.Errorf("typed over, the name is %q", f.Text())
			}
		})
	}
}

// Open in kakel hands the link over, and the page waits to hear that
// kakel took it, or that nothing did. Meanwhile, and after, nothing is
// dialled and Join does nothing, so the link is unused when kakel has it.
// Join Here has the page join after all, and word of a hand-over taken
// back is let be.
func TestOpenInKakelLeavesTheLinkUnused(t *testing.T) {
	quick(t)
	var mu sync.Mutex
	var told []func(Handed)
	hands := func() []func(Handed) { mu.Lock(); defer mu.Unlock(); return slices.Clone(told) }
	s := joinsFirst()
	c := newCourse(t, false, func(cfg *Config) {
		cfg.OpenInKakel = func(opened func(Handed)) { mu.Lock(); defer mu.Unlock(); told = append(told, opened) }
	}, s)
	c.on(PageJoin)
	c.do(ToKakel{})
	c.until("the link handed to kakel", func() bool { return len(hands()) == 1 && c.state().Kakel == HandedOpening })
	c.do(ToKakel{})
	c.do(Join{"Bo"})
	time.Sleep(20 * time.Millisecond)
	if n := len(hands()); n != 1 || c.dials() != 0 || c.state().Busy {
		t.Fatalf("handed %d times, dialled %d times, busy %v", n, c.dials(), c.state().Busy)
	}
	hands()[0](HandedOpened)
	c.until("kakel to have it", func() bool { return c.state().Kakel == HandedOpened })
	c.do(Join{"Bo"})
	time.Sleep(20 * time.Millisecond)
	if c.dials() != 0 {
		t.Fatal("the page joined with kakel open")
	}

	// Nothing takes it: kakel may not be installed.
	c.do(JoinHere{})
	c.until("the join page", func() bool { return c.state().Kakel == HandedNot })
	c.do(ToKakel{})
	c.until("the link handed again", func() bool { return len(hands()) == 2 })
	hands()[1](HandedMissing)
	c.until("kakel may not be installed", func() bool { return c.state().Kakel == HandedMissing })

	// The page lost the keyboard and got it back: it cannot tell.
	c.do(JoinHere{})
	c.do(ToKakel{})
	c.until("the link handed once more", func() bool { return len(hands()) == 3 })
	hands()[2](HandedUnsure)
	c.until("the page unsure", func() bool { return c.state().Kakel == HandedUnsure })
	c.do(Join{"Bo"})
	time.Sleep(20 * time.Millisecond)
	if c.dials() != 0 {
		t.Fatal("the page joined, unsure whether kakel opened")
	}

	// Word of a hand-over taken back is let be.
	c.do(JoinHere{})
	c.do(ToKakel{})
	c.until("the link handed a fourth time", func() bool { return len(hands()) == 4 })
	c.do(JoinHere{})
	c.until("the join page", func() bool { return c.state().Kakel == HandedNot })
	hands()[3](HandedOpened)
	time.Sleep(20 * time.Millisecond)
	if h := c.state().Kakel; h != HandedNot {
		t.Fatalf("word of a hand-over taken back shows %v", h)
	}

	c.do(Join{"Bo"})
	c.on(PageWaiting)
	if c.dials() != 1 || s.named != "Bo" {
		t.Errorf("dialled %d times, joined as %q", c.dials(), s.named)
	}
	// Past the join page it is offered no more.
	c.do(ToKakel{})
	time.Sleep(20 * time.Millisecond)
	if n := len(hands()); n != 4 {
		t.Errorf("handed over from the waiting page: %d", n)
	}
}

// With no way to hand the link over, as in kakel's own window, asking
// does nothing.
func TestNoKakelToOpenIn(t *testing.T) {
	quick(t)
	c := newCourse(t, false, nil, joinsFirst())
	c.on(PageJoin)
	c.do(ToKakel{})
	time.Sleep(20 * time.Millisecond)
	if h := c.state().Kakel; h != HandedNot {
		t.Fatalf("the page shows %v", h)
	}
}

// kakel is offered on the desktops it runs on alone.
func TestKakelRunsOnWindowsAndLinux(t *testing.T) {
	for _, c := range []struct {
		agent, platform string
		runs            bool
	}{
		{"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36 Edg/131.0.0.0", "Win32", true},
		{"Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36", "Linux x86_64", true},
		{"Mozilla/5.0 (X11; Linux x86_64; rv:133.0) Gecko/20100101 Firefox/133.0", "Linux x86_64", true},
		{"Mozilla/5.0 (X11; Ubuntu; Linux x86_64; rv:133.0) Gecko/20100101 Firefox/133.0", "", true},
		{"Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.1 Safari/605.1.15", "MacIntel", false},
		{"Mozilla/5.0 (Linux; Android 14; Pixel 8) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Mobile Safari/537.36", "Linux armv8l", false},
		{"Mozilla/5.0 (iPhone; CPU iPhone OS 18_1 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.1 Mobile/15E148 Safari/604.1", "iPhone", false},
		{"Mozilla/5.0 (X11; CrOS x86_64 14541.0.0) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36", "Linux x86_64", false},
		{"", "", false},
	} {
		if got := KakelRuns(c.agent, c.platform); got != c.runs {
			t.Errorf("%q on %q: %v", c.agent, c.platform, got)
		}
	}
}

// In kakel's own window the join page names the relay it connects
// through. For a link from outside kakel, its name field has no keyboard
// until it is clicked, so a stray Enter joins nobody; a link opened from
// within kakel has the name ready to join with.
func TestALinkFromOutsideWaitsForAClick(t *testing.T) {
	for _, waits := range []bool{true, false} {
		t.Run("waits "+strconv.FormatBool(waits), func(t *testing.T) {
			s := newStage(t, geom.Sz(800, 600), State{Page: PageJoin, Name: "Bo"}, func(c *Config) {
				c.OpenInBrowser = func() {}
				c.Relay, c.KeyboardWaits = "relay.example.com", waits
			})
			s.settle()
			s.shot("native-join-waits-" + strconv.FormatBool(waits))
			var says []string
			for _, it := range s.page.card.body.items {
				if l, ok := it.node.(*widget.Label); ok {
					says = append(says, l.Text)
				}
			}
			if !slices.Contains(says, "Shared through relay.example.com") {
				t.Errorf("the page says %q", says)
			}
			s.intents()
			s.press(gi.KeyEnter, 0)
			joined := slices.Contains(s.intents(), gunim.Intent(Join{Name: "Bo"}))
			if joined == waits {
				t.Fatalf("Enter joined: %v", joined)
			}
			if !waits {
				return
			}
			name := s.page.card.name
			if name == nil {
				t.Fatal("no name field")
			}
			if s.u.Focused() == gunim.Node(name) {
				t.Fatal("the name field has the keyboard")
			}
			s.click(name)
			s.press(gi.KeyEnter, 0)
			if in := s.intents(); !slices.Contains(in, gunim.Intent(Join{Name: "Bo"})) {
				t.Errorf("clicked, Enter sent %v", in)
			}
		})
	}
}
