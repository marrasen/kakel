package view

import (
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/geom"
	gi "github.com/marrasen/gunim/input"
	"github.com/marrasen/gunim/widget"

	"github.com/marrasen/kakel/app"
	"github.com/marrasen/kakel/network"
)

// joinOf is Settings › Network on a kakel in no network and with no secrets, with
// invite in Join a network.
func joinOf(invite string) app.State {
	st := phonesState()
	st.Network = app.NetworkState{Join: app.NetJoin{Fills: 1, Pass: true, Draft: app.JoinDraft{Invite: invite, Use: true},
		Machines: []app.NetStepMachine{{ID: "m1", Name: "web", Target: "robin@web.example.com"}, {ID: "m2", Name: "media-server", Target: "robin@10.0.0.30"}}}}
	return st
}

// waitingOf is the same one waiting to be let in, with words to show.
func waitingOf(words string) app.State {
	st := phonesState()
	st.Network = app.NetworkState{Joining: true, Name: "Home", Role: "admin", Fingerprint: "SHA256:+RtslJ1/QDKa7W648MCaX/ebMkBI8mQtc8PPkx4sWbE",
		KeysKept: "in the system keyring", Join: app.NetJoin{Fills: 1, Words: words, Until: time.Date(2026, 12, 12, 14, 20, 0, 0, time.Local)}}
	return st
}

// joinField is the field of the page shown with placeholder.
func joinField(t *testing.T, tab *networkTab, placeholder string) *widget.TextField {
	t.Helper()
	var found *widget.TextField
	walkNodes(tab.pages, func(n gunim.Node) {
		if f, ok := n.(*widget.TextField); ok && f.Placeholder == placeholder {
			found = f
		}
	})
	if found == nil {
		t.Fatalf("there is no field %q", placeholder)
	}
	return found
}

func typeJoin(t *testing.T, tab *networkTab, placeholder, text string) {
	t.Helper()
	f := joinField(t, tab, placeholder)
	f.SetText(text, lastUI)
	f.OnChange(text, lastUI)
}

// joinButton is the button of the page shown called label.
func joinButton(t *testing.T, tab *networkTab, label string) *widget.Button {
	t.Helper()
	var found *widget.Button
	walkNodes(tab.pages, func(n gunim.Node) {
		if b, ok := n.(*widget.Button); ok && b.Label == label {
			found = b
		}
	})
	if found == nil {
		t.Fatalf("there is no button %q", label)
	}
	return found
}

const inviteField = "The line, kakel://network…"

// Join waits for an invite that is good and a passphrase typed twice, and then
// sends all of it at once. What was picked is kept as it is picked.
func TestJoinInOnePage(t *testing.T) {
	tab, _ := stepsWindow(t, joinOf(""))
	join := joinButton(t, tab, "Join")
	if !join.Disabled || join.Why != "Paste the invite first." {
		t.Fatalf("with no invite: %v, %q", join.Disabled, join.Why)
	}
	typeJoin(t, tab, inviteField, "home")
	if !join.Disabled || !strings.Contains(join.Why, "not an invite") {
		t.Errorf("with another text: %v, %q", join.Disabled, join.Why)
	}
	link := testInviteUntil(network.RoleAdmin, 0x11, time.Now().Add(time.Minute))
	typeJoin(t, tab, inviteField, link)
	settle()
	if !strings.Contains(openTexts(tab.pages), "An invite to Home for a laptop or desktop, good until") {
		t.Errorf("the page says:\n%s", openTexts(tab.pages))
	}
	if !join.Disabled || join.Why != "Type a passphrase first." {
		t.Errorf("with no passphrase: %v, %q", join.Disabled, join.Why)
	}
	typeJoin(t, tab, "Passphrase", "four small boats")
	typeJoin(t, tab, "Passphrase again", "four small goats")
	if !join.Disabled {
		t.Error("two passphrases that differ go")
	}
	typeJoin(t, tab, "Passphrase again", "four small boats")
	walkNodes(tab.pages, func(n gunim.Node) {
		if c, ok := n.(*widget.Checkbox); ok && c.Label == "media-server" {
			c.SetChecked(false, lastUI)
			c.OnChange(false, lastUI)
		}
	})
	noted := stepIntents()
	if d, ok := noted[len(noted)-1].(app.NetworkJoinNote); !ok || !slices.Equal(d.Draft.Unshared, []string{"m2"}) || d.Draft.Invite != link {
		t.Errorf("kept last: %+v", noted[len(noted)-1])
	}
	if join.Disabled {
		t.Fatalf("it doesn't go: %q", join.Why)
	}
	want := app.NetworkJoin{Invite: link, Passphrase: "four small boats", Use: true, Unshared: []string{"m2"}}
	if got := join.OnClick(lastUI); !reflect.DeepEqual(got, want) {
		t.Errorf("Join sends %+v", got)
	}
}

