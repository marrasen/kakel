//go:build linux

package main

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	x11wire "golang.design/x/x11"
)

// A small X client of the lab's own, for what a tester does at a
// machine's screen: look at it, move the mouse, click, type, and use the
// clipboard. Input goes in through XTEST, as a real mouse and keyboard's
// would: kakel can't tell it from a person's.

var le = binary.LittleEndian

// xconn is a connection to a machine's X server.
type xconn struct {
	c              net.Conn
	r              *bufio.Reader
	seq            uint16
	root           uint32
	width, height  int
	idBase, idMask uint32
	lastID         uint32
	minKey, maxKey byte
	xtest          byte
	// keysyms are the keysyms of each keycode, from minKey, perKey each.
	keysyms []uint32
	perKey  int
	// spare is the keycode a keysym nobody has is put on.
	spare byte
	// keepEvents keeps the events read while waiting for a reply, in
	// events, for a connection that reads them after.
	keepEvents bool
	events     []x11wire.Packet
}

// dialX connects to the X server of display number n, which takes anyone
// who can reach its socket: the socket is the lab's own.
func dialX(n int) (*xconn, error) {
	c, err := net.DialTimeout("unix", "/tmp/.X11-unix/X"+strconv.Itoa(n), 5*time.Second)
	if err != nil {
		return nil, err
	}
	x := &xconn{c: c, r: bufio.NewReaderSize(c, 1<<16)}
	_ = c.SetDeadline(time.Now().Add(10 * time.Second))
	if _, err := c.Write(x11wire.SetupRequest("", nil)); err != nil {
		_ = c.Close()
		return nil, err
	}
	h := make([]byte, 8)
	if _, err := io.ReadFull(x.r, h); err != nil {
		_ = c.Close()
		return nil, err
	}
	add := make([]byte, int(le.Uint16(h[6:]))*4)
	if _, err := io.ReadFull(x.r, add); err != nil {
		_ = c.Close()
		return nil, err
	}
	if h[0] != 1 {
		_ = c.Close()
		return nil, fmt.Errorf("the X server refused the lab: %s", strings.TrimSpace(string(add)))
	}
	x.idBase, x.idMask = le.Uint32(add[4:]), le.Uint32(add[8:])
	x.minKey, x.maxKey = add[26], add[27]
	screen := 32 + (int(le.Uint16(add[16:]))+3)&^3 + 8*int(add[21])
	x.root = le.Uint32(add[screen:])
	x.width, x.height = int(le.Uint16(add[screen+20:])), int(le.Uint16(add[screen+22:]))
	_ = c.SetDeadline(time.Time{})
	return x, nil
}

func (x *xconn) close() { _ = x.c.Close() }

func (x *xconn) newID() uint32 {
	x.lastID++
	return x.idBase | (x.lastID & x.idMask)
}

// send writes a request, and returns its sequence number.
func (x *xconn) send(req []byte) (uint16, error) {
	_ = x.c.SetWriteDeadline(time.Now().Add(10 * time.Second))
	if _, err := x.c.Write(req); err != nil {
		return 0, err
	}
	x.seq++
	return x.seq, nil
}

// reply sends req and reads its reply, passing events by.
func (x *xconn) reply(req []byte) ([]byte, error) {
	seq, err := x.send(req)
	if err != nil {
		return nil, err
	}
	_ = x.c.SetReadDeadline(time.Now().Add(20 * time.Second))
	defer func() { _ = x.c.SetReadDeadline(time.Time{}) }()
	for {
		p, err := x11wire.ReadPacket(x.r)
		if err != nil {
			return nil, err
		}
		if p.IsEvent() {
			if x.keepEvents {
				x.events = append(x.events, p)
			}
			continue
		}
		if p.Sequence() != seq {
			continue
		}
		if p.IsError() {
			return nil, fmt.Errorf("X error %d", p.ErrorCode())
		}
		return p.Raw, nil
	}
}

// sync waits until the server has done all that was sent.
func (x *xconn) sync() error {
	_, err := x.reply(x11wire.GetInputFocus())
	return err
}

// xreq makes a request with opcode, data byte, and body after the
// 4-byte header.
func xreq(opcode, data byte, body []byte) []byte {
	b := make([]byte, 4+(len(body)+3)&^3)
	b[0], b[1] = opcode, data
	le.PutUint16(b[2:], uint16(len(b)/4))
	copy(b[4:], body)
	return b
}

