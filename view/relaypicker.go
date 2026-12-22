package view

import (
	"strconv"
	"strings"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/widget"

	"github.com/marrasen/kakel/app"
	"github.com/marrasen/kakel/machines"
	"github.com/marrasen/kakel/relay"
	"github.com/marrasen/kakel/words"
)

// unreadableRelay stands for a relay on the list whose URL cannot be
// read, wherever a relay is named.
const unreadableRelay = "Unreadable relay URL"

// relayPicker is a relay field: a drop-down of the relays on the list,
// by their machines and not their secrets, and last "Add a relay…",
// which opens a field under it to paste a new relay's URL into.
//
// It is gunim's Dropdown, Fold and TextField put together, so the list
// glides open and the field folds in and out as they always do.
type relayPicker struct {
	list *widget.Dropdown
	// relays are the list's items but the last, in the same order.
	relays []app.RelayChoice
	// url is the new relay's URL, and adding the fold it is in, open
	// while "Add a relay…" is picked.
	url    *widget.TextField
	adding *widget.Fold
	node   gunim.Node
	// used and usedVia are the relay the dialog's use last went
	// through, by id, and its Through for it: each use of a relay keeps
	// its own.
	used    string
	usedVia machines.ID
	// OnChange runs as the user picks another relay, or "Add a relay…".
	OnChange func(u *gunim.UI)
	// inNetwork says this kakel has a network, and so a hub, which
	// check says can't stand in for a relay while the list is empty.
	inNetwork bool
}

// newRelayPicker offers relays, with the one with the id picked chosen,
// or else the default, or else the first. With none on the list, "Add a
// relay…" is chosen and its field open. via is the use's Through for
// the relay picked.
//
// beside goes after the new relay's field, on its line, as a Save
// button does where a pick is kept at once.
func newRelayPicker(relays []app.RelayChoice, picked string, via machines.ID, beside ...gunim.Node) *relayPicker {
	p := &relayPicker{url: widget.NewTextField()}
	p.url.Placeholder = relayFormat
	p.list = widget.NewDropdown(nil)
	p.list.Label = "Relay"
	var field gunim.Node = p.url
	if len(beside) > 0 {
		row := widget.Row(append([]gunim.Node{p.url}, beside...)...).Grow(p.url, 1)
		row.Cross, row.Gap = widget.CrossCenter, settingsButtons
		field = row
	}
	p.adding = widget.NewFold(under(field, linkUnder), false)
	p.set(relays, picked, via, nil)
	p.list.OnChange = func(_ int, u *gunim.UI) gunim.Intent {
		p.adding.SetOpen(p.isAdding(), u)
		if p.isAdding() {
			u.Focus(p.url)
		}
		if p.OnChange != nil {
			p.OnChange(u)
		}
		return nil
	}
	p.node = folded(p.list, p.adding)
	return p
}

// set offers relays, with the one with the id picked chosen, or else
// the default, or else the first. With none on the list, "Add a relay…"
// is chosen and its field open. via is the use's Through for the relay
// picked.
func (p *relayPicker) set(relays []app.RelayChoice, picked string, via machines.ID, u *gunim.UI) {
	p.relays, p.used, p.usedVia = relays, picked, via
	items := make([]widget.MenuItem, 0, len(relays)+1)
	seen := map[string]int{}
	for _, r := range relays {
		label := r.Host
		if label == "" {
			label = unreadableRelay
		}
		// The same machine twice is told apart by a number, as the
		// secret that tells them apart is not shown.
		seen[label]++
		if n := seen[label]; n > 1 {
			label += " (" + strconv.Itoa(n) + ")"
		}
		items = append(items, widget.MenuItem{Label: label})
	}
	items = append(items, widget.MenuItem{Label: "Add a relay…", Break: len(relays) > 0})
	p.list.SetItems(items)
	at := -1
	for i, r := range relays {
		if r.ID == picked && picked != "" {
			at = i
		}
	}
	for i, r := range relays {
		if at < 0 && r.Default {
			at = i
		}
	}
	if at < 0 && len(relays) > 0 {
		at = 0
	}
	if at < 0 {
		at = len(relays)
	}
	p.list.SetSelected(at, u)
	p.adding.SetOpen(p.isAdding(), u)
}

