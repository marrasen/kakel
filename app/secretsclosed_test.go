package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/marrasen/kakel/internal/newfile"
	"github.com/marrasen/kakel/internal/testhome"
	"github.com/marrasen/kakel/netmember"
	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/relay"
	"github.com/marrasen/kakel/secrets"
)

// A hub that is reached, but refuses a new password (it has no room), sets
// it aside: the line never says "The same" while it holds it, and says the
// hub didn't take the change, as the hub's own row does.
func TestTheLineSaysTheHubDidntTakeAChangeItSetAside(t *testing.T) {
	desk, lap := syncedPair(t)
	waitAll(t, "the same at first", func() bool {
		desk.secretsLook()
		lap.secretsLook()
		return desk.st.Secrets.Sync.Tone == "good"
	}, desk, lap)
	var refusing atomic.Bool
	refusing.Store(true)
	t.Cleanup(netmember.SetPush(func(p relay.RecordPush, send func() error) error {
		if refusing.Load() && slices.ContainsFunc(p.Records, func(pr relay.PushedRecord) bool {
			return pr.Sealed.Kind == network.KindSecret && pr.Base == 0
		}) {
			return &relay.NetRefusedError{Status: http.StatusInsufficientStorage, NetRefused: relay.NetRefused{Why: "the hub has no room"}}
		}
		return send()
	}))
	putNow(t, desk, PutSecret{Name: "Gym", Kind: secrets.Password, Value: "g"})
	waitAllFor(t, 30*time.Second, "the line saying so", func() bool {
		desk.secretsLook()
		return strings.Contains(desk.st.Secrets.Sync.Line, "didn't take")
	}, desk, lap)
	for end := time.Now().Add(3 * time.Second); time.Now().Before(end); {
		desk.secretsLook()
		lap.secretsLook()
		pump(desk, lap)
		time.Sleep(100 * time.Millisecond)
		pump(desk, lap)
		if desk.st.Secrets.Sync.Tone == "good" && !hasItem(lap, "Gym") {
			t.Fatalf("the desktop's line says %q while the hub holds Gym aside", desk.st.Secrets.Sync.Line)
		}
	}
	if l := desk.st.Secrets.Sync.Line; l != "Not synced: the hub didn't take 1 change. See the Window Log." {
		t.Errorf("the line is %q", l)
	}
	if k := desk.st.Secrets.Sync.Kakels; slices.ContainsFunc(k, func(s SecretsKakel) bool { return strings.HasPrefix(s.Says, "Has the same") }) {
		t.Errorf("a kakel is said to be the same while the hub holds a change aside: %+v", k)
	}
}

// A second hub that is down, then comes back at its address with what it
// held: the line goes back to "The same", not "Syncing" for ever.
func TestTheLineIsTheSameAgainWhenAHubThatWasDownComesBack(t *testing.T) {
	desk, lap := syncedPair(t)
	dir := testhome.Dir(t)
	claim, err := relay.NewNetworkClaim(dir)
	if err != nil {
		t.Fatal(err)
	}
	second, err := relay.NewNetworkServer(dir)
	if err != nil {
		t.Fatal(err)
	}
	pl, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = second.Serve(pl) }()
	addr, fp := pl.Addr().String(), relay.Fingerprint(second.Pin())
	added := desk.st.Network.RelaysAdded
	desk.handle(NetworkRelayAdd{Relay: addr, Fingerprint: fp, Claim: claim})
	waitAll(t, "the second hub on the roster", func() bool { return desk.st.Network.RelaysAdded > added }, desk, lap)
	waitAll(t, "both on the second hub", func() bool { return reachedOn(desk, addr) && reachedOn(lap, addr) }, desk, lap)
	_ = second.Close()
	waitAll(t, "the second hub lost", func() bool { return !reachedOn(desk, addr) && !reachedOn(lap, addr) }, desk, lap)
	putNow(t, desk, PutSecret{ID: itemOf(t, desk, "Bank").ID, Name: "Bank", User: "robin", Kind: secrets.Password, Value: "new value", Was: "correct horse"})
	lv, _ := lap.vault()
	waitAll(t, "the new value on the laptop", func() bool {
		lap.secretsLook()
		v, _ := lv.Peek(itemOf(t, lap, "Bank").ID)
		return v == "new value"
	}, desk, lap)
	waitAll(t, "the same on the desktop with the second hub down", func() bool { desk.secretsLook(); return desk.st.Secrets.Sync.Tone == "good" }, desk, lap)
	back, err := relay.NewNetworkServer(dir)
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		t.Skipf("the address is taken: %v", err)
	}
	go func() { _ = back.Serve(ln) }()
	t.Cleanup(func() { _ = back.Close() })
	waitAllFor(t, 90*time.Second, "the second hub back", func() bool { return reachedOn(desk, addr) }, desk, lap)
	waitAllFor(t, 40*time.Second, "the same again", func() bool {
		return desk.st.Secrets.Sync.Tone == "good" && len(desk.net.secretsWaiting[addr].Waiting)+len(desk.net.secretsWaiting[addr].Aside) == 0
	}, desk, lap)
}

