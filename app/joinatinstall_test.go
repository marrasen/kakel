package app

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/marrasen/kakel/internal/testhome"
	"github.com/marrasen/kakel/netmember"
	"github.com/marrasen/kakel/network"
)

// installing runs kakel -serve -install -network-join with the invite, and hands
// over what it prints, and its end.
func installing(ctx context.Context, t *testing.T, root, units, invite string) (*lockedBuf, chan error) {
	t.Helper()
	out, done, ran := &lockedBuf{}, make(chan error, 1), []string(nil)
	s := fakeService(t, root, units, &ran)
	go func() {
		done <- installService(ctx, out, Options{networkJoin: invite, serve: serveOptions{on: true, install: true}},
			[]string{"-serve", "-install", "-network-join", invite}, s)
	}()
	return out, done
}

// saysSoon waits for out to say what.
func saysSoon(t *testing.T, out *lockedBuf, what string) {
	t.Helper()
	for end := time.Now().Add(20 * time.Second); !strings.Contains(out.String(), what); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("it never says %q:\n%s", what, out.String())
		}
	}
}

// asked is what the kakel with the invite inv asks the laptop.
func (l netLaptop) asked(t *testing.T, inv netmember.Invited) netmember.Asking {
	t.Helper()
	for end := time.Now().Add(20 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		e, ok, err := l.m.Asked(t.Context(), inv.Invite, time.Now())
		if ok {
			return e
		}
		if time.Now().After(end) {
			t.Fatalf("nobody asks: %v", err)
		}
	}
}

func unitIn(units string) bool {
	_, err := os.Stat(filepath.Join(units, ServiceName))
	return err == nil
}

// The install prints the four words that the laptop has, writes no service until
// the laptop lets it in, and says when it did.
func TestInstallWaitsToBeLetIn(t *testing.T) {
	l := startNetLaptop(t)
	root, units := testhome.Dir(t), t.TempDir()
	inv := l.invite(t, network.RoleServer)
	out, done := installing(t.Context(), t, root, units, inv.Link)
	e := l.asked(t, inv)
	if e.Words == "" {
		t.Fatal("no words")
	}
	saysSoon(t, out, "Waiting to be let in")
	if !strings.Contains(out.String(), "\n  "+e.Words+"\n") {
		t.Fatalf("the words are %q, and it says:\n%s", e.Words, out.String())
	}
	if unitIn(units) {
		t.Error("the service is written before anybody let it in")
	}
	if err := l.approve(t.Context(), e.Enrolment); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if said := out.String(); !strings.Contains(said, "Home let this computer in") || !strings.Contains(said, "Started it") || !unitIn(units) {
		t.Fatalf("it says:\n%s", said)
	}
	if m, err := netmember.Find(root); err != nil || m == nil || !m.Joined() {
		t.Fatalf("on disk: %+v, %v", m, err)
	}
	// Once more, it joins nothing.
	var again bytes.Buffer
	if err := joinAtInstall(t.Context(), &again, root, l.invite(t, network.RoleServer).Link); err != nil || !strings.Contains(again.String(), "not needed again") {
		t.Fatalf("again: %v, %q", err, again.String())
	}
}

// Refused, or with an invite that ran out, the install says so, ends with an
// error, and leaves neither a service nor a join.
func TestInstallNotLetInLeavesNothing(t *testing.T) {
	l := startNetLaptop(t)
	root, units := testhome.Dir(t), t.TempDir()
	inv := l.invite(t, network.RoleServer)
	out, done := installing(t.Context(), t, root, units, inv.Link)
	l.asked(t, inv)
	if err := l.m.CloseInvite(t.Context(), inv.Invite.ID()); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err == nil || !strings.Contains(err.Error(), "nobody let this computer in") {
		t.Fatalf("it ends with %v", err)
	}
	if said := out.String(); !strings.Contains(said, "Home did not let this computer in") || !strings.Contains(said, "new invite") {
		t.Fatalf("it says:\n%s", said)
	}
	if m, err := netmember.Find(root); m != nil || err != nil || unitIn(units) {
		t.Fatalf("left: %+v, %v, a service %v", m, err, unitIn(units))
	}
}

