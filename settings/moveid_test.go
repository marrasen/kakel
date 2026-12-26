package settings

import (
	"path/filepath"
	"testing"
)

// Every reference to a machine moves to its new ID in one save.
func TestMoveMachineIDMovesEveryReference(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	s, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(s.EditMachineFolders(func(f *MachineFolders) error {
		f.Folders = []MachineFolder{{ID: "f1", Name: "Work"}}
		f.In = map[string]string{"old": "f1"}
		f.Size = map[string]string{"old": SizeFull}
		return nil
	}))
	must(s.PutProfile(Profile{ID: "p1", Name: "htop", HostID: "old", Command: []string{"htop"}}, nil))
	must(s.PutServerShell("old", "p1"))
	must(s.PutFilesDefault("old", "home"))
	must(s.KeepTunnel(SavedTunnel{Host: "picard", HostID: "old", Kind: "local", Listen: "127.0.0.1:1", Target: "x:1"}, 10))
	must(s.KeepCopy(SavedCopy{From: "picard", FromID: "old", To: "web", ToID: "web1", At: "/a", Into: "/b", Names: []string{"x"}}, 10))
	must(s.PutDisconnectAsk("old", false))
	must(s.EditMachineWindows(func(m map[string][]string) { m["old"], m["none"] = []string{"build"}, nil }))

	must(s.MoveMachineID("old", "new"))
	s, err = Load(path)
	must(err)
	f := s.MachineFolders()
	if f.In["new"] != "f1" || f.Size["new"] != SizeFull || f.In["old"] != "" {
		t.Errorf("the folders are %+v", f)
	}
	if p := s.Profiles(); len(p) != 1 || p[0].HostID != "new" {
		t.Errorf("the profiles are %+v", p)
	}
	if s.ServerShell("new") != "p1" || s.FilesDefault()["new"] != "home" {
		t.Errorf("the shell is %q and files %q", s.ServerShell("new"), s.FilesDefault()["new"])
	}
	if tun := s.Tunnels(); len(tun) != 1 || tun[0].HostID != "new" {
		t.Errorf("the tunnels are %+v", tun)
	}
	if c := s.Copies(); len(c) != 1 || c[0].FromID != "new" || c[0].ToID != "web1" {
		t.Errorf("the copies are %+v", c)
	}
	if na := s.NoDisconnectAsk(); len(na) != 1 || na[0] != "new" {
		t.Errorf("not asked before disconnecting: %v", na)
	}
	if mw := s.MachineWindows(); len(mw) != 1 || len(mw["new"]) != 1 || mw["new"][0] != "build" {
		t.Errorf("the windows are %v", mw)
	}
	if err := s.MoveMachineID("", "x"); err == nil {
		t.Error("a move with no ID was taken")
	}
}