// shot writes the screen to w as a PNG.
func (x *xconn) shot(w io.Writer) error {
	img := image.NewRGBA(image.Rect(0, 0, x.width, x.height))
	// In strips, so one reply stays well under what a request may ask.
	const strip = 100
	for y := 0; y < x.height; y += strip {
		h := min(strip, x.height-y)
		body := make([]byte, 16)
		le.PutUint32(body[0:], x.root)
		le.PutUint16(body[6:], uint16(y))
		le.PutUint16(body[8:], uint16(x.width))
		le.PutUint16(body[10:], uint16(h))
		le.PutUint32(body[12:], 0xffffffff)
		r, err := x.reply(xreq(73, 2, body)) // GetImage, ZPixmap
		if err != nil {
			return fmt.Errorf("the screen's picture: %w", err)
		}
		px := r[32:]
		if len(px) < x.width*h*4 {
			return fmt.Errorf("the screen's picture: %d bytes for %dx%d, at depth %d", len(px), x.width, h, r[1])
		}
		for i := 0; i < x.width*h; i++ {
			o := (y*x.width + i) * 4
			img.Pix[o], img.Pix[o+1], img.Pix[o+2], img.Pix[o+3] = px[i*4+2], px[i*4+1], px[i*4], 0xff
		}
	}
	return png.Encode(w, img)
}

// startTest finds XTEST and the keyboard's map.
func (x *xconn) startTest() error {
	if x.xtest != 0 {
		return nil
	}
	name := "XTEST"
	body := make([]byte, 4+len(name))
	le.PutUint16(body[0:], uint16(len(name)))
	copy(body[4:], name)
	r, err := x.reply(xreq(98, 0, body)) // QueryExtension
	if err != nil {
		return err
	}
	if r[8] == 0 {
		return errors.New("the X server has no XTEST")
	}
	x.xtest = r[9]
	return x.readKeys()
}

// readKeys reads the keyboard's map.
func (x *xconn) readKeys() error {
	n := int(x.maxKey) - int(x.minKey) + 1
	r, err := x.reply(xreq(101, 0, []byte{x.minKey, byte(n)})) // GetKeyboardMapping
	if err != nil {
		return err
	}
	x.perKey = int(r[1])
	x.keysyms = make([]uint32, n*x.perKey)
	for i := range x.keysyms {
		x.keysyms[i] = le.Uint32(r[32+4*i:])
	}
	x.spare = 0
	for k := n - 1; k > 8 && x.spare == 0; k-- {
		empty := true
		for j := range x.perKey {
			empty = empty && x.keysyms[k*x.perKey+j] == 0
		}
		if empty {
			x.spare = x.minKey + byte(k)
		}
	}
	return nil
}

// fake sends one XTEST event: 2 key press, 3 key release, 4 button press,
// 5 button release, 6 motion to px, py.
func (x *xconn) fake(typ, detail byte, px, py int) error {
	body := make([]byte, 32)
	body[0], body[1] = typ, detail
	if typ == 6 {
		le.PutUint32(body[8:], x.root)
		le.PutUint16(body[20:], uint16(px))
		le.PutUint16(body[22:], uint16(py))
	}
	_, err := x.send(xreq(x.xtest, 2, body)) // FakeInput
	return err
}

func (x *xconn) inside(px, py int) error {
	if px < 0 || py < 0 || px >= x.width || py >= x.height {
		return fmt.Errorf("%d,%d is off the screen, which is %dx%d", px, py, x.width, x.height)
	}
	return nil
}

// click moves to px, py and clicks button n times.
func (x *xconn) click(px, py int, button byte, n int) error {
	if err := x.inside(px, py); err != nil {
		return err
	}
	if err := x.fake(6, 0, px, py); err != nil {
		return err
	}
	if err := x.sync(); err != nil {
		return err
	}
	time.Sleep(30 * time.Millisecond)
	for i := range n {
		if i > 0 {
			time.Sleep(90 * time.Millisecond)
		}
		if err := x.fake(4, button, 0, 0); err != nil {
			return err
		}
		if err := x.sync(); err != nil {
			return err
		}
		time.Sleep(40 * time.Millisecond)
		if err := x.fake(5, button, 0, 0); err != nil {
			return err
		}
		if err := x.sync(); err != nil {
			return err
		}
	}
	return nil
}

// move moves the mouse to px, py, as to hover there.
func (x *xconn) move(px, py int) error {
	if err := x.inside(px, py); err != nil {
		return err
	}
	if err := x.fake(6, 0, px, py); err != nil {
		return err
	}
	return x.sync()
}

