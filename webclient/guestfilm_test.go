//go:build !js

package main_test

import (
	"fmt"
	"sync"
	"testing"

	"github.com/marrasen/gunim/widget/dock"

	"github.com/marrasen/kakel/guestconn"
	"github.com/marrasen/kakel/guestlook"
	"github.com/marrasen/kakel/internal/filmtest"
	"github.com/marrasen/kakel/internal/webtest"
)

// TestFilmAGuestOnAPhone films a guest at a phone's size: its name, the
// wait, being let in, and following the host from pane to pane. It runs
// only with KAKEL_FILM naming a folder, for a person to look at.
func TestFilmAGuestOnAPhone(t *testing.T) {
	dir := filmtest.Dir(t)
	h := newHost(t, "p1", "p2")
	tabs := func(in string) []byte {
		l := dock.NewLayout(true, "p1", "p2")
		l.Show(in)
		raw, err := guestlook.Layout(l.Windows[0].Root, func(string) bool { return true })
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	h.change(func(st *guestconn.State) { st.Layout, st.HostIn = tabs("p1"), "p1" })
	p := h.open(390, 844, 1)
	on(p, "the join page", 0)
	f := filmtest.New(t, dir, "browser-guest-phone")
	stop, done := filmPage(p, f)
	steady()
	p.Type("Bo")
	steady()
	p.Type("\r")
	on(p, "the wait", 1)
	steady()
	steady()
	h.allow(true)
	on(p, "the window", 2)
	steady()
	steady()
	for _, id := range []string{"p2", "p1"} {
		h.change(func(st *guestconn.State) { st.Layout, st.HostIn = tabs(id), id })
		p.Await("the guest following to "+id, fmt.Sprintf(`kakelGuest.state().shown.includes(%q)`, id), longest)
		steady()
		steady()
		keep(t, p, "film-following-"+id)
	}
	close(stop)
	fps := <-done
	f.Done(fps)
}

// filmPage keeps what the page draws, until stop closes; done then
// has how many frames a second the film is.
func filmPage(p *webtest.Page, f *filmtest.Film) (stop chan struct{}, done chan float64) {
	stop, done = make(chan struct{}), make(chan float64, 1)
	type drawn struct {
		png []byte
		at  float64
	}
	var mu sync.Mutex
	var all []drawn
	end := p.Screencast(func(png []byte, at float64) {
		mu.Lock()
		all = append(all, drawn{png, at})
		mu.Unlock()
	})
	go func() {
		<-stop
		end()
		mu.Lock()
		defer mu.Unlock()
		// A frame comes only when the page draws: each is held until the
		// next, at 30 a second.
		const fps = 30
		if len(all) > 0 {
			first, last := all[0].at, all[len(all)-1].at+1
			for i, t := 0, first; t < last; t += 1.0 / fps {
				for i+1 < len(all) && all[i+1].at <= t {
					i++
				}
				f.AddJPEG(all[i].png)
			}
		}
		done <- fps
	}()
	return stop, done
}
