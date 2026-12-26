package app

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/marrasen/gunim/install"

	"github.com/marrasen/kakel/internal/keyseal"
	"github.com/marrasen/kakel/internal/testport"
	"github.com/marrasen/kakel/netmember"
	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/relay"
	"github.com/marrasen/kakel/remote"
	"github.com/marrasen/kakel/secrets"
	"github.com/marrasen/kakel/settings"
)

// stepsApp is a kakel in no network, with no secrets, and the name
// home.example.com leading to 8.8.4.4.
func stepsApp(t *testing.T) *app {
	t.Helper()
	withFakeAwake(t)
	was, look := keyseal.Off, network.LookupHost
	keyseal.Off = true
	network.LookupHost = func(_ context.Context, host string) ([]netip.Addr, error) {
		if host == "home.example.com" {
			return []netip.Addr{netip.MustParseAddr("8.8.4.4")}, nil
		}
		return nil, &net.DNSError{IsNotFound: true}
	}
	t.Cleanup(func() { keyseal.Off, network.LookupHost = was, look })
	a, _ := freshApp(t)
	a.settings = mustSettings(t)
	a.traySet = (&fakeTray{}).tray()
	t.Cleanup(a.hubClose)
	t.Cleanup(func() { _ = a.stopServing() })
	a.showNetwork()
	return a
}

// netEnds has a let go of its files, as a kakel that ended.
func netEnds(a *app) {
	_ = a.stopServing()
	a.hubClose()
	if a.net.stop != nil {
		// Its last step goes on to its end, and may write its files.
		netStops(a)
	}
}

// stepsAgain is a closed and started again, with what it keeps on disk.
func stepsAgain(t *testing.T, a *app) *app {
	t.Helper()
	netEnds(a)
	b, _ := freshApp(t)
	b.networkAt, b.secretsAt, b.settings = a.networkAt, a.secretsAt, a.settings
	b.traySet = (&fakeTray{}).tray()
	t.Cleanup(b.hubClose)
	t.Cleanup(func() { _ = b.stopServing() })
	b.loadNetwork()
	b.showNetwork()
	return b
}

// stepDraft changes the draft shown, as typing and clicking does.
func stepDraft(a *app, change func(d *NetDraft)) NetDraft {
	d := a.st.Network.Steps.Draft
	change(&d)
	return d
}

func next(a *app, change func(d *NetDraft)) {
	a.handle(NetworkStepsGo{Draft: stepDraft(a, change)})
}

func same(*NetDraft) {}

func wantStep(t *testing.T, a *app, at string) {
	t.Helper()
	s := a.st.Network.Steps
	if s == nil {
		t.Fatalf("the steps are closed, not at %s: %q", at, a.st.Network.Problem)
	}
	if s.At != at {
		t.Fatalf("the steps are at %s, not %s: %q", s.At, at, a.st.Network.Problem)
	}
}

func stepNames(s *NetSteps) string {
	var out []string
	for _, p := range s.Steps {
		out = append(out, p.Label)
	}
	return strings.Join(out, " ")
}

// toShare goes through the steps to Share, with the hub here and its router's
// port forwarded.
func toShare(t *testing.T, a *app) {
	t.Helper()
	a.handle(NetworkStepsOpen{})
	next(a, same)
	next(a, same)
	wantStep(t, a, StepRouter)
	next(a, func(d *NetDraft) { d.WAN = "8.8.4.4" })
	wantStep(t, a, StepAddress)
	next(a, func(d *NetDraft) { d.Host = "home.example.com" })
	wantStep(t, a, StepPassphrase)
	next(a, same)
	wantStep(t, a, StepShare)
}

// madeBySteps makes the network from Share, up to its recovery sheet.
func madeBySteps(t *testing.T, a *app) {
	t.Helper()
	a.handle(NetworkStepsCreate{Draft: a.st.Network.Steps.Draft, Passphrase: "four small boats"})
	waitFor(t, a, "the sheet", func() bool { return a.st.Network.Sheet != nil })
	wantStep(t, a, StepRecovery)
}

// The whole way: each step in its place, nothing made before Create, no question
// asked, the sheet, and then what is next. This computer can be used by the
// others, and nothing is left of the steps.
func TestTheStepsMakeANetwork(t *testing.T) {
	a := stepsApp(t)
	toShare(t, a)
	if got := stepNames(a.st.Network.Steps); got != "Name Hub Router Address Passphrase Share Recovery" {
		t.Errorf("the steps are %s", got)
	}
	dir, _ := a.hubDir()
	if _, err := os.Stat(dir); err == nil || a.net.m != nil || a.hub.srv != nil {
		t.Error("something is made before Create")
	}
	port := a.st.Network.Steps.Port
	madeBySteps(t, a)
	if len(a.st.Asks) != 0 {
		t.Errorf("it asks %+v", a.st.Asks[0])
	}
	// The key made to lock the secrets is nothing to do: the Window Log
	// has it, and no notice shows its path.
	for _, title := range []string{"SSH key created for your secrets", "Secrets created"} {
		if _, ok := lastNotice(a, title); ok {
			t.Errorf("Create shows the notice %q", title)
		}
	}
	// There is no way back from here.
	a.handle(NetworkStepsGo{Draft: NetDraft{Name: "Other"}, Back: true})
	a.handle(NetworkStepsClose{})
	wantStep(t, a, StepRecovery)
	waitFor(t, a, "the others to be let in", func() bool { return a.serving.server != nil })
	a.handle(NetworkCodeSaved{})
	waitFor(t, a, "the last page", func() bool { s := a.st.Network.Steps; return s != nil && s.At == StepReady })
	rl := roster0(t, a).Relays[0]
	if !slices.Equal(rl.Hub.Hosts, []string{"home.example.com"}) || rl.Hub.Port != port || a.hub.port != port {
		t.Errorf("the hub is at %v, port %d, and the steps said %d", rl.Hub.Hosts, rl.Hub.Port, port)
	}
	if k := a.hubKept(); k.WAN != "8.8.4.4" || k.Asleep {
		t.Errorf("kept of the hub: %+v", k)
	}
	a.handle(NetworkStepsClose{})
	if a.st.Network.Steps != nil {
		t.Error("Close leaves the last page")
	}
	if at, _ := a.stepsPath(); fileThere(at) {
		t.Error("the steps are kept after they are done")
	}
}

