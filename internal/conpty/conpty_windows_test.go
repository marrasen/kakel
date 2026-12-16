//go:build windows

package conpty

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

// The test binary run with this set is an animation: it writes frames
// as fast as the console takes them, each a synchronized update, and
// each cell of frame n holds the letter frameLetter(n).
const animateEnv = "KAKEL_CONPTY_TEST_ANIMATE"

const (
	animCols, animRows, animFrames = 400, 90, 24
)

func frameLetter(n int) byte { return 'A' + byte(n%10) }

// The test binary run with this set says it is ready and waits, for a
// Ctrl+C to stop it.
const waitEnv = "KAKEL_CONPTY_TEST_WAIT"

// The test binary run with this set prints lines until it is stopped.
const floodEnv = "KAKEL_CONPTY_TEST_FLOOD"

func TestMain(m *testing.M) {
	if os.Getenv(floodEnv) == "1" {
		for n := 0; ; n++ {
			if _, err := fmt.Printf("line %d of a program that never stops printing\n", n); err != nil {
				return
			}
		}
	}
	if os.Getenv(animateEnv) == "1" {
		animate()
		return
	}
	if os.Getenv(waitEnv) == "1" {
		fmt.Println("ready")
		time.Sleep(time.Minute)
		return
	}
	os.Exit(m.Run())
}

// animate writes the frames, as termflix does: both colours of every
// cell, about 1.2 MB a frame, back to back.
func animate() {
	out := windows.Handle(os.Stdout.Fd())
	var mode uint32
	if windows.GetConsoleMode(out, &mode) == nil {
		_ = windows.SetConsoleMode(out, mode|windows.ENABLE_VIRTUAL_TERMINAL_PROCESSING|windows.DISABLE_NEWLINE_AUTO_RETURN)
	}
	var f bytes.Buffer
	for n := range animFrames {
		f.Reset()
		f.WriteString("\x1b[?2026h")
		for y := range animRows {
			fmt.Fprintf(&f, "\x1b[%d;1H", y+1)
			for x := range animCols {
				fmt.Fprintf(&f, "\x1b[38;2;%d;%d;160m\x1b[48;2;40;%d;%dm%c", (x+n)%256, x%256, y%256, (x*y)%256, frameLetter(n))
			}
		}
		f.WriteString("\x1b[?2026l")
		_, _ = os.Stdout.Write(f.Bytes())
	}
}

// runAnimation runs the animation in a console made with h and returns
// all it wrote.
func runAnimation(t *testing.T, h *host) []byte {
	t.Helper()
	c, err := newWith(h, animCols, animRows)
	if err != nil {
		t.Fatalf("make a console with %s: %v", h.name, err)
	}
	defer c.Close()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	proc, err := c.Start(exe, []string{exe, "-test.run=^$"}, "", append(os.Environ(), animateEnv+"=1"))
	if err != nil {
		t.Fatalf("start the animation: %v", err)
	}
	got := make(chan []byte)
	go func() {
		b, _ := io.ReadAll(c)
		got <- b
	}()
	done := make(chan struct{})
	go func() { _, _ = proc.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(60 * time.Second):
		_ = proc.Kill()
		t.Fatal("the animation did not end")
	}
	// Freed once the program is gone, the console writes what it has
	// left and breaks the pipe, which ends the read.
	c.Release()
	select {
	case b := <-got:
		return b
	case <-time.After(10 * time.Second):
		t.Fatal("the console's output never ended")
	}
	return nil
}

