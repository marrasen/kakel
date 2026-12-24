//go:build linux

package main

import (
	"maps"
	"slices"

	x11wire "golang.design/x/x11"
)

// A window manager of the lab's own, as small as a desktop's can be: it
// maps windows, lets them place and size themselves, raises and focuses a
// window clicked, maximizes, and moves and resizes a window whose title
// bar is dragged. kakel draws its own title bar and hands the WM moves,
// resizes and maximizing, as on a desktop. It ignores minimizing: a
// screen with no task bar couldn't bring the window back.
//
// As every desktop's does, it keeps a window that asks to stay on top
// (_NET_WM_STATE_ABOVE, as kakel's question windows do) over the others,
// and a window over the one it belongs to (WM_TRANSIENT_FOR), whichever
// is raised after (#577). Without that, a click on a maximized window, or
// the window coming to the front, covered the questions it waits on, and
// it then took no clicks.

// atomWindow and atomTransientFor are the atoms X has from the start for
// the type WINDOW and the property WM_TRANSIENT_FOR.
const atomWindow, atomTransientFor = 33, 68

// desktopColour is the colour behind the windows, so their edges show.
const desktopColour = 0x3b5560

type wm struct {
	x     *xconn
	atoms map[string]uint32
	// saved are the places of maximized windows, to go back to.
	saved map[uint32][4]int
	// moving is the window being moved or resized, with how.
	moving uint32
	dir    int
	// guard is a window of the WM's own, above every window it manages.
	// It raises a window to just under the guard, as openbox does, never
	// to the top: a popup window, which the WM leaves alone, may be made
	// before the window it opens from is raised, and shown again later
	// without a raise of its own, and so stays above all of them.
	guard uint32
	// above are the windows that stay on top, and owner the window each
	// transient one belongs to.
	above        map[uint32]bool
	owner        map[uint32]uint32
	from         [4]int
	fromX, fromY int
}

// runWM manages display n until its X server ends.
func runWM(n int) error {
	x, err := dialX(n)
	if err != nil {
		return err
	}
	x.keepEvents = true
	w := &wm{x: x, atoms: map[string]uint32{}, saved: map[uint32][4]int{}, above: map[uint32]bool{}, owner: map[uint32]uint32{}}
	for _, a := range []string{"_NET_SUPPORTED", "_NET_SUPPORTING_WM_CHECK", "_NET_WM_NAME", "UTF8_STRING", "WINDOW",
		"_NET_WM_STATE", "_NET_WM_STATE_MAXIMIZED_VERT", "_NET_WM_STATE_MAXIMIZED_HORZ", "_NET_WM_STATE_FULLSCREEN",
		"_NET_WM_MOVERESIZE", "_NET_ACTIVE_WINDOW", "_NET_REQUEST_FRAME_EXTENTS", "_NET_FRAME_EXTENTS", "CARDINAL", "WM_STATE",
		"_NET_WM_STATE_ABOVE"} {
		if w.atoms[a], err = x.atom(a); err != nil {
			x.close()
			return err
		}
	}
	// The root's events, which makes this the window manager, and its colour.
	body := make([]byte, 12)
	le.PutUint32(body[0:], x.root)
	le.PutUint32(body[4:], 0x0002|0x0800) // BackPixel, EventMask
	le.PutUint32(body[8:], desktopColour)
	body = append(body, 0, 0, 0, 0)
	le.PutUint32(body[12:], 0x100000|0x080000) // SubstructureRedirect, SubstructureNotify
	if _, err := x.send(xreq(2, 0, body)); err != nil {
		x.close()
		return err
	}
	clear := make([]byte, 12)
	le.PutUint32(clear[0:], x.root)
	_, _ = x.send(xreq(61, 0, clear)) // ClearArea, all of it
	check := x.newID()
	_, _ = x.send(x11wire.CreateWindow(check, x.root))
	w.guard = check
	for _, win := range []uint32{x.root, check} {
		_, _ = x.send(x11wire.ChangeProperty(win, w.atoms["_NET_SUPPORTING_WM_CHECK"], w.atoms["WINDOW"], 32, x11wire.AtomList(check)))
	}
	_, _ = x.send(x11wire.ChangeProperty(check, w.atoms["_NET_WM_NAME"], w.atoms["UTF8_STRING"], 8, []byte("lab")))
	_, _ = x.send(x11wire.ChangeProperty(x.root, w.atoms["_NET_SUPPORTED"], x11wire.AtomATOM, 32, x11wire.AtomList(
		w.atoms["_NET_SUPPORTED"], w.atoms["_NET_SUPPORTING_WM_CHECK"], w.atoms["_NET_WM_STATE"], w.atoms["_NET_WM_STATE_MAXIMIZED_VERT"],
		w.atoms["_NET_WM_STATE_MAXIMIZED_HORZ"], w.atoms["_NET_WM_STATE_FULLSCREEN"], w.atoms["_NET_WM_MOVERESIZE"],
		w.atoms["_NET_ACTIVE_WINDOW"], w.atoms["_NET_REQUEST_FRAME_EXTENTS"], w.atoms["_NET_FRAME_EXTENTS"], w.atoms["_NET_WM_STATE_ABOVE"])))
	if err := x.sync(); err != nil {
		x.close()
		return err
	}
	defer x.close()
	for {
		p, err := x.event()
		if err != nil {
			return err
		}
		w.handle(p.Raw)
	}
}

