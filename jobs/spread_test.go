package jobs

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// smallTree writes n small files into tree on this machine, a few to a folder, with a folder inside each.
func smallTree(t *testing.T, at string, n int) {
	t.Helper()
	for i := range n {
		write(t, at, fmt.Sprintf("tree/d%d/sub/f%d.txt", i%4, i), fmt.Sprint("file ", i))
	}
}

// sameTree fails unless the tree smallTree wrote at from is at to, whole.
func sameTree(t *testing.T, from, to string, n int) {
	t.Helper()
	for i := range n {
		name := fmt.Sprintf("tree/d%d/sub/f%d.txt", i%4, i)
		if got, want := read(t, to, name), read(t, from, name); got != want {
			t.Fatalf("%s holds %q, want %q", name, got, want)
		}
	}
}

// Small files to or from a far server go across many at once, rather than one round trip after another.
func TestSmallFilesGoAcrossManyAtOnce(t *testing.T) {
	const n = 64
	for _, c := range []struct {
		name     string
		from, to func(*testing.T) side
	}{
		{"from the server", func(t *testing.T) side { return slowFar(t, 10*time.Millisecond) }, local},
		{"to the server", local, func(t *testing.T) side { return slowFar(t, 10*time.Millisecond) }},
	} {
		t.Run(c.name, func(t *testing.T) {
			from, to := c.from(t), c.to(t)
			smallTree(t, from.real, n)
			j := New(1).Start(t.Context(), Op{Kind: Copy, From: from.fs, At: from.at, Names: []string{"tree"}, To: to.fs, Into: to.at}, Options{})
			if err := ends(t, j); err != nil {
				t.Fatal(err)
			}
			sameTree(t, from.real, to.real, n)
			for _, s := range []side{from, to} {
				if s.link != nil && s.link.mostOn() < 8 {
					t.Fatalf("at most %d requests were on their way to the server", s.link.mostOn())
				}
			}
			if p := j.Progress(); p.FilesDone != n || p.Files != n {
				t.Fatalf("%d of %d files done, want %d", p.FilesDone, p.Files, n)
			}
		})
	}
}

// A move off a far server takes every original away once all of it is across.
func TestAMoveOffAServerTakesEveryOriginalAway(t *testing.T) {
	const n = 40
	from, to := far(t), local(t)
	smallTree(t, from.real, n)
	keep := t.TempDir()
	smallTree(t, keep, n)
	j := New(1).Start(t.Context(), Op{Kind: Move, From: from.fs, At: from.at, Names: []string{"tree"}, To: to.fs, Into: to.at}, Options{})
	if err := ends(t, j); err != nil {
		t.Fatal(err)
	}
	sameTree(t, keep, to.real, n)
	gone(t, from.real, "tree")
}

// askCounter answers every question the same way, counting the questions and the most asked at once.
type askCounter struct {
	choice Choice

	mu         sync.Mutex
	n, on, top int
}

func (a *askCounter) Overwrite(context.Context, Conflict) (Choice, error) {
	a.mu.Lock()
	a.n++
	a.on++
	a.top = max(a.top, a.on)
	a.mu.Unlock()
	time.Sleep(time.Millisecond)
	a.mu.Lock()
	a.on--
	a.mu.Unlock()
	return a.choice, nil
}

