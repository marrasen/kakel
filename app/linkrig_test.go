package app

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/marrasen/gunim/geom"
	"github.com/marrasen/gunim/gunimtest"

	"github.com/marrasen/kakel/guestconn"
	"github.com/marrasen/kakel/internal/testhome"
	"github.com/marrasen/kakel/look"
	"github.com/marrasen/kakel/relay"
	"github.com/marrasen/kakel/screen"
	"github.com/marrasen/kakel/settings"
	"github.com/marrasen/kakel/themes"
	"github.com/marrasen/kakel/vt"
)

// said is a session whose program says what a test has it say, and keeps
// what it is sent.
type said struct {
	out  chan []byte
	done chan struct{}
	once sync.Once
	mu   sync.Mutex
	got  []byte
	rest []byte
}

func newSaid() *said { return &said{out: make(chan []byte, 64), done: make(chan struct{})} }

func (s *said) say(text string) { s.out <- []byte(text) }

func (s *said) Read(p []byte) (int, error) {
	if len(s.rest) == 0 {
		select {
		case s.rest = <-s.out:
		case <-s.done:
			return 0, io.EOF
		}
	}
	n := copy(p, s.rest)
	s.rest = s.rest[n:]
	return n, nil
}

func (s *said) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.got = append(s.got, p...)
	return len(p), nil
}

func (s *said) sent() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return string(s.got)
}

func (s *said) Close() error          { s.once.Do(func() { close(s.done) }); return nil }
func (s *said) Resize(int, int) error { return nil }
func (s *said) Wait() error           { return nil }

// webClient is a web client to give a relay: one that does nothing.
func webClient(t *testing.T) func() (zipped, sig []byte, ok bool) {
	t.Helper()
	var wasm bytes.Buffer
	z := gzip.NewWriter(&wasm)
	if _, err := z.Write([]byte("\x00asm\x01\x00\x00\x00")); err != nil {
		t.Fatal(err)
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	zipped, _, err := relay.MakeBundle(map[string][]byte{
		"index.html": []byte("<!doctype html><title>kakel</title>"), "wasm_exec.js": []byte("// runs it"), "client.wasm.gz": wasm.Bytes(),
	})
	if err != nil {
		t.Fatal(err)
	}
	return func() ([]byte, []byte, bool) { return zipped, nil, true }
}

// openRelay is a relay that takes any web client, and its URL.
func openRelay(t *testing.T) string {
	t.Helper()
	secret := relay.NewSecret()
	s := relay.NewServer(secret)
	s.AllowUnsigned = true
	// Reached from this machine with no proxy in between: the guest's
	// address is the one it connects from.
	s.SetProxies(nil)
	ts := httptest.NewServer(s)
	t.Cleanup(ts.Close)
	return ts.URL + "/k/" + secret
}

// openSigningRelay is a relay as openRelay is, that says it takes only
// signed pages, as a relay in use does: the tests have no signed page.
func openSigningRelay(t *testing.T) string {
	t.Helper()
	secret := relay.NewSecret()
	s := relay.NewServer(secret)
	s.AllowUnsigned = true
	// Reached from this machine with no proxy in between: the guest's
	// address is the one it connects from.
	s.SetProxies(nil)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/about") {
			s.ServeHTTP(w, r)
			return
		}
		rec := httptest.NewRecorder()
		s.ServeHTTP(rec, r)
		var about relay.About
		if err := json.Unmarshal(rec.Body.Bytes(), &about); err != nil {
			t.Error(err)
		}
		about.Unsigned = false
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(about)
	}))
	t.Cleanup(ts.Close)
	return ts.URL + "/k/" + secret
}

// linkRig is a kakel with two windows, the first of them to share, and a
// terminal of a test's in each.
type linkRig struct {
	t        *testing.T
	a        *app
	one, two *ownWin
	url      string
	// progs are the programs in the panes, by pane.
	progs map[string]*said
	// logged is the Window Log, written through out: read it with
	// loggedNow while the program may still log.
	logged *bytes.Buffer
	out    *lockedWriter
}

