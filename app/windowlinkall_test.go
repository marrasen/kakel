package app

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/marrasen/kakel/guestconn"
	"github.com/marrasen/kakel/internal/webtest"
)

// notSharedName is what a pane the guest may not see is called on the
// page.
const notSharedName = "Not shared"

// firstInPage is run in the guest's page first. With no dialog for
// saving, as in Firefox and Safari, a download goes through the save
// worker. hideTab(true) has the page hidden as a tab behind another is:
// it says so, and draws no frame until hideTab(false). drawn counts the
// frames drawn. A headless browser hides no tab of its own, and freezes
// none.
const firstInPage = `delete Window.prototype.showSaveFilePicker; delete window.showSaveFilePicker;
{
	const raf = requestAnimationFrame.bind(window), caf = cancelAnimationFrame.bind(window), held = new Map();
	let hidden = false, n = 0;
	Object.defineProperty(Document.prototype, "visibilityState", {get: () => hidden ? "hidden" : "visible"});
	Object.defineProperty(Document.prototype, "hidden", {get: () => hidden});
	window.requestAnimationFrame = f => { if (!hidden) return raf(f); held.set(--n, f); return n };
	window.cancelAnimationFrame = id => id < 0 ? held.delete(id) : caf(id);
	window.hideTab = on => {
		hidden = on;
		document.dispatchEvent(new Event("visibilitychange"));
		if (!on) { const all = [...held.values()]; held.clear(); all.forEach(f => raf(f)) }
		return 0;
	};
	window.drawn = 0;
	const count = () => { drawn++; requestAnimationFrame(count) };
	requestAnimationFrame(count);
}`

// part is where the part of the page a screen reader calls name is,
// once it has stopped moving, waiting for it with the host going on: a
// button that slides in is clicked where it stands.
func (r *webRig) part(p *webtest.Page, name string) (x, y float64) {
	r.t.Helper()
	var at, was []float64
	r.until(fmt.Sprintf("%q on the page, still", name), func() string {
		was = at
		frames(p, 5)
		if err := p.TryEval(fmt.Sprintf(`kakelGuest.at(%q)`, name), &at); err != nil {
			return err.Error()
		}
		if len(at) != 2 {
			return "there is nothing called that"
		}
		if !slices.Equal(at, was) {
			return fmt.Sprintf("it moves, from %v to %v", was, at)
		}
		return ""
	})
	return at[0], at[1]
}

// titled waits for the browser's tab to be named after the pane title.
func (r *webRig) titled(p *webtest.Page, title string) {
	r.t.Helper()
	r.page(p, "the title "+title, fmt.Sprintf(`document.title === %q`, title+" — kakel"))
}

// stands waits until the share is as ok says.
func (r *webRig) stands(what string, ok func(WindowLink) bool) {
	r.t.Helper()
	r.until(what, func() string {
		if got := r.only(); !ok(got) {
			return fmt.Sprintf("the share reads %+v", got)
		}
		return ""
	})
}

// drop drops a file named name with text in it on the page at x, y, as
// one dragged in from the computer.
func drop(p *webtest.Page, x, y float64, name, text string) {
	p.Eval(fmt.Sprintf(`{ const c = document.querySelector("#gunim"), dt = new DataTransfer();
dt.items.add(new File([%q], %q, {type: "text/plain"}));
for (const kind of ["dragenter", "dragover", "drop"]) c.dispatchEvent(new DragEvent(kind, {bubbles: true, cancelable: true, dataTransfer: dt, clientX: %v, clientY: %v}));
0 }`, text, name, x, y), nil)
}

// frames waits for the page to draw n frames.
func frames(p *webtest.Page, n int) {
	p.Eval(fmt.Sprintf(`new Promise(done => { let n = 0; const f = () => ++n > %d ? done(0) : requestAnimationFrame(f); requestAnimationFrame(f) })`, n), nil)
}

