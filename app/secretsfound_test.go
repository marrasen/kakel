package app

// Synced secrets: what reviewers found, each kept as a test.

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/marrasen/kakel/secrets"
)

// putOn saves a password with logins on a's vault directly, as Quick Connect's
// "Save this password" does, and lets the change go out.
func putOn(t *testing.T, a *app, it secrets.Item, value string) secrets.Item {
	t.Helper()
	v, err := a.vault()
	if err != nil {
		t.Fatal(err)
	}
	put, err := v.Put(it, value)
	if err != nil {
		t.Fatal(err)
	}
	a.showVault()
	a.secretsEdited()
	return put
}

// signInWith runs the saved-password step of a sign-in to login on a, as a
// connection does, and reports the password it got and whether the first-use
// question was put.
func signInWith(t *testing.T, a *app, login string, others ...*app) (pass string, asked bool) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	type got struct {
		pass    string
		refused bool
	}
	done := make(chan got, 1)
	go func() {
		p, r := asker{a: a}.savedPassword(ctx, login)
		done <- got{p, r}
	}()
	var out got
	finished := false
	waitAll(t, "the sign-in's password", func() bool {
		select {
		case out = <-done:
			finished = true
			return true
		default:
		}
		for _, q := range a.st.Asks {
			if strings.HasPrefix(q.Title, "Use the password ") {
				asked = true
				a.handle(AskAnswered{ID: q.ID, Yes: false})
			}
		}
		return false
	}, append(others, a)...)
	if !finished {
		t.Fatal("not finished")
	}
	return out.pass, asked
}

// A synced password whose login was saved on another computer as
// admin@Router.LAN asks before its first use here also at admin@router.lan:
// the item asked about is the one whose password the vault gives
// (Vault.LoginFor), which takes the host whatever its case.
func TestASyncedPasswordAsksBeforeItsFirstUseWhateverTheHostsCase(t *testing.T) {
	desk, lap := syncedPair(t)
	putOn(t, desk, secrets.Item{Name: "Router", User: "admin", Kind: secrets.Password, Logins: []string{"admin@Router.LAN"}}, "hunter2")
	waitAll(t, "the router's password on the laptop", func() bool { lap.secretsLook(); return hasItem(lap, "Router") }, desk, lap)
	id := itemOf(t, lap, "Router").ID
	if _, _, asks := lap.firstUse(id, ""); !asks {
		t.Fatal("the router's password came from the desktop and doesn't ask: the test is wrong")
	}
	// The control: the login as saved asks.
	if pass, asked := signInWith(t, lap, "admin@Router.LAN", desk); !asked || pass != "" {
		t.Fatalf("as saved: asked %v, got %q", asked, pass)
	}
	// The same host, as typed in lower case.
	pass, asked := signInWith(t, lap, "admin@router.lan", desk)
	if !asked {
		t.Errorf("signing in to admin@router.lan got %q from the desktop's password with no question", pass)
	}
}

// A password used here once still asks where another computer has since
// made it sign in somewhere else: the first use is per place.
func TestAnAddressAddedOnAnotherComputerAsksBeforeItGetsThePassword(t *testing.T) {
	desk, lap := syncedPair(t)
	it := putOn(t, desk, secrets.Item{Name: "Router", User: "admin", Kind: secrets.Password, Logins: []string{"admin@10.0.0.1"}}, "hunter2")
	waitAll(t, "the router's password on the laptop", func() bool { lap.secretsLook(); return hasItem(lap, "Router") }, desk, lap)
	lap.secretUsedAt(itemOf(t, lap, "Router").ID, "admin@10.0.0.1", false) // the user's yes, once
	v, err := desk.vault()
	if err != nil {
		t.Fatal(err)
	}
	it.Logins = append(it.Logins, "admin@10.0.0.30")
	if _, err := v.PutDetails(it); err != nil {
		t.Fatal(err)
	}
	desk.showVault()
	desk.secretsEdited()
	waitAll(t, "the new address on the laptop", func() bool {
		lap.secretsLook()
		return slices.Contains(itemOf(t, lap, "Router").Logins, "admin@10.0.0.30")
	}, desk, lap)
	pass, asked := signInWith(t, lap, "admin@10.0.0.30", desk)
	if !asked {
		t.Errorf("the address added on the desktop got %q with no question", pass)
	}
}

