package app

import (
	"os"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/marrasen/kakel/serve"
	"github.com/marrasen/kakel/settings"
)

// nameOf is what the share with id is called now, after the window
// heard of the last change.
func nameOf(t *testing.T, a *app, id string) string {
	t.Helper()
	a.showServing()
	sh, ok := a.settings.Share(id)
	if !ok {
		t.Fatalf("no share %s", id)
	}
	return sh.Name
}

// titleAs gives the pane title as its program would. On Windows a
// terminal's shell sets a title of its own as it starts; the test waits
// for that first, so it cannot land after and rename the share under the test.
func titleAs(t *testing.T, a *app, pane, title string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		waitFor(t, a, "the shell's own title", func() bool {
			for _, p := range a.st.Panes {
				if p.ID == pane {
					return p.Kind != KindTerminal || p.shell != ""
				}
			}
			return true
		})
	}
	a.setTitle(pane, title)
}

// addShare adds a share with no name, and returns its id.
func addShare(t *testing.T, a *app) string {
	t.Helper()
	a.handle(AddShare{})
	shares := a.settings.Shares()
	return shares[len(shares)-1].ID
}

// A share made with no name is Share and the lowest number free, and
// keeps its number when one before it goes.
func TestAShareWithNoNameIsShareN(t *testing.T) {
	a, _ := shareApp(t)
	one, two := addShare(t, a), addShare(t, a)
	if got := nameOf(t, a, one); got != "Share 1" {
		t.Errorf("the first share is %q", got)
	}
	if got := nameOf(t, a, two); got != "Share 2" {
		t.Errorf("the second share is %q", got)
	}
	a.handle(RemoveShare{ID: one})
	if got := nameOf(t, a, two); got != "Share 2" {
		t.Errorf("the second share became %q when the first went", got)
	}
	three := addShare(t, a)
	if got := nameOf(t, a, three); got != "Share 1" {
		t.Errorf("a share made after is %q, want the number free", got)
	}
	i := -1
	for n, st := range a.st.Sharing.Shares {
		if st.ID == three {
			i = n
		}
	}
	if i < 0 || !a.st.Sharing.Shares[i].NameMade || a.st.Sharing.Shares[i].MadeName != "Share 1" {
		t.Errorf("the pane is told %+v", a.st.Sharing.Shares)
	}
}