// An item removed before a computer was removed, which that computer could
// read, is on the list of what to change under Recently deleted. Put Back
// keeps it on the list, now under its own name.
func TestAnItemPutBackStaysOnTheListOfWhatToChange(t *testing.T) {
	desk, lap := syncedPair(t)
	putOn(t, desk, secrets.Item{Name: "Old", Kind: secrets.Password}, "o")
	waitAll(t, "it synced", func() bool { return hasItem(desk, "Old") && itemOf(t, desk, "Old").Synced }, desk, lap)
	waitAll(t, "Old on the laptop", func() bool { lap.secretsLook(); return hasItem(lap, "Old") }, desk, lap)
	desk.handle(RemoveSecret{ID: itemOf(t, desk, "Old").ID})
	waitAll(t, "it removed", func() bool { return !hasItem(desk, "Old") }, desk, lap)
	time.Sleep(10 * time.Millisecond)
	desk.secretsCouldRead("robin-laptop")
	answerAsk(t, "robin-laptop is removed from "+netName(desk.net.info), AskAnswered{}, desk, lap)
	listed := func() []ChangeItem {
		if c := desk.st.Secrets.Sync.Change; c != nil {
			return c.Items
		}
		return nil
	}
	waitAll(t, "Old on the list", func() bool {
		return slices.ContainsFunc(listed(), func(it ChangeItem) bool { return it.Name == "Old" && it.About == "Recently deleted" })
	}, desk, lap)
	i := slices.IndexFunc(desk.sync.deleted, func(d DeletedItem) bool { return d.Name == "Old" })
	desk.handle(PutSecretBack{Record: desk.sync.deleted[i].Record})
	waitAll(t, "Old back", func() bool { return hasItem(desk, "Old") }, desk, lap)
	id := itemOf(t, desk, "Old").ID
	waitAll(t, "Old on the list under its own name", func() bool {
		desk.secretsSyncShown()
		return slices.ContainsFunc(listed(), func(it ChangeItem) bool { return it.Name == "Old" && it.ID == id && !it.Gone })
	}, desk, lap)
	if n := len(slices.DeleteFunc(slices.Clone(listed()), func(it ChangeItem) bool { return it.Name != "Old" })); n != 1 {
		t.Errorf("Old is on the list %d times: %+v", n, listed())
	}
}

