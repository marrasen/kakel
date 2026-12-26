package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/secrets"
)

// changeOn is the list as a's window shows it, after a look.
func changeOn(a *app) *SecretsChange {
	a.secretsLook()
	a.secretsSyncShown()
	return a.st.Secrets.Sync.Change
}

// rowOf is the row named name on the list c, and whether there is one.
func rowOf(c *SecretsChange, name string) (ChangeItem, bool) {
	if c == nil {
		return ChangeItem{}, false
	}
	i := slices.IndexFunc(c.Items, func(it ChangeItem) bool { return it.Name == name })
	if i < 0 {
		return ChangeItem{}, false
	}
	return c.Items[i], true
}

// askedAbout counts the questions on a whose title starts with title.
func askedAbout(a *app, title string) int {
	n := 0
	for _, q := range a.st.Asks {
		if strings.HasPrefix(q.Title, title) {
			n++
		}
	}
	return n
}

// readersTrio is syncTrio with the laptop let in too: three computers that
// sync the secrets, Bank and Mail.
func readersTrio(t *testing.T) (desk, office, lap *app) {
	t.Helper()
	desk, office, lap = syncTrio(t)
	all := []*app{desk, office, lap}
	lap.handle(SecretsSyncOn{})
	waitAll(t, "asked", func() bool {
		desk.secretsLook()
		return asksAbout(desk, lap).ID != 0 && lap.st.Secrets.Sync.Words != ""
	}, all...)
	desk.handle(rightWords(asksAbout(desk, lap), lap))
	waitAll(t, "Bank on the laptop", func() bool { return hasItem(lap, "Bank") }, all...)
	waitAll(t, "the office closes its question", func() bool { office.secretsLook(); return asksAbout(office, lap).ID == 0 }, all...)
	putNow(t, desk, PutSecret{Name: "Mail", Kind: secrets.Password, Value: "m"})
	waitAll(t, "Mail on the others", func() bool {
		lap.secretsLook()
		office.secretsLook()
		return hasItem(lap, "Mail") && hasItem(office, "Mail")
	}, all...)
	return desk, office, lap
}

// removeOn removes gone from the network on a, as its user does, and
// answers the question about what it could read there. It is what gone is
// called.
func removeOn(t *testing.T, a, gone *app, others ...*app) string {
	t.Helper()
	// The looks before asked the hub much: a moment, so it takes the removal.
	time.Sleep(time.Second)
	name := gone.net.info.DeviceName
	q := removeClick(t, a, gone.net.info.Device)
	a.handle(asIs(q, "", nil, nil))
	answerAsk(t, name+" is removed from "+netName(a.net.info), AskAnswered{}, a, others...)
	return name
}

// listedPair is a desktop and a laptop that sync the secrets, Bank and Mail,
// after the desktop removed the office computer, which could read them too:
// the list of what it could read is on the desktop, its question answered
// there, and comes to the laptop. gone is what the office computer is called.
func listedPair(t *testing.T) (desk, lap *app, gone string) {
	t.Helper()
	desk, office, lap := readersTrio(t)
	return desk, lap, removeOn(t, desk, office, lap)
}

// fakeRemoval puts a computer called name on a's list, as if it was removed:
// one that no roster version names, so each computer takes it that it held
// the key before the newest. No key is made after it, so no tick counts.
func fakeRemoval(a *app, name string) {
	a.secretsCouldReadAs([]removedKakel{{ID: network.NewSecretID(), Name: name}})
}

// The desktop removes a computer that could read the synced secrets. The
// laptop, which syncs them too, has the same list, and asks its user about it
// once. A tick on the laptop shows on the desktop (#577).
func TestTheListIsOnEachComputerAndATickOnOneShowsOnTheOther(t *testing.T) {
	desk, lap, gone := listedPair(t)
	waitAll(t, "the list on the laptop", func() bool {
		desk.secretsLook()
		c := changeOn(lap)
		return c != nil && c.Total == 2
	}, desk, lap)
	answerAsk(t, gone+" is removed from "+netName(lap.net.info), AskAnswered{}, lap, desk)
	// Seen there: no other look, nor a start again, asks it again.
	lap.sync.writes.wg.Wait()
	lap.sync.local, lap.sync.read = secretsLocal{}, false
	for range 3 {
		pump(desk, lap)
		lap.secretsLook()
		time.Sleep(20 * time.Millisecond)
	}
	if n := askedAbout(lap, gone+" is removed"); n != 0 {
		t.Errorf("the laptop asks again, %d times", n)
	}
	// The laptop ticks Bank off: the desktop has the tick.
	row, _ := rowOf(changeOn(lap), "Bank")
	lap.handle(TickSecretChange{ID: row.ID, On: true})
	waitAll(t, "the tick on the desktop", func() bool {
		lap.secretsLook()
		row, ok := rowOf(changeOn(desk), "Bank")
		return ok && row.Ticked
	}, desk, lap)
	if c := desk.st.Secrets.Sync.Change; c == nil || c.Ticked != 1 || c.Total != 2 {
		t.Fatalf("with one of two ticked, the list is %+v", c)
	}
}

