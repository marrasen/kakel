package remote

import (
	"errors"
	"fmt"
	"io/fs"
	"log"
	"net"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/pkg/sftp"
)

// sftpOn is an SFTP client on a server whose home folder is home.
func sftpOn(t *testing.T, home string) *sftp.Client {
	t.Helper()
	a, b := net.Pipe()
	srv, err := sftp.NewServer(b, sftp.WithServerWorkingDirectory(home))
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = srv.Serve() }()
	c, err := sftp.NewClientPipe(a, a)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close(); _ = srv.Close() })
	return c
}

// withBlock is b.withBlock(old), which must not fail.
func withBlock(t *testing.T, b authBlock, old []byte) []byte {
	t.Helper()
	got, err := b.withBlock(old)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

var block = authBlock{network: "n1", name: "Home", lines: []string{
	"ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOqYLvL0QOBpn1xRmq7qhP9qWnYCi1l8k6s3oBzVbJ9d kakel:laptop",
}}

// The block goes at the end of a file that has none, and lines of the
// user's around it are kept byte for byte.
func TestTheBlockKeepsTheUsersLines(t *testing.T) {
	own := "# mine\r\nssh-rsa AAAA mine@old\r\n"
	got := string(withBlock(t, block, []byte(own)))
	if !strings.HasPrefix(got, own) {
		t.Fatalf("the user's lines changed:\n%q", got)
	}
	if !strings.Contains(got, block.lines[0]+"\r\n") {
		t.Fatalf("the block's lines don't take the file's line ends:\n%q", got)
	}
	// Written again: the same file.
	if again := string(withBlock(t, block, []byte(got))); again != got {
		t.Fatalf("written twice it changed:\n%q\n%q", got, again)
	}
	// The user adds a line after it; a new block keeps it.
	after := got + "ssh-ed25519 AAAA mine@new\r\n"
	two := block
	two.lines = append([]string{"ssh-ed25519 AAAAother kakel:desktop"}, block.lines...)
	next := string(withBlock(t, two, []byte(after)))
	if !strings.HasPrefix(next, own) || !strings.HasSuffix(next, "mine@new\r\n") || !strings.Contains(next, "kakel:desktop") {
		t.Fatalf("a new block:\n%q", next)
	}
	// No lines: the block goes, and the user's lines stay.
	none := authBlock{network: "n1"}
	if left := string(withBlock(t, none, []byte(next))); left != own+"ssh-ed25519 AAAA mine@new\r\n" {
		t.Fatalf("without lines, left %q", left)
	}
	// Another network's block is left alone.
	other := authBlock{network: "n2", lines: []string{"ssh-ed25519 AAAAx kakel:far"}}
	both := withBlock(t, other, []byte(got))
	if !strings.Contains(string(both), block.lines[0]) || !strings.Contains(string(both), "kakel:far") {
		t.Fatalf("two networks:\n%q", both)
	}
}

// Over SFTP the block lands in ~/.ssh/authorized_keys, made private
// where there was none, and a second write that changes nothing writes
// nothing.
func TestTheBlockIsWrittenOverSFTP(t *testing.T) {
	admins := ownAdmins(t)
	home := t.TempDir()
	c := sftpOn(t, home)
	changed, note, err := writeAuthorizedKeys(c, block)
	if err != nil || note != "" || len(changed) != onWindows(1) {
		t.Fatalf("first write: %v %q %v", changed, note, err)
	}
	file := filepath.Join(home, ".ssh", "authorized_keys")
	raw, err := os.ReadFile(file)
	if err != nil || !strings.Contains(string(raw), block.lines[0]) {
		t.Fatalf("authorized_keys holds %q, %v", raw, err)
	}
	if raw, err := os.ReadFile(admins); runtime.GOOS == "windows" && (err != nil || !strings.Contains(string(raw), block.lines[0])) {
		t.Fatalf("administrators_authorized_keys holds %q, %v", raw, err)
	}
	// Windows has no permission bits for Go to read.
	if fi, _ := os.Stat(file); runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600 {
		t.Errorf("authorized_keys is %v, want 0600", fi.Mode().Perm())
	}
	if left, _ := filepath.Glob(file + ".kakel-*"); len(left) > 0 {
		t.Errorf("the file written beside it is left: %v", left)
	}
	changed, _, err = writeAuthorizedKeys(c, block)
	if err != nil || len(changed) != 0 {
		t.Fatalf("second write changed %v, %v", changed, err)
	}
	// A kakel removed: its line goes.
	changed, _, err = writeAuthorizedKeys(c, authBlock{network: "n1"})
	raw, _ = os.ReadFile(file)
	if err != nil || len(changed) != onWindows(1) || strings.Contains(string(raw), "kakel:laptop") {
		t.Fatalf("after removing: %v %v %q", changed, err, raw)
	}
}

// An end line with spaces around it still ends the block. A start line
// with no end line after it is refused, and the user's lines after it
// are not lost.
func TestABlockWithNoEndIsLeftAlone(t *testing.T) {
	own := "ssh-rsa AAAA mine@old\n"
	written := string(withBlock(t, block, []byte(own)))
	spaced := strings.Replace(written, block.end(), "  "+block.end()+" \t", 1) + "ssh-ed25519 AAAA mine@after\n"
	got := string(withBlock(t, authBlock{network: "n1"}, []byte(spaced)))
	if got != own+"ssh-ed25519 AAAA mine@after\n" {
		t.Fatalf("with spaces around the end line, left %q", got)
	}
	cut := strings.Replace(written, block.end()+"\n", "", 1) + "ssh-ed25519 AAAA mine@after\n"
	if _, err := block.withBlock([]byte(cut)); !errors.Is(err, ErrNoBlockEnd) {
		t.Fatalf("with no end line, err = %v, want ErrNoBlockEnd", err)
	}
	home := t.TempDir()
	file := filepath.Join(home, ".ssh", "authorized_keys")
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(cut), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := writeAuthorizedKeys(sftpOn(t, home), authBlock{network: "n1"}); !errors.Is(err, ErrNoBlockEnd) {
		t.Fatalf("over SFTP, err = %v, want ErrNoBlockEnd", err)
	}
	if raw, _ := os.ReadFile(file); string(raw) != cut {
		t.Fatalf("the file changed:\n%q", raw)
	}
}

// A file larger than kakel reads is left as it is, not written back cut
// short.
func TestALargeFileIsLeftAlone(t *testing.T) {
	home := t.TempDir()
	file := filepath.Join(home, ".ssh", "authorized_keys")
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		t.Fatal(err)
	}
	big := strings.Repeat("ssh-ed25519 AAAA mine@a-long-line-to-fill-the-file\n", mostAuthKeys/40)
	if err := os.WriteFile(file, []byte(big), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := writeAuthorizedKeys(sftpOn(t, home), block); err == nil || !strings.Contains(err.Error(), "larger than") {
		t.Fatalf("err = %v, want one saying it is too large", err)
	}
	if raw, _ := os.ReadFile(file); string(raw) != big {
		t.Fatalf("the file changed: %d bytes, had %d", len(raw), len(big))
	}
}

// Two kakels writing at once never leave the machine without its
// authorized_keys, and the user's lines are always there.
func TestTwoWritersAtOnceKeepTheFile(t *testing.T) {
	ownAdmins(t)
	home := t.TempDir()
	file := filepath.Join(home, ".ssh", "authorized_keys")
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		t.Fatal(err)
	}
	own := "ssh-rsa AAAA mine@old\n"
	if err := os.WriteFile(file, []byte(own), 0o600); err != nil {
		t.Fatal(err)
	}
	c1, c2 := sftpOn(t, home), sftpOn(t, home)
	for round := range 30 {
		var wg sync.WaitGroup
		errs := make([]error, 2)
		for i, c := range []*sftp.Client{c1, c2} {
			wg.Add(1)
			go func() {
				defer wg.Done()
				b := block
				b.lines = []string{fmt.Sprintf("ssh-ed25519 AAAA%d%d kakel:writer", round, i)}
				_, _, errs[i] = writeAuthorizedKeys(c, b)
			}()
		}
		wg.Wait()
		raw, err := os.ReadFile(file)
		if err != nil {
			t.Fatalf("round %d: authorized_keys is gone: %v (writers said %v)", round, err, errs)
		}
		if !strings.HasPrefix(string(raw), own) {
			t.Fatalf("round %d: the user's lines are lost:\n%q", round, raw)
		}
		if strings.Count(string(raw), "kakel:writer") != 1 {
			t.Fatalf("round %d: want one block line:\n%q", round, raw)
		}
	}
	if left, _ := filepath.Glob(file + ".kakel-*"); len(left) > 0 {
		t.Errorf("files written beside it are left: %v", left)
	}
}

