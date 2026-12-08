package app

import (
	"testing"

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
	a.setTitle(pane, "log")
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
	a.setTitle(pane, "make test")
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

	// Everything, twice: the second gets a number.
	edit(func(sh *settings.Share) { sh.What = settings.ShareWhat{Everything: true} })
	other := addShare(t, a)
	a.handle(EditShare{ID: other, Edit: func(sh *settings.Share) { sh.What = settings.ShareWhat{Everything: true} }})
	if got := nameOf(t, a, id); got != "Everything" {
		t.Errorf("a share of everything is %q", got)
	}
	if got := nameOf(t, a, other); got != "Everything 2" {
		t.Errorf("a second share of everything is %q", got)
	}
	// Nothing picked again: a number, the lowest free.
	edit(func(sh *settings.Share) { sh.What = settings.ShareWhat{} })
	if got := nameOf(t, a, id); got != "Share 1" {
		t.Errorf("a share of nothing is %q", got)
	}
	if got := nameOf(t, a, other); got != "Everything" {
		t.Errorf("the only share of everything is %q", got)
	}
}

// A made-up name stays as it is from the first time somebody joins, and
// after kakel starts again; a name typed is kept, and cleared, the
// name made up comes back.
func TestAMadeNameFreezesWhenSomeoneJoins(t *testing.T) {
	a, bob := shareApp(t)
	pane := a.st.Panes[0].ID
	a.setTitle(pane, "log")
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
	a.setTitle(pane, "make test")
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
	if got := nameOf(t, a, id); got != "Everything" {
		t.Errorf("the name cleared, the share is %q", got)
	}
	a.handle(RenameShare{ID: id, Name: "Everything"})
	a.handle(EditShare{ID: id, Edit: func(sh *settings.Share) { sh.What = settings.ShareWhat{} }})
	if got := nameOf(t, a, id); got != "Everything" {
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
	a.setTitle(pane, "make test")
	for _, id := range ids[:2] {
		a.handle(EditShare{ID: id, Edit: func(sh *settings.Share) {
			sh.What.Items = []settings.ShareItem{{Kind: settings.ItemPane, ID: pane}}
		}})
	}
	if got := nameOf(t, a, ids[0]); got != `Agent: "make test"` {
		t.Errorf("an agent share of a pane is %q", got)
	}
	if got := nameOf(t, a, ids[1]); got != `Agent: "make test" 2` {
		t.Errorf("a second agent share of the pane is %q", got)
	}
	if got := nameOf(t, a, ids[2]); got != "Agent" {
		t.Errorf("an agent share of nothing is %q", got)
	}
	a.freezeShareName(ids[2])
	a.handle(EditShare{ID: ids[2], Edit: func(sh *settings.Share) {
		sh.What.Items = []settings.ShareItem{{Kind: settings.ItemPane, ID: pane}}
	}})
	if got := nameOf(t, a, ids[2]); got != "Agent" {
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
