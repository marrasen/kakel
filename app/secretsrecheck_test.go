package app

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/marrasen/kakel/secrets"
)

// A login another computer adds to a password reaches this computer's
// vault file through the settling of a Remove (or Keep here, Sync again, Put
// Back) made here, rather than through a look. Only a look notes the logins
// that came (secretsLookOff compares the file before and after its own
// settling), so the new login is never noted, and the password goes there
// with no question.
func TestALoginSettledByARemovalHereAsksBeforeItsFirstUse(t *testing.T) {
	desk, lap := syncedPair(t)
	it := putOn(t, desk, secrets.Item{Name: "Router", User: "admin", Kind: secrets.Password, Logins: []string{"admin@10.0.0.1"}}, "hunter2")
	putOn(t, desk, secrets.Item{Name: "Mail", Kind: secrets.Password}, "m")
	waitAll(t, "both on the laptop", func() bool { lap.secretsLook(); return hasItem(lap, "Router") && hasItem(lap, "Mail") }, desk, lap)
	waitAll(t, "the laptop's looks done", func() bool { return !lap.sync.looking }, desk, lap)
	lap.secretUsedAt(itemOf(t, lap, "Router").ID, "admin@10.0.0.1", false) // the user's yes, once

	// A look on the laptop is under way (as one is, often): the next waits.
	lap.sync.looking = true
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
	// The desktop's record reaches the laptop's store.
	for end := time.Now().Add(3 * time.Second); time.Now().Before(end); {
		lap.netKickAll()
		pump(desk, lap)
		time.Sleep(100 * time.Millisecond)
	}
	// The user removes Mail on the laptop: its settling takes in the new login.
	lap.handle(RemoveSecret{ID: itemOf(t, lap, "Mail").ID})
	waitAll(t, "Mail gone on the laptop", func() bool { return !hasItem(lap, "Mail") }, desk, lap)
	lv, _ := lap.vault()
	items, _ := lv.ItemsRead()
	i := slices.IndexFunc(items, func(x secrets.Item) bool { return x.Name == "Router" })
	if i < 0 || !slices.Contains(items[i].Logins, "admin@10.0.0.30") {
		t.Skipf("the removal's settling didn't bring the login: %+v", items)
	}
	// The look runs now.
	lap.sync.looking, lap.sync.again = false, false
	lap.secretsLook()
	waitAll(t, "the look done", func() bool { return !lap.sync.looking }, desk, lap)
	pass, asked := signInWith(t, lap, "admin@10.0.0.30", desk)
	if !asked {
		t.Errorf("the address added on the desktop got %q with no question (places noted %v)", pass, lap.sync.local.Places)
	}
}

