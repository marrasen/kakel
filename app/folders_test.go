package app

import (
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/marrasen/kakel/internal/testhome"
	"github.com/marrasen/kakel/machines"
	"github.com/marrasen/kakel/remote"
	"github.com/marrasen/kakel/settings"
)

// folderApp is an app with settings and two saved servers, web and db, and their IDs.
func folderApp(t *testing.T) (*app, machines.ID, machines.ID) {
	t.Helper()
	a, _ := agentApp(t)
	dir := testhome.Dir(t)
	s, err := settings.Load(filepath.Join(dir, "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	a.settings = s
	book, err := remote.LoadBook(filepath.Join(dir, "servers.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"web", "db"} {
		if err := book.Put(remote.Host{Name: name, Address: name + ".example"}, ""); err != nil {
			t.Fatal(err)
		}
	}
	a.book = book
	a.st.Saved = book.Hosts()
	web, _ := book.Lookup("web")
	db, _ := book.Lookup("db")
	return a, machines.ID(web.ID), machines.ID(db.ID)
}

// must fails the test on err.
func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// names are the folders' names in order, each with its parent's name before it.
func names(f settings.MachineFolders) []string {
	var out []string
	for _, d := range f.Folders {
		p, _ := f.Folder(d.Parent)
		out = append(out, strings.TrimPrefix(p.Name+"/"+d.Name, "/"))
	}
	return out
}

// Folders are made, named, moved and filled, and every change is published and saved.
func TestMachineFoldersAreMadeAndFilled(t *testing.T) {
	a, web, db := folderApp(t)
	must(t, a.newMachineFolder(NewMachineFolder{ID: "w", Name: " Work ", Machines: []machines.ID{web}}))
	must(t, a.newMachineFolder(NewMachineFolder{ID: "a", Name: "Customer A", Parent: "w"}))
	must(t, a.newMachineFolder(NewMachineFolder{ID: "h", Name: "Home"}))
	must(t, a.fileMachines(FileMachines{Machines: []machines.ID{db}, Folder: "a"}))
	if got := names(a.st.MachineFolders); !slices.Equal(got, []string{"Work", "Work/Customer A", "Home"}) {
		t.Fatalf("the folders are %q", got)
	}
	if got := a.st.MachineFolders.In; got[string(web)] != "w" || got[string(db)] != "a" {
		t.Fatalf("the servers are in %v", got)
	}
	must(t, a.moveMachineFolder(MoveMachineFolder{ID: "h", Before: "w"}))
	must(t, a.moveMachineFolder(MoveMachineFolder{ID: "a", Parent: "h"}))
	must(t, a.renameMachineFolder(RenameMachineFolder{ID: "a", Name: "Lab"}))
	if got := names(a.st.MachineFolders); !slices.Equal(got, []string{"Home", "Work", "Home/Lab"}) {
		t.Fatalf("moved, the folders are %q", got)
	}
	if !reflect.DeepEqual(a.settings.MachineFolders(), a.st.MachineFolders) {
		t.Fatal("what is published is not what is saved")
	}
	must(t, a.fileMachines(FileMachines{Machines: []machines.ID{web}}))
	if _, ok := a.st.MachineFolders.In[string(web)]; ok {
		t.Fatal("taken out of its folder, it is still in one")
	}
}

// A change that makes no sense is turned away, and nothing changes.
func TestMachineFolderChangesThatAreTurnedAway(t *testing.T) {
	a, web, _ := folderApp(t)
	must(t, a.newMachineFolder(NewMachineFolder{ID: "w", Name: "Work"}))
	must(t, a.newMachineFolder(NewMachineFolder{ID: "a", Name: "Customer A", Parent: "w"}))
	before := a.st.MachineFolders.Clone()
	for name, err := range map[string]error{
		"no name":          a.newMachineFolder(NewMachineFolder{ID: "x", Name: "  "}),
		"same name":        a.newMachineFolder(NewMachineFolder{ID: "x", Name: "work"}),
		"same id":          a.newMachineFolder(NewMachineFolder{ID: "w", Name: "Other"}),
		"parent gone":      a.newMachineFolder(NewMachineFolder{ID: "x", Name: "X", Parent: "gone"}),
		"into itself":      a.moveMachineFolder(MoveMachineFolder{ID: "w", Parent: "a"}),
		"rename gone":      a.renameMachineFolder(RenameMachineFolder{ID: "gone", Name: "X"}),
		"file in gone":     a.fileMachines(FileMachines{Machines: []machines.ID{web}, Folder: "gone"}),
		"file not saved":   a.fileMachines(FileMachines{Machines: []machines.ID{"quick-1"}, Folder: "w"}),
		"no such size":     a.setMachineSize(SetMachineSize{Machine: web, Size: "huge"}),
		"size not saved":   a.setMachineSize(SetMachineSize{Machine: "quick-1", Size: settings.SizeSmall}),
		"shut gone":        a.shutMachineFolder(ShutMachineFolder{ID: "gone", Shut: true}),
		"remove gone":      a.removeMachineFolder(RemoveMachineFolder{ID: "gone"}),
		"before not there": a.moveMachineFolder(MoveMachineFolder{ID: "a", Before: "gone"}),
	} {
		if err == nil {
			t.Errorf("%s: it was done", name)
		}
	}
	if !reflect.DeepEqual(a.st.MachineFolders, before) {
		t.Fatalf("they changed to %+v", a.st.MachineFolders)
	}
	if err := a.newMachineFolder(NewMachineFolder{ID: "refused", Name: "work"}); err == nil || a.st.FolderRefused != "refused" {
		t.Fatalf("turned away with %v, the one refused is %q", err, a.st.FolderRefused)
	}
}

// A folder removed hands what was in it up to the folder it was in, in its place, and comes back as it was.
func TestAMachineFolderRemovedAndPutBack(t *testing.T) {
	a, web, db := folderApp(t)
	must(t, a.newMachineFolder(NewMachineFolder{ID: "w", Name: "Work"}))
	must(t, a.newMachineFolder(NewMachineFolder{ID: "a", Name: "Customer A", Parent: "w", Machines: []machines.ID{web}}))
	must(t, a.newMachineFolder(NewMachineFolder{ID: "s", Name: "Staging", Parent: "a", Machines: []machines.ID{db}}))
	must(t, a.newMachineFolder(NewMachineFolder{ID: "b", Name: "Customer B", Parent: "w"}))
	must(t, a.shutMachineFolder(ShutMachineFolder{ID: "a", Shut: true}))
	before := a.st.MachineFolders.Clone()

	must(t, a.removeMachineFolder(RemoveMachineFolder{ID: "a"}))
	f := a.st.MachineFolders
	if got := names(f); !slices.Equal(got, []string{"Work", "Work/Staging", "Work/Customer B"}) {
		t.Fatalf("removed, the folders are %q", got)
	}
	if f.In[string(web)] != "w" || f.In[string(db)] != "s" || len(f.Shut) != 0 {
		t.Fatalf("removed, the servers are in %v and %q are shut", f.In, f.Shut)
	}

	must(t, a.restoreMachineFolder(RestoreMachineFolder{
		Folder: settings.MachineFolder{ID: "a", Name: "Customer A", Parent: "w"}, Before: "s",
		Folders: []string{"s"}, Machines: []machines.ID{web}, Shut: true,
	}))
	if got := a.st.MachineFolders; !reflect.DeepEqual(got, before) {
		t.Fatalf("put back, they are %+v, want %+v", got, before)
	}

	// At the top, its servers go in no folder.
	must(t, a.removeMachineFolder(RemoveMachineFolder{ID: "w"}))
	if f := a.st.MachineFolders; f.In[string(web)] != "a" || names(f)[0] != "Customer A" {
		t.Fatalf("the top folder removed, they are %+v", f)
	}
}

// A server removed leaves its folder and its size.
func TestARemovedServerLeavesItsFolder(t *testing.T) {
	a, web, db := folderApp(t)
	must(t, a.newMachineFolder(NewMachineFolder{ID: "w", Name: "Work", Machines: []machines.ID{web, db}}))
	must(t, a.setMachineSize(SetMachineSize{Machine: web, Size: settings.SizeFull}))
	must(t, a.removeServer(web))
	f := a.st.MachineFolders
	if _, ok := f.In[string(web)]; ok || f.Size[string(web)] != "" || f.In[string(db)] != "w" {
		t.Fatalf("web was removed, and the folders are %+v", f)
	}
	if !reflect.DeepEqual(a.settings.MachineFolders(), f) {
		t.Fatal("what is published is not what is saved")
	}
}

// A folder holding one of its own name is removed, the one inside taking its place.
func TestAFolderHoldingItsNamesakeIsRemoved(t *testing.T) {
	a, _, _ := folderApp(t)
	must(t, a.newMachineFolder(NewMachineFolder{ID: "p", Name: "Prod"}))
	must(t, a.newMachineFolder(NewMachineFolder{ID: "q", Name: "Prod", Parent: "p"}))
	must(t, a.removeMachineFolder(RemoveMachineFolder{ID: "p"}))
	if got := names(a.st.MachineFolders); !slices.Equal(got, []string{"Prod"}) {
		t.Fatalf("the folders are %q", got)
	}
	// One beside it of that name keeps it in.
	must(t, a.newMachineFolder(NewMachineFolder{ID: "r", Name: "Lab", Parent: "q"}))
	must(t, a.newMachineFolder(NewMachineFolder{ID: "s", Name: "Lab"}))
	if err := a.removeMachineFolder(RemoveMachineFolder{ID: "q"}); err == nil {
		t.Fatal("two folders called Lab stand side by side")
	}
}

// A folder moved to just before itself stays where it is.
func TestAFolderMovedBeforeItself(t *testing.T) {
	a, _, _ := folderApp(t)
	must(t, a.newMachineFolder(NewMachineFolder{ID: "a", Name: "A"}))
	must(t, a.newMachineFolder(NewMachineFolder{ID: "b", Name: "B"}))
	must(t, a.moveMachineFolder(MoveMachineFolder{ID: "a", Before: "a"}))
	if got := names(a.st.MachineFolders); !slices.Equal(got, []string{"A", "B"}) {
		t.Fatalf("the folders are %q", got)
	}
}