// isAdding says "Add a relay…" is picked.
func (p *relayPicker) isAdding() bool { return p.list.Selected() >= len(p.relays) }

// chosen is the relay on the list picked, and whether one is.
func (p *relayPicker) chosen() (app.RelayChoice, bool) {
	if p.isAdding() {
		return app.RelayChoice{}, false
	}
	return p.relays[p.list.Selected()], true
}

// known is the relay on the list picked, or else the one on the list
// with the URL typed for a new one, and whether there is one.
func (p *relayPicker) known() (app.RelayChoice, bool) {
	if r, ok := p.chosen(); ok {
		return r, true
	}
	u, err := relay.ParseURL(p.url.Text())
	if err != nil {
		return app.RelayChoice{}, false
	}
	for _, r := range p.relays {
		if have, err := relay.ParseURL(r.URL); err == nil && have.String() == u.String() {
			return r, true
		}
	}
	return app.RelayChoice{}, false
}

// pick is the relay picked, to be reached through via.
func (p *relayPicker) pick(via machines.ID) app.RelayPick {
	if r, ok := p.chosen(); ok {
		return app.RelayPick{ID: r.ID, Via: via}
	}
	return app.RelayPick{URL: strings.TrimSpace(p.url.Text()), Via: via}
}

// check says what is wrong with the relay picked, or "".
func (p *relayPicker) check() string {
	if r, ok := p.chosen(); ok {
		if r.Host == "" {
			return "That relay's URL cannot be read. Add it again."
		}
		return ""
	}
	if strings.TrimSpace(p.url.Text()) == "" {
		if p.inNetwork && len(p.relays) == 0 {
			return hubNoLink + " Paste the relay's URL, as kakel -relay printed it."
		}
		return "Paste the relay's URL, as kakel -relay printed it."
	}
	if _, err := relay.ParseURL(p.url.Text()); err != nil {
		return words.UpperFirst(err.Error()) + "."
	}
	return ""
}

// show picks the relay at url: the one on the list with that URL, or
// else "Add a relay…" with url in its field.
func (p *relayPicker) show(url relay.URL, u *gunim.UI) {
	for i, r := range p.relays {
		if have, err := relay.ParseURL(r.URL); err == nil && have.String() == url.String() {
			p.list.SetSelected(i, u)
			p.adding.SetOpen(false, u)
			return
		}
	}
	p.list.SetSelected(len(p.relays), u)
	p.url.SetText(url.String(), u)
	p.adding.SetOpen(true, u)
}

// setDisabled dims the relay field, or brings it back.
func (p *relayPicker) setDisabled(off bool) {
	p.list.Disabled, p.url.Disabled = off, off
}

// followVia sets via, the Through drop-down whose items are ids, to the
// Through for the relay picked, a relay on the list or one typed that is
// on it: the dialog's use's own Through when the use last went through
// that relay, or else the relay's default. A new relay keeps what via
// says. Each dialog calls it whenever the relay picked may have changed.
func (p *relayPicker) followVia(via *widget.Dropdown, ids []machines.ID, u *gunim.UI) {
	r, ok := p.known()
	if !ok {
		return
	}
	want := p.through(r)
	at := 0
	for i, id := range ids {
		if id == want {
			at = i
		}
	}
	if via.Selected() != at {
		via.SetSelected(at, u)
	}
}

// through is the Through offered for r: the use's own when the use last
// went through r, or else r's default.
func (p *relayPicker) through(r app.RelayChoice) machines.ID {
	if r.ID == p.used && p.used != "" {
		return p.usedVia
	}
	return r.Via
}

// relaysShown is relays, the id picked and the use's Through for it, as
// one string, to tell when any changed.
func relaysShown(relays []app.RelayChoice, picked string, via machines.ID) string {
	var b strings.Builder
	b.WriteString(picked + " " + string(via))
	for _, r := range relays {
		b.WriteString("|" + r.ID + " " + r.Host + " " + string(r.Via))
	}
	return b.String()
}

// typedLink is a link, relay and code, typed whole into the field to add a relay.
func (p *relayPicker) typedLink() (relay.Link, bool) {
	if _, ok := p.chosen(); ok {
		return relay.Link{}, false
	}
	l, err := relay.ParseLink(strings.TrimSpace(p.url.Text()))
	return l, err == nil
}