// All of them are changed on the desktop closes the list on the laptop too,
// and takes back the laptop's question, not answered yet. An old copy of the
// list doesn't bring it back.
func TestAllOfThemChangedOnOneClosesTheListAndTheOthersQuestion(t *testing.T) {
	desk, lap, gone := listedPair(t)
	title := gone + " is removed from " + netName(lap.net.info)
	waitAsk(t, title, lap, desk)
	old := lap.changeSet()
	desk.handle(TickAllSecretChanges{})
	if lastSaid(desk, "ticked off").Title == "" {
		t.Error("the desktop doesn't say the list is done")
	}
	waitAll(t, "the list closed on the laptop", func() bool {
		desk.secretsLook()
		return changeOn(lap) == nil && lap.changeOpen() == nil
	}, desk, lap)
	waitAll(t, "the question taken back", func() bool { return askedAbout(lap, title) == 0 }, desk, lap)
	// The laptop's copy from before is handed in again.
	lap.setChange(network.JoinChange(lap.changeSet(), old))
	for range 3 {
		lap.secretsLook()
		desk.secretsLook()
		pump(desk, lap)
		time.Sleep(20 * time.Millisecond)
	}
	if changeOn(lap) != nil || changeOn(desk) != nil {
		t.Errorf("an old copy brought the list back: %+v %+v", lap.st.Secrets.Sync.Change, desk.st.Secrets.Sync.Change)
	}
	if askedAbout(lap, title) != 0 {
		t.Error("the laptop asks again")
	}
}

// Bank is changed with Edit, which ticks it off. Then its earlier value is
// put back from History, as one undoes a change made by mistake: it is the
// password the removed computer could read, so it is ticked off no more, and
// the notice says so.
func TestPuttingAnEarlierValueBackUnticksIt(t *testing.T) {
	desk, lap, _ := listedPair(t)
	id := itemOf(t, desk, "Bank").ID
	putNow(t, desk, PutSecret{ID: id, Name: "Bank", User: "robin", Kind: secrets.Password, Value: "battery staple"})
	waitAll(t, "Bank ticked off by Edit", func() bool {
		row, ok := rowOf(changeOn(desk), "Bank")
		return ok && row.Ticked && strings.Contains(row.About, "changed")
	}, desk, lap)
	earlier, err := desk.secrets.History(id)
	must(t, err)
	i := slices.IndexFunc(earlier, func(e secrets.Earlier) bool { return e.Value == "correct horse" })
	if i < 0 {
		t.Fatalf("no earlier value of Bank: %+v", earlier)
	}
	desk.handle(PutEarlierBack{ID: id, Earlier: earlier[i].ID})
	waitAll(t, "the old password back", func() bool {
		v, _ := desk.secrets.Secret(id)
		return v == "correct horse"
	}, desk, lap)
	waitAll(t, "Bank unticked", func() bool {
		row, ok := rowOf(changeOn(desk), "Bank")
		return ok && !row.Ticked
	}, desk, lap)
	if n := lastSaid(desk, "Bank is as it was"); !strings.Contains(n.Body, "no longer ticked off") {
		t.Errorf("the notice says %+v", n)
	}
	// The laptop has it unticked too.
	waitAll(t, "Bank unticked on the laptop", func() bool {
		desk.secretsLook()
		row, ok := rowOf(changeOn(lap), "Bank")
		return ok && !row.Ticked
	}, desk, lap)
}

