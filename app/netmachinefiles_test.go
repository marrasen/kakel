package app

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	jsonv2 "encoding/json/v2"

	"golang.org/x/crypto/ssh"

	"github.com/marrasen/kakel/internal/testhome"
	"github.com/marrasen/kakel/machines"
	"github.com/marrasen/kakel/netmember"
	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/remote"
	"github.com/marrasen/kakel/settings"
)

// What a kakel before this kept in settings.json for a shared machine,
// under its shared ID, moves out once the shared machines are read: its
// shell to here.json, where its files open and its locations to its
// record. A shell kept for a machine no longer shared goes too. After
// that an older kakel reads settings.json again (S1, S3).
func TestWhatAnOlderKakelKeptForASharedMachineMovesOut(t *testing.T) {
	l := startNetLaptop(t)
	dir := testhome.Dir(t)
	a := filesApp(t, l.m, dir)
	must(t, a.book.Put(remote.Host{Name: "picard", Address: "picard.example"}, ""))
	picard, _ := a.book.Lookup("picard")
	a.st.Saved = a.book.Hosts()
	must(t, a.settings.PutProfile(settings.Profile{ID: "p-htop", Name: "htop", HostID: picard.ID, Command: []string{"htop"}}, nil))
	a.handle(ShareMachine{Machine: machines.ID(picard.ID)})
	waitFor(t, a, "picard shared", func() bool { _, ok := sharedNamed(a, "picard"); return ok && a.netsh.writing == 0 })
	sh, _ := sharedNamed(a, "picard")

	// As a kakel before this left them.
	oldSharedShell(t, a, sh.ID, "p-htop")
	oldSharedShell(t, a, remote.SharedPrefix+"gone", "p-old")
	must(t, a.settings.PutFilesDefault(sh.ID, FilesLocation+"/srv"))
	must(t, a.settings.EditLocations(func(l []settings.Favourite) ([]settings.Favourite, error) {
		return append(l, settings.Favourite{Machine: sh.ID, Path: "/srv"}), nil
	}))

	a.netReadShared()
	waitFor(t, a, "moved out", func() bool {
		return a.netsh.writing == 0 && len(a.settings.ServerShells()) == 0 && len(a.settings.Locations()) == 0 && len(a.settings.FilesDefault()) == 0
	})
	olderReads(t, dir)
	if got := readHere(l.m).Machines[sh.ID].Shell; got != "p-htop" {
		t.Errorf("here.json keeps the shell %q, want p-htop", got)
	}
	if got := a.st.ServerShells[sh.ID]; got != "p-htop" {
		t.Errorf("picard's new terminal runs %q, want p-htop", got)
	}
	a.net.mu.Lock()
	snap, err := readShared(l.m)
	a.net.mu.Unlock()
	must(t, err)
	if len(snap.machines) != 1 || snap.machines[0].Body.FilesDefault != FilesLocation+"/srv" || len(snap.machines[0].Body.Locations) != 1 {
		t.Fatalf("the record holds %+v, want where its files open and its location", snap.machines)
	}

	// Its profile removed, its new terminal runs the account's shell.
	must(t, a.removeProfile("p-htop"))
	if got := a.st.ServerShells[sh.ID]; got != "" {
		t.Errorf("after its profile went, picard's new terminal runs %q", got)
	}
	if got := readHere(l.m).Machines[sh.ID].Shell; got != "" {
		t.Errorf("after its profile went, here.json keeps the shell %q", got)
	}
}