// event is the next event, those read while waiting for a reply first.
func (x *xconn) event() (x11wire.Packet, error) {
	if len(x.events) > 0 {
		p := x.events[0]
		x.events = x.events[1:]
		return p, nil
	}
	for {
		p, err := x11wire.ReadPacket(x.r)
		if err != nil || p.IsEvent() {
			return p, err
		}
	}
}

func (w *wm) handle(e []byte) {
	x := w.x
	switch e[0] & 0x7f {
	case 20: // MapRequest
		win := le.Uint32(e[8:])
		_, _ = x.send(x11wire.ChangeProperty(win, w.atoms["WM_STATE"], w.atoms["WM_STATE"], 32, x11wire.AtomList(1, 0)))
		_, _ = x.send(x11wire.ChangeProperty(win, w.atoms["_NET_FRAME_EXTENTS"], w.atoms["CARDINAL"], 32, x11wire.AtomList(0, 0, 0, 0)))
		grab := make([]byte, 20)
		le.PutUint32(grab[0:], win)
		le.PutUint16(grab[4:], 0x0004) // ButtonPress
		grab[6], grab[7] = 0, 1        // pointer synchronous, keyboard asynchronous
		le.PutUint16(grab[16:], 0)     // any button
		le.PutUint16(grab[18:], 0x8000)
		_, _ = x.send(xreq(28, 1, grab)) // GrabButton, with owner events
		// What it asked for before it showed: to stay on top, and whose it is
		if owner := w.property(win, atomTransientFor, atomWindow); len(owner) > 0 && owner[0] != 0 {
			w.owner[win] = owner[0]
		}
		if slices.Contains(w.property(win, w.atoms["_NET_WM_STATE"], x11wire.AtomATOM), w.atoms["_NET_WM_STATE_ABOVE"]) {
			w.above[win] = true
		}
		_, _ = x.send(xreq(8, 0, le.AppendUint32(nil, win)))
		w.raise(win)
	case 23: // ConfigureRequest
		win := le.Uint32(e[8:])
		mask := le.Uint16(e[26:])
		var vals []byte
		for i, at := range []int{16, 18, 20, 22, 24} {
			if mask&(1<<i) != 0 {
				vals = le.AppendUint32(vals, uint32(int32(int16(le.Uint16(e[at:])))))
			}
		}
		if mask&0x20 != 0 {
			vals = le.AppendUint32(vals, le.Uint32(e[12:]))
		}
		if mask&0x40 != 0 {
			vals = le.AppendUint32(vals, uint32(e[1]))
		}
		w.configure(win, mask&0x7f, vals)
		if mask&0x40 != 0 {
			// Restacked by itself: what stays over it goes back over it
			w.keepOver(win)
		}
	case 17: // DestroyNotify
		win := le.Uint32(e[8:])
		delete(w.above, win)
		delete(w.owner, win)
		delete(w.saved, win)
	case 33: // ClientMessage
		win, typ := le.Uint32(e[4:]), le.Uint32(e[8:])
		d := func(i int) uint32 { return le.Uint32(e[12+4*i:]) }
		switch typ {
		case w.atoms["_NET_WM_STATE"]:
			if d(1) == w.atoms["_NET_WM_STATE_ABOVE"] || d(2) == w.atoms["_NET_WM_STATE_ABOVE"] {
				w.above[win] = d(0) == 1 || d(0) == 2 && !w.above[win]
				w.setState(win)
				w.raise(win)
			}
			for _, prop := range []uint32{d(1), d(2)} {
				if prop == w.atoms["_NET_WM_STATE_MAXIMIZED_VERT"] || prop == w.atoms["_NET_WM_STATE_MAXIMIZED_HORZ"] || prop == w.atoms["_NET_WM_STATE_FULLSCREEN"] {
					_, was := w.saved[win]
					w.maximize(win, d(0) == 1 || d(0) == 2 && !was)
					break
				}
			}
		case w.atoms["_NET_ACTIVE_WINDOW"]:
			w.raise(win)
		case w.atoms["_NET_REQUEST_FRAME_EXTENTS"]:
			_, _ = x.send(x11wire.ChangeProperty(win, w.atoms["_NET_FRAME_EXTENTS"], w.atoms["CARDINAL"], 32, x11wire.AtomList(0, 0, 0, 0)))
		case w.atoms["_NET_WM_MOVERESIZE"]:
			w.startMove(win, int(int32(d(0))), int(int32(d(1))), int(d(2)))
		}
	case 4: // ButtonPress, through the grab on a window
		win := le.Uint32(e[12:])
		w.raise(win)
		allow := make([]byte, 4)
		le.PutUint32(allow, le.Uint32(e[4:]))
		_, _ = x.send(xreq(35, 2, allow)) // AllowEvents, ReplayPointer
	case 6: // MotionNotify, while moving
		if w.moving != 0 {
			w.moveTo(int(int16(le.Uint16(e[20:]))), int(int16(le.Uint16(e[22:]))))
		}
	case 5: // ButtonRelease, which ends a move
		if w.moving != 0 {
			w.moving = 0
			_, _ = x.send(xreq(27, 0, le.AppendUint32(nil, 0))) // UngrabPointer
		}
	}
}