// An edit saved on a password that another computer removed meanwhile keeps
// what was typed: it is saved as a new one.
func TestAnEditOfAPasswordRemovedElsewhereKeepsWhatWasTyped(t *testing.T) {
	desk, lap := syncedPair(t)
	waitAll(t, "it synced", func() bool { return itemOf(t, desk, "Bank").Synced }, desk, lap)
	id := itemOf(t, lap, "Bank").ID
	// The laptop's user opens Edit, and meanwhile Bank is removed on the
	// desktop.
	desk.handle(RemoveSecret{ID: itemOf(t, desk, "Bank").ID})
	waitAll(t, "it gone on the desktop", func() bool { return !hasItem(desk, "Bank") }, desk, lap)
	waitAll(t, "it gone on the laptop", func() bool { desk.netKickAll(); lap.secretsLook(); return !hasItem(lap, "Bank") }, desk, lap)
	putNow(t, lap, PutSecret{ID: id, Name: "Bank", User: "robin", Kind: secrets.Password, Value: "typed-just-now", Was: "correct horse"})
	waitAll(t, "the save answered", func() bool {
		return lastSaid(lap, "Couldn't save the secret").Title != "" || hasItem(lap, "Bank")
	}, desk, lap)
	v, err := lap.vault()
	if err != nil {
		t.Fatal(err)
	}
	all, err := v.Everything()
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(all, func(e secrets.Export) bool { return e.Value == "typed-just-now" }) {
		t.Errorf("the value typed is lost; the laptop said %+v", lastSaid(lap, "Couldn't save the secret"))
	}
}

// A password kept on this computer only, with the others keeping their
// copies, was read by the laptop: removing the laptop lists it to change.
func TestTheListAfterARemovalHasWhatTheRemovedComputerKeptACopyOf(t *testing.T) {
	desk, lap := syncedPair(t)
	waitAll(t, "it synced", func() bool { return itemOf(t, desk, "Bank").Synced }, desk, lap)
	desk.handle(KeepSecretHere{ID: itemOf(t, desk, "Bank").ID, OthersKeep: true})
	waitAll(t, "it kept here", func() bool { return hasItem(desk, "Bank") && itemOf(t, desk, "Bank").Here }, desk, lap)
	waitAll(t, "the laptop keeps its copy", func() bool { lap.secretsLook(); return hasItem(lap, "Bank") }, desk, lap)
	name := lap.net.info.DeviceName
	q := removeClick(t, desk, lap.net.info.Device)
	desk.handle(asIs(q, "", nil, nil))
	told := answerAsk(t, name+" is removed from Home", AskAnswered{Yes: false}, desk, lap)
	c := desk.st.Secrets.Sync.Change
	if c == nil || c.Total == 0 {
		var news []string
		for _, n := range desk.st.Secrets.Sync.News {
			news = append(news, n.Text)
		}
		t.Errorf("the laptop had Bank's value, and the list is %+v; the question said %q; the lines say %q", c, told.Text, news)
	}
}

// After a restart, a password that came from another computer still asks
// before its first use here (the list of what came is on disk).
func TestFirstUseStillAsksAfterARestart(t *testing.T) {
	_, lap := syncedPair(t)
	id := itemOf(t, lap, "Bank").ID
	lap.sync.writes.wg.Wait()
	lap.sync.local, lap.sync.read = secretsLocal{}, false
	if _, _, asks := lap.firstUse(id, ""); !asks {
		t.Error("read again, the password from the desktop no longer asks")
	}
}

// Remove, and Keep on this computer only with its tick, reach the others at
// once: the record they put in the outbox is sent, not left for whatever
// syncs next.
func TestARemovalReachesTheOthersAtOnce(t *testing.T) {
	for _, how := range []string{"remove", "keep here, removing the others' copies"} {
		t.Run(how, func(t *testing.T) {
			desk, lap := syncedPair(t)
			waitAll(t, "it synced", func() bool { return itemOf(t, desk, "Bank").Synced }, desk, lap)
			id := itemOf(t, desk, "Bank").ID
			if how == "remove" {
				desk.handle(RemoveSecret{ID: id})
				waitAll(t, "it gone on the desktop", func() bool { return !hasItem(desk, "Bank") }, desk, lap)
			} else {
				desk.handle(KeepSecretHere{ID: id, OthersKeep: false})
				waitAll(t, "it kept here", func() bool { return hasItem(desk, "Bank") && itemOf(t, desk, "Bank").Here }, desk, lap)
			}
			deadline := time.Now().Add(15 * time.Second)
			for time.Now().Before(deadline) && hasItem(lap, "Bank") {
				lap.secretsLook()
				desk.secretsLook()
				pump(desk, lap)
				time.Sleep(200 * time.Millisecond)
				pump(desk, lap)
			}
			if hasItem(lap, "Bank") {
				t.Errorf("15 seconds on, Bank is still on the laptop; the desktop says %q, the laptop %q",
					desk.st.Secrets.Sync.Line, lap.st.Secrets.Sync.Line)
			}
		})
	}
}

// pump runs what the apps posted.
func pump(apps ...*app) {
	for i := 0; i < 200; i++ {
		ran := false
		for _, a := range apps {
			select {
			case f := <-a.events:
				f()
				ran = true
			default:
			}
		}
		if !ran {
			return
		}
	}
}

