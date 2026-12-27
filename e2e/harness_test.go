// Package e2e_test runs the milestone "One share, finished"'s three
// done-when scenarios end to end: real kakels, built with the tag e2e,
// on a private X server of their own, a relay, and a guest in headless
// Chrome. The tests drive each kakel as a person does, through what its
// windows show: they find a control by its name, as a screen reader
// reads it, and click it or type there.
//
// They need Linux, with Xvfb and Chrome; elsewhere they skip.
package e2e_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/marrasen/kakel/internal/clientbuild"
	"github.com/marrasen/kakel/internal/webtest"
	"github.com/marrasen/kakel/relay"
)

// longest is how long a step waits for what it expects, on a machine
// busy with other work.
const longest = 2 * time.Minute

// world is what the scenarios run in: the kakel program built for the
// tests, the web client it gives the relay, an X server for each
// computer, a relay and a browser.
type world struct {
	t      *testing.T
	exe    string
	client string
	xvfb   string
	// displays are the X servers, by the home of the computer they are
	// the screen of. Anna and Bo sit at computers of their own: on one
	// screen, with no window manager, Bo's window opened where Anna's
	// is, covered it whole, and a window out of sight stops drawing.
	displays map[string]string
	relay    string
	browser  *webtest.Browser
	n        int
	// on runs do on the computer at home, where each has a network of its
	// own (homenet_linux_test.go); nil where all share this computer's.
	on func(home string, do func() error) error
}

// run runs do on the computer at home: what it starts, listens at or
// dials is in that computer's network.
func (w *world) run(home string, do func() error) error {
	if w.on == nil {
		return do()
	}
	return w.on(home, do)
}

var (
	builtOnce sync.Once
	builtExe  string
	builtWeb  string
	builtErr  error
	builtDir  string
)

// TestMain removes what build built, once the tests are done.
func TestMain(m *testing.M) {
	code := m.Run()
	if builtDir != "" {
		_ = os.RemoveAll(builtDir)
	}
	os.Exit(code)
}

// buildKakel builds kakel with the tag e2e, once for all the tests.
var buildKakel = sync.OnceValues(func() (string, error) {
	dir, err := os.MkdirTemp("", "kakel-e2e-")
	if err != nil {
		return "", err
	}
	builtDir = dir
	exe := filepath.Join(dir, "kakel")
	root, err := clientbuild.SourceRoot()
	if err != nil {
		return "", err
	}
	cmd := exec.Command("go", "build", "-tags", "e2e", "-o", exe, ".")
	cmd.Dir = root
	if out, err := cmd.CombinedOutput(); err != nil {
		return "", fmt.Errorf("go build -tags e2e: %v\n%s", err, out)
	}
	return exe, nil
})

// build is buildKakel, and builds the web client with its test hooks
// too, once for all the tests.
func build() (exe, web string, err error) {
	builtOnce.Do(func() {
		if builtExe, builtErr = buildKakel(); builtErr != nil {
			return
		}
		files, err := clientbuild.Build(clientbuild.Demo)
		if err != nil {
			builtErr = err
			return
		}
		packed, err := clientbuild.Packed(files)
		if err != nil {
			builtErr = err
			return
		}
		zipped, _, err := relay.MakeBundle(packed)
		if err != nil {
			builtErr = err
			return
		}
		builtWeb = filepath.Join(builtDir, "client.zip")
		builtErr = os.WriteFile(builtWeb, zipped, 0o600)
	})
	return builtExe, builtWeb, builtErr
}

// newKakelWorld makes one with no relay and no browser, for a test with
// kakels alone, or skips where it cannot run.
func newKakelWorld(t *testing.T) *world {
	t.Helper()
	if runtime.GOOS != "linux" {
		t.Skip("the kakels run on a private X server, which only Linux has here")
	}
	if testing.Short() {
		t.Skip("end to end, with kakels: not in -short")
	}
	xvfb, err := exec.LookPath("Xvfb")
	if err != nil {
		t.Skip("no Xvfb to run kakel on")
	}
	exe, err := buildKakel()
	if err != nil {
		t.Fatal(err)
	}
	return &world{t: t, exe: exe, xvfb: xvfb, displays: map[string]string{}}
}

// newWorld makes one, or skips where it cannot run.
func newWorld(t *testing.T) *world {
	t.Helper()
	if runtime.GOOS != "linux" {
		t.Skip("the kakels run on a private X server, which only Linux has here")
	}
	if testing.Short() {
		t.Skip("end to end, with kakels, a relay and a browser: not in -short")
	}
	xvfb, err := exec.LookPath("Xvfb")
	if err != nil {
		t.Skip("no Xvfb to run kakel on")
	}
	if _, err := webtest.FindChrome(); errors.Is(err, webtest.ErrNoChrome) {
		t.Skipf("no browser for the guest: %v", err)
	}
	exe, web, err := build()
	if err != nil {
		t.Fatal(err)
	}
	w := &world{t: t, exe: exe, client: web, xvfb: xvfb, displays: map[string]string{}}
	w.relay = startRelay(t)
	if w.browser, err = webtest.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(w.browser.Close)
	return w
}

