package app

import (
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"

	"github.com/marrasen/kakel/internal/testhome"
	"github.com/marrasen/kakel/machines"
	"github.com/marrasen/kakel/screen"
	"github.com/marrasen/kakel/settings"
	"github.com/marrasen/kakel/shellsetup"

	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/gunimtest"

	shellfind "github.com/marrasen/kakel/shells"
)

// A new terminal, and a split, run the shell the pane in front runs,
// rather than the default one.
func TestANewTerminalRunsTheShellOfThePaneInFront(t *testing.T) {
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("no sh here")
	}
	w := gunimtest.New(t, geom.Sz(400, 300), nil)
	a := newApp(w.Client(), screen.NewShells())
	a.ctx = t.Context()
	t.Cleanup(func() {
		for len(a.st.Panes) > 0 {
			a.remove(a.st.Panes[0].ID)
		}
	})
	a.found = []shellfind.Shell{{ID: "sh", Title: "Plain Shell", Path: sh}}
	a.nextShell = []string{sh}
	if err := a.openTerminal(Placement{}); err != nil {
		t.Fatal(err)
	}
	first := a.st.Focus
	if err := a.openTerminal(Placement{}); err != nil {
		t.Fatal(err)
	}
	if got := a.argvs[a.st.Focus]; !slices.Equal(got, []string{sh}) {
		t.Fatalf("a new terminal from a pane running %s runs %v", sh, got)
	}
	a.focus(first)
	if err := a.split(SplitPane{}); err != nil {
		t.Fatal(err)
	}
	if got := a.argvs[a.st.Focus]; !slices.Equal(got, []string{sh}) {
		t.Fatalf("a split of a pane running %s runs %v", sh, got)
	}
}

// A shell that names itself by its program's path, as the Command
// Prompt does, shows the shell's name instead.
func TestAShellNamingItselfByItsPathShowsItsName(t *testing.T) {
	w := gunimtest.New(t, geom.Sz(400, 300), nil)
	a := newApp(w.Client(), screen.NewShells())
	cmd := `C:\Windows\System32\cmd.exe`
	a.found = []shellfind.Shell{{ID: "cmd", Title: "Command Prompt", Path: cmd}}
	a.addPane(Pane{ID: "p1", Title: "Terminal 1"}, nil, Placement{})
	a.argvs["p1"] = []string{cmd}
	for said, want := range map[string]string{
		`C:\WINDOWS\system32\cmd.exe`:                "Command Prompt",
		`C:\WINDOWS\system32\cmd.exe - ping x`:       "Command Prompt - ping x",
		"vim notes.txt":                              "vim notes.txt",
		`Administrator: C:\WINDOWS\system32\cmd.exe`: "Administrator: Command Prompt",
	} {
		a.retitle("p1", said)
		if got := a.titleOf("p1"); got != want {
			t.Errorf("titled %q, the pane is called %q, want %q", said, got, want)
		}
	}
}

// A pane on a server is named as its program says: the path of a shell
// here is nothing to it.
func TestAServersPaneKeepsTheTitleItsProgramGives(t *testing.T) {
	w := gunimtest.New(t, geom.Sz(400, 300), nil)
	a := newApp(w.Client(), screen.NewShells())
	cmd := `C:\Windows\System32\cmd.exe`
	a.found = []shellfind.Shell{{ID: "cmd", Title: "Command Prompt", Path: cmd}}
	a.addPane(Pane{ID: "p1", Title: "Terminal 1", Machine: "srv"}, nil, Placement{})
	a.retitle("p1", cmd)
	if got := a.titleOf("p1"); got != cmd {
		t.Fatalf("a pane on a server is called %q", got)
	}
}

// What a pane runs is kept without the folder a WSL shell was started
// in, so starting it again goes to where it is now, not back there.
func TestAPaneKeepsItsShellWithoutTheFolderItStartedIn(t *testing.T) {
	got := withoutFolder([]string{"wsl.exe", "-d", "Ubuntu", "--cd", "/home/x"})
	if !slices.Equal(got, []string{"wsl.exe", "-d", "Ubuntu"}) {
		t.Fatalf("kept %v", got)
	}
	if got := withoutFolder([]string{"cmd.exe"}); !slices.Equal(got, []string{"cmd.exe"}) {
		t.Fatalf("kept %v", got)
	}
}

