package app

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/driver"
	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/gunimtest"

	"github.com/marrasen/kakel/screen"
	"github.com/marrasen/kakel/serve"
)

// A terminal another kakel opens here starts with its prompt once, at
// the top, though that kakel's pane lays out, smaller than the screen
// sent to it, before the screen reaches it, and grows after: with a real
// bash, which draws its prompt again at each size (#577).
func TestATerminalOpenedFromAfarShowsItsPromptOnce(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("no bash here")
	}
	a, win := servedApp(t)
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, ".bashrc"), []byte("PS1='robin@desk:\\w\\$ '\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// Ubuntu's own bash.bashrc prints a hint about sudo before the first prompt, where this file isn't
	if err := os.WriteFile(filepath.Join(home, ".hushlogin"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	a.nextShell = []string{bash, "-i"}
	var far *screen.Shell
	asAgent(t, a, func() {
		sess, err := win.Open(screen.Cols, screen.Rows, func(serve.Attached) {})
		if err != nil {
			t.Fatal(err)
		}
		far = screen.Open(sess, a.palette, screen.Hooks{Output: func() {}})
		// Laid out there before anything came
		far.Resize(120, 12)
	})
	defer far.Close()
	prompts := func() int { return strings.Count(far.T.AllText(), "robin@desk:") }
	waitFor(t, a, "the prompt there", func() bool { return prompts() > 0 })
	far.Resize(140, 45)
	// bash draws its prompt again at the new size, a moment after
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		select {
		case f := <-a.events:
			f()
		case <-time.After(10 * time.Millisecond):
		}
	}
	lines := strings.Split(far.T.AllText(), "\n")
	if prompts() != 1 || !strings.HasPrefix(lines[0], "robin@desk:") {
		t.Fatalf("there, the terminal reads:\n%s", strings.Join(lines[:min(len(lines), 20)], "\n"))
	}
}

// A terminal another kakel opens while kakel here is only in the tray
// opens in a window that doesn't show here, and the tray says who opened
// it.
func TestATerminalOpenedFromAfarInTheTrayIsHidden(t *testing.T) {
	a, win := servedApp(t)
	n := &notes{}
	a.traySet = n.tray(&fakeTray{})
	a.publish()
	hidden := 0
	a.openWindow = func(*gunim.Window, geom.Point, geom.Size, *driver.Placement) (gunim.Client, *gunim.Window, error) {
		t.Error("a window opened on this screen")
		return gunim.Client{}, nil, errors.New("not here")
	}
	a.openHidden = func(_ *gunim.Window, _ geom.Point, s geom.Size, _ *driver.Placement) (gunim.Client, *gunim.Window, error) {
		hidden++
		return gunimtest.New(t, s, nil).Client(), nil, nil
	}
	for _, w := range a.liveWins() {
		for _, p := range a.panesIn(w) {
			a.remove(p.ID)
		}
		a.letWindowGo(w)
	}
	var sess io.ReadWriteCloser
	var err error
	asAgent(t, a, func() { sess, err = win.Open(80, 24, func(serve.Attached) {}) })
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sess.Close() }()
	waitFor(t, a, "the terminal in a hidden window", func() bool {
		a.settle()
		return len(a.st.Panes) == 1 && a.ownerOf(a.st.Panes[0].ID) != nil && a.ownerOf(a.st.Panes[0].ID).hidden
	})
	// Not in the network, it is called what its connection calls it
	if hidden != 1 || len(n.said) != 1 || !strings.HasPrefix(n.said[0], "laptop opened a window here") {
		t.Fatalf("opened hidden %d, the tray said %q", hidden, n.said)
	}
}