// startX starts an X server of the tests' own, on a display nobody has,
// and returns its name.
func startX(t *testing.T, xvfb string) string {
	t.Helper()
	for n := 280; n < 380; n++ {
		lock := fmt.Sprintf("/tmp/.X%d-lock", n)
		if _, err := os.Stat(lock); err == nil {
			continue
		}
		name := ":" + strconv.Itoa(n)
		// Xvfb writes the display's number to fd 3 once it serves it:
		// a socket there could be another test's, who took the number a
		// moment before.
		r, wr, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command(xvfb, name, "-displayfd", "3", "-screen", "0", "1600x1000x24", "-nolisten", "tcp")
		cmd.ExtraFiles = []*os.File{wr}
		said := &lockedBuffer{}
		cmd.Stderr = said
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		_ = wr.Close()
		done := make(chan error, 1)
		go func() { done <- cmd.Wait() }()
		ready := make(chan bool, 1)
		go func() {
			line, _ := bufio.NewReader(r).ReadString('\n')
			ready <- strings.TrimSpace(line) == strconv.Itoa(n)
		}()
		select {
		case ok := <-ready:
			_ = r.Close()
			if ok {
				t.Cleanup(func() {
					select {
					case err := <-done:
						t.Errorf("the display %s ended before its test did: %v\n%s", name, err, said)
						return
					default:
					}
					_ = cmd.Process.Signal(syscall.SIGTERM)
					select {
					case <-done:
					case <-time.After(10 * time.Second):
						_ = cmd.Process.Kill()
						<-done
					}
				})
				return name
			}
			// It ended without serving: another took the number first.
			_ = cmd.Process.Kill()
			<-done
			continue
		case <-time.After(30 * time.Second):
		}
		_ = r.Close()
		_ = cmd.Process.Kill()
		<-done
		t.Fatalf("Xvfb %s did not start", name)
	}
	t.Fatal("no free display for Xvfb")
	return ""
}

// startRelay starts a relay that takes the web client unsigned, as one
// run for the tests does, and returns its URL, secret and all.
func startRelay(t *testing.T) string {
	t.Helper()
	secret := relay.NewSecret()
	s := relay.NewServer(secret)
	s.AllowUnsigned = true
	s.SetProxies(nil)
	ts := httptest.NewServer(s)
	t.Cleanup(ts.Close)
	return ts.URL + "/k/" + secret
}

// kakel is one kakel program running, on a computer of its own: its
// own home, and so its own settings.
type kakel struct {
	w    *world
	t    *testing.T
	name string
	home string
	addr string
	cmd  *exec.Cmd
	done chan struct{}
	err  error
	log  *lockedBuffer
	// http reaches the program where it listens for the tests.
	http *http.Client
}

type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// newComputer is the home of a computer with kakel on it.
func (w *world) newComputer(name string) string {
	w.t.Helper()
	home := filepath.Join(w.t.TempDir(), name)
	if err := os.MkdirAll(home, 0o700); err != nil {
		w.t.Fatal(err)
	}
	return home
}

// releaseKeyEnv names the throwaway public key a test signed its web
// client with, which the hubs of kakels built for the tests take in place
// of kakel's release key (relay.E2EReleaseKey, of the tag e2e).
const releaseKeyEnv = "KAKEL_E2E_RELEASE_KEY"

// screenless is what a kakel on the computer at home starts with, with no display, as on a server.
func (w *world) screenless(home string) []string {
	return []string{
		"PATH=" + os.Getenv("PATH"), "HOME=" + home, "USER=" + filepath.Base(home),
		"XDG_CONFIG_HOME=" + filepath.Join(home, ".config"), "XDG_RUNTIME_DIR=" + home,
		"SHELL=/bin/bash", "TERM=xterm-256color", "LANG=C.UTF-8",
		// A clean bash, with a prompt the tests know, and no history.
		"PS1=$ ", "HISTFILE=/dev/null",
		// Mesa's threads race on a context that moves between threads
		// (see the memory note on the Mesa context race).
		"GALLIUM_THREAD=0", "KAKEL_E2E_CLIENT=" + w.client,
		// Network keys in plain files: never the keyring or the keychain
		// of the person running the tests.
		"KAKEL_KEYSEAL=off",
		// A bus that isn't there. With no address, the D-Bus library finds
		// the desktop's own bus by the user's ID, and a kakel then sits in
		// the tray of the person running the tests, with no window.
		"DBUS_SESSION_BUS_ADDRESS=unix:path=" + filepath.Join(home, "no-bus"),
		// Each kakel named for its computer in a network, as laptop,
		// where all share this computer's name.
		"KAKEL_DEVICE_NAME=" + filepath.Base(home),
		// The throwaway key a test signed its web client with, which its
		// hubs take in place of kakel's release key; "" for none.
		releaseKeyEnv + "=" + os.Getenv(releaseKeyEnv),
	}
}

// env is what a kakel on the computer at home starts with, on the computer's display.
func (w *world) env(home string) []string {
	display, ok := w.displays[home]
	if !ok {
		display = startX(w.t, w.xvfb)
		w.displays[home] = display
	}
	env := append(w.screenless(home), "DISPLAY="+display)
	// The GL driver the tests were told to use, as llvmpipe under WSL, whose own d3d12 driver fails on Xvfb
	for _, name := range []string{"GALLIUM_DRIVER", "LIBGL_ALWAYS_SOFTWARE"} {
		if v, ok := os.LookupEnv(name); ok {
			env = append(env, name+"="+v)
		}
	}
	return env
}

// start starts kakel on the computer at home, with args.
func (w *world) start(name, home string, args ...string) *kakel {
	w.t.Helper()
	return w.startWith(name, home, w.env(home), args...)
}

