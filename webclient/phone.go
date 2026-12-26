//go:build js && wasm

package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"syscall/js"
	"time"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/paint"
	"github.com/marrasen/gunim/widget"

	"github.com/marrasen/kakel/look"
	"github.com/marrasen/kakel/phoneconn"
)

// kakel's page on a phone (review/phone-kakel-plan.md, "The page"): a hub
// that shows it serves the web client's first file with the hashes of its
// other files in a kakel-files meta (relay/pagebundle.go). A share's page
// has none, and is what it always was.

// phonePage reports whether the page is kakel's page on a phone, served by
// a hub, rather than a share's page.
func phonePage() bool {
	return !js.Global().Get("document").Call("querySelector", `meta[name="kakel-files"]`).IsNull()
}

// phoneTopic is what the phone's view is told things on.
const phoneTopic = "phone"

// phoneState is what the phone's page shows: each computer, as a line.
type phoneState struct {
	Rows []phoneLine
}

// phoneLine is one computer of the list.
type phoneLine struct {
	ID, Name, Says string
}

// shownPhone is the newest view of the page, for the tests.
var shownPhone = func(phoneconn.View, *phoneconn.Conns) {}

// showPhone shows the user's computers, as the page's connections reach
// them, until the page closes. It is a plain list: the page's own look
// and words come later (#599).
func showPhone(ctx context.Context, w *gunim.Window, th look.Themed) error {
	loc := js.Global().Get("location")
	hub := loc.Get("hostname").String()
	conns, err := phoneconn.New(phoneconn.Config{
		Net:   phoneconn.HubNet{Base: loc.Get("origin").String()},
		Store: browserStore{},
		Hub:   hub,
		Yield: yielding(),
	})
	if err != nil {
		return err
	}
	go func() {
		if err := conns.Run(ctx); err != nil && !errors.Is(err, context.Canceled) {
			log.Printf("kakel's page: %v", err)
		}
	}()
	watchSight(ctx, conns)
	c := w.Client()
	gunim.RegisterView(w, phoneTopic, func(phoneState) *phoneView { return newPhoneView(th) }, (*phoneView).update)
	if err := c.Mount(gunim.Root, phoneTopic, phoneTopic, phoneState{}, phoneTopic); err != nil {
		return err
	}
	drawn()
	// A wait's seconds count down while one is shown.
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		v := conns.View()
		shownPhone(v, conns)
		if err := c.Publish(phoneTopic, stateOf(v, time.Now())); err != nil {
			return err
		}
		select {
		case <-ctx.Done():
			return nil
		case <-conns.Changed():
		case <-tick.C:
		case _, ok := <-c.Intents():
			if !ok {
				return nil
			}
		}
	}
}

// stateOf is what the page shows of v at now.
func stateOf(v phoneconn.View, now time.Time) phoneState {
	var st phoneState
	for _, c := range v.Computers {
		name := c.Name
		if name == "" {
			name = "A computer"
		}
		st.Rows = append(st.Rows, phoneLine{ID: c.ID, Name: name, Says: says(c, now)})
	}
	return st
}

// says is what the list says of c, at now.
func says(c phoneconn.Computer, now time.Time) string {
	s := c.State
	switch s.Kind {
	case phoneconn.Connecting:
		return "Connecting…"
	case phoneconn.Open:
		n := 0
		for _, o := range c.Opens {
			if o.Kind == "terminal" {
				n++
			}
		}
		if n == 1 {
			return "1 terminal"
		}
		return fmt.Sprintf("%d terminals", n)
	case phoneconn.Offline:
		if s.Seen.IsZero() {
			return "Not reached. Is it on, with kakel running?"
		}
		return "Not reached since " + s.Seen.Local().Format("15:04") + ". Is it on, with kakel running?"
	case phoneconn.Old:
		return "Update kakel on it to use it from here."
	case phoneconn.NotAllowed:
		return "It doesn't let phones in now."
	case phoneconn.Behind:
		return "It hasn't heard of this phone yet."
	case phoneconn.EverythingOff:
		return "Everything is off there."
	case phoneconn.Busy:
		return "Busy. Trying again…"
	case phoneconn.AsksPIN:
		if s.Wrong {
			return fmt.Sprintf("Wrong PIN. %d tries left.", s.Tries)
		}
		return "It asks for the PIN."
	case phoneconn.Wait:
		return fmt.Sprintf("Too many wrong PINs. Wait %d seconds.", s.Seconds(now))
	case phoneconn.Locked:
		return "Too many wrong PINs: unlock it on a laptop or desktop."
	case phoneconn.Unpaired:
		return "This browser isn't paired with it."
	case phoneconn.OtherVersion:
		return "It runs another version of kakel."
	case phoneconn.Lost:
		return "Connection lost. Trying again…"
	case phoneconn.Resting:
		return "Not connected now."
	}
	return ""
}

// phoneView is the page: the list of computers, in a scroller.
type phoneView struct {
	body gunim.Node
	list *widget.List
	// laid says the view has been laid out, so its list is in the tree.
	laid bool
}

