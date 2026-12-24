package app

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/marrasen/kakel/netmember"
	"github.com/marrasen/kakel/network"
)

// A hub taken over, a split settled and a recovery with the sheet each keep
// who was in before they sign (secretsgone.go), and make the list from it once
// the change stands, or at the next start where kakel ended in between. These
// are the orders kakel can stop in, the same for all three (#577).

// goneOrder is a laptop that syncs the secrets, the file of what it keeps
// before a change, and a computer, gone, that could read them and that the
// change dropped: one the roster never named, as it is gone from it.
func goneOrder(t *testing.T) (lap *app, at string, w goneWatch, gone string) {
	t.Helper()
	_, lap = syncedPair(t)
	at, err := lap.goneWatchPath()
	if err != nil {
		t.Fatal(err)
	}
	r := lap.net.roster
	if r.Version < 2 {
		t.Fatalf("the roster is at %d", r.Version)
	}
	gone = network.NewSecretID()
	w = goneWatchOf(r, lap.net.info.Device, []string{gone})
	// Kept at the version before the one the change signed.
	w.Before, w.Version = append(w.Before, gone), r.Version-1
	return lap, at, w, gone
}

// startsAgain is lap as at a start: what it kept here read from the disk.
func startsAgain(lap *app) {
	lap.sync.writes.wg.Wait()
	lap.sync.local, lap.sync.read = secretsLocal{}, false
	lap.sync.reminding = nil
}

// isThere reports whether the file at is there.
func isThere(t *testing.T, at string) bool {
	t.Helper()
	_, err := os.Stat(at)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
	return err == nil
}

// kakel ends after it kept who was in, before the change signed: at the next
// start the roster is as it was, so nothing is listed, and the file goes.
func TestAChangeThatDidntSignListsNothingAtTheNextStart(t *testing.T) {
	lap, at, w, gone := goneOrder(t)
	w.Version = lap.net.roster.Version
	lap.watchGone(w)
	startsAgain(lap)
	lap.goneAfterStart(lap.net.m)
	lap.sync.writes.wg.Wait()
	if lap.changeHas(gone) {
		t.Error("a change that didn't sign is on the list")
	}
	if isThere(t, at) {
		t.Error("the file stays")
	}
}

// kakel ends after the change signed, before the list was made: the next
// start makes it; a start after that doesn't make it again. And where the
// list was made, and kakel ended before the file went, the start doesn't
// make it twice.
func TestAChangeThatSignedIsListedOnceAtTheNextStart(t *testing.T) {
	lap, at, w, gone := goneOrder(t)
	lap.watchGone(w)
	startsAgain(lap)
	lap.goneAfterStart(lap.net.m)
	if !lap.changeHas(gone) {
		t.Fatal("the change isn't listed after a start")
	}
	lap.sync.writes.wg.Wait()
	if isThere(t, at) {
		t.Error("the file stays once the list is on the disk")
	}
	startsAgain(lap)
	if !lap.changeHas(gone) {
		t.Fatal("the list isn't on the disk")
	}
	// The file again, as if kakel ended before it went.
	lap.watchGone(w)
	before := lap.changeSet()
	lap.goneAfterStart(lap.net.m)
	lap.sync.writes.wg.Wait()
	if !lap.changeSet().Same(before) {
		t.Errorf("made twice: %+v, was %+v", lap.changeSet(), before)
	}
	if isThere(t, at) {
		t.Error("the file stays")
	}
}

// The disk is full as the list is made: the file of who was in stays, so the
// next start makes the list, which is on the disk by then.
func TestAListThatCantBeKeptIsMadeAgainAtTheNextStart(t *testing.T) {
	lap, at, w, gone := goneOrder(t)
	lap.watchGone(w)
	local, err := lap.secretsLocalPath()
	if err != nil {
		t.Fatal(err)
	}
	lap.sync.writes.wg.Wait()
	// What syncing keeps here can't be written: a folder is in its place.
	aside := filepath.Join(t.TempDir(), "kept")
	if err := os.Rename(local, aside); err != nil && !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(local, "full"), 0o700); err != nil {
		t.Fatal(err)
	}
	lap.goneListed(w, []string{gone})
	if !lap.changeHas(gone) {
		t.Fatal("not listed")
	}
	lap.sync.writes.wg.Wait()
	if !isThere(t, at) {
		t.Fatal("the file went, and the list isn't on the disk")
	}
	if err := os.RemoveAll(local); err != nil {
		t.Fatal(err)
	}
	startsAgain(lap)
	if lap.changeHas(gone) {
		t.Fatal("the list came from somewhere")
	}
	lap.goneAfterStart(lap.net.m)
	if !lap.changeHas(gone) {
		t.Fatal("not listed at the next start")
	}
	lap.sync.writes.wg.Wait()
	if isThere(t, at) {
		t.Error("the file stays")
	}
	startsAgain(lap)
	if !lap.changeHas(gone) {
		t.Error("the list isn't on the disk")
	}
}

// The file is broken: the start says so in the log, lists nothing, and takes
// it away, rather than trying it again at every start.
func TestABrokenFileOfWhoWasInIsTakenAway(t *testing.T) {
	lap, at, _, _ := goneOrder(t)
	if err := os.MkdirAll(filepath.Dir(at), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(at, []byte(`{"network": "`), 0o600); err != nil {
		t.Fatal(err)
	}
	was := lap.changeSet()
	lap.goneAfterStart(lap.net.m)
	lap.sync.writes.wg.Wait()
	if !lap.changeSet().Same(was) {
		t.Errorf("a broken file listed %+v", lap.changeSet())
	}
	if isThere(t, at) {
		t.Error("the broken file stays")
	}
}

// Another network's file, as one kept before this computer joined another,
// is left for its own.
func TestAnotherNetworksFileOfWhoWasInIsLeft(t *testing.T) {
	lap, at, w, gone := goneOrder(t)
	w.Network = network.NewSecretID()
	lap.watchGone(w)
	lap.goneAfterStart(lap.net.m)
	lap.sync.writes.wg.Wait()
	if lap.changeHas(gone) {
		t.Error("another network's change is listed")
	}
	if !isThere(t, at) {
		t.Error("another network's file is taken away")
	}
}

// A removal from before what this computer's roster versions go back to, with
// no name, is called "a computer removed earlier": its ID says nothing here.
// One with a name keeps it, and one the versions name is called by its ID.
func TestARemovalFromBeforeThisComputersVersionsIsARemovedEarlier(t *testing.T) {
	a := &app{}
	early, known := strings.Repeat("e", 32), strings.Repeat("d", 32)
	a.sync.listEarlier = []string{early}
	if got := a.cmpName(network.ChangeRemoved{Device: early}); got != "a computer removed earlier" {
		t.Errorf("with no name it is %q", got)
	}
	if got := a.cmpName(network.ChangeRemoved{Device: early, Name: "robin-old"}); got != "robin-old" {
		t.Errorf("with its name it is %q", got)
	}
	if got := a.cmpName(network.ChangeRemoved{Device: known}); got != netmember.Nameless(known) {
		t.Errorf("one the versions name is %q", got)
	}
}