// startServer starts kakel -serve on the computer at home, with args after -serve, and no display.
func (w *world) startServer(name, home string, args ...string) *kakel {
	w.t.Helper()
	// After the kakel, which cleans up first: the holder it started outlives it
	w.t.Cleanup(func() { stopHolder(w.t, home) })
	return w.startWith(name, home, w.screenless(home), append([]string{"-serve"}, args...)...)
}

// startServerFrom starts kakel -serve from the program exe in place of the one built.
func (w *world) startServerFrom(exe, name, home string, args ...string) *kakel {
	w.t.Helper()
	built := w.exe
	w.exe = exe
	defer func() { w.exe = built }()
	return w.startServer(name, home, args...)
}

// startFrom starts kakel from the program exe in place of the one built.
func (w *world) startFrom(exe, name, home string, args ...string) *kakel {
	w.t.Helper()
	built := w.exe
	w.exe = exe
	defer func() { w.exe = built }()
	return w.start(name, home, args...)
}

// holderOf is the process ID of the holder of shells kakel -serve started for home.
func holderOf(home string) (int, error) {
	raw, err := os.ReadFile(filepath.Join(home, ".config", "kakel", "hold", "pid"))
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(strings.TrimSpace(string(raw)))
}

// stopHolder stops the holder of shells kakel -serve started for home, by the process ID it wrote.
func stopHolder(t *testing.T, home string) {
	pid, err := holderOf(home)
	if errors.Is(err, fs.ErrNotExist) {
		return
	}
	if err != nil {
		t.Errorf("the holder's process ID: %v", err)
		return
	}
	p, err := os.FindProcess(pid)
	if err == nil {
		err = p.Signal(syscall.SIGTERM)
	}
	if err != nil && !errors.Is(err, os.ErrProcessDone) {
		t.Errorf("stop the holder: %v", err)
		return
	}
	// Ended once its process ID file is gone
	for end := time.Now().Add(15 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		_, err := os.Stat(filepath.Join(home, ".config", "kakel", "hold", "pid"))
		if errors.Is(err, fs.ErrNotExist) {
			return
		}
		if err != nil {
			t.Errorf("the holder's process ID: %v", err)
			return
		}
		if time.Now().After(end) {
			t.Errorf("the holder, process %d, has not ended", pid)
			return
		}
	}
}

// startWith starts kakel on the computer at home, with env and args.
func (w *world) startWith(name, home string, env []string, args ...string) *kakel {
	w.t.Helper()
	w.n++
	k := &kakel{w: w, t: w.t, name: name, home: home, done: make(chan struct{}), log: &lockedBuffer{}, http: http.DefaultClient}
	addrFile := filepath.Join(home, fmt.Sprintf("e2e-%d.addr", w.n))
	k.cmd = exec.Command(w.exe, args...)
	k.cmd.Dir = home
	k.cmd.Env = append(env, "KAKEL_E2E="+addrFile)
	k.cmd.Stdout, k.cmd.Stderr = k.log, k.log
	if w.on != nil {
		k.http = &http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, network, addr string) (c net.Conn, err error) {
			err = w.run(home, func() error {
				c, err = (&net.Dialer{}).DialContext(ctx, network, addr)
				return err
			})
			return c, err
		}}}
	}
	if err := w.run(home, k.cmd.Start); err != nil {
		w.t.Fatal(err)
	}
	go func() {
		k.err = k.cmd.Wait()
		close(k.done)
	}()
	w.t.Cleanup(func() {
		if w.t.Failed() && k.addr != "" {
			var st state
			if err := k.call("GET", "/state", nil, &st); err == nil {
				for _, p := range st.Panes {
					w.t.Logf("%s's pane %s %q in window %d, kind %q, joined %q, layout %q slot %q:\n%s", k.name, p.ID, p.Title, p.Window, p.Kind, p.Joined, p.Layout, p.Slot, strings.TrimRight(p.Screen, "\n"))
				}
				w.t.Logf("%s's focus %v, windows %v, asks %+v, notices %q, shares %+v, picks %+v", k.name, st.Focus, st.Windows, st.Asks, st.Notices, st.Shares, st.Picks)
			}
		}
		k.stop()
		if w.t.Failed() {
			w.t.Logf("%s's log:\n%s", k.name, k.log.String())
		}
	})
	k.await("kakel to start", func() string {
		select {
		case <-k.done:
			w.t.Fatalf("%s ended as it started: %v", name, k.err)
		default:
		}
		b, err := os.ReadFile(addrFile)
		if err != nil {
			return err.Error()
		}
		k.addr = string(b)
		return ""
	})
	return k
}

// hand runs kakel on the computer at home with args, as the system runs
// it for a link opened, and waits for it to hand them to the kakel
// running there and end.
func (w *world) hand(home string, args ...string) {
	w.t.Helper()
	cmd := exec.Command(w.exe, args...)
	cmd.Dir, cmd.Env = home, w.env(home)
	if out, err := cmd.CombinedOutput(); err != nil {
		w.t.Fatalf("kakel %q: %v\n%s", args, err, out)
	}
}

// stop ends the program, if it still runs.
func (k *kakel) stop() {
	select {
	case <-k.done:
		return
	default:
	}
	_ = k.cmd.Process.Signal(os.Interrupt)
	select {
	case <-k.done:
	case <-time.After(20 * time.Second):
		_ = k.cmd.Process.Kill()
		<-k.done
	}
}

// ended waits for the program to end of itself.
func (k *kakel) ended() {
	k.t.Helper()
	select {
	case <-k.done:
	case <-time.After(longest):
		k.t.Fatalf("%s did not end", k.name)
	}
}