func roster0(t *testing.T, a *app) *network.Roster {
	t.Helper()
	r, err := a.net.m.Roster()
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func fileThere(at string) bool {
	_, err := os.Stat(at)
	return err == nil
}

// Back keeps what was typed, at every step, and so does closing kakel there. A
// passphrase is typed again.
func TestBackAndARestartKeepWhatWasTyped(t *testing.T) {
	a := stepsApp(t)
	toShare(t, a)
	typed := func(d *NetDraft) { d.Name, d.Awake = "Cabin", false }
	a.handle(NetworkStepsNote{Draft: stepDraft(a, typed)})
	want := a.st.Network.Steps.Draft
	if want.Name != "Cabin" {
		t.Fatal("what is typed isn't taken")
	}
	for _, at := range []string{StepShare, StepPassphrase, StepAddress, StepRouter, StepHub, StepName} {
		wantStep(t, a, at)
		b := stepsAgain(t, a)
		if n := b.st.Network; n.Steps != nil || n.StepsWait != "Cabin" {
			t.Fatalf("at %s, started again the page says %+v, %q", at, n.Steps, n.StepsWait)
		}
		b.handle(NetworkStepsOpen{})
		there := at
		if at == StepShare {
			there = StepPassphrase
		}
		wantStep(t, b, there)
		if got := b.st.Network.Steps.Draft; !sameDraft(got, want) {
			t.Errorf("at %s, started again: %+v, want %+v", at, got, want)
		}
		if b.st.Network.Steps.Port != a.st.Network.Steps.Port {
			t.Errorf("at %s, started again the port is another", at)
		}
		a.handle(NetworkStepsGo{Draft: a.st.Network.Steps.Draft, Back: true})
		if got := a.st.Network.Steps.Draft; !sameDraft(got, want) {
			t.Errorf("back from %s: %+v, want %+v", at, got, want)
		}
	}
	wantStep(t, a, StepName)
	// Cancel forgets it, on disk too.
	a.handle(NetworkStepsClose{})
	if at, _ := a.stepsPath(); a.st.Network.Steps != nil || a.st.Network.StepsWait != "" || fileThere(at) {
		t.Error("Cancel leaves something of the steps")
	}
	a.handle(NetworkStepsOpen{})
	if got := a.st.Network.Steps.Draft; got.Name != "Home" || got.WAN != "" {
		t.Errorf("after Cancel the steps start with %+v", got)
	}
}

func sameDraft(a, b NetDraft) bool {
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return string(x) == string(y)
}

// Each step says what is missing, and stays.
func TestAStepWithSomethingMissingStays(t *testing.T) {
	a := stepsApp(t)
	a.handle(NetworkStepsOpen{})
	stays := func(at, says string, change func(d *NetDraft)) {
		t.Helper()
		next(a, change)
		wantStep(t, a, at)
		if n := a.st.Network; !strings.Contains(n.Problem, says) || n.Form != "create" {
			t.Errorf("at %s it says %q", at, n.Problem)
		}
	}
	stays(StepName, "name", func(d *NetDraft) { d.Name = " " })
	next(a, func(d *NetDraft) { d.Name = "Home" })
	stays(StepHub, "aste the line", func(d *NetDraft) { d.Hub = HubElse })
	stays(StepHub, "kakelhub1", func(d *NetDraft) { d.Line = "hello" })
	next(a, func(d *NetDraft) { d.Hub = HubThis })
	stays(StepRouter, "address your router shows", same)
	stays(StepRouter, "address your router shows", func(d *NetDraft) { d.WAN = "home.example.com" })
	next(a, func(d *NetDraft) { d.WAN = "100.72.14.9" })
	stays(StepAddress, "name on the internet", same)
	stays(StepAddress, "home.example.com", func(d *NetDraft) { d.Host = "nas" })
	// A name that leads nowhere is gone on with.
	next(a, func(d *NetDraft) { d.Host = "hoem.example.com" })
	wantStep(t, a, StepPassphrase)
}

// The name is looked up as it is typed, and said to lead where the router is.
func TestTheNameIsLookedUpInTheSteps(t *testing.T) {
	a := stepsApp(t)
	a.handle(NetworkStepsOpen{})
	next(a, same)
	next(a, same)
	next(a, func(d *NetDraft) { d.WAN = "8.8.4.4" })
	for host, tone := range map[string]string{"home.example.com": "good", "hoem.example.com": "bad", "nas": "bad"} {
		a.handle(NetworkStepsNote{Draft: stepDraft(a, func(d *NetDraft) { d.Host = host })})
		waitFor(t, a, host+" looked up", func() bool {
			s := a.st.Network.Steps
			return s.NameOf == host && s.Name.Tone == tone
		})
	}
}

// Skipping the router makes a network for home. Choices made after that don't
// undo it, the Network page offers to do it later, and that opens the router's
// steps alone and gives the hub its name.
func TestTheRouterCanWait(t *testing.T) {
	a := stepsApp(t)
	a.handle(NetworkStepsOpen{})
	next(a, same)
	next(a, same)
	a.handle(NetworkStepsGo{Draft: a.st.Network.Steps.Draft, Skip: true})
	wantStep(t, a, StepPassphrase)
	// What the page holds doesn't know of Skip.
	a.handle(NetworkStepsNote{Draft: stepDraft(a, func(d *NetDraft) { d.Skipped = false })})
	a.handle(NetworkStepsGo{Draft: a.st.Network.Steps.Draft, Back: true})
	wantStep(t, a, StepRouter)
	a.handle(NetworkStepsGo{Draft: a.st.Network.Steps.Draft, Skip: true})
	next(a, func(d *NetDraft) { d.Skipped = false })
	wantStep(t, a, StepShare)
	madeBySteps(t, a)
	a.handle(NetworkCodeSaved{})
	waitFor(t, a, "the last page", func() bool { s := a.st.Network.Steps; return s != nil && s.At == StepReady })
	if h := a.st.Network.Hub; h == nil || h.Named || !h.Runs {
		t.Fatalf("the hub: %+v", h)
	}
	waitFor(t, a, "nothing going on", func() bool { return a.net.busy == "" })
	a.handle(NetworkStepsOpen{Away: true})
	wantStep(t, a, StepRouter)
	if s := a.st.Network.Steps; !s.Away || stepNames(s) != "Router Address" {
		t.Fatalf("Set up away from home: %+v", s)
	}
	next(a, func(d *NetDraft) { d.WAN = "8.8.4.4" })
	wantStep(t, a, StepAddress)
	next(a, func(d *NetDraft) { d.Host = "home.example.com" })
	waitFor(t, a, "the name written", func() bool { return a.st.Network.Steps == nil })
	if hosts := roster0(t, a).Relays[0].Hub.Hosts; !slices.Equal(hosts, []string{"home.example.com"}) || a.hubKept().WAN != "8.8.4.4" {
		t.Errorf("the hub's names: %v", hosts)
	}
	// Once more, for another name: it goes first.
	a.handle(NetworkStepsOpen{Away: true})
	if d := a.st.Network.Steps.Draft; d.Host != "home.example.com" || d.WAN != "8.8.4.4" {
		t.Errorf("again, the steps start with %+v", d)
	}
	next(a, same)
	next(a, func(d *NetDraft) { d.NoName = true })
	waitFor(t, a, "the address written", func() bool { return a.st.Network.Steps == nil })
	if hosts := roster0(t, a).Relays[0].Hub.Hosts; hosts[0] != "8.8.4.4" {
		t.Errorf("the hub's names: %v", hosts)
	}
}

// Later leaves the router's steps out, and the hub here keeps nothing awake.
func TestTheHubCanWait(t *testing.T) {
	a := stepsApp(t)
	a.handle(NetworkStepsOpen{})
	next(a, same)
	next(a, func(d *NetDraft) { d.Hub = HubLater })
	wantStep(t, a, StepPassphrase)
	if got := stepNames(a.st.Network.Steps); got != "Name Hub Passphrase Share Recovery" {
		t.Errorf("the steps are %s", got)
	}
	next(a, same)
	madeBySteps(t, a)
	if h := a.st.Network.Hub; h == nil || h.Named || h.Awake {
		t.Errorf("the hub: %+v", h)
	}
}

// Another program on the port stops Create, before anything is made. Another
// port may be used, and the router's step shows it.
func TestThePortIsTakenInTheSteps(t *testing.T) {
	a := stepsApp(t)
	toShare(t, a)
	port := a.st.Network.Steps.Port
	c, err := net.ListenPacket("udp", ":"+strconv.Itoa(port))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	a.handle(NetworkStepsCreate{Draft: a.st.Network.Steps.Draft, Passphrase: "four small boats"})
	wantStep(t, a, StepShare)
	if n := a.st.Network; !n.Steps.PortTaken || !strings.Contains(n.Problem, strconv.Itoa(port)) || n.Busy != "" {
		t.Fatalf("the port taken: %+v %q", n.Steps, n.Problem)
	}
	if v, err := a.vault(); err != nil || v.Exists() {
		t.Error("secrets are made for a network that isn't")
	}
	a.handle(NetworkStepsPort{})
	wantStep(t, a, StepRouter)
	if got := a.st.Network.Steps.Port; got == port || got == 0 {
		t.Fatalf("the other port is %d", got)
	}
	next(a, same)
	next(a, same)
	next(a, same)
	madeBySteps(t, a)
	if a.hub.port == port {
		t.Error("the hub runs on the port taken")
	}
}

// A passphrase not handed over, as after a restart, is asked for again, and
// nothing is made.
func TestThePassphraseIsAskedAgain(t *testing.T) {
	a := stepsApp(t)
	toShare(t, a)
	a.handle(NetworkStepsCreate{Draft: a.st.Network.Steps.Draft})
	wantStep(t, a, StepPassphrase)
	if a.net.m != nil || a.hub.srv != nil || !strings.Contains(a.st.Network.Problem, "passphrase again") {
		t.Errorf("with no passphrase: %q", a.st.Network.Problem)
	}
}

// With secrets already there, their passphrase is no step. Left locked, nothing
// is made, and Create tries again.
func TestWithSecretsThereIsNoPassphraseStep(t *testing.T) {
	a := stepsApp(t)
	a.handle(ShowSecrets{})
	answerNewKey(t, a, "a pass")
	waitFor(t, a, "the secrets", func() bool { v, err := a.vault(); return err == nil && v.Exists() })
	a.handle(NetworkStepsOpen{})
	if got := stepNames(a.st.Network.Steps); strings.Contains(got, "Passphrase") {
		t.Errorf("the steps are %s", got)
	}
	// Started again, no key is unlocked.
	a = stepsAgain(t, a)
	a.handle(NetworkStepsOpen{})
	next(a, same)
	next(a, func(d *NetDraft) { d.Hub = HubLater })
	a.handle(NetworkStepsCreate{Draft: a.st.Network.Steps.Draft})
	waitFor(t, a, "the question", func() bool { return len(a.st.Asks) > 0 })
	a.handle(AskAnswered{ID: a.st.Asks[0].ID})
	waitFor(t, a, "Create given up", func() bool { return a.st.Network.Problem != "" })
	wantStep(t, a, StepShare)
	if n := a.st.Network; !strings.Contains(n.Problem, "stayed locked") || n.Busy != "" || a.net.m != nil || a.hub.srv != nil {
		t.Errorf("left locked: %q, busy %q", n.Problem, n.Busy)
	}
}

// Closed before the sheet was on paper, kakel shows it again as it starts, and
// the steps go on from there.
func TestTheSheetNotSeenComesBack(t *testing.T) {
	a := stepsApp(t)
	toShare(t, a)
	madeBySteps(t, a)
	code := a.net.code
	waitFor(t, a, "what is left done", func() bool { return a.serving.server != nil && !a.steps.Use })
	b := stepsAgain(t, a)
	waitFor(t, b, "the sheet again", func() bool { return b.st.Network.Sheet != nil })
	wantStep(t, b, StepRecovery)
	if b.net.code != code || len(b.st.Asks) != 0 {
		t.Errorf("the sheet shown again has another code, or something is asked: %+v", b.st.Asks)
	}
	b.handle(NetworkCodeSaved{})
	waitFor(t, b, "the last page", func() bool { s := b.st.Network.Steps; return s != nil && s.At == StepReady })
	c := stepsAgain(t, b)
	for range 30 {
		waitFor(t, c, "a moment", func() bool { return true })
	}
	if c.st.Network.Sheet != nil {
		t.Error("on paper, the sheet comes back all the same")
	}
}

// Closed as the network was made, before the steps noted it, what is left to do
// is done at the next start.
func TestClosedAsTheNetworkWasMade(t *testing.T) {
	a := stepsApp(t)
	toShare(t, a)
	at, err := a.stepsPath()
	if err != nil {
		t.Fatal(err)
	}
	madeBySteps(t, a)
	k := stepsKept{At: StepShare, Draft: a.steps.Draft, Port: a.hub.port, Creating: true, Use: true}
	b, err := json.Marshal(k)
	if err != nil {
		t.Fatal(err)
	}
	_ = a.stopServing()
	a.hubClose()
	if err := os.WriteFile(at, b, 0o600); err != nil {
		t.Fatal(err)
	}
	c := stepsAgain(t, a)
	waitFor(t, c, "the others to be let in, and the sheet", func() bool {
		return c.serving.server != nil && c.st.Network.Sheet != nil
	})
	wantStep(t, c, StepRecovery)
}

// Closed before there was a network, with a hub's folder that already took it,
// Create makes another, and the old folder is set aside, not removed.
func TestAHubLeftBehindIsSetAside(t *testing.T) {
	a := stepsApp(t)
	toShare(t, a)
	madeBySteps(t, a)
	a.handle(NetworkCodeSaved{})
	waitFor(t, a, "the last page", func() bool { s := a.st.Network.Steps; return s != nil && s.At == StepReady })
	port := a.hub.port
	_ = a.stopServing()
	a.hubClose()
	// The hub keeps its folder, and the kakel's own is gone. Its last step may
	// write there still, so it goes once that is over.
	dir := a.net.m.Dir
	a.net.stop()
	waitFor(t, a, "the kakel's own folder to go", func() bool {
		return a.net.mu.Do(t.Context(), func(context.Context) error { return os.RemoveAll(dir) }) == nil && !fileThere(dir)
	})
	b := stepsAgain(t, a)
	if b.net.m != nil {
		t.Fatal("the network is there still")
	}
	b.handle(NetworkStepsOpen{})
	next(b, same)
	next(b, func(d *NetDraft) { d.Hub = HubLater })
	b.handle(NetworkStepsCreate{Draft: b.st.Network.Steps.Draft, Passphrase: "x"})
	waitFor(t, b, "the keys asked for, or the sheet", func() bool {
		if len(b.st.Asks) > 0 {
			q := b.st.Asks[0]
			b.handle(AskAnswered{ID: q.ID, Yes: true, Answers: []string{"four small boats"}})
		}
		return b.st.Network.Sheet != nil || b.st.Network.Problem != ""
	})
	if b.st.Network.Problem != "" || b.hub.port != port {
		t.Errorf("on a hub left behind: %q, port %d, was %d", b.st.Network.Problem, b.hub.port, port)
	}
}

// Sign-in is changed only where kakel is installed, and what the tick says.
func TestTheStepsSetStartingAtSignIn(t *testing.T) {
	a := stepsApp(t)
	was := changeInstalled
	t.Cleanup(func() { changeInstalled = was })
	got := make(chan map[string]bool, 1)
	changeInstalled = func(pick map[string]bool) error { got <- pick; return errors.New("no room") }
	a.st.Update.Installed = true
	toShare(t, a)
	madeBySteps(t, a)
	waitFor(t, a, "the change", func() bool { return len(got) > 0 })
	if pick := <-got; !pick[install.PickAutostart] {
		t.Errorf("changed: %v", pick)
	}
	waitFor(t, a, "it said", func() bool {
		return slices.ContainsFunc(a.st.Notices, func(n Notice) bool { return strings.Contains(n.Title, "when you sign in") })
	})
}

// The machines ticked are shared, once the network is there, and the others
// stay.
func TestTheStepsShareTheMachinesTicked(t *testing.T) {
	a := stepsApp(t)
	book, err := remote.LoadBook(filepath.Join(a.networkAt, "servers.json"))
	must(t, err)
	a.book = book
	for _, name := range []string{"web", "media-server"} {
		must(t, book.Put(remote.Host{Name: name, Address: name + ".example.com", User: "robin"}, ""))
	}
	toShare(t, a)
	ms := a.st.Network.Steps.Machines
	if len(ms) != 2 {
		t.Fatalf("to share: %+v", ms)
	}
	a.handle(NetworkStepsNote{Draft: stepDraft(a, func(d *NetDraft) { d.Unshared = []string{ms[0].ID} })})
	madeBySteps(t, a)
	waitFor(t, a, "the machine shared", func() bool { return len(a.steps.Share) == 0 })
	waitFor(t, a, "it in the network", func() bool { _, ok := sharedNamed(a, ms[1].Name); return ok })
	if _, ok := sharedNamed(a, ms[0].Name); ok {
		t.Errorf("%s, not ticked, is shared", ms[0].Name)
	}
}

// The line a step waits for is closed by what is next: an invite, and a phone.
func TestWhatIsNextClosesTheLastPage(t *testing.T) {
	a := stepsApp(t)
	toShare(t, a)
	madeBySteps(t, a)
	a.handle(NetworkCodeSaved{})
	waitFor(t, a, "the last page", func() bool { s := a.st.Network.Steps; return s != nil && s.At == StepReady })
	waitFor(t, a, "nothing going on", func() bool { return a.net.busy == "" })
	a.handle(NetworkPhoneAdd{})
	if n := a.st.Network; n.Steps != nil || n.PhoneAdd == nil {
		t.Errorf("Add a phone… leaves the last page: %+v", n.Steps)
	}
}

// What only the network's computers may use is on again after a restart, with
// nothing asked. With a port too, kakel still asks.
func TestTheNetworkIsLetInAgainWithoutAsking(t *testing.T) {
	a := stepsApp(t)
	toShare(t, a)
	madeBySteps(t, a)
	waitFor(t, a, "what is left done", func() bool { return a.serving.server != nil && !a.steps.Use })
	if !a.settings.ServeOn() {
		t.Fatal("that it is on isn't kept")
	}
	b := stepsAgain(t, a)
	must(t, b.settings.PutServeOn(true)) // stopServing turned it off; closing kakel doesn't
	b.showServing()                      // as a start does, first
	b.serveAgain()
	if b.serving.server == nil || len(b.st.Asks) != 0 {
		t.Errorf("started again, it is on: %v, and asks %+v", b.serving.server != nil, b.st.Asks)
	}

	must(t, b.stopServing())
	must(t, b.settings.PutServeOn(true))
	must(t, b.settings.EditShare(settings.EverythingID, func(sh *settings.Share) { sh.Where.OnPort = true }))
	b.showServing()
	b.serveAgain()
	waitFor(t, b, "the question", func() bool { return len(b.st.Asks) == 1 })
	if b.serving.server != nil {
		t.Error("with a port, it is on before the answer")
	}
}

// The first computer added to a network made by the steps may connect at once:
// sharing with the others is on since before there were any.
func TestTheFirstOneAddedMayConnect(t *testing.T) {
	a := stepsApp(t)
	toShare(t, a)
	madeBySteps(t, a)
	waitFor(t, a, "the others to be let in", func() bool { return a.serving.server != nil })
	a.handle(NetworkCodeSaved{})
	a.handle(NetworkInvite{Role: string(network.RoleAdmin)})
	waitFor(t, a, "the invite", func() bool { return a.net.invite != nil })
	link := a.net.invite.Link
	b := netApp(t)
	b.handle(NetworkJoin{Invite: link})
	answer(t, b, "No secrets yet", true)
	waitAll(t, "the question whether to add it", func() bool { return asksToLetIn(a) }, a, b)
	a.handle(AskAnswered{ID: letInAsked(a).ID, Yes: true, Answers: []string{b.st.Network.Join.Words}})
	waitAll(t, "it to be in the network", func() bool { return b.st.Network.In && len(a.net.roster.Devices) == 2 }, a, b)
	b.handle(OpenKakel{Device: a.net.info.Device})
	waitAll(t, "its window here", func() bool { return len(a.serving.clients) == 1 }, a, b)
}

// The sheet just put on paper is right, as the Network page says.
func TestTheSheetOnPaperIsRightAtOnce(t *testing.T) {
	a := stepsApp(t)
	toShare(t, a)
	madeBySteps(t, a)
	onPaperNow(t, a)
	waitFor(t, a, "the sheet to be right", func() bool { return a.st.Network.SheetAge.Right })
	if a.st.Network.SheetAge.Old != "" {
		t.Errorf("%+v", a.st.Network.SheetAge)
	}
	b := stepsAgain(t, a)
	waitFor(t, b, "the sheet to be right after a restart", func() bool { return b.st.Network.SheetAge.Right })
}

// Nothing secret is on disk in the clear: neither the passphrase nor, where the
// keys are sealed, the code; and a hub's line typed isn't there either.
func TestNothingSecretIsInTheStepsFile(t *testing.T) {
	a := stepsApp(t)
	toShare(t, a)
	a.handle(NetworkStepsNote{Draft: stepDraft(a, func(d *NetDraft) {
		d.Line, d.Relay, d.Print, d.Claim = "kakelhub1.SECRETLINE", "relay.example.com:7443", "SHA256:SECRETPRINT", "SECRETCLAIM"
	})})
	found := func(words ...string) {
		t.Helper()
		_ = filepath.WalkDir(a.networkAt, func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return nil
			}
			b, _ := os.ReadFile(p)
			for _, w := range words {
				if strings.Contains(string(b), w) {
					t.Errorf("%s holds %s", p, w)
				}
			}
			// Windows keeps no such rights: the file is in the user's own folder.
			if i, err := d.Info(); err == nil && runtime.GOOS != "windows" && i.Mode().Perm()&0o077 != 0 && strings.Contains(p, "steps") {
				t.Errorf("%s can be read by others: %v", p, i.Mode())
			}
			return nil
		})
	}
	found("SECRET")
	madeBySteps(t, a)
	at, _ := a.stepsPath()
	b, err := os.ReadFile(at)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), a.net.code) || strings.Contains(string(b), "four small boats") {
		t.Errorf("the draft holds a secret: %s", b)
	}
	found("four small boats")
}

