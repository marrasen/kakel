package guestview

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/marrasen/gunim"
	"github.com/marrasen/gunim/driver"
	"github.com/marrasen/gunim/filemanager"

	"github.com/marrasen/kakel/guestconn"
)

// A guest's Files pane keeps another person's files in the window, in
// kakel's own as in a browser: no command hands a file to this
// computer's programs or its file manager, a file opens in the window's
// own viewer, and Download saves it where the system's dialog says.
func TestAGuestsFilesStayInTheWindow(t *testing.T) {
	r := newFilesRig(t, guestconn.FilesLook, filesPaneAt("f1", "/sub/deep"))
	p := r.mounted("f1")
	var launched atomic.Int32
	r.win.Offscreen().SetLauncher(
		func(string) error { launched.Add(1); return nil },
		func(string) error { launched.Add(1); return nil })
	saved := filepath.Join(t.TempDir(), "c.txt")
	r.win.Offscreen().SetSaver(func(driver.SaveOptions) (string, error) { return saved, nil })
	r.listed("f1", "/sub/deep/c.txt")

	var cmds, labels []string
	r.onUI(func(u *gunim.UI) bool {
		for _, m := range filemanager.Menus(u, p.host) {
			for _, it := range m.Items {
				cmds, labels = append(cmds, it.Cmd), append(labels, it.Label)
			}
		}
		return true
	})
	if len(cmds) == 0 {
		t.Fatal("the pane has no menus")
	}
	for _, gone := range []string{filemanager.CmdReveal, filemanager.CmdNewWindow, filemanager.CmdOpenSystem} {
		for _, c := range cmds {
			if c == gone {
				t.Errorf("the pane offers %q", gone)
			}
		}
	}
	for _, l := range labels {
		if low := strings.ToLower(l); strings.Contains(low, "open with") || strings.Contains(low, "show in") || strings.Contains(low, "new window") {
			t.Errorf("the pane offers %q", l)
		}
	}
	download := false
	for _, c := range cmds {
		download = download || c == filemanager.CmdDownload
	}
	if !download {
		t.Fatalf("the pane offers no Download: %q", labels)
	}

	// Enter on the file: the window's own viewer.
	r.run("f1", filemanager.CmdOpen)
	r.frames(60)
	r.until("the viewer", func() bool {
		return r.onUI(func(u *gunim.UI) bool { return reading(u, p.host) })
	})
	r.frames(30)
	r.shot("files-sandbox-viewer")
	if n := launched.Load(); n > 0 {
		t.Fatalf("a file went to this computer's programs %d times", n)
	}
	r.run("f1", filemanager.CmdViewerClose)
	r.frames(30)

	r.run("f1", filemanager.CmdDownload)
	r.until("the download", func() bool {
		b, err := os.ReadFile(saved)
		return err == nil && string(b) == "CCC"
	})
	if n := launched.Load(); n > 0 {
		t.Fatalf("a file went to this computer's programs %d times", n)
	}
}

// reading reports whether the file manager of host shows a file in its
// own text viewer, mounted as host/reading-n.
func reading(u *gunim.UI, host string) bool {
	for n := range 10 {
		if u.Mounted(gunim.ID(host+"/reading-"+strconv.Itoa(n))) != nil {
			return true
		}
	}
	return false
}