// saySlow logs a wait for what since began that took over two seconds: what
// a long test spends its time on.
func saySlow(t *testing.T, began time.Time, what string) {
	t.Helper()
	if took := time.Since(began); took > 2*time.Second {
		t.Logf("waited %.1fs for %s", took.Seconds(), what)
	}
}

// await waits until why says nothing is wrong, for as long as a step
// may take, and fails with the last thing it said.
func (k *kakel) await(what string, why func() string) {
	k.t.Helper()
	last, began := "", time.Now()
	for end := time.Now().Add(longest); ; {
		if last = why(); last == "" {
			saySlow(k.t, began, k.name+": "+what)
			return
		}
		if time.Now().After(end) {
			k.t.Fatalf("%s: waited for %s: %s", k.name, what, last)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// awaitFor reports whether ok comes true within a while.
func (k *kakel) awaitFor(within time.Duration, ok func() bool) bool {
	for end := time.Now().Add(within); time.Now().Before(end); time.Sleep(100 * time.Millisecond) {
		if ok() {
			return true
		}
	}
	return false
}

// call asks the program for path, sending in as JSON where set, and
// reads the answer into out where set.
func (k *kakel) call(method, path string, in, out any) error {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, "http://"+k.addr+path, body)
	if err != nil {
		return err
	}
	res, err := k.http.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = res.Body.Close() }()
	b, err := io.ReadAll(res.Body)
	if err != nil {
		return err
	}
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("%s %s: %s", method, path, strings.TrimSpace(string(b)))
	}
	if out != nil {
		return json.Unmarshal(b, out)
	}
	return nil
}

// win is one of a kakel's windows.
type win struct {
	ID    string `json:"id"`
	Front bool   `json:"front"`
}

func (k *kakel) windows() []win {
	k.t.Helper()
	var out []win
	if err := k.call("GET", "/windows", nil, &out); err != nil {
		k.t.Fatal(err)
	}
	return out
}

// node is a control, or text, a window shows, as a screen reader reads
// it.
type node struct {
	Role     string `json:"role"`
	Name     string `json:"name"`
	Desc     string `json:"desc"`
	Value    string `json:"value"`
	Checked  bool   `json:"checked"`
	Disabled bool   `json:"disabled"`
	Focused  bool   `json:"focused"`
	Bounds   struct {
		Min, Max struct{ X, Y float32 }
	} `json:"bounds"`
	Depth int `json:"depth"`
}

func (n node) shown() bool {
	return n.Bounds.Max.X > n.Bounds.Min.X && n.Bounds.Max.Y > n.Bounds.Min.Y
}

func (n node) String() string {
	s := n.Role + " " + strconv.Quote(n.Name)
	if n.Value != "" {
		s += " = " + strconv.Quote(n.Value)
	}
	if n.Checked {
		s += " (checked)"
	}
	if n.Disabled {
		s += " (disabled)"
	}
	return s
}

// read is what window id shows now.
func (k *kakel) read(id string) ([]node, error) {
	var out []node
	err := k.call("GET", "/access?w="+id, nil, &out)
	return out, err
}

// front is the window in front.
func (k *kakel) front() string {
	k.t.Helper()
	var id string
	k.await("a window in front", func() string {
		for _, w := range k.windows() {
			if w.Front {
				id = w.ID
				return ""
			}
		}
		return "none is"
	})
	return id
}

// said lists what a window shows, for a failure to say.
func said(nodes []node) string {
	var b strings.Builder
	for _, n := range nodes {
		if !n.shown() || n.Role == "group" && n.Name == "" {
			continue
		}
		b.WriteString(strings.Repeat("  ", n.Depth) + n.String() + "\n")
	}
	return b.String()
}

// match picks a node.
type match func(node) bool

// named is a control of role, by name, shown.
func named(role, name string) match {
	return func(n node) bool { return n.shown() && n.Role == role && n.Name == name }
}

// starting is a node of role whose name starts with prefix, shown.
func starting(role, prefix string) match {
	return func(n node) bool { return n.shown() && n.Role == role && strings.HasPrefix(n.Name, prefix) }
}

// inside is a node m picks that stands within box, as a button on one
// card of several with the same buttons.
func inside(m match, box node) match {
	b := box.Bounds
	return func(n node) bool {
		return m(n) && n.Bounds.Min.X >= b.Min.X && n.Bounds.Min.Y >= b.Min.Y &&
			n.Bounds.Max.X <= b.Max.X && n.Bounds.Max.Y <= b.Max.Y
	}
}

// onCard is the node m picks on the card name of several with the same
// buttons, wherever the card stands by then: cards move as others grow or go.
// It is asked of a window's nodes in their order, from the first.
func onCard(name string, m match) match {
	card := -1
	return func(n node) bool {
		if n.Depth <= card {
			card = -1
		}
		if card < 0 {
			if named("group", name)(n) {
				card = n.Depth
			}
			return false
		}
		return m(n)
	}
}

// find waits for window id to show a node m picks, and returns it, the
// i-th where several do.
func (k *kakel) find(id, what string, m match) node {
	k.t.Helper()
	var got node
	k.await(what+" in window "+id, func() string {
		nodes, err := k.read(id)
		if err != nil {
			return err.Error()
		}
		for _, n := range nodes {
			if m(n) {
				got = n
				return ""
			}
		}
		return "it shows:\n" + said(nodes)
	})
	return got
}