// With secrets there is no passphrase to choose, and with an invite for a server
// neither that nor machines to share.
func TestJoinAsksOnlyWhatItNeeds(t *testing.T) {
	link := testInviteUntil(network.RoleAdmin, 0x11, time.Now().Add(time.Minute))
	st := joinOf(link)
	tab, publish := stepsWindow(t, st)
	const pass, share = "Passphrase for your secrets", "Share these machines"
	if said := openTexts(tab.pages); !strings.Contains(said, pass) || !strings.Contains(said, share) {
		t.Fatalf("the page says:\n%s", said)
	}
	st.Network.Join.Pass = false
	publish(st)
	settle()
	if said := openTexts(tab.pages); strings.Contains(said, pass) || !strings.Contains(said, share) {
		t.Errorf("with secrets:\n%s", said)
	}
	if b := joinButton(t, tab, "Join"); b.Disabled {
		t.Errorf("with secrets it doesn't go: %q", b.Why)
	}
	st.Network.Join.Pass = true
	publish(st)
	typeJoin(t, tab, inviteField, testInviteUntil(network.RoleServer, 0x22, time.Now().Add(time.Minute)))
	settle()
	if said := openTexts(tab.pages); strings.Contains(said, pass) || strings.Contains(said, share) || !strings.Contains(said, "Let my other computers use this one") &&
		!strings.Contains(said, "What does this computer share?") {
		t.Errorf("as a server:\n%s", said)
	}
	if b := joinButton(t, tab, "Join"); b.Disabled {
		t.Errorf("as a server it doesn't go: %q", b.Why)
	}
}

// A link from outside says so, Cancel stops the asking, and what went wrong is on
// the page with what was typed still there.
func TestJoinWhileItAsksAndAfter(t *testing.T) {
	link := testInviteUntil(network.RoleAdmin, 0x11, time.Now().Add(time.Minute))
	st := joinOf(link)
	st.Network.Join.Pass, st.Network.Join.Link = false, true
	tab, publish := stepsWindow(t, st)
	if said := openTexts(tab.pages); !strings.Contains(said, "Join only a network of your own") {
		t.Errorf("a link from outside:\n%s", said)
	}
	st.Network.Busy, st.Network.Join.Asking = "Reaching Home…", true
	publish(st)
	settle()
	if b := joinButton(t, tab, "Join"); !b.Disabled {
		t.Error("Join goes twice")
	}
	if got := joinButton(t, tab, "Cancel").OnClick(lastUI); got != (app.NetworkCancelJoin{}) {
		t.Errorf("Cancel sends %+v", got)
	}
	st.Network.Busy, st.Network.Join.Asking = "", false
	st.Network.Problem, st.Network.Form, st.Network.Problems = "Home didn't answer.", "join", 1
	publish(st)
	settle()
	if said := openTexts(tab.pages); !strings.Contains(said, "Home didn't answer.") || joinField(t, tab, inviteField).Text() != link {
		t.Errorf("nothing answered:\n%s", said)
	}
	if got := joinButton(t, tab, "Cancel").OnClick(lastUI); got != nil || tab.want(st.Network) != ntOutside {
		t.Errorf("Cancel sends %+v, and shows %q", got, tab.want(st.Network))
	}
}