// Ctrl+C takes the join back: the laptop is told, and nothing is left.
func TestInstallStoppedTakesTheJoinBack(t *testing.T) {
	l := startNetLaptop(t)
	root, units := testhome.Dir(t), t.TempDir()
	inv := l.invite(t, network.RoleServer)
	ctx, stop := context.WithCancel(t.Context())
	out, done := installing(ctx, t, root, units, inv.Link)
	saysSoon(t, out, "Waiting to be let in")
	stop()
	if err := <-done; err == nil || !strings.Contains(err.Error(), "stopped") {
		t.Fatalf("it ends with %v", err)
	}
	if !l.m.TakenBack(t.Context(), inv.Invite.ID()) {
		t.Error("the laptop doesn't hear of it")
	}
	if m, _ := netmember.Find(root); m != nil || unitIn(units) {
		t.Error("something is left")
	}
}

// Run again with the same invite, as after a lost SSH connection, the install
// goes on with the join and shows the same words. Another invite takes its place,
// as a server has no other way to give one up.
func TestInstallGoesOnWithAJoin(t *testing.T) {
	l := startNetLaptop(t)
	root, units := testhome.Dir(t), t.TempDir()
	inv := l.invite(t, network.RoleServer)
	m, err := netmember.Join(t.Context(), root, netmember.JoinRequest{Link: inv.Link, DeviceName: "cabin"}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	words := m.Joining().Words
	var out bytes.Buffer
	again, err := joinOnServer(t.Context(), &out, root, "  "+inv.Link+"\n")
	if err != nil || again.Joining().Words != words || out.Len() != 0 {
		t.Fatalf("the same invite: %v, %q", err, out.String())
	}
	other := l.invite(t, network.RoleServer)
	said, done := installing(t.Context(), t, root, units, other.Link)
	e := l.asked(t, other)
	saysSoon(t, said, "Waiting to be let in")
	if !strings.Contains(said.String(), "given up") || e.Words == words || !strings.Contains(said.String(), e.Words) {
		t.Fatalf("with another invite it says:\n%s", said.String())
	}
	if !l.m.TakenBack(t.Context(), inv.Invite.ID()) {
		t.Error("the laptop isn't told that the first is given up")
	}
	if err := l.approve(t.Context(), e.Enrolment); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

// kakel -serve -network-join prints the words, and what came of it. With nothing
// else to serve it ends when nobody let it in.
func TestServeSaysWhatCameOfTheJoin(t *testing.T) {
	l := startNetLaptop(t)
	serves := func() (*app, *bytes.Buffer, netmember.Invited, netmember.Asking) {
		inv := l.invite(t, network.RoleServer)
		a, _ := freshApp(t)
		a.settings = mustSettings(t)
		t.Cleanup(func() { _ = a.stopServing() })
		out := &bytes.Buffer{}
		a.out = out
		a.opts.networkJoin, a.opts.serve = inv.Link, serveOptions{on: true}
		must(t, a.serveAsAsked())
		e := l.asked(t, inv)
		if !strings.Contains(out.String(), "\n  "+e.Words+"\n") {
			t.Fatalf("the words are %q, and it says:\n%s", e.Words, out)
		}
		return a, out, inv, e
	}
	b, said, _, e := serves()
	must(t, l.approve(t.Context(), e.Enrolment))
	waitFor(t, b, "the network to be served", func() bool { return b.serving.server != nil })
	if !strings.Contains(said.String(), "Home let this computer in") || b.stopWith != nil {
		t.Errorf("let in, it says:\n%s", said)
	}

	a, out, inv, _ := serves()
	must(t, l.m.CloseInvite(t.Context(), inv.Invite.ID()))
	waitFor(t, a, "kakel -serve to end", func() bool { return a.stopWith != nil })
	if !strings.Contains(out.String(), "Home did not let this computer in") || !strings.Contains(a.stopWith.Error(), "did not let this computer in") {
		t.Errorf("it ends with %v, and says:\n%s", a.stopWith, out)
	}
	if m, _ := netmember.Find(a.networkAt); m != nil {
		t.Error("the join is left")
	}
}
