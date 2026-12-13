package app

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/crypto/ssh"

	"github.com/marrasen/kakel/machines"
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
	must(t, a.settings.PutServerShell(sh.ID, "p-htop"))
	must(t, a.settings.PutServerShell(remote.SharedPrefix+"gone", "p-old"))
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