// A shell that names this computer with its domain, or without, is on
// this computer.
func TestThisMachineIsKnownWithOrWithoutItsDomain(t *testing.T) {
	name, err := os.Hostname()
	if err != nil {
		t.Skip(err)
	}
	short, _, _ := strings.Cut(name, ".")
	for host, want := range map[string]bool{
		"": true, "localhost": true, short: true, short + ".example.org": true, strings.ToUpper(short): true, "not-" + short: false, "10.0.0.1": false,
	} {
		if got := isThisMachine(host); got != want {
			t.Errorf("%q is this machine: %v, want %v", host, got, want)
		}
	}
}

// A pane answers XTVERSION with the name a shell here is told, so the
// two ways of asking never disagree.
func TestTheVersionAnswerMatchesTheName(t *testing.T) {
	a := fontApp(t)
	set, err := settings.Load(testhome.Dir(t) + "/settings.json")
	if err != nil {
		t.Fatal(err)
	}
	a.settings = set
	if got := a.hooks("p1").Program; got != "" {
		t.Fatalf("with no name set, the answer names %q", got)
	}
	if err := set.PutTermProgram("iTerm.app"); err != nil {
		t.Fatal(err)
	}
	if got := a.hooks("p1").Program; got != "iTerm.app" {
		t.Fatalf("called iTerm.app, the answer names %q", got)
	}
}

// A pane whose program named itself before the shells here were known,
// as the first pane's does, is named again once they are.
func TestAPaneTitledBeforeTheShellsWereKnownIsNamedAgain(t *testing.T) {
	cmd := `C:\Windows\System32\cmd.exe`
	was := findShells
	findShells = func() ([]shellfind.Shell, error) {
		return []shellfind.Shell{{ID: "cmd", Title: "Command Prompt", Path: cmd}}, nil
	}
	t.Cleanup(func() { findShells = was })
	w := gunimtest.New(t, geom.Sz(400, 300), nil)
	a := newApp(w.Client(), screen.NewShells())
	a.addPane(Pane{ID: "p1", Title: "Terminal 1"}, nil, Placement{})
	a.argvs["p1"] = []string{cmd}
	a.retitle("p1", `C:\WINDOWS\system32\cmd.exe`)
	if got := a.titleOf("p1"); got != `C:\WINDOWS\system32\cmd.exe` {
		t.Fatalf("before the shells are known, the pane is called %q", got)
	}
	a.scanShells()
	waitFor(t, a, "the pane named again", func() bool { return a.titleOf("p1") == "Command Prompt" })
}

// A pane watching another kakel window is named as that window names
// it: the path the program gives is not what the window's tab says.
func TestAWatchedPaneKeepsTheTitleItsWindowGives(t *testing.T) {
	w := gunimtest.New(t, geom.Sz(400, 300), nil)
	a := newApp(w.Client(), screen.NewShells())
	win := a.machines.NewQuick("desk:7777", true)
	a.machines.At(win).Window = &machines.Window{Bound: map[string]string{"o1": "p1"}}
	t.Cleanup(func() { a.machines.At(win).Window = nil })
	a.addPane(Pane{ID: "p1", Title: "Command Prompt", Machine: win}, nil, Placement{})
	a.retitle("p1", `C:\WINDOWS\system32\cmd.exe`)
	if got := a.titleOf("p1"); got != "Command Prompt" {
		t.Fatalf("a watched pane is called %q", got)
	}
}

// A pane knows the kind of shell it runs, for colouring a paste: the
// one it was started with here, a login shell on a server, and none for
// a command.
func TestAPaneKnowsItsShellsKind(t *testing.T) {
	w := gunimtest.New(t, geom.Sz(400, 300), nil)
	a := newApp(w.Client(), screen.NewShells())
	a.argvs["p1"] = []string{`C:\Program Files\PowerShell\7\pwsh.exe`, "-NoLogo"}
	a.addPane(Pane{ID: "p1", Title: "Terminal 1"}, nil, Placement{})
	a.argvs["p2"] = []string{`C:\Windows\System32\cmd.exe`}
	a.addPane(Pane{ID: "p2", Title: "Terminal 2"}, nil, Placement{})
	a.addPane(Pane{ID: "p3", Title: "server", Machine: "box"}, nil, Placement{})
	a.argvs["p4"] = []string{"make"}
	a.addPane(Pane{ID: "p4", Title: "make", Command: true}, nil, Placement{})
	want := map[string]shellsetup.Route{"p1": shellsetup.PowerShell, "p2": shellsetup.Cmd, "p3": shellsetup.Posix, "p4": shellsetup.NoRoute}
	for _, p := range a.st.Panes {
		if p.ShellKind != want[p.ID] {
			t.Errorf("%s runs a shell of kind %v, want %v", p.ID, p.ShellKind, want[p.ID])
		}
	}
}