// The laptop lacks Mail, which is on the list: as one that kept it out, or
// that hasn't got it yet. It ticks off all it shows: that isn't done, and it
// says how many more are on the other computers.
func TestAComputerThatLacksAnItemDoesntCallTheListDone(t *testing.T) {
	desk, lap, _ := listedPair(t)
	waitAll(t, "the list on the laptop", func() bool {
		desk.secretsLook()
		c := changeOn(lap)
		return c != nil && c.Total == 2
	}, desk, lap)
	// Mail is kept on the laptop's list, but the laptop is made to lack
	// it: its item is taken out of what the laptop shows.
	mail := itemOf(t, lap, "Mail").ID
	rec := lap.sync.records[mail]
	delete(lap.sync.records, mail)
	lap.st.Secrets.Items = slices.DeleteFunc(slices.Clone(lap.st.Secrets.Items), func(it SecretItem) bool { return it.ID == mail })
	if rec == "" {
		t.Fatal("Mail has no record on the laptop")
	}
	lap.secretsSyncShown()
	c := lap.st.Secrets.Sync.Change
	if c == nil || c.Total != 1 || c.Elsewhere != 1 {
		t.Fatalf("lacking Mail, the laptop's list is %+v", c)
	}
	lap.tickAllSecretChanges(false)
	if len(lap.changeOpen()) == 0 {
		t.Error("the laptop, which lacks Mail, calls the list done")
	}
	if n := lastSaid(lap, "Every one here is ticked off"); !strings.Contains(n.Body, "1 more is on your other computers") {
		t.Errorf("the laptop says %+v", n)
	}
	if lastSaid(lap, "Every one is ticked off").Title != "" {
		t.Error("the laptop says every one is ticked off")
	}
}

// A list kept the way a kakel kept it before lists were synced, on the
// computer that removed alone, is carried over: what was ticked stays
// ticked, and its computer isn't asked about again.
func TestAListKeptBeforeIsCarriedOver(t *testing.T) {
	desk, lap := syncedPair(t)
	putNow(t, desk, PutSecret{Name: "Mail", Kind: "password", Value: "m"})
	waitAll(t, "Mail on the laptop", func() bool { lap.secretsLook(); return hasItem(lap, "Mail") }, desk, lap)
	bank, mail := itemOf(t, desk, "Bank").ID, itemOf(t, desk, "Mail").ID
	desk.sync.local.Change = &changeList{Devices: []string{"robin-old"}, At: time.Now(), Removed: 1, Filled: 1,
		Items: []changeItem{{ID: bank, Ticked: true, By: "you", At: time.Now()}, {ID: mail}}}
	desk.sync.local.Lists = nil
	desk.secretsLocalSave()
	waitAll(t, "the list carried over", func() bool {
		c := changeOn(desk)
		row, ok := rowOf(c, "Bank")
		return desk.sync.local.Change == nil && ok && row.Ticked && c.Total == 2
	}, desk, lap)
	// It names its computer by name alone, which no roster can vouch for:
	// it stays on the computer that kept it, and goes to no other.
	for range 3 {
		desk.secretsLook()
		lap.secretsLook()
		pump(desk, lap)
		time.Sleep(50 * time.Millisecond)
	}
	if c := changeOn(lap); c != nil {
		t.Errorf("the laptop has the list kept on the desktop by name: %+v", c)
	}
	if row, ok := rowOf(changeOn(desk), "Bank"); !ok || !row.Ticked {
		t.Errorf("the desktop lost it after the settlings")
	}
	if n := askedAbout(desk, "robin-old is removed"); n != 0 {
		t.Errorf("the desktop asks about it again")
	}
}

// A list kept on disk by a kakel before lists were synced, half done, on a
// desktop in a network where syncing the secrets is off: it is shown as it
// was, with its tick.
func TestAListKeptBeforeIsShownWithSyncingOff(t *testing.T) {
	desk, lap := syncPair(t)
	putNow(t, desk, PutSecret{Name: "Mail", Kind: "password", Value: "m"})
	bank, mail := itemOf(t, desk, "Bank").ID, itemOf(t, desk, "Mail").ID
	desk.sync.local.Change = &changeList{Devices: []string{"robin-old"}, At: time.Now().Add(-time.Hour), Removed: 1, Filled: 1,
		Items: []changeItem{{ID: bank, Ticked: true, By: "you", At: time.Now()}, {ID: mail}}}
	desk.secretsLocalSave()
	for range 3 {
		desk.secretsLook()
		pump(desk, lap)
		time.Sleep(20 * time.Millisecond)
	}
	desk.secretsSyncShown()
	if c := desk.st.Secrets.Sync.Change; c == nil || c.Total != 2 || c.Ticked != 1 {
		t.Fatalf("the half-done list kept before isn't shown: %+v (kept %+v)", c, desk.sync.local.Lists)
	}
	// Mail ticked off: done, and said.
	row, _ := rowOf(desk.st.Secrets.Sync.Change, "Mail")
	desk.handle(TickSecretChange{ID: row.ID, On: true})
	if desk.st.Secrets.Sync.Change != nil || lastSaid(desk, "Every one is ticked off").Title == "" {
		t.Errorf("all ticked, the list is %+v", desk.st.Secrets.Sync.Change)
	}
}

