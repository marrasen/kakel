package e2e_test

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"
)

// titled names the terminal in front of window id, as a program in it
// does, and waits for its tab to say so.
func (k *kakel) titled(id, title string) {
	k.t.Helper()
	k.prompt(id)
	k.intoTerminal(id)
	k.retitle(id, title)
}

// titledIn names the terminal under the tab tab picks in window id, as
// titled does, with a click into it first.
func (k *kakel) titledIn(id string, tab match, title string) {
	k.t.Helper()
	t := k.find(id, "the pane's tab", tab)
	k.await("the pane's prompt", func() string {
		st := k.state()
		for _, p := range st.Panes {
			if strconv.Itoa(p.Window) == id && p.Title == t.Name && strings.HasSuffix(strings.TrimSpace(p.Screen), "$") {
				return ""
			}
		}
		return "no prompt yet"
	})
	under := t
	under.Bounds.Min.Y, under.Bounds.Max.Y = t.Bounds.Max.Y+80, t.Bounds.Max.Y+120
	k.clickAt(id, under)
	k.retitle(id, title)
}

// retitle names the terminal with the keyboard in window id.
func (k *kakel) retitle(id, title string) {
	k.t.Helper()
	k.typeUntil(id, fmt.Sprintf("printf '\\033]0;%s\\007'\r", title), func() bool { return k.shows(id, named("tab", title), 0) })
	k.find(id, "the tab "+title, named("tab", title))
}

// prompt waits for the terminal in front of window id to show the
// shell's prompt, and the window to show the pane's tab, as a person
// sees it there before typing.
func (k *kakel) prompt(id string) {
	k.t.Helper()
	var title string
	k.await("the shell's prompt in window "+id, func() string {
		st := k.state()
		var focus string
		for _, p := range st.Panes {
			if strconv.Itoa(p.Window) == id && p.Kind == "" && p.ID == st.Focus[id] {
				focus, title = p.Screen, p.Title
				for _, line := range strings.Split(p.Screen, "\n") {
					if strings.HasSuffix(strings.TrimSpace(line), "$") {
						return ""
					}
				}
			}
		}
		return fmt.Sprintf("the pane in front shows %q", focus)
	})
	k.find(id, "the tab "+title, func(n node) bool { return n.shown() && named("tab", title)(n) })
}

// intoTerminal clicks in the middle of window id, where its one
// terminal is, so what is typed goes there. It clicks the middle of the
// whole window: clickAt would click a tall node's top row, the title
// bar's.
func (k *kakel) intoTerminal(id string) {
	k.t.Helper()
	root := k.find(id, "the window", func(n node) bool { return n.Role == "window" })
	k.clickPoint(id, (root.Bounds.Min.X+root.Bounds.Max.X)/2, (root.Bounds.Min.Y+root.Bounds.Max.Y)/2)
}

// twoWindows has the kakel's first window hold the terminal alpha, and
// a second window of its own the terminal beta, as a person opens them:
// a new tab, moved to a new window. It returns the windows.
func (k *kakel) twoWindows() (first, second string) {
	k.t.Helper()
	first = k.front()
	k.titled(first, "alpha")
	k.command(first, "New Tab")
	k.find(first, "a second tab", func(n node) bool { return n.shown() && n.Role == "tab" && n.Name != "alpha" })
	k.command(first, "Move Tab to New Window")
	k.await("a second window", func() string {
		for _, w := range k.windows() {
			if w.ID != first {
				second = w.ID
				return ""
			}
		}
		return "one window is open"
	})
	k.titled(second, "beta")
	return first, second
}

// sharing opens the Sharing pane from window id, and returns the window
// it is in.
func (k *kakel) sharing(id string) string {
	k.t.Helper()
	k.command(id, "Sharing")
	sp, _ := k.findAny("the Sharing pane", named("button", "Add a share"))
	return sp
}