// Left unticked with Everything off, the others can't use this computer.
func TestUntickedLetsNobodyIn(t *testing.T) {
	a := stepsApp(t)
	toShare(t, a)
	if a.st.Network.Steps.Everything {
		t.Error("the step says that Everything is on")
	}
	a.handle(NetworkStepsNote{Draft: stepDraft(a, func(d *NetDraft) { d.Use = false })})
	madeBySteps(t, a)
	onPaperNow(t, a)
	if a.serving.server != nil || a.net.way != nil {
		t.Error("unticked, the others are let in")
	}
}

// With Everything on already the network's computers can use this one, and the
// step Share says so, also as Everything is turned on or off while it shows.
// What was picked for Everything off is kept beside it.
func TestTheStepShareSaysThatEverythingIsOn(t *testing.T) {
	a := stepsApp(t)
	_, at, err := a.servingAllowed()
	must(t, err)
	must(t, os.MkdirAll(filepath.Dir(at), 0o700))
	must(t, os.WriteFile(at, []byte("ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIJ3rFYbVyjuUu7nAyyzVKTuqFQ8jV5mUZxV5kuWX5u4w phone\n"), 0o600))
	must(t, a.startServing(StartServing{Port: strconv.Itoa(testport.TCP(t))}))
	toShare(t, a)
	if !a.st.Network.Steps.Everything {
		t.Fatal("Everything is on as the steps open, and the step doesn't say so")
	}
	a.handle(NetworkStepsNote{Draft: stepDraft(a, func(d *NetDraft) { d.Use = false })})
	must(t, a.stopServing())
	waitFor(t, a, "the step to say that Everything is off", func() bool { return !a.st.Network.Steps.Everything })
	if a.st.Network.Steps.Draft.Use {
		t.Error("what was picked is lost")
	}
	must(t, a.startServing(StartServing{Port: strconv.Itoa(testport.TCP(t))}))
	waitFor(t, a, "the step to say that Everything is on again", func() bool { return a.st.Network.Steps.Everything })
	madeBySteps(t, a)
	onPaperNow(t, a)
	if a.net.way == nil {
		t.Error("the step says that the others can use this computer, and they can't")
	}
	// The steps turned nothing on, so they have nothing left to do.
	if a.steps.Use {
		t.Error("Everything is still to be turned on")
	}
}