// Two kakels on one vault file write one secrets-sync.json: a tick each made,
// before either synced, are both in the file after both wrote it, and so is
// each one's word that its user saw the list.
func TestTwoKakelsOnOneFileKeepBothTicks(t *testing.T) {
	path := t.TempDir() + "/secrets-sync.json"
	it := []string{network.NewSecretID(), network.NewSecretID(), network.NewSecretID()}
	base := network.SecretChange{Removed: []network.ChangeRemoved{{Device: it[2], Name: "robin-old", Epoch: 2, At: 1}},
		Items: []network.ChangeItem{{ID: it[0], Epoch: 1}, {ID: it[1], Epoch: 1}}}.Tidy()
	write := func(tick string, seen string) {
		c := base
		c.SetTick(tick, true, false, 5, []string{it[2]})
		b, err := json.Marshal(secretsLocal{Lists: map[string]network.SecretChange{"home": c}, Seen: []string{seen}, Settled: []string{seen}})
		must(t, err)
		must(t, os.WriteFile(path, joinedLocal(path, b), 0o600))
	}
	write(it[0], "one")
	write(it[1], "two")
	b, err := os.ReadFile(path)
	must(t, err)
	var got secretsLocal
	must(t, json.Unmarshal(b, &got))
	if c, ok := got.Lists["home"]; !ok || len(c.Undone(func(string) bool { return false })) != 0 {
		t.Errorf("the file has %+v", got.Lists)
	}
	if !slices.Contains(got.Seen, "one") || !slices.Contains(got.Seen, "two") || len(got.Settled) != 2 {
		t.Errorf("the file has seen %q, settled %q", got.Seen, got.Settled)
	}
}

// Where none of what the removed computer could read is on this computer,
// there is no list here: the question doesn't ask to tick anything in one.
func TestTheQuestionAsksNoTickWhereNoListShows(t *testing.T) {
	desk, lap := syncedPair(t)
	gone := network.NewSecretID()
	desk.setChange(network.SecretChange{Removed: []network.ChangeRemoved{{Device: gone, Name: "robin-old", Epoch: 1, At: 1}},
		Items: []network.ChangeItem{{ID: network.NewSecretID(), Epoch: 1}}})
	desk.sync.local.Settled = []string{gone}
	desk.remindChange()
	q := waitAsk(t, "robin-old is removed from "+netName(desk.net.info), desk, lap)
	if strings.Contains(q.Text, "tick") || strings.Contains(q.Text, "in the list") || q.No != "" {
		t.Errorf("with no list here, the question is %+v", q)
	}
}

// A list kept before named its computer by name. A computer of that name
// removed later, by its ID, isn't taken for the one on it.
func TestALaterComputerOfTheSameNameIsNotTakenForOneOnTheList(t *testing.T) {
	a := &app{secretsAt: filepath.Join(t.TempDir(), "secrets.kv")}
	a.sync.read = true
	defer a.sync.writes.wg.Wait()
	a.sync.local.Change = &changeList{Devices: []string{"robin-laptop"}, At: time.Now(), Items: []changeItem{{ID: "0123456789abcdef"}}}
	a.carryChange()
	if a.changeHas(network.NewSecretID()) {
		t.Error("a computer removed later is taken for one on the list kept before")
	}
	if c := a.changeSet(); len(c.Removed) != 1 || len(c.Items) != 1 {
		t.Errorf("carried over: %+v", c)
	}
}