// A second removal adds to the list, and "what was ticked off stays
// ticked". But an item changed after the first removal was synced, with its
// new value, to the computer removed second: that value it could read, and
// the list says it needs nothing.
func TestASecondRemovalUnticksWhatTheSecondComputerCouldRead(t *testing.T) {
	desk, office, lap := syncTrio(t)
	all := []*app{desk, office, lap}
	// The laptop is let in too.
	lap.handle(SecretsSyncOn{})
	waitAll(t, "asked", func() bool {
		desk.secretsLook()
		return asksAbout(desk, lap).ID != 0 && lap.st.Secrets.Sync.Words != ""
	}, all...)
	desk.handle(rightWords(asksAbout(desk, lap), lap))
	waitAll(t, "Bank on the laptop", func() bool { return hasItem(lap, "Bank") }, all...)
	waitAll(t, "the office closes its question", func() bool { office.secretsLook(); return asksAbout(office, lap).ID == 0 }, all...)

	putNow(t, desk, PutSecret{Name: "Mail", Kind: secrets.Password, Value: "m"})
	waitAll(t, "Mail on the laptop", func() bool { lap.secretsLook(); return hasItem(lap, "Mail") }, all...)
	// The laptop is stolen: removed. The list has Bank.
	desk.secretsCouldReadAs([]removedKakel{{ID: lap.net.info.Device, Name: lap.net.info.DeviceName}})
	answerAsk(t, lap.net.info.DeviceName+" is removed from "+netName(desk.net.info), AskAnswered{}, desk, office)
	t.Logf("after the first: %+v", desk.st.Secrets.Sync.Change)
	// Bank changed on the desktop: ticked off, and the new value syncs to
	// the office.
	putNow(t, desk, PutSecret{ID: itemOf(t, desk, "Bank").ID, Name: "Bank", User: "robin", Kind: secrets.Password, Value: "new value", Was: "correct horse"})
	ov, _ := office.vault()
	waitAll(t, "the new value on the office computer", func() bool {
		office.secretsLook()
		if !hasItem(office, "Bank") {
			return false
		}
		v, _ := ov.Peek(itemOf(t, office, "Bank").ID)
		return v == "new value"
	}, desk, office)
	t.Logf("after the edit: %+v", desk.st.Secrets.Sync.Change)
	// Gym, saved after the first removal, reaches the office, and is removed
	// before the second: the office could read it, so it is on the list.
	putNow(t, desk, PutSecret{Name: "Gym", Kind: secrets.Password, Value: "g"})
	waitAll(t, "Gym on the office computer", func() bool { office.secretsLook(); return hasItem(office, "Gym") }, desk, office)
	desk.handle(RemoveSecret{ID: itemOf(t, desk, "Gym").ID})
	waitAll(t, "Gym under Recently deleted", func() bool {
		desk.recentlyDeleted()
		return slices.ContainsFunc(desk.sync.deleted, func(d DeletedItem) bool { return d.Name == "Gym" })
	}, desk, office)
	// The office computer is found to be gone too: removed.
	desk.secretsCouldReadAs([]removedKakel{{ID: office.net.info.Device, Name: office.net.info.DeviceName}})
	answerAsk(t, office.net.info.DeviceName+" is removed from "+netName(desk.net.info), AskAnswered{}, desk, office)
	c := desk.st.Secrets.Sync.Change
	t.Logf("after the second: %+v", c)
	if c == nil {
		t.Fatal("no list")
	}
	for _, it := range c.Items {
		if it.Name == "Bank" && it.Ticked {
			t.Errorf("Bank stays ticked off, though %s read its new value; the list says %+v", office.net.info.DeviceName, c)
		}
	}
	if !slices.ContainsFunc(c.Items, func(it ChangeItem) bool { return it.Name == "Gym" && it.Gone }) {
		t.Errorf("Gym, removed between the two, isn't on the list: %+v", c)
	}
	for _, n := range desk.st.Secrets.Sync.News {
		if n.Kind == NewsChange && strings.Contains(n.Text, "1 are") {
			t.Errorf("the line says %q", n.Text)
		}
	}
}

// The line says "The same on …" only once the outbox is empty. With a
// second relay, an edit stays in the outbox until every relay took it, so
// with one relay down both computers have the same secrets and the line on
// the one that edited says "Syncing with …" for as long as that relay is down.
func TestARelayDownDoesNotKeepTheLineSyncing(t *testing.T) {
	desk, lap := syncedPair(t)
	addr, fp, claim, picard := startPicard(t)
	added := desk.st.Network.RelaysAdded
	desk.handle(NetworkRelayAdd{Relay: addr, Fingerprint: fp, Claim: claim})
	waitAll(t, "picard on the roster", func() bool {
		if desk.st.Network.Problem != "" && desk.st.Network.Form == "relay" {
			t.Fatalf("adding picard: %s", desk.st.Network.Problem)
		}
		return desk.st.Network.RelaysAdded > added
	}, desk, lap)
	waitAll(t, "both on picard", func() bool { return reachedOn(desk, addr) && reachedOn(lap, addr) }, desk, lap)
	waitAll(t, "the same, at first", func() bool {
		desk.secretsLook()
		lap.secretsLook()
		return desk.st.Secrets.Sync.Tone == "good" && lap.st.Secrets.Sync.Tone == "good"
	}, desk, lap)
	_ = picard.Close()
	waitAll(t, "picard lost", func() bool { return !reachedOn(desk, addr) && !reachedOn(lap, addr) }, desk, lap)
	putNow(t, desk, PutSecret{ID: itemOf(t, desk, "Bank").ID, Name: "Bank", User: "robin", Kind: secrets.Password, Value: "new value", Was: "correct horse"})
	lv, _ := lap.vault()
	waitAll(t, "the new value on the laptop", func() bool {
		lap.secretsLook()
		v, _ := lv.Peek(itemOf(t, lap, "Bank").ID)
		return v == "new value"
	}, desk, lap)
	end := time.Now().Add(20 * time.Second)
	for time.Now().Before(end) && desk.st.Secrets.Sync.Tone != "good" {
		desk.secretsLook()
		pump(desk, lap)
		time.Sleep(200 * time.Millisecond)
		pump(desk, lap)
	}
	t.Logf("relays %+v; waiting %d, outbox %d; line %q", desk.st.Network.Relays, desk.net.waiting, desk.net.m.Waiting(), desk.st.Secrets.Sync.Line)
	if desk.st.Secrets.Sync.Tone != "good" {
		t.Errorf("both have the same, and 20 s on the desktop says %q (%d waiting); the laptop says %q", desk.st.Secrets.Sync.Line, desk.net.waiting, lap.st.Secrets.Sync.Line)
	}
}

