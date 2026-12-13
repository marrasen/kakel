package settings

import (
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"
)

// filed is a small tree of folders: Work holding Customer A, and Home on its own, with one server in each folder
// it names and one set small.
func filed() MachineFolders {
	return MachineFolders{
		Folders: []MachineFolder{{ID: "w", Name: "Work"}, {ID: "a", Name: "Customer A", Parent: "w"}, {ID: "h", Name: "Home"}},
		In:      map[string]string{"s1": "a", "s2": "h"},
		Size:    map[string]string{"s3": SizeSmall},
		Shut:    []string{"h"},
		Picked:  "w",
	}
}

// Folders saved come back on the next run, as they were.
func TestMachineFoldersComeBack(t *testing.T) {
	path := at(t)
	s, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.EditMachineFolders(func(f *MachineFolders) error { *f = filed(); return nil }); err != nil {
		t.Fatal(err)
	}
	again, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := again.MachineFolders(); !reflect.DeepEqual(got, filed()) {
		t.Fatalf("came back as %+v", got)
	}
}

// What MachineFolders hands out shares nothing with the settings: changing it changes nothing kept.
func TestMachineFoldersAreACopy(t *testing.T) {
	s, err := Load(at(t))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.EditMachineFolders(func(f *MachineFolders) error { *f = filed(); return nil }); err != nil {
		t.Fatal(err)
	}
	got := s.MachineFolders()
	got.In["s1"] = "h"
	got.Folders[0].Name = "Play"
	if again := s.MachineFolders(); !reflect.DeepEqual(again, filed()) {
		t.Fatalf("the copy changed the settings: %+v", again)
	}
}

// Folders that do not check out are turned away, and nothing changes.
func TestMachineFoldersThatDoNotCheckOut(t *testing.T) {
	for name, edit := range map[string]func(f *MachineFolders){
		"no id":            func(f *MachineFolders) { f.Folders[0].ID = "" },
		"no name":          func(f *MachineFolders) { f.Folders[0].Name = "" },
		"a blank name":     func(f *MachineFolders) { f.Folders[0].Name = "  " },
		"twice":            func(f *MachineFolders) { f.Folders = append(f.Folders, f.Folders[0]) },
		"parent not there": func(f *MachineFolders) { f.Folders[1].Parent = "x" },
		"inside itself":    func(f *MachineFolders) { f.Folders[0].Parent = "a" },
		"its own parent":   func(f *MachineFolders) { f.Folders[2].Parent = "h" },
		"filed nowhere":    func(f *MachineFolders) { f.In["s1"] = "x" },
		"filed with no id": func(f *MachineFolders) { f.In[""] = "w" },
		"no such size":     func(f *MachineFolders) { f.Size["s1"] = "huge" },
		"shut not there":   func(f *MachineFolders) { f.Shut = append(f.Shut, "x") },
	} {
		t.Run(name, func(t *testing.T) {
			s, err := Load(at(t))
			if err != nil {
				t.Fatal(err)
			}
			if err := s.EditMachineFolders(func(f *MachineFolders) error { *f = filed(); return nil }); err != nil {
				t.Fatal(err)
			}
			err = s.EditMachineFolders(func(f *MachineFolders) error { edit(f); return nil })
			if err == nil {
				t.Fatal("it was kept")
			}
			if got := s.MachineFolders(); !reflect.DeepEqual(got, filed()) {
				t.Fatalf("it changed to %+v", got)
			}
		})
	}
}

// An edit that fails, or a save that fails, changes nothing and says why.
func TestAMachineFolderEditThatFails(t *testing.T) {
	s, err := Load(at(t))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.EditMachineFolders(func(f *MachineFolders) error { *f = filed(); return nil }); err != nil {
		t.Fatal(err)
	}
	no := errors.New("no")
	err = s.EditMachineFolders(func(f *MachineFolders) error {
		f.In["s1"] = "h"
		f.Folders[0].Name = "Play"
		return no
	})
	if !errors.Is(err, no) {
		t.Fatalf("the edit's error was %v", err)
	}
	if got := s.MachineFolders(); !reflect.DeepEqual(got, filed()) {
		t.Fatalf("a failed edit changed them to %+v", got)
	}

	wasRename := rename
	rename = func(string, string) error { return errors.New("the disk gave up") }
	t.Cleanup(func() { rename = wasRename })
	err = s.EditMachineFolders(func(f *MachineFolders) error {
		f.In["s1"] = "h"
		f.Folders[0].Name = "Play"
		return nil
	})
	if err == nil || !strings.Contains(err.Error(), "the disk gave up") {
		t.Fatalf("the save's error was %v", err)
	}
	if got := s.MachineFolders(); !reflect.DeepEqual(got, filed()) {
		t.Fatalf("a failed save changed them to %+v", got)
	}
}

// A file with folders in it loads in an older build, which keeps them to write back.
func TestAnOlderBuildReadsMachineFolders(t *testing.T) {
	path := at(t)
	s, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.EditMachineFolders(func(f *MachineFolders) error { *f = filed(); return nil }); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"machineFolders"`) {
		t.Fatalf("the file has no folders:\n%s", raw)
	}
	file, err := olderRead(raw)
	if err != nil {
		t.Fatalf("%v:\n%s", err, raw)
	}
	kept := false
	for _, m := range file.rest {
		kept = kept || m.Key == "machineFolders"
	}
	if !kept {
		t.Fatalf("the older build kept %+v", file.rest)
	}
}

// Within finds a folder inside another at any depth, and not one beside it.
func TestWithin(t *testing.T) {
	f := filed()
	for _, c := range []struct {
		id, top string
		want    bool
	}{{"a", "w", true}, {"w", "w", true}, {"h", "w", false}, {"w", "a", false}, {"x", "w", false}} {
		if got := f.Within(c.id, c.top); got != c.want {
			t.Errorf("Within(%q, %q) = %v", c.id, c.top, got)
		}
	}
}