// A link is written through, to the file it names; a Windows machine's
// file is written in place, so it keeps its permissions, and a Unix
// machine's is replaced whole.
func TestLinksAndInPlace(t *testing.T) {
	home := t.TempDir()
	c := sftpOn(t, home)
	real := filepath.Join(home, "keys-real")
	if err := os.WriteFile(real, []byte("ssh-rsa AAAA mine@old\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// Windows links need rights of their own, and its SFTP servers
	// tell of them unevenly: the link half is a Unix one.
	if runtime.GOOS != "windows" {
		link := filepath.Join(home, "authorized_keys")
		if err := os.Symlink("keys-real", link); err != nil {
			t.Fatal(err)
		}
		if _, err := writeBlock(c, sftpPath(link), block, false); err != nil {
			t.Fatal(err)
		}
		if fi, err := os.Lstat(link); err != nil || fi.Mode()&os.ModeSymlink == 0 {
			t.Fatalf("the link was written over: %v %v", fi, err)
		}
		if raw, _ := os.ReadFile(real); !strings.Contains(string(raw), "kakel:laptop") || !strings.HasPrefix(string(raw), "ssh-rsa AAAA mine@old\n") {
			t.Fatalf("the file linked to holds %q", raw)
		}
	} else if _, err := writeBlock(c, sftpPath(real), block, false); err != nil {
		t.Fatal(err)
	}
	before, _ := os.Stat(real)
	if _, err := writeBlock(c, sftpPath(real), authBlock{network: "n1"}, true); err != nil {
		t.Fatal(err)
	}
	after, _ := os.Stat(real)
	if !os.SameFile(before, after) {
		t.Fatal("written in place, the file was replaced")
	}
	if raw, _ := os.ReadFile(real); string(raw) != "ssh-rsa AAAA mine@old\n" {
		t.Fatalf("in place, left %q", raw)
	}
	if _, err := writeBlock(c, sftpPath(real), block, false); err != nil {
		t.Fatal(err)
	}
	if again, _ := os.Stat(real); os.SameFile(after, again) {
		t.Fatal("on Unix, the file was not replaced whole")
	}
}

// Two kakels writing a Windows machine's file in place at once take
// turns at the lock: the user's lines are there after every round, and
// no lock is left behind.
func TestTwoWritersInPlaceKeepTheUsersLines(t *testing.T) {
	home := t.TempDir()
	file := filepath.Join(home, "authorized_keys")
	own := "ssh-rsa AAAA mine@old\nssh-rsa BBBB mine@other\n"
	if err := os.WriteFile(file, []byte(own), 0o600); err != nil {
		t.Fatal(err)
	}
	c1, c2 := sftpOn(t, home), sftpOn(t, home)
	for round := range 50 {
		var wg sync.WaitGroup
		errs := make([]error, 2)
		for i, c := range []*sftp.Client{c1, c2} {
			wg.Add(1)
			go func() {
				defer wg.Done()
				b := block
				// Lengths differ round to round, so the file both grows
				// and shrinks in place.
				b.lines = []string{fmt.Sprintf("ssh-ed25519 AAAA%s%d kakel:writer", strings.Repeat("x", (round*7+i*13)%40), i)}
				_, errs[i] = writeBlock(c, sftpPath(file), b, true)
			}()
		}
		wg.Wait()
		if err := errors.Join(errs...); err != nil {
			t.Fatalf("round %d: %v", round, err)
		}
		raw, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(string(raw), own) {
			t.Fatalf("round %d: the user's lines are lost:\n%q", round, raw)
		}
		if strings.Count(string(raw), "kakel:writer") != 1 || !strings.HasSuffix(string(raw), block.end()+"\n") {
			t.Fatalf("round %d: want one whole block:\n%q", round, raw)
		}
	}
	if _, err := os.Stat(file + lockSuffix); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the lock is left: %v", err)
	}
}

// A lock another kakel holds is waited for, and the file left alone
// when it isn't let go; a lock left long ago is taken over; and the
// lock is removed after a write that fails.
func TestTheLockIsWaitedForTakenOverAndRemoved(t *testing.T) {
	oldWait := lockWait
	lockWait = 300 * time.Millisecond
	t.Cleanup(func() { lockWait = oldWait })
	home := t.TempDir()
	c := sftpOn(t, home)
	file := filepath.Join(home, "authorized_keys")
	own := "ssh-rsa AAAA mine@old\n"
	if err := os.WriteFile(file, []byte(own), 0o600); err != nil {
		t.Fatal(err)
	}
	lock := file + lockSuffix
	if err := os.WriteFile(lock, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := writeBlock(c, sftpPath(file), block, true); err == nil || !strings.Contains(err.Error(), lockSuffix) {
		t.Fatalf("with the lock held, writeBlock = %v; want an error naming the lock", err)
	}
	if raw, _ := os.ReadFile(file); string(raw) != own {
		t.Fatalf("with the lock held, the file changed: %q", raw)
	}
	// Seen unchanged for lockStale by this kakel's clock, it is taken
	// over.
	advance := fakeLockClock(t)
	advance(lockStale)
	if did, err := writeBlock(c, sftpPath(file), block, true); err != nil || !did {
		t.Fatalf("with a stale lock, writeBlock = %v, %v", did, err)
	}
	if left, _ := filepath.Glob(lock + "*"); len(left) > 0 {
		t.Fatalf("locks are left: %v", left)
	}
	if err := os.WriteFile(file, []byte(own+block.begin()+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := writeBlock(c, sftpPath(file), block, false); !errors.Is(err, ErrNoBlockEnd) {
		t.Fatalf("with no end line, writeBlock = %v", err)
	}
	if _, err := os.Stat(lock); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the lock is left after a failed write: %v", err)
	}
}

// fakeLockClock has lockNow tell a clock of the test's own, and returns
// what moves it on.
func fakeLockClock(t *testing.T) (advance func(time.Duration)) {
	t.Helper()
	var mu sync.Mutex
	now := time.Now()
	old := lockNow
	lockNow = func() time.Time { mu.Lock(); defer mu.Unlock(); return now }
	t.Cleanup(func() { lockNow = old })
	return func(d time.Duration) { mu.Lock(); now = now.Add(d); mu.Unlock() }
}

// setLockTimes sets lockWait and lockStale for one test.
// A takeover's settle stays well under both, and its bound under the
// settle, as in kakel itself.
func setLockTimes(t *testing.T, wait, stale time.Duration) {
	t.Helper()
	oldWait, oldStale, oldSettle, oldBound := lockWait, lockStale, lockSettle, lockBound
	lockWait, lockStale = wait, stale
	lockSettle = min(lockSettle, stale/3, wait)
	lockBound = lockSettle / 2
	t.Cleanup(func() { lockWait, lockStale, lockSettle, lockBound = oldWait, oldStale, oldSettle, oldBound })
}

// A lock's time on the server says nothing of its age, whichever way
// the server's clock is off: it is taken over only once this kakel has
// seen it unchanged for lockStale by its own clock.
func TestAStaleLockIsToldByKakelsOwnClock(t *testing.T) {
	setLockTimes(t, 200*time.Millisecond, time.Minute)
	for _, skew := range []time.Duration{-time.Hour, time.Hour} {
		t.Run(skew.String(), func(t *testing.T) {
			advance := fakeLockClock(t)
			home := t.TempDir()
			c := sftpOn(t, home)
			file := filepath.Join(home, "authorized_keys")
			lock := file + lockSuffix
			if err := os.WriteFile(lock, []byte("someone-else\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			at := time.Now().Add(skew)
			if err := os.Chtimes(lock, at, at); err != nil {
				t.Fatal(err)
			}
			if _, err := writeBlock(c, sftpPath(file), block, true); err == nil {
				t.Fatal("a lock just seen was taken over")
			}
			advance(lockStale / 2)
			if _, err := writeBlock(c, sftpPath(file), block, true); err == nil {
				t.Fatal("a lock seen for half of lockStale was taken over")
			}
			advance(lockStale / 2)
			if did, err := writeBlock(c, sftpPath(file), block, true); err != nil || !did {
				t.Fatalf("a lock seen unchanged for lockStale: writeBlock = %v, %v", did, err)
			}
			if _, err := os.Stat(lock); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("the lock is left: %v", err)
			}
		})
	}
}

// A lock that changes is seen afresh: a kakel that writes again and
// again is never taken to have gone.
func TestALockThatChangesIsSeenAfresh(t *testing.T) {
	setLockTimes(t, 200*time.Millisecond, time.Minute)
	advance := fakeLockClock(t)
	home := t.TempDir()
	c := sftpOn(t, home)
	file := filepath.Join(home, "authorized_keys")
	lock := file + lockSuffix
	for i := range 3 {
		if err := os.WriteFile(lock, []byte(fmt.Sprintf("holder-%d\n", i)), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := writeBlock(c, sftpPath(file), block, true); err == nil {
			t.Fatalf("round %d: a lock that changed was taken over", i)
		}
		advance(lockStale * 2 / 3)
	}
}

// A kakel that stalls holding the lock, and has it taken over, writes
// nothing when it goes on, and leaves the lock of the kakel that took
// it over alone.
func TestASlowHolderWritesNothingAndLeavesTheNewLock(t *testing.T) {
	setLockTimes(t, 10*time.Second, time.Second)
	home := t.TempDir()
	file := filepath.Join(home, "authorized_keys")
	lock := file + lockSuffix
	own := "ssh-rsa AAAA mine@old\n"
	if err := os.WriteFile(file, []byte(own), 0o600); err != nil {
		t.Fatal(err)
	}
	cA, cB := sftpOn(t, home), sftpOn(t, home)
	aIn, bIn, aDone := make(chan struct{}), make(chan struct{}), make(chan struct{})
	// B goes on only when the lock and the file have been looked at.
	looked := make(chan struct{})
	letB := sync.OnceFunc(func() { close(looked) })
	defer letB()
	var calls sync.Mutex
	n := 0
	beforeAuthWrite = func(string) {
		calls.Lock()
		n++
		me := n
		calls.Unlock()
		switch me {
		case 1: // A, holding the lock: stalls until B has taken it.
			close(aIn)
			<-bIn
		case 2: // B, holding the lock it took over: waits for A, and the look.
			close(bIn)
			<-looked
		}
	}
	t.Cleanup(func() { beforeAuthWrite = nil })
	bA, bB := block, block
	bA.lines = []string{"ssh-ed25519 AAAAslow kakel:slow"}
	bB.lines = []string{"ssh-ed25519 AAAAnew kakel:new"}
	var errA, errB error
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		defer close(aDone)
		_, errA = writeBlock(cA, sftpPath(file), bA, true)
	}()
	<-aIn
	tokA, _ := os.ReadFile(lock)
	go func() {
		defer wg.Done()
		_, errB = writeBlock(cB, sftpPath(file), bB, true)
	}()
	<-aDone
	if !errors.Is(errA, errLockLost) {
		t.Fatalf("the slow holder: writeBlock = %v; want errLockLost", errA)
	}
	if tok, err := os.ReadFile(lock); err != nil || string(tok) == string(tokA) {
		t.Fatalf("the new holder's lock: %q, %v (the slow one's was %q)", tok, err, tokA)
	}
	if raw, _ := os.ReadFile(file); string(raw) != own {
		t.Fatalf("the slow holder wrote: %q", raw)
	}
	letB()
	wg.Wait()
	if errB != nil {
		t.Fatal(errB)
	}
	raw, _ := os.ReadFile(file)
	if !strings.Contains(string(raw), "kakel:new") || strings.Contains(string(raw), "kakel:slow") || !strings.HasPrefix(string(raw), own) {
		t.Fatalf("after both, the file holds %q", raw)
	}
	if _, err := os.Stat(lock); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the lock is left: %v", err)
	}
}

// Three kakels finding the same stale lock take turns: none writes over
// another, the user's lines and one whole block are there after every
// round, and no lock is left.
func TestThreeWritersWithAStaleLock(t *testing.T) {
	setLockTimes(t, 10*time.Second, time.Second)
	home := t.TempDir()
	file := filepath.Join(home, "authorized_keys")
	lock := file + lockSuffix
	own := "ssh-rsa AAAA mine@old\nssh-rsa BBBB mine@other\n"
	if err := os.WriteFile(file, []byte(own), 0o600); err != nil {
		t.Fatal(err)
	}
	cs := []*sftp.Client{sftpOn(t, home), sftpOn(t, home), sftpOn(t, home)}
	for round := range 8 {
		if err := os.WriteFile(lock, []byte(fmt.Sprintf("gone-%d\n", round)), 0o600); err != nil {
			t.Fatal(err)
		}
		var wg sync.WaitGroup
		errs := make([]error, len(cs))
		for i, c := range cs {
			wg.Add(1)
			go func() {
				defer wg.Done()
				b := block
				b.lines = []string{fmt.Sprintf("ssh-ed25519 AAAA%s%d kakel:writer", strings.Repeat("y", (round*5+i*11)%30), i)}
				_, errs[i] = writeBlock(c, sftpPath(file), b, true)
			}()
		}
		wg.Wait()
		wrote := 0
		for _, err := range errs {
			switch {
			case err == nil:
				wrote++
			case !errors.Is(err, errLockLost):
				t.Fatalf("round %d: %v", round, err)
			}
		}
		if wrote == 0 {
			t.Fatalf("round %d: no writer wrote: %v", round, errs)
		}
		raw, _ := os.ReadFile(file)
		if !strings.HasPrefix(string(raw), own) || strings.Count(string(raw), "kakel:writer") != 1 || !strings.HasSuffix(string(raw), block.end()+"\n") {
			t.Fatalf("round %d: the file holds %q", round, raw)
		}
		if _, err := os.Stat(lock); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("round %d: the lock is left: %v", round, err)
		}
	}
}

// A write in place that stops before the file is cut, as when the
// connection drops, leaves blank lines after kakel's block, never a key
// taken out of it, and the next write tidies them away.
func TestAWriteInPlaceCutShortKeepsNoRemovedKey(t *testing.T) {
	home := t.TempDir()
	file := filepath.Join(home, "authorized_keys")
	own := "ssh-rsa AAAA mine@old\n"
	two := block
	two.lines = append(slices.Clone(block.lines), "ssh-ed25519 AAAAremovedkeyremovedkeyremovedkey kakel:removed")
	if err := os.WriteFile(file, withBlock(t, two, []byte(own)), 0o600); err != nil {
		t.Fatal(err)
	}
	c := sftpOn(t, home)
	old := cutInPlace
	cutInPlace = func(f *sftp.File, n int64) error {
		_ = c.Close()
		return errors.New("the connection dropped")
	}
	t.Cleanup(func() { cutInPlace = old })
	if _, err := writeBlock(c, sftpPath(file), block, true); err == nil {
		t.Fatal("a write cut short reported no error")
	}
	cutInPlace = old
	raw, _ := os.ReadFile(file)
	if strings.Contains(string(raw), "kakel:removed") {
		t.Fatalf("the removed key is still there: %q", raw)
	}
	if !strings.HasPrefix(string(raw), string(withBlock(t, block, []byte(own)))) || strings.TrimRight(string(raw), "\n") != strings.TrimRight(string(withBlock(t, block, []byte(own))), "\n") {
		t.Fatalf("the file left holds %q", raw)
	}
	_ = os.Remove(file + lockSuffix)
	c2 := sftpOn(t, home)
	if _, err := writeBlock(c2, sftpPath(file), block, true); err != nil {
		t.Fatal(err)
	}
	if raw, _ := os.ReadFile(file); string(raw) != string(withBlock(t, block, []byte(own))) {
		t.Fatalf("the next write left %q", raw)
	}
}

// What a write cut short leaves after kakel's block, up to a stray end
// line, is kakel's, as is a second block; the user's lines around them
// stay.
func TestALeftoverTailIsKakels(t *testing.T) {
	b, e := block.begin(), block.end()
	k := block.lines[0]
	for _, tc := range []struct{ name, in, want string }{
		{"tail and end", "u1\n" + b + "\n" + k + "\n" + e + "\nssh-ed25519 AAAAremoved kakel:gone\n" + e + "\nu2\n",
			"u1\n" + b + "\n" + k + "\n" + e + "\nu2\n"},
		{"part of a line", "u1\n" + b + "\n" + k + "\n" + e + "\nmoved kakel:gone\n" + e + "\n",
			"u1\n" + b + "\n" + k + "\n" + e + "\n"},
		{"second block", "u1\n" + b + "\n" + k + "\n" + e + "\nu2\n" + b + "\nssh-ed25519 AAAAold kakel:gone\n" + e + "\nu3\n",
			"u1\n" + b + "\n" + k + "\n" + e + "\nu2\nu3\n"},
		{"stray end alone", "u1\n" + e + "\nu2\n", "u1\nu2\n" + b + "\n" + k + "\n" + e + "\n"},
		{"blank padding", "u1\n" + b + "\n" + k + "\n" + e + "\n\n\n\n", "u1\n" + b + "\n" + k + "\n" + e + "\n"},
		{"user lines after", "u1\n" + b + "\n" + k + "\n" + e + "\nu2\n\n", "u1\n" + b + "\n" + k + "\n" + e + "\nu2\n\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := string(withBlock(t, block, []byte(tc.in))); got != tc.want {
				t.Fatalf("got\n%q\nwant\n%q", got, tc.want)
			}
		})
	}
}