// A second removal after a restart, with an item changed and then removed
// between the two: nothing stays ticked, and what was removed is listed.
func TestASecondRemovalAfterARestartListsWhatWasRemovedBetween(t *testing.T) {
	desk, lap := syncedPair(t)
	putOn(t, desk, secrets.Item{Name: "Gym", Kind: secrets.Password}, "g")
	putOn(t, desk, secrets.Item{Name: "Mail", Kind: secrets.Password}, "m")
	waitAll(t, "Gym synced", func() bool {
		return hasItem(desk, "Gym") && itemOf(t, desk, "Gym").Synced && hasItem(desk, "Mail") && itemOf(t, desk, "Mail").Synced
	}, desk, lap)
	desk.secretsCouldRead("robin-laptop")
	answerAsk(t, "robin-laptop is removed from "+netName(desk.net.info), AskAnswered{}, desk, lap)
	putNow(t, desk, PutSecret{ID: itemOf(t, desk, "Bank").ID, Name: "Bank", User: "robin", Kind: secrets.Password, Value: "nv", Was: "correct horse"})
	putNow(t, desk, PutSecret{ID: itemOf(t, desk, "Gym").ID, Name: "Gym", Kind: secrets.Password, Value: "g2", Was: "g"})
	waitAll(t, "both ticked", func() bool {
		desk.secretsSyncShown()
		c := desk.st.Secrets.Sync.Change
		return c != nil && c.Ticked == 2
	}, desk, lap)
	desk.handle(RemoveSecret{ID: itemOf(t, desk, "Gym").ID})
	waitAll(t, "Gym removed", func() bool { return !hasItem(desk, "Gym") }, desk, lap)
	waitAll(t, "Gym under Recently deleted", func() bool {
		desk.recentlyDeleted()
		return slices.ContainsFunc(desk.sync.deleted, func(d DeletedItem) bool { return d.Name == "Gym" })
	}, desk, lap)
	time.Sleep(10 * time.Millisecond)
	desk.sync.writes.wg.Wait()
	desk.sync.local, desk.sync.read = secretsLocal{}, false
	desk.secretsCouldRead("robin-office")
	answerAsk(t, "robin-office is removed from "+netName(desk.net.info), AskAnswered{}, desk, lap)
	c := desk.st.Secrets.Sync.Change
	if c == nil {
		t.Fatal("no list")
	}
	for _, it := range c.Items {
		if it.Ticked {
			t.Errorf("%s stays ticked after the second removal: %+v", it.Name, it)
		}
	}
	if !slices.ContainsFunc(c.Items, func(it ChangeItem) bool { return it.Name == "Gym" && it.Gone }) {
		t.Errorf("Gym, changed then removed between the two, is not on the list: %+v", c)
	}
	if c.Device != "robin-laptop and robin-office" {
		t.Errorf("the list is of %q", c.Device)
	}
}

// Another kakel on the same vault (kakel -serve beside the window, or
// KAKEL_ALONE=1) saves its own secrets-sync.json, read before a password
// was used here: what was noted of that use stays, and so does what each
// noted at once.
func TestAnotherKakelOnTheSameVaultKeepsWhatWasNotedOfAFirstUse(t *testing.T) {
	desk, lap := syncedPair(t)
	id := itemOf(t, lap, "Bank").ID
	lap.sync.writes.wg.Wait()
	if _, _, asks := lap.firstUse(id, ""); !asks {
		t.Fatal("Bank, from the desktop, doesn't ask at all")
	}
	lap.usedAt(id)
	path, err := lap.secretsLocalPath()
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.MarshalIndent(secretsLocal{}, "", "  ")
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
	lap.sync.local, lap.sync.read = secretsLocal{}, false
	if _, _, asks := lap.firstUse(id, ""); asks {
		t.Errorf("after the other kakel's save, Bank, used here, asks again before its use (desk %s)", desk.net.info.DeviceName)
	}
	// Both note at once: neither writes the other's note away.
	other := &app{secretsAt: lap.secretsAt}
	var wg sync.WaitGroup
	for i := range 20 {
		wg.Add(2)
		go func() { defer wg.Done(); lap.usedAt(id, "robin@10.0.0."+itoa(i)) }()
		go func() { defer wg.Done(); other.usedAt("other-"+itoa(i), "robin@10.0.1."+itoa(i)) }()
	}
	wg.Wait()
	u, err := lap.secretsUsedNow()
	if err != nil {
		t.Fatal(err)
	}
	if n := len(u.Items[id]); n != 20 {
		t.Errorf("of 20 places noted for Bank, %d are on the disk", n)
	}
	for i := range 20 {
		if _, ok := u.Items["other-"+itoa(i)]; !ok {
			t.Errorf("the other kakel's note %d was written away", i)
		}
	}
}