// drag holds button 1 from one point to another, in steps, as a hand does.
func (x *xconn) drag(x1, y1, x2, y2 int) error {
	if err := x.inside(x1, y1); err != nil {
		return err
	}
	if err := x.inside(x2, y2); err != nil {
		return err
	}
	if err := x.move(x1, y1); err != nil {
		return err
	}
	if err := x.fake(4, 1, 0, 0); err != nil {
		return err
	}
	const steps = 20
	for i := 1; i <= steps; i++ {
		time.Sleep(15 * time.Millisecond)
		if err := x.fake(6, 0, x1+(x2-x1)*i/steps, y1+(y2-y1)*i/steps); err != nil {
			return err
		}
		if err := x.sync(); err != nil {
			return err
		}
	}
	time.Sleep(50 * time.Millisecond)
	if err := x.fake(5, 1, 0, 0); err != nil {
		return err
	}
	return x.sync()
}

// scroll turns the wheel at px, py: up, down, left or right, n notches.
func (x *xconn) scroll(px, py int, way string, n int) error {
	b := map[string]byte{"up": 4, "down": 5, "left": 6, "right": 7}[way]
	if b == 0 {
		return fmt.Errorf("scroll up, down, left or right, not %q", way)
	}
	if err := x.move(px, py); err != nil {
		return err
	}
	for range n {
		if err := x.fake(4, b, 0, 0); err != nil {
			return err
		}
		if err := x.fake(5, b, 0, 0); err != nil {
			return err
		}
		if err := x.sync(); err != nil {
			return err
		}
		time.Sleep(30 * time.Millisecond)
	}
	return nil
}

// keycode is the key that gives keysym, and whether Shift is needed for
// it. A keysym no key gives is put on a spare key.
func (x *xconn) keycode(keysym uint32) (byte, bool, error) {
	for k := 0; k < len(x.keysyms)/x.perKey; k++ {
		for j := 0; j < min(2, x.perKey); j++ {
			if x.keysyms[k*x.perKey+j] == keysym {
				return x.minKey + byte(k), j == 1, nil
			}
		}
	}
	if x.spare == 0 {
		return 0, false, fmt.Errorf("no key gives keysym %#x, and no key is free for it", keysym)
	}
	syms := make([]byte, 4*x.perKey)
	for j := range min(2, x.perKey) {
		le.PutUint32(syms[4*j:], keysym)
	}
	body := append([]byte{x.spare, byte(x.perKey), 0, 0}, syms...)
	if _, err := x.send(xreq(100, 1, body)); err != nil { // ChangeKeyboardMapping
		return 0, false, err
	}
	if err := x.sync(); err != nil {
		return 0, false, err
	}
	k := int(x.spare - x.minKey)
	for j := range x.perKey {
		x.keysyms[k*x.perKey+j] = 0
	}
	for j := range min(2, x.perKey) {
		x.keysyms[k*x.perKey+j] = keysym
	}
	// Programs read the new map once they hear of it.
	time.Sleep(150 * time.Millisecond)
	return x.spare, false, nil
}

const (
	shiftL   = 0xffe1
	controlL = 0xffe3
	altL     = 0xffe9
	superL   = 0xffeb
)

// press presses the keys of keysyms down in order, and lets them go in
// the other order.
func (x *xconn) press(keysyms ...uint32) error {
	var down []byte
	for _, ks := range keysyms {
		code, shift, err := x.keycode(ks)
		if err != nil {
			return err
		}
		if shift {
			s, _, err := x.keycode(shiftL)
			if err != nil {
				return err
			}
			down = append(down, s)
		}
		down = append(down, code)
	}
	for _, k := range down {
		if err := x.fake(2, k, 0, 0); err != nil {
			return err
		}
	}
	if err := x.sync(); err != nil {
		return err
	}
	time.Sleep(15 * time.Millisecond)
	for i := len(down) - 1; i >= 0; i-- {
		if err := x.fake(3, down[i], 0, 0); err != nil {
			return err
		}
	}
	if err := x.sync(); err != nil {
		return err
	}
	time.Sleep(15 * time.Millisecond)
	return nil
}

// typeText types text a key at a time.
func (x *xconn) typeText(text string) error {
	for _, r := range text {
		if err := x.press(runeKeysym(r)); err != nil {
			return err
		}
	}
	return nil
}