// newLinkRig makes one. The first window holds the terminals p1 and p2
// and the file manager p3, the second the terminal p4 and the secrets.
func newLinkRig(t *testing.T) *linkRig {
	t.Helper()
	r := &linkRig{t: t, url: openRelay(t), progs: map[string]*said{}, logged: &bytes.Buffer{}}
	out := &lockedWriter{w: io.MultiWriter(r.logged, testWriter{t})}
	r.out = out
	log.SetOutput(out)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	a := newApp(gunimtest.New(t, geom.Sz(400, 300), nil).Client(), screen.NewShells())
	a.ctx = t.Context()
	a.settings = mustSettings(t)
	a.shares.client = webClient(t)
	a.palette = vt.DefaultPalette()
	for _, th := range themes.Built() {
		made, err := look.Of(th)
		if err != nil {
			t.Fatal(err)
		}
		a.themes = append(a.themes, made)
	}
	r.a, r.one = a, a.cur
	a.pickTheme(a.themes[0].Name)
	r.terminal("p1", "first")
	r.terminal("p2", "second")
	a.addPane(Pane{ID: "p3", Title: "/home/anna/PRIVATE-FOLDER", Kind: KindFileManager}, nil, Placement{})
	r.two = a.addWindow(gunimtest.New(t, geom.Sz(400, 300), nil).Client(), nil)
	a.front(r.two)
	r.terminal("p4", "ELSEWHERE")
	a.addPane(Pane{ID: "p5", Title: "SECRET-NAME", Kind: KindSecrets}, nil, Placement{})
	a.front(r.one)
	// Panes the program opens itself, such as the Sharing pane, take
	// numbers past the ones named here.
	a.next = 100
	a.publish()
	t.Cleanup(func() {
		r.drain()
		for len(a.st.Panes) > 0 {
			a.remove(a.st.Panes[0].ID)
		}
	})
	return r
}

// loggedNow is the Window Log so far, read between the program's writes.
func (r *linkRig) loggedNow() string {
	r.out.mu.Lock()
	defer r.out.mu.Unlock()
	return r.logged.String()
}

// lockedWriter has one writer at a time.
type lockedWriter struct {
	mu sync.Mutex
	w  io.Writer
}

func (l *lockedWriter) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.w.Write(p)
}

// testWriter writes to a test's log, while it runs.
type testWriter struct{ t *testing.T }

func (w testWriter) Write(p []byte) (int, error) {
	if w.t.Context().Err() == nil {
		w.t.Log(strings.TrimSpace(string(p)))
	}
	return len(p), nil
}

// drain does what waits to be done.
func (r *linkRig) drain() {
	for {
		select {
		case f := <-r.a.events:
			f()
		case <-time.After(20 * time.Millisecond):
			return
		}
	}
}

// settle gives what is on its way the time to arrive.
func (r *linkRig) settle() {
	end := time.Now().Add(300 * time.Millisecond)
	r.until("a moment", func() bool { return time.Now().After(end) })
}

// terminal opens a terminal pane with a program of the test's.
func (r *linkRig) terminal(id, title string) {
	prog := newSaid()
	r.progs[id] = prog
	r.a.addPane(Pane{ID: id, Title: title}, screen.Open(prog, r.a.palette, r.a.hooks(id)), Placement{})
}

// until runs the program, publishing after each event as it does, until
// ok.
func (r *linkRig) until(what string, ok func() bool) {
	r.t.Helper()
	defer stuckAfter(what, 40*time.Second)()
	for end := time.Now().Add(20 * time.Second); !ok(); {
		select {
		case f := <-r.a.events:
			f()
			if !r.a.gone {
				r.a.publish()
			}
		case <-time.After(5 * time.Millisecond):
		}
		if time.Now().After(end) {
			r.t.Fatalf("waited for %s: %+v", what, r.a.st.Sharing.Shares)
		}
	}
}

// do has the program carry out in, as the run loop does.
func (r *linkRig) do(in any) {
	r.a.handle(in)
	r.a.publish()
}

// hostShare is a share of the rig's first window, made by Share this
// window…, and the link it copied.
type hostShare struct{ ID, Link string }

// keysHere keeps the rig's host key and people in the test's own
// folder, and stops the shares' server as the test ends.
func (r *linkRig) keysHere() {
	r.t.Helper()
	if r.a.serving.hostKey != "" {
		return
	}
	dir := testhome.Dir(r.t)
	r.a.serving.hostKey, r.a.serving.allowed = filepath.Join(dir, "host_key"), filepath.Join(dir, "authorized_keys")
	r.a.shares.people = filepath.Join(dir, PeopleFile)
	r.t.Cleanup(r.a.stopSharesServer)
}

// share shares window one as Share this window… does, through the rig's
// relay, letting the guest type or only watch, and returns the share
// once its link can be opened.
func (r *linkRig) share(canType bool) hostShare {
	r.t.Helper()
	return r.shareOf(r.one, canType)
}

// shareOf shares window w, as share does.
func (r *linkRig) shareOf(w *ownWin, canType bool) hostShare {
	r.t.Helper()
	r.keysHere()
	if len(r.a.settings.Relays()) == 0 {
		r.do(AddRelay{URL: r.url})
	}
	r.do(ShareThisWindow{Window: w.id})
	id := r.a.windowShare(w.id)
	if id == "" {
		r.t.Fatalf("no share of the window: %+v", r.a.st.Notices)
	}
	if !canType {
		r.do(EditShare{ID: id, Edit: func(sh *settings.Share) { sh.May.Type = false }})
	}
	r.until("the share's links on the relay", func() bool {
		run := r.a.shares.runs[id]
		return run != nil && run.links.reached
	})
	link := ""
	for i := len(r.a.st.Notices) - 1; i >= 0 && link == ""; i-- {
		if n := r.a.st.Notices[i]; n.Title == "Link copied" {
			link = n.Clipboard
		}
	}
	if link == "" {
		r.t.Fatalf("no link was copied: %+v", r.a.st.Notices)
	}
	return hostShare{ID: id, Link: link}
}