// A note that can't be written, as the disk is full or kakel quits, lets
// nothing go: the password asks again before its next use, and says so in
// the log. A file half written is begun again with the next yes.
func TestAPasswordWhoseNoteWasLostAsksAgain(t *testing.T) {
	desk, lap := syncedPair(t)
	_ = desk
	id := itemOf(t, lap, "Bank").ID
	path, err := lap.secretsUsedPath()
	if err != nil {
		t.Fatal(err)
	}
	// A note half written as kakel quit: what is on the disk can't be read.
	putUsedFile(t, lap, []byte(`{"version":1,"synced":true,"items":{"`+id))
	if _, _, asks := lap.firstUse(id, ""); !asks {
		t.Error("with the notes file unreadable, Bank asks nothing")
	}
	lap.usedAt(id)
	if _, _, asks := lap.firstUse(id, ""); asks {
		t.Error("a yes over a file half written doesn't hold")
	}
	if _, _, asks := lap.firstUse(id, "robin@10.0.0.9"); !asks {
		t.Error("begun again, the file lets Bank go at a login never said yes to")
	}
	// A disk that takes nothing: every write of the file fails.
	putUsedFile(t, lap, []byte(`{"version":1,"synced":true}`))
	was := newfile.Step
	t.Cleanup(func() { newfile.Step = was })
	newfile.Step = func(at string) error {
		if at == path {
			return errors.New("the disk is full")
		}
		return was(at)
	}
	lap.usedAt(id)
	newfile.Step = was
	if _, _, asks := lap.firstUse(id, ""); !asks {
		t.Error("a note the disk didn't take lets Bank go")
	}
}

// A notes file that can't be read for the moment, as another process holds
// it, is an error: it isn't begun again, and every note it holds stays.
func TestANotesFileThatCantBeReadKeepsItsNotes(t *testing.T) {
	desk, lap := syncedPair(t)
	_ = desk
	bank := itemOf(t, lap, "Bank").ID
	path, err := lap.secretsUsedPath()
	if err != nil {
		t.Fatal(err)
	}
	lap.usedAt(bank, "robin@10.0.0.9")
	was := readUsedFile
	t.Cleanup(func() { readUsedFile = was })
	readUsedFile = func(at string) ([]byte, error) {
		if at == path {
			// As Windows says it, past the tries again.
			return nil, fmt.Errorf("open %s: the process cannot access the file because it is being used by another process", at)
		}
		return was(at)
	}
	if err := lap.noteUsed(func(u *secretsUsed) { u.Own = map[string]bool{"other": true} }); err == nil {
		t.Error("a note over a file that couldn't be read says it was written")
	}
	if _, _, asks := lap.firstUse(bank, "robin@10.0.0.9"); !asks {
		t.Error("with the file unreadable, Bank asks nothing")
	}
	readUsedFile = was
	if _, _, asks := lap.firstUse(bank, "robin@10.0.0.9"); asks {
		t.Error("the yes to Bank was lost to a file that couldn't be read for a moment")
	}
}