// shows reports whether window id comes to show a node m picks within
// a while.
func (k *kakel) shows(id string, m match, within time.Duration) bool {
	for end := time.Now().Add(within); ; time.Sleep(100 * time.Millisecond) {
		nodes, _ := k.read(id)
		for _, n := range nodes {
			if m(n) {
				return true
			}
		}
		if time.Now().After(end) {
			return false
		}
	}
}

// findAny waits for any window to show a node m picks, and returns the
// window and the node.
func (k *kakel) findAny(what string, m match) (string, node) {
	k.t.Helper()
	var id string
	var got node
	k.await(what, func() string {
		var all strings.Builder
		for _, w := range k.windows() {
			nodes, err := k.read(w.ID)
			if err != nil {
				return err.Error()
			}
			for _, n := range nodes {
				if m(n) {
					id, got = w.ID, n
					return ""
				}
			}
			all.WriteString("window " + w.ID + " shows:\n" + said(nodes))
		}
		return all.String()
	})
	return id, got
}

// findAll is every node window id shows that m picks, now.
func (k *kakel) findAll(id string, m match) []node {
	k.t.Helper()
	nodes, err := k.read(id)
	if err != nil {
		k.t.Fatal(err)
	}
	var out []node
	for _, n := range nodes {
		if m(n) {
			out = append(out, n)
		}
	}
	return out
}

// tall is the height of a control's own row: a node taller holds more
// under it.
const tall = 32

// clickAt clicks in window id at the middle of n, or of its top row.
func (k *kakel) clickAt(id string, n node) {
	k.t.Helper()
	x, y := n.clicked()
	k.uncover(id, x, y)
	k.clickPoint(id, x, y)
}

// clicked is where a click on n goes: its middle, or that of its top row.
func (n node) clicked() (x, y float32) {
	if n.Bounds.Max.Y-n.Bounds.Min.Y > tall {
		// A box with more under it, as One-time links has: its box.
		return n.Bounds.Min.X + tall/2, n.Bounds.Min.Y + tall/2
	}
	return (n.Bounds.Min.X + n.Bounds.Max.X) / 2, (n.Bounds.Min.Y + n.Bounds.Max.Y) / 2
}

// noticesSettle is how long nothing has to lie over what is clicked once a
// notice was closed: the older ones glide down into its place, and one there
// was no room for comes back.
const noticesSettle = 700 * time.Millisecond

// uncover clicks away each notice that lies over x, y in window id, as a
// person does who wants what is under it. A click there would only close
// the notice, and the button under it would seem to do nothing. It reports
// whether it clicked any away.
func (k *kakel) uncover(id string, x, y float32) bool {
	k.t.Helper()
	// One clicked fades out for a moment, and a second click would go to
	// what is under it.
	clicked := map[string]time.Time{}
	var clearSince time.Time
	k.await("no notice over what is clicked", func() string {
		nodes, err := k.read(id)
		if err != nil {
			return err.Error()
		}
		at, ok := noticeOver(nodes, k.state().Noticed, x, y)
		if !ok {
			if clearSince.IsZero() {
				clearSince = time.Now()
			}
			if len(clicked) > 0 && time.Since(clearSince) < noticesSettle {
				return "the notices are still moving"
			}
			return ""
		}
		clearSince = time.Time{}
		if time.Since(clicked[at.Name]) < 2*time.Second {
			return fmt.Sprintf("%s is on its way out", at)
		}
		clicked[at.Name] = time.Now()
		k.t.Logf("%s: the notice %q lies over what is clicked, and is clicked away first", k.name, at.Name)
		// One that says something failed goes only by its Close button.
		for _, n := range nodes {
			if n.Role == "button" && n.Name == "Close" && n.shown() && n.Bounds.Min.X > at.Bounds.Min.X &&
				n.Bounds.Min.Y < at.Bounds.Max.Y && n.Bounds.Max.Y > at.Bounds.Min.Y {
				at = n
				break
			}
		}
		k.clickPoint(id, (at.Bounds.Min.X+at.Bounds.Max.X)/2, (at.Bounds.Min.Y+at.Bounds.Max.Y)/2)
		return fmt.Sprintf("%s is over (%v, %v)", at, x, y)
	})
	return len(clicked) > 0
}

// noticeOver is the title of the notice, of those noticed, that lies over
// x, y. A notice is a card at the right of the window: its title, with its
// words right under it.
func noticeOver(nodes []node, noticed []string, x, y float32) (node, bool) {
	// What a card has around its words: its icon at the left, its
	// edge, and how far it goes at the most.
	const beside, around, wide = 44, 20, 360
	for i, n := range nodes {
		if n.Role != "label" || n.Name == "" || !n.shown() {
			continue
		}
		box := n.Bounds
		said := slices.Contains(noticed, n.Name)
		if i+1 < len(nodes) {
			if b := nodes[i+1]; b.Role == "label" && b.Bounds.Min.X == box.Min.X && slices.Contains(noticed, n.Name+": "+b.Name) {
				said = true
				box.Max.Y = max(box.Max.Y, b.Bounds.Max.Y)
			}
		}
		if said && x >= box.Min.X-beside && x < box.Min.X+wide && y >= box.Min.Y-around && y < box.Max.Y+around {
			return n, true
		}
	}
	return node{}, false
}

// clickPoint clicks in window id at x, y.
func (k *kakel) clickPoint(id string, x, y float32) {
	k.t.Helper()
	if err := k.call("POST", "/input", map[string]any{"w": id, "kind": "click", "x": x, "y": y}, nil); err != nil {
		k.t.Fatal(err)
	}
}

