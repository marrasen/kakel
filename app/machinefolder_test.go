package app

import (
	"context"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/marrasen/gunim/filemanager"

	"github.com/marrasen/kakel/guestconn"
	"github.com/marrasen/kakel/settings"
)

// folderShareApps is joinedMachineApps with the share giving one folder
// too, Reports, to look at: its path on the host, and its file plan.txt.
func folderShareApps(t *testing.T) (a, b *app, addr, keyFile, dir string) {
	t.Helper()
	a, b, addr, keyFile = joinedMachineApps(t)
	dir = filepath.Join(t.TempDir(), "Reports")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "plan.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	shares := a.settings.Shares()
	a.handle(EditShare{ID: shares[len(shares)-1].ID, Edit: func(sh *settings.Share) {
		sh.What.Items = append(sh.What.Items, settings.ShareItem{Kind: settings.ItemFolder, Path: dir,
			May: &settings.ShareMay{Files: settings.FilesLook}})
	}})
	return a, b, addr, keyFile, dir
}

// readBoth lists folder at of fsys, running both kakels' events while
// it waits.
func readBoth(t *testing.T, a, b *app, fsys filemanager.FS, at string) ([]string, error) {
	t.Helper()
	type read struct {
		names []string
		err   error
	}
	done := make(chan read, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		es, err := fsys.ReadDir(ctx, at)
		var names []string
		for _, e := range es {
			names = append(names, e.Name())
		}
		done <- read{names, err}
	}()
	var r read
	pumpBoth(t, a, b, "a read of "+at, func() bool {
		select {
		case r = <-done:
			return true
		default:
			return false
		}
	})
	return r.names, r.err
}

// A saved share that gives some of the host's folders, joined as a
// machine, has its folders on its card. They open in a Files pane on the
// share's machine, sandboxed as a link share's folder is and read only
// where nothing may change, which reads the host's folder and nothing
// above it. A layout keeps the pane as the share's folders, and leaving
// closes it.
func TestASavedSharesFoldersOpenInFiles(t *testing.T) {
	a, b, addr, keyFile, dir := folderShareApps(t)
	files := newFakeFiles(t)
	b.files = files
	j := joinMachineShare(t, a, b, addr, keyFile)
	pumpBoth(t, a, b, "the card to name the folder", func() bool {
		b.publish()
		j = b.st.Joined[0]
		return j.Folder != ""
	})
	if j.Folder != "Reports" || j.Files != guestconn.FilesLook {
		t.Fatalf("the card gives the folder %q, %v; want Reports to look at", j.Folder, j.Files)
	}
	if strings.Contains(j.Folder, string(filepath.Separator)) {
		t.Errorf("the card names the folder by its path on the host: %q", j.Folder)
	}

	b.handle(OpenSharedFolder{Share: j.Key})
	if len(files.opened) != 1 {
		t.Fatalf("%d Files panes opened, notices %+v", len(files.opened), b.st.Notices)
	}
	o := files.opened[0]
	if !o.Sandboxed || !o.ReadOnly || o.TopName != "Reports" || o.Top != "/" {
		t.Errorf("opened with sandboxed %v, read only %v, top %q named %q", o.Sandboxed, o.ReadOnly, o.Top, o.TopName)
	}
	i := slices.IndexFunc(b.st.Panes, func(p Pane) bool { return p.Kind == KindFileManager })
	if i < 0 {
		t.Fatal("no Files pane")
	}
	fp := b.st.Panes[i]
	if fp.Machine != j.Machine {
		t.Errorf("the Files pane is on %q, want the share's machine %q", fp.Machine, j.Machine)
	}
	top, err := readBoth(t, a, b, o.FS, "/")
	if err != nil || !slices.Equal(top, []string{"Reports"}) {
		t.Fatalf("the top lists %v, %v; want Reports", top, err)
	}
	in, err := readBoth(t, a, b, o.FS, "/Reports")
	if err != nil || !slices.Equal(in, []string{"plan.txt"}) {
		t.Fatalf("Reports lists %v, %v; want plan.txt", in, err)
	}
	if up, err := readBoth(t, a, b, o.FS, "/Reports/../.."); err == nil && len(up) > 1 {
		t.Errorf("above the top lists %v", up)
	}
	settleBoth(a, b)
	b.publish()
	for _, p := range b.st.Panes {
		if p.ID == fp.ID && p.Machine != j.Machine {
			t.Errorf("named by its folder, the Files pane moved to %q", p.Machine)
		}
	}
	if r, ok := b.recipeOf(fp); !ok || r.Kind != settings.LayoutFiles || r.Share != j.Key {
		t.Errorf("a layout keeps the Files pane as %+v, %v; want the share's folders", r, ok)
	}

	b.handle(LeaveShare{Share: j.Key})
	pumpBoth(t, a, b, "the share to end", func() bool {
		b.publish()
		return len(b.st.Joined) == 1 && b.st.Joined[0].Stands == JoinedOver
	})
	if slices.ContainsFunc(b.st.Panes, func(p Pane) bool { return p.ID == fp.ID }) {
		t.Error("left, the Files pane of the share's folders stays")
	}
	if b.st.Joined[0].Folder != "" {
		t.Errorf("over, the card still gives the folder %q", b.st.Joined[0].Folder)
	}
	_ = dir
}