// configure sends a ConfigureWindow.
func (w *wm) configure(win uint32, mask uint16, vals []byte) {
	body := le.AppendUint32(nil, win)
	body = le.AppendUint16(body, mask)
	body = append(body, 0, 0)
	_, _ = w.x.send(xreq(12, 0, append(body, vals...)))
}

// raise puts win over the other managed windows, under the guard, and
// gives it the keyboard. What stays over it goes back over it.
func (w *wm) raise(win uint32) {
	w.toTop(win)
	w.keepOver(win)
	focus := le.AppendUint32(nil, win)
	focus = le.AppendUint32(focus, 0)
	_, _ = w.x.send(xreq(42, 1, focus)) // SetInputFocus, back to PointerRoot
}

// toTop puts win over the other managed windows, under the guard.
func (w *wm) toTop(win uint32) {
	w.configure(win, 0x20|0x40, le.AppendUint32(le.AppendUint32(nil, w.guard), 1)) // sibling the guard, stack mode Below
}

// keepOver puts back over win, just raised, the windows that belong to it,
// and then every window that stays on top, each with the windows that
// belong to it over it.
func (w *wm) keepOver(win uint32) {
	w.ownedOver(win, 0)
	if w.above[win] {
		return
	}
	for _, a := range slices.Sorted(maps.Keys(w.above)) {
		w.toTop(a)
		w.ownedOver(a, 0)
	}
}

// ownedOver raises the windows that belong to win over it, and theirs over
// them, depth deep so far.
func (w *wm) ownedOver(win uint32, depth int) {
	if depth > 8 {
		return
	}
	for _, t := range slices.Sorted(maps.Keys(w.owner)) {
		if w.owner[t] == win && t != win {
			w.toTop(t)
			w.ownedOver(t, depth+1)
		}
	}
}

