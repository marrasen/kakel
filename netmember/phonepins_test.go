package netmember

import (
	"crypto/ed25519"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/marrasen/kakel/network"
)

// pinPhone is a network with a laptop, a server, and the phone pixel, which
// uses every computer with the PIN 123456.
type pinPhone struct {
	laptop, server *Member
	admin          ed25519.PrivateKey
	phone          string
}

func newPINPhone(t *testing.T) pinPhone {
	t.Helper()
	tr := startRelay(t)
	laptop, _, admin := create(t, tr)
	server := join(t, laptop, admin, network.RoleServer, "nas")
	ctx := ctxOf(t)
	homeWG(t, laptop, admin)
	p, err := laptop.AddPhone(ctx, admin, network.NewID(), "pixel", wgPub(t))
	if err != nil {
		t.Fatal(err)
	}
	if err := laptop.SetPhoneUse(ctx, admin, p.ID, true, nil); err != nil {
		t.Fatal(err)
	}
	if err := laptop.SetPhonePIN(ctx, admin, p.ID, "123456"); err != nil {
		t.Fatal(err)
	}
	syncOK(t, server)
	return pinPhone{laptop: laptop, server: server, admin: admin, phone: p.ID}
}

// clockAt has pinNow say *at, for the rest of the test.
func clockAt(t *testing.T, at *time.Time) {
	t.Helper()
	var mu sync.Mutex
	pinNow = func() time.Time { mu.Lock(); defer mu.Unlock(); return *at }
	t.Cleanup(func() { pinNow = Now })
}

// try is m.TryPhonePIN(id, pin), which must count.
func try(t *testing.T, m *Member, id, pin string) PINTry {
	t.Helper()
	got, err := m.TryPhonePIN(id, pin)
	if err != nil {
		t.Fatalf("try %q: %v", pin, err)
	}
	return got
}

// Four wrong PINs go with no wait; from the fifth, each brings a wait of
// PINWait, never longer, and the tenth locks the phone. Each says the tries
// left before the lock. In a wait nothing is tried, the right PIN neither.
// The laptop unlocks it, and the count starts again.
func TestWrongPINsWaitAndLock(t *testing.T) {
	p := newPINPhone(t)
	now := time.Now()
	clockAt(t, &now)
	srv := p.server
	if got := try(t, srv, p.phone, "123456"); !got.Right {
		t.Fatalf("the right PIN: %+v", got)
	}
	for i := 1; i <= PINTriesBeforeWait; i++ {
		if got := try(t, srv, p.phone, "000000"); got.Right || got.Left != PINTriesBeforeLock-i || got.Wait != 0 || got.Locked {
			t.Fatalf("wrong PIN %d: %+v", i, got)
		}
	}
	// A right one starts the count again.
	if got := try(t, srv, p.phone, "123456"); !got.Right {
		t.Fatalf("the right PIN: %+v", got)
	}
	for range PINTriesBeforeWait {
		try(t, srv, p.phone, "000000")
	}
	for i := PINTriesBeforeWait + 1; i < PINTriesBeforeLock; i++ {
		got := try(t, srv, p.phone, "12345x")
		if got.Wait != PINWait || got.Left != PINTriesBeforeLock-i || !got.Tried || got.Locked || got.Right {
			t.Fatalf("wrong PIN %d: %+v, want a wait of %v and %d left", i, got, PINWait, PINTriesBeforeLock-i)
		}
		if got := try(t, srv, p.phone, "123456"); got.Right || got.Tried || got.Wait != PINWait || got.Left != PINTriesBeforeLock-i {
			t.Fatalf("the right PIN in the wait: %+v", got)
		}
		now = now.Add(PINWait - time.Second)
		if got := try(t, srv, p.phone, "123456"); got.Right || got.Wait != time.Second {
			t.Fatalf("a second before the wait is out: %+v", got)
		}
		now = now.Add(time.Second)
	}
	got := try(t, srv, p.phone, "000000")
	if !got.Locked {
		t.Fatalf("the tenth wrong PIN: %+v", got)
	}
	if !phoneLocked(t, srv, p.phone) {
		t.Fatal("no lock was written")
	}
	if got := try(t, srv, p.phone, "123456"); !got.Locked || got.Right {
		t.Fatalf("the right PIN, locked: %+v", got)
	}
	// Every computer reads the lock, and the laptop clears it.
	syncOK(t, srv)
	syncOK(t, p.laptop)
	if got := try(t, p.laptop, p.phone, "123456"); !got.Locked {
		t.Fatalf("the laptop let the PIN be tried: %+v", got)
	}
	if err := p.laptop.UnlockPhone(p.phone); err != nil {
		t.Fatal(err)
	}
	syncOK(t, p.laptop)
	syncOK(t, srv)
	if got := try(t, srv, p.phone, "000000"); got.Locked || got.Left != PINTriesBeforeLock-1 {
		t.Fatalf("unlocked: %+v", got)
	}
	if got := try(t, srv, p.phone, "123456"); !got.Right {
		t.Fatalf("unlocked, the right PIN: %+v", got)
	}
}

