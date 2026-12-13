package app

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"io"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	jsonv2 "encoding/json/v2"

	"golang.org/x/crypto/ssh"

	"github.com/marrasen/kakel/machines"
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
	dir := t.TempDir()
	a := sharingApp(t, l.m, dir)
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
	dir := t.TempDir()
	a := sharingApp(t, l.m, dir)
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
	a := sharingApp(t, l.m, t.TempDir())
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

	b := sharingApp(t, l.m, t.TempDir())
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
	a := sharingApp(t, l.m, dir)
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

// readSettled reads the shared machines again and waits for every read
// and write that sets off to finish.
func readSettled(t *testing.T, a *app) {
	t.Helper()
	a.netReadShared()
	waitFor(t, a, "reads and writes done", func() bool { return !a.netsh.reading && a.netsh.writing == 0 })
}

// A profile removed on another kakel while this one was closed takes
// the shell this kakel ran with it, though this kakel never read the
// record that held it. Keep on this kakel only then works (review round
// of #401, 1).
func TestAShellOfAProfileRemovedWhileClosedIsForgotten(t *testing.T) {
	l := startNetLaptop(t)
	a, sh := sharedPicard(t, l, t.TempDir())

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
	dir := t.TempDir()
	b := sharingApp(t, l.m, dir)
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
// is left behind by Keep on this kakel only, which still works (review
// round of #401, 1).
func TestADanglingShellDoesntStopKeepingAMachineHere(t *testing.T) {
	l := startNetLaptop(t)
	dir := t.TempDir()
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
	a, sh := sharedPicard(t, l, t.TempDir())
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
	a, sh := sharedPicard(t, l, t.TempDir())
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

// A Keep on this kakel only that fails late takes what it put under the
// new ID out first, then moves the rest back: nothing lands in
// settings.json under the shared ID, and an older kakel still reads it
// (review round of #401, 4).
func TestAFailedKeepPutsSettingsBack(t *testing.T) {
	l := startNetLaptop(t)
	dir := t.TempDir()
	a, sh := sharedPicard(t, l, dir)
	must(t, a.putFilesDefault(sh.ID, FilesLocation+"/srv"))
	waitFor(t, a, "written", func() bool { return a.netsh.writing == 0 })

	// A folder of no name: the last step, after its shell and files
	// are in settings.json, fails.
	sm := a.netsh.machines[sh.ID]
	sm.Body.Folder = []string{" "}
	a.netsh.machines[sh.ID] = sm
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
	dir := t.TempDir()
	a := sharingApp(t, l.m, dir)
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
	a, sh := sharedPicard(t, l, t.TempDir())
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
