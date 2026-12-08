package app

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/marrasen/kakel/guestconn"
)

// What a guest does in the folder is run together in the Window Log, a
// line for each run of the same in one folder.
func TestTheFilesLogRunsThingsTogether(t *testing.T) {
	var lines []string
	f := &filesLog{write: func(s string) { lines = append(lines, s) }}
	f.setWho("Bob")
	f.setFolder("Reports")
	for _, e := range []guestconn.FileEvent{
		{Op: guestconn.FileWriting, Path: "/a.txt"},
		{Op: guestconn.FileUploaded, Path: "/a.txt", Wrote: 5},
		{Op: guestconn.FileWriting, Path: "/b.txt"},
		{Op: guestconn.FileUploaded, Path: "/b.txt", Wrote: 5},
		{Op: guestconn.FileUploaded, Path: "/sub/c.txt", Wrote: 5},
		{Op: guestconn.FileRenamed, Path: "/sub/c.txt", To: "/sub/d.txt"},
		{Op: guestconn.FileRemoved, Path: "/a.txt"},
		{Op: guestconn.FileRemoved, Path: "/b.txt"},
		{Op: guestconn.FileDownloaded, Path: "/x\n\x1b[31m.txt", Read: 1},
		{Op: guestconn.FileChanged, Path: "/notes.txt", Wrote: 1, Read: 2048},
	} {
		f.add(e)
	}
	f.flush()
	want := []string{
		`the guest "Bob" uploaded 2 files (10 B) to "Reports" in a share, among them "a.txt", "b.txt"`,
		`the guest "Bob" uploaded "Reports/sub/c.txt" (5 B) to a share`,
		`the guest "Bob" renamed "Reports/sub/c.txt" to "Reports/sub/d.txt" in a share`,
		`the guest "Bob" removed 2 items from "Reports" in a share, among them "a.txt", "b.txt"`,
		`the guest "Bob" read "Reports/x\n\x1b[31m.txt" (1 B) in a share`,
		`the guest "Bob" wrote into "Reports/notes.txt" (1 B written, 2.0 KB read) in a share`,
	}
	if !slices.Equal(lines, want) {
		t.Errorf("the lines are\n%s\nwant\n%s", strings.Join(lines, "\n"), strings.Join(want, "\n"))
	}
	// Quiet for a moment, a run is written by itself.
	lines = nil
	f.add(guestconn.FileEvent{Op: guestconn.FolderCreated, Path: "/new"})
	time.Sleep(filesQuiet + 500*time.Millisecond)
	f.mu.Lock()
	n := len(lines)
	f.mu.Unlock()
	if n != 1 {
		t.Errorf("after a quiet moment, %d lines", n)
	}
}

// A guest that does much in a minute has its lines cut off there, and
// what was not written counted in one line, so the Window Log keeps what
// came before.
func TestTheFilesLogIsBounded(t *testing.T) {
	var lines []string
	now := time.Unix(1e9, 0)
	f := &filesLog{write: func(s string) { lines = append(lines, s) }, now: func() time.Time { return now }}
	f.setWho("Bob")
	f.setFolder("Reports")
	// Each in another folder, so none runs together.
	for i := range 500 {
		f.add(guestconn.FileEvent{Op: guestconn.FolderCreated, Path: "/d" + itoa(i) + "/x"})
	}
	f.flush()
	if len(lines) != filesLines {
		t.Fatalf("%d lines in a minute", len(lines))
	}
	now = now.Add(filesEvery)
	f.add(guestconn.FileEvent{Op: guestconn.FileRemoved, Path: "/gone"})
	f.end()
	want := `the guest "Bob" did 480 more things in a share: created 480 folders, among them "Reports/d20/x", "Reports/d21/x", "Reports/d22/x"`
	if len(lines) != filesLines+2 || lines[filesLines] != want || !strings.Contains(lines[filesLines+1], "removed") {
		t.Errorf("after the minute: %q", lines[filesLines:])
	}
}