// runeKeysym is the keysym that types r.
func runeKeysym(r rune) uint32 {
	switch r {
	case '\n', '\r':
		return 0xff0d
	case '\t':
		return 0xff09
	}
	if r >= 0x20 && r <= 0x7e || r >= 0xa0 && r <= 0xff {
		return uint32(r)
	}
	return 0x01000000 | uint32(r)
}

// keyNames are the keys a chord may name, besides one character.
var keyNames = map[string]uint32{
	"return": 0xff0d, "enter": 0xff0d, "tab": 0xff09, "escape": 0xff1b, "esc": 0xff1b,
	"backspace": 0xff08, "delete": 0xffff, "del": 0xffff, "insert": 0xff63,
	"home": 0xff50, "left": 0xff51, "up": 0xff52, "right": 0xff53, "down": 0xff54,
	"pageup": 0xff55, "page_up": 0xff55, "pagedown": 0xff56, "page_down": 0xff56, "end": 0xff57,
	"space": 0x20, "menu": 0xff67,
	"ctrl": controlL, "control": controlL, "shift": shiftL, "alt": altL, "super": superL, "win": superL,
}

// chord reads a chord, as ctrl+shift+v, Return or F5, into keysyms.
func chord(s string) ([]uint32, error) {
	var out []uint32
	for part := range strings.SplitSeq(s, "+") {
		if part == "" {
			// "ctrl++" is Ctrl with plus
			part = "+"
		}
		if ks, ok := keyNames[strings.ToLower(part)]; ok {
			out = append(out, ks)
			continue
		}
		if n, err := strconv.Atoi(strings.TrimPrefix(strings.ToLower(part), "f")); err == nil && strings.HasPrefix(strings.ToLower(part), "f") && n >= 1 && n <= 24 {
			out = append(out, 0xffbe+uint32(n-1))
			continue
		}
		if utf8.RuneCountInString(part) == 1 {
			r, _ := utf8.DecodeRuneInString(part)
			out = append(out, runeKeysym(r))
			continue
		}
		return nil, fmt.Errorf("%q is no key the lab knows: give one character, or one of Return, Tab, Escape, BackSpace, Delete, Home, End, PageUp, PageDown, Left, Right, Up, Down, Space, F1 to F24, with ctrl+, shift+, alt+ or super+ before it", part)
	}
	return out, nil
}

// atom is the atom called name.
func (x *xconn) atom(name string) (uint32, error) {
	r, err := x.reply(x11wire.InternAtom(name, false))
	if err != nil {
		return 0, err
	}
	return le.Uint32(r[8:]), nil
}

// clipboard reads the CLIPBOARD selection as text.
func (x *xconn) clipboard() (string, error) {
	clip, err := x.atom("CLIPBOARD")
	if err != nil {
		return "", err
	}
	utf, err := x.atom("UTF8_STRING")
	if err != nil {
		return "", err
	}
	prop, err := x.atom("KAKEL_LAB_CLIP")
	if err != nil {
		return "", err
	}
	r, err := x.reply(x11wire.GetSelectionOwner(clip))
	if err != nil {
		return "", err
	}
	if le.Uint32(r[8:]) == 0 {
		return "", nil
	}
	win := x.newID()
	if _, err := x.send(x11wire.CreateWindow(win, x.root)); err != nil {
		return "", err
	}
	if _, err := x.send(x11wire.ConvertSelection(win, clip, utf, prop, 0)); err != nil {
		return "", err
	}
	_ = x.c.SetReadDeadline(time.Now().Add(5 * time.Second))
	for {
		p, err := x11wire.ReadPacket(x.r)
		if err != nil {
			_ = x.c.SetReadDeadline(time.Time{})
			return "", fmt.Errorf("the clipboard's owner didn't answer: %w", err)
		}
		if p.IsEvent() && p.EventCode() == x11wire.EventSelectionNotify {
			break
		}
	}
	_ = x.c.SetReadDeadline(time.Time{})
	r, err = x.reply(x11wire.GetProperty(true, win, prop, 0, 0, 1<<20))
	if err != nil {
		return "", err
	}
	n := int(le.Uint32(r[16:]))
	if r[1] != 8 || 32+n > len(r) {
		return "", nil
	}
	return string(r[32 : 32+n]), nil
}

// clipOwner keeps text on a machine's clipboard until something else is
// copied there, or stop is called.
type clipOwner struct {
	x    *xconn
	once sync.Once
}

func (o *clipOwner) stop() { o.once.Do(o.x.close) }