// asking waits for the user to be asked about a guest of share id, and
// is the question.
func (r *linkRig) asking(id string) Ask {
	r.t.Helper()
	var q Ask
	r.until("the user to be asked", func() bool {
		i := slices.IndexFunc(r.a.st.Asks, func(q Ask) bool { return strings.HasSuffix(q.Title, " asks to join "+r.a.shareName(id)) })
		if i >= 0 {
			q = r.a.st.Asks[i]
		}
		return i >= 0
	})
	return q
}

// answer answers the question about a guest of share id.
func (r *linkRig) answer(id string, allow bool) {
	r.t.Helper()
	q := r.asking(id)
	r.do(AskAnswered{ID: q.ID, Yes: allow})
}

// guests are the people in share id, and those waiting.
func (r *linkRig) guests(id string) []Guest {
	r.a.showServing()
	for _, sh := range r.a.st.Sharing.Shares {
		if sh.ID == id {
			return sh.In
		}
	}
	return nil
}

// visitor is a guest, which keeps everything it is ever told.
type visitor struct {
	r    *linkRig
	link relay.ShareLink
	key  guestconn.Key
	s    *guestconn.Session

	mu   sync.Mutex
	told []string
}

// visit opens the link as a guest does, with nothing asked yet.
func (r *linkRig) visit(link string) *visitor {
	r.t.Helper()
	l, err := relay.ParseShareLink(link)
	if err != nil {
		r.t.Fatal(err)
	}
	key, err := guestconn.NewKey()
	if err != nil {
		r.t.Fatal(err)
	}
	v := &visitor{r: r, link: l, key: key}
	if err := v.dial(); err != nil {
		r.t.Fatal(err)
	}
	return v
}

// dial connects the guest to the host, again if it has been.
func (v *visitor) dial() error {
	secret, err := guestconn.ParseSecret(v.link.Secret)
	if err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() {
		ctx, cancel := context.WithTimeout(v.r.t.Context(), 15*time.Second)
		defer cancel()
		reach := func(ctx context.Context) (net.Conn, error) { return relay.JoinShare(ctx, v.link, relay.Dialer{}) }
		var err error
		v.s, err = guestconn.Dial(ctx, reach, guestconn.Options{Secret: secret, Key: v.key})
		done <- err
	}()
	var got error
	v.r.until("the guest to connect", func() bool {
		select {
		case got = <-done:
			return true
		default:
			return false
		}
	})
	if got != nil {
		return got
	}
	s := v.s
	v.r.t.Cleanup(func() { _ = s.Close() })
	go func() {
		for {
			select {
			case <-s.Changed():
				v.keep(s)
			case <-s.Done():
				return
			}
		}
	}()
	return nil
}

// keep keeps what the guest is told now.
func (v *visitor) keep(s *guestconn.Session) {
	raw, err := json.Marshal(s.View().State)
	if err != nil {
		panic(err)
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	v.told = append(v.told, string(raw))
}

// state waits for a state of the window that ok is true of.
func (v *visitor) state(what string, ok func(guestconn.State) bool) guestconn.State {
	v.r.t.Helper()
	v.r.until(what, func() bool { return ok(v.s.View().State) })
	return v.s.View().State
}

// paneIDs are the panes of a state.
func paneIDs(st guestconn.State) []string {
	var out []string
	for _, p := range st.Panes {
		out = append(out, p.ID)
	}
	return out
}

// shareWith shares window one as share does, with folder in it too, to
// look at or change as files says, and returns the share once its link
// can be opened.
func (r *linkRig) shareWith(files guestconn.FilesMay, folder string) hostShare {
	r.t.Helper()
	l := r.share(true)
	may := settings.FilesLook
	if files == guestconn.FilesChange {
		may = settings.FilesChange
	}
	r.do(EditShare{ID: l.ID, Edit: func(sh *settings.Share) {
		sh.What.Items = append(sh.What.Items, settings.ShareItem{Kind: settings.ItemFolder, Path: folder})
		sh.May.Files = may
	}})
	return l
}

// visitErr is what a guest who opens the link is told at once.
func (r *linkRig) visitErr(link string) error {
	r.t.Helper()
	l, err := relay.ParseShareLink(link)
	if err != nil {
		r.t.Fatal(err)
	}
	key, err := guestconn.NewKey()
	if err != nil {
		r.t.Fatal(err)
	}
	return (&visitor{r: r, link: l, key: key}).dial()
}
