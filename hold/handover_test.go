//go:build unix

package hold

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/marrasen/kakel/vt"
)

// execFailsEnv, set, has the holder this test binary runs fail to run the program it updates to, and takeFailsEnv
// has the copy of it it names fail to take the socket on.
const (
	execFailsEnv = "KAKEL_HOLD_TEST_EXEC_FAILS"
	takeFailsEnv = "KAKEL_HOLD_TEST_TAKE_FAILS"
)

// TestMain runs this test binary as the holder, as kakel -hold, when it is started as one.
func TestMain(m *testing.M) {
	if len(os.Args) > 2 && os.Args[1] == "-hold" {
		if os.Args[2] == AdoptsFlag {
			if err := SayAdopts(os.Stdout); err != nil {
				os.Exit(1)
			}
			os.Exit(0)
		}
		if os.Getenv(execFailsEnv) != "" {
			execInto = func(string, []string, []string) error { return errors.New("the test says no") }
		}
		if name := os.Getenv(takeFailsEnv); name != "" && filepath.Base(os.Args[0]) == name {
			fileListener = func(*os.File) (net.Listener, error) { return nil, errors.New("the test says no") }
		}
		if err := Main(os.Args[2]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// updating starts a holder of its own for the test from one copy of this test binary, and returns a client that
// started it and one that runs another copy.
func updating(t *testing.T) (Client, Client) {
	t.Helper()
	t.Setenv("SHELL", "/bin/sh")
	// Short, for the socket's path
	dir, err := os.MkdirTemp("", "hold")
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	a, b := filepath.Join(bin, "a"), filepath.Join(bin, "b")
	for _, exe := range []string{a, b} {
		if err := os.WriteFile(exe, body, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	c := Client{Dir: dir, Exe: a}
	t.Cleanup(func() {
		if pid, err := pidIn(dir); err == nil {
			_ = syscall.Kill(pid, syscall.SIGTERM)
		}
		for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
			if _, err := os.Stat(SocketIn(dir)); errors.Is(err, os.ErrNotExist) {
				break
			}
		}
		if log, err := os.ReadFile(filepath.Join(dir, "log")); err == nil && t.Failed() {
			t.Logf("the holder's log:\n%s", log)
		}
		_ = os.RemoveAll(dir)
	})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := c.Ensure(ctx); err != nil {
		t.Fatal(err)
	}
	return c, Client{Dir: dir, Exe: b}
}

// pidIn is the process ID of the holder in dir.
func pidIn(dir string) (int, error) {
	b, err := os.ReadFile(PIDIn(dir))
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(strings.TrimSpace(string(b)))
}

// printing starts a shell that prints lines 0 to n-1, a few at a time, and then "done", and waits for it to be under
// way.
func printing(t *testing.T, c Client, n int) *Pane {
	t.Helper()
	p, err := c.Start(Start{Command: []string{"/bin/sh"}, Scrollback: 2 * n}, 80, 24, vt.DefaultPalette())
	if err != nil {
		t.Fatal(err)
	}
	read := reading(p)
	line := fmt.Sprintf("X=kept-$$; i=0; while [ $i -lt %d ]; do echo line $i; i=$((i+1)); [ $((i%%20)) = 0 ] && sleep 0.02; done; echo done $X\n", n)
	if _, err := p.Write([]byte(line)); err != nil {
		t.Fatal(err)
	}
	await(t, read, `line 100\r?\n`)
	p.Detach()
	return p
}

// escapes are the sequences a screen is drawn with.
var escapes = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]|\x1b\][^\x07]*\x07|\x1b[()][0-9A-Za-z]|\x1b[=>78]`)

// allLines says when what draws a screen and what follows it misses a line of 0 to n-1, or has one out of order.
func allLines(t *testing.T, got string, n int) {
	t.Helper()
	text := escapes.ReplaceAllString(got, " ")
	want := 0
	for _, m := range regexp.MustCompile(`line\s+(\d+)`).FindAllStringSubmatch(text, -1) {
		i, _ := strconv.Atoi(m[1])
		if i != want {
			t.Fatalf("line %d where %d was due", i, want)
		}
		want++
	}
	if want != n {
		t.Fatalf("%d lines of %d", want, n)
	}
}

// An update while a shell prints keeps the holder's process, and the shell with every line it printed, and its exit
// status.
func TestAnUpdateKeepsEveryShell(t *testing.T) {
	c, newer := updating(t)
	const n = 3000
	p := printing(t, c, n)
	was, err := pidIn(c.Dir)
	if err != nil {
		t.Fatal(err)
	}
	updated, err := newer.Update(context.Background())
	if err != nil || !updated {
		t.Fatalf("updated %v: %v", updated, err)
	}
	if now, err := pidIn(c.Dir); err != nil || now != was {
		t.Fatalf("the holder was %d, and is %d: %v", was, now, err)
	}
	shells, err := newer.List()
	if err != nil || len(shells) != 1 || shells[0].ID != p.ID() || shells[0].Ended {
		t.Fatalf("listed %+v, %v", shells, err)
	}
	again, err := newer.Attach(p.ID(), 80, 24, vt.DefaultPalette())
	if err != nil {
		t.Fatal(err)
	}
	read := reading(again)
	await(t, read, `done kept-\d+`)
	got, _ := read()
	if strings.Count(got, "done kept-") != 1 {
		t.Fatalf("the shell ended before the update:\n%q", got)
	}
	allLines(t, got, n)
	if _, err := again.Write([]byte("exit 3\n")); err != nil {
		t.Fatal(err)
	}
	var exit *ExitError
	if err := again.Wait(); !errors.As(err, &exit) || exit.Code != 3 {
		t.Fatalf("the shell ended with %v", err)
	}
}

// An update that fails keeps every shell as it was, with every line it printed meanwhile, and says why.
func TestAFailedUpdateKeepsEveryShell(t *testing.T) {
	t.Setenv(execFailsEnv, "1")
	c, newer := updating(t)
	const n = 1000
	p := printing(t, c, n)
	updated, err := newer.Update(context.Background())
	if updated || err == nil || !strings.Contains(err.Error(), "the test says no") {
		t.Fatalf("updated %v: %v", updated, err)
	}
	again, err := c.Attach(p.ID(), 80, 24, vt.DefaultPalette())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = again.Close() })
	read := reading(again)
	await(t, read, `done kept-\d+`)
	got, _ := read()
	allLines(t, got, n)
	// And a new shell starts after it
	q, err := c.Start(Start{Command: []string{"/bin/sh"}}, 40, 10, vt.DefaultPalette())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = q.Close() })
}

// A shell that ended before an update is still there after it, with its exit status.
func TestAnEndedShellIsHandedOver(t *testing.T) {
	c, newer := updating(t)
	p, err := c.Start(Start{Command: []string{"/bin/sh", "-c", "echo bye; exit 4"}}, 40, 10, vt.DefaultPalette())
	if err != nil {
		t.Fatal(err)
	}
	p.Detach()
	for end := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		shells, err := c.List()
		if err == nil && len(shells) == 1 && shells[0].Ended {
			break
		}
		if time.Now().After(end) {
			t.Fatalf("listed %+v, %v", shells, err)
		}
	}
	if updated, err := newer.Update(context.Background()); err != nil || !updated {
		t.Fatalf("updated %v: %v", updated, err)
	}
	again, err := newer.Attach(p.ID(), 40, 10, vt.DefaultPalette())
	if err != nil {
		t.Fatal(err)
	}
	read := reading(again)
	await(t, read, `bye`)
	var exit *ExitError
	if err := again.Wait(); !errors.As(err, &exit) || exit.Code != 4 {
		t.Fatalf("the shell ended with %v", err)
	}
}

// A holder is not updated while a kakel is attached to one of its shells, nor to a program that cannot take its
// shells on, nor to the program it runs.
func TestAnUpdateIsRefusedWhenItCannotBe(t *testing.T) {
	c, newer := updating(t)
	if updated, err := c.Update(context.Background()); err != nil || updated {
		t.Fatalf("the same program: updated %v: %v", updated, err)
	}
	p, err := c.Start(Start{Command: []string{"/bin/sh"}}, 40, 10, vt.DefaultPalette())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.Close() })
	go func() { _, _ = io.Copy(io.Discard, p) }()
	if _, err := newer.Update(context.Background()); err == nil || !strings.Contains(err.Error(), "attached") {
		t.Fatalf("attached: %v", err)
	}
	other := Client{Dir: c.Dir, Exe: "/bin/true"}
	if _, err := other.Update(context.Background()); err == nil || !strings.Contains(err.Error(), "cannot take on") {
		t.Fatalf("another program: %v", err)
	}
	if _, err := p.Write([]byte("echo still here\n")); err != nil {
		t.Fatal(err)
	}
}

// A quiet shell is handed over, and handed over again by the program it went to.
func TestAQuietShellIsHandedOverTwice(t *testing.T) {
	c, newer := updating(t)
	p, err := c.Start(Start{Command: []string{"/bin/sh"}}, 40, 10, vt.DefaultPalette())
	if err != nil {
		t.Fatal(err)
	}
	read := reading(p)
	if _, err := p.Write([]byte("X=kept-$$; echo ready $X\n")); err != nil {
		t.Fatal(err)
	}
	x := await(t, read, `ready (kept-\d+)`)[1]
	p.Detach()
	for _, to := range []Client{newer, c} {
		if updated, err := to.Update(context.Background()); err != nil || !updated {
			t.Fatalf("updated to %s %v: %v", to.Exe, updated, err)
		}
	}
	again, err := c.Attach(p.ID(), 40, 10, vt.DefaultPalette())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = again.Close() })
	read = reading(again)
	if _, err := again.Write([]byte("echo still $X\n")); err != nil {
		t.Fatal(err)
	}
	if got := await(t, read, `still (kept-\d+)`)[1]; got != x {
		t.Fatalf("the shell was %s, and is %s", x, got)
	}
}

// A program that cannot take the shells on goes back to the one before it, which keeps every shell, every line it
// printed, and says why.
func TestAnUpdateThatCannotTakeOverGoesBack(t *testing.T) {
	t.Setenv(takeFailsEnv, "b")
	c, newer := updating(t)
	const n = 1000
	p := printing(t, c, n)
	was, err := pidIn(c.Dir)
	if err != nil {
		t.Fatal(err)
	}
	updated, err := newer.Update(context.Background())
	if updated || err == nil || !strings.Contains(err.Error(), "went back") || !strings.Contains(err.Error(), "the test says no") {
		t.Fatalf("updated %v: %v", updated, err)
	}
	if now, err := pidIn(c.Dir); err != nil || now != was {
		t.Fatalf("the holder was %d, and is %d: %v", was, now, err)
	}
	again, err := c.Attach(p.ID(), 80, 24, vt.DefaultPalette())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = again.Close() })
	read := reading(again)
	await(t, read, `done kept-\d+`)
	got, _ := read()
	allLines(t, got, n)
}

// A shell handed over part way through an escape sequence finishes it on the other side, rather than printing the
// rest of it.
func TestAnUpdateInsideASequenceKeepsIt(t *testing.T) {
	c, newer := updating(t)
	p, err := c.Start(Start{Command: []string{"/bin/sh"}}, 40, 10, vt.DefaultPalette())
	if err != nil {
		t.Fatal(err)
	}
	read := reading(p)
	line := `R=RE; printf 'A\033[3'; sleep 3; printf "1m${R}D\033[0m\n"; echo fi""n` + "\n"
	if _, err := p.Write([]byte(line)); err != nil {
		t.Fatal(err)
	}
	await(t, read, `A\x1b\[3$`)
	p.Detach()
	if updated, err := newer.Update(context.Background()); err != nil || !updated {
		t.Fatalf("updated %v: %v", updated, err)
	}
	again, err := newer.Attach(p.ID(), 40, 10, vt.DefaultPalette())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = again.Close() })
	read = reading(again)
	await(t, read, `fin`)
	got, _ := read()
	text := escapes.ReplaceAllString(got, " ")
	if strings.Contains(text, "1mRED") || !strings.Contains(text, "RED") {
		t.Fatalf("the sequence was cut:\n%q", got)
	}
}