// tornFrames reports where the stream shows a frame other than whole:
// a synchronized update holding more or less than one frame's cells, or
// more than one frame's letter, or a frame's cells outside an update.
func tornFrames(out []byte) []string {
	esc := regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]|\x1b\][^\x07\x1b]*(\x07|\x1b\\)|\x1b[^\[\]]`)
	update := regexp.MustCompile(`(?s)\x1b\[\?2026h(.*?)\x1b\[\?2026l`)
	letters := func(b []byte) map[byte]int {
		n := map[byte]int{}
		for _, c := range esc.ReplaceAll(b, nil) {
			if c >= 'A' && c <= 'J' {
				n[c]++
			}
		}
		return n
	}
	var torn []string
	outside := update.ReplaceAll(out, nil)
	if n := letters(outside); len(n) > 0 {
		torn = append(torn, fmt.Sprintf("cells of frames outside an update: %v", n))
	}
	updates := update.FindAllSubmatch(out, -1)
	whole := 0
	for i, u := range updates {
		n := letters(u[1])
		if len(n) == 0 {
			continue
		}
		var parts []string
		for c, k := range n {
			parts = append(parts, string(c)+"×"+strconv.Itoa(k))
		}
		if len(n) != 1 || n[frameLetter(whole)] != animCols*animRows {
			torn = append(torn, fmt.Sprintf("update %d holds %s, want %c×%d", i, strings.Join(parts, " "), frameLetter(whole), animCols*animRows))
		}
		whole++
	}
	if whole != animFrames {
		torn = append(torn, fmt.Sprintf("%d updates held frames, want %d", whole, animFrames))
	}
	return torn
}

// A full-screen animation's frames reach the terminal whole, each
// between the marks of its synchronized update, however fast it draws.
// Windows' own ConPTY repaints on a timer, so its frames come cut
// between repaints, and the marks wherever they fall.
func TestFramesComeThroughWhole(t *testing.T) {
	h, err := bundled()
	if err != nil {
		t.Skipf("no OpenConsole on this machine: %v", err)
	}
	if torn := tornFrames(runAnimation(t, h)); len(torn) > 0 {
		t.Fatalf("through %s, frames came torn:\n%s", h.name, strings.Join(torn[:min(len(torn), 8)], "\n"))
	}
}

// What kakel uses is OpenConsole, on the machines it carries it for.
func TestOpenConsoleIsChosen(t *testing.T) {
	if _, err := bundled(); err != nil {
		t.Skipf("no OpenConsole on this machine: %v", err)
	}
	if h := chosen(); h == system {
		t.Fatalf("consoles are made with %s", h.name)
	}
}

// A handle to a process that is not the OpenConsole kakel placed, as a
// conpty.dll laid out otherwise could hand over, is not put in the job
// that kills what it holds as kakel ends.
func TestOnlyOpenConsoleIsHeld(t *testing.T) {
	// A job that kills nothing, should the guard fail, and a process of
	// its own: a process in a job passes the job on to what it starts.
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = windows.CloseHandle(job) }()
	held := func(exe string) (bool, error) {
		ping := `C:\Windows\System32\PING.EXE`
		cmd := exec.Command(ping, "-n", "30", "127.0.0.1")
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }()
		h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE,
			false, uint32(cmd.Process.Pid))
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = windows.CloseHandle(h) }()
		herr := holdProcess(job, h, exe)
		var in int32
		isProcessInJob := windows.NewLazySystemDLL("kernel32.dll").NewProc("IsProcessInJob")
		if r, _, err := isProcessInJob.Call(uintptr(h), uintptr(job), uintptr(unsafe.Pointer(&in))); r == 0 {
			t.Fatal(err)
		}
		return in != 0, herr
	}

	if in, err := held(`C:\kakel\conpty\OpenConsole.exe`); err == nil || in {
		t.Fatalf("a process that is not OpenConsole was held: %v, in the job %v", err, in)
	}
	// Named as it runs, in any case, it is held: what is refused is
	// another program, not every one.
	if in, err := held(`c:\windows\system32\ping.exe`); err != nil || !in {
		t.Fatalf("the process named as it runs was refused: %v, in the job %v", err, in)
	}
}

// A name set twice keeps its last value, whatever its case; a drive's
// current directory, a name beginning with =, is kept as it is; and
// SYSTEMROOT is there.
func TestTheEnvironmentBlock(t *testing.T) {
	block, err := envBlock([]string{"Path=a", "=C:=C:\\x", "=D:=D:\\y", "PATH=b", "junk"})
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Split(strings.TrimRight(string(utf16.Decode(block)), "\x00"), "\x00")
	want := []string{"PATH=b", "=C:=C:\\x", "=D:=D:\\y", "SYSTEMROOT=" + os.Getenv("SYSTEMROOT")}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("the block holds %q, want %q", got, want)
	}
	if block[len(block)-1] != 0 || block[len(block)-2] != 0 {
		t.Fatal("the block does not end with two NULs")
	}
}

// Two names of one file are the same path, whatever their spelling: a
// second link, and a short 8.3 name, as a runner's own temporary folder
// has. Two files are not.
func TestTwoNamesOfOneFileAreTheSamePath(t *testing.T) {
	dir := t.TempDir()
	file, other := filepath.Join(dir, "OpenConsole.exe"), filepath.Join(dir, "Other.exe")
	for _, f := range []string{file, other} {
		if err := os.WriteFile(f, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// A second name for the same file.
	link := filepath.Join(dir, "second name.exe")
	if err := os.Link(file, link); err != nil {
		t.Fatal(err)
	}
	// And its short 8.3 name, where the volume keeps them.
	short := file
	if n, err := windows.GetShortPathName(windows.StringToUTF16Ptr(file), nil, 0); err == nil && n > 0 {
		buf := make([]uint16, n)
		if _, err := windows.GetShortPathName(windows.StringToUTF16Ptr(file), &buf[0], n); err == nil {
			short = windows.UTF16ToString(buf)
		}
	}
	switch {
	case !samePath(file, strings.ToUpper(file)):
		t.Error("one name in two cases is not the same path")
	case !samePath(file, link):
		t.Error("two names of one file are not the same path")
	case !samePath(file, short):
		t.Errorf("a file and its short name %s are not the same path", short)
	case samePath(file, other):
		t.Error("two files are the same path")
	case samePath(file, filepath.Join(dir, "missing.exe")):
		t.Error("a file is the same path as one that is not there")
	}
}

// Ctrl+C stops a program in a console even when kakel was started
// ignoring it, as gunim's installer starts it after an update, in a new
// process group.
func TestCtrlCStopsAProgramKakelStartedIgnoringIt(t *testing.T) {
	if r, _, err := ctrlHandler.Call(0, 1); r == 0 {
		t.Fatalf("ignore Ctrl+C: %v", err)
	}
	t.Cleanup(func() { _, _, _ = ctrlHandler.Call(0, 0) })
	hearCtrlC = sync.OnceFunc(unignoreCtrlC)

	c, err := New(80, 24)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	proc, err := c.Start(exe, []string{exe, "-test.run=^$"}, "", append(os.Environ(), waitEnv+"=1"))
	if err != nil {
		t.Fatalf("start the waiting program: %v", err)
	}
	ready := make(chan struct{})
	go func() {
		var seen []byte
		buf := make([]byte, 4096)
		for {
			n, err := c.Read(buf)
			seen = append(seen, buf[:n]...)
			if bytes.Contains(seen, []byte("ready")) {
				close(ready)
				_, _ = io.Copy(io.Discard, c)
				return
			}
			if err != nil {
				return
			}
		}
	}()
	select {
	case <-ready:
	case <-time.After(30 * time.Second):
		_ = proc.Kill()
		t.Fatal("the program never said it was ready")
	}
	done := make(chan struct{})
	go func() { _, _ = proc.Wait(); close(done) }()
	if _, err := c.Write([]byte{0x03}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		_ = proc.Kill()
		t.Fatal("Ctrl+C did not stop the program")
	}
}

// handles is how many handles this process has open.
func handles(t *testing.T) int {
	t.Helper()
	var n uint32
	count := windows.NewLazySystemDLL("kernel32.dll").NewProc("GetProcessHandleCount")
	if r, _, err := count.Call(uintptr(windows.CurrentProcess()), uintptr(unsafe.Pointer(&n))); r == 0 {
		t.Fatal(err)
	}
	return int(n)
}

// Many consoles opened and closed at once, some quiet and some in the
// middle of their output, beside others that stay open and quiet, all
// close, end their reads and give back their pipes.
func TestManyConsolesClose(t *testing.T) {
	const (
		workers, each = 6, 20
		limit         = 30 * time.Second
	)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	// open starts a program in a console and reads it to its end, when
	// read is closed.
	open := func(env string) (c *Console, proc *os.Process, started, read chan struct{}, err error) {
		if c, err = New(80, 24); err != nil {
			return nil, nil, nil, nil, err
		}
		if proc, err = c.Start(exe, []string{exe, "-test.run=^$"}, "", append(os.Environ(), env+"=1")); err != nil {
			_ = c.Close()
			return nil, nil, nil, nil, err
		}
		started, read = make(chan struct{}), make(chan struct{})
		go func() {
			defer close(read)
			buf := make([]byte, 4096)
			_, err := c.Read(buf)
			close(started)
			for err == nil {
				_, err = c.Read(buf)
			}
		}()
		return c, proc, started, read, nil
	}
	within := func(what string, done <-chan struct{}) error {
		select {
		case <-done:
			return nil
		case <-time.After(limit):
			return fmt.Errorf("%s did not end in %v", what, limit)
		}
	}
	// end closes a console as a pane does: the console first, and then
	// its program, if that did not end with it.
	end := func(c *Console, proc *os.Process, read <-chan struct{}) error {
		closed := make(chan struct{})
		go func() { _ = c.Close(); close(closed) }()
		err := within("a console's close", closed)
		_ = proc.Kill()
		_, _ = proc.Wait()
		if err != nil {
			return err
		}
		return within("the read of a closed console", read)
	}

	for range 4 {
		c, proc, started, read, err := open(waitEnv)
		if err != nil {
			t.Fatal(err)
		}
		defer func() {
			if err := end(c, proc, read); err != nil {
				t.Error(err)
			}
		}()
		if err := within("a quiet program's start", started); err != nil {
			t.Fatal(err)
		}
	}
	round := func() {
		t.Helper()
		failed := make(chan error, workers)
		for w := range workers {
			go func() {
				failed <- func() error {
					for n := range each {
						env := []string{floodEnv, waitEnv}[(w+n)%2]
						c, proc, started, read, err := open(env)
						if err != nil {
							return err
						}
						// Some close before they have printed anything.
						if n%4 != 3 {
							if err := within("a program's start", started); err != nil {
								_ = end(c, proc, read)
								return err
							}
						}
						if err := end(c, proc, read); err != nil {
							return err
						}
					}
					return nil
				}()
			}()
		}
		for range workers {
			if err := <-failed; err != nil {
				t.Fatal(err)
			}
		}
	}
	// Go keeps the threads it starts, and each holds some handles. The
	// first round starts them, so the second shows what consoles leave.
	round()
	before := handles(t)
	round()
	// One handle left open by each console would be past this.
	const spare = workers * each / 2
	after := handles(t)
	for deadline := time.Now().Add(limit); after > before+spare && time.Now().Before(deadline); after = handles(t) {
		time.Sleep(50 * time.Millisecond)
	}
	t.Logf("%d handles before and %d after %d consoles", before, after, workers*each)
	if after > before+spare {
		t.Fatalf("%d handles are open after the consoles closed, and %d were before", after, before)
	}
}
