package app

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/marrasen/kakel/internal/testhome"
)

// A host's program says, with OSC 7, that its shell is in a folder of
// the guest's computer. Nothing of this computer goes by it: a file
// dropped on the share's pane is refused, not copied there, an image is
// not pasted as a file here, and a new shell does not start there.
func TestAShareFolderSaidByTheHostIsNotThisComputers(t *testing.T) {
	r := newJoinRig(t)
	l := r.shareFromP1(true)
	r.do(JoinShare{Link: l.Link})
	r.joinIn(l, true)
	id := r.hereOf("p1")
	target := testhome.Dir(t)
	host, _ := os.Hostname()
	// Said once the guest follows p1: said before, it is part of the
	// screen the guest is first sent, which carries no folder. What the
	// host's program says shows here once the guest follows it, sent in
	// that screen or after it.
	r.progs["p1"].say("FOLLOWED\r\n")
	r.until("the guest's pane to follow the host's", func() bool {
		return strings.Contains(r.a.terminal(id).Text(), "FOLLOWED")
	})
	// As a URL, as a shell says it: file://host/C:/Users/… on Windows.
	r.progs["p1"].say("\x1b]7;file://" + host + "/" + strings.TrimPrefix(filepath.ToSlash(target), "/") + "\x07")
	r.until("the guest's pane to hear the folder", func() bool {
		d, _ := r.a.terminal(id).Dir()
		return d != ""
	})
	src := filepath.Join(testhome.Dir(t), "secret.txt")
	if err := os.WriteFile(src, []byte("mine"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := r.a.dropFiles(DropFiles{Pane: id, Paths: []string{src}}); !errors.Is(err, errJoinedFiles) {
		t.Errorf("a drop on a share's pane gave %v", err)
	}
	if err := r.a.pasteImage(id, true); !errors.Is(err, errJoinedFiles) {
		t.Errorf("an image pasted as a file into a share's pane gave %v", err)
	}
	r.settle()
	if _, err := os.Stat(filepath.Join(target, "secret.txt")); err == nil {
		t.Errorf("the dropped file went where the host said, %s", target)
	}
	if dir := r.a.terminalDir(id, ""); dir != "" {
		t.Errorf("a share's pane names %q as a folder of this computer", dir)
	}
	r.do(FocusPane{Pane: id})
	r.settle()
	if dir := r.a.dirHere(); dir != "" {
		t.Errorf("a new shell beside a share's pane would start in %q", dir)
	}
}
