package app

import (
	"bytes"
	"context"
	"io"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/marrasen/kakel/internal/keyseal"
	"github.com/marrasen/kakel/internal/testhome"
	"github.com/marrasen/kakel/netmember"
	"github.com/marrasen/kakel/network"
)

// Review of #467. A network's name that starts with another letter than a to z is
// cut in the middle of that letter.
func TestReview467NamesWithOtherLetters(t *testing.T) {
	const name = "ängen"
	for what, got := range map[string]string{
		"let in":    inSentence(name),
		"no answer": noAnswerWords(network.Invite{}, name),
	} {
		if !strings.HasPrefix(got, "Ängen") || !utf8.ValidString(got) || strings.ContainsRune(got, utf8.RuneError) {
			t.Errorf("%s: %q", what, got)
		}
	}
}

// Review of #467. kakel -network-join with a line that is no invite, as one copied in
// part, takes back a join that waits and is fine, and then joins nothing.
func TestReview467ABadInviteLeavesTheJoinThatWaits(t *testing.T) {
	l := startNetLaptop(t)
	root := testhome.Dir(t)
	inv := l.invite(t, network.RoleServer)
	_, err := netmember.Join(t.Context(), root, netmember.JoinRequest{Link: inv.Link, DeviceName: "cabin"}, time.Now())
	must(t, err)
	var out bytes.Buffer
	if _, err := joinOnServer(t.Context(), &out, root, inv.Link[:len(inv.Link)/2]); err == nil {
		t.Fatal("half an invite joined")
	} else {
		t.Logf("it says: %s%v", out.String(), err)
	}
	if m, err := netmember.Find(root); m == nil {
		t.Errorf("the join that waited is gone (%v)", err)
	}
	if l.m.TakenBack(t.Context(), inv.Invite.ID()) {
		t.Error("the laptop was told that it is cancelled")
	}
}

// Review of #467. Ctrl+C just after the laptop let this computer in, and before the
// install asked again: it throws its keys away, says that nobody let it in, and
// doesn't say that the network lists it now.
func TestReview467InstallStoppedJustAfterTheYes(t *testing.T) {
	l := startNetLaptop(t)
	was := joinAskEvery
	joinAskEvery = time.Minute
	defer func() { joinAskEvery = was }()
	root, units := testhome.Dir(t), t.TempDir()
	inv := l.invite(t, network.RoleServer)
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	out, done := installing(ctx, t, root, units, inv.Link)
	saysSoon(t, out, "Waiting to be let in")
	e := l.asked(t, inv)
	must(t, l.approve(t.Context(), e.Enrolment))
	stop()
	err := <-done
	r, rerr := l.m.Roster()
	must(t, rerr)
	_, listed := r.Device(e.Device.ID)
	m, _ := netmember.Find(root)
	if listed && m == nil && !strings.Contains(out.String()+err.Error(), "remove it there") {
		t.Errorf("it is in the network, its keys are gone, and all it says is: %v", err)
	}
}

// Review of #467. USAGE.md: "On a server, Ctrl+C is Cancel." kakel -serve without
// -install, stopped as main does it, leaves the question on the laptop.
func TestReview467ServeStoppedTakesTheJoinBack(t *testing.T) {
	l := startNetLaptop(t)
	inv := l.invite(t, network.RoleServer)
	a, _ := freshApp(t)
	a.settings = mustSettings(t)
	t.Cleanup(func() { _ = a.stopServing() })
	a.out = &bytes.Buffer{}
	a.opts.networkJoin, a.opts.serve = inv.Link, serveOptions{on: true}
	must(t, a.serveAsAsked())
	l.asked(t, inv)
	must(t, a.stoppedFromOutside())
	if !l.m.TakenBack(t.Context(), inv.Invite.ID()) {
		t.Error("the laptop still asks about it")
	}
	if m, _ := netmember.Find(a.networkAt); m != nil {
		t.Error("the join is still here")
	}
}

// Review of #467. While a join waits, another invite is answered with "Leave it
// first", which the page doesn't have: it has Cancel.
func TestReview467AnInviteWhileAJoinWaits(t *testing.T) {
	l := startNetLaptop(t)
	a := netApp(t)
	a.handle(NetworkJoin{Invite: l.invite(t, network.RoleServer).Link})
	waitFor(t, a, "the join", func() bool { return a.st.Network.Joining })
	a.handle(NetworkJoinOpen{Invite: l.invite(t, network.RoleServer).Link})
	if said := saidOf(a, "Couldn't join a network"); strings.Contains(said, "in a network already") {
		t.Errorf("not let in yet, and it says %q", said)
	}
}

