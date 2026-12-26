package phoneconn

import "github.com/marrasen/kakel/serve"

// The terminal the phone has open on a computer is found again after the
// connection to it ended, and after kakel there started again
// (review/phone-kakel-plan.md, "The phone's own window"). In the same run of
// kakel it has the same ID. In a new one, under kakel -serve, the shells were
// held and the panes made anew: it is the one in the same phone's window
// with the same title.

// keptTerm is the terminal the phone has open on a computer.
type keptTerm struct {
	// run is the run of kakel it was opened in (serve.Window.Run), and id
	// its ID there.
	run, id string
	// phone is the phone whose window it is in, "" for another window, and
	// host and label are the machine it is on and its title.
	phone, host, label string
}

// Keep says the page has the terminal o open on the computer id, to find it
// again with Kept after the connection ends.
func (c *Conns) Keep(id string, o serve.Open) {
	c.mu.Lock()
	defer c.mu.Unlock()
	m := c.comps[id]
	if m == nil {
		return
	}
	run := ""
	if m.w != nil {
		run = m.w.Run()
	}
	m.kept = &keptTerm{run: run, id: o.ID, phone: o.Phone, host: o.Host, label: o.Label}
}

// Forget says the page no longer has a terminal open on the computer id.
func (c *Conns) Forget(id string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if m := c.comps[id]; m != nil {
		m.kept = nil
	}
}

// Kept is the terminal the page said it has open on the computer id, as
// the computer has it now, and false while the computer isn't connected,
// or has no such terminal. Once found, it is the one kept.
func (c *Conns) Kept(id string) (serve.Open, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	m := c.comps[id]
	if m == nil || m.kept == nil || m.w == nil {
		return serve.Open{}, false
	}
	o, ok := m.kept.in(m.w.Run(), m.w.Opens())
	if ok {
		m.kept = &keptTerm{run: m.w.Run(), id: o.ID, phone: o.Phone, host: o.Host, label: o.Label}
	}
	return o, ok
}

// in is k among opens, of the run run: by its ID in the same run, and else
// by window and title. Where several have the title, none is taken: the
// page would guess.
func (k *keptTerm) in(run string, opens []serve.Open) (serve.Open, bool) {
	if run != "" && run == k.run {
		for _, o := range opens {
			if o.ID == k.id {
				return o, true
			}
		}
		return serve.Open{}, false
	}
	var found []serve.Open
	for _, o := range opens {
		if o.Phone == k.phone && o.Host == k.host && o.Label == k.label && !o.Window {
			found = append(found, o)
		}
	}
	if len(found) != 1 {
		return serve.Open{}, false
	}
	return found[0], true
}