// click waits for window id to show the control m picks, scrolls it
// into sight, and clicks it.
func (k *kakel) click(id, what string, m match) node {
	k.t.Helper()
	for {
		n := k.reveal(id, what, m)
		x, y := n.clicked()
		if k.uncover(id, x, y) {
			if len(k.findAll(id, m)) == 0 {
				// A notice itself, and closed
				return n
			}
			// It may have moved meanwhile
			continue
		}
		k.clickPoint(id, x, y)
		return n
	}
}

// reveal waits for window id to show the node m picks, and scrolls the
// area it is in with the wheel, as a person does, until all of it is in
// sight there.
func (k *kakel) reveal(id, what string, m match) node {
	k.t.Helper()
	var got node
	// cut is it as it last stood against an edge of the area it scrolls in,
	// where the wheel was turned to show the rest of it.
	var cut node
	k.await(what+" in sight in window "+id, func() string {
		nodes, err := k.read(id)
		if err != nil {
			return err.Error()
		}
		// The nodes the one looked at is in, by depth.
		var in []node
		for _, n := range nodes {
			in = append(in[:min(n.Depth, len(in))], n)
			if !m(n) {
				continue
			}
			// The area it scrolls in: the nearest scroll area it is in,
			// or else the window.
			var view *node
			for i := len(in) - 2; i >= 0 && view == nil; i-- {
				if in[i].Role == "scroll area" || in[i].Role == "window" {
					view = &in[i]
				}
			}
			// Its top, where a person clicks it, in sight.
			top, bottom := n.Bounds.Min.Y, min(n.Bounds.Max.Y, n.Bounds.Min.Y+tall)
			seen := view == nil || top >= view.Bounds.Min.Y && bottom <= view.Bounds.Max.Y
			// The window says only what shows of it: against an edge of the
			// area, more of it may lie past that edge, unless the area
			// scrolls no further and leaves it where it was.
			if seen && view != nil && view.Role == "scroll area" && n.Bounds != cut.Bounds &&
				(top == view.Bounds.Min.Y || n.Bounds.Max.Y == view.Bounds.Max.Y && bottom == n.Bounds.Max.Y) {
				seen, cut = false, n
			}
			if seen {
				// And still: where it moves, as a page sliding in, it is
				// clicked once it stands where it is drawn.
				if n.Bounds != got.Bounds || n.Name != got.Name {
					got = n
					return fmt.Sprintf("%s is moving, at %v", n, n.Bounds)
				}
				return ""
			}
			got = node{}
			// A notch down moves the page up.
			notches := -1
			if top <= view.Bounds.Min.Y {
				notches = 1
			}
			// In the area's left margin, beside what it holds, where the
			// wheel scrolls the area and not a field or a list in it.
			x, y := view.Bounds.Min.X+4, (view.Bounds.Min.Y+view.Bounds.Max.Y)/2
			if err := k.call("POST", "/input", map[string]any{"w": id, "kind": "scroll", "x": x, "y": y, "clicks": notches}, nil); err != nil {
				return err.Error()
			}
			// What the wheel was turned over, should it not move.
			var under []string
			for _, o := range nodes {
				if o.shown() && x >= o.Bounds.Min.X && x < o.Bounds.Max.X && y >= o.Bounds.Min.Y && y < o.Bounds.Max.Y {
					under = append(under, o.String())
				}
			}
			return fmt.Sprintf("%s is out of sight, at %v, of %v; scrolled at (%v, %v), over %q", n, n.Bounds, view.Bounds, x, y, under)
		}
		return "it shows:\n" + said(nodes)
	})
	return got
}

// pasteIn puts text into window id all at once, as a paste does.
func (k *kakel) pasteIn(id, text string) {
	k.t.Helper()
	if err := k.call("POST", "/input", map[string]any{"w": id, "kind": "paste", "text": text}, nil); err != nil {
		k.t.Fatal(err)
	}
}

// typeIn types text into window id, a key at a time.
func (k *kakel) typeIn(id, text string) {
	k.t.Helper()
	if err := k.call("POST", "/input", map[string]any{"w": id, "kind": "type", "text": text}, nil); err != nil {
		k.t.Fatal(err)
	}
}

// key presses chord in window id, as a keymap spells it: "ctrl+shift+k".
func (k *kakel) key(id, chord string) {
	k.t.Helper()
	if err := k.call("POST", "/input", map[string]any{"w": id, "kind": "key", "text": chord}, nil); err != nil {
		k.t.Fatal(err)
	}
}

// command runs a command from All Commands, by the words it has there,
// in window id: it opens the list with its keys, waits for its field,
// as a person sees it open, and types the words once.
func (k *kakel) command(id, words string) {
	k.t.Helper()
	// Its field stays in the tree, unseen, while the list is closed.
	field := func(n node) bool { return n.shown() && named("text field", "Type a command")(n) }
	if !k.shows(id, field, 0) {
		k.key(id, "ctrl+shift+k")
	}
	if n := k.find(id, "All Commands", field); n.Value != "" {
		k.t.Fatalf("%s: All Commands opened holding %q", k.name, n.Value)
	}
	k.typeIn(id, words)
	k.find(id, fmt.Sprintf("%q typed into All Commands", words), func(n node) bool { return field(n) && n.Value == words })
	k.find(id, "the command "+words, func(n node) bool { return n.shown() && n.Name == words })
	k.key(id, "enter")
}