// addRelay adds the world's relay in the Sharing pane, in window sp, as
// a person pastes the URL that kakel -relay printed.
func (k *kakel) addRelay(sp string) {
	k.t.Helper()
	k.click(sp, "Relays", named("list item", "Relays"))
	k.click(sp, "the relay's URL field", starting("text field", "Paste https://"))
	k.typeIn(sp, k.w.relay)
	k.click(sp, "Add", named("button", "Add"))
	k.find(sp, "the relay listed", named("button", "Remove relay"))
}

// newShareForLinks presses + under Shares in the Sharing pane, in window
// sp, and sets the share up as scenario 1 says, naming nothing: through
// the relay, for one-time links, the terminals alpha and beta, from two
// windows, where the guest may type. It leaves the share off, as a new
// one is, and returns the share's id.
func (k *kakel) newShareForLinks(sp string) string {
	k.t.Helper()
	return k.newShareOf(sp, "alpha", "beta")
}

// newShareOf is newShareForLinks of the terminals called panes.
func (k *kakel) newShareOf(sp string, panes ...string) string {
	k.t.Helper()
	before := map[string]bool{}
	for _, sh := range k.state().Shares {
		before[sh.ID] = true
	}
	k.click(sp, "Add a share", named("button", "Add a share"))
	k.find(sp, "the share's page", named("label", "Where they reach it"))
	var id string
	k.await("the share made", func() string {
		for _, sh := range k.state().Shares {
			if !before[sh.ID] {
				id = sh.ID
				return ""
			}
		}
		return "no new share"
	})
	// Its name is left empty, with the name made up for it shown.
	if name := k.find(sp, "the name field", func(n node) bool { return n.shown() && n.Role == "text field" && strings.HasPrefix(n.Name, "Share ") }); name.Value != "" {
		k.t.Errorf("the name field holds %q", name.Value)
	}
	k.tick(sp, "A relay")
	k.tick(sp, "One-time links")
	for _, p := range panes {
		k.tick(sp, p)
	}
	k.click(sp, "Type", named("button", "Type"))
	k.find(sp, "Type picked", func(n node) bool { return named("button", "Type")(n) && n.Checked })
	k.await("the share set up", func() string {
		sh := k.share(id)
		if !sh.Where.OnRelay || !sh.Who.Links || !sh.May.Type || len(sh.What.Items) != len(panes) || sh.What.Everything {
			return fmt.Sprintf("it is %+v", sh)
		}
		return ""
	})
	return id
}

// tick ticks the box labelled label in window sp, unless it is ticked.
func (k *kakel) tick(sp, label string) {
	k.t.Helper()
	box := k.reveal(sp, "the box "+label, named("checkbox", label))
	if box.Checked {
		return
	}
	k.clickAt(sp, box)
	k.find(sp, "the box "+label+" ticked", func(n node) bool { return named("checkbox", label)(n) && n.Checked })
}

// turn turns share id on or off with the switch at the top of its page,
// in window sp, and waits for it to be so.
func (k *kakel) turn(sp, id string, on bool) {
	k.t.Helper()
	if sh := k.share(id); sh.On != on {
		// The switch as the share stands, before it is clicked.
		k.click(sp, "the share's switch", func(n node) bool { return starting("switch", "Turn ")(n) && n.Checked == sh.On })
	}
	k.await(fmt.Sprintf("the share on %v", on), func() string {
		if sh := k.share(id); sh.On != on || sh.Live != on || on && sh.Where.OnRelay && !sh.Reached {
			return fmt.Sprintf("it is on %v, live %v, reached %v", sh.On, sh.Live, sh.Reached)
		}
		return ""
	})
}