// A read and a write of the notes file at once, in this kakel and with the
// file held open elsewhere for moments as a virus scanner holds it, all go
// through: on Windows none fails as the other has the file open.
func TestTheNotesFileReadAndWrittenAtOnceLosesNothing(t *testing.T) {
	desk, lap := syncedPair(t)
	_ = desk
	path, err := lap.secretsUsedPath()
	if err != nil {
		t.Fatal(err)
	}
	lap.usedAt("first")
	stop := make(chan struct{})
	var held sync.WaitGroup
	held.Go(func() {
		for {
			select {
			case <-stop:
				return
			default:
			}
			if f, err := os.Open(path); err == nil {
				time.Sleep(time.Millisecond)
				_ = f.Close()
			}
			time.Sleep(10 * time.Millisecond)
		}
	})
	const n = 40
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() {
			if err := lap.noteUsed(func(u *secretsUsed) {
				if u.Items == nil {
					u.Items = map[string][]string{}
				}
				u.Items["n-"+itoa(i)] = []string{}
			}); err != nil {
				t.Errorf("note %d: %v", i, err)
			}
		})
		wg.Go(func() {
			if _, err := lap.secretsUsedNow(); err != nil {
				t.Errorf("a read as the file was written: %v", err)
			}
		})
	}
	wg.Wait()
	close(stop)
	held.Wait()
	u, err := lap.secretsUsedNow()
	if err != nil {
		t.Fatal(err)
	}
	for i := range n {
		if _, ok := u.Items["n-"+itoa(i)]; !ok {
			t.Errorf("note %d is not on the disk", i)
		}
	}
	if _, ok := u.Items["first"]; !ok {
		t.Error("the note before is not on the disk")
	}
}