// A lock taken and let go leaves nothing, and unlock leaves another
// kakel's lock alone.
func TestUnlockRemovesOnlyItsOwnLock(t *testing.T) {
	home := t.TempDir()
	c := sftpOn(t, home)
	file := filepath.Join(home, "authorized_keys")
	l, err := lockAuthKeys(c, sftpPath(file))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file+lockSuffix, []byte("someone-else\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := l.held(); !errors.Is(err, errLockLost) {
		t.Fatalf("held() = %v after another kakel took it", err)
	}
	l.unlock()
	if tok, err := os.ReadFile(file + lockSuffix); err != nil || string(tok) != "someone-else\n" {
		t.Fatalf("unlock touched another kakel's lock: %q, %v", tok, err)
	}
}

// Taking kakel's keys off leaves every other line as it was, says what another
// network's kakel has there, and touches nothing where there are none.
func TestKakelsKeysComeOffAndNothingElse(t *testing.T) {
	ownAdmins(t)
	home := t.TempDir()
	c := sftpOn(t, home)
	if got, err := RemoveAuthKeys(c, "n1"); err != nil || len(got.Files) != 0 {
		t.Fatalf("with no .ssh: %+v, %v", got, err)
	}
	if _, err := os.Stat(filepath.Join(home, ".ssh")); err == nil {
		t.Fatal("it made .ssh")
	}
	own := "# mine\nssh-ed25519 AAAA robin@laptop\n"
	other := authBlock{network: "n2", name: "Work", lines: []string{"ssh-ed25519 AAAAx kakel:far"}}
	kept := string(withBlock(t, other, []byte(own)))
	file := filepath.Join(home, ".ssh", "authorized_keys")
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, withBlock(t, block, []byte(kept)), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := RemoveAuthKeys(c, "n1")
	if err != nil || len(got.Files) != 1 || len(got.Others) != 1 || got.Others[0].ID != "n2" || got.Others[0].Name != "Work" || !slices.Equal(got.Others[0].Computers, []string{"far"}) {
		t.Fatalf("%+v, %v", got, err)
	}
	if raw, _ := os.ReadFile(file); string(raw) != kept {
		t.Fatalf("left %q, want %q", raw, kept)
	}
	before, _ := os.Stat(filepath.Dir(file))
	got, err = RemoveAuthKeys(c, "n1")
	after, _ := os.Stat(filepath.Dir(file))
	if err != nil || len(got.Files) != 0 || !before.ModTime().Equal(after.ModTime()) {
		t.Fatalf("a second time: %+v, %v", got, err)
	}
	// With no end line, where kakel's lines end can't be told: left alone.
	cut := own + block.begin() + "\n" + block.lines[0] + "\nssh-ed25519 AAAA robin@desktop\n"
	if err := os.WriteFile(file, []byte(cut), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := RemoveAuthKeys(c, "n1"); !errors.Is(err, ErrNoBlockEnd) {
		t.Fatalf("with no end line: %v", err)
	}
	if raw, _ := os.ReadFile(file); string(raw) != cut {
		t.Fatalf("with no end line, it left %q", raw)
	}
}

// Another network's keys, in the words beta.31 to beta.33 wrote, are named, and come off only when asked for by its ID.
func TestAnotherNetworksKeysComeOffWhenAskedFor(t *testing.T) {
	ownAdmins(t)
	home := t.TempDir()
	c := sftpOn(t, home)
	file := filepath.Join(home, ".ssh", "authorized_keys")
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		t.Fatal(err)
	}
	const own = "ssh-ed25519 AAAA robin@laptop\n"
	const old = "# >>> kakel network n0: your kakels' keys for Home. kakel rewrites this block; add your own lines outside it.\n" +
		"ssh-ed25519 AAAAy kakel:desk\nssh-ed25519 AAAAz kakel:laptop\n# <<< kakel network n0\n"
	if err := os.WriteFile(file, []byte(own+old), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := RemoveAuthKeys(c, "n1")
	if err != nil || len(got.Files) != 0 || len(got.Others) != 1 {
		t.Fatalf("%+v, %v", got, err)
	}
	if o := got.Others[0]; o.ID != "n0" || o.Name != "Home" || !slices.Equal(o.Computers, []string{"desk", "laptop"}) {
		t.Fatalf("it names %+v", o)
	}
	if raw, _ := os.ReadFile(file); string(raw) != own+old {
		t.Fatalf("not asked for, it left %q", raw)
	}
	got, err = RemoveAuthKeys(c, "n1", "n0")
	if err != nil || len(got.Files) != 1 || len(got.Others) != 0 {
		t.Fatalf("asked for: %+v, %v", got, err)
	}
	if raw, _ := os.ReadFile(file); string(raw) != own {
		t.Fatalf("asked for, it left %q", raw)
	}
}

// writeAuthorizedKeys is what kakel beta.31 to beta.33 did: it writes b into ~/.ssh/authorized_keys on the
// machine c is connected to. On a Unix machine the file is written
// beside it, under a name of its own, and moved over it, so a reader
// never sees half of it. On Windows it is written in place, so the
// file keeps its permissions: Windows OpenSSH refuses a file whose
// permissions changed. There it writes administrators_authorized_keys
// too, which Windows OpenSSH reads in place of the user's own file for
// an administrator; where that can't be written, the note says so. It
// returns the files it changed: none when each held b already.
func writeAuthorizedKeys(c *sftp.Client, b authBlock) (changed []string, note string, err error) {
	home, err := c.Getwd()
	if err != nil {
		return nil, "", fmt.Errorf("find the home folder: %w", err)
	}
	m := windowsHome.FindStringSubmatch(home)
	inPlace := m != nil
	dir := path.Join(home, ".ssh")
	if _, err := c.Stat(dir); errors.Is(err, fs.ErrNotExist) {
		if err := c.Mkdir(dir); err != nil {
			return nil, "", fmt.Errorf("make %s: %w", dir, err)
		}
		if !inPlace {
			if err := c.Chmod(dir, 0o700); err != nil {
				log.Printf("remote: keep %s private: %v", dir, err)
			}
		}
	}
	file := path.Join(dir, "authorized_keys")
	did, err := writeBlock(c, file, b, inPlace)
	if err != nil {
		return nil, "", err
	}
	if did {
		changed = append(changed, file)
	}
	if m != nil {
		admins := adminsAuthKeys(m[1])
		did, err := writeBlock(c, admins, b, true)
		switch {
		case err != nil:
			note = "administrators_authorized_keys couldn't be written (" + err.Error() + "): if this account is an administrator, Windows reads only that file, so add the keys there by hand"
		case did:
			changed = append(changed, admins)
		}
	}
	return changed, note, nil
}