// newLink presses New Link on share id's page, in window sp, and reads
// the link off the page. A share that is off New Link turns on, and its
// switch shows it on.
func (k *kakel) newLink(sp, id string) string {
	k.t.Helper()
	was := k.share(id).Link
	k.click(sp, "New Link", func(n node) bool { return named("button", "New Link")(n) && !n.Disabled })
	k.find(sp, "the share's switch on", func(n node) bool { return starting("switch", "Turn ")(n) && n.Checked })
	k.await("the share on", func() string {
		if sh := k.share(id); !sh.On || !sh.Live {
			return fmt.Sprintf("it is on %v, live %v", sh.On, sh.Live)
		}
		return ""
	})
	shown := k.find(sp, "the link on the page", func(n node) bool {
		return n.shown() && strings.Contains(n.Name, "/s/") && strings.HasPrefix(n.Name, "http") && n.Name != was
	})
	// The page shows it whole, as New Link copied it.
	var link string
	k.await("the link copied", func() string {
		st := k.state()
		if !slices.Contains(st.Notices, "Link copied") {
			return fmt.Sprintf("the notices are %q", st.Notices)
		}
		for _, sh := range st.Shares {
			if sh.ID == id {
				link = sh.Link
			}
		}
		return ""
	})
	if shown.Name != link {
		k.t.Fatalf("the page shows the link %q, and the share made %q", shown.Name, link)
	}
	return link
}

// shareIn is share id in st.
func shareIn(st state, id string) (shareState, bool) {
	for _, sh := range st.Shares {
		if sh.ID == id {
			return sh, true
		}
	}
	return shareState{}, false
}

// share is share id as kakel holds it now.
func (k *kakel) share(id string) shareState {
	k.t.Helper()
	for _, sh := range k.state().Shares {
		if sh.ID == id {
			return sh
		}
	}
	k.t.Fatalf("%s has no share %s", k.name, id)
	return shareState{}
}

// paneTitled is the id of the pane called title.
func (k *kakel) paneTitled(title string) string {
	k.t.Helper()
	for _, p := range k.state().Panes {
		if p.Title == title {
			return p.ID
		}
	}
	k.t.Fatalf("%s has no pane %q", k.name, title)
	return ""
}

// screenOf is what pane id shows.
func (k *kakel) screenOf(id string) string {
	k.t.Helper()
	for _, p := range k.state().Panes {
		if p.ID == id {
			return p.Screen
		}
	}
	return ""
}

// allow presses Allow on the question about the guest called who.
func (k *kakel) allow(who string) {
	k.t.Helper()
	win, _ := k.findAny("the question about "+who, func(n node) bool { return n.shown() && strings.Contains(n.Name, "calling themselves "+who) })
	k.click(win, "Allow", named("button", "Allow"))
}

// joinInKakel opens link in a browser on a computer with kakel running,
// presses Open in kakel there, and joins in that kakel as the page hands
// it the link: the system starts kakel with -join and the link, which
// hands it to the kakel running. Host a allows it. It returns that
// kakel, once the share's two panes alpha and beta are listed there.
func (w *world) joinInKakel(a *kakel, link string) *kakel {
	w.t.Helper()
	home := w.newComputer("bo")
	b := w.start("bo's kakel", home)
	p := w.guestWithKakel(link)
	handed := w.openInKakel(p)
	w.hand(home, "-join", handed)
	jw, _ := b.findAny("the question to join", named("button", "Join"))
	name := b.find(jw, "the name", named("text field", "Your name")).Value
	b.click(jw, "Join", named("button", "Join"))
	a.allow(name)
	b.await("the share's panes", func() string {
		st := b.state()
		if len(st.Joined) != 1 || !st.Joined[0].Live || !slices.Contains(st.Joined[0].Panes, "alpha") || !slices.Contains(st.Joined[0].Panes, "beta") {
			return fmt.Sprintf("joined %+v", st.Joined)
		}
		return ""
	})
	return b
}

// pageNow is every choice share page in window sp shows: each box and
// choice, ticked or not, and each field's words; the switch at the top,
// the badges and who is in now left out.
func (k *kakel) pageNow(sp string) []string {
	k.t.Helper()
	var out []string
	for _, n := range k.findAll(sp, func(n node) bool { return true }) {
		switch {
		case n.Role == "checkbox", n.Role == "button" && n.Checked, n.Role == "text field", n.Role == "combo box":
			out = append(out, n.String())
		}
	}
	return out
}