// A shell chosen for a shared machine is kept in here.json, never in
// settings.json, where an older kakel would refuse the file (S1).
func TestAShellChosenForASharedMachineStaysOutOfSettings(t *testing.T) {
	l := startNetLaptop(t)
	dir := testhome.Dir(t)
	a := filesApp(t, l.m, dir)
	must(t, a.book.Put(remote.Host{Name: "picard", Address: "picard.example"}, ""))
	picard, _ := a.book.Lookup("picard")
	a.st.Saved = a.book.Hosts()
	must(t, a.settings.PutProfile(settings.Profile{ID: "p-htop", Name: "htop", HostID: picard.ID, Command: []string{"htop"}}, nil))
	a.handle(ShareMachine{Machine: machines.ID(picard.ID)})
	waitFor(t, a, "picard shared", func() bool { _, ok := sharedNamed(a, "picard"); return ok && a.netsh.writing == 0 })
	sh, _ := sharedNamed(a, "picard")

	a.handle(SetDefaultProfile{Machine: machines.ID(sh.ID), ID: "p-htop"})
	if got := a.st.ServerShells[sh.ID]; got != "p-htop" {
		t.Fatalf("picard's new terminal runs %q, want p-htop", got)
	}
	if got := a.farDefault(machines.ID(sh.ID)); got != "p-htop" {
		t.Errorf("a new terminal on picard runs %q, want p-htop", got)
	}
	t.Run("an older kakel reads both files", func(t *testing.T) { olderReads(t, dir) })
	if got := readHere(l.m).Machines[sh.ID].Shell; got != "p-htop" {
		t.Errorf("here.json keeps the shell %q, want p-htop", got)
	}
	// Its key files saved again keep the shell.
	h, _ := a.book.LookupID(sh.ID)
	h.Identities = []string{"/keys/picard"}
	must(t, a.book.Put(h, h.Name))
	if got := readHere(l.m).Machines[sh.ID]; got.Shell != "p-htop" || len(got.Identities) != 1 {
		t.Errorf("after its key file was saved, here.json keeps %+v", got)
	}
}

// Sharing a machine takes along the host keys known_hosts holds for it,
// so another kakel opens it with no host key question before this one
// dials it again. known_hosts is only read (S2).
func TestSharingTakesTheHostKeyAlong(t *testing.T) {
	l := startNetLaptop(t)
	a := filesApp(t, l.m, testhome.Dir(t))
	// The home the kakel was given.
	home, err := os.UserHomeDir()
	must(t, err)
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	must(t, err)
	key, err := ssh.NewPublicKey(pub)
	must(t, err)
	must(t, os.MkdirAll(filepath.Join(home, ".ssh"), 0o700))
	known := filepath.Join(home, ".ssh", "known_hosts")
	line := "picard.example " + string(ssh.MarshalAuthorizedKey(key))
	must(t, os.WriteFile(known, []byte(line), 0o600))

	must(t, a.book.Put(remote.Host{Name: "picard", Address: "picard.example"}, ""))
	picard, _ := a.book.Lookup("picard")
	a.st.Saved = a.book.Hosts()
	a.handle(ShareMachine{Machine: machines.ID(picard.ID)})
	waitFor(t, a, "picard shared", func() bool { _, ok := sharedNamed(a, "picard"); return ok && a.netsh.writing == 0 })

	b := filesApp(t, otherOnFolder(t, l.m), testhome.Dir(t))
	b.netReadShared()
	waitFor(t, b, "the key on the other kakel", func() bool { return len(sharedKeysOf{b}.Known("picard.example:22")) == 1 })
	if got := (sharedKeysOf{b}).Known("picard.example:22")[0]; !bytes.Equal(got.Marshal(), key.Marshal()) {
		t.Errorf("the other kakel knows %s, want %s", ssh.FingerprintSHA256(got), ssh.FingerprintSHA256(key))
	}
	if raw, err := os.ReadFile(known); err != nil || string(raw) != line {
		t.Errorf("known_hosts changed: %q, %v", raw, err)
	}
}

// oldSharedShell writes into a's settings.json, as a kakel before this
// did, that the shared machine id runs profile, and has a read it.
func oldSharedShell(t *testing.T, a *app, id, profile string) {
	t.Helper()
	path := a.settings.Path()
	raw, err := os.ReadFile(path)
	must(t, err)
	var top map[string]json.RawMessage
	must(t, json.Unmarshal(raw, &top))
	shells := map[string]string{}
	if top["serverShells"] != nil {
		must(t, json.Unmarshal(top["serverShells"], &shells))
	}
	shells[id] = profile
	top["serverShells"], err = json.Marshal(shells)
	must(t, err)
	raw, err = json.Marshal(top)
	must(t, err)
	must(t, os.WriteFile(path, raw, 0o600))
	// Any change rereads the file first.
	must(t, a.settings.PutTunnelsConnect(false))
	if got := a.settings.ServerShell(id); got != profile {
		t.Fatalf("settings.json says %s runs %q, want %q", id, got, profile)
	}
}