// putUsedFile puts raw at a's secrets-used.json the way the app writes it:
// under its lock, as no read of this kakel has it open.
func putUsedFile(t *testing.T, a *app, raw []byte) {
	t.Helper()
	path, err := a.secretsUsedPath()
	if err != nil {
		t.Fatal(err)
	}
	usedMu.Lock()
	defer usedMu.Unlock()
	unlock, err := lockUsed(path + ".lock")
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	r, err := newfile.Prepare(path, raw, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	usedFile.Lock()
	defer usedFile.Unlock()
	if err := r.Put(); err != nil {
		t.Fatal(err)
	}
}

// What was used here is on this computer's disk: after a restart, it still
// asks nothing, and what came from elsewhere still asks.
func TestAPasswordUsedHereStillAsksNothingAfterARestart(t *testing.T) {
	desk, lap := syncedPair(t)
	putOn(t, desk, secrets.Item{Name: "Wiki", User: "admin", Kind: secrets.Password, Logins: []string{"admin@10.0.0.40"}}, "w")
	waitAll(t, "Wiki on the laptop", func() bool { lap.secretsLook(); return hasItem(lap, "Wiki") }, desk, lap)
	bank, wiki := itemOf(t, lap, "Bank").ID, itemOf(t, lap, "Wiki").ID
	lap.usedAt(bank)
	lap.sync.writes.wg.Wait()
	lap.sync.local, lap.sync.read = secretsLocal{}, false
	if _, _, asks := lap.firstUse(bank, ""); asks {
		t.Error("after a restart, Bank, typed here, asks again")
	}
	if _, _, asks := lap.firstUse(wiki, "admin@10.0.0.40"); !asks {
		t.Error("after a restart, Wiki, from the desktop, asks nothing")
	}
}

// Passwords that were here before syncing was turned on, on this computer,
// ask nothing, nor do those saved here since; turned off and on again, what
// came meanwhile still asks.
func TestPasswordsFromBeforeSyncingWasTurnedOnAskNothing(t *testing.T) {
	desk, lap := syncedPair(t)
	if _, _, asks := desk.firstUse(itemOf(t, desk, "Bank").ID, ""); asks {
		t.Error("Bank, saved on the desktop before syncing, asks before its use there")
	}
	putNow(t, desk, PutSecret{Name: "Mail", User: "robin", Kind: secrets.Password, Value: "m"})
	if _, _, asks := desk.firstUse(itemOf(t, desk, "Mail").ID, ""); asks {
		t.Error("Mail, saved on the desktop, asks before its use there")
	}
	putOn(t, lap, secrets.Item{Name: "Gym", Kind: secrets.Password}, "g")
	waitAll(t, "Gym on the desktop", func() bool { desk.secretsLook(); return hasItem(desk, "Gym") }, desk, lap)
	gym := itemOf(t, desk, "Gym").ID
	v, _ := desk.vault()
	if err := desk.usedTurningOn(v); err != nil {
		t.Fatal(err)
	}
	if _, _, asks := desk.firstUse(gym, ""); !asks {
		t.Error("turned on again, Gym, from the laptop, asks nothing")
	}
}

// A password saved on another computer is in the vault file once a settling
// here wrote it, before the list on screen is read again: a sign-in then
// asks before it uses it.
func TestANewPasswordAsksBeforeTheListIsReadAgain(t *testing.T) {
	desk, lap := syncedPair(t)
	waitAll(t, "the laptop's looks done", func() bool { return !lap.sync.looking }, desk, lap)
	lap.sync.looking = true // no look of its own runs meanwhile
	putOn(t, desk, secrets.Item{Name: "Wiki", User: "admin", Kind: secrets.Password, Logins: []string{"admin@10.0.0.40"}}, "w")
	for end := time.Now().Add(3 * time.Second); time.Now().Before(end); {
		lap.netKickAll()
		pump(desk, lap)
		time.Sleep(100 * time.Millisecond)
	}
	v, err := lap.vault()
	if err != nil {
		t.Fatal(err)
	}
	u, err := lap.netUnlocked(v, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := lap.net.m.SettleSecrets(u, lap.syncFile(v)); err != nil {
		t.Fatal(err)
	}
	// Wiki may be in the list by now, or not: either way it asks.
	pass, asked := signInWith(t, lap, "admin@10.0.0.40", desk)
	if !asked && pass != "" {
		t.Errorf("Wiki, saved on the desktop, gave %q with no question (in the list: %v)", pass, hasItem(lap, "Wiki"))
	}
}

// This computer's own password, removed and put back here, asks nothing
// before its use here.
func TestAnOwnPasswordPutBackAsksNothing(t *testing.T) {
	desk, lap := syncedPair(t)
	putOn(t, lap, secrets.Item{Name: "Wiki", User: "admin", Kind: secrets.Password, Logins: []string{"admin@10.0.0.40"}}, "w")
	waitAll(t, "Wiki on the desktop", func() bool { desk.secretsLook(); return hasItem(desk, "Wiki") }, desk, lap)
	desk.usedAt(itemOf(t, desk, "Wiki").ID, "admin@10.0.0.40") // typed here
	waitAll(t, "Wiki synced", func() bool { desk.secretsLook(); return itemOf(t, desk, "Wiki").Synced }, desk, lap)
	waitAll(t, "the desktop's looks done", func() bool { return !desk.sync.looking }, desk, lap)
	desk.handle(RemoveSecret{ID: itemOf(t, desk, "Wiki").ID})
	waitAll(t, "Wiki gone", func() bool { return !hasItem(desk, "Wiki") }, desk, lap)
	waitAll(t, "Wiki under Recently deleted", func() bool {
		desk.recentlyDeleted()
		return slices.ContainsFunc(desk.sync.deleted, func(d DeletedItem) bool { return d.Name == "Wiki" })
	}, desk, lap)
	i := slices.IndexFunc(desk.sync.deleted, func(d DeletedItem) bool { return d.Name == "Wiki" })
	desk.handle(PutSecretBack{Record: desk.sync.deleted[i].Record})
	waitAll(t, "Wiki back", func() bool { desk.secretsLook(); return hasItem(desk, "Wiki") }, desk, lap)
	waitAll(t, "the desktop's looks done", func() bool { return !desk.sync.looking }, desk, lap)
	if pass, asked := signInWith(t, desk, "admin@10.0.0.40", lap); asked {
		t.Errorf("Wiki, typed on this computer, asks before its use here after a Put Back here (got %q)", pass)
	}
}

// An edit that meets a change every time it is saved loses nothing: the
// form comes back with what was typed, and says why.
func TestAnEditThatMeetsAChangeEveryTimeKeepsWhatWasTyped(t *testing.T) {
	desk, lap := syncPair(t)
	_ = lap
	was := putSecretTry
	t.Cleanup(func() { putSecretTry = was })
	putSecretTry = func(*secrets.Vault, PutSecret, string, func(...secrets.Item)) (func(a *app), error) {
		return nil, secrets.ErrVaultChanged
	}
	it := itemOf(t, desk, "Bank")
	before := len(desk.st.Notices)
	putNow(t, desk, PutSecret{ID: it.ID, Name: "Bank", User: "robin", Kind: secrets.Password, Value: "typed", Was: "correct horse"})
	for _, n := range desk.st.Notices[before:] {
		t.Errorf("a notice %q: %q", n.Title, n.Body)
	}
	e := desk.secretEditing
	if len(e) != 1 {
		t.Fatalf("the form isn't open again: %+v", e)
	}
	if e[0].Value != "typed" || e[0].Was != "correct horse" || e[0].Item.ID != it.ID || e[0].Item.Name != "Bank" || e[0].Item.User != "robin" {
		t.Errorf("the form comes back with %+v", e[0])
	}
	if !strings.Contains(e[0].Again, "What you typed is still here") {
		t.Errorf("the form says %q", e[0].Again)
	}
}

// A list of Recently deleted asked for while Remove writes waits for both
// its writes: it never finds the item gone from the vault file and not yet
// in Recently deleted.
func TestRecentlyDeletedWaitsForARemovalToFinish(t *testing.T) {
	desk, lap := syncPair(t)
	turnOn(t, desk, lap)
	waitAll(t, "it synced", func() bool { return itemOf(t, desk, "Bank").Synced }, desk, lap)
	v, _ := desk.vault()
	u, err := desk.netUnlocked(v, false)
	if err != nil {
		t.Fatal(err)
	}
	f := &listingFile{syncFile: desk.syncFile(v), m: desk.net.m, u: u, seen: make(chan int, 4)}
	if _, err := desk.net.m.RemoveSecret(u, f, itemOf(t, desk, "Bank").ID); err != nil {
		t.Fatal(err)
	}
	select {
	case n := <-f.seen:
		if n != 1 {
			t.Errorf("listed between the vault file's write and the record's, Recently deleted has %d items", n)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("no list came")
	}
}

// listingFile is a SecretsFile that, once a removal is written to the vault
// file, asks for Recently deleted right then, as a click on it would.
type listingFile struct {
	*syncFile
	m    *netmember.Member
	u    netmember.Unlocked
	once sync.Once
	seen chan int
}

func (f *listingFile) ApplySync(saves uint64, c secrets.SyncChange) error {
	err := f.syncFile.ApplySync(saves, c)
	if err == nil && len(c.Remove) > 0 {
		f.once.Do(func() {
			go func() {
				list, _ := f.m.RecentlyDeleted(f.u, f.syncFile.Vault)
				f.seen <- len(list)
			}()
		})
	}
	return err
}

// A computer given the key since the desktop last looked, removed, still
// leaves the list: who could read is the roster's, not what the look saw.
func TestAComputerGivenTheKeySinceTheLastLookLeavesTheList(t *testing.T) {
	desk, lap := syncedPair(t)
	waitAll(t, "it synced", func() bool { return itemOf(t, desk, "Bank").Synced }, desk, lap)
	// As before the laptop's key, the page's roster too.
	desk.sync.stand.Readers = []string{desk.net.info.Device}
	old, sec := *desk.net.roster, *desk.net.roster.Secrets
	sec.Readers = slices.DeleteFunc(slices.Clone(sec.Readers), func(rd network.SecretsReader) bool { return rd.Device != desk.net.info.Device })
	old.Secrets = &sec
	desk.net.roster = &old
	name := lap.net.info.DeviceName
	q := removeClick(t, desk, lap.net.info.Device)
	desk.handle(asIs(q, "", nil, nil))
	answerAsk(t, name+" is removed from Home", AskAnswered{Yes: false}, desk, lap)
	if c := desk.st.Secrets.Sync.Change; c == nil || c.Total == 0 {
		t.Errorf("the laptop could read Bank, and the list is %+v", c)
	}
}