// Put Back reaches the laptop too.
func TestAPutBackReachesTheLaptop(t *testing.T) {
	desk, lap := syncedPair(t)
	waitAll(t, "it synced", func() bool { return itemOf(t, desk, "Bank").Synced }, desk, lap)
	desk.handle(RemoveSecret{ID: itemOf(t, desk, "Bank").ID})
	waitAll(t, "it gone on the desktop", func() bool { return !hasItem(desk, "Bank") }, desk, lap)
	waitAll(t, "it gone on the laptop", func() bool { desk.netKickAll(); lap.secretsLook(); return !hasItem(lap, "Bank") }, desk, lap)
	// The kicks above all done.
	for end := time.Now().Add(2 * time.Second); time.Now().Before(end); {
		pump(desk, lap)
		time.Sleep(50 * time.Millisecond)
	}
	desk.handle(ShowRecentlyDeleted{})
	waitAll(t, "it listed", func() bool { return len(desk.st.Secrets.Sync.Deleted) == 1 }, desk, lap)
	desk.handle(PutSecretBack{Record: desk.st.Secrets.Sync.Deleted[0].Record})
	waitAll(t, "it back on the desktop", func() bool { return hasItem(desk, "Bank") }, desk, lap)
	t.Logf("the desktop said %+v", lastSaid(desk, "is back"))
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) && !hasItem(lap, "Bank") {
		lap.secretsLook()
		desk.secretsLook()
		pump(desk, lap)
		time.Sleep(200 * time.Millisecond)
		pump(desk, lap)
	}
	if !hasItem(lap, "Bank") {
		t.Errorf("15 seconds on, Bank isn't back on the laptop; the desktop says %q", desk.st.Secrets.Sync.Line)
	}
}

// An edit form opened on the laptop before the desktop changed the same
// password: both values are kept, as two changes made apart are, and the
// desktop's isn't overwritten unseen.
func TestAnEditOpenWhileThePasswordChangesElsewhereKeepsBothValues(t *testing.T) {
	desk, lap := syncedPair(t)
	waitAll(t, "it synced", func() bool { return itemOf(t, desk, "Bank").Synced }, desk, lap)
	id := itemOf(t, lap, "Bank").ID
	// The laptop's user opens Edit on Bank, showing "correct horse".
	// Meanwhile, on the desktop:
	putNow(t, desk, PutSecret{ID: itemOf(t, desk, "Bank").ID, Name: "Bank", User: "robin", Kind: secrets.Password, Value: "saved-on-the-desktop"})
	lv, err := lap.vault()
	if err != nil {
		t.Fatal(err)
	}
	waitAll(t, "the desktop's value on the laptop", func() bool {
		lap.secretsLook()
		v, _ := lv.Peek(id)
		return v == "saved-on-the-desktop"
	}, desk, lap)
	// The laptop's user saves the dialog, with a value typed.
	putNow(t, lap, PutSecret{ID: id, Name: "Bank", User: "robin", Kind: secrets.Password, Value: "typed-on-the-laptop", Was: "correct horse"})
	waitAll(t, "the laptop's value on the desktop", func() bool {
		desk.secretsLook()
		dv, _ := desk.vault()
		all, _ := dv.Everything()
		return slices.ContainsFunc(all, func(e secrets.Export) bool { return e.Value == "typed-on-the-laptop" })
	}, desk, lap)
	for _, a := range []*app{desk, lap} {
		v, _ := a.vault()
		all, _ := v.Everything()
		if !slices.ContainsFunc(all, func(e secrets.Export) bool { return e.Value == "saved-on-the-desktop" }) {
			t.Errorf("%s: the desktop's value is gone, and nothing said so", a.net.info.DeviceName)
		}
	}
}

// An edit right after a removal is not held back: the removal's settling,
// which may send the edit too, is followed by a sync.
func TestAnEditRightAfterARemovalIsNotHeldBack(t *testing.T) {
	desk, lap := syncedPair(t)
	waitAll(t, "it synced", func() bool { return itemOf(t, desk, "Bank").Synced }, desk, lap)
	desk.handle(RemoveSecret{ID: itemOf(t, desk, "Bank").ID})
	waitAll(t, "it gone on the desktop", func() bool { return !hasItem(desk, "Bank") }, desk, lap)
	putOn(t, desk, secrets.Item{Name: "Mail", Kind: secrets.Password}, "m")
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) && (hasItem(lap, "Bank") || !hasItem(lap, "Mail")) {
		lap.secretsLook()
		desk.secretsLook()
		pump(desk, lap)
		time.Sleep(200 * time.Millisecond)
		pump(desk, lap)
	}
	dv, _ := desk.vault()
	dall, _ := dv.Everything()
	var dn []string
	for _, e := range dall {
		dn = append(dn, e.Name)
	}
	t.Logf("laptop: Bank %v, Mail %v; desktop vault %v; desk listed Bank %v", hasItem(lap, "Bank"), hasItem(lap, "Mail"), dn, hasItem(desk, "Bank"))
	if hasItem(lap, "Bank") {
		t.Error("Bank stays on the laptop")
	}
}