// A made-up name follows what the share gives and to whom, and its
// pane's title.
func TestAMadeNameFollowsTheSettings(t *testing.T) {
	a, bob := shareApp(t)
	id := addShare(t, a)
	pane := a.st.Panes[0].ID
	win, _ := a.paneWin(pane)
	titleAs(t, a, pane, "log")
	edit := func(f func(*settings.Share)) { a.handle(EditShare{ID: id, Edit: f}) }

	edit(func(sh *settings.Share) {
		sh.What.Items = []settings.ShareItem{{Kind: settings.ItemWindow, ID: itoa(win)}}
	})
	if got := nameOf(t, a, id); got != `Window "log"` {
		t.Errorf("a share of a window is %q", got)
	}
	edit(func(sh *settings.Share) {
		sh.What.Items = []settings.ShareItem{{Kind: settings.ItemPane, ID: pane}}
	})
	if got := nameOf(t, a, id); got != `"log"` {
		t.Errorf("a share of a pane here is %q", got)
	}
	titleAs(t, a, pane, "make test")
	if got := nameOf(t, a, id); got != `"make test"` {
		t.Errorf("the pane retitled, the share is %q", got)
	}
	edit(func(sh *settings.Share) {
		sh.What.Items = append(sh.What.Items,
			settings.ShareItem{Kind: settings.ItemFolder, Path: "/home/anna/Downloads"},
			settings.ShareItem{Kind: settings.ItemFolder, Path: `C:\Users\anna\Music\`})
	})
	if got := nameOf(t, a, id); got != `"make test" and 2 more` {
		t.Errorf("a share of three things is %q", got)
	}
	edit(func(sh *settings.Share) { sh.What.Items = sh.What.Items[1:] })
	if got := nameOf(t, a, id); got != `Folder "Downloads" and 1 more` {
		t.Errorf("a share of folders is %q", got)
	}
	edit(func(sh *settings.Share) { sh.What.Items = sh.What.Items[1:] })
	if got := nameOf(t, a, id); got != `Folder "Music"` {
		t.Errorf("a share of a folder is %q", got)
	}

	// One known person and no other way in.
	a.handle(AddPerson{Text: authorizedLine(bob.PublicKey(), "Bob from work"), Share: id})
	edit(func(sh *settings.Share) { sh.Who = settings.ShareWho{People: sh.Who.People} })
	if got := nameOf(t, a, id); got != `Folder "Music" for Bob` {
		t.Errorf("a share for Bob alone is %q", got)
	}
	edit(func(sh *settings.Share) { sh.Who.Links = true })
	if got := nameOf(t, a, id); got != `Folder "Music"` {
		t.Errorf("a share for Bob and links is %q", got)
	}

	// Everything, twice: the share named Everything holds that name, so
	// these are Everything 2 and Everything 3.
	edit(func(sh *settings.Share) { sh.What = settings.ShareWhat{Everything: true} })
	other := addShare(t, a)
	a.handle(EditShare{ID: other, Edit: func(sh *settings.Share) { sh.What = settings.ShareWhat{Everything: true} }})
	if got := nameOf(t, a, id); got != "Everything 2" {
		t.Errorf("a share of everything is %q", got)
	}
	if got := nameOf(t, a, other); got != "Everything 3" {
		t.Errorf("a second share of everything is %q", got)
	}
	// Nothing picked again: a number, the lowest free.
	edit(func(sh *settings.Share) { sh.What = settings.ShareWhat{} })
	if got := nameOf(t, a, id); got != "Share 1" {
		t.Errorf("a share of nothing is %q", got)
	}
	// The other keeps its number, as no change to one share renames
	// another.
	if got := nameOf(t, a, other); got != "Everything 3" {
		t.Errorf("the other share of everything became %q", got)
	}
}

// A made-up name stays as it is from the first time somebody joins, and
// after kakel starts again; a name typed is kept, and cleared, the
// name made up comes back.
func TestAMadeNameFreezesWhenSomeoneJoins(t *testing.T) {
	a, bob := shareApp(t)
	pane := a.st.Panes[0].ID
	titleAs(t, a, pane, "log")
	id := portShare(t, a, "", bob)
	if got := nameOf(t, a, id); got != `Window "log"` {
		t.Fatalf("the share is %q", got)
	}
	w, err := dialShare(t, a, a.shares.runs[id].addr, "", bob)
	if err != nil {
		t.Fatalf("Bob could not get in: %v", err)
	}
	t.Cleanup(func() { _ = w.Close() })
	waitFor(t, a, "Bob in the share", func() bool { return len(a.shares.clients) == 1 })
	if made, frozen := a.settings.ShareNameMade(id); !made || !frozen {
		t.Fatalf("with Bob in, the name is made %v, frozen %v", made, frozen)
	}
	titleAs(t, a, pane, "make test")
	a.handle(EditShare{ID: id, Edit: func(sh *settings.Share) { sh.Who.Ask = true }})
	if got := nameOf(t, a, id); got != `Window "log"` {
		t.Errorf("with Bob in, the share was renamed %q", got)
	}
	if len(a.shares.clients) != 1 {
		t.Fatalf("Bob was put out by the change: %+v", a.st.Notices)
	}
	_ = w.Close()
	waitFor(t, a, "Bob gone", func() bool { return len(a.shares.clients) == 0 })
	if got := nameOf(t, a, id); got != `Window "log"` {
		t.Errorf("Bob gone, the share was renamed %q", got)
	}

	// kakel again: the file read afresh.
	again, err := settings.Load(a.settings.Path())
	if err != nil {
		t.Fatal(err)
	}
	if sh, _ := again.Share(id); sh.Name != `Window "log"` {
		t.Errorf("read again, the share is %q", sh.Name)
	}
	if made, frozen := again.ShareNameMade(id); !made || !frozen {
		t.Errorf("read again, the name is made %v, frozen %v", made, frozen)
	}

	// Typed, it is kept; cleared, the frozen name is back.
	a.handle(RenameShare{ID: id, Name: "Pairing"})
	a.handle(EditShare{ID: id, Edit: func(sh *settings.Share) { sh.What = settings.ShareWhat{Everything: true} }})
	if got := nameOf(t, a, id); got != "Pairing" {
		t.Errorf("a typed name became %q", got)
	}
	a.handle(RenameShare{ID: id, Name: " "})
	if got := nameOf(t, a, id); got != `Window "log"` {
		t.Errorf("the typed name cleared, the share is %q", got)
	}
}

// A name typed is never replaced, and cleared, the name is made up
// again from what the share is now.
func TestATypedNameIsKept(t *testing.T) {
	a, _ := shareApp(t)
	a.handle(AddShare{Name: "Pairing with Bob"})
	shares := a.settings.Shares()
	id := shares[len(shares)-1].ID
	a.handle(EditShare{ID: id, Edit: func(sh *settings.Share) { sh.What = settings.ShareWhat{Everything: true} }})
	if got := nameOf(t, a, id); got != "Pairing with Bob" {
		t.Errorf("a typed name became %q", got)
	}
	a.handle(RenameShare{ID: id, Name: ""})
	if got := nameOf(t, a, id); got != "Everything 2" {
		t.Errorf("the name cleared, the share is %q", got)
	}
	a.handle(RenameShare{ID: id, Name: "Everything 2"})
	a.handle(EditShare{ID: id, Edit: func(sh *settings.Share) { sh.What = settings.ShareWhat{} }})
	if got := nameOf(t, a, id); got != "Everything 2" {
		t.Errorf("a name typed the same as the one made up became %q", got)
	}
}

// Each agent share has a name of its own: Agent, Agent 2 and on, then
// after the panes it has; the first agent call freezes it.
func TestAgentSharesGetNamesOfTheirOwn(t *testing.T) {
	a, _ := shareApp(t)
	var ids []string
	for range 3 {
		sh, err := a.settings.AddAgentShare()
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, sh.ID)
	}
	want := []string{"Agent", "Agent 2", "Agent 3"}
	for i, id := range ids {
		if got := nameOf(t, a, id); got != want[i] {
			t.Errorf("agent share %d is %q, want %q", i, got, want[i])
		}
	}
	pane := a.st.Panes[0].ID
	titleAs(t, a, pane, "make test")
	for _, id := range ids[:2] {
		a.handle(EditShare{ID: id, Edit: func(sh *settings.Share) {
			sh.What.Items = []settings.ShareItem{{Kind: settings.ItemPane, ID: pane}}
		}})
	}
	if got := nameOf(t, a, ids[0]); got != `Agent: "make test"` {
		t.Errorf("an agent share of a pane is %q", got)
	}
	if got := nameOf(t, a, ids[1]); got != `Agent 2: "make test"` {
		t.Errorf("a second agent share of the pane is %q", got)
	}
	// The third keeps its number, though Agent came free.
	if got := nameOf(t, a, ids[2]); got != "Agent 3" {
		t.Errorf("an agent share of nothing is %q", got)
	}
	a.freezeShareName(ids[2])
	a.handle(EditShare{ID: ids[2], Edit: func(sh *settings.Share) {
		sh.What.Items = []settings.ShareItem{{Kind: settings.ItemPane, ID: pane}}
	}})
	if got := nameOf(t, a, ids[2]); got != "Agent 3" {
		t.Errorf("frozen, the agent share became %q", got)
	}
}

// An agent's first call freezes its share's name.
func TestAnAgentsCallFreezesItsSharesName(t *testing.T) {
	a, _ := shareApp(t)
	a.handle(NewAgentShare{Pane: a.st.Panes[0].ID})
	shares := a.settings.AgentShares()
	if len(shares) == 0 {
		t.Fatalf("no agent share made: %+v", a.st.Notices)
	}
	id := shares[len(shares)-1].ID
	code := ""
	for _, sh := range a.st.Agents {
		if sh.ID == id {
			code = sh.Code
		}
	}
	if made, frozen := a.settings.ShareNameMade(id); !made || frozen {
		t.Fatalf("before a call, the name is made %v, frozen %v", made, frozen)
	}
	c, _ := dial(t, a, code)
	t.Cleanup(func() { _ = c.Close() })
	if made, frozen := a.settings.ShareNameMade(id); !made || !frozen {
		t.Errorf("after a call, the name is made %v, frozen %v", made, frozen)
	}
}

// A share keeps its number when another share changes: a share that
// falls back to Share and a number steps round the numbers others have.
func TestAShareKeepsItsNumberWhenAnotherChanges(t *testing.T) {
	a, _ := shareApp(t)
	one := addShare(t, a)
	a.handle(EditShare{ID: one, Edit: func(sh *settings.Share) { sh.What = settings.ShareWhat{Everything: true} }})
	if got := nameOf(t, a, one); got != "Everything 2" {
		t.Fatalf("the first share is %q", got)
	}
	two := addShare(t, a)
	if got := nameOf(t, a, two); got != "Share 1" {
		t.Fatalf("the second share is %q", got)
	}
	a.handle(EditShare{ID: one, Edit: func(sh *settings.Share) { sh.What = settings.ShareWhat{} }})
	if got := nameOf(t, a, two); got != "Share 1" {
		t.Errorf("the second share became %q when the first changed", got)
	}
	if got := nameOf(t, a, one); got != "Share 2" {
		t.Errorf("the first share, back to nothing, is %q", got)
	}
}

// A numbered name stays put too: when an earlier share starts giving
// the same pane, it takes a number of its own, and the two after it
// keep theirs. The number goes on the kind, not after the quotes.
func TestANumberedNameStaysPut(t *testing.T) {
	a, _ := shareApp(t)
	pane := a.st.Panes[0].ID
	win, _ := a.paneWin(pane)
	titleAs(t, a, pane, "make test")
	ids := []string{addShare(t, a), addShare(t, a), addShare(t, a)}
	give := func(id string) {
		a.handle(EditShare{ID: id, Edit: func(sh *settings.Share) {
			sh.What.Items = []settings.ShareItem{{Kind: settings.ItemWindow, ID: itoa(win)}}
		}})
	}
	give(ids[1])
	give(ids[2])
	if got := nameOf(t, a, ids[1]); got != `Window "make test"` {
		t.Fatalf("the second share is %q", got)
	}
	if got := nameOf(t, a, ids[2]); got != `Window 2 "make test"` {
		t.Fatalf("the third share is %q", got)
	}
	give(ids[0])
	for i, want := range []string{`Window 3 "make test"`, `Window "make test"`, `Window 2 "make test"`} {
		if got := nameOf(t, a, ids[i]); got != want {
			t.Errorf("share %d is %q, want %q", i, got, want)
		}
	}
}

// A number goes on what kind of thing a name names.
func TestWithNumber(t *testing.T) {
	for base, want := range map[string]string{
		"Everything":                    "Everything 2",
		"Agent":                         "Agent 2",
		`Agent: "make test"`:            `Agent 2: "make test"`,
		`Window "log"`:                  `Window 2 "log"`,
		`Folder "Downloads" and 1 more`: `Folder 2 "Downloads" and 1 more`,
		`"make test"`:                   `"make test" (2)`,
		`"make test" for Anna`:          `"make test" for Anna (2)`,
	} {
		if got := withNumber(base, 2); got != want {
			t.Errorf("withNumber(%q) is %q, want %q", base, got, want)
		}
	}
}

// A typed name cleared while a guest is in gives a made-up name that is
// frozen at once: it does not follow the settings under the guest.
func TestAClearedNameWithAGuestInIsFrozen(t *testing.T) {
	a, bob := shareApp(t)
	pane := a.st.Panes[0].ID
	titleAs(t, a, pane, "log")
	id := portShare(t, a, "", bob)
	a.handle(RenameShare{ID: id, Name: "Pairing"})
	w, err := dialShare(t, a, a.shares.runs[id].addr, "", bob)
	if err != nil {
		t.Fatalf("Bob could not get in: %v", err)
	}
	t.Cleanup(func() { _ = w.Close() })
	waitFor(t, a, "Bob in the share", func() bool { return len(a.shares.clients) == 1 })
	a.handle(RenameShare{ID: id, Name: ""})
	if got := nameOf(t, a, id); got != `Window "log"` {
		t.Fatalf("the name cleared, the share is %q", got)
	}
	if made, frozen := a.settings.ShareNameMade(id); !made || !frozen {
		t.Errorf("cleared with Bob in, the name is made %v, frozen %v", made, frozen)
	}
	titleAs(t, a, pane, "make test")
	if got := nameOf(t, a, id); got != `Window "log"` {
		t.Errorf("with Bob in, the share was renamed %q", got)
	}

	// Bob gone, the share remembers he was in: typed and cleared again,
	// the name made up then is frozen.
	_ = w.Close()
	waitFor(t, a, "Bob gone", func() bool { return len(a.shares.clients) == 0 })
	a.handle(RenameShare{ID: id, Name: "Pairing"})
	a.handle(RenameShare{ID: id, Name: ""})
	if got := nameOf(t, a, id); got != `Window "log"` {
		t.Errorf("typed and cleared after Bob left, the share is %q", got)
	}
	if made, frozen := a.settings.ShareNameMade(id); !made || !frozen {
		t.Errorf("after Bob left, the name is made %v, frozen %v", made, frozen)
	}
}

// A share whose name was typed when a guest joined freezes the name
// made up when the typed one is cleared, though nobody is in by then.
func TestATypedNameRemembersAJoin(t *testing.T) {
	a, _ := shareApp(t)
	a.handle(AddShare{Name: "Pairing"})
	shares := a.settings.Shares()
	id := shares[len(shares)-1].ID
	a.freezeShareName(id)
	a.handle(EditShare{ID: id, Edit: func(sh *settings.Share) { sh.What = settings.ShareWhat{Everything: true} }})
	a.handle(RenameShare{ID: id, Name: ""})
	if got := nameOf(t, a, id); got != "Everything 2" {
		t.Fatalf("cleared, the share is %q", got)
	}
	if made, frozen := a.settings.ShareNameMade(id); !made || !frozen {
		t.Errorf("cleared, the name is made %v, frozen %v", made, frozen)
	}
}

// A guest only waiting to be let in does not freeze the name: turned
// away, the name goes on following the settings. Let in, it freezes.
func TestAKnockDoesNotFreeze(t *testing.T) {
	a, bob := shareApp(t)
	pane := a.st.Panes[0].ID
	titleAs(t, a, pane, "log")
	id := portShare(t, a, "", bob)
	a.handle(EditShare{ID: id, Edit: func(sh *settings.Share) { sh.Who.Ask = true }})
	knock := func() (*serve.Window, Ask) {
		w, err := dialShare(t, a, a.shares.runs[id].addr, "", bob)
		if err != nil {
			t.Fatalf("Bob could not knock: %v", err)
		}
		var q Ask
		waitFor(t, a, "the user asked about Bob", func() bool {
			i := slices.IndexFunc(a.st.Asks, func(q Ask) bool { return strings.Contains(q.Title, "asks to join") })
			if i >= 0 {
				q = a.st.Asks[i]
			}
			return i >= 0
		})
		return w, q
	}
	w, q := knock()
	if made, frozen := a.settings.ShareNameMade(id); !made || frozen {
		t.Errorf("with Bob waiting, the name is made %v, frozen %v", made, frozen)
	}
	a.handle(AskAnswered{ID: q.ID, Yes: false})
	// The no reaches the server by way of the app's loop: wait for it
	// to hang up on Bob. Closed before that, his seat would only be
	// away, still asked about, and his next knock would take it over and
	// be sent away by this no, never asked about itself.
	gone := make(chan struct{})
	go func() {
		_ = w.Wait()
		close(gone)
	}()
	waitFor(t, a, "Bob sent away", func() bool {
		select {
		case <-gone:
			return true
		default:
			return false
		}
	})
	waitFor(t, a, "Bob gone", func() bool { return len(a.shares.clients) == 0 })
	titleAs(t, a, pane, "make test")
	if got := nameOf(t, a, id); got != `Window "make test"` {
		t.Errorf("Bob turned away, the share is %q", got)
	}

	_, q = knock()
	a.handle(AskAnswered{ID: q.ID, Yes: true})
	waitFor(t, a, "Bob let in", func() bool {
		_, frozen := a.settings.ShareNameMade(id)
		return frozen
	})
	titleAs(t, a, pane, "log")
	if got := nameOf(t, a, id); got != `Window "make test"` {
		t.Errorf("with Bob let in, the share was renamed %q", got)
	}
}

// A pane retitled writes the settings only when a share's made-up name
// changes with it.
func TestARetitleWritesOnlyANewName(t *testing.T) {
	a, _ := shareApp(t)
	pane := a.st.Panes[0].ID
	titleAs(t, a, pane, "log")
	id := addShare(t, a)
	a.handle(EditShare{ID: id, Edit: func(sh *settings.Share) {
		sh.What.Items = []settings.ShareItem{{Kind: settings.ItemPane, ID: pane}}
	}})
	if got := nameOf(t, a, id); got != `"log"` {
		t.Fatalf("the share is %q", got)
	}
	file := func() os.FileInfo {
		fi, err := os.Stat(a.settings.Path())
		if err != nil {
			t.Fatal(err)
		}
		return fi
	}
	before := file()
	titleAs(t, a, pane, "log")
	if other := a.st.Panes[len(a.st.Panes)-1].ID; other != pane {
		titleAs(t, a, other, "something else")
	}
	if !os.SameFile(before, file()) {
		t.Errorf("a retitle that renames no share wrote the settings")
	}
	titleAs(t, a, pane, "make test")
	if os.SameFile(before, file()) {
		t.Errorf("a retitle that renames a share did not write the settings")
	}
}

// A share frozen at a made-up name keeps it under a typed name through a
// second join: cleared after, it goes back to the name the guest saw.
func TestASecondJoinKeepsTheFrozenName(t *testing.T) {
	a, bob := shareApp(t)
	pane := a.st.Panes[0].ID
	titleAs(t, a, pane, "log")
	id := portShare(t, a, "", bob)
	join := func() {
		w, err := dialShare(t, a, a.shares.runs[id].addr, "", bob)
		if err != nil {
			t.Fatalf("Bob could not get in: %v", err)
		}
		waitFor(t, a, "Bob in the share", func() bool { return len(a.shares.clients) == 1 })
		_ = w.Close()
		waitFor(t, a, "Bob gone", func() bool { return len(a.shares.clients) == 0 })
	}
	join()
	a.handle(RenameShare{ID: id, Name: "Pairing"})
	join()
	titleAs(t, a, pane, "make test")
	a.handle(RenameShare{ID: id, Name: ""})
	if got := nameOf(t, a, id); got != `Window "log"` {
		t.Errorf("cleared after a second join, the share is %q", got)
	}
	if made, frozen := a.settings.ShareNameMade(id); !made || !frozen {
		t.Errorf("cleared, the name is made %v, frozen %v", made, frozen)
	}
}

// A name cleared with a guest in is numbered before it is frozen: the
// share nobody touched keeps its name.
func TestClearingANameRenamesNoOtherShare(t *testing.T) {
	a, bob := shareApp(t)
	titleAs(t, a, a.st.Panes[0].ID, "log")
	one := portShare(t, a, "", bob)
	two := portShare(t, a, "", bob)
	if got := nameOf(t, a, one); got != `Window "log"` {
		t.Fatalf("the first share is %q", got)
	}
	if got := nameOf(t, a, two); got != `Window 2 "log"` {
		t.Fatalf("the second share is %q", got)
	}
	a.handle(RenameShare{ID: two, Name: "Pairing"})
	if _, err := dialShare(t, a, a.shares.runs[two].addr, "", bob); err != nil {
		t.Fatalf("Bob could not get in: %v", err)
	}
	waitFor(t, a, "Bob in the share", func() bool { return len(a.shares.clients) == 1 })
	a.handle(RenameShare{ID: two, Name: ""})
	if got := nameOf(t, a, one); got != `Window "log"` {
		t.Errorf("the share nobody touched became %q", got)
	}
	if got := nameOf(t, a, two); got != `Window 2 "log"` {
		t.Errorf("the share cleared is %q", got)
	}
	if made, frozen := a.settings.ShareNameMade(two); !made || !frozen {
		t.Errorf("cleared with Bob in, the name is made %v, frozen %v", made, frozen)
	}
}

// A numbered name with no kind keeps its number when the name without
// one comes free, as Share and a number does.
func TestANumberStaysWhenTheNameComesFree(t *testing.T) {
	a, _ := shareApp(t)
	pane := a.st.Panes[0].ID
	titleAs(t, a, pane, "make test")
	one, two := addShare(t, a), addShare(t, a)
	for _, id := range []string{one, two} {
		a.handle(EditShare{ID: id, Edit: func(sh *settings.Share) {
			sh.What.Items = []settings.ShareItem{{Kind: settings.ItemPane, ID: pane}}
		}})
	}
	if got := nameOf(t, a, two); got != `"make test" (2)` {
		t.Fatalf("the second share is %q", got)
	}
	a.handle(EditShare{ID: one, Edit: func(sh *settings.Share) { sh.What = settings.ShareWhat{Everything: true} }})
	if got := nameOf(t, a, one); got != "Everything 2" {
		t.Errorf("the first share is %q", got)
	}
	if got := nameOf(t, a, two); got != `"make test" (2)` {
		t.Errorf("the second share became %q when the first changed", got)
	}
}

// A high number stays put when shares before it are removed: with six
// shares of one window, removing the middle four leaves the last one
// still Window 6.
func TestAHighNumberStaysWhenOthersAreRemoved(t *testing.T) {
	a, _ := shareApp(t)
	pane := a.st.Panes[0].ID
	win, _ := a.paneWin(pane)
	titleAs(t, a, pane, "log")
	var ids []string
	for range 6 {
		id := addShare(t, a)
		a.handle(EditShare{ID: id, Edit: func(sh *settings.Share) {
			sh.What.Items = []settings.ShareItem{{Kind: settings.ItemWindow, ID: itoa(win)}}
		}})
		ids = append(ids, id)
	}
	if got := nameOf(t, a, ids[5]); got != `Window 6 "log"` {
		t.Fatalf("the sixth share is %q", got)
	}
	for _, id := range ids[1:5] {
		a.handle(RemoveShare{ID: id})
	}
	if got := nameOf(t, a, ids[5]); got != `Window 6 "log"` {
		t.Errorf("the sixth share became %q when the others were removed", got)
	}
}

// Only base with a whole number from 2 counts as numbered.
func TestIsNumbered(t *testing.T) {
	for _, c := range []struct {
		name, base string
		want       bool
	}{
		{`Window 6 "log"`, `Window "log"`, true},
		{`Window 40 "log"`, `Window "log"`, true},
		{`Window 1 "log"`, `Window "log"`, false},
		{`Window 06 "log"`, `Window "log"`, false},
		{`Window x "log"`, `Window "log"`, false},
		{`Window "log"`, `Window "log"`, false},
		{"Agent 9", "Agent", true},
		{`Agent 9: "make test"`, `Agent: "make test"`, true},
		{`"make test" (12)`, `"make test"`, true},
		{`"make test" ()`, `"make test"`, false},
	} {
		if got := isNumbered(c.name, c.base); got != c.want {
			t.Errorf("isNumbered(%q, %q) is %v, want %v", c.name, c.base, got, c.want)
		}
	}
}
