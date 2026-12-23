package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/marrasen/kakel/netmember"
	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/secrets"
)

// vaultItem is the item id as the vault of a holds it.
func vaultItem(t *testing.T, a *app, id string) secrets.Item {
	t.Helper()
	v, err := a.vault()
	if err != nil {
		t.Fatal(err)
	}
	items, err := v.ItemsRead()
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(items, func(it secrets.Item) bool { return it.ID == id })
	if i < 0 {
		t.Fatalf("no item %s in the vault", id)
	}
	return items[i]
}

// asksAt says whether the item called name on a asks before its use at
// place, as a pick of it for a sign-in there does.
func asksAt(t *testing.T, a *app, name, place string) bool {
	t.Helper()
	_, _, asks := a.firstUseOf(vaultItem(t, a, itemOf(t, a, name).ID), place)
	return asks
}

// A password of this computer's own asks nowhere it goes, as Type, or
// picked for a server it has no login for yet: one here when syncing was
// turned on, one saved through the form, typed in a sign-in, a zip's, and
// one imported here.
func TestAPasswordOfThisComputersOwnAsksNowhereItGoes(t *testing.T) {
	desk, lap := syncedPair(t)
	putNow(t, desk, PutSecret{Name: "Mail", User: "robin", Kind: secrets.Password, Value: "m"})
	desk.keepZipPassword("Papers.zip", "in ~/Documents", "z1")
	desk.keepSignIns(&signIns{list: []signIn{{login: "robin@10.0.0.7", user: "robin", value: "typed"}}})
	csv := filepath.Join(t.TempDir(), "passwords.csv")
	if err := os.WriteFile(csv, []byte("name,url,username,password\nForum,https://forum.example,robin,f\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	desk.handle(ImportSecrets{Path: csv, Duplicates: KeepBoth})
	waitAll(t, "all of them listed", func() bool {
		return hasItem(desk, "Mail") && hasItem(desk, "Papers.zip") && hasItem(desk, "robin@10.0.0.7") && hasItem(desk, "Forum")
	}, desk, lap)
	for _, name := range []string{"Bank", "Mail", "Papers.zip", "robin@10.0.0.7", "Forum"} {
		if asksAt(t, desk, name, "") {
			t.Errorf("%s, the desktop's own, asks before Type there", name)
		}
		if asksAt(t, desk, name, "robin@10.0.0.9") {
			t.Errorf("%s, the desktop's own, asks \"the first time here\" picked for robin@10.0.0.9 there", name)
		}
	}
	// What came from the desktop is not the laptop's own.
	if !asksAt(t, lap, "Bank", "robin@10.0.0.9") || !asksAt(t, lap, "Bank", "") {
		t.Error("Bank, from the desktop, asks nothing on the laptop")
	}
}

// A password of this computer's own that another computer gives a new
// value asks again, that value; one it adds a login to asks at that login,
// and nowhere else.
func TestAnOwnPasswordAsksForWhatAnotherComputerChanged(t *testing.T) {
	desk, lap := syncedPair(t)
	putNow(t, desk, PutSecret{Name: "Mail", User: "robin", Kind: secrets.Password, Value: "m"})
	putNow(t, desk, PutSecret{Name: "Wiki", User: "admin", Kind: secrets.Password, Value: "w"})
	waitAll(t, "both on the laptop", func() bool { lap.secretsLook(); return hasItem(lap, "Mail") && hasItem(lap, "Wiki") }, desk, lap)
	// The laptop changes Mail's value, and adds a login to Wiki.
	putNow(t, lap, PutSecret{ID: itemOf(t, lap, "Mail").ID, Name: "Mail", User: "robin", Kind: secrets.Password, Value: "m2", Was: "m"})
	lv, _ := lap.vault()
	wiki := vaultItem(t, lap, itemOf(t, lap, "Wiki").ID)
	wiki.Logins = []string{"admin@10.0.0.40"}
	if _, err := lv.PutDetails(wiki); err != nil {
		t.Fatal(err)
	}
	lap.secretsEdited()
	dv, _ := desk.vault()
	waitAll(t, "both changes on the desktop", func() bool {
		lap.secretsLook()
		desk.secretsLook()
		v, _ := dv.Peek(itemOf(t, desk, "Mail").ID)
		return v == "m2" && len(itemOf(t, desk, "Wiki").Logins) == 1
	}, desk, lap)
	if !asksAt(t, desk, "Mail", "") || !asksAt(t, desk, "Mail", "robin@10.0.0.9") {
		t.Error("Mail's value from the laptop asks nothing on the desktop")
	}
	if !asksAt(t, desk, "Wiki", "admin@10.0.0.40") {
		t.Error("the login the laptop added to Wiki asks nothing on the desktop")
	}
	if asksAt(t, desk, "Wiki", "") || asksAt(t, desk, "Wiki", "robin@10.0.0.9") {
		t.Error("Wiki, the desktop's own, asks where the laptop added nothing")
	}
	// Changed here again, Mail is the desktop's own once more.
	putNow(t, desk, PutSecret{ID: itemOf(t, desk, "Mail").ID, Name: "Mail", User: "robin", Kind: secrets.Password, Value: "m3", Was: "m2"})
	if asksAt(t, desk, "Mail", "robin@10.0.0.9") {
		t.Error("Mail, changed on the desktop, asks there")
	}
}

// asAfterAStart makes a as it is after a start, and a secrets-used.json that
// never heard syncing is on, but for a note of a password of its own: what
// says syncing is on is the network's state on disk alone.
func asAfterAStart(t *testing.T, a *app) {
	t.Helper()
	a.sync.writes.wg.Wait()
	path, err := a.secretsUsedPath()
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(secretsUsed{Version: secretsUsedVersion, Items: map[string][]string{"saved-here-before": {"me@192.168.1.5"}}})
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
	a.sync.local, a.sync.read = secretsLocal{}, false
	a.sync.stand = netmember.SecretsStand{}
}

// syncedOnDisk says whether a's secrets-used.json says syncing is on.
func syncedOnDisk(t *testing.T, a *app) bool {
	t.Helper()
	u, err := a.secretsUsedNow()
	if err != nil {
		t.Fatal(err)
	}
	return u.Synced
}

// However this computer came to have the synced secrets, a password from
// another computer asks before the first look after a start, with
// secrets-used.json never told syncing is on; and the next settling tells it.
func TestAPasswordFromElsewhereAsksBeforeTheFirstLookHoweverTheSecretsCame(t *testing.T) {
	t.Run("turned on here", func(t *testing.T) {
		desk, lap := syncedPair(t)
		putNow(t, lap, PutSecret{Name: "Gym", Kind: secrets.Password, Value: "g"})
		waitAll(t, "Gym on the desktop", func() bool { desk.secretsLook(); return hasItem(desk, "Gym") }, desk, lap)
		waitAll(t, "looks done", func() bool { return !desk.sync.looking }, desk, lap)
		asAfterAStart(t, desk)
		if !asksAt(t, desk, "Gym", "robin@10.0.0.9") {
			t.Error("Gym, from the laptop, asks nothing before the first look")
		}
		waitAll(t, "a settling", func() bool { desk.secretsLook(); return syncedOnDisk(t, desk) }, desk, lap)
	})
	t.Run("given by another, with its code", func(t *testing.T) {
		desk, lap := syncedPair(t)
		waitAll(t, "looks done", func() bool { return !lap.sync.looking }, desk, lap)
		asAfterAStart(t, lap)
		if !asksAt(t, lap, "Bank", "robin@10.0.0.9") {
			t.Error("Bank, from the desktop, asks nothing before the first look")
		}
		waitAll(t, "a settling", func() bool { lap.secretsLook(); return syncedOnDisk(t, lap) }, desk, lap)
	})
	for _, how := range []string{"recovered with the sheet", "put back from a backup"} {
		t.Run(how, func(t *testing.T) {
			w := loseAll(t)
			w.desk.showVault()
			waitAll(t, "the desktop's secrets open", func() bool { return w.desk.st.Secrets.Open }, w.desk, w.box)
			putNow(t, w.desk, PutSecret{Name: "Bank", User: "robin", Kind: secrets.Password, Value: "correct horse"})
			turnOn(t, w.desk, w.box)
			waitAll(t, "the password synced to the hub", func() bool {
				if !w.desk.sync.looking {
					w.desk.secretsLook()
				}
				return w.desk.net.waiting == 0 && w.desk.sync.stand.Here && w.desk.st.Secrets.Sync.Count == 1
			}, w.desk, w.box)
			waitAll(t, "the server to hold a copy", func() bool {
				w.box.net.mu.Lock()
				defer w.box.net.mu.Unlock()
				held, _ := w.box.net.m.Store.RecordsOf(network.KindSecret)
				beside, _ := w.box.net.m.Store.Beside()
				return len(held)+len(beside) > 0
			}, w.desk, w.box)
			if how == "put back from a backup" {
				// The backup is of now, with the secrets on.
				w.file = filepath.Join(t.TempDir(), "now.kakelbackup")
				w.desk.handle(NetworkBackup{Path: w.file})
				waitAll(t, "the backup", func() bool { _, err := os.Stat(w.file); return err == nil }, w.desk, w.box)
			}
			w.die(t)
			a := w.fresh(t)
			// A computer that had kakel before, and a password saved in it.
			a.usedAt("saved-here-before", "me@192.168.1.5")
			a.showNetwork()
			if how == "put back from a backup" {
				a.handle(NetworkRecoverOpen{Path: w.file})
				waitFor(t, a, "the file", func() bool { return a.st.Network.Recover.File != "" })
				a.handle(NetworkRecover{Passphrase: recoverPass, Code: w.l.code.String()})
			} else {
				a.handle(NetworkRecover{Passphrase: recoverPass, Code: w.sheet})
			}
			waitAll(t, "the copy", func() bool { r := a.st.Network.Recover; return r.Ready || r.On && len(r.From) > 0 && r.From[0].Done }, a, w.box)
			w.signs(t, a, w.box)
			w.isBack(t, a)
			if !a.syncingHere() {
				t.Fatal("recovered, the network's state doesn't say this computer has the secrets")
			}
			asAfterAStart(t, a)
			synced := secrets.Item{ID: "from-the-lost-desktop", Name: "Bank", Kind: secrets.Password}
			if _, _, asks := a.firstUseOf(synced, "robin@10.0.0.9"); !asks {
				t.Error("before the first look, a password from the lost desktop asks nothing")
			}
			a.showVault()
			waitAll(t, "Bank here", func() bool {
				if !a.sync.looking {
					a.secretsLook()
				}
				return hasItem(a, "Bank")
			}, a, w.box)
			waitAll(t, "a settling", func() bool { return syncedOnDisk(t, a) }, a, w.box)
			asAfterAStart(t, a)
			if !asksAt(t, a, "Bank", "robin@10.0.0.9") {
				t.Error("Bank, from the lost desktop, asks nothing before the first look")
			}
		})
	}
	t.Run("never synced", func(t *testing.T) {
		a, _ := secretsApp(t)
		startVault(t, a)
		putNow(t, a, PutSecret{Name: "Mine", Kind: secrets.Password, Value: "x"})
		asAfterAStart(t, a)
		if asksAt(t, a, "Mine", "robin@10.0.0.9") {
			t.Error("with no network, a password asks")
		}
	})
}

// With two hubs, one that won't take a change and one that took it, the
// line says no hub didn't take it: the change reaches the others. With
// neither taking it, it says so.
func TestTheLineSaysAHubDidntTakeAChangeOnlyWhereNoneTookIt(t *testing.T) {
	a := &app{}
	a.net.relays = map[string]*netRelayHere{"one": {reached: true}, "two": {reached: true}, "down": {}}
	for _, c := range []struct {
		what  string
		owed  map[string]netmember.SecretsOwed
		aside int
	}{
		{"one set it aside, the other took it", map[string]netmember.SecretsOwed{"one": {Aside: []string{"r1"}}}, 0},
		{"one set it aside, the other has it waiting", map[string]netmember.SecretsOwed{"one": {Aside: []string{"r1"}}, "two": {Waiting: []string{"r1"}}}, 1},
		{"both set it aside", map[string]netmember.SecretsOwed{"one": {Aside: []string{"r1"}}, "two": {Aside: []string{"r1"}}}, 1},
		{"one set it aside, the other is down", map[string]netmember.SecretsOwed{"one": {Aside: []string{"r1"}}, "down": {Aside: []string{"r1"}}}, 0},
		{"two set aside on one, one taken by the other", map[string]netmember.SecretsOwed{"one": {Aside: []string{"r1", "r2"}}, "two": {Aside: []string{"r2"}}}, 1},
	} {
		a.net.secretsWaiting = c.owed
		if n := a.secretsSetAside(); n != c.aside {
			t.Errorf("%s: %d not taken, want %d", c.what, n, c.aside)
		}
	}
}

// A secrets-used.json from a newer kakel is left as it is: every synced
// password asks, and a yes holds while this kakel runs.
func TestAYesHoldsWhileThisKakelRunsWithANewerKakelsFile(t *testing.T) {
	desk, lap := syncedPair(t)
	_ = desk
	id := itemOf(t, lap, "Bank").ID
	up, _ := lap.secretsUsedPath()
	newer := []byte(`{"version":2,"synced":true,"what":"a newer kakel's"}`)
	if err := os.WriteFile(up, newer, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, asks := lap.firstUse(id, "robin@10.0.0.9"); !asks {
		t.Error("with a newer kakel's file, Bank asks nothing")
	}
	lap.usedAt(id, "robin@10.0.0.9")
	if _, _, asks := lap.firstUse(id, "robin@10.0.0.9"); asks {
		t.Error("with a newer kakel's file, a yes doesn't hold: Bank asks again at the same login")
	}
	if _, _, asks := lap.firstUse(id, "robin@10.0.0.10"); !asks {
		t.Error("a yes at one login lets Bank go at another")
	}
	if b, _ := os.ReadFile(up); string(b) != string(newer) {
		t.Errorf("the newer kakel's file was written over: %s", b)
	}
}

// A rename on another computer keeps a password used here at its login;
// a login it adds asks.
func TestARenameElsewhereKeepsAUseHereAndANewLoginAsks(t *testing.T) {
	desk, lap := syncedPair(t)
	putOn(t, desk, secrets.Item{Name: "Wiki", User: "admin", Kind: secrets.Password, Logins: []string{"admin@10.0.0.40"}}, "w")
	waitAll(t, "Wiki on the laptop", func() bool { lap.secretsLook(); return hasItem(lap, "Wiki") }, desk, lap)
	lap.usedAt(itemOf(t, lap, "Wiki").ID, "admin@10.0.0.40")
	w := itemOf(t, desk, "Wiki")
	dv, _ := desk.vault()
	if _, err := dv.PutDetails(secrets.Item{ID: w.ID, Name: "Wiki2", User: "admin", Kind: secrets.Password, Logins: []string{"admin@10.0.0.40", "admin@10.9.9.9"}}); err != nil {
		t.Fatal(err)
	}
	desk.showVault()
	desk.secretsEdited()
	waitAll(t, "Wiki2 on the laptop", func() bool {
		desk.secretsLook()
		lap.secretsLook()
		return hasItem(lap, "Wiki2") && len(itemOf(t, lap, "Wiki2").Logins) == 2
	}, desk, lap)
	waitAll(t, "looks done", func() bool { return !lap.sync.looking }, desk, lap)
	if _, asked := signInWith(t, lap, "admin@10.0.0.40", desk); asked {
		t.Error("renamed, Wiki asks again at the login it was used at")
	}
	if pass, asked := signInWith(t, lap, "admin@10.9.9.9", desk); !asked && pass != "" {
		t.Errorf("a login added on the desktop goes with no question: %q", pass)
	}
}

// A password used here, kept on this computer only, and synced again asks
// nothing.
func TestAPasswordUsedHereKeptHereAndSyncedAgainAsksNothing(t *testing.T) {
	desk, lap := syncedPair(t)
	putOn(t, desk, secrets.Item{Name: "Wiki", User: "admin", Kind: secrets.Password, Logins: []string{"admin@10.0.0.40"}}, "w")
	waitAll(t, "Wiki on the laptop", func() bool { lap.secretsLook(); return hasItem(lap, "Wiki") }, desk, lap)
	waitAll(t, "Wiki synced", func() bool { lap.secretsLook(); return itemOf(t, lap, "Wiki").Synced }, desk, lap)
	lap.usedAt(itemOf(t, lap, "Wiki").ID, "admin@10.0.0.40")
	waitAll(t, "looks done", func() bool { return !lap.sync.looking }, desk, lap)
	lap.handle(KeepSecretHere{ID: itemOf(t, lap, "Wiki").ID, OthersKeep: true})
	waitAll(t, "kept here", func() bool { lap.secretsLook(); return itemOf(t, lap, "Wiki").Here }, desk, lap)
	waitAll(t, "looks done", func() bool { return !lap.sync.looking }, desk, lap)
	lap.handle(LetSecretSync{ID: itemOf(t, lap, "Wiki").ID})
	waitAll(t, "synced again", func() bool { lap.secretsLook(); return !itemOf(t, lap, "Wiki").Here }, desk, lap)
	waitAll(t, "looks done", func() bool { return !lap.sync.looking }, desk, lap)
	if pass, asked := signInWith(t, lap, "admin@10.0.0.40", desk); asked {
		t.Errorf("Wiki, used here, asks again after Keep here and Sync again (got %q)", pass)
	}
}

// The laptop keeps its own Wiki, the others keeping their copies: on the
// desktop, where it was never used, Wiki asks.
func TestACopyKeptByTheOthersAsksWhereItWasNeverUsed(t *testing.T) {
	desk, lap := syncedPair(t)
	putNow(t, lap, PutSecret{Name: "Wiki", User: "admin", Kind: secrets.Password, Value: "w"})
	w := itemOf(t, lap, "Wiki")
	lv, _ := lap.vault()
	if _, err := lv.PutDetails(secrets.Item{ID: w.ID, Name: "Wiki", User: "admin", Kind: secrets.Password, Logins: []string{"admin@10.0.0.40"}}); err != nil {
		t.Fatal(err)
	}
	lap.showVault()
	lap.secretsEdited()
	waitAll(t, "Wiki on the desktop", func() bool {
		if !desk.sync.looking {
			desk.secretsLook()
		}
		return hasItem(desk, "Wiki") && len(itemOf(t, desk, "Wiki").Logins) == 1
	}, desk, lap)
	waitAll(t, "Wiki synced on the laptop", func() bool {
		if !lap.sync.looking {
			lap.secretsLook()
		}
		return itemOf(t, lap, "Wiki").Synced
	}, desk, lap)
	waitAll(t, "looks done", func() bool { return !lap.sync.looking }, desk, lap)
	lap.handle(KeepSecretHere{ID: itemOf(t, lap, "Wiki").ID, OthersKeep: true})
	waitAll(t, "kept on the laptop", func() bool {
		if !lap.sync.looking {
			lap.secretsLook()
		}
		return itemOf(t, lap, "Wiki").Here
	}, desk, lap)
	for end := time.Now().Add(3 * time.Second); time.Now().Before(end); {
		if !desk.sync.looking {
			desk.secretsLook()
		}
		pump(desk, lap)
		time.Sleep(200 * time.Millisecond)
	}
	waitAll(t, "looks done", func() bool { return !desk.sync.looking }, desk, lap)
	if pass, asked := signInWith(t, desk, "admin@10.0.0.40", lap); !asked && pass != "" {
		t.Errorf("the laptop's Wiki, never used on the desktop, gave %q there with no question", pass)
	}
}
