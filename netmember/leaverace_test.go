package netmember

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/marrasen/kakel/network"
)

// A join that ended takes away no later join that is put in its place as it ends. Leave
// sees the folder gone, looks once more whether member.json is there, and then removes
// the folder by its name: a newer join that settles in between is removed with it.
func TestAnEndedJoinNeverRemovesTheOneThatSettlesAsItEnds(t *testing.T) {
	root := t.TempDir()
	base := Base(root)
	id := network.NewID()
	dir := filepath.Join(base, id)
	old := &Member{Dir: dir, Info: Info{Network: id, Folder: "old"}}
	next, err := json.Marshal(Info{Network: id, Folder: "next"})
	if err != nil {
		t.Fatal(err)
	}
	end := time.Now().Add(5 * time.Second)
	for try := 0; time.Now().Before(end); try++ {
		_ = os.RemoveAll(dir)
		made := filepath.Join(base, "."+id+".new")
		if err := os.MkdirAll(made, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(made, memberFile), next, 0o600); err != nil {
			t.Fatal(err)
		}
		settled := make(chan struct{})
		go func() {
			defer close(settled)
			// As settle does: the whole folder takes its place in one step.
			for spin := try % 64; spin > 0; spin-- {
				_ = there(made)
			}
			_ = os.Rename(made, dir)
		}()
		_ = old.Leave()
		<-settled
		if _, err := os.Stat(filepath.Join(dir, memberFile)); err != nil {
			t.Fatalf("try %d: the join that settled as the old one left is gone: %v", try, err)
		}
	}
}