// Scenario 1, a link for a browser: in the Sharing pane, press + under
// Shares, with no name typed. Tick a relay, tick One-time links, pick
// two panes from different windows, set them to Type. Press New Link:
// the link shows on the page. Open it in a browser on another computer
// with no kakel: after Allow, both panes are there and take typing. The
// share is called after its panes, not "Share 1".
func TestALinkForABrowser(t *testing.T) {
	w := newWorld(t)
	a := w.start("kakel", w.newComputer("anna"))
	first, _ := a.twoWindows()
	sp := a.sharing(first)
	a.addRelay(sp)
	id := a.newShareForLinks(sp)
	link := a.newLink(sp, id)

	// On another computer, with no kakel: a browser.
	p := w.guest(link)
	w.join(a, p, "Bo")
	alpha, beta := a.paneTitled("alpha"), a.paneTitled("beta")
	p.Await("both panes", fmt.Sprintf(`["%s", "%s"].every(id => kakelGuest.state().panes.includes(id))`, alpha, beta), longest)
	p.Await("the guest may type", `kakelGuest.state().canType === true`, longest)
	for _, pane := range []struct{ id, title string }{{alpha, "alpha"}, {beta, "beta"}} {
		w.typeAsGuest(p, pane.title, "echo typed-in-"+pane.title+"-$((6*7))\r")
		p.Await("the answer in "+pane.title, fmt.Sprintf(`(kakelGuest.screen(%q) || "").includes("typed-in-%s-42")`, pane.id, pane.title), longest)
		a.await("the answer in kakel's "+pane.title, func() string {
			if sc := a.screenOf(pane.id); !strings.Contains(sc, "typed-in-"+pane.title+"-42") {
				return fmt.Sprintf("it shows %q", sc)
			}
			return ""
		})
	}

	// Called after its panes, not "Share 1".
	sh := a.share(id)
	if sh.Name != `"alpha" and 1 more` || !sh.NameMade {
		t.Errorf("the share is called %q (made up: %v), not after its panes", sh.Name, sh.NameMade)
	}
	if bad := p.Errors(); len(bad) > 0 {
		t.Errorf("the page's errors: %q", bad)
	}
}

// Scenario 2, the same link in kakel: as scenario 1, and the link opened
// on a computer with kakel. The page offers Open in kakel, and the two
// panes land in Machines › Shared with you as ordinary panes.
func TestTheSameLinkInKakel(t *testing.T) {
	w := newWorld(t)
	a := w.start("anna's kakel", w.newComputer("anna"))
	first, _ := a.twoWindows()
	sp := a.sharing(first)
	a.addRelay(sp)
	id := a.newShareForLinks(sp)
	link := a.newLink(sp, id)

	// On a computer with kakel, running.
	b := w.joinInKakel(a, link)
	alpha, beta := a.paneTitled("alpha"), a.paneTitled("beta")
	mw, _ := b.findAny("the Machines tab", named("tab", "Machines"))
	// The pane the host is in opens as Bo is let in: alpha or beta, as
	// Anna's window last used. Bo opens the other from the card.
	opened := b.find(mw, "the host's pane open", func(n node) bool {
		return n.Role == "tab" && (strings.HasPrefix(n.Name, "alpha") || strings.HasPrefix(n.Name, "beta"))
	})
	other := "beta"
	if strings.HasPrefix(opened.Name, "beta") {
		other = "alpha"
	}
	b.click(mw, "the Machines tab", named("tab", "Machines"))
	b.click(mw, other+" on the card", named("label", other))
	var bAlpha, bBeta string
	b.await("both panes open here", func() string {
		bAlpha, bBeta = "", ""
		for _, p := range b.state().Panes {
			switch {
			case p.Joined != "" && p.Title == "alpha":
				bAlpha = p.ID
			case p.Joined != "" && p.Title == "beta":
				bBeta = p.ID
			}
		}
		if bAlpha == "" || bBeta == "" {
			return fmt.Sprintf("alpha is %q and beta %q", bAlpha, bBeta)
		}
		return ""
	})
	// Ordinary panes, as the card lists them: not "open in a tab".
	b.click(mw, "the Machines tab", named("tab", "Machines"))
	b.await("the card to list them open", func() string {
		if n := b.findAll(mw, named("label", "open in a tab")); len(n) > 0 {
			nodes, _ := b.read(mw)
			return "it shows:\n" + said(nodes)
		}
		return ""
	})
	// Bo types in each, in their own kakel, and it is typed in Anna's.
	for _, pane := range []struct{ here, there, title string }{{bAlpha, alpha, "alpha"}, {bBeta, beta, "beta"}} {
		b.click(mw, "the tab "+pane.title, starting("tab", pane.title+" on "))
		b.intoTerminal(mw)
		b.typeUntil(mw, "echo from-bo-in-"+pane.title+"-$((6*7))\r", func() bool {
			return strings.Contains(a.screenOf(pane.there), "from-bo-in-"+pane.title+"-42")
		})
		a.await("Bo's words in "+pane.title, func() string {
			if sc := a.screenOf(pane.there); !strings.Contains(sc, "from-bo-in-"+pane.title+"-42") {
				return fmt.Sprintf("it shows %q", sc)
			}
			return ""
		})
	}
}