// typeUntil types text into window id once, and fails where done does
// not come true: keys a person types are never lost, and are not typed
// again here.
func (k *kakel) typeUntil(id, text string, done func() bool) {
	k.t.Helper()
	k.typeIn(id, text)
	if !k.awaitFor(30*time.Second, done) {
		k.t.Fatalf("%s: typed %q into window %s, to no effect", k.name, text, id)
	}
}

// state is what the tests read of a kakel's state.
type state struct {
	Shares []shareState `json:"shares"`
	Agents []struct {
		ID, Name, Code string
		On             bool
		Panes          []string
	} `json:"agents"`
	Panes []pane `json:"panes"`
	Asks  []struct {
		ID          uint64
		Title, Text string
	} `json:"asks"`
	Joined []struct {
		Key, Name string
		Live      bool
		Panes     []string
	} `json:"joined"`
	Notices []string `json:"notices"`
	// Noticed is every notice shown since the kakel started, title and
	// body, where Notices are the toasts showing.
	Noticed []string          `json:"noticed"`
	Copied  string            `json:"copied"`
	Layouts []string          `json:"layouts"`
	Windows map[string]string `json:"windows"`
	Picks   map[string][]item `json:"picks"`
	Focus   map[string]string `json:"focus"`
	Serving struct {
		On, RelayOn, Relayed, Reached bool
		Code, Link, AtStart           string
		RelayTrouble                  string
		Clients                       []struct{ Name, From, As string }
	} `json:"serving"`
	Kakels []struct {
		ID, Name                 string
		Connected, Dropped, Lost bool
		Opens                    int
	} `json:"kakels"`
	SavedKakels []string `json:"savedKakels"`
	// Network is the kakel's network, as #345's goal reads it.
	Network netState `json:"network"`
}

// pane is a pane of a kakel.
type pane struct {
	ID, Title, Kind, Joined, Layout, Slot string
	Machine                               string
	Window                                int
	Screen                                string
	Ended, Reconnecting                   bool
}

// item is a thing a share gives.
type item struct {
	Kind, ID, Layout, Slot, Title string
	Gone                          bool
}

// shareState is a share as kakel holds it: app.ShareState, as JSON.
type shareState struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	On    bool   `json:"on"`
	Where struct {
		OnRelay bool   `json:"onRelay"`
		Relay   string `json:"relay"`
		Here    bool   `json:"here"`
	} `json:"where"`
	Who struct {
		Links bool `json:"links"`
		Ask   bool `json:"ask"`
		Code  bool `json:"code"`
	} `json:"who"`
	What struct {
		Everything bool `json:"everything"`
		Items      []struct {
			Kind   string `json:"kind"`
			ID     string `json:"id"`
			Layout string `json:"layout"`
			Slot   string `json:"slot"`
			Gone   bool   `json:"gone"`
		} `json:"items"`
	} `json:"what"`
	May struct {
		Type bool `json:"type"`
	} `json:"may"`
	Live     bool
	Code     string
	Reached  bool
	Link     string
	NameMade bool
	In       []struct {
		Name    string
		Waiting bool
	}
}

func (k *kakel) state() state {
	k.t.Helper()
	var st state
	if err := k.call("GET", "/state", nil, &st); err != nil {
		k.t.Fatal(err)
	}
	return st
}

// guest opens link in a browser with no kakel, at the join page.
func (w *world) guest(link string) *webtest.Page {
	w.t.Helper()
	p := w.browser.Open(w.t, link, 1200, 800, 1, "")
	w.t.Cleanup(func() {
		if w.t.Failed() {
			w.t.Logf("the page's console: %q", p.Console())
		}
		p.Close()
	})
	p.Await("the join page", `window.kakelGuest && kakelGuest.state().page === 0`, longest)
	return p
}

// join has the guest on page p join as who, and host k allow it.
func (w *world) join(k *kakel, p *webtest.Page, who string) {
	w.t.Helper()
	p.Await("the keyboard in the name", `document.activeElement.tagName === "TEXTAREA"`, longest)
	p.Type(who + "\r")
	p.Await("the wait to be let in", `kakelGuest.state().page === 1`, longest)
	k.allow(who)
	p.Await("the share", `kakelGuest.state().page === 2`, longest)
}

// typeAsGuest clicks the tab of the pane called title on page p, and
// types text there.
func (w *world) typeAsGuest(p *webtest.Page, title, text string) {
	w.t.Helper()
	var at []float64
	for end := time.Now().Add(longest); len(at) != 2; time.Sleep(100 * time.Millisecond) {
		if err := p.TryEval(fmt.Sprintf(`kakelGuest.tabAt(%q)`, title), &at); err != nil || len(at) != 2 {
			at = nil
			if time.Now().After(end) {
				w.t.Fatalf("the page has no tab %q: %v", title, err)
			}
		}
	}
	p.Click(at[0], at[1]+80, "left", 1)
	p.Await("the keyboard in a terminal", `document.activeElement.tagName === "TEXTAREA"`, longest)
	p.Type(text)
}

// onLinux is what a browser on a Linux desktop says it is, and keeps a
// kakel link handed to a frame in window.handed, so nothing on this
// machine is started for it: the test hands it to the kakel of the
// computer it stands for, as the system would.
const onLinux = `
Object.defineProperty(Navigator.prototype, "userAgent", {get: () => "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"});
Object.defineProperty(Navigator.prototype, "platform", {get: () => "Linux x86_64"});
window.handed = [];
{
	const src = Object.getOwnPropertyDescriptor(HTMLIFrameElement.prototype, "src");
	Object.defineProperty(HTMLIFrameElement.prototype, "src", {
		get() { return src.get.call(this) },
		set(v) { if (String(v).startsWith("kakel:")) { handed.push(String(v)); return } src.set.call(this, v) },
	});
}`