// A file opened to be written and closed soon after is one line in the
// Window Log; one still open a moment later is a line as it is, and
// another as it is closed, or as the share ends with it open.
func TestTheFilesLogSaysAFileStillOpen(t *testing.T) {
	var lines []string
	now := time.Unix(1e9, 0)
	f := &filesLog{write: func(s string) { lines = append(lines, s) }, now: func() time.Time { return now }}
	f.setWho("Bob")
	f.setFolder("Reports")
	f.add(guestconn.FileEvent{Op: guestconn.FileWriting, Path: "/quick.txt"})
	f.add(guestconn.FileEvent{Op: guestconn.FileUploaded, Path: "/quick.txt", Wrote: 5})
	now = now.Add(filesQuiet)
	f.flush()
	if len(lines) != 1 {
		t.Fatalf("a file closed at once is %d lines: %q", len(lines), lines)
	}

	lines = nil
	f.add(guestconn.FileEvent{Op: guestconn.FileWriting, Path: "/big.bin"})
	f.flush()
	if len(lines) != 0 {
		t.Errorf("a file just opened is said at once: %q", lines)
	}
	now = now.Add(filesQuiet)
	f.flush()
	if len(lines) != 1 || !strings.Contains(lines[0], "big.bin") {
		t.Fatalf("a file still open is said as %q", lines)
	}
	f.add(guestconn.FileEvent{Op: guestconn.FileUploaded, Path: "/big.bin", Wrote: 20 << 20, LeftOpen: true})
	f.end()
	if len(lines) != 2 || !strings.Contains(lines[1], "big.bin") || lines[1] == lines[0] {
		t.Errorf("a file left open is said as %q", lines)
	}
	if f.end(); len(lines) != 2 {
		t.Errorf("said again: %q", lines)
	}
}

// Past what a minute may have, what was done is still said: how many of
// each, with the first few names.
func TestTheFilesLogNeverLosesAChange(t *testing.T) {
	var lines []string
	now := time.Unix(1e9, 0)
	f := &filesLog{write: func(s string) { lines = append(lines, s) }, now: func() time.Time { return now }}
	f.setFolder("Reports")
	for i := range filesLines {
		f.add(guestconn.FileEvent{Op: guestconn.FolderCreated, Path: "/d" + itoa(i) + "/x"})
	}
	f.add(guestconn.FileEvent{Op: guestconn.FileUploaded, Path: "/run.exe"})
	f.add(guestconn.FileEvent{Op: guestconn.FileRemoved, Path: "/thesis.docx"})
	f.add(guestconn.FileEvent{Op: guestconn.FileRemoved, Path: "/notes.txt"})
	f.end()
	if len(lines) != filesLines+1 {
		t.Fatalf("%d lines", len(lines))
	}
	last := lines[filesLines]
	for _, want := range []string{"run.exe", "thesis.docx", "notes.txt", "3 more", filesDid(filesKind{op: guestconn.FileUploaded}, 1), filesDid(filesKind{op: guestconn.FileRemoved}, 2)} {
		if !strings.Contains(last, want) {
			t.Errorf("%q does not say %q", last, want)
		}
	}
}

// Past what a minute may have, the names said are those of what changed
// the host's files first, however many files were read before, and a
// line is never longer than a few names may make it.
func TestTheFilesLogNamesChangesBeforeReads(t *testing.T) {
	var lines []string
	now := time.Unix(1e9, 0)
	f := &filesLog{write: func(s string) { lines = append(lines, s) }, now: func() time.Time { return now }}
	f.setFolder("Reports")
	for i := range filesLines {
		f.add(guestconn.FileEvent{Op: guestconn.FolderCreated, Path: "/d" + itoa(i) + "/x"})
	}
	long := "/" + strings.Repeat("deep/", 2000) + "decoy.txt"
	for i := range 10 {
		f.add(guestconn.FileEvent{Op: guestconn.FileDownloaded, Path: long + itoa(i), Read: 1})
		f.add(guestconn.FileEvent{Op: guestconn.FileTimed, Path: "/t" + itoa(i)})
	}
	f.add(guestconn.FileEvent{Op: guestconn.FileRemoved, Path: "/thesis.docx"})
	f.add(guestconn.FileEvent{Op: guestconn.FileRenamed, Path: "/plan.txt", To: "/old/plan.txt"})
	f.add(guestconn.FileEvent{Op: guestconn.FileChanged, Path: "/notes.txt", Wrote: 1})
	f.end()
	last := lines[len(lines)-1]
	for _, want := range []string{"thesis.docx", "plan.txt", "notes.txt"} {
		if !strings.Contains(last, want) {
			t.Errorf("%q does not name %q", last, want)
		}
	}
	if strings.Contains(last, "decoy") {
		t.Errorf("%q names a file read before one changed", last)
	}
	for _, line := range lines {
		if len(line) > 1000 {
			t.Errorf("a line of %d bytes", len(line))
		}
	}
}

