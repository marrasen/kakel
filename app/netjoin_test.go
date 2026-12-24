package app

import (
	"bytes"
	"errors"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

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
	waitAll(t, "the question", func() bool { return asksToLetIn(a) && b.st.Network.Joining }, a, b)
	return a, b
}

// letInAsked is a's question whether to let a computer in, with no ID for none.
// Another may be asked first, as Windows' firewall has kakel do.
func letInAsked(a *app) Ask {
	i := slices.IndexFunc(a.st.Asks, func(q Ask) bool { return strings.HasPrefix(q.Title, "Let ") && strings.HasSuffix(q.Title, " in?") })
	if i < 0 {
		return Ask{}
	}
	return a.st.Asks[i]
}

// firewallAsked is the question that kakel asks before Windows' firewall does, with no
// ID for none.
func firewallAsked(a *app) Ask {
	i := slices.IndexFunc(a.st.Asks, func(q Ask) bool { return strings.HasSuffix(q.Title, " reach this one directly?") })
	if i < 0 {
		return Ask{}
	}
	return a.st.Asks[i]
}

func asksToLetIn(a *app) bool { return letInAsked(a).ID != 0 }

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
	waitAll(t, "the question", func() bool { return asksToLetIn(a) && b.st.Network.Joining }, a, b)
	q, words := letInAsked(a), b.st.Network.Join.Words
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
	if slices.ContainsFunc(b.st.Asks, func(q Ask) bool { return q.ID != firewallAsked(b).ID }) || b.st.Network.Steps != nil {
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
			vaultItem := b.net.info.VaultItem
			a.handle(picks(letInAsked(a), b.st.Network.Join.Words))
			waitAll(t, "the one that asked to hear", func() bool { return !b.st.Network.Joining && b.st.Network.Problem != "" && !b.net.leaving }, a, b)
			if n := len(a.net.roster.Devices); n != 1 {
				t.Fatalf("%d in the network", n)
			}
			said := a.st.Notices[len(a.st.Notices)-1]
			want := "make a new invite, and send it another way"
			if how != "none of these" {
				// Most likely a slip: try again, and only then think of somebody in between.
				want = "Picked by mistake? Make a new invite, and try again. If the words really differed"
			}
			if said.Kind != NoticeFailed || !strings.Contains(said.Body, want) {
				t.Errorf("it says %+v", said)
			}
			// A notice shows three lines, of some 45 letters each, and cuts off the rest.
			if len(said.Body) > 120 {
				t.Errorf("what to do may be cut off: %q", said.Body)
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
			if vaultItem == "" || !vaultKeyGone(t, b, vaultItem) {
				t.Errorf("the join's vault key %q is left", vaultItem)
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
	link := b.net.info.Joining.Invite
	b.handle(NetworkCancelJoin{})
	waitAll(t, "the question to go", func() bool { return !asksToLetIn(a) && !b.net.leaving }, a, b)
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
	// The same invite again says what became of it: nobody else used it.
	b.handle(NetworkJoin{Invite: link, Passphrase: "four small boats", Use: true})
	waitAll(t, "an answer", func() bool { return b.net.busy == "" && b.st.Network.Problem != "" }, a, b)
	if p := b.st.Network.Problem; !strings.Contains(p, "was cancelled before anybody let it in") || strings.Contains(p, "None of these") {
		t.Errorf("the same invite again says %q", p)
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
	a.handle(AskAnswered{ID: letInAsked(a).ID, Yes: true, Answers: []string{words}})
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
	a.handle(AskAnswered{ID: letInAsked(a).ID})
	waitFor(t, a, "the invite to be closed", func() bool { return !asksToLetIn(a) })
	c := stepsAgain(t, b)
	waitAll(t, "the no", func() bool { return c.net.m == nil && c.st.Network.Problem != "" }, a, c)
	if left := filesLeft(t, c); slices.ContainsFunc(left, func(s string) bool { return s != joinFile }) {
		t.Errorf("left of the join: %v", left)
	}
}

// A kakel that ended before the network was asked is in none as it starts, and
// the next Join takes the admin key and the vault key of the first out of the
// secrets.
func TestAJoinThatEndedBeforeItAskedLeavesNothing(t *testing.T) {
	a := stepsApp(t)
	toShare(t, a)
	madeBySteps(t, a)
	a.handle(NetworkCodeSaved{})
	b := joiner(t)
	makeSecrets(t, b)
	v, err := b.vault()
	must(t, err)
	_, item, _, vaultItem, err := b.joinKeys(v, "Home")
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
	if _, err := v.VaultKeySecret(vaultItem); !errors.Is(err, secrets.ErrNoSuchItem) {
		t.Errorf("the first vault key is still in the secrets: %v", err)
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
		"relay":         {network.Relay{Address: "relay.example.com:7443"}, "Either its hub at relay.example.com:7443 is off"},
		"relay at home": {network.Relay{Address: "192.168.1.20:7443"}, "only on the network where its hub is, at 192.168.1.20:7443"},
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
	waitFor(t, a, "the question", func() bool { return asksToLetIn(a) })
	// The same question, with an invite that runs out in a moment.
	a.handle(AskAnswered{ID: letInAsked(a).ID})
	soon := inv
	soon.Invite.Expires = time.Now().Add(time.Second).Unix()
	a.netAskLetIn(a.net.m, soon, netmember.Asking{Enrolment: network.Enrolment{Invite: inv.Invite.ID(), Name: "cabin"}, Words: m.Joining().Words})
	waitFor(t, a, "the question again", func() bool { return asksToLetIn(a) })
	waitFor(t, a, "it to go", func() bool { return !asksToLetIn(a) })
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

// A network's name may start with any letter.
func TestNamesThatStartWithOtherLetters(t *testing.T) {
	for what, got := range map[string]string{
		"let in":    inSentence("ängen"),
		"no answer": noAnswerWords(network.Invite{}, "ängen"),
	} {
		if !strings.HasPrefix(got, "Ängen") || !utf8.ValidString(got) {
			t.Errorf("%s: %q", what, got)
		}
	}
	if got := lowerFirst("Åsgård did not"); got != "åsgård did not" {
		t.Errorf("in a sentence: %q", got)
	}
}

// Another invite while a join waits is answered with what the page has: Cancel.
func TestAnInviteWhileAJoinWaitsSaysCancel(t *testing.T) {
	l := startNetLaptop(t)
	a := netApp(t)
	a.handle(NetworkJoin{Invite: l.invite(t, network.RoleServer).Link})
	waitFor(t, a, "the join", func() bool { return a.st.Network.Joining })
	a.handle(NetworkJoinOpen{Invite: l.invite(t, network.RoleServer).Link})
	if said := saidOf(a, "Couldn't join a network"); !strings.Contains(said, "waits to be let in to Home") || !strings.Contains(said, "Cancel") {
		t.Errorf("not let in yet, and it says %q", said)
	}
}

// What a link brought is said to come from outside while it is in the field, also as
// the rest is picked, and the user's own invite isn't.
func TestATypedInviteIsNotFromALink(t *testing.T) {
	l := startNetLaptop(t)
	a := netApp(t)
	a.handle(NetworkJoinOpen{Invite: l.invite(t, network.RoleServer).Link, Link: true})
	d := a.st.Network.Join.Draft
	d.Use = !d.Use
	a.handle(NetworkJoinNote{Draft: d})
	if !a.st.Network.Join.Link {
		t.Error("the invite of the link isn't said to come from outside any more")
	}
	d.Invite = l.invite(t, network.RoleServer).Link
	a.handle(NetworkJoinNote{Draft: d})
	if a.st.Network.Join.Link {
		t.Error("the page still says that a link from outside brought this invite")
	}
}

// invitesOnDisk are the files of invites that a keeps, with their secrets.
func invitesOnDisk(t *testing.T, a *app) []string {
	t.Helper()
	at, err := filepath.Glob(filepath.Join(a.networkAt, "*", "*", "invites", "*"))
	must(t, err)
	more, err := filepath.Glob(filepath.Join(a.networkAt, "*", "*", "*", "invites", "*"))
	must(t, err)
	return append(at, more...)
}

// The computer that made the invite, whose hub knows of open invites in memory
// alone, is closed and opened while its question is up. It asks again, with the same
// words, and the answer, or Cancel on the other one, does what it always does.
// Nothing of the invite is kept then.
func TestTheQuestionComesAgainAfterARestart(t *testing.T) {
	for how, ends := range map[string]func(t *testing.T, a, b *app, words string){
		"the words": func(t *testing.T, a, b *app, words string) {
			a.handle(AskAnswered{ID: letInAsked(a).ID, Yes: true, Answers: []string{words}})
			waitAll(t, "it to be in", func() bool { return b.st.Network.In && len(a.net.roster.Devices) == 2 && a.net.busy == "" }, a, b)
		},
		"none of these": func(t *testing.T, a, b *app, _ string) {
			a.handle(AskAnswered{ID: letInAsked(a).ID})
			waitAll(t, "the no", func() bool { return b.net.m == nil && b.st.Network.Problem != "" }, a, b)
		},
		"Cancel there": func(t *testing.T, a, b *app, _ string) {
			b.handle(NetworkCancelJoin{})
			waitAll(t, "the question to go", func() bool { return !asksToLetIn(a) && !b.net.leaving }, a, b)
		},
	} {
		t.Run(how, func(t *testing.T) {
			a, b := wordsJoin(t, NetworkJoin{Passphrase: "four small boats", Use: true})
			words := b.st.Network.Join.Words
			c := stepsAgain(t, a)
			c.secrets = a.secrets
			waitAll(t, "the question again", func() bool { return asksToLetIn(c) }, c, b)
			if q := letInAsked(c); !slices.Contains(q.Words, words) || !b.st.Network.Joining {
				t.Fatalf("%q on the one that joins, and it asks %+v", words, q)
			}
			if c.st.Network.Invite.Link != "" {
				t.Error("the invite is shown still, and is used up")
			}
			ends(t, c, b, words)
			waitAll(t, "the invite to be forgotten", func() bool { return len(invitesOnDisk(t, c)) == 0 }, c, b)
			d := stepsAgain(t, c)
			end := time.Now().Add(3 * joinAskEvery)
			waitAll(t, "a moment", func() bool { return time.Now().After(end) }, d, b)
			if asksToLetIn(d) {
				t.Error("answered, it asks once more after the next restart")
			}
		})
	}
}

// Closed and opened before anybody used it, the invite is there again, and still lets
// a computer ask. One that ran out meanwhile is gone.
func TestAnOpenInviteIsThereAfterARestart(t *testing.T) {
	a := stepsApp(t)
	toShare(t, a)
	madeBySteps(t, a)
	a.handle(NetworkCodeSaved{})
	inv := inviteFrom(t, a, network.RoleServer)
	old := inv.Invite
	old.Secret, old.Expires = bytes.Repeat([]byte{7}, 32), time.Now().Add(-time.Minute).Unix()
	must(t, a.net.m.Store.AddInvite(old))
	c := stepsAgain(t, a)
	if got := c.st.Network.Invite.Link; got != inv.Link {
		t.Fatalf("the page has %q, not %q", got, inv.Link)
	}
	if at := invitesOnDisk(t, c); len(at) != 1 {
		t.Errorf("kept: %v", at)
	}
	// Its hub, which is told of the invite again, lets the new one ask.
	waitFor(t, c, "its hub to run again", func() bool { return c.hub.srv != nil })
	in := make(chan error, 1)
	go func() {
		for end := time.Now().Add(15 * time.Second); ; time.Sleep(20 * time.Millisecond) {
			_, err := netmember.Join(t.Context(), netTemp(t), netmember.JoinRequest{Link: inv.Link, DeviceName: "cabin"}, time.Now())
			if err == nil || time.Now().After(end) {
				in <- err
				return
			}
		}
	}()
	waitFor(t, c, "the question", func() bool { return asksToLetIn(c) })
	must(t, <-in)
}

// Two kakels that know the words, and an invite whose word of them was taken out on
// its way: the one that made it asks about the words all the same, and the other says
// what to choose then.
func TestANewKakelIsNotCalledOlder(t *testing.T) {
	a := stepsApp(t)
	toShare(t, a)
	madeBySteps(t, a)
	a.handle(NetworkCodeSaved{})
	inv := inviteFrom(t, a, network.RoleServer).Invite
	inv.Words = false
	b := joiner(t)
	b.handle(NetworkJoin{Invite: inv.String()})
	waitAll(t, "the question", func() bool { return asksToLetIn(a) && b.st.Network.Joining }, a, b)
	if q := letInAsked(a); len(q.Words) != 3 || len(q.Facts) != 0 {
		t.Errorf("it asks %+v", q)
	}
	if w := b.st.Network.Join.Words; w != "" {
		t.Errorf("the one that joins shows %q, with an invite that says nothing of words", w)
	}
}

// With the firewall's question up as well, as on Windows, each is answered for itself,
// in any order.
func TestTheWordsBesideAnotherQuestion(t *testing.T) {
	onNets(t, lanNet{Addr: netip.MustParseAddr("127.0.0.1"), Prefix: netip.MustParsePrefix("127.0.0.0/8"), Key: "home", Known: true})
	was := lanExplains
	lanExplains = true
	t.Cleanup(func() { lanExplains = was })
	for name, wordsFirst := range map[string]bool{"words first": true, "firewall first": false} {
		t.Run(name, func(t *testing.T) {
			a := stepsApp(t)
			toShare(t, a)
			madeBySteps(t, a)
			a.handle(NetworkCodeSaved{})
			waitFor(t, a, "the network it is on", func() bool { return len(a.net.lan.nets) == 1 && a.serving.server != nil })
			a.handle(NetworkHome{On: true})
			waitFor(t, a, "the firewall's question", func() bool { return firewallAsked(a).ID != 0 })
			b := joiner(t)
			b.handle(NetworkJoin{Invite: inviteFrom(t, a, network.RoleServer).Link})
			waitAll(t, "the question", func() bool { return asksToLetIn(a) && b.st.Network.Joining }, a, b)
			if a.st.Asks[0].ID != firewallAsked(a).ID {
				t.Fatalf("the firewall's isn't the first: %+v", a.st.Asks)
			}
			in := func() {
				a.handle(AskAnswered{ID: letInAsked(a).ID, Yes: true, Answers: []string{b.st.Network.Join.Words}})
				waitAll(t, "it to be in", func() bool { return b.st.Network.In && len(a.net.roster.Devices) == 2 }, a, b)
			}
			if wordsFirst {
				in()
			}
			a.handle(AskAnswered{ID: firewallAsked(a).ID})
			waitAll(t, "the firewall's question to go", func() bool { return firewallAsked(a).ID == 0 }, a, b)
			if !wordsFirst {
				if !asksToLetIn(a) || len(a.net.roster.Devices) != 1 {
					t.Fatal("the firewall's no answered the question with the words")
				}
				in()
			}
		})
	}
}

// The computer that made the invite, with the hub on it, is off as the join is
// cancelled, so it isn't told. Back on, its hub takes the same invite once more. The
// computer that joins then must not show words that its question doesn't have: to the
// user that says somebody is in between.
func TestTheSameInviteAfterACancelTheHubMissed(t *testing.T) {
	a, b := wordsJoin(t, NetworkJoin{Passphrase: "four small boats", Use: true})
	was := netmember.WithdrawFor(time.Nanosecond) // it doesn't hear of it later either
	t.Cleanup(func() { netmember.WithdrawFor(was) })
	link := b.net.info.Joining.Invite
	netEnds(a)
	b.handle(NetworkCancelJoin{})
	waitAll(t, "the cancel", func() bool { return b.net.m == nil && !b.net.leaving }, b)
	c := stepsAgain(t, a)
	c.secrets = a.secrets
	waitAll(t, "the question again", func() bool { return asksToLetIn(c) }, c, b)
	for end := time.Now().Add(15 * time.Second); !b.st.Network.Joining && time.Now().Before(end); {
		b.handle(NetworkJoin{Invite: link, Use: true})
		waitAll(t, "an answer", func() bool { return b.net.busy == "" }, c, b)
		if strings.Contains(b.st.Network.Problem, "used already") || strings.Contains(b.st.Network.Problem, "was cancelled") {
			return // refused in words: that is fine
		}
	}
	if !b.st.Network.Joining {
		t.Fatalf("it can't join: %s", b.st.Network.Problem)
	}
	end := time.Now().Add(10 * joinAskEvery)
	waitAll(t, "a moment", func() bool { return time.Now().After(end) }, c, b)
	words := b.st.Network.Join.Words
	for _, w := range letInAsked(c).Words {
		if w == words {
			return
		}
	}
	t.Errorf("the one that joins shows %q, and the other asks about %q", words, letInAsked(c).Words)
}

// The hub is away for a moment as the join is cancelled, as while kakel starts again
// there. That holds nobody up here, and the other computer hears of it once it is back.
func TestACancelWaitsForTheHub(t *testing.T) {
	a, b := wordsJoin(t, NetworkJoin{Passphrase: "four small boats", Use: true})
	netEnds(a)
	began := time.Now()
	b.handle(NetworkCancelJoin{})
	waitAll(t, "the cancel", func() bool { return b.net.m == nil && !b.net.leaving }, b)
	if took := time.Since(began); took > 3*time.Second {
		t.Errorf("it is cancelled here after %s", took)
	}
	told := b.join.told
	select {
	case <-told.over:
		t.Fatal("it gave up telling the other at once")
	default:
	}
	c := stepsAgain(t, a)
	c.secrets = a.secrets
	waitAll(t, "the other one to hear of it", func() bool { return isOver(told) }, c, b)
	waitAll(t, "the question to go", func() bool { return !asksToLetIn(c) && len(invitesOnDisk(t, c)) == 0 }, c, b)
	for _, n := range b.st.Notices {
		if strings.Contains(n.Title, "cancelled here") {
			t.Errorf("it says that the other may still ask: %s", n.Body)
		}
	}
}

func isOver(w *withdrawing) bool {
	select {
	case <-w.over:
		return true
	default:
		return false
	}
}

// Telling of a cancelled join ends as a new join starts, and as kakel does.
func TestTellingOfACancelEnds(t *testing.T) {
	was := netmember.WithdrawFor(time.Hour)
	t.Cleanup(func() { netmember.WithdrawFor(was) })
	for how, ends := range map[string]func(a, b *app, link string){
		"a new join":       func(_, b *app, link string) { b.handle(NetworkJoin{Invite: link, Use: true}) },
		"the end of kakel": func(_, b *app, _ string) { b.join.told.end() },
	} {
		t.Run(how, func(t *testing.T) {
			a, b := wordsJoin(t, NetworkJoin{Passphrase: "four small boats", Use: true})
			link := b.net.info.Joining.Invite
			netEnds(a)
			b.handle(NetworkCancelJoin{})
			waitAll(t, "the cancel", func() bool { return b.net.m == nil && !b.net.leaving }, b)
			told := b.join.told
			ends(a, b, link)
			waitAll(t, "it to end", func() bool { return isOver(told) }, b)
		})
	}
}

// One let in and removed again before it heard that it was let in, as the
// recovery sheet does to a computer that joined while its list was read, leaves
// the network, and its user is told that it was removed, and by whom: not that
// nobody let it in.
func TestOneRemovedBeforeItHeardIsTold(t *testing.T) {
	for _, sheet := range []bool{false, true} {
		t.Run(map[bool]string{false: "admin", true: "sheet"}[sheet], func(t *testing.T) {
			l := startNetLaptop(t)
			b := netApp(t)
			inv := l.invite(t, network.RoleServer)
			b.handle(NetworkJoin{Invite: inv.Link})
			waitFor(t, b, "the join", func() bool { return b.st.Network.Joining })
			var e network.Enrolment
			waitFor(t, b, "the enrolment", func() bool {
				got, ok, err := l.enrolment(t.Context(), inv.Invite.ID())
				e = got
				return err == nil && ok
			})
			// The one that joins doesn't ask how its join stands meanwhile.
			b.net.mu.Lock()
			err := l.approve(t.Context(), e)
			if err == nil {
				rq := netmember.RemoveRequest{Device: e.Device.ID, Admin: l.admin}
				if sheet {
					rq = netmember.RemoveRequest{Device: e.Device.ID, Code: &l.code}
				}
				_, err = l.m.Remove(t.Context(), rq)
			}
			b.net.mu.Unlock()
			if err != nil {
				t.Fatal(err)
			}
			waitFor(t, b, "the join to end", func() bool { return !b.st.Network.Joining && b.net.m == nil })
			// Who removed it: the recovery sheet, or another kakel.
			by := map[bool]string{false: "Another kakel of yours", true: "The recovery sheet removed it"}[sheet]
			if !slices.ContainsFunc(b.st.Notices, func(n Notice) bool {
				return n.Kind == NoticeFailed && n.Title == "This kakel was removed from Home" && strings.Contains(n.Body, "new invite") &&
					strings.HasPrefix(n.Body, by)
			}) {
				t.Fatalf("its user is told %+v", b.st.Notices)
			}
			if p := b.st.Network.Problem; !strings.Contains(p, "was removed from Home") {
				t.Errorf("the page says %q", p)
			}
		})
	}
}

// After a join that nobody let in, the form's error goes as another invite is
// pasted, and the notice of it goes once a join works (#475).
func TestAJoinThatWorksTakesTheOldErrorAway(t *testing.T) {
	a, b := wordsJoin(t, NetworkJoin{Passphrase: "four small boats", Use: true})
	a.handle(AskAnswered{ID: letInAsked(a).ID})
	waitAll(t, "the one that asked to hear", func() bool { return !b.st.Network.Joining && b.st.Network.Problem != "" && !b.net.leaving }, a, b)
	if !slices.ContainsFunc(b.st.Notices, func(n Notice) bool { return n.Key == joinFailedKey && n.Kind == NoticeFailed }) {
		t.Fatalf("no notice says that it wasn't let in: %+v", b.st.Notices)
	}
	link := inviteFrom(t, a, network.RoleAdmin).Link
	b.handle(NetworkJoinNote{Draft: JoinDraft{Invite: link, Use: true}})
	if p := b.st.Network.Problem; p != "" {
		t.Errorf("with another invite pasted, the form says %q", p)
	}
	in := NetworkJoin{Invite: link, Use: true}
	if b.st.Network.Join.Pass {
		in.Passphrase = "four small boats"
	}
	b.handle(in)
	waitAll(t, "the question", func() bool { return asksToLetIn(a) && b.st.Network.Joining }, a, b)
	a.handle(AskAnswered{ID: letInAsked(a).ID, Yes: true, Answers: []string{b.st.Network.Join.Words}})
	waitAll(t, "the notice taken away", func() bool {
		return slices.ContainsFunc(b.st.Notices, func(n Notice) bool { return n.Key == joinFailedKey && n.Close })
	}, a, b)
}