// The computer leaves Home with a list of what Home's removed computer could
// read not done, and makes Office: Office shows no list, and hands none to
// its settlings, as secrets-sync.json goes by the vault file, not by the
// network. Home's list stays in the file, under Home.
func TestAListStaysWithItsNetworkAsTheComputerGoesToAnother(t *testing.T) {
	withFakeAwake(t)
	a, _ := hubApp(t)
	a.showVault()
	waitFor(t, a, "the secrets open", func() bool { return a.st.Secrets.Open })
	home := a.net.info.Network
	gone, rec := network.NewSecretID(), network.NewSecretID()
	a.setChange(network.SecretChange{Removed: []network.ChangeRemoved{{Device: gone, Name: "robin-old", Epoch: 2, At: 1}},
		Items: []network.ChangeItem{{ID: rec, Epoch: 1}}})
	a.secretsLocalSave()
	if c := a.changeSet(); len(c.Undone(a.changeGone)) != 1 {
		t.Fatalf("Home's list is %+v", c)
	}
	a.netRemoved(a.net.m)
	a.handle(NetworkCreate{Name: "Office", Here: true, Awake: true})
	waitFor(t, a, "Office made", func() bool { return a.st.Network.In || a.st.Network.Problem != "" })
	if p := a.st.Network.Problem; p != "" || a.net.info.Network == home {
		t.Fatalf("making Office: %q", p)
	}
	if c := a.changeSet(); !c.Empty() {
		t.Errorf("Office has Home's list: %+v", c)
	}
	a.secretsSyncShown()
	if c := a.st.Secrets.Sync.Change; c != nil {
		t.Errorf("Office shows a list: %+v", c)
	}
	a.sync.writes.wg.Wait()
	a.sync.local, a.sync.read = secretsLocal{}, false
	a.secretsLocalRead()
	if c, ok := a.sync.local.Lists[home]; !ok || len(c.Removed) != 1 {
		t.Errorf("Home's list isn't kept under Home: %+v", a.sync.local.Lists)
	}
}

// An item changed with Edit before the first settling after a start, whose
// record the list doesn't know yet, is ticked off once one says it: also
// where kakel ends before that settling.
func TestAnEditBeforeTheFirstSettlingOutlivesAStop(t *testing.T) {
	withFakeAwake(t)
	a, _ := hubApp(t)
	a.showVault()
	waitFor(t, a, "the secrets open", func() bool { return a.st.Secrets.Open })
	gone, rec := network.NewSecretID(), network.NewSecretID()
	a.setChange(network.SecretChange{Removed: []network.ChangeRemoved{{Device: gone, Name: "robin-old", Epoch: 2, At: 1}},
		Items: []network.ChangeItem{{ID: rec, Epoch: 1}}})
	a.secretsLocalSave()
	a.secretsChanged("bank-item")
	// kakel ends, and starts again.
	a.sync.writes.wg.Wait()
	a.sync.local, a.sync.read = secretsLocal{}, false
	a.secretsLocalRead()
	// The settling says the record.
	a.sync.records = map[string]string{"bank-item": rec}
	a.editsCame()
	it, _ := a.changeSet().Item(rec)
	r, _ := a.changeSet().Removal(gone)
	if !it.Covered(r) || !it.ByEdit([]network.ChangeRemoved{r}) {
		t.Errorf("the edit made before the stop isn't ticked off: %+v", it)
	}
}

// With syncing off, the question about the list, open as kakel ended, is
// asked again at the next start: no settling comes to ask it.
func TestWithSyncingOffAQuestionOpenAtTheEndIsAskedAgain(t *testing.T) {
	withFakeAwake(t)
	a, _ := hubApp(t)
	a.showVault()
	waitFor(t, a, "the secrets open", func() bool { return a.st.Secrets.Open })
	gone := network.NewSecretID()
	a.setChange(network.SecretChange{Removed: []network.ChangeRemoved{{Device: gone, Name: "robin-old", Epoch: 2, At: 1}},
		Items: []network.ChangeItem{{ID: "0123456789abcdef", Epoch: 1}}})
	a.secretsLocalSave()
	// kakel ends with the question open, and starts again.
	a.sync.writes.wg.Wait()
	a.sync.local, a.sync.read, a.sync.reminding = secretsLocal{}, false, nil
	a.st.Asks = nil
	a.secretsLook()
	waitFor(t, a, "the question", func() bool { return askedAbout(a, "robin-old is removed") > 0 })
}
