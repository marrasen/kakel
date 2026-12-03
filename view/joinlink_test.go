package view

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/gunimtest"
	gi "github.com/marrasen/gunim/input"
	"github.com/marrasen/gunim/widget"

	"github.com/marrasen/kakel/app"
	"github.com/marrasen/kakel/guestconn"
	"github.com/marrasen/kakel/relay"
)

// shareLink is a whole link to a share on relay.example.com.
func shareLink(t *testing.T) string {
	t.Helper()
	key, err := guestconn.NewKey()
	if err != nil {
		t.Fatal(err)
	}
	return "https://relay.example.com/s/" + relay.NewShareID() + "/#" + key.String()
}

// A share link typed in the launcher is one line, which joins it.
func TestTheLauncherJoinsASharedWindow(t *testing.T) {
	l, w := launcherStage(t)
	link := shareLink(t)
	w.Input(gi.TextInput{Text: link})
	w.Frame(time.Second / 60)
	if len(l.found) != 1 {
		t.Fatalf("the launcher lists %d lines", len(l.found))
	}
	if title, note := l.line(l.found[0]); title != "Join Shared Window" || note != "on relay.example.com" {
		t.Fatalf("the line is %q %q", title, note)
	}
	w.Input(gi.KeyPress{Key: gi.KeyEnter})
	w.Frame(time.Second / 60)
	if in := next(t, w); in != (app.JoinShare{Link: link}) {
		t.Fatalf("Enter sent %#v", in)
	}
}

// A share link typed in the palette is a line of its own, first, which
// joins it.
func TestThePaletteJoinsASharedWindow(t *testing.T) {
	win, _, _ := windowStage(t)
	link := shareLink(t)
	items := win.palette.Typed(link)
	if len(items) != 1 || items[0].Title != "Join Shared Window" || items[0].Detail != "on relay.example.com" {
		t.Fatalf("the palette offers %+v", items)
	}
	if in := win.palette.OnPick(len(win.palette.Items), lastUI); in != (app.JoinShare{Link: link}) {
		t.Fatalf("the line picked sent %#v", in)
	}
	if items := win.palette.Typed("https://relay.example.com/k/abc"); len(items) != 0 {
		t.Fatalf("a relay's address offers %+v", items)
	}
}

// A share link pasted as the address of Connect to Another kakel says
// what it is, under the address, folding open, and Connect joins it.
func TestConnectJoinsASharedWindow(t *testing.T) {
	win, _, _ := windowStage(t)
	win.connectWindowDialog(lastUI)
	settle()
	d := win.dialog
	addr := fieldsIn(d.Body)[0]
	lastUI.Focus(addr)
	link := shareLink(t)
	lastWindow.Input(gi.TextInput{Text: link})
	var folds []*widget.Fold
	walkNodes(d.Body, func(n gunim.Node) {
		if f, ok := n.(*widget.Fold); ok {
			folds = append(folds, f)
		}
	})
	if len(folds) == 0 || !folds[0].Open() {
		t.Fatal("nothing says what the link is")
	}
	dir := os.Getenv("KAKEL_SHOTS")
	for i := range 12 {
		frames(1)
		if dir != "" && i%3 == 0 {
			gunimtest.WritePNG(t, filepath.Join(dir, "connect-join-"+strconv.Itoa(i)+".png"), gunimtest.Pixels(t, lastWindow))
		}
	}
	settle()
	if dir != "" {
		gunimtest.WritePNG(t, filepath.Join(dir, "connect-join.png"), gunimtest.Pixels(t, lastWindow))
	}
	if why := d.Check(); why != "" {
		t.Fatalf("Connect is held back: %s", why)
	}
	if in := d.OnAccept(lastUI); in != (app.JoinShare{Link: link}) {
		t.Fatalf("Connect sent %#v", in)
	}
}

// A second link pasted over the first cross-fades the words under the
// address.
func TestConnectCrossFadesASecondLink(t *testing.T) {
	win, _, _ := windowStage(t)
	win.connectWindowDialog(lastUI)
	settle()
	d := win.dialog
	addr := fieldsIn(d.Body)[0]
	lastUI.Focus(addr)
	lastWindow.Input(gi.TextInput{Text: shareLink(t)})
	settle()
	var pages *widget.Pages
	walkNodes(d.Body, func(n gunim.Node) {
		if p, ok := n.(*widget.Pages); ok {
			pages = p
		}
	})
	if pages == nil {
		t.Fatal("no words under the address")
	}
	first := pages.Page()
	other := strings.Replace(shareLink(t), "relay.example.com", "other.example.com", 1)
	// Pasted over the first, selected whole.
	addr.Select(0, len([]rune(addr.Text())))
	lastWindow.Input(gi.TextInput{Text: other})
	frames(2)
	if l, ok := pages.Page().(*widget.Label); !ok || pages.Page() == first || !strings.Contains(l.Text, "other.example.com") {
		t.Fatalf("the words are %v", pages.Page())
	}
	if lastUI.Presence(first) != gunim.Exiting {
		t.Error("the first words went at once")
	}
}

// The card asking about a guest says what program it came with as that
// program's word: kakel's or the browser's.
func TestTheGuestsProgramIsItsWord(t *testing.T) {
	for about, want := range map[string]string{
		"":                       "Program not said",
		"kakel v0.12.2 on Linux": "kakel v0.12.2 on Linux, as the guest's kakel says",
		"Firefox on Linux":       "Firefox on Linux, as the browser says",
	} {
		if got := guestAbout(about); got != want {
			t.Errorf("%q reads %q", about, got)
		}
	}
}
