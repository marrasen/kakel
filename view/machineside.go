package view

import (
	"strings"
	"time"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/icon"
	"github.com/marrasen/gunim/widget"

	"github.com/marrasen/kakel/app"
	"github.com/marrasen/kakel/look"
	"github.com/marrasen/kakel/meter"
	"github.com/marrasen/kakel/words"
)

// The rows of a machine pane's sidebar as gunim's side pages show them:
// its icon and name, and for a profile or a folder its star, eye or bin.

// mpGraph is the last seconds of a tunnel's traffic, at the end of its
// row: the graph, and the rate it samples from rated.
type mpGraph struct {
	graph *widget.LiveGraph
	rate  meter.Rate
	rated *meter.Meter
}

// sideItems are the sidebar's rows, from mp.items, with what each row's
// buttons do kept in mp.actions.
func (mp *machinePane) sideItems() []widget.SideItem {
	mp.actions = map[string][]func(*gunim.UI) gunim.Intent{}
	out := make([]widget.SideItem, 0, len(mp.items))
	tunnels := map[string]bool{}
	for _, it := range mp.items {
		s, acts := mp.sideItem(it)
		if len(acts) > 0 {
			mp.actions[it.key] = acts
		}
		if it.tunnel != nil {
			tunnels[it.key] = true
		}
		out = append(out, s)
	}
	for k := range mp.graphs {
		if !tunnels[k] {
			delete(mp.graphs, k)
		}
	}
	return out
}

// sideItem is row it as the sidebar shows it, and what its buttons do,
// in order.
func (mp *machinePane) sideItem(it mpItem) (widget.SideItem, []func(*gunim.UI) gunim.Intent) {
	s := widget.SideItem{Key: widget.Key(it.key), Title: it.title, Icon: it.icon, Heading: it.heading, Group: mpGroup(it.key)}
	if it.ink != nil {
		s.Ink = *it.ink
	}
	switch {
	case it.heading:
		s.Plus = map[string]string{mpAddTunnel: "Add a tunnel", mpAddSOCKS: "Add a SOCKS proxy"}[it.plus]
		return s, nil
	case it.key == mpMachine:
		// The machine heads its pane: bigger, bold, with who and where
		// it is under its name.
		s.Head, s.Sub = true, mp.headSub()
	}
	if t := it.tunnel; t != nil {
		// Its icon says how it is: green while it forwards, red once it
		// stopped, faint while it is only saved.
		switch {
		case t.live():
			s.Ink = widget.ToastSuccessInk
		case t.open != nil:
			s.Ink = widget.DialogDangerInk
		default:
			s.Faint = true
		}
		s.Trail = mp.graph(it.key, *t)
	}
	if it.key == mpLog {
		s.BadgeInk = widget.DialogDangerInk
		if n := unseenBad(mp.st.Logs[mp.machine], mp.w.logSeen[mp.machine]); n > 0 {
			s.Badge = words.ManyOf(n, "problem", "problems")
		}
	}
	var acts []func(*gunim.UI) gunim.Intent
	add := func(b widget.SideButton, act func(*gunim.UI) gunim.Intent) {
		s.Buttons = append(s.Buttons, b)
		acts = append(acts, act)
	}
	bin := func(tip string) {
		add(widget.SideButton{Icon: icon.Trash2, Tooltip: tip}, func(u *gunim.UI) gunim.Intent { mp.binClicked(it, u); return nil })
	}
	// eye hides or shows the thing kakel found with id, hidden or not.
	eye := func(id string, hidden bool) {
		b := widget.SideButton{Icon: icon.Eye, Tooltip: "Hide it everywhere"}
		if hidden {
			b.Icon, b.Tooltip = icon.EyeOff, "Hidden: show it again"
			s.Faint = true
		}
		add(b, func(*gunim.UI) gunim.Intent { return app.HideFound{HostID: string(mp.machine), ID: id, Show: hidden} })
	}
	if it.saved != nil {
		bin("Take it off the list")
	}
	if key, ok := strings.CutPrefix(it.key, mpFolder); ok {
		f := it.folder
		// The star: where its files open, which a hidden one cannot be.
		star := widget.SideButton{Icon: icon.Star, Ink: look.Faint, Tooltip: "Make it where Files opens", Disabled: f.hidden()}
		if f.hidden() {
			star.Tooltip = "Hidden: show it first to make it the default"
		}
		if mpFolder+mp.w.defaults[mp.machine].FilesKey == it.key {
			star.Ink, star.Tooltip = widget.Accent, "Files opens here"
		}
		add(star, func(*gunim.UI) gunim.Intent { return app.SetDefaultFiles{Machine: mp.machine, Key: key} })
		switch {
		case f.fav != nil:
			bin("Take it off the favourites")
		case f.found():
			eye(f.place.FoundID, f.hidden())
		default:
			bin("Remove the location")
		}
	}
	if strings.HasPrefix(it.key, mpProfile) {
		p := it.profile
		star := widget.SideButton{Icon: icon.Star, Ink: look.Faint, Tooltip: "Make it the one new terminals open", Disabled: p.edit.Hidden}
		if p.edit.Hidden {
			star.Tooltip = "Hidden: show it first to make it the default"
		}
		if p.def {
			star.Ink, star.Tooltip = widget.Accent, "New terminals open it"
		}
		add(star, func(*gunim.UI) gunim.Intent { return app.SetDefaultProfile{Machine: mp.machine, ID: p.id} })
		switch {
		case p.found:
			eye(p.id, p.edit.Hidden)
		case p.own != nil:
			bin("Delete it")
		}
	}
	return s, acts
}

// binClicked asks before taking row it away: a profile made here, a
// favourite, a location, or something kept.
func (mp *machinePane) binClicked(it mpItem, u *gunim.UI) {
	if p := it.profile.own; p != nil {
		mp.confirmDelete(*p, u)
	}
	if f := it.folder.fav; f != nil {
		mp.confirmUnsave(*f, false, u)
	}
	if l := it.folder.location(); l != nil {
		mp.confirmUnsave(*l, true, u)
	}
	if s := it.saved; s != nil {
		mp.confirmForget(*s, u)
	}
}

// graph is the graph of tunnel t's traffic at the end of its row, key,
// sliding while it forwards.
func (mp *machinePane) graph(key string, t mpTunnelOf) *widget.LiveGraph {
	g := mp.graphs[key]
	if g == nil {
		g = &mpGraph{graph: widget.NewLiveGraph(500*time.Millisecond, 30)}
		g.graph.Compact, g.graph.Width, g.graph.Ink = true, 30, widget.ToastSuccessInk
		g.graph.Sample = func() float64 {
			if g.rated == nil {
				return 0
			}
			g.rate.Sample(g.rated, time.Now())
			past := g.rate.Past()
			if len(past) == 0 {
				return 0
			}
			return float64(past[len(past)-1])
		}
		mp.graphs[key] = g
	}
	if m := meterOf(t); m != g.rated {
		// Another tunnel's traffic counts from nothing.
		g.rate, g.rated = meter.Rate{}, m
	}
	g.graph.SetRunning(t.live() && g.rated != nil)
	return g.graph
}