// How a home's name may be typed: the steps go on with every name and address
// there can be, also one that works at home only, which they say; and the network
// gets the name as it is looked up.
func TestHowAHomesNameIsTyped(t *testing.T) {
	const out = "nobody can come in from outside"
	for _, c := range []struct{ host, as, says string }{
		{" home.example.com ", "home.example.com", ""},
		{"home.example.com.", "home.example.com.", ""},
		{"HOME.Example.com", "HOME.Example.com", ""},
		{"[2001:db8::44]", "2001:db8::44", noNameWords},
		{"2001:db8::44", "2001:db8::44", noNameWords},
		{"hemma.bl\u00e5b\u00e4r.example", "hemma.xn--blbr-noae.example", ""},
		// Nobody comes in from outside by these.
		{"192.168.1.5", "192.168.1.5", out}, {"10.0.0.7", "10.0.0.7", out}, {"127.0.0.1", "127.0.0.1", out}, {"0.0.0.0", "0.0.0.0", out},
		{"100.72.14.9", "100.72.14.9", out}, {"[fe80::1]", "fe80::1", out}, {"169.254.3.4", "169.254.3.4", out},
		{"home.local", "home.local", out}, {"nas.lan", "nas.lan", out},
		// These are none.
		{"https://home.example.com/", "", "not a name on the internet"}, {"home.example.com:24873", "", "not a name on the internet"},
		{"[2001:db8::44", "", "not a name on the internet"}, {"[home.example.com]", "", "not a name on the internet"},
		{"xn--hemma-.example", "", "not a name on the internet"}, {"nas", "", "has a dot in it"},
	} {
		a := stepsApp(t)
		var asked []string
		network.LookupHost = func(_ context.Context, host string) ([]netip.Addr, error) {
			asked = append(asked, host)
			return []netip.Addr{netip.MustParseAddr("8.8.4.4")}, nil
		}
		a.handle(NetworkStepsOpen{})
		next(a, same)
		next(a, same)
		next(a, func(d *NetDraft) { d.WAN = "10.20.0.7" })
		a.handle(NetworkStepsNote{Draft: stepDraft(a, func(d *NetDraft) { d.Host = c.host })})
		waitFor(t, a, "the name to be judged", func() bool {
			s := a.st.Network.Steps
			return s.Name.Text != "" && !strings.HasPrefix(s.Name.Text, "Looking up")
		})
		s := a.st.Network.Steps
		if !strings.Contains(s.Name.Text, c.says) || s.NameOf != strings.TrimSpace(c.host) {
			t.Errorf("%q: the line says %q of %q", c.host, s.Name.Text, s.NameOf)
		}
		if plain := c.says == ""; plain != (len(asked) == 1) || plain && asked[0] != c.as {
			t.Errorf("%q: %q is looked up", c.host, asked)
		}
		next(a, same)
		if goes := a.st.Network.Steps.At != StepAddress; goes != (c.as != "") {
			t.Errorf("%q: goes on %v; the problem is %q", c.host, goes, a.st.Network.Problem)
		}
		if got := a.steps.Draft.PublicHost(); c.as != "" && got != c.as {
			t.Errorf("%q is %q for the others, want %q", c.host, got, c.as)
		}
	}
	if got := homeShown("hemma.xn--blbr-noae.example"); got != "hemma.bl\u00e5b\u00e4r.example" {
		t.Errorf("it is shown as %q", got)
	}
}