// A password another computer saves reaches this one through the settling
// of a Remove made here, while a look waits: it is noted as come all the
// same, and its first use asks.
func TestAPasswordSettledByARemovalHereAsksBeforeItsFirstUse(t *testing.T) {
	desk, lap := syncedPair(t)
	putOn(t, desk, secrets.Item{Name: "Mail", Kind: secrets.Password}, "m")
	waitAll(t, "Mail on the laptop", func() bool { lap.secretsLook(); return hasItem(lap, "Mail") }, desk, lap)
	waitAll(t, "the laptop's looks done", func() bool { return !lap.sync.looking }, desk, lap)

	lap.sync.looking = true
	putOn(t, desk, secrets.Item{Name: "Wiki", User: "admin", Kind: secrets.Password, Logins: []string{"admin@10.0.0.40"}}, "w")
	for end := time.Now().Add(3 * time.Second); time.Now().Before(end); {
		lap.netKickAll()
		pump(desk, lap)
		time.Sleep(100 * time.Millisecond)
	}
	lap.handle(RemoveSecret{ID: itemOf(t, lap, "Mail").ID})
	waitAll(t, "Mail gone on the laptop", func() bool { return !hasItem(lap, "Mail") }, desk, lap)
	lv, _ := lap.vault()
	items, _ := lv.ItemsRead()
	if !slices.ContainsFunc(items, func(x secrets.Item) bool { return x.Name == "Wiki" }) {
		t.Skipf("the removal's settling didn't bring Wiki: %+v", items)
	}
	lap.sync.looking, lap.sync.again = false, false
	lap.secretsLook()
	waitAll(t, "the look done", func() bool { return !lap.sync.looking }, desk, lap)
	pass, asked := signInWith(t, lap, "admin@10.0.0.40", desk)
	if !asked {
		t.Errorf("Wiki, saved on the desktop, gave %q with no question (came noted %v)", pass, lap.sync.local.Came)
	}
}

// With syncing off, an edit of an item another kakel on the same secrets
// removed meanwhile is saved as a new one, and nothing says it is under
// Recently deleted: there is none.
func TestAnEditOfAnItemRemovedElsewhereWithSyncingOffSaysNoRecentlyDeleted(t *testing.T) {
	desk, lap := syncPair(t)
	id := itemOf(t, desk, "Bank").ID
	v, err := desk.vault()
	if err != nil {
		t.Fatal(err)
	}
	// Removed in another window, on the same file.
	if err := v.Remove(id); err != nil {
		t.Fatal(err)
	}
	putNow(t, desk, PutSecret{ID: id, Name: "Bank", User: "robin", Kind: secrets.Password, Value: "typed-just-now", Was: "correct horse"})
	waitAll(t, "the save answered", func() bool { return lastSaid(desk, "was removed somewhere else").Title != "" }, desk, lap)
	if n := lastSaid(desk, "was removed somewhere else"); strings.Contains(n.Body, "Recently deleted") {
		t.Errorf("it says %+v", n)
	}
	if got, _ := v.Peek(itemOf(t, desk, "Bank").ID); got != "typed-just-now" {
		t.Errorf("the value saved is %q", got)
	}
}
