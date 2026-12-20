package app

import (
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/marrasen/kakel/internal/testhome"
	"github.com/marrasen/kakel/netmember"
	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/remote"
	"github.com/marrasen/kakel/secrets"
)

// wordsJoin is a network made by the steps on a, and a kakel with no secrets
// that asks to join it with what in says besides the invite.
func wordsJoin(t *testing.T, in NetworkJoin) (a, b *app) {
	t.Helper()
	a = stepsApp(t)
	toShare(t, a)
	madeBySteps(t, a)
	a.handle(NetworkCodeSaved{})
	b = joiner(t)
	in.Invite = inviteFrom(t, a, network.RoleAdmin).Link
	b.handle(in)
	waitAll(t, "the question", func() bool { return len(a.st.Asks) == 1 && b.st.Network.Joining }, a, b)
	return a, b
}

// joiner is a kakel with no network and no secrets, and two saved machines.
func joiner(t *testing.T) *app {
	t.Helper()
	b := stepsApp(t)
	book, err := remote.LoadBook(filepath.Join(testhome.Dir(t), "servers.json"))
	must(t, err)
	b.book = book
	for _, name := range []string{"NAS", "Printer"} {
		must(t, book.Put(remote.Host{Name: name, Address: strings.ToLower(name) + ".example.com", User: "robin"}, ""))
	}
	return b
}

// makeSecrets makes b's secrets, as Join does.
func makeSecrets(t *testing.T, b *app) {
	t.Helper()
	open := false
	b.createSecrets(secretsFor{what: "Couldn't join", made: func() {}}, "four small boats", func(err error) { t.Error(err) },
		func(*secrets.Vault) error { open = true; b.net.busy = ""; return nil })
	waitFor(t, b, "the secrets", func() bool { return open })
}

func inviteFrom(t *testing.T, a *app, role network.Role) netmember.Invited {
	t.Helper()
	was := a.net.invite
	a.handle(NetworkInvite{Role: string(role)})
	waitFor(t, a, "the invite", func() bool { return a.net.invite != nil && a.net.invite != was && a.net.busy == "" })
	return *a.net.invite
}

func filesLeft(t *testing.T, a *app) []string {
	t.Helper()
	left, err := os.ReadDir(a.networkAt)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	var names []string
	for _, e := range left {
		if in, _ := os.ReadDir(filepath.Join(a.networkAt, e.Name())); e.IsDir() && len(in) == 0 {
			continue
		}
		names = append(names, e.Name())
	}
	return names
}

// The page has what Create's steps have: the passphrase while there are no
// secrets, the machines, and Everything to be turned on.
func TestJoinSaysWhatItSharesFirst(t *testing.T) {
	b := joiner(t)
	b.showNetwork()
	j := b.st.Network.Join
	if !j.Pass || !j.Draft.Use || len(j.Machines) != 2 || j.Everything || j.Asking {
		t.Fatalf("the page has %+v", j)
	}
	b.handle(NetworkJoinNote{Draft: JoinDraft{Invite: "x", Unshared: []string{j.Machines[0].ID}}})
	if d := b.st.Network.Join.Draft; d.Invite != "x" || d.Use || len(d.Unshared) != 1 {
		t.Errorf("typed and picked: %+v", d)
	}
	if left := filesLeft(t, b); len(left) != 0 {
		t.Errorf("on disk before Join: %v", left)
	}
}

// The whole way: no question on the one that joins, the same words on both, the
// right ones picked, and then what was picked to share is done.
func TestJoiningWithTheWords(t *testing.T) {
	b := joiner(t)
	skip := b.stepMachines()[1].ID
	a := stepsApp(t)
	toShare(t, a)
	madeBySteps(t, a)
	a.handle(NetworkCodeSaved{})
	b.handle(NetworkJoin{Invite: inviteFrom(t, a, network.RoleAdmin).Link, Passphrase: "four small boats", Use: true, Unshared: []string{skip}})
	waitAll(t, "the question", func() bool { return len(a.st.Asks) == 1 && b.st.Network.Joining }, a, b)
	q, words := a.st.Asks[0], b.st.Network.Join.Words
	if len(b.st.Asks) != 0 {
		t.Errorf("the one that joins asks %+v", b.st.Asks)
	}
	if words == "" || len(q.Words) != 3 || !slices.Contains(q.Words, words) || q.No != noneOfThese || q.Yes != "" || len(q.Facts) != 0 {
		t.Fatalf("%q on the one that joins, and the question is %+v", words, q)
	}
	if b.serving.server != nil {
		t.Error("the others can use it before it is in")
	}
	a.handle(AskAnswered{ID: q.ID, Yes: true, Answers: []string{words}})
	waitAll(t, "it to be in", func() bool { return b.st.Network.In && b.serving.server != nil }, a, b)
	waitAll(t, "its machine to be shared", func() bool { return len(b.st.Network.Showing)+len(b.book.Shared()) > 0 }, a, b)
	shared := b.book.Shared()
	if len(shared) != 1 || shared[0].Name != "NAS" {
		t.Errorf("shared: %+v", shared)
	}
	if len(b.st.Asks) != 0 || b.st.Network.Steps != nil {
		t.Errorf("it asks again: %+v, %+v", b.st.Asks, b.st.Network.Steps)
	}
	if left := filesLeft(t, b); slices.Contains(left, joinFile) || slices.Contains(left, stepsFile) {
		t.Errorf("left to do: %v", left)
	}
}