// The waiting page shows the four words, and the fingerprint only where the other
// kakel doesn't know them.
func TestWaitingShowsTheWordsOrTheKey(t *testing.T) {
	st := waitingOf("anchor lemon quiet stone")
	tab, publish := stepsWindow(t, st)
	if said := openTexts(tab.pages); !strings.Contains(said, "anchor lemon quiet stone") || strings.Contains(said, st.Network.Fingerprint) {
		t.Errorf("with words:\n%s", said)
	}
	openSection(t, tab, "Device key")
	settle()
	if said := openTexts(tab.pages); !strings.Contains(said, st.Network.Fingerprint) {
		t.Errorf("the key isn't under Device key:\n%s", said)
	}
	publish(waitingOf(""))
	settle()
	if said := openTexts(tab.pages); !strings.Contains(said, "SHA256:") || strings.Contains(said, "four words") {
		t.Errorf("with an older kakel:\n%s", said)
	}
}

// wordsAsk is the question whether to let a laptop in.
func wordsAsk() app.Ask {
	return app.Ask{ID: 7, Title: "Let robin-laptop in?", Icon: "key-round", No: "None of these",
		Text:  "It asks to join Home as a laptop or desktop, with the invite you made at 14:05. Which four words does robin-laptop show?",
		Words: []string{"candle orbit maple fence", "anchor lemon quiet stone", "velvet harbor tulip engine"}}
}

// A stray Enter or Escape lets nobody in: the words are picked by a click, or by
// Tab to them. The words picked are the answer.
func TestTheWordsArePickedOnPurpose(t *testing.T) {
	for how, c := range map[string]struct {
		keys []gi.KeyPress
		want app.AskAnswered
	}{
		"Enter":  {[]gi.KeyPress{{Key: gi.KeyEnter}}, app.AskAnswered{ID: 7}},
		"Space":  {[]gi.KeyPress{{Key: gi.KeySpace}}, app.AskAnswered{ID: 7}},
		"Escape": {[]gi.KeyPress{{Key: gi.KeyEscape}}, app.AskAnswered{ID: 7}},
		"Tab, Tab, Enter": {[]gi.KeyPress{{Key: gi.KeyTab}, {Key: gi.KeyTab}, {Key: gi.KeyEnter}},
			app.AskAnswered{ID: 7, Yes: true, Answers: []string{"anchor lemon quiet stone"}}},
	} {
		t.Run(how, func(t *testing.T) {
			_, _, publish := windowStageOf(t, geom.Sz(1000, 800))
			st := joinOf("")
			st.Asks = []app.Ask{wordsAsk()}
			publish(st)
			settle()
			drain()
			if got := focusedName(); got != "None of these" {
				t.Fatalf("the keyboard is at %q", got)
			}
			for _, k := range c.keys {
				lastWindow.Input(k)
				frames(1)
				lastWindow.Input(gi.KeyRelease{Key: k.Key})
				frames(1)
			}
			settle()
			got := stepIntents()
			i := slices.IndexFunc(got, func(in any) bool { _, ok := in.(app.AskAnswered); return ok })
			if i < 0 || !reflect.DeepEqual(got[i], c.want) {
				t.Errorf("it answers %+v", got)
			}
		})
	}
}

// A computer with no machine saved is asked for none, in Join and in Create.
func TestSharingWithNoMachineSaved(t *testing.T) {
	join := joinOf("")
	join.Network.Join.Machines = nil
	create := stepsOf(app.StepShare)
	create.Network.Steps.Machines = nil
	for name, st := range map[string]app.State{"join": join, "create": create} {
		tab, _ := stepsWindow(t, st)
		if said := openTexts(tab.pages); !strings.Contains(said, "What does this computer share?") ||
			strings.Contains(said, "Share these machines") {
			t.Errorf("%s says:\n%s", name, said)
		}
	}
}