// adminKeys counts the networks' admin keys in a's secrets.
func adminKeys(t *testing.T, a *app) (ids []string) {
	t.Helper()
	v, err := a.vault()
	must(t, err)
	items, err := v.Items()
	must(t, err)
	for _, it := range items {
		if it.Kind == secrets.NetworkAdminKey {
			ids = append(ids, it.ID)
		}
	}
	return ids
}

// cutShort makes a's network, and then gives the kakel killed in the middle of
// it: the hub took the network, and this kakel kept nothing of it but the steps'
// file as it was then.
func cutShort(t *testing.T, a *app) *app {
	t.Helper()
	at, err := a.stepsPath()
	must(t, err)
	a.handle(NetworkStepsCreate{Draft: a.st.Network.Steps.Draft, Passphrase: "four small boats"})
	var mid []byte
	waitFor(t, a, "the sheet", func() bool {
		if b, err := os.ReadFile(at); err == nil && strings.Contains(string(b), `"creating":true`) {
			mid = b
		}
		return a.st.Network.Sheet != nil
	})
	dir := a.net.m.Dir
	_ = a.stopServing()
	a.net.stop()
	waitFor(t, a, "the kakel's own folder to go", func() bool {
		return a.net.mu.Do(t.Context(), func(context.Context) error { return os.RemoveAll(dir) }) == nil && !fileThere(dir)
	})
	must(t, os.WriteFile(at, mid, 0o600))
	b := stepsAgain(t, a)
	if b.net.m != nil {
		t.Fatal("a network is found")
	}
	return b
}