// With other words, or none of them, nobody is let in: the one that asked hears
// of it at once, and both say what to do.
func TestWrongWordsLetNobodyIn(t *testing.T) {
	for how, picks := range map[string]func(q Ask, words string) AskAnswered{
		"none of these": func(q Ask, _ string) AskAnswered { return AskAnswered{ID: q.ID} },
		"others": func(q Ask, words string) AskAnswered {
			i := slices.IndexFunc(q.Words, func(s string) bool { return s != words })
			return AskAnswered{ID: q.ID, Yes: true, Answers: []string{q.Words[i]}}
		},
		"nothing picked": func(q Ask, _ string) AskAnswered { return AskAnswered{ID: q.ID, Yes: true} },
	} {
		t.Run(how, func(t *testing.T) {
			a, b := wordsJoin(t, NetworkJoin{Passphrase: "four small boats", Use: true})
			a.handle(picks(a.st.Asks[0], b.st.Network.Join.Words))
			waitAll(t, "the one that asked to hear", func() bool { return !b.st.Network.Joining && b.st.Network.Problem != "" && !b.net.leaving }, a, b)
			if n := len(a.net.roster.Devices); n != 1 {
				t.Fatalf("%d in the network", n)
			}
			said := a.st.Notices[len(a.st.Notices)-1]
			if said.Kind != NoticeFailed || !strings.Contains(said.Body, "make a new invite, and send it another way") {
				t.Errorf("it says %+v", said)
			}
			n := b.st.Network
			if !strings.Contains(n.Problem, "did not let this computer in") || n.Form != "join" || n.Join.Draft.Invite != "" || !n.Join.Draft.Use {
				t.Errorf("the one that asked says %q, with %+v", n.Problem, n.Join.Draft)
			}
			if left := filesLeft(t, b); len(left) != 0 {
				t.Errorf("left of the join: %v", left)
			}
			if n := adminItems(t, b); n != 0 {
				t.Errorf("%d admin keys left", n)
			}
			if b.serving.server != nil {
				t.Error("the others can use it")
			}
		})
	}
}

// Cancel on the one that joins takes the question away on the other, and leaves
// nothing.
func TestCancelTakesTheQuestionAway(t *testing.T) {
	a, b := wordsJoin(t, NetworkJoin{Passphrase: "four small boats", Use: true})
	b.handle(NetworkCancelJoin{})
	waitAll(t, "the question to go", func() bool { return len(a.st.Asks) == 0 && !b.net.leaving }, a, b)
	waitAll(t, "that it says so", func() bool {
		return slices.ContainsFunc(a.st.Notices, func(n Notice) bool { return strings.HasSuffix(n.Title, "asks no more") })
	}, a, b)
	if left := filesLeft(t, b); len(left) != 0 || b.net.m != nil || adminItems(t, b) != 0 {
		t.Errorf("left of the join: %v", left)
	}
	if j := b.st.Network.Join; !j.Locked || !j.Draft.Use {
		t.Errorf("what was typed is gone: %+v", j)
	}
	if len(a.net.roster.Devices) != 1 {
		t.Error("it was let in")
	}
}