// sharedPicard is a kakel on l that has shared picard, with the profile
// p-htop, and runs p-htop there.
func sharedPicard(t *testing.T, l netLaptop, dir string) (*app, remote.Host) {
	t.Helper()
	a := filesApp(t, l.m, dir)
	must(t, a.book.Put(remote.Host{Name: "picard", Address: "picard.example"}, ""))
	picard, _ := a.book.Lookup("picard")
	a.st.Saved = a.book.Hosts()
	must(t, a.settings.PutProfile(settings.Profile{ID: "p-htop", Name: "htop", HostID: picard.ID, Command: []string{"htop"}}, nil))
	a.handle(ShareMachine{Machine: machines.ID(picard.ID)})
	waitFor(t, a, "picard shared", func() bool { _, ok := sharedNamed(a, "picard"); return ok && a.netsh.writing == 0 })
	sh, _ := sharedNamed(a, "picard")
	a.handle(SetDefaultProfile{Machine: machines.ID(sh.ID), ID: "p-htop"})
	if got := readHere(l.m).Machines[sh.ID].Shell; got != "p-htop" {
		t.Fatalf("here.json keeps the shell %q, want p-htop", got)
	}
	return a, sh
}

// filesApp is sharingApp, which waits as the test ends for the reads
// and writes on the network it set off: they would still be writing as
// the test's folders are removed.
func filesApp(t *testing.T, m *netmember.Member, dir string) *app {
	t.Helper()
	a := sharingApp(t, m, dir)
	t.Cleanup(func() {
		waitFor(t, a, "reads and writes done as the test ends", func() bool { return !a.netsh.reading && a.netsh.writing == 0 })
	})
	return a
}

// readSettled reads the shared machines again and waits for every read
// and write that sets off to finish.
func readSettled(t *testing.T, a *app) {
	t.Helper()
	a.netReadShared()
	waitFor(t, a, "reads and writes done", func() bool { return !a.netsh.reading && a.netsh.writing == 0 })
}

// A profile removed on another kakel while this one was closed takes
// the shell this kakel ran with it, though this kakel never read the
// record that held it. Keep on this computer only then works (review round
// of #401, 1).
func TestAShellOfAProfileRemovedWhileClosedIsForgotten(t *testing.T) {
	l := startNetLaptop(t)
	a, sh := sharedPicard(t, l, testhome.Dir(t))

	// The profile goes from its record, written as another kakel would.
	sm := a.netsh.machines[sh.ID]
	sm.Body.Profiles = nil
	body, err := jsonv2.Marshal(sm.Body)
	must(t, err)
	a.net.mu.Lock()
	must(t, l.m.WriteShared(sm.Rec, network.KindMachine, body))
	a.net.mu.Unlock()

	// This kakel starts again: it never read the record with the
	// profile.
	dir := testhome.Dir(t)
	b := filesApp(t, otherOnFolder(t, l.m), dir)
	readSettled(t, b)
	if got := readHere(l.m).Machines[sh.ID].Shell; got != "" {
		t.Fatalf("here.json keeps the shell %q of a removed profile", got)
	}
	if got := b.st.ServerShells[sh.ID]; got != "" {
		t.Errorf("picard's new terminal runs %q, a removed profile", got)
	}
	must(t, b.keepMachineHere(machines.ID(sh.ID)))
	if got := b.settings.ServerShells(); len(got) != 0 {
		t.Errorf("settings.json keeps the shells %v", got)
	}
	olderReads(t, dir)
}

