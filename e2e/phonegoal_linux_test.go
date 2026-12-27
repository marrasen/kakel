package e2e_test

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/marrasen/kakel/e2e/wgphone"
	"github.com/marrasen/kakel/internal/clientbuild"
	"github.com/marrasen/kakel/internal/webtest"
	"github.com/marrasen/kakel/relay"
)

// The goal of the milestone "kakel on the phone" (#593,
// review/phone-kakel-plan.md): Robin adds the phone pixel in the desktop's
// own window, and from mobile data opens kakel in the phone's browser, sees
// both computers, takes over a terminal, sleeps, comes back, and is
// removed. e2e/PHONE.md says how to run it, and what it doesn't prove.
//
// Nothing is a stand-in. The computers run the kakel built here: the
// desktop in its window on a private X server, the box at home as kakel
// -serve -hub, the network's hub. The phone is a network namespace of its
// own on mobile data, with a WireGuard tunnel on a TUN device made from
// the exact text of the code the desktop shows, and headless Chrome in it
// at 360×740 with touch, which opens the second code as the camera would.
// Robin clicks and types in the windows, and taps on the page, as a person
// does. The page is told apart by what a screen reader reads of it.
//
// The web client is built here, with the hooks of a build for the tests
// that read what the page shows, and signed by a throwaway key that the
// hub takes in place of kakel's release key: the desktop gives it to the
// hub as a released kakel gives its own.
//
// It runs only when KAKEL_E2E_PHONE is set. KAKEL_E2E_PHONE_TO, as
// "pair", ends it after the stage so called. KAKEL_E2E_SHOTS names a
// folder for a picture of each window after each stage, of the phone light
// and dark, and frames of the changes.

// phoneGoalStage is one stage of the day.
type phoneGoalStage struct {
	name, what string
	do         func(*phoneDay)
}

// phoneGoalStages are the stages, in the order of the day.
func phoneGoalStages() []phoneGoalStage {
	return []phoneGoalStage{
		{"network", "the desktop makes a network, with the box at home as its hub, kakel -serve -hub", (*phoneDay).network},
		{"add", "the desktop adds pixel, all computers, a PIN: its tunnel comes up from the code shown", (*phoneDay).add},
		{"pair", "the second code opens kakel in Chrome: a PIN twice, the desktop says it paired, both computers listed", (*phoneDay).pair},
		{"terminal", "a terminal open on the desktop is taken over, and a new one opened on the box", (*phoneDay).terminal},
		{"sleep", "the phone sleeps past the page's hang-up, wakes, and the terminal goes on; 15 minutes away asks the PIN", (*phoneDay).sleep},
		{"restart", "kakel on the box is restarted: the page says so, and comes back with the terminal the holder kept", (*phoneDay).restart},
		{"pins", "wrong PINs to the wait, Unlock on the desktop, and a new PIN by Show the codes again", (*phoneDay).pins},
		{"use", "What it can use… takes the desktop away from pixel: the page and the hub refuse it", (*phoneDay).use},
		{"remove", "pixel is removed: its terminal closes, and nothing it kept gets it in", (*phoneDay).remove},
		{"older", "a phone an older kakel added is given computers, and gets the page by scanning once", (*phoneDay).older},
	}
}

// TestPhoneGoal is the goal of "kakel on the phone", end to end.
func TestPhoneGoal(t *testing.T) {
	if os.Getenv("KAKEL_E2E_PHONE") == "" {
		t.Skip("the goal of kakel on the phone: set KAKEL_E2E_PHONE=1 to run it")
	}
	if share := os.Getenv(insideEnv); share != "" {
		phoneGoalInside(t, share)
		return
	}
	for _, name := range []string{"Xvfb", "ip", "nft"} {
		if _, err := exec.LookPath(name); err != nil {
			t.Fatalf("this test needs %s: %v", name, err)
		}
	}
	if _, err := webtest.FindChrome(); err != nil {
		t.Fatalf("this test needs Chrome: %v", err)
	}
	// Built out here, where modules can still be fetched.
	exe, err := buildKakel()
	if err != nil {
		t.Fatal(err)
	}
	share := nothingShare(t)
	client, pub := signedClient(t, share)
	older := olderPhoneKakel(t, share)
	err = enterNetworks(t, share, "KAKEL_E2E_EXE="+exe, "TMPDIR="+filepath.Join(share, "tmp"),
		"KAKEL_E2E_WEB="+client, releaseKeyEnv+"="+pub, "KAKEL_E2E_OLDER="+older)
	b, readErr := os.ReadFile(filepath.Join(share, "report.json"))
	var rep []nothingResult
	if readErr == nil {
		readErr = json.Unmarshal(b, &rep)
	}
	text := nothingReport(rep)
	t.Logf("\n%s", text)
	if to := os.Getenv("GITHUB_STEP_SUMMARY"); to != "" {
		if f, err := os.OpenFile(to, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644); err == nil {
			_, _ = io.WriteString(f, "### kakel on the phone\n\n```\n"+text+"```\n")
			_ = f.Close()
		}
	}
	if err != nil || readErr != nil {
		t.Fatalf("kakel on the phone: %v", errors.Join(err, readErr))
	}
}