// A kakel closed while its join waits goes on with it, with the same words. Let
// in meanwhile, it is in as it starts, and shares what was picked.
func TestAClosedKakelGoesOnWithItsJoin(t *testing.T) {
	a, b := wordsJoin(t, NetworkJoin{Passphrase: "four small boats", Use: true})
	words := b.st.Network.Join.Words
	c := stepsAgain(t, b)
	if n := c.st.Network; !n.Joining || n.Join.Words != words {
		t.Fatalf("started again: %+v", n.Join)
	}
	netEnds(c)
	a.handle(AskAnswered{ID: a.st.Asks[0].ID, Yes: true, Answers: []string{words}})
	waitFor(t, a, "it to be let in", func() bool { return len(a.net.roster.Devices) == 2 && a.net.busy == "" })
	d := stepsAgain(t, c)
	waitAll(t, "it to be in", func() bool { return d.st.Network.In && d.serving.server != nil }, a, d)
	if left := filesLeft(t, d); slices.Contains(left, joinFile) {
		t.Errorf("left to do: %v", left)
	}
}

// Refused while it was closed, it is in no network as it starts, and nothing of
// the join is left.
func TestAClosedKakelHearsOfANo(t *testing.T) {
	a, b := wordsJoin(t, NetworkJoin{Passphrase: "four small boats", Use: true})
	netEnds(b)
	a.handle(AskAnswered{ID: a.st.Asks[0].ID})
	waitFor(t, a, "the invite to be closed", func() bool { return len(a.st.Asks) == 0 })
	c := stepsAgain(t, b)
	waitAll(t, "the no", func() bool { return c.net.m == nil && c.st.Network.Problem != "" }, a, c)
	if left := filesLeft(t, c); slices.ContainsFunc(left, func(s string) bool { return s != joinFile }) {
		t.Errorf("left of the join: %v", left)
	}
}

// A kakel that ended before the network was asked is in none as it starts, and
// the next Join takes the admin key of the first out of the secrets.
func TestAJoinThatEndedBeforeItAskedLeavesNothing(t *testing.T) {
	a := stepsApp(t)
	toShare(t, a)
	madeBySteps(t, a)
	a.handle(NetworkCodeSaved{})
	b := joiner(t)
	makeSecrets(t, b)
	v, err := b.vault()
	must(t, err)
	_, item, err := b.joinAdmin(v, "Home")
	must(t, err)
	b.join.kept.Network, b.join.kept.Use = strings.Repeat("ab", 16), true
	b.joinKeep()
	c := stepsAgain(t, b)
	if c.net.m != nil || c.st.Network.Joining || c.join.kept.Use {
		t.Fatalf("started again: %+v, %+v", c.st.Network.Join, c.join.kept)
	}
	c.secrets = v
	c.handle(NetworkJoin{Invite: inviteFrom(t, a, network.RoleAdmin).Link})
	waitAll(t, "the join", func() bool { return c.st.Network.Joining }, a, c)
	if _, err := v.Secret(item); err == nil {
		t.Error("the first admin key is still in the secrets")
	}
	if n := adminItems(t, c); n != 1 {
		t.Errorf("%d admin keys", n)
	}
}

// Nothing answers: what was typed and picked is kept, nothing is on disk, and it
// says why, and how long the invite lasts.
func TestAJoinNothingAnswersKeepsWhatWasTyped(t *testing.T) {
	l := startNetLaptop(t)
	inv := l.invite(t, network.RoleAdmin)
	must(t, l.srv.Close())
	b := joiner(t)
	b.handle(NetworkJoin{Invite: inv.Link, Passphrase: "four small boats", Use: true})
	waitFor(t, b, "that nothing answers", func() bool { return b.st.Network.Problem != "" })
	n := b.st.Network
	if !strings.HasPrefix(n.Problem, "Home didn't answer.") || !strings.Contains(n.Problem, "good until") {
		t.Errorf("it says %q", n.Problem)
	}
	if n.Join.Draft.Invite != inv.Link || !n.Join.Draft.Use || !n.Join.Locked {
		t.Errorf("what was typed: %+v", n.Join)
	}
	if left := filesLeft(t, b); len(left) != 0 || adminItems(t, b) != 0 {
		t.Errorf("left of the join: %v", left)
	}
}