// A shell a kakel before this left in settings.json for a shared machine
// whose record no longer holds that profile is dropped, not moved to
// here.json. And a shell here.json keeps for a profile its record lost
// is left behind by Keep on this computer only, which still works (review
// round of #401, 1).
func TestADanglingShellDoesntStopKeepingAMachineHere(t *testing.T) {
	l := startNetLaptop(t)
	dir := testhome.Dir(t)
	a, sh := sharedPicard(t, l, dir)
	a.handle(SetDefaultProfile{Machine: machines.ID(sh.ID), ID: ""})
	oldSharedShell(t, a, sh.ID, "p-gone")
	readSettled(t, a)
	if got := a.settings.ServerShell(sh.ID); got != "" {
		t.Errorf("settings.json still says picard runs %q", got)
	}
	if got := readHere(l.m).Machines[sh.ID].Shell; got != "" {
		t.Errorf("here.json took the shell %q, which picard's record doesn't hold", got)
	}
	olderReads(t, dir)

	// As if no read had come since its profile went.
	h := a.netsh.here.Machines[sh.ID]
	h.Shell = "p-gone"
	a.netsh.here.Machines[sh.ID] = h
	must(t, a.keepMachineHere(machines.ID(sh.ID)))
	picard, ok := a.book.Lookup("picard")
	if !ok {
		t.Fatal("picard is not in servers.json")
	}
	if got := a.settings.ServerShell(picard.ID); got != "" {
		t.Errorf("picard kept here runs %q, which it has no profile for", got)
	}
	olderReads(t, dir)
}

// A record left out of one read, as one that couldn't be opened, keeps
// the shell this kakel runs on its machine (review round of #401, 2).
func TestARecordLeftOutOfOneReadKeepsItsShell(t *testing.T) {
	l := startNetLaptop(t)
	a, sh := sharedPicard(t, l, testhome.Dir(t))
	a.net.mu.Lock()
	snap, err := readShared(l.m)
	a.net.mu.Unlock()
	must(t, err)
	snap.machines = slices.DeleteFunc(snap.machines, func(sm sharedMachine) bool { return sm.ID == sh.ID })
	snap.skipped = 1
	a.netTakeShared(l.m, snap)
	if got := readHere(l.m).Machines[sh.ID].Shell; got != "p-htop" {
		t.Fatalf("after a read that left picard out, here.json keeps the shell %q, want p-htop", got)
	}
	readSettled(t, a)
	if got := a.st.ServerShells[sh.ID]; got != "p-htop" {
		t.Errorf("read whole again, picard's new terminal runs %q, want p-htop", got)
	}
}

// A move of a shared machine's folders to its record that fails is
// tried once a run, and logged, not said: the user didn't ask for it
// (review round of #401, 3).
func TestAFailedMoveOfFoldersIsTriedOnce(t *testing.T) {
	needLockedFolders(t)
	var logged bytes.Buffer
	was := log.Writer()
	log.SetOutput(&lockedWriter{w: io.MultiWriter(&logged, testWriter{t})})
	t.Cleanup(func() { log.SetOutput(was) })
	l := startNetLaptop(t)
	a, sh := sharedPicard(t, l, testhome.Dir(t))
	must(t, a.settings.PutFilesDefault(sh.ID, FilesLocation+"/srv"))

	records := filepath.Join(l.m.Dir, "store", "records")
	must(t, os.Chmod(records, 0o500))
	t.Cleanup(func() { _ = os.Chmod(records, 0o700) })
	for range 3 {
		readSettled(t, a)
	}
	const said = "couldn't move the folders of picard"
	if n := strings.Count(loggedNow(&logged), said); n != 1 {
		t.Errorf("the failed move is logged %d times, want once:\n%s", n, loggedNow(&logged))
	}
	if slices.ContainsFunc(a.st.Notices, func(n Notice) bool { return n.Kind == NoticeFailed }) {
		t.Errorf("a failed move the user didn't ask for is said: %+v", a.st.Notices)
	}
	if got := a.settings.FilesDefault()[sh.ID]; got != FilesLocation+"/srv" {
		t.Errorf("settings.json lost where picard's files open: %q", got)
	}
}

// A Keep on this computer only that fails late takes what it put under the
// new ID out first, then moves the rest back: nothing lands in
// settings.json under the shared ID, and an older kakel still reads it
// (review round of #401, 4).
func TestAFailedKeepPutsSettingsBack(t *testing.T) {
	l := startNetLaptop(t)
	dir := testhome.Dir(t)
	a, sh := sharedPicard(t, l, dir)
	must(t, a.putFilesDefault(sh.ID, FilesLocation+"/srv"))
	waitFor(t, a, "written", func() bool { return a.netsh.writing == 0 })

	// The last step, after its shell and files are in settings.json,
	// fails.
	keepFailsLate = func() error { return errors.New("late") }
	t.Cleanup(func() { keepFailsLate = nil })
	err := a.keepMachineHere(machines.ID(sh.ID))
	if err == nil {
		t.Fatal("the keep worked")
	}
	if strings.Contains(err.Error(), "move what is kept for it back") {
		t.Errorf("moving back failed: %v", err)
	}
	if got := a.settings.ServerShells(); len(got) != 0 {
		t.Errorf("settings.json keeps the shells %v", got)
	}
	if got := a.settings.FilesDefault(); len(got) != 0 {
		t.Errorf("settings.json keeps where files open %v", got)
	}
	if _, shared := sharedNamed(a, "picard"); !shared {
		t.Error("picard is no longer shared")
	}
	olderReads(t, dir)
}