// Review of #467. An invite typed by the user after a link brought another is still
// said to come from outside.
func TestReview467ATypedInviteIsNotFromALink(t *testing.T) {
	l := startNetLaptop(t)
	a := netApp(t)
	a.handle(NetworkJoinOpen{Invite: l.invite(t, network.RoleServer).Link, Link: true})
	d := a.st.Network.Join.Draft
	d.Invite = l.invite(t, network.RoleServer).Link
	a.handle(NetworkJoinNote{Draft: d})
	if a.st.Network.Join.Link {
		t.Error("the page still says that a link from outside brought this invite")
	}
}

// Review of #467. ssh server 'kakel -serve -install -network-join …', with no
// terminal, whose ssh ends while it waits. Nothing tells kakel. Let in, it prints to
// a pipe that nobody reads, and that ends it before the service is written.
func TestReview467InstallGoesOnWithoutItsSSH(t *testing.T) {
	if invite := os.Getenv("REVIEW467_INVITE"); invite != "" {
		keyseal.Off = true
		var ran []string
		s := fakeService(t, os.Getenv("REVIEW467_ROOT"), os.Getenv("REVIEW467_UNITS"), &ran)
		if err := installService(t.Context(), os.Stdout, Options{networkJoin: invite, serve: serveOptions{on: true, install: true}},
			[]string{"-serve", "-install", "-network-join", invite}, s); err != nil {
			os.Exit(1)
		}
		os.Exit(0)
	}
	l := startNetLaptop(t)
	root, units := testhome.Dir(t), t.TempDir()
	inv := l.invite(t, network.RoleServer)
	r, w, err := os.Pipe()
	must(t, err)
	c := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestReview467InstallGoesOnWithoutItsSSH$")
	c.Env = append(os.Environ(), "REVIEW467_INVITE="+inv.Link, "REVIEW467_ROOT="+root, "REVIEW467_UNITS="+units)
	c.Stdout = w
	must(t, c.Start())
	must(t, w.Close())
	e := l.asked(t, inv)
	said, b := "", make([]byte, 4096)
	for !strings.Contains(said, "Waiting to be let in") {
		n, err := r.Read(b)
		if said += string(b[:n]); err == io.EOF {
			t.Fatalf("it ended, and said %q", said)
		}
		must(t, err)
	}
	must(t, r.Close())
	must(t, l.approve(t.Context(), e.Enrolment))
	err = c.Wait()
	m, _ := netmember.Find(root)
	if !unitIn(units) {
		t.Errorf("let in (joined on disk: %v), it ends with %v and no service is set up", m != nil && m.Joined(), err)
	}
}

// Review of #467. The computer that made the invite is closed and opened while its
// question is up. It doesn't ask again, its page has no invite, and the one that
// joins goes on saying that the other one asks, until the invite has run out.
func TestReview467TheAskingComputerRestarts(t *testing.T) {
	a, b := wordsJoin(t, NetworkJoin{Passphrase: "four small boats", Use: true})
	c := stepsAgain(t, a)
	waitAll(t, "its hub to run again", func() bool { return c.hub.srv != nil }, c, b)
	end := time.Now().Add(5 * time.Second)
	waitAll(t, "some seconds", func() bool { return time.Now().After(end) || len(c.st.Asks) > 0 || !b.st.Network.Joining }, c, b)
	if len(c.st.Asks) == 0 && b.st.Network.Joining {
		t.Error("nobody asks any more, and the one that joins still waits for it, with the words to pick there")
	}
}

// Review of #467. The whole way round the words, with two kakels of this branch: the
// invite passed on without its word about the words. The question says that the new
// computer has an older kakel.
func TestReview467ANewKakelIsNotCalledOlder(t *testing.T) {
	a := stepsApp(t)
	toShare(t, a)
	madeBySteps(t, a)
	a.handle(NetworkCodeSaved{})
	inv := inviteFrom(t, a, network.RoleServer).Invite
	inv.Words = false
	b := joiner(t)
	b.handle(NetworkJoin{Invite: inv.String()})
	waitAll(t, "the question", func() bool { return len(a.st.Asks) == 1 && b.st.Network.Joining }, a, b)
	q := a.st.Asks[0]
	if len(q.Words) == 0 && b.st.Network.Join.Words == "" && q.Facts[0].Name == b.st.Network.Fingerprint {
		t.Errorf("no words on either of two new kakels, the same fingerprint on both, and it says %q", q.Text)
	}
}