// signedClient builds the web client with the tests' hooks, signs it with
// a throwaway key, and keeps it in dir as client.zip and client.zip.sig.
// It returns the bundle's path and the key's public half.
func signedClient(t *testing.T, dir string) (path, pub string) {
	t.Helper()
	files, err := clientbuild.Build(clientbuild.Demo)
	if err != nil {
		t.Fatal(err)
	}
	packed, err := clientbuild.Packed(files)
	if err != nil {
		t.Fatal(err)
	}
	zipped, manifest, err := relay.MakeBundle(packed)
	if err != nil {
		t.Fatal(err)
	}
	pk, sk, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	path = filepath.Join(dir, "client.zip")
	sig := base64.StdEncoding.EncodeToString(ed25519.Sign(sk, manifest)) + "\n"
	if err := os.WriteFile(path, zipped, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path+".sig", []byte(sig), 0o600); err != nil {
		t.Fatal(err)
	}
	// A hub takes the client of a released kakel only, by its version.
	if err := os.WriteFile(path+".version", []byte(clientVersion+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return path, base64.StdEncoding.EncodeToString(pk)
}

// clientVersion is the version the test's web client is given as, as a
// release build would stamp one in: newer than any release yet.
const clientVersion = "v0.99.0-e2e"

// olderTag is the last released kakel that adds phones and knows nothing
// of kakel's page on them.
const olderTag = "v0.12.2-beta.35"

// olderPhoneKakel is kakel built from olderTag, with the tests' hooks, in
// dir, or "" where git can't reach the tag, as in a clone without it: the
// stage older then fails, saying so.
func olderPhoneKakel(t *testing.T, dir string) string {
	t.Helper()
	root, err := clientbuild.SourceRoot()
	if err != nil {
		t.Fatal(err)
	}
	git := func(args ...string) ([]byte, error) {
		cmd := exec.Command("git", args...)
		cmd.Dir = root
		return cmd.CombinedOutput()
	}
	if out, err := git("cat-file", "-e", olderTag+"^{commit}"); err != nil {
		t.Logf("kakel %s: git can't reach it: %v %s", olderTag, err, out)
		return ""
	}
	tree := filepath.Join(dir, "older-src")
	defer func() {
		if out, err := git("worktree", "remove", "--force", tree); err != nil {
			t.Errorf("git worktree remove %s: %v\n%s", tree, err, out)
		}
	}()
	if out, err := git("worktree", "add", "--detach", tree, olderTag); err != nil {
		t.Fatalf("git worktree add: %v\n%s", err, out)
	}
	exe := filepath.Join(dir, "kakel-older")
	build := exec.Command("go", "build", "-tags", "e2e", "-o", exe, ".")
	build.Dir = tree
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build of %s: %v\n%s", olderTag, err, out)
	}
	return exe
}

// phoneDay is Robin's day with the phone: newcomer's computers, with the
// box at home that is the hub, and the phone.
type phoneDay struct {
	*newcomer
	// box is kakel -serve -hub at home, and boxHome its computer; hubArgs
	// are what it was started with after -serve.
	box     *kakel
	boxHome string
	hubArgs []string
	// ids are the computers' device IDs, by name.
	ids map[string]string
	// phone is pixel's network, tun its tunnel, conf the code it was
	// made from, and chrome the browser on it.
	phone  *netns
	tun    *wgphone.Tunnel
	conf   string
	chrome *webtest.Browser
	// page is kakel's page as Robin has it open, and link the second
	// code, as the camera opened it.
	page *webtest.Page
	link string
	// pin is the PIN chosen, and boxTerm the title of the terminal the
	// phone opened on the box.
	pin, boxTerm string
	// ahead is how far ahead the computers' clocks for the page run.
	ahead time.Duration
	// oldPage is the page as it was left when pixel was removed.
	oldPage *webtest.Page
	// claimed is what kakel -hub-claim printed on the box.
	claimed string
	// shots is where the pictures go, "" for none, and dark says the
	// phone is set to dark, light otherwise.
	shots string
	dark  bool
	// found are the faults seen on the way that fail no check, said at
	// the end.
	found []string
}

// The names of the day.
const (
	pgDesktop = "robin-desktop"
	pgBox     = "box"
	pgPhone   = "pixel"
)

// phoneGoalInside is the day, in the pretend internet.
func phoneGoalInside(t *testing.T, share string) {
	xvfb, err := exec.LookPath("Xvfb")
	if err != nil {
		t.Fatal(err)
	}
	net := newHomeNet(t, share)
	// Mobile data: the phone's own network, behind the carrier's router.
	net.addLAN("mobile", "203.0.113.40", "100.64.0.0/24")
	w := &world{t: t, exe: os.Getenv("KAKEL_E2E_EXE"), client: os.Getenv("KAKEL_E2E_WEB"), xvfb: xvfb, displays: map[string]string{}, on: net.on}
	n := &newcomer{day: &day{w: w, t: t, skip: map[int]bool{}, answersPassphrase: true}, net: net, everyone: map[string]bool{}, alone: map[string]bool{}, rawSeen: map[string][]string{}}
	d := &phoneDay{newcomer: n, ids: map[string]string{}, shots: os.Getenv("KAKEL_E2E_SHOTS"),
		// The page takes light or dark as it opens, so a run has one:
		// Checks' parts dark, Nightly's whole run light.
		dark: os.Getenv("KAKEL_E2E_PHONE_SCHEME") == "dark"}
	if d.shots != "" {
		if err := os.MkdirAll(d.shots, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	upTo := os.Getenv("KAKEL_E2E_PHONE_TO")
	// KAKEL_E2E_PHONE_STAGES picks the stages run after the first three,
	// which every run has: a network, a phone and a browser paired. CI runs
	// the rest in parts at once, each from a fresh start, and Nightly all
	// of them in order.
	var only []string
	if v := os.Getenv("KAKEL_E2E_PHONE_STAGES"); v != "" {
		only = strings.Split(v, ",")
		for _, name := range only {
			if !slices.ContainsFunc(phoneGoalStages(), func(s phoneGoalStage) bool { return s.name == name }) {
				t.Fatalf("KAKEL_E2E_PHONE_STAGES: no stage is called %q", name)
			}
		}
	}
	var rep []nothingResult
	defer func() {
		b, err := json.Marshal(rep)
		if err == nil {
			err = os.WriteFile(filepath.Join(share, "report.json"), b, 0o600)
		}
		if err != nil {
			t.Error(err)
		}
		for _, f := range d.found {
			t.Logf("FOUND: %s", f)
		}
	}()
	for i, s := range phoneGoalStages() {
		d.n = i + 1
		if i >= 3 && only != nil && !slices.Contains(only, s.name) {
			continue
		}
		t.Logf("stage %d, %s: %s", d.n, s.name, s.what)
		r := nothingResult{Name: s.name, What: s.what, State: "FAILED"}
		start := time.Now()
		func() {
			defer func() {
				r.Took = time.Since(start)
				rep = append(rep, r)
				d.shootAll(s.name)
				if t.Failed() && d.page != nil {
					// What the page said last, which never holds a PIN or a
					// code (phoneview's TestNothingSecretIsLogged).
					said := d.page.Console()
					said = said[max(0, len(said)-60):]
					t.Logf("stage %d: the page's console, last:\n\t%s", d.n, strings.Join(said, "\n\t"))
				}
			}()
			s.do(d)
			if !t.Failed() {
				r.State = "PASSED"
			}
		}()
		t.Logf("stage %d, %s: %s in %v", d.n, s.name, r.State, r.Took.Round(time.Millisecond))
		if s.name == upTo {
			t.Logf("KAKEL_E2E_PHONE_TO=%s: the stages after are not run", upTo)
			return
		}
	}
}

// shootAll keeps a picture of each window of the desktop, and of the
// phone's page light and dark.
func (d *phoneDay) shootAll(stage string) {
	if d.shots == "" {
		return
	}
	// "-end": a picture taken in the stage may have the stage's name.
	d.shoot(stage + "-end")
	if d.page != nil {
		d.phoneShot(stage + "-end")
	}
}

// phoneShot keeps a picture of the page, once it stands still.
func (d *phoneDay) phoneShot(name string) {
	d.t.Helper()
	d.phoneShotOf(d.page, name)
}

// phoneShotOf is phoneShot of the tab p.
func (d *phoneDay) phoneShotOf(p *webtest.Page, name string) {
	d.t.Helper()
	if d.shots == "" || p == nil {
		return
	}
	time.Sleep(1500 * time.Millisecond)
	file := filepath.Join(d.shots, fmt.Sprintf("%02d-phone-%s-%s.png", d.n, name, d.schemeName()))
	if err := os.WriteFile(file, p.PNG(), 0o644); err != nil {
		d.t.Error(err)
	}
}

// schemeName is "dark" or "light", as the phone is set.
func (d *phoneDay) schemeName() string {
	if d.dark {
		return "dark"
	}
	return "light"
}

// scheme has the phone in light or dark, as its own setting says.
func (d *phoneDay) scheme(p *webtest.Page, scheme string) {
	p.Call("Emulation.setEmulatedMedia", map[string]any{"features": []map[string]string{
		{"name": "prefers-color-scheme", "value": scheme},
	}}, nil)
}

// frames keeps n pictures of the page 80 ms apart, as it changes.
func (d *phoneDay) frames(name string, n int) {
	d.t.Helper()
	if d.shots == "" || d.page == nil {
		return
	}
	for i := range n {
		file := filepath.Join(d.shots, fmt.Sprintf("%02d-frames-%s-%02d.png", d.n, name, i))
		if err := os.WriteFile(file, d.page.PNG(), 0o644); err != nil {
			d.t.Error(err)
		}
		time.Sleep(80 * time.Millisecond)
	}
}

// deskFrames keeps n pictures of window win of k 100 ms apart, as it
// changes.
func (d *phoneDay) deskFrames(k *kakel, win, name string, n int) {
	d.t.Helper()
	if d.shots == "" {
		return
	}
	for i := range n {
		res, err := k.http.Get("http://" + k.addr + "/shot?w=" + win)
		if err != nil {
			continue
		}
		b, err := io.ReadAll(res.Body)
		_ = res.Body.Close()
		if err == nil {
			err = os.WriteFile(filepath.Join(d.shots, fmt.Sprintf("%02d-deskframes-%s-%02d.png", d.n, name, i)), b, 0o644)
		}
		if err != nil {
			d.t.Error(err)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// find notes a fault seen that fails no check, to be said at the end.
func (d *phoneDay) find(format string, args ...any) {
	s := fmt.Sprintf("stage %d: ", d.n) + fmt.Sprintf(format, args...)
	d.t.Log("FOUND: " + s)
	d.found = append(d.found, s)
}

// hubLine is the line kakel -serve -hub prints, that shows the hub is
// yours.
var hubLine = regexp.MustCompile(`kakelhub1\.\S+`)

// Stage network: the desktop makes the network. Its hub is another computer
// of Robin's, the box at home: the page shows the command to run there,
// Robin runs it, and pastes the line it prints.
func (d *phoneDay) network() {
	d.t.Helper()
	const at = "#466"
	d.desktopHome = d.w.newComputer(pgDesktop)
	d.boxHome = d.w.newComputer(pgBox)
	d.net.computer(d.boxHome)
	d.desktop = d.w.start("the desktop's kakel", d.desktopHome)
	d.dw = d.desktop.front()
	k := d.desktop
	np := d.networkPane(k, d.dw)
	d.click(k, np, at, "Create a network", named("button", "Create a network"))
	d.needs(k, np, at, "the name, filled in", func(n node) bool { return n.shown() && n.Role == "text field" && n.Value == networkName })
	d.next(k, np, at)
	d.needs(k, np, at, "the question where they meet", saying("Where do your computers meet?"))
	d.click(k, np, at, "Another computer of mine", named("radio button", "Another computer of mine"))
	d.needs(k, np, at, "At home, picked", func(n node) bool { return n.shown() && n.Name == "At home" && n.Checked })
	d.typeInto(k, np, at, "its name on the internet", field("Name, as home.example.com"), homeName)
	cmd := d.needs(k, np, at, "the command to run there", func(n node) bool {
		return n.shown() && strings.HasPrefix(n.Name, "kakel -serve -hub ") && strings.Contains(n.Name, "-hub-name "+homeName)
	}).Name
	// Run as the page says, but for -install: the tests may install no
	// service on this computer.
	args := strings.Fields(cmd)
	if args[len(args)-1] != "-install" {
		d.t.Fatalf("step %d: the command to run on the hub is %q", d.n, cmd)
	}
	d.hubArgs = args[2 : len(args)-1]
	d.hub.port, _ = strconv.Atoi(d.hubArgs[1])
	d.deskFrames(k, np, "hub-step", 4)
	d.box = d.w.startServer("the box's kakel", d.boxHome, d.hubArgs...)
	// Without -install it says to type kakel -hub-claim there for the line,
	// and Robin does.
	d.until("the box to say how to claim it", func() string {
		if !strings.Contains(d.box.log.String(), "Type kakel -hub-claim here") {
			return "it printed:\n" + d.box.log.String()
		}
		return ""
	})
	var out []byte
	d.net.must("kakel -hub-claim on the box", d.w.run(d.boxHome, func() (err error) {
		claim := exec.Command(d.w.exe, "-hub-claim")
		claim.Dir, claim.Env = d.boxHome, d.w.screenless(d.boxHome)
		out, err = claim.CombinedOutput()
		return err
	}))
	d.claimed = string(out)
	line := hubLine.FindString(string(out))
	if line == "" {
		d.t.Fatalf("step %d: kakel -hub-claim printed no line:\n%s", d.n, out)
	}
	d.typeInto(k, np, at, "the line it printed", field("The line, kakelhub1."), line)
	d.next(k, np, at)
	// The router: what it says goes into it, pointed at the box.
	d.needs(k, np, at, "the protocol, UDP", func(n node) bool { return n.shown() && n.Name == "UDP" })
	d.net.forward("udp", d.hub.port, d.boxHome)
	d.walkOn(k, np, at)
}

// walkOn goes through the steps of Create a network after the hub's as
// they come, until the network is made: each step, as its line "Step 3 of
// 6: Router" names it, is done once, and Next or Create pressed.
func (d *phoneDay) walkOn(k *kakel, np, at string) {
	d.t.Helper()
	done := map[string]bool{}
	for end := time.Now().Add(longest); time.Now().Before(end); time.Sleep(300 * time.Millisecond) {
		nodes, err := k.read(np)
		if err != nil {
			d.t.Fatal(err)
		}
		has := func(m match) bool { return slices.ContainsFunc(nodes, m) }
		if has(saying(networkName + " is ready")) {
			d.awaitNet(k, at, "the network made", longest, func() string {
				if n := k.state().Network; n.ID == "" || len(n.Devices) != 2 {
					return fmt.Sprintf("network %+v", n)
				}
				return ""
			})
			d.setHub(hub{home: d.boxHome, port: d.hub.port})
			for _, dev := range k.state().Network.Devices {
				d.ids[dev.Name] = dev.ID
			}
			d.click(k, np, at, "Close", named("button", "Close"))
			return
		}
		// The desktop asks whether the hub is Robin's, by the device key
		// that kakel -hub-claim printed on the box: Robin compares them.
		if win, ok := k.anyShows(saying("Create the network on this hub?"), 0); ok {
			var fp string
			for _, n := range k.findAll(win, func(n node) bool { return n.shown() && strings.HasPrefix(n.Name, "SHA256:") }) {
				fp = n.Name
			}
			if fp == "" || !strings.Contains(d.claimed, "Device key:  "+fp) {
				q, _ := k.read(win)
				d.t.Fatalf("step %d: the question about the hub shows the device key %q, and the box printed:\n%s\nit shows:\n%s", d.n, fp, d.claimed, said(q))
			}
			d.shoot("hub-question")
			creates := k.findAll(win, named("button", "Create"))
			k.clickAt(win, creates[len(creates)-1])
			k.await("the question about the hub answered", func() string {
				if _, still := k.anyShows(saying("Create the network on this hub?"), 0); still {
					return "it still asks"
				}
				return ""
			})
			continue
		}
		step := ""
		for _, n := range nodes {
			if n.shown() && n.Role == "status" && strings.HasPrefix(n.Name, "Step ") {
				step = n.Name
			}
		}
		if step == "" || done[step] {
			continue
		}
		d.t.Logf("stage %d: %s", d.n, step)
		switch {
		case has(field("Address, as")):
			d.typeInto(k, np, at, "the address the router shows", field("Address, as"), homeAddr)
		case has(named("text field", "Passphrase")):
			d.passphraseAsked(k, np, at)
		case has(func(n node) bool { return n.shown() && n.Role == "checkbox" && n.Name == "I have it on paper" }):
			d.keepSheet(k, np, at)
			done[step] = true
			continue
		}
		done[step] = true
		go1 := func(n node) bool { return (named("button", "Create")(n) || named("button", "Next")(n)) && !n.Disabled }
		d.click(k, np, at, "Next or Create", go1)
	}
	nodes, _ := k.read(np)
	d.t.Fatalf("step %d: making the network didn't end; it shows:\n%s", d.n, said(nodes))
}

// Stage add: Add a phone… in the desktop's window, with all computers and
// a PIN. The phone turns its tunnel on from the code's exact text, and the
// page slides on to the second code.
func (d *phoneDay) add() {
	d.t.Helper()
	const at = "#601"
	k := d.desktop
	np := d.networkPane(k, d.dw)
	d.click(k, np, at, "Add a phone…", named("button", "Add a phone…"))
	d.vaultIfAsked(k)
	d.needs(k, np, at, "the step Computers", saying("Which computers may this phone use?"))
	d.needs(k, np, at, "All my computers, picked", checked("All my computers", true))
	d.needs(k, np, at, "the PIN, ticked", checked("Ask for a PIN when kakel is opened on the phone", true))
	d.deskFrames(k, np, "computers", 3)
	d.next(k, np, at)
	d.needs(k, np, "#413", "the phone's name", func(n node) bool { return n.shown() && n.Role == "text field" && n.Value == "phone" })
	k.typeIn(np, pgPhone)
	k.find(np, "the phone's name filled in", func(n node) bool { return n.Role == "text field" && n.Value == pgPhone })
	d.click(k, np, "#413", "Show the code", func(n node) bool {
		return n.shown() && n.Role == "button" && n.Name == "Show the code" && !n.Disabled
	})
	d.vaultIfAsked(k, func() bool { return k.state().Network.Code != "" })
	d.conf = d.codeShown(k, func(code string) bool { _, err := wgphone.Parse(code); return err == nil })
	c, _ := wgphone.Parse(d.conf)
	if want := homeName + ":" + strconv.Itoa(d.hub.port); c.Endpoint != want {
		d.t.Fatalf("step %d: the phone's code leads to %s, not to the hub, %s", d.n, c.Endpoint, want)
	}
	d.phoneOn()
	d.deskFrames(k, np, "slides-on", 8)
	d.link = d.codeShown(k, func(code string) bool { return pairLink(code) })
	d.t.Logf("stage %d: the second code opens %s", d.n, redactLink(d.link))
}

// redactLink is link without the pairing secret after its #, for a log.
func redactLink(link string) string {
	if i := strings.IndexByte(link, '#'); i >= 0 {
		return link[:i] + "#…"
	}
	return link
}

// firstLine is s up to its first line end.
func firstLine(s string) string {
	line, _, _ := strings.Cut(s, "\n")
	return line
}

// codeShown waits for the desktop's window to show a code that is, and is
// its exact text. The test reads the text the QR code holds as kakel's
// state says it: that is what the picture of it is drawn from.
func (d *phoneDay) codeShown(k *kakel, is func(string) bool) string {
	d.t.Helper()
	var code string
	d.until("a code shown", func() string {
		code = k.state().Network.Code
		if !is(code) {
			// Never its text: a WireGuard code holds the phone's key.
			return fmt.Sprintf("the code shown is another, %d bytes, starting %q", len(code), firstLine(redactLink(code)))
		}
		return ""
	})
	return code
}

// phoneOn makes the phone's network, on mobile data, and turns its tunnel
// on from d.conf, as the WireGuard app does with the code scanned: the
// address on the device, and a route for each range the code carries.
func (d *phoneDay) phoneOn() {
	d.t.Helper()
	if d.phone == nil {
		d.net.move("phone", "mobile")
		d.phone = d.net.computer("phone")
	}
	var err error
	d.net.must("the phone's tunnel", d.net.in(d.phone, func() error {
		d.tun, err = wgphone.UpTUN(d.conf, "wg0")
		return err
	}))
	c := d.tun.Config
	d.net.ip(d.phone, "addr add "+netip.PrefixFrom(c.Address, 32).String()+" dev wg0")
	d.net.ip(d.phone, "link set wg0 up")
	for _, p := range c.AllowedIPs {
		d.net.ip(d.phone, "route add "+p.String()+" dev wg0")
	}
	d.t.Cleanup(d.tun.Close)
}

// chromeOn starts Chrome on the phone, in its network, with a home of
// its own.
func (d *phoneDay) chromeOn() {
	d.t.Helper()
	home := filepath.Join(d.t.TempDir(), "phone-home")
	if err := os.MkdirAll(home, 0o700); err != nil {
		d.t.Fatal(err)
	}
	was := os.Getenv("HOME")
	_ = os.Setenv("HOME", home)
	defer func() { _ = os.Setenv("HOME", was) }()
	d.net.must("Chrome on the phone", d.net.in(d.phone, func() (err error) {
		d.chrome, err = webtest.Start()
		return err
	}))
	d.t.Cleanup(d.chrome.Close)
}

// open opens url in a new tab of the phone's Chrome, as the camera opens a
// code it read: 360×740, touch, light.
func (d *phoneDay) open(url string) *webtest.Page {
	d.t.Helper()
	p := d.chrome.Open(d.t, "about:blank", 360, 740, 2, pointersSeen)
	p.Call("Emulation.setTouchEmulationEnabled", map[string]any{"enabled": true, "maxTouchPoints": 5}, nil)
	d.scheme(p, d.schemeName())
	p.Call("Page.navigate", map[string]any{"url": url}, nil)
	return p
}

// pointersSeen keeps the last of the pointer events the browser gave the
// page, for a tap lost to say what the browser did with it.
const pointersSeen = `window.kakelPointers = [];
for (const type of ["pointerdown", "pointerup", "pointercancel"]) {
	addEventListener(type, e => { kakelPointers.push(type + " " + e.pointerType + " " + Math.round(e.clientX) + "," + Math.round(e.clientY));
		if (kakelPointers.length > 16) kakelPointers.shift(); }, true);
}
`

// pageSays is all a screen reader reads on the page now, a line each.
func pageSays(p *webtest.Page) string {
	var lines []string
	if err := p.TryEval(`kakelGuest.said()`, &lines); err != nil {
		return "(the page can't be read: " + err.Error() + ")"
	}
	return strings.Join(lines, "\n")
}

// awaitPage waits for the page to say text, and else fails, saying what it
// says.
func (d *phoneDay) awaitPage(p *webtest.Page, what, text string, within time.Duration) {
	d.t.Helper()
	d.awaitPageOf(p, what, within, func(says string) bool { return strings.Contains(says, text) })
}

// awaitPageOf waits for ok to take what the page says, and else fails.
func (d *phoneDay) awaitPageOf(p *webtest.Page, what string, within time.Duration, ok func(says string) bool) string {
	d.t.Helper()
	began := time.Now()
	var says string
	for end := began.Add(within); ; time.Sleep(200 * time.Millisecond) {
		says = pageSays(p)
		if ok(says) {
			saySlow(d.t, began, "the phone: "+what)
			return says
		}
		if time.Now().After(end) {
			d.failShot(p)
			d.t.Fatalf("step %d: the phone: waited %v for %s; the page says:\n%s", d.n, within, what, says)
		}
	}
}

// failShot keeps a picture of the page as a stage fails.
func (d *phoneDay) failShot(p *webtest.Page) {
	if d.shots == "" {
		return
	}
	_ = os.WriteFile(filepath.Join(d.shots, fmt.Sprintf("%02d-phone-failed.png", d.n)), p.PNG(), 0o644)
}

// tap taps with a finger what a screen reader calls name, once it stands
// still.
func (d *phoneDay) tap(p *webtest.Page, name string) {
	d.t.Helper()
	d.tapAt(p, strconv.Quote(name), fmt.Sprintf(`kakelGuest.at(%q)`, name))
}

// tapAfter taps the first part a screen reader calls name after the one it
// calls first, as New terminal under a computer's name.
func (d *phoneDay) tapAfter(p *webtest.Page, first, name string) {
	d.t.Helper()
	d.tapAt(p, strconv.Quote(name)+" under "+strconv.Quote(first), fmt.Sprintf(`kakelGuest.atAfter(%q, %q)`, first, name))
}

// tapAt taps where the promise where says, once it stands still.
func (d *phoneDay) tapAt(p *webtest.Page, what, where string) {
	d.t.Helper()
	var at, was []float64
	for end := time.Now().Add(time.Minute); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		at = nil
		read := `new Promise(r => requestAnimationFrame(() => requestAnimationFrame(r))).then(() => ` + where + `)`
		if err := p.TryEval(read, &at); err != nil || len(at) != 2 {
			continue
		}
		if len(was) == 2 && at[0] == was[0] && at[1] == was[1] {
			p.Tap(at[0], at[1], 80*time.Millisecond)
			return
		}
		was = at
	}
	d.failShot(p)
	d.t.Fatalf("step %d: nothing called %s on the page, which says:\n%s", d.n, what, pageSays(p))
}

// tapPIN taps a PIN on the PIN's keys, each digit seen to land.
func (d *phoneDay) tapPIN(p *webtest.Page, pin string) {
	d.t.Helper()
	for i, c := range pin {
		d.tap(p, string(c))
		want := fmt.Sprintf("%d/%d", (i+1)%len(pin), len(pin))
		var got string
		for end := time.Now().Add(10 * time.Second); got != want && time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
			got = ""
			_ = p.TryEval(`kakelGuest.value("PIN")`, &got)
		}
		if got != want {
			var seen any
			_ = p.TryEval(`kakelPointers`, &seen)
			d.failShot(p)
			d.t.Fatalf("step %d: tapping %q, digit %d of the PIN, the pad holds %q, not %q; the browser gave it %v; the page says:\n%s", d.n, c, i+1, got, want, seen, pageSays(p))
		}
	}
}

// Stage pair: the second code, opened in Chrome as the camera opens it,
// asks for a PIN twice. The desktop says the browser paired, and the page
// lists both computers.
func (d *phoneDay) pair() {
	d.t.Helper()
	d.chromeOn()
	d.page = d.open(d.link)
	p := d.page
	d.awaitPage(p, "the PIN to choose", "Choose a PIN", 2*time.Minute)
	d.frames("choose", 4)
	d.phoneShot("choose")
	d.pin = "246813"
	d.tapPIN(p, d.pin)
	d.awaitPage(p, "the PIN again", "again", time.Minute)
	d.phoneShot("again")
	d.tapPIN(p, d.pin)
	d.frames("paired", 10)
	says := d.awaitPageOf(p, "both computers", time.Minute, func(s string) bool {
		return strings.Contains(s, pgDesktop) && strings.Contains(s, pgBox) && !strings.Contains(s, "PIN")
	})
	d.t.Logf("stage %d: the page says:\n%s", d.n, says)
	k := d.desktop
	np := d.networkPane(k, d.dw)
	d.needs(k, np, "#600", "that the browser paired", saying("Chrome"))
}

// The terminals of the day: the one open on the desktop, named deskTerm,
// with what was typed there before the phone came.
const (
	deskTerm  = "notes"
	deskSaid  = "before-the-phone-42"
	phoneSaid = "typed-on-the-phone-42"
)

// termOpen waits for the page to show a terminal, working, and is its key.
func (d *phoneDay) termOpen(p *webtest.Page) string {
	d.t.Helper()
	d.awaitJS(p, "a terminal working", `kakelPhone.view().term.working === true`, time.Minute)
	var key string
	p.Eval(`kakelPhone.view().term.key`, &key)
	// It has the keyboard, as a person sees its cursor before typing.
	d.awaitJS(p, "the terminal to have the keyboard", termHasKeys, 30*time.Second)
	return key
}

// termHasKeys is true on the page while a terminal has the keyboard: a
// group as tall as the screen, not the PIN's keys (a group of 330 px or so),
// which may still have it a frame after the PIN.
const termHasKeys = `kakelGuest.focused().then(f => f !== null && f[0] === "group" && f[1] > 500)`

// awaitJS waits for the promise or value js to be true on the page.
func (d *phoneDay) awaitJS(p *webtest.Page, what, js string, within time.Duration) {
	d.t.Helper()
	began := time.Now()
	for end := began.Add(within); ; time.Sleep(200 * time.Millisecond) {
		var ok bool
		if err := p.TryEval(`Promise.resolve(`+js+`)`, &ok); err == nil && ok {
			saySlow(d.t, began, "the phone: "+what)
			return
		}
		if time.Now().After(end) {
			var view any
			_ = p.TryEval(`kakelPhone.view()`, &view)
			d.failShot(p)
			d.t.Fatalf("step %d: the phone: waited %v for %s; the page is %v, and says:\n%s", d.n, within, what, view, pageSays(p))
		}
	}
}

// termScreen is what the terminal open on the page shows.
func termScreen(p *webtest.Page) string {
	var s string
	_ = p.TryEval(`kakelGuest.screen(kakelPhone.view().term.key) || ""`, &s)
	return s
}

// termShows waits for the terminal open on the page to show text.
func (d *phoneDay) termShows(p *webtest.Page, text string) {
	d.t.Helper()
	d.awaitJS(p, "the terminal to show "+text, fmt.Sprintf(`(kakelGuest.screen(kakelPhone.view().term.key) || "").includes(%q)`, text), 30*time.Second)
}

// typeOnPhone types line on the phone's keyboard, and Enter.
func (d *phoneDay) typeOnPhone(p *webtest.Page, line string) {
	d.t.Helper()
	p.Type(line)
	p.Press(webtest.Key{Name: "Enter", Code: "Enter", Number: 13, Text: "\r"})
}

// sttySize is the rows and columns stty size printed last on screen.
var sttySize = regexp.MustCompile(`(?m)^(\d+) (\d+)\s*$`)

// lastSize is the last size stty size printed on screen, as "rows cols".
func lastSize(screen string) string {
	m := sttySize.FindAllStringSubmatch(screen, -1)
	if len(m) == 0 {
		return ""
	}
	return m[len(m)-1][1] + " " + m[len(m)-1][2]
}

// toShell has the desktop's window show its shell, in front of Settings,
// with a click on its tab.
func (d *phoneDay) toShell() {
	d.t.Helper()
	k := d.desktop
	for _, p := range k.state().Panes {
		if p.Kind == "" && !p.Ended && strconv.Itoa(p.Window) == d.dw {
			k.click(d.dw, "the shell's tab", func(n node) bool { return n.shown() && named("tab", p.Title)(n) })
			k.await("the shell in front", func() string {
				if f := k.state().Focus[d.dw]; f != p.ID {
					return f + " is"
				}
				return ""
			})
			return
		}
	}
	d.t.Fatalf("step %d: the desktop's window %s has no shell: %+v", d.n, d.dw, k.state().Panes)
}

// deskPane is the desktop's terminal called deskTerm.
func (d *phoneDay) deskPane() pane {
	d.t.Helper()
	for _, p := range d.desktop.state().Panes {
		if p.Title == deskTerm && !p.Ended {
			return p
		}
	}
	d.t.Fatalf("step %d: the desktop has no terminal %s: %+v", d.n, deskTerm, d.desktop.state().Panes)
	return pane{}
}

// deskShows waits for the desktop's terminal to show text.
func (d *phoneDay) deskShows(text string) {
	d.t.Helper()
	d.desktop.await("the desktop's terminal to show "+text, func() string {
		if sc := d.deskPane().Screen; !strings.Contains(sc, text) {
			return fmt.Sprintf("it shows %q", sc)
		}
		return ""
	})
}

// Stage terminal: a terminal open on the desktop, with text in it, is taken
// over on the phone: its text is there, what is typed runs there, and it has
// the phone's size while it is on the phone, and the desktop's after Back.
// Then a new terminal on the box.
func (d *phoneDay) terminal() {
	d.t.Helper()
	k, p := d.desktop, d.page
	d.toShell()
	k.titled(d.dw, deskTerm)
	k.typeIn(d.dw, "echo before-the-phone-$((6*7))\r")
	d.deskShows(deskSaid)
	k.typeIn(d.dw, "stty size\r")
	var deskSize string
	k.await("the desktop's size", func() string {
		if deskSize = lastSize(d.deskPane().Screen); deskSize == "" {
			return "no size printed"
		}
		return ""
	})
	d.awaitPage(p, "the desktop's terminal listed", deskTerm, time.Minute)
	d.tapAfter(p, pgDesktop, deskTerm)
	d.frames("opening", 8)
	d.termOpen(p)
	d.termShows(p, deskSaid)
	d.typeOnPhone(p, "echo typed-on-the-phone-$((7*6))")
	d.deskShows(phoneSaid)
	d.termShows(p, phoneSaid)
	d.typeOnPhone(p, "stty size")
	// The size printed before the phone took it over may have scrolled
	// or wrapped away on the phone's narrower screen: the one awaited is
	// the last size on it, once it is another than the desktop's.
	var phoneSize string
	for end := time.Now().Add(30 * time.Second); ; time.Sleep(200 * time.Millisecond) {
		if phoneSize = lastSize(termScreen(p)); phoneSize != "" && phoneSize != deskSize {
			break
		}
		if time.Now().After(end) {
			d.t.Fatalf("step %d: waited 30s for stty size on the phone; its terminal shows:\n%s", d.n, termScreen(p))
		}
	}
	var cols int
	if f := strings.Fields(phoneSize); len(f) == 2 {
		cols, _ = strconv.Atoi(f[1])
	}
	if phoneSize == deskSize || cols == 0 || cols > 60 {
		d.t.Fatalf("step %d: on the phone, the terminal is %s (rows cols), and on the desktop it was %s", d.n, phoneSize, deskSize)
	}
	d.t.Logf("stage %d: the terminal is %s on the phone, %s on the desktop", d.n, phoneSize, deskSize)
	d.phoneShot("terminal")
	d.tap(p, "Back")
	d.frames("back", 8)
	d.awaitJS(p, "the list again", `kakelPhone.view().screen === "list" && kakelPhone.view().term.title === undefined`, 30*time.Second)
	// The desktop's own size again, as soon as the phone let it go.
	k.typeIn(d.dw, "stty size\r")
	k.await("the desktop's size again", func() string {
		if got := lastSize(d.deskPane().Screen); got != deskSize {
			return fmt.Sprintf("it printed %q, not %q", got, deskSize)
		}
		return ""
	})
	d.shoot("terminal-desktop")
	// A new terminal on the box, in the phone's own window there.
	d.tapAfter(p, pgBox, "New terminal")
	d.termOpen(p)
	d.typeOnPhone(p, "echo on-$(basename $HOME)")
	d.termShows(p, "on-"+pgBox)
	p.Eval(`kakelPhone.view().term.title`, &d.boxTerm)
	d.t.Logf("stage %d: the new terminal on the box is called %q", d.n, d.boxTerm)
	d.phoneShot("box-terminal")
	d.tap(p, "Back")
	d.awaitJS(p, "the list again", `kakelPhone.view().screen === "list"`, 30*time.Second)
	d.awaitPage(p, "the box's terminal listed", d.boxTerm, 30*time.Second)
}

// sight has the page go out of sight, or come back into it, as the browser
// says it: its visibility, and the event.
func sight(p *webtest.Page, shown bool) {
	state := "hidden"
	if shown {
		state = "visible"
	}
	p.Eval(fmt.Sprintf(`Object.defineProperty(document, "visibilityState", {configurable: true, get() { return %q; }});
		document.dispatchEvent(new Event("visibilitychange")); true`, state), nil)
}

// asleep has the phone sleep, or wake: the page goes out of sight and is
// frozen, as a phone does with a tab when its screen goes off, and the
// tunnel stops; woken, the other way round.
func (d *phoneDay) asleep(on bool) {
	d.t.Helper()
	p := d.page
	if on {
		sight(p, false)
		p.Call("Page.setWebLifecycleState", map[string]any{"state": "frozen"}, nil)
		d.net.must("the tunnel asleep", d.tun.Freeze())
		return
	}
	d.net.must("the tunnel awake", d.net.in(d.phone, d.tun.Thaw))
	p.Call("Page.setWebLifecycleState", map[string]any{"state": "active"}, nil)
	sight(p, true)
}

// later has both computers' clocks for the page and the PIN run ahead by
// by, as after that long a wait (app/e2ephones.go, page-later).
func (d *phoneDay) later(by time.Duration) {
	d.t.Helper()
	d.ahead += by
	for _, k := range []*kakel{d.desktop, d.box} {
		if err := k.call("POST", "/phones", map[string]string{"op": "page-later", "name": d.ahead.String()}, nil); err != nil {
			d.t.Fatalf("step %d: %s's clock: %v", d.n, k.name, err)
		}
	}
	d.t.Logf("stage %d: the computers' clocks for the page run %v ahead", d.n, d.ahead)
}

// awayLong has the page out of sight for longer than the computers keep a
// PIN given, 15 minutes, by their clocks: it is asked again as it comes
// back.
func (d *phoneDay) awayLong() {
	d.t.Helper()
	sight(d.page, false)
	// The computers hear the page went out of sight through the hub, so
	// after a moment: the clocks are moved on once they have, or the time
	// out of sight would start after the 16 minutes.
	d.heardAway()
	d.later(16 * time.Minute)
	// The computers look at browsers out of sight every 30 s at most.
	time.Sleep(35 * time.Second)
	d.doors()
	sight(d.page, true)
}

// heardAway waits until each computer's door of kakel's page holds the
// browser out of sight, where it holds it at all.
func (d *phoneDay) heardAway() {
	d.t.Helper()
	for _, k := range []*kakel{d.desktop, d.box} {
		k.await("the page out of sight, as "+k.name+" heard", func() string {
			var says []string
			if err := k.call("POST", "/phones", map[string]string{"op": "page-door"}, &says); err != nil {
				return err.Error()
			}
			for _, l := range says {
				if strings.Contains(l, ": in sight,") {
					return l
				}
			}
			return ""
		})
	}
}

// doors logs what each computer's door of kakel's page remembers of the
// browsers that gave their PIN.
func (d *phoneDay) doors() {
	d.t.Helper()
	for _, k := range []*kakel{d.desktop, d.box} {
		var says []string
		if err := k.call("POST", "/phones", map[string]string{"op": "page-door"}, &says); err != nil {
			d.t.Logf("stage %d: %s's page door: %v", d.n, k.name, err)
			continue
		}
		d.t.Logf("stage %d: %s's page door:\n\t%s", d.n, k.name, strings.Join(says, "\n\t"))
	}
}

// Stage sleep: with the desktop's terminal open, the phone sleeps for
// longer than the page waits out of sight before it hangs up, a minute, and
// wakes: the terminal goes on, with no PIN, as 15 minutes haven't passed.
// Then 15 minutes out of sight, by the computers' clocks: the PIN is asked.
func (d *phoneDay) sleep() {
	d.t.Helper()
	p := d.page
	d.tapAfter(p, pgDesktop, deskTerm)
	d.termOpen(p)
	d.asleep(true)
	// The desktop has its own size back while the phone sleeps.
	time.Sleep(75 * time.Second)
	d.shoot("asleep")
	d.asleep(false)
	d.frames("wakes", 12)
	d.termOpen(p)
	d.termShows(p, phoneSaid)
	d.typeOnPhone(p, "echo awake-$((5*5))")
	d.deskShows("awake-25")
	if says := pageSays(p); strings.Contains(says, "PIN") {
		d.t.Fatalf("step %d: woken within 15 minutes, the page asks for the PIN:\n%s", d.n, says)
	}
	d.phoneShot("awake")
	d.awayLong()
	d.frames("pin-again", 8)
	d.awaitPage(p, "the PIN asked again", "PIN for "+pgPhone, time.Minute)
	d.phoneShot("pin-asked")
	d.tapPIN(p, d.pin)
	d.awaitJS(p, "the PIN gone", `kakelPhone.view().screen !== "pin"`, time.Minute)
	d.termOpen(p)
	d.termShows(p, "awake-25")
}

// Stage restart: kakel on the box is stopped, and started again, with the
// box's terminal open on the phone. Its shell was in the holder, which
// stays: the page says the box went, and comes back to the same terminal by
// itself.
func (d *phoneDay) restart() {
	d.t.Helper()
	p := d.page
	d.tap(p, "Back")
	d.awaitJS(p, "the list", `kakelPhone.view().screen === "list"`, 30*time.Second)
	d.tapAfter(p, pgBox, d.boxTerm)
	d.termOpen(p)
	d.termShows(p, "on-"+pgBox)
	d.box.stop()
	d.frames("box-stopped", 10)
	says := d.awaitPageOf(p, "the page to say the box went", time.Minute, func(s string) bool {
		var working bool
		_ = p.TryEval(`kakelPhone.view().term.working`, &working)
		return !working
	})
	d.t.Logf("stage %d: with kakel on the box stopped, the page says:\n%s", d.n, says)
	if !strings.Contains(says, "Connection lost") {
		d.t.Fatalf("step %d: with kakel on the box stopped, the page doesn't say the connection was lost:\n%s", d.n, says)
	}
	d.phoneShot("box-stopped")
	d.box = d.w.startServer("the box's kakel, again", d.boxHome, d.hubArgs...)
	d.frames("box-back", 10)
	// kakel there forgot the PIN given as it restarted, by design: the page
	// asks it by itself, over the box's terminal.
	d.awaitPage(p, "the PIN asked by the box", "PIN for "+pgPhone, time.Minute)
	d.phoneShot("box-pin")
	d.tapPIN(p, d.pin)
	d.awaitJS(p, "the PIN gone", `kakelPhone.view().screen !== "pin"`, time.Minute)
	d.termOpen(p)
	d.termShows(p, "on-"+pgBox)
	d.typeOnPhone(p, "echo still-$((3*3))")
	d.termShows(p, "still-9")
	d.phoneShot("box-back")
}

// doneAdding closes Add a phone, or Show the codes again…, where it is still
// open after the phone paired, with Done, as Robin would.
func (d *phoneDay) doneAdding(k *kakel, np string) {
	d.t.Helper()
	if k.shows(np, named("button", "Done"), 0) {
		d.click(k, np, "#600", "Done", named("button", "Done"))
	}
}

// phoneMenu opens pixel's ⋯ menu under Phones on the desktop, and picks
// item there.
func (d *phoneDay) phoneMenu(name, item string) string {
	d.t.Helper()
	k := d.desktop
	np := d.networkPane(k, d.dw)
	d.doneAdding(k, np)
	k.reveal(np, name+"'s menu", named("button", "More for "+name))
	d.click(k, np, "#600", name+"'s menu", named("button", "More for "+name))
	d.click(k, np, "#600", item, named("menu item", item))
	return np
}

// menuHas reports whether pixel's ⋯ menu on the desktop has item, and
// closes it.
func (d *phoneDay) menuHas(name, item string) bool {
	d.t.Helper()
	k := d.desktop
	np := d.networkPane(k, d.dw)
	d.doneAdding(k, np)
	k.reveal(np, name+"'s menu", named("button", "More for "+name))
	d.click(k, np, "#600", name+"'s menu", named("button", "More for "+name))
	d.needs(k, np, "#600", "the menu", func(n node) bool { return n.shown() && n.Role == "menu item" })
	has := k.shows(np, named("menu item", item), 0)
	k.key(np, "escape")
	return has
}

// triesLeft is the tries left before the lock the computers said, added up.
const triesLeft = `kakelPhone.view().computers.reduce((n, c) => n + Math.max(c.tries, 0), 0)`

// wrongPINs types the wrong PIN n times, each once a computer takes it, and
// seen counted.
func (d *phoneDay) wrongPINs(n int) {
	d.t.Helper()
	p := d.page
	for range n {
		// A wait of a moment at one: the PIN goes to another that asks, or
		// is typed as the wait ends.
		d.awaitJS(p, "a computer that takes the PIN", `kakelPhone.view().computers.some(c => c.kind === "asks for the PIN")`, 30*time.Second)
		var before int
		p.Eval(triesLeft, &before)
		d.tapPIN(p, "000000")
		d.awaitJS(p, "the wrong PIN counted", fmt.Sprintf(`(v => !v.computers.some(c => c.kind === "connecting") &&
			(v.computers.some(c => c.kind === "locked") || %s < %d))(kakelPhone.view())`, triesLeft, before), 30*time.Second)
		// Seen shake, as a person waits for it before typing again.
		time.Sleep(time.Second)
	}
}

// Stage pins: wrong PINs, each computer counting those tried at it. The
// first four are tried again at once; from the fifth at one, it waits three
// seconds, and the next goes to the other, the page saying only what
// became of the PIN typed. On to the lock: at most 9 at each and one more,
// 19. Unlock on the desktop is a fresh start at both. Then Forgot the PIN?,
// and a new PIN with Show the codes again…: the old one no longer works.
func (d *phoneDay) pins() {
	d.t.Helper()
	p := d.page
	d.tap(p, "Back")
	d.awaitJS(p, "the list", `kakelPhone.view().screen === "list"`, 30*time.Second)
	d.awayLong()
	d.awaitPage(p, "the PIN asked", "PIN for "+pgPhone, time.Minute)
	d.wrongPINs(4)
	d.awaitPage(p, "a wrong PIN", "Wrong PIN. Try again.", 30*time.Second)
	d.phoneShot("wrong")
	d.wrongPINs(1)
	says := pageSays(p)
	d.t.Logf("stage %d: after five wrong PINs, the page says:\n%s", d.n, says)
	d.frames("wrong-five", 6)
	d.phoneShot("wrong-five")
	// On to the lock, typed as soon as a computer takes the PIN; once a
	// wait is seen on every computer, its picture.
	wrong, shotWait := 5, false
	for ; wrong < 25; wrong++ {
		var locked bool
		p.Eval(`kakelPhone.view().computers.some(c => c.kind === "locked")`, &locked)
		if locked {
			break
		}
		var all bool
		p.Eval(`kakelPhone.view().computers.every(c => c.kind === "waits after wrong PINs")`, &all)
		if all && !shotWait {
			shotWait = true
			d.frames("wait", 6)
			d.phoneShot("wait")
			d.t.Logf("stage %d: with both computers waiting, the page says:\n%s", d.n, pageSays(p))
		}
		d.wrongPINs(1)
	}
	// Locked: at the box, and at the desktop once it has heard of it. Till
	// then, the PIN still goes to the desktop, which counts its own.
	says = d.awaitPageOf(p, "the lock", time.Minute, func(s string) bool {
		return strings.Contains(s, "Too many wrong PINs. Unlock it on a laptop or desktop") || strings.Contains(s, "Locked on ")
	})
	d.t.Logf("stage %d: locked, the page says:\n%s", d.n, says)
	if wrong < 10 || wrong > 19 {
		d.t.Fatalf("step %d: the phone is locked after %d wrong PINs, not 10 to 19 (9 at each computer and one more)", d.n, wrong)
	}
	d.t.Logf("stage %d: locked after %d wrong PINs", d.n, wrong)
	d.phoneShot("locked")
	// Unlock is in pixel's menu on the desktop once it has the lock.
	for end := time.Now().Add(3 * time.Minute); !d.menuHas(pgPhone, "Unlock"); time.Sleep(5 * time.Second) {
		if time.Now().After(end) {
			d.t.Fatalf("step %d: 3 minutes after the lock, the desktop's menu for %s has no Unlock", d.n, pgPhone)
		}
	}
	np := d.phoneMenu(pgPhone, "Unlock")
	d.deskFrames(d.desktop, np, "unlock", 4)
	// Robin looked at the desktop, not the phone: the page comes back into
	// sight, and asks again once the computers have heard of the Unlock,
	// each with all ten tries.
	const fresh = `kakelPhone.view().computers.every(c => c.kind === "asks for the PIN" && c.tries === 10)`
	for end := time.Now().Add(2 * time.Minute); ; {
		var ok bool
		p.Eval(fresh, &ok)
		if ok {
			break
		}
		if time.Now().After(end) {
			var view any
			p.Eval(`kakelPhone.view()`, &view)
			d.failShot(p)
			d.t.Fatalf("step %d: 2 minutes after Unlock, no fresh start at both: the page is %v, and says:\n%s", d.n, view, pageSays(p))
		}
		sight(p, false)
		sight(p, true)
		time.Sleep(5 * time.Second)
	}
	d.awaitPage(p, "the PIN asked after Unlock", "PIN for "+pgPhone, 30*time.Second)
	if says := pageSays(p); strings.Contains(says, "Too many wrong PINs") || strings.Contains(says, "Locked on") {
		d.t.Fatalf("step %d: unlocked, the page still says:\n%s", d.n, says)
	}
	d.phoneShot("unlocked")
	d.tapPIN(p, d.pin)
	d.awaitJS(p, "in again", `kakelPhone.view().screen === "list"`, time.Minute)

	// Forgot the PIN?
	d.awayLong()
	d.awaitPage(p, "the PIN asked", "PIN for "+pgPhone, time.Minute)
	d.tap(p, "Forgot the PIN?")
	d.frames("forgot", 6)
	d.awaitPage(p, "where the codes are", "Show the codes again", 30*time.Second)
	d.phoneShot("forgot")
	np = d.phoneMenu(pgPhone, "Show the codes again…")
	d.vaultIfAsked(d.desktop)
	// The WireGuard code first, the same tunnel; then the browser's.
	d.walkCodes(np)
	link := d.codeShown(d.desktop, func(code string) bool { return pairLink(code) && code != d.link })
	d.shoot("codes-again")
	// Scanned with the camera, it opens in the browser: a new tab.
	old := d.page
	d.page = d.open(link)
	p = d.page
	d.awaitPage(p, "a new PIN to choose", "Choose a PIN", time.Minute)
	oldPIN := d.pin
	d.pin = "975310"
	d.tapPIN(p, d.pin)
	d.awaitPage(p, "the new PIN again", "again", time.Minute)
	d.tapPIN(p, d.pin)
	d.awaitPageOf(p, "both computers", time.Minute, func(s string) bool {
		return strings.Contains(s, pgDesktop) && strings.Contains(s, pgBox) && !strings.Contains(s, "PIN for")
	})
	d.closeCodes(np)
	d.awaitJS(p, "both open in the new tab", `kakelPhone.view().computers.every(c => c.open)`, time.Minute)
	// The old PIN no longer works. The first tab is the same browser as
	// the new one, and so let in while the computers remember it: it is
	// tried after a quarter of an hour away.
	sight(old, false)
	d.awayLong()
	sight(old, true)
	d.awaitPage(old, "the PIN asked in the first tab", "PIN for "+pgPhone, time.Minute)
	d.tapPIN(old, oldPIN)
	d.awaitPage(old, "the old PIN refused", "Wrong PIN", 30*time.Second)
	d.phoneShotOf(old, "old-pin")
	time.Sleep(time.Second)
	d.tapPIN(old, d.pin)
	d.awaitJS(old, "in with the new PIN, in the first tab", `kakelPhone.view().computers.every(c => c.open)`, time.Minute)
	old.Close()
	if strings.Contains(pageSays(p), "PIN for "+pgPhone) {
		d.tapPIN(p, d.pin)
	}
	d.awaitJS(p, "both open in the new tab again", `kakelPhone.view().computers.every(c => c.open)`, time.Minute)
}

// walkCodes goes on through Show the codes again… to the browser's code:
// the WireGuard code is the one the phone has, and Next goes on.
func (d *phoneDay) walkCodes(np string) {
	d.t.Helper()
	k := d.desktop
	for end := time.Now().Add(longest); time.Now().Before(end); time.Sleep(300 * time.Millisecond) {
		code := k.state().Network.Code
		if pairLink(code) {
			return
		}
		if c, err := wgphone.Parse(code); err == nil && c.PrivateKey != d.tun.Config.PrivateKey {
			d.find("Show the codes again… shows a WireGuard code with another key than the phone has")
		}
		if k.shows(np, func(n node) bool { return named("button", "Next")(n) && !n.Disabled }, 0) {
			d.next(k, np, "#600")
		}
	}
	nodes, _ := k.read(np)
	d.t.Fatalf("step %d: Show the codes again… never shows the browser's code; it shows:\n%s", d.n, said(nodes))
}

// closeCodes closes Add a phone, or Show the codes again…, with Done.
func (d *phoneDay) closeCodes(np string) {
	d.t.Helper()
	d.click(d.desktop, np, "#600", "Done", named("button", "Done"))
}

// hubSays is how the hub answers a WebSocket the page opens straight to
// the computer called name: "open", or the close's code and reason. The
// hub says why it refuses by closing it as it opens, so one that opens is
// given a few seconds to be closed.
func (d *phoneDay) hubSays(p *webtest.Page, name string) string {
	d.t.Helper()
	var out string
	p.Eval(fmt.Sprintf(`new Promise(r => {
		const ws = new WebSocket("ws://" + location.host + "/to/" + %q);
		const t = setTimeout(() => r("no answer"), 15000);
		ws.onopen = () => { clearTimeout(t); setTimeout(() => { ws.onclose = null; ws.close(); r("open"); }, 3000); };
		ws.onclose = e => { clearTimeout(t); r(e.code + " " + e.reason); };
	})`, d.ids[name]), &out)
	return out
}

// Stage use: What it can use… on the desktop takes the desktop away from
// pixel. The page can't reach it any more, also when Chrome asks the hub
// for it straight.
func (d *phoneDay) use() {
	d.t.Helper()
	p := d.page
	if got := d.hubSays(p, pgDesktop); got != "open" {
		d.t.Fatalf("step %d: before, the hub answers a WebSocket to the desktop with %q", d.n, got)
	}
	k := d.desktop
	np := d.phoneMenu(pgPhone, "What it can use…")
	d.vaultIfAsked(k)
	d.click(k, np, "#601", "Only these", named("radio button", "Only these"))
	for name, on := range map[string]bool{pgDesktop: false, pgBox: true} {
		box := func(n node) bool { return n.shown() && n.Role == "checkbox" && strings.HasPrefix(n.Name, name) }
		if d.needs(k, np, "#601", name+"'s tick", box).Checked != on {
			k.click(np, name+"'s tick", box)
		}
		k.find(np, name+" ticked as it should be", checked(name, on))
	}
	d.deskFrames(k, np, "use", 4)
	d.shoot("what-it-can-use")
	d.click(k, np, "#601", "Save", func(n node) bool { return named("button", "Save")(n) && !n.Disabled })
	d.frames("taken-away", 10)
	says := d.awaitPageOf(p, "the desktop gone from the page, or refused", 2*time.Minute, func(s string) bool {
		var open bool
		_ = p.TryEval(fmt.Sprintf(`kakelPhone.view().computers.some(c => c.id === %q && c.open)`, d.ids[pgDesktop]), &open)
		return !open
	})
	d.t.Logf("stage %d: with the desktop taken away, the page says:\n%s", d.n, says)
	d.phoneShot("taken-away")
	// The desktop refuses at once; the hub as the new roster reaches it,
	// by the box's sync, a moment later.
	start := time.Now()
	got := d.hubSays(p, pgDesktop)
	for !strings.HasPrefix(got, "4000 ") && time.Since(start) < time.Minute {
		time.Sleep(2 * time.Second)
		got = d.hubSays(p, pgDesktop)
	}
	if !strings.HasPrefix(got, "4000 ") {
		d.t.Fatalf("step %d: a minute on, the hub answers a WebSocket straight to the desktop with %q", d.n, got)
	}
	d.t.Logf("stage %d: %s after the page, the hub answers a WebSocket straight to the desktop with %q", d.n, time.Since(start).Round(time.Second), got)
	if got := d.hubSays(p, pgBox); got != "open" {
		d.t.Fatalf("step %d: the hub answers a WebSocket to the box with %q", d.n, got)
	}
}

// Stage remove: pixel is removed in the desktop's window, with the box's
// terminal open on the phone. It closes, the page can't come back, and
// neither the WireGuard key nor the browser's key gets in anywhere.
func (d *phoneDay) remove() {
	d.t.Helper()
	p := d.page
	if d.boxTerm == "" {
		// Run without the stage terminal: one opened here.
		d.tapAfter(p, pgBox, "New terminal")
	} else {
		d.tapAfter(p, pgBox, d.boxTerm)
	}
	d.termOpen(p)
	k := d.desktop
	np := d.phoneMenu(pgPhone, "Remove from network…")
	remove := func(n node) bool { return n.shown() && named("button", "Remove")(n) }
	// The question's own window: Settings has a Remove of each hub's too.
	asks := func(n node) bool { return n.shown() && strings.Contains(n.Name, "Its key stops working on the hub") }
	d.vaultIfAsked(k, func() bool { _, ok := k.anyShows(asks, 0); return ok })
	ask, ok := k.anyShows(asks, 30*time.Second)
	if !ok {
		d.t.Fatalf("step %d: Remove from network… asks no question", d.n)
	}
	d.shoot("remove-asks")
	clicked := time.Now()
	k.click(ask, "Remove", remove)
	d.frames("removed", 10)
	d.awaitJS(p, "the terminal closed", `kakelPhone.view().term.working !== true`, 30*time.Second)
	d.t.Logf("stage %d: the terminal closed %v after Remove", d.n, time.Since(clicked).Round(100*time.Millisecond))
	d.phoneShot("removed")
	step := time.Now()
	took := func(what string) {
		d.t.Logf("stage %d: %s took %v", d.n, what, time.Since(step).Round(100*time.Millisecond))
		step = time.Now()
	}
	d.awaitNet(k, "#600", "pixel's row gone", longest, func() string {
		if k.shows(np, named("button", "More for "+pgPhone), 0) {
			return "it is still there"
		}
		return ""
	})
	took("pixel's row going")
	// The page can't come back: loaded again, nothing answers.
	// Asked by the page itself: its load through a dead tunnel never ends,
	// and Page.reload would wait for it.
	_ = p.TryEval(`setTimeout(() => location.reload(), 10); true`, new(bool))
	time.Sleep(20 * time.Second)
	var loaded bool
	_ = p.TryEval(`typeof kakelPhone !== "undefined" && kakelPhone.view().computers.some(c => c.open)`, &loaded)
	if loaded {
		d.t.Fatalf("step %d: removed, the page comes back with a computer open:\n%s", d.n, pageSays(p))
	}
	took("the page loaded again")
	d.phoneShot("reloaded")
	took("its picture")
	// The tunnel's key: the hub takes no handshake from it.
	before, _ := d.tun.Handshake()
	d.net.must("the tunnel again", d.tun.Freeze())
	d.net.must("the tunnel again", d.net.in(d.phone, d.tun.Thaw))
	// Something sent through it, from the phone, for a handshake.
	_ = d.net.in(d.phone, func() error {
		if c, err := net.DialTimeout("tcp", net.JoinHostPort(d.tun.Config.AllowedIPs[len(d.tun.Config.AllowedIPs)-1].Addr().String(), "80"), 2*time.Second); err == nil {
			_ = c.Close()
		}
		return nil
	})
	time.Sleep(15 * time.Second)
	took("the tunnel tried again")
	if after, _ := d.tun.Handshake(); after.After(before) {
		d.t.Fatalf("step %d: removed, the phone's WireGuard key has a handshake with the hub at %v", d.n, after)
	}
	d.oldPage = p
}

// Stage older: kakel as it was before kakel's page on the phone, on the
// desktop, adds the phone pixel2: it has no kakel. Back on today's kakel,
// What it can use… gives it the computers, and the phone gets the page by
// scanning once. The browser, which kept pixel's key, isn't let in by it
// before it pairs anew.
func (d *phoneDay) older() {
	d.t.Helper()
	exe := os.Getenv("KAKEL_E2E_OLDER")
	if exe == "" {
		d.t.Fatalf("step %d: no kakel %s to add a phone with: git couldn't reach its tag (fetch it: git fetch origin tag %s)", d.n, olderTag, olderTag)
	}
	d.desktop.stop()
	d.desktop = d.w.startFrom(exe, "the desktop's older kakel", d.desktopHome)
	d.dw = d.desktop.front()
	k := d.desktop
	np := d.networkPane(k, d.dw)
	d.click(k, np, "#413", "Add a phone…", named("button", "Add a phone…"))
	d.vaultIfAsked(k)
	// It asks first what the phone opens, where no computer shares a
	// program yet: nothing, and Next.
	programs := func(n node) bool { return n.shown() && n.Role == "status" && strings.HasSuffix(n.Name, ": Programs") }
	nameField := func(n node) bool { return n.shown() && n.Role == "text field" && n.Value == "phone" }
	k.await("the older kakel's Add a phone", func() string {
		if k.shows(np, programs, 0) || k.shows(np, nameField, 0) {
			return ""
		}
		return "neither its programs nor the phone's name show"
	})
	if k.shows(np, programs, 0) {
		d.click(k, np, "#413", "Next", func(n node) bool { return named("button", "Next")(n) && !n.Disabled })
	}
	d.needs(k, np, "#413", "the phone's name", nameField)
	k.typeIn(np, pgPhone+"2")
	d.click(k, np, "#413", "Show the code", func(n node) bool {
		return n.shown() && n.Role == "button" && n.Name == "Show the code" && !n.Disabled
	})
	d.vaultIfAsked(k, func() bool { return k.state().Network.Code != "" })
	conf := d.codeShown(k, func(code string) bool { _, err := wgphone.Parse(code); return err == nil })
	d.tunOff()
	d.conf = conf
	d.phoneOn()
	d.shoot("older-adds")
	d.click(k, np, "#413", "Done", named("button", "Done"))
	d.desktop.stop()
	d.desktop = d.w.start("the desktop's kakel, today's again", d.desktopHome)
	d.dw = d.desktop.front()
	k = d.desktop
	np = d.phoneMenu(pgPhone+"2", "What it can use…")
	d.vaultIfAsked(k)
	d.click(k, np, "#601", "All my computers", named("radio button", "All my computers"))
	d.shoot("older-use")
	d.click(k, np, "#601", "Save", func(n node) bool { return named("button", "Save")(n) && !n.Disabled })
	// Started again, kakel has its secrets locked, and Save needs them.
	d.vaultIfAsked(k, func() bool { return k.state().Network.Code != "" })
	// It shows the codes again: the phone scans what it is shown once.
	d.walkCodesScanning(np)
	link := d.codeShown(k, func(code string) bool { return pairLink(code) })
	if d.oldPage != nil {
		d.oldPage.Close()
	} else {
		// Run without the stage remove: pixel is still in, and its page
		// is closed as the code is scanned.
		d.page.Close()
	}
	// Before it is scanned: the browser holds the key it had as pixel's,
	// and it gets in nowhere as pixel2's.
	bare, _, _ := strings.Cut(link, "#")
	d.page = d.open(bare)
	d.awaitPage(d.page, "the browser not let in", "This browser isn't paired", 2*time.Minute)
	d.phoneShot("old-key")
	d.page.Close()
	d.page = d.open(link)
	p := d.page
	d.awaitPage(p, "a PIN to choose", "Choose a PIN", 2*time.Minute)
	d.pin = "135792"
	d.tapPIN(p, d.pin)
	d.awaitPage(p, "the PIN again", "again", time.Minute)
	d.tapPIN(p, d.pin)
	d.awaitPageOf(p, "both computers", time.Minute, func(s string) bool {
		return strings.Contains(s, pgDesktop) && strings.Contains(s, pgBox) && !strings.Contains(s, "PIN for")
	})
	d.awaitJS(p, "both open", `kakelPhone.view().computers.every(c => c.open)`, time.Minute)
	d.phoneShot("older-in")
	d.closeCodes(np)
}

// walkCodesScanning goes through the codes What it can use… shows: a
// WireGuard code is scanned, as the phone has to, and the page goes on.
func (d *phoneDay) walkCodesScanning(np string) {
	d.t.Helper()
	k := d.desktop
	scanned := map[string]bool{}
	for end := time.Now().Add(longest); time.Now().Before(end); time.Sleep(300 * time.Millisecond) {
		code := k.state().Network.Code
		if pairLink(code) {
			return
		}
		c, err := wgphone.Parse(code)
		if err == nil && !scanned[code] {
			// Scanned as it shows. A code is a tunnel of its own in the
			// WireGuard app: the one for away, by the hub's name, and the
			// one for at home, by its address on the LAN, each a step.
			scanned[code] = true
			d.t.Logf("stage %d: What it can use… shows a WireGuard code: address %v, endpoint %s, allowed %v; the phone scans it", d.n, c.Address, c.Endpoint, c.AllowedIPs)
			host, _, _ := strings.Cut(c.Endpoint, ":")
			if _, err := netip.ParseAddr(host); err == nil {
				// The tunnel at home: the phone is out, on mobile data,
				// and keeps the one for away on.
				d.t.Logf("stage %d: that is the tunnel for at home; out, the phone keeps the one for away on", d.n)
			} else if code != d.conf {
				d.tunOff()
				d.conf = code
				d.phoneOn()
			}
		}
		if k.shows(np, func(n node) bool { return named("button", "Next")(n) && !n.Disabled }, 0) {
			d.next(k, np, "#600")
		}
	}
	nodes, _ := k.read(np)
	d.t.Fatalf("step %d: What it can use… never shows the browser's code; it shows:\n%s", d.n, said(nodes))
}

// pairLink reports whether code is the browser's code: kakel's page, with
// the pairing secret after its #.
func pairLink(code string) bool {
	return strings.HasPrefix(code, "http://") && strings.Contains(code, "/#")
}

// tunOff turns the phone's tunnel off, as a new one is scanned: its device
// goes as it is closed, which is awaited before another is made.
func (d *phoneDay) tunOff() {
	d.t.Helper()
	d.tun.Close()
	gone := func() error {
		if err := d.net.admin("ip", "link", "show", "wg0").Run(); err == nil {
			return errors.New("wg0 is still there")
		}
		return nil
	}
	for end := time.Now().Add(10 * time.Second); ; time.Sleep(100 * time.Millisecond) {
		err := d.net.in(d.phone, gone)
		if err == nil {
			return
		}
		if time.Now().After(end) {
			d.net.must("the tunnel off", err)
		}
	}
}