// A shell for a shared machine this kakel hasn't read never goes to
// settings.json, and the refusal is logged (review round of #401, 5).
func TestAShellForAnUnreadSharedMachineIsRefused(t *testing.T) {
	var logged bytes.Buffer
	was := log.Writer()
	log.SetOutput(&lockedWriter{w: io.MultiWriter(&logged, testWriter{t})})
	t.Cleanup(func() { log.SetOutput(was) })
	l := startNetLaptop(t)
	dir := testhome.Dir(t)
	a := filesApp(t, l.m, dir)
	must(t, a.book.Put(remote.Host{Name: "picard", Address: "picard.example"}, ""))
	must(t, a.settings.PutProfile(settings.Profile{ID: "p-htop", Name: "htop", HostID: "x", Command: []string{"htop"}}, nil))
	if err := a.putServerShell(remote.SharedPrefix+"unread", "p-htop"); err == nil {
		t.Fatal("a shell for an unread shared machine was kept")
	}
	if !strings.Contains(loggedNow(&logged), "keep the shell of a shared machine") {
		t.Errorf("the refusal isn't logged:\n%s", loggedNow(&logged))
	}
	if got := a.settings.ServerShells(); len(got) != 0 {
		t.Errorf("settings.json keeps the shells %v", got)
	}
	olderReads(t, dir)
}

// On a kakel that may not change shared machines, a shared machine's
// places don't move: the drag doesn't start (review round of #401, 6).
func TestASharedMachinesPlacesStayPutOffAdmin(t *testing.T) {
	l := startNetLaptop(t)
	a, sh := sharedPicard(t, l, testhome.Dir(t))
	must(t, a.editLocations(func(l []settings.Favourite) ([]settings.Favourite, error) {
		return append(l, settings.Favourite{Machine: sh.ID, Path: "/srv"}), nil
	}))
	waitFor(t, a, "written", func() bool { return a.netsh.writing == 0 })
	movable := func() []bool {
		places, _ := a.placesOn(serverFS + sh.ID)
		var out []bool
		for _, p := range places {
			if p.Group == hereGroup {
				out = append(out, p.Movable)
			}
		}
		return out
	}
	if got := movable(); len(got) == 0 || slices.Contains(got, false) {
		t.Fatalf("on the laptop picard's places move %v, want all", got)
	}
	a.net.info.Role = network.RoleServer
	a.netFilesPublish()
	if got := movable(); len(got) == 0 || slices.Contains(got, true) {
		t.Errorf("on a server kakel picard's places move %v, want none", got)
	}
}

// picardWithShell is a kakel on l, settings in dir, with its own picard
// saved, the profile p-htop on it, and that profile picked as the shell
// its new terminal runs.
func picardWithShell(t *testing.T, l netLaptop, dir string) (*app, remote.Host) {
	t.Helper()
	a := filesApp(t, l.m, dir)
	must(t, a.book.Put(remote.Host{Name: "picard", Address: "picard.example"}, ""))
	picard, _ := a.book.Lookup("picard")
	a.st.Saved = a.book.Hosts()
	must(t, a.settings.PutProfile(settings.Profile{ID: "p-htop", Name: "htop", HostID: picard.ID, Command: []string{"htop"}}, nil))
	must(t, a.settings.PutServerShell(picard.ID, "p-htop"))
	return a, picard
}

// hereHolds says whether here.json, on disk, keeps shell for a machine.
func hereHolds(m *netmember.Member, shell string) bool {
	for _, h := range readHere(m).Machines {
		if h.Shell == shell {
			return true
		}
	}
	return false
}