// createAgain makes the network from the step Share, opening the secrets.
func createAgain(t *testing.T, a *app) {
	t.Helper()
	wantStep(t, a, StepShare)
	a.handle(NetworkStepsCreate{Draft: a.st.Network.Steps.Draft})
	waitFor(t, a, "the sheet", func() bool {
		if len(a.st.Asks) > 0 {
			a.handle(AskAnswered{ID: a.st.Asks[0].ID, Yes: true, Answers: []string{"four small boats"}})
		}
		return a.st.Network.Sheet != nil
	})
}

// Killed in the middle of Create, the next Create takes the admin key that the
// first one left, also after Cancel and another restart: there is one key for one
// network, and it is the one the network was made with.
func TestKilledInTheMiddleTheKeyIsUsedAgain(t *testing.T) {
	for _, cancel := range []bool{false, true} {
		a := stepsApp(t)
		toShare(t, a)
		b := cutShort(t, a)
		b.handle(NetworkStepsOpen{})
		if cancel {
			b.handle(NetworkStepsClose{})
			b = stepsAgain(t, b)
			b.handle(NetworkStepsOpen{})
			wantStep(t, b, StepName)
			for range 2 {
				next(b, same)
			}
			next(b, func(d *NetDraft) { d.WAN = "8.8.4.4" })
			next(b, func(d *NetDraft) { d.Host = "home.example.com" })
		}
		createAgain(t, b)
		if ids := adminKeys(t, b); len(ids) != 1 || ids[0] != b.net.m.Info.AdminItem {
			t.Errorf("cancelled %v: the admin keys in the secrets are %q, and the network's is %q", cancel, ids, b.net.m.Info.AdminItem)
		}
		if b.steps.AdminItem != "" {
			t.Error("the key is kept for yet another network")
		}
	}
}