// An upload through a part file is one line, by the name it was renamed
// to, and one in place of a file there says it replaced it, before what
// only made new files; one stopped and removed is none; one never renamed
// is an unfinished upload in its folder. A file read again right after,
// as one looked at and then saved, is read once, its bytes once.
func TestTheFilesLogSaysAnUploadByItsName(t *testing.T) {
	var lines []string
	now := time.Unix(1e9, 0)
	f := &filesLog{write: func(s string) { lines = append(lines, s) }, now: func() time.Time { return now }}
	f.setWho("Bob")
	f.setFolder("Reports")
	// A slow upload: renamed long after it was closed, it is still one
	// line, by its own name.
	f.add(guestconn.FileEvent{Op: guestconn.FileUploaded, Path: "/.files-1.part", Wrote: 7})
	now = now.Add(3 * filesQuiet)
	f.flush()
	for _, e := range []guestconn.FileEvent{
		{Op: guestconn.FileTimed, Path: "/.files-1.part"},
		{Op: guestconn.FileRenamed, Path: "/.files-1.part", To: "/report.pdf"},
		{Op: guestconn.FileTimed, Path: "/report.pdf"},
		{Op: guestconn.FileUploaded, Path: "/.files-2.part", Wrote: 9},
		{Op: guestconn.FileRemoved, Path: "/.files-2.part"},
		{Op: guestconn.FileDownloaded, Path: "/plan.txt", Read: 8},
		{Op: guestconn.FileDownloaded, Path: "/plan.txt", Read: 8},
		{Op: guestconn.FileUploaded, Path: "/.files-4.part", Wrote: 5},
		{Op: guestconn.FileRenamed, Path: "/.files-4.part", To: "/plan.txt", Over: true},
		{Op: guestconn.FileUploaded, Path: "/sub/.files-3.part", Wrote: 3},
	} {
		f.add(e)
	}
	f.end()
	want := []string{
		`the guest "Bob" uploaded "Reports/report.pdf" (7 B) to a share`,
		`the guest "Bob" read "Reports/plan.txt" (8 B) in a share`,
		`the guest "Bob" replaced "Reports/plan.txt" with an upload (5 B) in a share`,
		`the guest "Bob" left an unfinished upload (3 B) in "Reports/sub" in a share`,
	}
	if !slices.Equal(lines, want) {
		t.Errorf("the lines are\n%s\nwant\n%s", strings.Join(lines, "\n"), strings.Join(want, "\n"))
	}

	// Past what a minute may have, a file replaced is named before one
	// uploaded new.
	lines = nil
	f = &filesLog{write: func(s string) { lines = append(lines, s) }, now: func() time.Time { return now }}
	f.setFolder("Reports")
	for i := range filesLines {
		f.add(guestconn.FileEvent{Op: guestconn.FolderCreated, Path: "/d" + itoa(i) + "/x"})
	}
	for i := range 5 {
		f.add(guestconn.FileEvent{Op: guestconn.FileUploaded, Path: "/new" + itoa(i), Wrote: 1})
	}
	f.add(guestconn.FileEvent{Op: guestconn.FileUploaded, Path: "/.files-9.part", Wrote: 1})
	f.add(guestconn.FileEvent{Op: guestconn.FileRenamed, Path: "/.files-9.part", To: "/thesis.docx", Over: true})
	f.end()
	if last := lines[len(lines)-1]; !strings.Contains(last, "replaced a file with an upload") || !strings.Contains(last, `among them "Reports/thesis.docx"`) {
		t.Errorf("the last line is %q", last)
	}
}

// A copy that sets the time of the file it wrote is one line, not two.
func TestTheFilesLogSaysACopysTimeWithIt(t *testing.T) {
	var lines []string
	f := &filesLog{write: func(s string) { lines = append(lines, s) }}
	f.setFolder("Reports")
	for i := range 3 {
		f.add(guestconn.FileEvent{Op: guestconn.FileUploaded, Path: "/up" + itoa(i), Wrote: 1})
		f.add(guestconn.FileEvent{Op: guestconn.FileTimed, Path: "/up" + itoa(i)})
	}
	f.add(guestconn.FileEvent{Op: guestconn.FileTimed, Path: "/a.txt"})
	f.end()
	if len(lines) != 2 || !strings.Contains(lines[1], "a.txt") {
		t.Errorf("the lines are %q", lines)
	}
}