// spoilHere makes every write of here.json in m fail.
func spoilHere(t *testing.T, m *netmember.Member) {
	t.Helper()
	tmp := filepath.Join(m.Dir, hereName+".new")
	must(t, os.Mkdir(tmp, 0o700))
	must(t, os.WriteFile(filepath.Join(tmp, "in-the-way"), nil, 0o600))
}

// Sharing a machine puts the shell it runs in here.json before it
// takes it out of settings.json: a crash between the two loses nothing
// (re-check of #401, 1).
func TestSharingPutsTheShellInHereFirst(t *testing.T) {
	l := startNetLaptop(t)
	dir := testhome.Dir(t)
	a, picard := picardWithShell(t, l, dir)
	checked := false
	shellLeavesSettings = func() {
		checked = true
		if !hereHolds(l.m, "p-htop") {
			t.Error("the shell leaves settings.json while here.json doesn't hold it")
		}
	}
	t.Cleanup(func() { shellLeavesSettings = nil })
	a.handle(ShareMachine{Machine: machines.ID(picard.ID)})
	waitFor(t, a, "picard shared", func() bool { _, ok := sharedNamed(a, "picard"); return ok && a.netsh.writing == 0 })
	if !checked {
		t.Fatal("the shell never left settings.json")
	}
	sh, _ := sharedNamed(a, "picard")
	if got := readHere(l.m).Machines[sh.ID].Shell; got != "p-htop" {
		t.Errorf("here.json keeps the shell %q for shared picard, want p-htop", got)
	}
	if got := a.settings.ServerShells(); len(got) != 0 {
		t.Errorf("settings.json keeps the shells %v", got)
	}
	olderReads(t, dir)
}

// A share whose here.json won't save stops, and the shell stays in
// settings.json under the machine's own ID, which an older kakel reads
// (re-check of #401, 1).
func TestASharingWhoseHereWontSaveKeepsTheShell(t *testing.T) {
	var logged bytes.Buffer
	was := log.Writer()
	log.SetOutput(&lockedWriter{w: io.MultiWriter(&logged, testWriter{t})})
	t.Cleanup(func() { log.SetOutput(was) })
	l := startNetLaptop(t)
	dir := testhome.Dir(t)
	a, picard := picardWithShell(t, l, dir)
	spoilHere(t, l.m)
	a.handle(ShareMachine{Machine: machines.ID(picard.ID)})
	waitFor(t, a, "the share stopped", func() bool {
		return strings.Contains(loggedNow(&logged), "couldn't share picard") && a.netsh.writing == 0
	})
	if _, shared := sharedNamed(a, "picard"); shared {
		t.Error("picard was shared")
	}
	if _, ok := a.book.LookupID(picard.ID); !ok {
		t.Error("picard is no longer saved on this kakel")
	}
	if got := a.settings.ServerShell(picard.ID); got != "p-htop" {
		t.Errorf("settings.json says picard runs %q, want p-htop", got)
	}
	if hereHolds(l.m, "p-htop") {
		t.Error("here.json holds the shell of a machine that isn't shared")
	}
	olderReads(t, dir)
}

// twinOfPicard is a second kakel on l, settings in dir, that has read
// shared picard, runs nothing there yet, and keeps a picard of its own
// with the profile p-mine, picked as the shell its new terminal runs.
func twinOfPicard(t *testing.T, l netLaptop, sh remote.Host, dir string) (*app, remote.Host) {
	t.Helper()
	b := filesApp(t, otherOnFolder(t, l.m), dir)
	readSettled(t, b)
	b.handle(SetDefaultProfile{Machine: machines.ID(sh.ID), ID: ""})
	must(t, b.book.Put(remote.Host{Name: "picard-old", Address: "picard.example"}, ""))
	old, _ := b.book.Lookup("picard-old")
	b.st.Saved = b.book.Hosts()
	must(t, b.settings.PutProfile(settings.Profile{ID: "p-mine", Name: "mine", HostID: old.ID, Command: []string{"top"}}, nil))
	must(t, b.settings.PutServerShell(old.ID, "p-mine"))
	return b, old
}