// own puts text on the clipboard of display n, and answers for it.
func own(n int, text string) (*clipOwner, error) {
	x, err := dialX(n)
	if err != nil {
		return nil, err
	}
	atoms := map[string]uint32{}
	for _, name := range []string{"CLIPBOARD", "UTF8_STRING", "TARGETS", "TEXT", "text/plain;charset=utf-8", "text/plain"} {
		if atoms[name], err = x.atom(name); err != nil {
			x.close()
			return nil, err
		}
	}
	win := x.newID()
	if _, err := x.send(x11wire.CreateWindow(win, x.root)); err != nil {
		x.close()
		return nil, err
	}
	if _, err := x.send(x11wire.SetSelectionOwner(win, atoms["CLIPBOARD"], 0)); err != nil {
		x.close()
		return nil, err
	}
	if err := x.sync(); err != nil {
		x.close()
		return nil, err
	}
	o := &clipOwner{x: x}
	go func() {
		defer o.stop()
		for {
			p, err := x11wire.ReadPacket(x.r)
			if err != nil {
				return
			}
			if !p.IsEvent() {
				continue
			}
			switch p.EventCode() {
			case x11wire.EventSelectionClear:
				return
			case x11wire.EventSelectionRequest:
				req := p.SelectionRequest()
				prop := req.Property
				if prop == 0 {
					prop = req.Target
				}
				switch req.Target {
				case atoms["TARGETS"]:
					_, err = x.send(x11wire.ChangeProperty(req.Requestor, prop, x11wire.AtomATOM, 32,
						x11wire.AtomList(atoms["TARGETS"], atoms["UTF8_STRING"], 31, atoms["TEXT"], atoms["text/plain;charset=utf-8"], atoms["text/plain"])))
				case atoms["UTF8_STRING"], 31, atoms["TEXT"], atoms["text/plain;charset=utf-8"], atoms["text/plain"]:
					typ := req.Target
					if typ == atoms["TEXT"] {
						typ = atoms["UTF8_STRING"]
					}
					_, err = x.send(x11wire.ChangeProperty(req.Requestor, prop, typ, 8, []byte(text)))
				default:
					prop = 0
				}
				if err != nil {
					return
				}
				if _, err := x.send(x11wire.SendSelectionNotify(x11wire.SelectionNotify{
					Time: req.Time, Requestor: req.Requestor, Selection: req.Selection, Target: req.Target, Property: prop,
				})); err != nil {
					return
				}
			}
		}
	}()
	return o, nil
}

// windows lists the top windows on the screen, bottom first: each one's
// id, whether it shows, whether it is override-redirect (a popup the
// window manager leaves alone), where it is, and its name.
func (x *xconn) windows() (string, error) {
	r, err := x.reply(xreq(15, 0, le.AppendUint32(nil, x.root))) // QueryTree
	if err != nil {
		return "", err
	}
	n := int(le.Uint16(r[16:]))
	name, _ := x.atom("_NET_WM_NAME")
	utf8, _ := x.atom("UTF8_STRING")
	var b strings.Builder
	b.WriteString("WINDOW      SHOWS  POPUP  X     Y     W     H     NAME\n")
	for i := range n {
		win := le.Uint32(r[32+4*i:])
		a, err := x.reply(xreq(3, 0, le.AppendUint32(nil, win))) // GetWindowAttributes
		if err != nil {
			continue
		}
		g, err := x.reply(xreq(14, 0, le.AppendUint32(nil, win))) // GetGeometry
		if err != nil {
			continue
		}
		body := le.AppendUint32(nil, win)
		body = le.AppendUint32(body, name)
		body = le.AppendUint32(body, utf8)
		body = le.AppendUint32(body, 0)
		body = le.AppendUint32(body, 64)
		var title string
		if p, err := x.reply(xreq(20, 0, body)); err == nil { // GetProperty
			l := int(le.Uint32(p[16:]))
			if 32+l <= len(p) {
				title = string(p[32 : 32+l])
			}
		}
		yes := func(v bool) string {
			if v {
				return "yes"
			}
			return "no"
		}
		fmt.Fprintf(&b, "0x%08x  %-5s  %-5s  %-5d %-5d %-5d %-5d %s\n", win, yes(a[26] == 2), yes(a[27] != 0),
			int16(le.Uint16(g[12:])), int16(le.Uint16(g[14:])), le.Uint16(g[16:]), le.Uint16(g[18:]), title)
	}
	return b.String(), nil
}