// property is win's property prop of type typ, as 32-bit values, nil for
// none.
func (w *wm) property(win, prop, typ uint32) []uint32 {
	r, err := w.x.reply(x11wire.GetProperty(false, win, prop, typ, 0, 64))
	if err != nil || len(r) < 32 || r[1] != 32 {
		return nil
	}
	n := int(le.Uint32(r[16:]))
	var out []uint32
	for i := range n {
		if 32+4*i+4 > len(r) {
			break
		}
		out = append(out, le.Uint32(r[32+4*i:]))
	}
	return out
}

// setState writes win's _NET_WM_STATE as the WM has it.
func (w *wm) setState(win uint32) {
	var states []uint32
	if _, maxed := w.saved[win]; maxed {
		states = append(states, w.atoms["_NET_WM_STATE_MAXIMIZED_VERT"], w.atoms["_NET_WM_STATE_MAXIMIZED_HORZ"])
	}
	if w.above[win] {
		states = append(states, w.atoms["_NET_WM_STATE_ABOVE"])
	}
	_, _ = w.x.send(x11wire.ChangeProperty(win, w.atoms["_NET_WM_STATE"], x11wire.AtomATOM, 32, x11wire.AtomList(states...)))
}

// geometry is where win is, and its size.
func (w *wm) geometry(win uint32) ([4]int, bool) {
	r, err := w.x.reply(xreq(14, 0, le.AppendUint32(nil, win)))
	if err != nil {
		return [4]int{}, false
	}
	return [4]int{int(int16(le.Uint16(r[12:]))), int(int16(le.Uint16(r[14:]))), int(le.Uint16(r[16:])), int(le.Uint16(r[18:]))}, true
}

func geom(g [4]int) []byte {
	var vals []byte
	for _, v := range g {
		vals = le.AppendUint32(vals, uint32(int32(v)))
	}
	return vals
}

// maximize fills the screen with win, or puts it back where it was.
func (w *wm) maximize(win uint32, on bool) {
	if on {
		if _, was := w.saved[win]; !was {
			g, ok := w.geometry(win)
			if !ok {
				return
			}
			w.saved[win] = g
		}
		w.configure(win, 0x0f, geom([4]int{0, 0, w.x.width, w.x.height}))
		w.setState(win)
		return
	}
	if g, was := w.saved[win]; was {
		delete(w.saved, win)
		w.configure(win, 0x0f, geom(g))
	}
	w.setState(win)
}

// startMove moves or resizes win, way dir as _NET_WM_MOVERESIZE says,
// while button 1 is down.
func (w *wm) startMove(win uint32, px, py, dir int) {
	if dir > 8 {
		w.moving = 0
		return
	}
	if _, was := w.saved[win]; was {
		w.maximize(win, false)
	}
	g, ok := w.geometry(win)
	if !ok {
		return
	}
	grab := le.AppendUint32(nil, w.x.root)
	grab = le.AppendUint16(grab, 0x0008|0x0040) // ButtonRelease, PointerMotion
	grab = append(grab, 1, 1)                   // asynchronous both
	grab = le.AppendUint32(grab, 0)             // confined nowhere
	grab = le.AppendUint32(grab, 0)             // the cursor as it is
	grab = le.AppendUint32(grab, 0)             // now
	if _, err := w.x.reply(xreq(26, 0, grab)); err != nil {
		return
	}
	w.moving, w.dir, w.from, w.fromX, w.fromY = win, dir, g, px, py
}

// moveTo follows the pointer at px, py.
func (w *wm) moveTo(px, py int) {
	dx, dy := px-w.fromX, py-w.fromY
	g := w.from
	switch w.dir {
	case 8:
		g[0], g[1] = g[0]+dx, g[1]+dy
	default:
		if w.dir == 0 || w.dir == 6 || w.dir == 7 {
			g[0], g[2] = g[0]+dx, g[2]-dx
		}
		if w.dir >= 2 && w.dir <= 4 {
			g[2] += dx
		}
		if w.dir <= 2 {
			g[1], g[3] = g[1]+dy, g[3]-dy
		}
		if w.dir >= 4 && w.dir <= 6 {
			g[3] += dy
		}
		g[2], g[3] = max(g[2], 320), max(g[3], 240)
	}
	w.configure(w.moving, 0x0f, geom(g))
}