// A key that a network may know stays when the next Create fails, and one made in
// a Create that failed goes.
func TestOnlyAKeyNoNetworkKnowsIsRemoved(t *testing.T) {
	a := stepsApp(t)
	toShare(t, a)
	b := cutShort(t, a)
	b.handle(NetworkStepsOpen{})
	// The folder for the network can't be made, so Create fails after the key.
	root, err := b.networkRoot()
	must(t, err)
	id := b.steps.AdminItem
	if id == "" {
		t.Fatal("the steps don't know the key")
	}
	fails := func(b *app) {
		t.Helper()
		b.handle(NetworkStepsCreate{Draft: b.st.Network.Steps.Draft})
		waitFor(t, b, "Create to fail", func() bool {
			if len(b.st.Asks) > 0 {
				b.handle(AskAnswered{ID: b.st.Asks[0].ID, Yes: true, Answers: []string{"four small boats"}})
			}
			return b.st.Network.Problem != "" && b.st.Network.Busy == ""
		})
	}
	undo := noNewFolders(t, root)
	fails(b)
	if ids := adminKeys(t, b); !slices.Equal(ids, []string{id}) || b.steps.AdminItem != id {
		t.Errorf("the keys are %q, want the first, %s, which a network may know", ids, id)
	}
	// With none kept, one is made, and goes.
	b.steps.AdminItem = ""
	fails(b)
	if ids := adminKeys(t, b); !slices.Equal(ids, []string{id}) || b.steps.AdminItem != "" {
		t.Errorf("the keys are %q: the one made for nothing is left", ids)
	}
	undo()
}

// The port taken after the steps looked and before the hub starts: the steps offer
// another port there too.
func TestThePortIsTakenAsTheHubStarts(t *testing.T) {
	was := udpFree
	udpFree = func(int) bool { return true }
	t.Cleanup(func() { udpFree = was })
	a := stepsApp(t)
	toShare(t, a)
	port := a.st.Network.Steps.Port
	c, err := net.ListenPacket("udp", ":"+strconv.Itoa(port))
	must(t, err)
	defer func() { _ = c.Close() }()
	a.handle(NetworkStepsCreate{Draft: a.st.Network.Steps.Draft, Passphrase: "four small boats"})
	waitFor(t, a, "the problem", func() bool { return a.st.Network.Problem != "" })
	if n := a.st.Network; !n.Steps.PortTaken || !strings.Contains(n.Problem, "or use another port") {
		t.Fatalf("the port taken: %v %q", n.Steps.PortTaken, n.Problem)
	}
	a.handle(NetworkStepsPort{})
	wantStep(t, a, StepRouter)
	if got := a.st.Network.Steps.Port; got == port {
		t.Error("the port is the same")
	}
}