// Scenario 3, Off is a pause, and a restart keeps it: turn a share off,
// and the guest is disconnected, and nothing on its page changes. Turn
// it on: the same code, panes and options are back. The same for the
// agent share. Then save a window as a layout, share two of its panes,
// quit kakel and open it again with that layout: the share is on, with
// those two panes, without being touched.
func TestOffIsAPauseAndARestartKeepsIt(t *testing.T) {
	w := newWorld(t)
	aHome := w.newComputer("anna")
	a := w.start("anna's kakel", aHome)
	first, _ := a.twoWindows()
	sp := a.sharing(first)
	a.addRelay(sp)
	id := a.newShareForLinks(sp)
	link := a.newLink(sp, id)
	b := w.joinInKakel(a, link)
	// A code too, for coming back once the link is spent.
	a.tick(sp, "A code")
	a.await("the share's code", func() string {
		if sh := a.share(id); !sh.Who.Code || sh.Code == "" {
			return fmt.Sprintf("it is %+v", sh)
		}
		return ""
	})
	// And the page shows it: under load, a page drawn from the state as
	// it was before the tick can come after it, and untick the box a
	// while (#294).
	a.find(sp, "the box A code ticked", func(n node) bool { return named("checkbox", "A code")(n) && n.Checked })

	// Off: the guest is disconnected, and nothing on the page changes.
	was, page := a.share(id), a.pageNow(sp)
	a.turn(sp, id, false)
	b.await("Bo put out", func() string {
		if st := b.state(); len(st.Joined) != 1 || st.Joined[0].Live {
			return fmt.Sprintf("joined %+v", st.Joined)
		}
		return ""
	})
	a.await("nobody in", func() string {
		if in := a.share(id).In; len(in) > 0 {
			return fmt.Sprintf("in: %+v", in)
		}
		return ""
	})
	samePage(t, "off", page, a.pageNow(sp))
	sameShare(t, "off", was, a.share(id), a.state().Picks[id])

	// On: the same code, panes and options.
	a.turn(sp, id, true)
	samePage(t, "on again", page, a.pageNow(sp))
	now := a.share(id)
	sameShare(t, "on again", was, now, a.state().Picks[id])
	if now.Code != was.Code {
		t.Errorf("on again, the code is %q, not %q", now.Code, was.Code)
	}
	// And Bo gets back in with the same code, which Anna copies for
	// them: the link they came by was for once.
	b.joinByCode(a, sp)

	// The agent share, made from the terminal beta: off and on again.
	beta := a.paneTitled("beta")
	second := strconv.Itoa(a.windowOf(beta))
	a.intoTerminal(second)
	a.command(second, "Share with Agent")
	var agent string
	a.await("an agent share with beta", func() string {
		for _, ag := range a.state().Agents {
			if ag.On && slices.Contains(ag.Panes, beta) && ag.Code != "" {
				agent = ag.ID
				return ""
			}
		}
		return fmt.Sprintf("the agent shares are %+v", a.state().Agents)
	})
	asp, _ := a.findAny("the agent share's page", named("label", "Its code"))
	agentWas, agentPage := a.agent(agent), a.pageNow(asp)
	// An agent comes in with its code, as kakel -mcp on this computer,
	// and reaches beta.
	ag := w.startAgent(aHome)
	betaName := ag.paneIn("beta", agentWas.Code)
	if said, failed := ag.tool("read_pane", map[string]any{"pane": betaName}); failed {
		t.Fatalf("the agent cannot read beta: %q", said)
	}
	a.turnAgent(asp, agent, false)
	samePage(t, "the agent share off", agentPage, a.pageNow(asp))
	if now := a.agent(agent); now.Code != agentWas.Code || !slices.Equal(now.Panes, agentWas.Panes) {
		t.Errorf("off, the agent share is %+v, not %+v", now, agentWas)
	}
	// Off cuts the agent off: its panes are gone, and its code lets it
	// in no more.
	if said, failed := ag.tool("read_pane", map[string]any{"pane": betaName}); !failed {
		t.Errorf("off, the agent still reads beta: %q", said)
	}
	if said, failed := ag.tool("use_session_code", map[string]any{"code": agentWas.Code}); !failed {
		t.Errorf("off, the agent's code still opens %q", said)
	}
	a.turnAgent(asp, agent, true)
	samePage(t, "the agent share on again", agentPage, a.pageNow(asp))
	if now := a.agent(agent); now.Code != agentWas.Code || !slices.Equal(now.Panes, agentWas.Panes) {
		t.Errorf("on again, the agent share is %+v, not %+v", now, agentWas)
	}
	// On again, the same code reaches beta again.
	if said, failed := ag.tool("read_pane", map[string]any{"pane": ag.paneIn("beta", agentWas.Code)}); failed {
		t.Errorf("on again, the agent cannot read beta: %q", said)
	}

	// A window of two panes, saved as a layout.
	// Its tab says who is in it too: "beta, Someone with the code".
	a.click(second, "the tab beta", starting("tab", "beta"))
	a.intoTerminal(second)
	a.command(second, "Split Right")
	a.click(second, "Terminal", named("button", "Terminal"))
	newTab := func(n node) bool {
		return n.shown() && n.Role == "tab" && !strings.HasPrefix(n.Name, "beta") && n.Name != "Split"
	}
	a.titledIn(second, newTab, "gamma")
	a.command(second, "Save Layout")
	a.find(second, "the layout's name asked", func(n node) bool { return n.shown() && n.Role == "dialog" })
	a.click(second, "the layout's name", named("text field", "Name"))
	a.typeIn(second, "work")
	a.click(second, "Save", named("button", "Save"))
	a.await("the layout saved", func() string {
		if st := a.state(); !slices.Contains(st.Layouts, "work") || st.Windows[second] == "" {
			return fmt.Sprintf("the layouts are %q, and the windows' %v", st.Layouts, st.Windows)
		}
		return ""
	})
	a.command(second, "Manage Layouts")
	lw, _ := a.findAny("the layouts", named("switch", "Open at start"))
	a.click(lw, "Open at start", named("switch", "Open at start"))
	a.find(lw, "Open at start on", func(n node) bool { return named("switch", "Open at start")(n) && n.Checked })

	// A share of its two panes, turned on.
	sp, _ = a.findAny("the Sharing pane", named("button", "Add a share"))
	kept := a.newShareOf(sp, "beta", "gamma")
	a.turn(sp, kept, true)
	keptWas := a.share(kept)
	for _, it := range a.state().Picks[kept] {
		if it.Layout == "" || it.Slot == "" {
			t.Errorf("the pick %+v keeps no layout and slot", it)
		}
	}

	// Quit, and start again.
	a.command(first, "Exit")
	qw, _ := a.findAny("Exit kakel?", func(n node) bool { return n.shown() && n.Name == "Exit kakel?" })
	a.click(qw, "Exit", named("button", "Exit"))
	a.ended()
	a = w.start("anna's kakel again", aHome)

	// The share is on, with the layout's two panes, untouched.
	var panes []string
	a.await("the share on, with the layout's panes", func() string {
		st := a.state()
		sh, ok := shareIn(st, kept)
		if !ok || !sh.On || !sh.Live || !sh.Reached {
			return fmt.Sprintf("it is %+v", sh)
		}
		panes = panes[:0]
		for _, it := range st.Picks[kept] {
			if it.Gone {
				return fmt.Sprintf("the pick %+v is not open", it)
			}
			for _, p := range st.Panes {
				if p.ID == it.ID && p.Layout != "" && p.Kind == "" {
					panes = append(panes, p.ID)
				}
			}
		}
		if len(panes) != 2 {
			return fmt.Sprintf("it gives %+v, of the panes %+v", st.Picks[kept], st.Panes)
		}
		return ""
	})
	if now := a.share(kept); now.Where != keptWas.Where || now.Who != keptWas.Who || now.May != keptWas.May || now.Code != keptWas.Code {
		t.Errorf("after the restart, the share is %+v, not %+v", now, keptWas)
	}

	// And it lets a guest into those two panes: a new link, in a browser.
	win := strconv.Itoa(a.windowOf(panes[0]))
	sp = a.sharing(win)
	a.click(sp, "the share's row", named("list item", a.share(kept).Name))
	a.find(sp, "the share's page", named("label", "Where they reach it"))
	p := w.guest(a.newLink(sp, kept))
	w.join(a, p, "Cy")
	p.Await("the layout's two panes, and no other", fmt.Sprintf(`(s => s.panes.length === 2 && ["%s", "%s"].every(id => s.panes.includes(id)))(kakelGuest.state())`, panes[0], panes[1]), longest)
}

