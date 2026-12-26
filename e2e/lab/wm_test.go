//go:build linux

package main

import (
	"bufio"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	x11wire "golang.design/x/x11"
)

// privateX starts an Xvfb of the test's own, with the lab's window
// manager on it, and returns its display number.
func privateX(t *testing.T) int {
	t.Helper()
	if _, err := exec.LookPath("Xvfb"); err != nil {
		t.Skip("no Xvfb here")
	}
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("Xvfb", "-displayfd", "3", "-screen", "0", "800x600x24", "-nolisten", "tcp", "-nolock")
	cmd.ExtraFiles = []*os.File{w}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	_ = w.Close()
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	})
	line, err := bufio.NewReader(r).ReadString('\n')
	_ = r.Close()
	n, err2 := strconv.Atoi(strings.TrimSpace(line))
	if err != nil || err2 != nil {
		t.Fatalf("Xvfb said no display: %q, %v", line, err)
	}
	go func() { _ = runWM(n) }()
	return n
}

// stack is the root's windows, bottom first.
func stack(t *testing.T, x *xconn) []uint32 {
	t.Helper()
	r, err := x.reply(xreq(15, 0, le.AppendUint32(nil, x.root))) // QueryTree
	if err != nil {
		t.Fatal(err)
	}
	var out []uint32
	for i := range int(le.Uint16(r[16:])) {
		out = append(out, le.Uint32(r[32+4*i:]))
	}
	return out
}

// activate asks the window manager to bring win to the front, as a
// program's window does when it comes to the front by itself.
func activate(x *xconn, win uint32, active uint32) {
	ev := make([]byte, 32)
	ev[0], ev[1] = 33, 32 // ClientMessage, format 32
	le.PutUint32(ev[4:], win)
	le.PutUint32(ev[8:], active)
	body := le.AppendUint32(nil, x.root)
	body = le.AppendUint32(body, 0x180000) // SubstructureRedirect, SubstructureNotify
	_, _ = x.send(xreq(25, 0, append(body, ev...)))
}

// A window that asks to stay on top, as kakel's question windows do, and
// a window that belongs to another, stay over it when it is raised, as a
// maximized window coming to the front: on every desktop they do, and
// with them hidden the window waiting on them took no clicks (#577).
func TestWindowsThatStayOnTopStayOverAMaximizedWindow(t *testing.T) {
	n := privateX(t)
	x, err := dialX(n)
	if err != nil {
		t.Fatal(err)
	}
	defer x.close()
	atom := func(name string) uint32 {
		a, err := x.atom(name)
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	check, state, above, active := atom("_NET_SUPPORTING_WM_CHECK"), atom("_NET_WM_STATE"), atom("_NET_WM_STATE_ABOVE"), atom("_NET_ACTIVE_WINDOW")
	// The window manager is up once it has said so on the root
	for deadline := time.Now().Add(10 * time.Second); ; {
		r, err := x.reply(x11wire.GetProperty(false, x.root, check, 0, 0, 1))
		if err == nil && len(r) >= 32 && le.Uint32(r[16:]) > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the window manager didn't start")
		}
		time.Sleep(20 * time.Millisecond)
	}
	big, question, owned := x.newID(), x.newID(), x.newID()
	for _, win := range []uint32{big, question, owned} {
		_, _ = x.send(x11wire.CreateWindow(win, x.root))
	}
	_, _ = x.send(x11wire.ChangeProperty(question, state, x11wire.AtomATOM, 32, x11wire.AtomList(above)))
	_, _ = x.send(x11wire.ChangeProperty(owned, atomTransientFor, atomWindow, 32, x11wire.AtomList(big)))
	for _, win := range []uint32{big, question, owned} {
		_, _ = x.send(xreq(8, 0, le.AppendUint32(nil, win))) // MapWindow
		if err := x.sync(); err != nil {
			t.Fatal(err)
		}
	}
	over := func(what string) {
		t.Helper()
		var s []uint32
		for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
			s = stack(t, x)
			if slices.Index(s, question) > slices.Index(s, big) && slices.Index(s, owned) > slices.Index(s, big) {
				return
			}
		}
		t.Fatalf("%s, bottom first: big %d, the question %d, its own %d", what, slices.Index(s, big), slices.Index(s, question), slices.Index(s, owned))
	}
	over("as they opened")
	activate(x, big, active)
	if err := x.sync(); err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond)
	over("the big window brought to the front")
	// Maximized, and brought to the front again
	ev := []uint32{1, atom("_NET_WM_STATE_MAXIMIZED_VERT"), atom("_NET_WM_STATE_MAXIMIZED_HORZ")}
	msg := make([]byte, 32)
	msg[0], msg[1] = 33, 32
	le.PutUint32(msg[4:], big)
	le.PutUint32(msg[8:], state)
	for i, v := range ev {
		le.PutUint32(msg[12+4*i:], v)
	}
	body := le.AppendUint32(nil, x.root)
	body = le.AppendUint32(body, 0x180000)
	_, _ = x.send(xreq(25, 0, append(body, msg...)))
	activate(x, big, active)
	if err := x.sync(); err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond)
	over("maximized and brought to the front")
}