// Cancel while the network is asked stops that.
func TestCancelStopsAsking(t *testing.T) {
	b := joiner(t)
	makeSecrets(t, b)
	// Takes the connection, and never says a word.
	addr := silent(t)
	inv, err := network.NewInvite(&network.Roster{Network: network.NewID(), Relays: []network.Relay{{Address: addr, Pin: make([]byte, 32)}}},
		network.RoleAdmin, time.Minute, time.Now())
	must(t, err)
	inv.RosterHash = make([]byte, 32)
	b.handle(NetworkJoin{Invite: inv.String(), Use: true})
	waitFor(t, b, "it to ask", func() bool { return b.st.Network.Join.Asking })
	b.handle(NetworkCancelJoin{})
	waitFor(t, b, "it to stop", func() bool { return !b.st.Network.Join.Asking })
	if n := b.st.Network; n.Busy != "" || n.Problem != "" || n.Join.Draft.Invite == "" {
		t.Errorf("stopped, the page says %q, %q, with %+v", n.Busy, n.Problem, n.Join.Draft)
	}
	if left := filesLeft(t, b); len(left) != 0 || adminItems(t, b) != 0 {
		t.Errorf("left of the join: %v", left)
	}
}

// What is said when nothing answers goes by what the invite names.
func TestNoAnswerWords(t *testing.T) {
	hub := func(tcp bool, hosts ...string) network.Relay {
		return network.Relay{Address: network.HubAddress(), Hub: &network.Hub{Port: 24873, Hosts: hosts, TCP: tcp}}
	}
	for name, c := range map[string]struct {
		rl   network.Relay
		want string
	}{
		"hub":          {hub(false, "home.example.com"), "Home didn't answer. Either its hub is off, its port isn't forwarded, or this network blocks UDP. Try once with this computer on your phone's hotspot: if that works, this network blocks UDP."},
		"hub with TCP": {hub(true, "home.example.com"), "blocks it."},
		"hub at home":  {hub(false), "only on the network where its hub is"},
		"a private address": {hub(false, "192.168.1.20"),
			"choose Set up away from home… on the hub's computer"},
		"relay":         {network.Relay{Address: "relay.example.com:7443"}, "Either its relay at relay.example.com:7443 is off"},
		"relay at home": {network.Relay{Address: "192.168.1.20:7443"}, "only on the network where its relay is, at 192.168.1.20:7443"},
	} {
		got := noAnswerWords(network.Invite{Relays: []network.Relay{c.rl}, Expires: time.Now().Unix()}, "Home")
		if !strings.Contains(got, c.want) || !strings.HasPrefix(got, "Home didn't answer. ") {
			t.Errorf("%s: %q", name, got)
		}
	}
}

// With a kakel that doesn't know the words, the fingerprint is compared, and
// words are told apart from it.
func TestAnOlderKakelIsAskedAboutByItsKey(t *testing.T) {
	e := netmember.Asking{Enrolment: network.Enrolment{Name: "nas", Device: network.Device{Role: network.RoleServer}}}
	q := letInAsk("Home", netmember.Invited{Made: time.Now()}, e, "nas", nil)
	if len(q.Words) != 0 || len(q.Facts) != 1 || q.Yes == "" || q.No != "Refuse" || !strings.Contains(q.Text, "four words instead, refuse") {
		t.Errorf("the question is %+v", q)
	}
}

// An invite that ran out takes the question away, and an answer too late lets
// nobody in.
func TestTheQuestionEndsWithTheInvite(t *testing.T) {
	a := stepsApp(t)
	toShare(t, a)
	madeBySteps(t, a)
	a.handle(NetworkCodeSaved{})
	inv := inviteFrom(t, a, network.RoleServer)
	m, err := netmember.Join(t.Context(), netTemp(t), netmember.JoinRequest{Link: inv.Link, DeviceName: "cabin"}, time.Now())
	must(t, err)
	waitFor(t, a, "the question", func() bool { return len(a.st.Asks) == 1 })
	// The same question, with an invite that runs out in a moment.
	a.handle(AskAnswered{ID: a.st.Asks[0].ID})
	soon := inv
	soon.Invite.Expires = time.Now().Add(time.Second).Unix()
	a.netAskLetIn(a.net.m, soon, netmember.Asking{Enrolment: network.Enrolment{Invite: inv.Invite.ID(), Name: "cabin"}, Words: m.Joining().Words})
	waitFor(t, a, "the question again", func() bool { return len(a.st.Asks) == 1 })
	waitFor(t, a, "it to go", func() bool { return len(a.st.Asks) == 0 })
	waitFor(t, a, "why", func() bool { return strings.Contains(saidOf(a, "cabin was not let in"), "ran out") })
	if len(a.net.roster.Devices) != 1 {
		t.Error("it was let in")
	}
}

// silent is an address that takes connections and never says a word.
func silent(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	must(t, err)
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			t.Cleanup(func() { _ = c.Close() })
		}
	}()
	return ln.Addr().String()
}