// windowOf is the window pane id is in.
func (k *kakel) windowOf(id string) int {
	k.t.Helper()
	for _, p := range k.state().Panes {
		if p.ID == id {
			return p.Window
		}
	}
	k.t.Fatalf("%s has no pane %s", k.name, id)
	return 0
}

// agentShare is an agent share as kakel holds it.
type agentShare = struct {
	ID, Name, Code string
	On             bool
	Panes          []string
}

// agent is agent share id now.
func (k *kakel) agent(id string) agentShare {
	k.t.Helper()
	for _, ag := range k.state().Agents {
		if ag.ID == id {
			return ag
		}
	}
	k.t.Fatalf("%s has no agent share %s", k.name, id)
	return agentShare{}
}

// turnAgent turns agent share id on or off with the switch on its page,
// in window sp.
func (k *kakel) turnAgent(sp, id string, on bool) {
	k.t.Helper()
	if ag := k.agent(id); ag.On != on {
		k.click(sp, "the agent share's switch", func(n node) bool { return starting("switch", "Turn ")(n) && n.Checked == ag.On })
	}
	k.await(fmt.Sprintf("the agent share on %v", on), func() string {
		if ag := k.agent(id); ag.On != on {
			return fmt.Sprintf("it is %+v", ag)
		}
		return ""
	})
}