// A share that gives no folder says so when asked to open them.
func TestASavedShareWithNoFolderOpensNoFiles(t *testing.T) {
	a, b, addr, keyFile := joinedMachineApps(t)
	files := newFakeFiles(t)
	b.files = files
	j := joinMachineShare(t, a, b, addr, keyFile)
	b.publish()
	if got := b.st.Joined[0]; got.Folder != "" || got.Files != guestconn.FilesNone {
		t.Errorf("a share of no folder gives %q, %v", got.Folder, got.Files)
	}
	if err := b.openSharedFolderAt(j.Key, Placement{}); err == nil || !strings.Contains(err.Error(), "shares no folder") {
		t.Errorf("opened its folders: %v", err)
	}
	if len(files.opened) != 0 {
		t.Errorf("%d Files panes opened", len(files.opened))
	}
}

// The Files pane of a share's folders fails while its connection is
// lost, and reads the host's folder again once the share is joined
// again, in the same pane.
func TestASavedSharesFoldersWorkAfterJoinAgain(t *testing.T) {
	a, b, addr, keyFile, _ := folderShareApps(t)
	files := newFakeFiles(t)
	b.files = files
	j := joinMachineShare(t, a, b, addr, keyFile)
	pumpBoth(t, a, b, "the card to name the folder", func() bool {
		b.publish()
		return b.st.Joined[0].Folder != ""
	})
	b.handle(OpenSharedFolder{Share: j.Key})
	if len(files.opened) != 1 {
		t.Fatalf("%d Files panes opened, notices %+v", len(files.opened), b.st.Notices)
	}
	o := files.opened[0]
	if _, err := readBoth(t, a, b, o.FS, "/Reports"); err != nil {
		t.Fatalf("before the drop: %v", err)
	}
	for _, c := range a.shares.server.Clients() {
		_ = c.Close()
	}
	pumpBoth(t, a, b, "the connection to be lost", func() bool {
		b.publish()
		return b.st.Joined[0].Stands == JoinedOver
	})
	if _, err := readBoth(t, a, b, o.FS, "/Reports"); err == nil {
		t.Error("the folder reads with its connection lost")
	}
	pumpBoth(t, a, b, "the host to let the connection go", func() bool { return len(a.shares.server.Clients()) == 0 })
	b.handle(RejoinShare{Share: j.Key})
	pumpBoth(t, a, b, "back in", func() bool {
		b.publish()
		return b.st.Joined[0].Stands == JoinedIn
	})
	in, err := readBoth(t, a, b, o.FS, "/Reports")
	if err != nil || !slices.Equal(in, []string{"plan.txt"}) {
		t.Errorf("joined again, Reports lists %v, %v", in, err)
	}
	if len(files.opened) != 1 {
		t.Errorf("%d Files panes opened", len(files.opened))
	}
}

// A folder that cannot be had is asked for once, not on every look at
// the host: here the host's folder is gone by the time the share is
// joined again. The Window Log says so once.
func TestASharesFolderThatFailsIsNotAskedForOverAndOver(t *testing.T) {
	a, b, addr, keyFile, dir := folderShareApps(t)
	files := newFakeFiles(t)
	b.files = files
	j := joinMachineShare(t, a, b, addr, keyFile)
	pumpBoth(t, a, b, "the card to name the folder", func() bool {
		b.publish()
		return b.st.Joined[0].Folder != ""
	})
	b.handle(OpenSharedFolder{Share: j.Key})
	if len(files.opened) != 1 {
		t.Fatalf("%d Files panes opened, notices %+v", len(files.opened), b.st.Notices)
	}
	o := files.opened[0]
	if _, err := readBoth(t, a, b, o.FS, "/Reports"); err != nil {
		t.Fatalf("before the drop: %v", err)
	}
	for _, c := range a.shares.server.Clients() {
		_ = c.Close()
	}
	pumpBoth(t, a, b, "the connection to be lost", func() bool {
		b.publish()
		return b.st.Joined[0].Stands == JoinedOver
	})
	pumpBoth(t, a, b, "the host to let the connection go", func() bool { return len(a.shares.server.Clients()) == 0 })
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	var said syncBuffer
	log.SetOutput(&said)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	b.handle(RejoinShare{Share: j.Key})
	pumpBoth(t, a, b, "back in", func() bool {
		b.publish()
		return b.st.Joined[0].Stands == JoinedIn
	})
	pumpBoth(t, a, b, "the folder to fail", func() bool {
		return strings.Contains(said.String(), "couldn't reach the folders")
	})
	// The host is looked at every half second.
	settleBoth(a, b)
	settleBoth(a, b)
	settleBoth(a, b)
	if n := strings.Count(said.String(), "couldn't reach the folders"); n != 1 {
		t.Errorf("the folder was asked for and failed %d times, want once", n)
	}
	if _, err := readBoth(t, a, b, o.FS, "/Reports"); err == nil {
		t.Error("a folder that is gone reads")
	}
}