// Merging a machine with a shared one puts the shell it runs in
// here.json before it takes it out of settings.json (re-check of #401,
// 1).
func TestMergingPutsTheShellInHereFirst(t *testing.T) {
	l := startNetLaptop(t)
	_, sh := sharedPicard(t, l, testhome.Dir(t))
	dir := testhome.Dir(t)
	b, old := twinOfPicard(t, l, sh, dir)
	checked := false
	shellLeavesSettings = func() {
		checked = true
		if got := readHere(l.m).Machines[sh.ID].Shell; got != "p-mine" {
			t.Errorf("the shell leaves settings.json while here.json keeps %q for picard, want p-mine", got)
		}
	}
	t.Cleanup(func() { shellLeavesSettings = nil })
	must(t, b.mergeWithShared(machines.ID(old.ID), machines.ID(sh.ID)))
	readSettled(t, b)
	if !checked {
		t.Fatal("the shell never left settings.json")
	}
	if got := readHere(l.m).Machines[sh.ID].Shell; got != "p-mine" {
		t.Errorf("here.json keeps the shell %q for picard, want p-mine", got)
	}
	if got := b.settings.ServerShells(); len(got) != 0 {
		t.Errorf("settings.json keeps the shells %v", got)
	}
	olderReads(t, dir)
}

// A merge whose here.json won't save stops, and the shell stays in
// settings.json under the machine's own ID (re-check of #401, 1).
func TestAMergeWhoseHereWontSaveKeepsTheShell(t *testing.T) {
	l := startNetLaptop(t)
	_, sh := sharedPicard(t, l, testhome.Dir(t))
	dir := testhome.Dir(t)
	b, old := twinOfPicard(t, l, sh, dir)
	spoilHere(t, l.m)
	if err := b.mergeWithShared(machines.ID(old.ID), machines.ID(sh.ID)); err == nil {
		t.Fatal("the merge worked")
	}
	if _, ok := b.book.LookupID(old.ID); !ok {
		t.Error("picard-old is no longer saved")
	}
	if got := b.settings.ServerShell(old.ID); got != "p-mine" {
		t.Errorf("settings.json says picard-old runs %q, want p-mine", got)
	}
	olderReads(t, dir)
}

// A merge whose write of its profiles to the record fails keeps them in
// settings.json, and the next read keeps the shell this kakel runs from
// among them (re-check of #401, 4).
func TestAMergeWhoseRecordWontWriteKeepsTheShell(t *testing.T) {
	needLockedFolders(t)
	l := startNetLaptop(t)
	_, sh := sharedPicard(t, l, testhome.Dir(t))
	dir := testhome.Dir(t)
	b, old := twinOfPicard(t, l, sh, dir)
	records := filepath.Join(l.m.Dir, "store", "records")
	must(t, os.Chmod(records, 0o500))
	t.Cleanup(func() { _ = os.Chmod(records, 0o700) })
	must(t, b.mergeWithShared(machines.ID(old.ID), machines.ID(sh.ID)))
	readSettled(t, b)
	readSettled(t, b)
	if got := readHere(l.m).Machines[sh.ID].Shell; got != "p-mine" {
		t.Errorf("here.json keeps the shell %q for picard, want p-mine", got)
	}
	if !slices.ContainsFunc(b.settings.Profiles(), func(p settings.Profile) bool { return p.ID == "p-mine" }) {
		t.Error("settings.json lost the profile the record couldn't take")
	}
	must(t, os.Chmod(records, 0o700))
}

// A record whose folder is only blank names puts the machine at the top
// when it is kept on this computer only: Keep works (re-check of #401, 3).
func TestABlankFolderDoesntStopKeep(t *testing.T) {
	l := startNetLaptop(t)
	dir := testhome.Dir(t)
	a, sh := sharedPicard(t, l, dir)
	sm := a.netsh.machines[sh.ID]
	sm.Body.Folder = []string{" ", "\t"}
	a.netsh.machines[sh.ID] = sm
	must(t, a.keepMachineHere(machines.ID(sh.ID)))
	picard, ok := a.book.Lookup("picard")
	if !ok || remote.IsShared(picard.ID) {
		t.Fatalf("picard isn't kept on this kakel: %+v", picard)
	}
	if f := a.settings.MachineFolders(); len(f.In) != 0 || len(f.Folders) != 0 {
		t.Errorf("settings.json files picard in %+v", f)
	}
	olderReads(t, dir)
}