// samePage checks a share's page shows the same choices when as it did.
func samePage(t *testing.T, when string, was, now []string) {
	t.Helper()
	if !slices.Equal(was, now) {
		t.Errorf("%s, the share's page shows\n%s\nnot\n%s", when, strings.Join(now, "\n"), strings.Join(was, "\n"))
	}
}

// sameShare checks a share keeps all it had but whether it is on.
func sameShare(t *testing.T, when string, was, now shareState, picks []item) {
	t.Helper()
	if now.Name != was.Name || now.Where != was.Where || now.Who != was.Who || now.May != was.May || fmt.Sprint(now.What) != fmt.Sprint(was.What) {
		t.Errorf("%s, the share is %+v, not %+v", when, now, was)
	}
	for _, it := range picks {
		if it.Gone {
			t.Errorf("%s, the pick %+v is gone", when, it)
		}
	}
}

// joinByCode has the kakel that joined host a's share, which put it
// out, join it again by the share's code: Anna presses Copy beside the
// code on the share's page, in window sp, and the text copied is pasted
// into Connect to Another kakel. Anna allows it. It returns once the
// share's panes are back.
func (k *kakel) joinByCode(a *kakel, sp string) {
	k.t.Helper()
	// The Copy beside the code: after the box A code, before New Code,
	// in sight.
	a.reveal(sp, "New Code", named("button", "New Code"))
	var copyCode node
	seen := false
	for _, n := range a.findAll(sp, func(n node) bool { return n.shown() }) {
		switch {
		case named("checkbox", "A code")(n):
			seen = true
		case seen && named("button", "New Code")(n):
			seen = false
		case seen && named("button", "Copy")(n):
			copyCode = n
		}
	}
	if copyCode.Role == "" {
		a.t.Fatalf("%s: no Copy beside the share's code", a.name)
	}
	a.clickAt(sp, copyCode)
	var copied string
	a.await("the code copied", func() string {
		st := a.state()
		if !slices.Contains(st.Notices, "Code copied") || st.Copied == "" {
			return fmt.Sprintf("the notices are %q", st.Notices)
		}
		copied = st.Copied
		return ""
	})
	// Connecting by a code offers the usual keys in ~/.ssh: Bo has one.
	k.sshKey()
	win := k.front()
	k.command(win, "Connect to Another kakel")
	dw, _ := k.findAny("Connect to Another kakel", func(n node) bool { return n.shown() && n.Role == "dialog" && n.Name == "Connect to Another kakel" })
	k.click(dw, "Address", named("text field", "Address"))
	k.typeIn(dw, copied)
	k.find(dw, "the code filled in", func(n node) bool { return named("text field", "Code")(n) && n.Value != "" })
	k.click(dw, "Connect", named("button", "Connect"))
	// Through a relay by a code, the host's key is checked under the
	// code: new to Bo, who trusts it.
	tw, _ := k.findAny("Trust this server?", named("button", "Trust and Connect"))
	k.click(tw, "Trust and Connect", named("button", "Trust and Connect"))
	qw, _ := a.findAny("the question about Bo's kakel", func(n node) bool { return n.shown() && named("button", "Allow")(n) })
	a.click(qw, "Allow", named("button", "Allow"))
	k.await("back in the share", func() string {
		for _, j := range k.state().Joined {
			if j.Live && slices.Contains(j.Panes, "alpha") && slices.Contains(j.Panes, "beta") {
				return ""
			}
		}
		return fmt.Sprintf("joined %+v", k.state().Joined)
	})
}

// sshKey gives the computer k runs on a key in ~/.ssh, as the usual
// keys a connection offers.
func (k *kakel) sshKey() {
	k.t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		k.t.Fatal(err)
	}
	block, err := ssh.MarshalPrivateKey(priv, "")
	if err != nil {
		k.t.Fatal(err)
	}
	dir := filepath.Join(k.home, ".ssh")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		k.t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "id_ed25519"), pem.EncodeToMemory(block), 0o600); err != nil {
		k.t.Fatal(err)
	}
}

// paneIn has the agent use code, and returns the name it is given for
// the pane called title: the name before the colon on its line.
func (ag *agent) paneIn(title, code string) string {
	ag.t.Helper()
	said, failed := ag.tool("use_session_code", map[string]any{"code": code})
	if failed {
		ag.t.Fatalf("the code %s opened nothing: %q", code, said)
	}
	for _, line := range strings.Split(said, "\n") {
		if name, rest, ok := strings.Cut(line, ": "); ok && strings.HasPrefix(rest, title+" ") {
			return name
		}
	}
	ag.t.Fatalf("the code %s gave no pane %s: %q", code, title, said)
	return ""
}