// The sheet not on paper as kakel closed is told of as it starts, with a button
// that opens the page it is on, and the notice goes once it is on paper.
func TestTheSheetNotOnPaperIsSaid(t *testing.T) {
	a := stepsApp(t)
	toShare(t, a)
	madeBySteps(t, a)
	waitFor(t, a, "what is left done", func() bool { return a.serving.server != nil && !a.steps.Use })
	b := stepsAgain(t, a)
	waitFor(t, b, "the sheet again", func() bool { return b.st.Network.Sheet != nil })
	i := slices.IndexFunc(b.st.Notices, func(n Notice) bool { return strings.Contains(n.Title, "recovery sheet") })
	if i < 0 || len(b.st.Notices[i].Buttons) == 0 {
		t.Fatalf("nothing says that the sheet waits: %+v", b.st.Notices)
	}
	b.handle(b.st.Notices[i].Buttons[0].On)
	if b.st.SettingsTab != SettingsTabNetwork {
		t.Errorf("the button opens %q", b.st.SettingsTab)
	}
	onPaperNow(t, b)
	if n := b.st.Notices[len(b.st.Notices)-1]; n.Key != b.st.Notices[i].Key || !n.Close {
		t.Errorf("the notice stays: %+v", n)
	}
}

// A key made for the secrets, which then failed, is used at the next try.
func TestAKeyMadeForTheSecretsIsUsedAgain(t *testing.T) {
	a := stepsApp(t)
	toShare(t, a)
	// The secrets can't be written: there is a file where their folder is to be.
	good := a.secretsAt
	a.secretsAt = filepath.Join(a.secretsAt, "in a file", "secrets.json")
	must(t, os.WriteFile(good, nil, 0o600))
	try := func(pass string) {
		a.handle(NetworkStepsCreate{Draft: a.st.Network.Steps.Draft, Passphrase: pass})
		waitFor(t, a, "it to fail or the sheet", func() bool {
			return a.st.Network.Busy == "" && a.st.Network.Problem != "" || a.st.Network.Sheet != nil
		})
	}
	made := func() (out []string) {
		at, err := newVaultKeyPath()
		must(t, err)
		all, err := filepath.Glob(filepath.Join(filepath.Dir(at), vaultKeyName+"*"))
		must(t, err)
		return all
	}
	try("four small boats")
	if n := len(made()); a.st.Network.Sheet != nil || n != 2 {
		t.Fatalf("the files are %q, the problem %q", made(), a.st.Network.Problem)
	}
	try("four small boats")
	if n := len(made()); n != 2 {
		t.Errorf("the same passphrase makes another key: %q", made())
	}
	// Another passphrase doesn't open it, so another key is made.
	try("five small boats")
	if n := len(made()); n != 4 {
		t.Errorf("with another passphrase the files are %q", made())
	}
	a.secretsAt, a.secrets = good, nil
	must(t, os.Remove(good))
	try("four small boats")
	if a.st.Network.Sheet == nil || len(made()) != 4 {
		t.Errorf("once the secrets can be written: %q, %q", a.st.Network.Problem, made())
	}
}

// noNewFolders has no network made under root, until what it gives is called.
func noNewFolders(t *testing.T, root string) func() {
	t.Helper()
	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		t.Skip("a folder can't be closed to its owner here")
	}
	at := netmember.Base(root)
	must(t, os.MkdirAll(at, 0o700))
	must(t, os.Chmod(at, 0o500))
	undo := func() { must(t, os.Chmod(at, 0o700)) }
	t.Cleanup(undo)
	return undo
}

// The name of a hub elsewhere, typed or in its line, is looked up in the
// router's step too, and compared with what the router shows. It is looked up
// once, however often the address changes.
func TestTheRoutersStepKnowsTheHubsName(t *testing.T) {
	line := func(hosts ...string) string {
		return relay.ClaimLine{UDP: []string{"192.168.1.20:5432"}, Hosts: hosts, Port: 5432, Pin: make([]byte, 32), Door: make([]byte, relay.DoorKeyBytes), Token: "t"}.String()
	}
	if got := elseHost(NetDraft{Line: line("home.example.com")}); got != "home.example.com" {
		t.Errorf("the line's name is %q", got)
	}
	if got := elseHost(NetDraft{Line: line("home.example.com"), ElseHost: " nas.example.com "}); got != "nas.example.com" {
		t.Errorf("the name typed beside the line is %q", got)
	}
	a := stepsApp(t)
	looks, look := 0, network.LookupHost
	network.LookupHost = func(ctx context.Context, host string) ([]netip.Addr, error) {
		looks++
		return look(ctx, host)
	}
	a.handle(NetworkStepsOpen{})
	next(a, same)
	next(a, func(d *NetDraft) { d.Hub, d.Line = HubElse, line("home.example.com") })
	wantStep(t, a, StepRouter)
	at := func(wan, tone, text string) {
		t.Helper()
		a.handle(NetworkStepsNote{Draft: stepDraft(a, func(d *NetDraft) { d.WAN = wan })})
		waitFor(t, a, text, func() bool {
			s := a.st.Network.Steps
			return s.HubHost == "home.example.com" && s.NameOf == s.HubHost && s.NameAt == "8.8.4.4" && s.Name.Tone == tone && strings.Contains(s.Name.Text, text)
		})
	}
	at("", "good", "leads to 8.8.4.4.")
	at("8.8.4.4", "good", "the address your router showed")
	at("9.9.9.9", "unsure", "but your router showed 9.9.9.9")
	if looks != 1 {
		t.Errorf("the name was looked up %d times", looks)
	}
	if says := a.st.Network.Steps.Name.Text; strings.Contains(says, "looks again") {
		t.Errorf("it promises what nothing does: %s", says)
	}
}