// guestWithKakel opens link in a browser on a computer with kakel, at
// the join page.
func (w *world) guestWithKakel(link string) *webtest.Page {
	w.t.Helper()
	p := w.browser.Open(w.t, link, 1200, 800, 1, onLinux)
	w.t.Cleanup(func() {
		if w.t.Failed() {
			w.t.Logf("the page's console: %q", p.Console())
		}
		p.Close()
	})
	p.Await("the join page", `window.kakelGuest && kakelGuest.state().page === 0`, longest)
	return p
}

// pressOnPage presses the part of page p a screen reader calls name.
func (w *world) pressOnPage(p *webtest.Page, name string) {
	w.t.Helper()
	var at []float64
	for end := time.Now().Add(longest); len(at) != 2; time.Sleep(100 * time.Millisecond) {
		if err := p.TryEval(fmt.Sprintf(`kakelGuest.at(%q)`, name), &at); err != nil || len(at) != 2 {
			at = nil
			if time.Now().After(end) {
				w.t.Fatalf("the page has no %q: %v", name, err)
			}
		}
	}
	p.Click(at[0], at[1], "left", 1)
}

// openInKakel presses Open in kakel on page p, and returns the kakel
// link it handed the system.
func (w *world) openInKakel(p *webtest.Page) string {
	w.t.Helper()
	w.pressOnPage(p, "Open in kakel")
	p.Await("the link handed to kakel", `handed.length === 1`, longest)
	var handed []string
	p.Eval(`handed`, &handed)
	return handed[0]
}

// agent is an agent's kakel -mcp, run on a kakel's computer as the
// program that runs the agent starts it, spoken to on its standard
// input and output.
type agent struct {
	t    *testing.T
	cmd  *exec.Cmd
	in   io.WriteCloser
	out  chan []byte
	next int
	log  *lockedBuffer
}

// startAgent starts kakel -mcp on the computer at home, as an agent's
// host does, and says hello to it.
func (w *world) startAgent(home string) *agent {
	w.t.Helper()
	ag := &agent{t: w.t, out: make(chan []byte, 16), log: &lockedBuffer{}}
	ag.cmd = exec.Command(w.exe, "-mcp")
	ag.cmd.Dir, ag.cmd.Env, ag.cmd.Stderr = home, w.env(home), ag.log
	var err error
	if ag.in, err = ag.cmd.StdinPipe(); err != nil {
		w.t.Fatal(err)
	}
	stdout, err := ag.cmd.StdoutPipe()
	if err != nil {
		w.t.Fatal(err)
	}
	if err := ag.cmd.Start(); err != nil {
		w.t.Fatal(err)
	}
	go func() {
		defer close(ag.out)
		dec := json.NewDecoder(stdout)
		for {
			var m json.RawMessage
			if dec.Decode(&m) != nil {
				return
			}
			ag.out <- m
		}
	}()
	w.t.Cleanup(func() {
		_ = ag.in.Close()
		done := make(chan struct{})
		go func() { _ = ag.cmd.Wait(); close(done) }()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			_ = ag.cmd.Process.Kill()
			<-done
		}
		if w.t.Failed() {
			w.t.Logf("the agent's kakel -mcp said:\n%s", ag.log.String())
		}
	})
	ag.rpc("initialize", map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "e2e", "version": "1"}})
	ag.notify("notifications/initialized")
	return ag
}

// notify sends the agent's kakel -mcp a notification.
func (ag *agent) notify(method string) {
	ag.t.Helper()
	b, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "method": method})
	if _, err := ag.in.Write(append(b, '\n')); err != nil {
		ag.t.Fatal(err)
	}
}

// rpc asks the agent's kakel -mcp method, and returns its result.
func (ag *agent) rpc(method string, params any) json.RawMessage {
	ag.t.Helper()
	ag.next++
	b, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": ag.next, "method": method, "params": params})
	if _, err := ag.in.Write(append(b, '\n')); err != nil {
		ag.t.Fatal(err)
	}
	for end := time.After(longest); ; {
		select {
		case m, ok := <-ag.out:
			if !ok {
				ag.t.Fatalf("kakel -mcp ended before answering %s", method)
			}
			var r struct {
				ID     int             `json:"id"`
				Result json.RawMessage `json:"result"`
				Error  *struct {
					Message string `json:"message"`
				} `json:"error"`
			}
			if json.Unmarshal(m, &r) != nil || r.ID != ag.next {
				continue
			}
			if r.Error != nil {
				ag.t.Fatalf("kakel -mcp answered %s with an error: %s", method, r.Error.Message)
			}
			return r.Result
		case <-end:
			ag.t.Fatalf("kakel -mcp did not answer %s", method)
		}
	}
}

// tool calls the tool name with args, and returns what it says and
// whether it says it failed.
func (ag *agent) tool(name string, args map[string]any) (string, bool) {
	ag.t.Helper()
	var res struct {
		Content []struct {
			Text string `json:"text"`
		} `json:"content"`
		IsError bool `json:"isError"`
	}
	if err := json.Unmarshal(ag.rpc("tools/call", map[string]any{"name": name, "arguments": args}), &res); err != nil {
		ag.t.Fatal(err)
	}
	var said []string
	for _, c := range res.Content {
		said = append(said, c.Text)
	}
	return strings.Join(said, "\n"), res.IsError
}