func newPhoneView(th look.Themed) *phoneView {
	l := widget.NewList()
	empty := widget.NewLabel("Looking for your computers…")
	empty.Fades = true
	l.SetEmpty(empty, nil)
	return &phoneView{body: widget.NewThemed(widget.NewPad(widget.NewScroll(l)), th.Content), list: l}
}

// update shows st: a computer that comes grows in, one that goes shrinks
// out, and what each says fades to the new words. Before the view is in
// the tree, its rows are there at once as it comes.
func (v *phoneView) update(st phoneState, u *gunim.UI) {
	at := u
	if !v.laid {
		at = nil
	}
	widget.Sync(v.list, at, st.Rows,
		func(l phoneLine) widget.Key { return widget.Key(l.ID) },
		newPhoneRow,
		(*phoneRow).set)
	u.Invalidate()
}

// Children implements [gunim.Composite].
func (v *phoneView) Children() []gunim.Node { return []gunim.Node{v.body} }

// Layout implements [gunim.Node].
func (v *phoneView) Layout(c gunim.Constraints, _ gunim.Frame, kids gunim.Children) geom.Size {
	v.laid = true
	k := kids.At(0)
	k.Layout(gunim.Tight(c.Max))
	k.Place(geom.Point{})
	return c.Max
}

// Paint implements [gunim.Node].
func (v *phoneView) Paint(p *paint.Painter, _ gunim.Frame, _ geom.Size, kids gunim.Children) {
	kids.At(0).Paint(p)
}

// phoneRow is one computer: its name, and what it says under it.
type phoneRow struct {
	body       gunim.Node
	name, says *widget.Label
}

func newPhoneRow(l phoneLine) *phoneRow {
	r := &phoneRow{name: widget.NewLabel(l.Name), says: widget.NewLabel(l.Says)}
	r.name.Fades, r.says.Fades = true, true
	r.name.Face = widget.BoldFont
	r.says.Size, r.says.Color = widget.CaptionSize, look.Faint
	col := widget.Column(r.name, r.says)
	col.Cross = widget.CrossStretch
	r.body = widget.NewPad(col)
	return r
}

func (r *phoneRow) set(l phoneLine, u *gunim.UI) {
	if r.name.Text != l.Name || r.says.Text != l.Says {
		r.name.Text, r.says.Text = l.Name, l.Says
		u.Invalidate()
	}
}

// Children implements [gunim.Composite].
func (r *phoneRow) Children() []gunim.Node { return []gunim.Node{r.body} }

// Layout implements [gunim.Node].
func (r *phoneRow) Layout(c gunim.Constraints, _ gunim.Frame, kids gunim.Children) geom.Size {
	k := kids.At(0)
	s := k.Layout(c)
	k.Place(geom.Point{})
	return s
}

// Paint implements [gunim.Node].
func (r *phoneRow) Paint(p *paint.Painter, _ gunim.Frame, _ geom.Size, kids gunim.Children) {
	kids.At(0).Paint(p)
}

// browserStore is the browser's localStorage, which it may refuse.
type browserStore struct{}

// Load implements phoneconn.Store.
func (browserStore) Load(key string) (string, bool) {
	var got string
	var ok bool
	_ = storage("localStorage", func(s js.Value) {
		if v := s.Call("getItem", key); v.Type() == js.TypeString {
			got, ok = v.String(), true
		}
	})
	return got, ok
}

// Save implements phoneconn.Store. The error a browser throws names
// nothing kept.
func (browserStore) Save(key, value string) error {
	if err := store("localStorage", key, value); err != nil {
		return fmt.Errorf("the browser keeps nothing for this page: %s", strings.SplitN(err.Error(), "\n", 2)[0])
	}
	return nil
}

// watchSight tells conns as the page comes into sight and goes out of it,
// and as the browser is online again, until ctx ends.
func watchSight(ctx context.Context, conns *phoneconn.Conns) {
	win := js.Global()
	doc := win.Get("document")
	visible := func() bool { return doc.Get("visibilityState").String() != "hidden" }
	// Called from the page's events, which must not wait: told beside them.
	sight := js.FuncOf(func(_ js.Value, a []js.Value) any {
		shown := visible()
		if len(a) > 0 && a[0].Get("type").String() == "pagehide" {
			shown = false
		}
		go conns.Sight(shown)
		return nil
	})
	online := js.FuncOf(func(js.Value, []js.Value) any {
		go conns.Online()
		return nil
	})
	doc.Call("addEventListener", "visibilitychange", sight)
	win.Call("addEventListener", "pageshow", sight)
	win.Call("addEventListener", "pagehide", sight)
	win.Call("addEventListener", "online", online)
	conns.Sight(visible())
	context.AfterFunc(ctx, func() {
		doc.Call("removeEventListener", "visibilitychange", sight)
		win.Call("removeEventListener", "pageshow", sight)
		win.Call("removeEventListener", "pagehide", sight)
		win.Call("removeEventListener", "online", online)
	})
}