// Files copied at once still ask about a name that is taken one at a time, and an answer for all is asked once.
func TestConflictsAreAskedOneAtATime(t *testing.T) {
	const n = 20
	for _, c := range []struct {
		choice Choice
		asked  int
		want   string
	}{
		{Choice{What: Skip}, n, "old"},
		{Choice{What: Replace, All: true}, 1, "new"},
	} {
		t.Run(fmt.Sprint(c.choice), func(t *testing.T) {
			from, to := local(t), far(t)
			var names []string
			for i := range n {
				name := fmt.Sprintf("f%d.txt", i)
				names = append(names, name)
				write(t, from.real, name, "new")
				write(t, to.real, name, "old")
			}
			ask := &askCounter{choice: c.choice}
			j := New(1).Start(t.Context(), Op{Kind: Copy, From: from.fs, At: from.at, Names: names, To: to.fs, Into: to.at}, Options{Ask: ask})
			if err := ends(t, j); err != nil {
				t.Fatal(err)
			}
			if ask.n != c.asked || ask.top != 1 {
				t.Fatalf("asked %d times, %d at once; want %d times, one at a time", ask.n, ask.top, c.asked)
			}
			for _, name := range names {
				if got := read(t, to.real, name); got != c.want {
					t.Fatalf("%s holds %q, want %q", name, got, c.want)
				}
			}
		})
	}
}

// A folder put beside one that is there takes everything under it along, over SFTP as on one machine.
func TestRenamingADirectoryOnAServerTakesWhatIsInsideIt(t *testing.T) {
	const n = 24
	from, to := local(t), far(t)
	smallTree(t, from.real, n)
	write(t, to.real, "tree", "something else entirely")
	j := New(1).Start(t.Context(), Op{Kind: Copy, From: from.fs, At: from.at, Names: []string{"tree"}, To: to.fs, Into: to.at},
		Options{Ask: Always{What: Rename, Name: "tree (copy)"}})
	if err := ends(t, j); err != nil {
		t.Fatal(err)
	}
	if got := read(t, to.real, "tree"); got != "something else entirely" {
		t.Fatalf("what was there holds %q", got)
	}
	for i := range n {
		name := fmt.Sprintf("d%d/sub/f%d.txt", i%4, i)
		if got := read(t, to.real, "tree (copy)/"+name); got != fmt.Sprint("file ", i) {
			t.Fatalf("tree (copy)/%s holds %q", name, got)
		}
	}
}

// A folder left alone on a server leaves everything under it alone.
func TestSkippingADirectoryOnAServerSkipsWhatIsInsideIt(t *testing.T) {
	const n = 24
	from, to := local(t), far(t)
	smallTree(t, from.real, n)
	write(t, to.real, "tree", "a file with the same name")
	j := New(1).Start(t.Context(), Op{Kind: Copy, From: from.fs, At: from.at, Names: []string{"tree"}, To: to.fs, Into: to.at},
		Options{Ask: Always{What: Skip}})
	if err := ends(t, j); err != nil {
		t.Fatal(err)
	}
	if got := read(t, to.real, "tree"); got != "a file with the same name" {
		t.Fatalf("what was there holds %q", got)
	}
	// The tree, its 4 folders, their 4 folders, and the files.
	if p := j.Progress(); p.Skipped != 1+4+4+n || p.FilesDone != n {
		t.Fatalf("%d skipped and %d files done, want %d and %d", p.Skipped, p.FilesDone, 1+4+4+n, n)
	}
}

// One file that fails stops the copy of the rest, and leaves no part file behind.
func TestOneFailureStopsTheFilesGoingAtOnce(t *testing.T) {
	const n = 40
	from, to := local(t), far(t)
	smallTree(t, from.real, n)
	// A folder with something in it where a file goes cannot be replaced.
	write(t, to.real, "tree/d1/sub/f5.txt/in.txt", "in the way")
	j := New(1).Start(t.Context(), Op{Kind: Copy, From: from.fs, At: from.at, Names: []string{"tree"}, To: to.fs, Into: to.at},
		Options{Ask: Always{What: Replace, All: true}})
	err := ends(t, j)
	if err == nil || !strings.Contains(err.Error(), "has to go first") {
		t.Fatalf("the job ended with %v", err)
	}
	if err := filepath.Walk(to.real, func(path string, _ os.FileInfo, err error) error {
		if err == nil && strings.HasSuffix(path, partSuffix) {
			t.Errorf("left behind: %s", path)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
}