// All of a share in a browser at once: the guest follows the host with
// its page hidden, picks a pane and follows again, sizes the terminals
// for its page and gives them back, and uses the host's folder at each
// of None, Look and Change; the host's share and Window Log say so.
func TestAllOfAShareInABrowser(t *testing.T) {
	r := newWebRig(t)
	top := t.TempDir()
	dir := filepath.Join(top, "Shared")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "plan.txt"), []byte("THE PLAN"), 0o644); err != nil {
		t.Fatal(err)
	}
	// p1 and p2 are terminals in tabs, p3 a Files pane on the folder.
	r.showFolder(dir)
	r.laid("p2", 90, 25)
	r.do(FocusPane{Pane: "p1"})
	l := r.shareWith(guestconn.FilesNone, dir)
	saved := t.TempDir()
	r.browser.Downloads(t, saved)
	p := r.browser.Open(t, l.Link, 1000, 700, 1, firstInPage)
	t.Cleanup(func() {
		if t.Failed() {
			var st any
			_ = p.TryEval(`kakelGuest.state()`, &st)
			t.Logf("the page's state: %v, its console: %q", st, p.Console())
		}
		p.Close()
	})
	r.on(p, webJoin)
	r.page(p, "the keyboard in the name", `document.activeElement.tagName === "TEXTAREA"`)
	p.Type("Bob\r")
	r.on(p, webWaiting)
	r.do(AnswerGuest{ID: l.ID, Allow: true, CanType: true})
	r.on(p, webWindow)
	r.stands("the guest following in p1", func(l WindowLink) bool { return l.In == "p1" && l.Follows })
	r.titled(p, "first")

	// Hidden, the page draws nothing and says nothing, and the host
	// still has the guest where it is: following, in the host's pane.
	var before, after int
	p.Eval(`hideTab(true), drawn`, &before)
	r.do(FocusPane{Pane: "p2"})
	r.stands("the hidden guest following to p2", func(l WindowLink) bool { return l.In == "p2" && l.Follows })
	p.Eval(`drawn`, &after)
	if after > before+1 {
		t.Errorf("the hidden page drew %d frames", after-before)
	}
	p.Eval(`hideTab(false)`, nil)
	r.titled(p, "second")

	// A tab of its own: the guest stays there. The bar's title "first"
	// fades out first, not to be clicked for the tab.
	r.page(p, "the tab alone called first", `kakelGuest.count("first").then(n => n === 1)`)
	x, y := r.part(p, "first")
	p.Click(x, y, "left", 1)
	r.stands("the guest in p1 of its own", func(l WindowLink) bool { return l.In == "p1" && !l.Follows })
	r.titled(p, "first")
	// Follow brings back the host's pane.
	x, y = r.part(p, "Follow Anna")
	p.Click(x, y, "left", 1)
	r.stands("the guest following again", func(l WindowLink) bool { return l.In == "p2" && l.Follows })
	r.titled(p, "second")

	// Sized for the guest's page, the host's terminal has the size the
	// page says, and back to the host's own with Me.
	was, _ := r.sizeOf("p2")
	r.do(SetLinkSize{ID: l.ID, ForGuest: true})
	r.until("the terminal sized for the page", func() string {
		var said []int
		if err := p.TryEval(`kakelGuest.size("p2")`, &said); err != nil {
			return err.Error()
		}
		size, held := r.sizeOf("p2")
		if len(said) != 2 || !held || size.Cols != said[0] || size.Rows != said[1] || size == was {
			return fmt.Sprintf("the page has %v, the host %v, held %v", said, size, held)
		}
		return ""
	})
	if got := r.only().Sizes; !slices.Equal(got, []string{"p2"}) {
		t.Errorf("the share sizes %v", got)
	}
	r.do(SetLinkSize{ID: l.ID})
	r.until("the host's size back", func() string {
		if size, held := r.sizeOf("p2"); held || size != was {
			return fmt.Sprintf("it is %v, held %v, and was %v", size, held, was)
		}
		return ""
	})

	// The Files pane: not shared at first, so the guest is in no pane
	// the host has, as it follows.
	r.do(FocusPane{Pane: "p3"})
	r.page(p, "the Files pane", `kakelGuest.state().shown.includes("p3")`)
	r.stands("the guest following to p3", func(l WindowLink) bool { return l.In == "" && l.Follows })
	r.part(p, notSharedName)

	// Look: the folder is listed, and a file dropped on it goes nowhere.
	r.do(SetLinkFiles{ID: l.ID, Files: guestconn.FilesLook})
	x, y = r.part(p, "plan.txt")
	drop(p, x, y, "looked.txt", "NOT LET IN")
	// The drop is handled in the page's next frame, before Change can
	// be: nothing on the page shows a drop refused, to wait for.
	frames(p, 10)

	// Change: a file dropped is uploaded, and one downloaded.
	r.do(SetLinkFiles{ID: l.ID, Files: guestconn.FilesChange})
	r.page(p, "a folder that may change", fmt.Sprintf(`kakelGuest.state().files === %d`, guestconn.FilesChange))
	x, y = r.part(p, "plan.txt")
	// The file manager hears of Change a moment after the page does: a
	// file dropped before then is refused, and one is dropped again, by
	// another name, a good while after, so a slow upload is seldom made
	// twice. Any of them may land.
	var dropped []string
	var tried time.Time
	r.until("a file uploaded", func() string {
		for _, name := range dropped {
			if got, err := os.ReadFile(filepath.Join(dir, name)); err == nil && string(got) == "DROPPED" {
				return ""
			}
		}
		if time.Since(tried) > 20*time.Second {
			name := fmt.Sprintf("dropped%d.txt", len(dropped)+1)
			dropped, tried = append(dropped, name), time.Now()
			drop(p, x, y, name, "DROPPED")
		}
		return "nothing yet"
	})
	if _, err := os.Stat(filepath.Join(dir, "looked.txt")); err == nil {
		t.Error("a file dropped with Look was uploaded")
	}
	x, y = r.part(p, "plan.txt")
	p.Click(x, y, "left", 1)
	p.Click(x, y, "right", 1)
	x, y = r.part(p, "Download")
	p.Click(x, y, "left", 1)
	r.until("the download", func() string {
		got, err := os.ReadFile(filepath.Join(saved, "plan.txt"))
		if err != nil || !bytes.Equal(got, []byte("THE PLAN")) {
			return fmt.Sprintf("%q, %v", got, err)
		}
		return ""
	})
	var scopes []string
	p.Eval(`navigator.serviceWorker.getRegistrations().then(rs => rs.map(r => r.scope))`, &scopes)
	if len(scopes) != 1 || !strings.HasSuffix(scopes[0], "/gunim-save/") {
		t.Errorf("the download did not go through the save worker: %q", scopes)
	}

	// None: the pane is not shared again.
	r.do(SetLinkFiles{ID: l.ID, Files: guestconn.FilesNone})
	r.part(p, notSharedName)

	// The Window Log has all of it. Of files, it has each upload once, by
	// its own name, and what was read: the file downloaded, and what the
	// file manager read to preview, which the host can't tell from it.
	var landed []string
	for _, name := range dropped {
		if _, err := os.Stat(filepath.Join(dir, name)); err == nil {
			landed = append(landed, name)
		}
	}
	link := r.a.linkByID(l.ID)
	var files []string
	r.until("the Window Log", func() string {
		link.filesLog.flush()
		logged := r.logged.String()
		for _, want := range []string{"sized for the guest's page", "sized for this window",
			"may look at the files", "may change the files", "may use no files", `plan.txt"`} {
			if !strings.Contains(logged, want) {
				return "it has no " + want
			}
		}
		for _, name := range landed {
			if !strings.Contains(logged, name+`"`) {
				return "it has no " + name
			}
		}
		files = nil
		for _, line := range strings.Split(logged, "\n") {
			if i := strings.Index(line, `the guest "Bob" `); i >= 0 && !strings.Contains(line, `"Bob", from`) {
				files = append(files, line[i:])
			}
		}
		return ""
	})
	did := map[string]map[string]int{"uploaded": {}, "read": {}}
	for _, line := range files {
		verb, rest, _ := strings.Cut(strings.TrimPrefix(line, `the guest "Bob" `), " ")
		var names []string
		n := 0
		if one, ok := strings.CutPrefix(rest, `"Shared/`); ok {
			name, _, _ := strings.Cut(one, `"`)
			names, n = []string{name}, 1
		} else if _, err := fmt.Sscanf(rest, "%d files", &n); err == nil {
			// A run of them, every one named while there are few.
			_, among, _ := strings.Cut(rest, "among them ")
			for _, q := range strings.Split(among, ", ") {
				names = append(names, strings.Trim(q, `"`))
			}
		}
		if did[verb] == nil || len(names) == 0 || len(names) != n {
			t.Errorf("the Window Log says %q", line)
			continue
		}
		for _, name := range names {
			did[verb][name]++
		}
	}
	for name, n := range did["uploaded"] {
		if n != 1 || !slices.Contains(landed, name) {
			t.Errorf("the Window Log says %q was uploaded %d times, and %q landed", name, n, landed)
		}
	}
	if len(did["uploaded"]) != len(landed) {
		t.Errorf("the Window Log says %v were uploaded, and %q landed", did["uploaded"], landed)
	}
	// The file downloaded is read once or, previewed a while before, twice.
	for name, n := range did["read"] {
		if name == "plan.txt" && n > 2 || name != "plan.txt" && (n != 1 || !slices.Contains(landed, name)) {
			t.Errorf("the Window Log says %q was read %d times", name, n)
		}
	}
	if did["read"]["plan.txt"] == 0 {
		t.Errorf("the Window Log says nothing of the file downloaded: %q", files)
	}
	if bad := p.Errors(); len(bad) > 0 {
		t.Errorf("the page's errors: %q", bad)
	}
}
