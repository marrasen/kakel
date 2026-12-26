package settings

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A shell for a machine shared with the user's kakels is never written
// to the file: an older kakel refuses the whole file over one. One a
// kakel before this left there still loads, the rest of the file still
// saves around it, and it can be taken out (review S1).
func TestASharedMachinesShellIsNeverWritten(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	s, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.PutServerShell(SharedMachinePrefix+"picard", "p1"); err == nil {
		t.Fatal("a shell for a shared machine was written")
	}
	if got := s.ServerShell(SharedMachinePrefix + "picard"); got != "" {
		t.Errorf("after the refusal the settings hold %q", got)
	}
	if err := s.MoveMachineID("old", SharedMachinePrefix+"picard"); err != nil {
		t.Fatalf("moving nothing to a shared ID: %v", err)
	}
	if err := s.PutProfile(Profile{ID: "p1", Name: "htop", HostID: "old", Command: []string{"htop"}}, nil); err != nil {
		t.Fatal(err)
	}
	if err := s.PutServerShell("old", "p1"); err != nil {
		t.Fatal(err)
	}
	if err := s.MoveMachineID("old", SharedMachinePrefix+"picard"); err == nil {
		t.Error("a shell was moved to a shared ID")
	}

	// As a kakel before this left it.
	old := `{"version": 1, "serverShells": {"` + SharedMachinePrefix + `gone": "p-old"}}`
	if err := os.WriteFile(path, []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	s, err = Load(path)
	if err != nil {
		t.Fatalf("a file an older kakel wrote doesn't load: %v", err)
	}
	if err := s.PutFilesDefault("x", "home"); err != nil {
		t.Fatalf("the rest of the file doesn't save around an old shared shell: %v", err)
	}
	if err := s.PutServerShell(SharedMachinePrefix+"gone", "p-other"); err == nil {
		t.Error("an old shared shell was changed")
	}
	if err := s.PutServerShell(SharedMachinePrefix+"gone", ""); err != nil {
		t.Fatalf("an old shared shell can't be taken out: %v", err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), SharedMachinePrefix) {
		t.Errorf("the file still holds a shared shell:\n%s", raw)
	}
}
