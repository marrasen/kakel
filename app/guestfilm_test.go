package app

import (
	"testing"
	"time"

	"github.com/marrasen/gunim/gunimtest"
	gi "github.com/marrasen/gunim/input"
	"github.com/marrasen/gunim/single"

	"github.com/marrasen/kakel/guestview"
	"github.com/marrasen/kakel/internal/filmtest"
)

// TestFilmAGuestInKakel films kakel joining a share as a guest: its name,
// the wait, being let in, and following the host from pane to pane. It
// runs only with KAKEL_FILM naming a folder, for a person to look at.
func TestFilmAGuestInKakel(t *testing.T) {
	dir := filmtest.Dir(t)
	r := newGuestRig(t)
	r.do(FocusPane{Pane: "p1"})
	l := r.share(true)
	r.a.handover(single.Handover{Args: []string{l.Link}})
	r.guestUntil("the page to ask for a name", func() bool { return r.page().Page == guestview.PageJoin })
	f := filmtest.New(t, dir, "kakel-guest")
	// Each frame is a 60th of a second of the window's clock; every other
	// one is kept, for a film of 30 a second. Between frames the
	// connection has a moment of real time.
	film := func(n int) {
		for i := range n {
			r.win().Frame(time.Second / 60)
			r.drain()
			if i%2 == 0 {
				f.Add(gunimtest.Pixels(t, r.win()))
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
	filmUntil := func(what string, ok func() bool) {
		r.until(what, func() bool {
			film(2)
			return ok()
		})
	}
	film(60)
	r.win().Input(gi.KeyPress{Key: gi.KeyTab, Time: time.Now()})
	film(20)
	r.win().Input(gi.KeyPress{Key: gi.KeyEnter, Time: time.Now()})
	filmUntil("the host to be asked", func() bool {
		got := r.a.linkByID(l.ID)
		return got != nil && got.stands == LinkAsking
	})
	film(90)
	r.do(AnswerGuest{ID: l.ID, Allow: true, CanType: true})
	filmUntil("the window", func() bool { return r.page().Page == guestview.PageWindow })
	film(90)
	r.do(FocusPane{Pane: "p2"})
	filmUntil("the guest following to p2", func() bool { return r.only().In == "p2" })
	film(90)
	r.do(FocusPane{Pane: "p1"})
	filmUntil("the guest following back to p1", func() bool { return r.only().In == "p1" })
	film(90)
	f.Done(30)
}