// Each computer counts for itself, over all of the phone's tries.
func TestEachComputerCountsWrongPINs(t *testing.T) {
	p := newPINPhone(t)
	now := time.Now()
	clockAt(t, &now)
	for range PINTriesBeforeWait + 1 {
		try(t, p.server, p.phone, "000000")
	}
	if got := try(t, p.laptop, p.phone, "000000"); got.Left != PINTriesBeforeLock-1 || got.Wait != 0 {
		t.Fatalf("the laptop counted the server's tries: %+v", got)
	}
	if got, err := p.server.PhonePIN(p.phone); err != nil || got.Wait != PINWait || got.Left != PINTriesBeforeLock-PINTriesBeforeWait-1 {
		t.Fatalf("on the server: %+v, %v", got, err)
	}
}

// A restart is no way round a wait: the count is on the disk, raised before
// the hash runs.
func TestWrongPINsOutliveARestart(t *testing.T) {
	p := newPINPhone(t)
	now := time.Now()
	clockAt(t, &now)
	for range PINTriesBeforeWait + 1 {
		try(t, p.server, p.phone, "000000")
	}
	again, err := Open(p.server.Dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := try(t, again, p.phone, "123456"); got.Right || got.Wait == 0 {
		t.Fatalf("after a restart: %+v", got)
	}
}

// Tries side by side get no more than five past the count: each waits for the
// one before it, and finds the wait it began.
func TestWrongPINsSideBySide(t *testing.T) {
	p := newPINPhone(t)
	now := time.Now()
	clockAt(t, &now)
	const many = 16
	var wg sync.WaitGroup
	results := make([]PINTry, many)
	for i := range many {
		wg.Go(func() {
			got, err := p.server.TryPhonePIN(p.phone, "000000")
			if err != nil {
				t.Error(err)
			}
			results[i] = got
		})
	}
	wg.Wait()
	tried, waited := 0, 0
	for _, r := range results {
		switch {
		case r.Right || r.Locked:
			t.Fatalf("a try found %+v", r)
		case r.Tried:
			tried++
		case r.Wait > 0:
			waited++
		}
	}
	// The fifth is counted and starts the wait; the others found it.
	if tried != PINTriesBeforeWait+1 || waited != many-tried {
		t.Fatalf("%d were tried and %d waited: %+v", tried, waited, results)
	}
	counts, err := p.server.readPINs()
	if err != nil || counts[p.phone].Wrong != PINTriesBeforeWait+1 {
		t.Fatalf("counted %+v, %v", counts[p.phone], err)
	}
}

// A new PIN starts the count again.
func TestANewPINStartsTheCountAgain(t *testing.T) {
	p := newPINPhone(t)
	for range PINTriesBeforeWait {
		try(t, p.server, p.phone, "000000")
	}
	if err := p.laptop.SetPhonePIN(ctxOf(t), p.admin, p.phone, "654321"); err != nil {
		t.Fatal(err)
	}
	syncOK(t, p.server)
	if got := try(t, p.server, p.phone, "123456"); got.Right || got.Left != PINTriesBeforeLock-1 {
		t.Fatalf("the old PIN: %+v", got)
	}
	if got := try(t, p.server, p.phone, "654321"); !got.Right {
		t.Fatalf("the new PIN: %+v", got)
	}
}

// An empty PIN is no try, and a count that can't be read lets nothing be
// tried. A damaged one is set aside.
func TestWrongPINsThatCantBeRead(t *testing.T) {
	p := newPINPhone(t)
	for range 3 {
		if got := try(t, p.server, p.phone, ""); got.Left != PINTriesBeforeLock {
			t.Fatalf("an empty PIN: %+v", got)
		}
	}
	path := filepath.Join(p.server.Dir, phonePINsFile)
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	if got, err := p.server.TryPhonePIN(p.phone, "123456"); err == nil || got.Right {
		t.Fatalf("with the count unread: %+v, %v", got, err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := try(t, p.server, p.phone, "123456"); !got.Right {
		t.Fatalf("with a damaged count: %+v", got)
	}
	if _, err := os.Stat(path + ".damaged"); err != nil {
		t.Fatal(err)
	}
}

// A phone with no PIN has none to try.
func TestNoPINIsNoTry(t *testing.T) {
	p := newPINPhone(t)
	if err := p.laptop.AskPhonePIN(ctxOf(t), p.admin, p.phone, false); err != nil {
		t.Fatal(err)
	}
	syncOK(t, p.server)
	if got, err := p.server.TryPhonePIN(p.phone, "123456"); err == nil || got.Right {
		t.Fatalf("with no PIN: %+v, %v", got, err)
	}
}

// A kakel stopped while it hashes the fifth wrong PIN has written its wait
// already: started again, the right PIN is told to wait too.
func TestAStopMidHashKeepsTheWait(t *testing.T) {
	p := newPINPhone(t)
	now := time.Now()
	clockAt(t, &now)
	for range PINTriesBeforeWait {
		try(t, p.server, p.phone, "000000")
	}
	// Stopped after the count is written, before the hash.
	pinCounted = func() bool { return false }
	t.Cleanup(func() { pinCounted = nil })
	if _, err := p.server.TryPhonePIN(p.phone, "000000"); !errors.Is(err, errPINStopped) {
		t.Fatalf("the stopped try: %v", err)
	}
	pinCounted = nil
	again, err := Open(p.server.Dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := try(t, again, p.phone, "123456"); got.Right || got.Wait != PINWait {
		t.Fatalf("after a restart: %+v", got)
	}
}

// A wait read from the file is never longer than the longest there is, so a
// clock set far back can't stretch it.
func TestAWaitIsNeverLongerThanTheLongest(t *testing.T) {
	p := newPINPhone(t)
	now := time.Now()
	clockAt(t, &now)
	for range PINTriesBeforeWait + 1 {
		try(t, p.server, p.phone, "000000")
	}
	// As if the clock went back a day after the wait was written.
	err := p.server.locked(func() error {
		counts, err := p.server.readPINs()
		if err != nil {
			return err
		}
		c := counts[p.phone]
		c.Until = now.Add(24 * time.Hour).UnixMilli()
		counts[p.phone] = c
		r, err := p.server.Roster()
		if err != nil {
			return err
		}
		return p.server.writePINs(r, counts)
	})
	if err != nil {
		t.Fatal(err)
	}
	got, err := p.server.PhonePIN(p.phone)
	if err != nil || got.Wait != PINWait {
		t.Fatalf("the wait: %+v, %v", got, err)
	}
	now = now.Add(PINWait)
	if got := try(t, p.server, p.phone, "123456"); !got.Right {
		t.Fatalf("after the longest wait: %+v", got)
	}
}

// Only a PIN that was hashed says it was tried: one that waits, or an empty
// one, wasn't.
func TestOnlyAHashedPINWasTried(t *testing.T) {
	p := newPINPhone(t)
	now := time.Now()
	clockAt(t, &now)
	if got := try(t, p.server, p.phone, ""); got.Tried {
		t.Fatalf("an empty PIN: %+v", got)
	}
	for range PINTriesBeforeWait + 1 {
		if got := try(t, p.server, p.phone, "000000"); !got.Tried || got.Right {
			t.Fatalf("a wrong PIN: %+v", got)
		}
	}
	if got := try(t, p.server, p.phone, "000000"); got.Tried || got.Wait == 0 {
		t.Fatalf("in the wait: %+v", got)
	}
}

// Unlock is a fresh start on every computer: the one that counted to the
// lock, and another that had counted wrong PINs of its own, wait and all.
func TestUnlockStartsEveryComputerAgain(t *testing.T) {
	p := newPINPhone(t)
	now := time.Now()
	clockAt(t, &now)
	// The server counts eight, and waits.
	for range PINTriesBeforeLock - 3 {
		try(t, p.server, p.phone, "000000")
		now = now.Add(time.Hour)
	}
	try(t, p.server, p.phone, "000000")
	if got, err := p.server.PhonePIN(p.phone); err != nil || got.Wait != PINWait || got.Left != 2 {
		t.Fatalf("the server after eight wrong PINs: %+v, %v", got, err)
	}
	// The laptop counts ten, and locks the phone.
	for range PINTriesBeforeLock {
		try(t, p.laptop, p.phone, "000000")
		now = now.Add(time.Hour)
	}
	syncOK(t, p.laptop)
	syncOK(t, p.server)
	if got := try(t, p.server, p.phone, "123456"); !got.Locked {
		t.Fatalf("the server, the phone locked: %+v", got)
	}
	if err := p.laptop.UnlockPhone(p.phone); err != nil {
		t.Fatal(err)
	}
	syncOK(t, p.laptop)
	syncOK(t, p.server)
	for _, m := range []*Member{p.laptop, p.server} {
		if got := try(t, m, p.phone, "000000"); got.Locked || got.Wait != 0 || got.Left != PINTriesBeforeLock-1 {
			t.Fatalf("unlocked, a wrong PIN: %+v, not a fresh start", got)
		}
	}
	// And once only: the count goes on from there, and the next lock
	// is cleared by the next Unlock alone.
	if got := try(t, p.server, p.phone, "000000"); got.Left != PINTriesBeforeLock-2 {
		t.Fatalf("the next wrong PIN after the Unlock: %+v", got)
	}
}

// A new PIN chosen by a browser that pairs, as with Forgot the PIN?, is a
// fresh start on every computer, as a new salt comes with it.
func TestAPairedPINStartsEveryComputerAgain(t *testing.T) {
	tr := startRelay(t)
	laptop, _, admin := create(t, tr)
	server := join(t, laptop, admin, network.RoleServer, "nas")
	ctx := ctxOf(t)
	homeWG(t, laptop, admin)
	home := rosterOf(t, laptop).Relays[0].Address
	p, err := laptop.AddPhoneWith(ctx, admin, network.NewID(), "pixel", wgPub(t), PhoneWith{Kakel: &network.PhoneKakel{All: true}, Hubs: []string{home}})
	if err != nil {
		t.Fatal(err)
	}
	at, _ := rosterOf(t, laptop).KakelHubOf(home)
	if err := laptop.PairPhoneBrowser(ctx, admin, p.ID, network.PhoneBrowser{Hub: at, Key: newBrowserKey(t), Browser: "Chrome", At: 1}, "123456"); err != nil {
		t.Fatal(err)
	}
	syncOK(t, server)
	now := time.Now()
	clockAt(t, &now)
	for range PINTriesBeforeWait + 1 {
		try(t, server, p.ID, "000000")
	}
	if got, err := server.PhonePIN(p.ID); err != nil || got.Wait != PINWait {
		t.Fatalf("the server after five wrong PINs: %+v, %v", got, err)
	}
	if err := laptop.PairPhoneBrowser(ctx, admin, p.ID, network.PhoneBrowser{Hub: at, Key: newBrowserKey(t), Browser: "Chrome", At: 2}, "975310"); err != nil {
		t.Fatal(err)
	}
	syncOK(t, server)
	if got := try(t, server, p.ID, "123456"); got.Right || got.Wait != 0 || got.Left != PINTriesBeforeLock-1 {
		t.Fatalf("the old PIN after the new one: %+v, not a fresh start", got)
	}
	if got := try(t, server, p.ID, "975310"); !got.Right {
		t.Fatalf("the new PIN: %+v", got)
	}
}

// A sign-in reads the count while another writes it: on Windows a file being
// replaced can't be opened for a moment, which is no reason to refuse the
// phone.
func TestTheCountIsReadWhileItIsReplaced(t *testing.T) {
	p := newPINPhone(t)
	srv := p.server
	try(t, srv, p.phone, "000000")
	wasRead := readFile
	t.Cleanup(func() { readFile = wasRead })
	busy := 0
	readFile = func(path string) ([]byte, error) {
		if filepath.Base(path) == phonePINsFile {
			if busy++; busy <= 2 {
				return nil, fs.ErrPermission
			}
		}
		return wasRead(path)
	}
	if got, err := srv.PhonePIN(p.phone); err != nil || got.Left != PINTriesBeforeLock-1 {
		t.Fatalf("while the file was busy: %+v, %v", got, err)
	}
	readFile = wasRead

	// And for real, each written while others read.
	r, err := srv.Roster()
	if err != nil {
		t.Fatal(err)
	}
	counts, err := srv.readPINs()
	if err != nil {
		t.Fatal(err)
	}
	stop := make(chan struct{})
	var wg sync.WaitGroup
	for range 3 {
		wg.Go(func() {
			for {
				select {
				case <-stop:
					return
				default:
				}
				if got, err := srv.PhonePIN(p.phone); err != nil || got.Left != PINTriesBeforeLock-1 {
					t.Errorf("read as it was written: %+v, %v", got, err)
					return
				}
			}
		})
	}
	for range 50 {
		if err := srv.writePINs(r, counts); err != nil {
			t.Errorf("written as it was read: %v", err)
			break
		}
	}
	close(stop)
	wg.Wait()
}
