package app

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/marrasen/kakel/internal/testhome"
	"github.com/marrasen/kakel/netmember"
	"github.com/marrasen/kakel/network"
)

// A server leaves with kakel -network-leave, and joins another network after it.
func TestAServerLeavesItsNetwork(t *testing.T) {
	l, root := startNetLaptop(t), testhome.Dir(t)
	if err := leaveNetworkAt(strings.NewReader("yes\n"), &bytes.Buffer{}, root); err == nil || !strings.Contains(err.Error(), "in no network") {
		t.Errorf("in none: %v", err)
	}
	inv := l.invite(t, network.RoleServer)
	m, err := netmember.Join(t.Context(), root, netmember.JoinRequest{Link: inv.Link, DeviceName: "cabin"}, time.Now())
	must(t, err)
	must(t, l.approve(t.Context(), l.asked(t, inv).Enrolment))
	if st, err := m.StandOfJoin(t.Context(), time.Now()); st != netmember.JoinIn {
		t.Fatalf("%v, %v", st, err)
	}
	hub := filepath.Join(root, "hub")
	must(t, os.MkdirAll(hub, 0o700))
	must(t, os.WriteFile(filepath.Join(hub, "key"), []byte("x"), 0o600))
	for _, no := range []string{"", "no\n", "\n"} {
		if err := leaveNetworkAt(strings.NewReader(no), &bytes.Buffer{}, root); err == nil || !strings.Contains(err.Error(), "nothing changed") {
			t.Errorf("answered %q: %v", no, err)
		}
	}
	if !m.Here() {
		t.Fatal("it left without a yes")
	}
	var out bytes.Buffer
	must(t, leaveNetworkAt(strings.NewReader("yes\n"), &out, root))
	ask, after, _ := strings.Cut(out.String(), "Type yes")
	if !strings.Contains(ask, "its keys are deleted") || !strings.Contains(ask, "The folder of the hub on this computer, with the hub's keys, is deleted too") {
		t.Errorf("it asks:\n%s", ask)
	}
	if !strings.Contains(after, "Left Home.") || !strings.Contains(after, "Your other computers still list this one") {
		t.Errorf("it says:\n%s", after)
	}
	left, err := os.ReadDir(root)
	must(t, err)
	for _, e := range left {
		if in, _ := os.ReadDir(filepath.Join(root, e.Name())); strings.HasPrefix(e.Name(), "hub") || len(in) > 0 {
			t.Errorf("left: %s, with %v", e.Name(), in)
		}
	}
	if _, err := joinOnServer(t.Context(), &out, root, startNetLaptop(t).invite(t, network.RoleServer).Link); err != nil {
		t.Errorf("it can't join another: %v", err)
	}
}

// A laptop's admin key is in its secrets, so it leaves in Settings.
func TestALaptopLeavesInSettings(t *testing.T) {
	l := startNetLaptop(t)
	root := filepath.Dir(filepath.Dir(l.m.Dir))
	if err := leaveNetworkAt(strings.NewReader("yes\n"), &bytes.Buffer{}, root); err == nil || !strings.Contains(err.Error(), "Settings › Network") {
		t.Errorf("%v", err)
	}
	if !l.m.Here() {
		t.Error("it left")
	}
}

// A kakel -serve that runs sees that the server left, and takes the network joined
// next. A join that waits is cancelled the same way.
func TestLeavingWhileKakelRuns(t *testing.T) {
	l := startNetLaptop(t)
	a := netApp(t)
	out := &lockedBuf{}
	a.out, a.opts.serve = out, serveOptions{on: true}
	l.joined(t, a, network.RoleServer)
	var said bytes.Buffer
	must(t, leaveNetworkAt(strings.NewReader("yes\n"), &said, a.networkAt))
	waitFor(t, a, "the running kakel to leave", func() bool { return a.net.m == nil && !a.net.leaving })
	if !strings.Contains(out.String(), "This computer left Home") {
		t.Errorf("it says:\n%s", out.String())
	}

	mine := startNetLaptop(t)
	inv := mine.invite(t, network.RoleServer)
	must(t, a.joinNetworkHeadless(inv.Link))
	mine.asked(t, inv)
	must(t, leaveNetworkAt(strings.NewReader(""), &said, a.networkAt))
	waitFor(t, a, "the running kakel to end the join", func() bool { return a.net.m == nil })
	if !mine.m.TakenBack(t.Context(), inv.Invite.ID()) {
		t.Error("the laptop isn't told")
	}
	if got := out.String(); strings.Contains(got, "said no") || !strings.Contains(got, "ended here") {
		t.Errorf("it says:\n%s", got)
	}
}
