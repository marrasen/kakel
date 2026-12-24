package app

import (
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/marrasen/kakel/network"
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

// The desktop removes a computer that could read the synced secrets. The
// laptop, which syncs them too, has the same list, and asks its user about it
// once. A tick on the laptop shows on the desktop, and All of them are changed
// there closes it on both (#577).
func TestTheListIsOnEachComputerAndATickOnOneShowsOnTheOther(t *testing.T) {
	desk, lap := syncedPair(t)
	// Mail, saved before the removal, keeps the list open after one tick.
	putNow(t, desk, PutSecret{Name: "Mail", Kind: "password", Value: "m"})
	waitAll(t, "Mail on the laptop", func() bool { lap.secretsLook(); return hasItem(lap, "Mail") }, desk, lap)
	time.Sleep(5 * time.Millisecond)
	gone := network.NewSecretID()
	desk.secretsCouldReadAs([]removedKakel{{ID: gone, Name: "robin-old"}})
	answerAsk(t, "robin-old is removed from "+netName(desk.net.info), AskAnswered{}, desk, lap)
	waitAll(t, "the list on the laptop", func() bool {
		desk.secretsLook()
		_, ok := rowOf(changeOn(lap), "Bank")
		return ok
	}, desk, lap)
	q := answerAsk(t, "robin-old is removed from "+netName(lap.net.info), AskAnswered{}, lap, desk)
	if !strings.Contains(q.Text, "your password, note or SSH key") && !strings.Contains(q.Text, "your 1 password") {
		t.Logf("the laptop's question says %q", q.Text)
	}
	// Seen there: no other look, nor a start again, asks it again.
	lap.sync.writes.wg.Wait()
	lap.sync.local, lap.sync.read = secretsLocal{}, false
	for range 3 {
		pump(desk, lap)
		lap.secretsLook()
		time.Sleep(20 * time.Millisecond)
	}
	if n := askedAbout(lap, "robin-old is removed"); n != 0 {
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
	if desk.st.Secrets.Sync.Change == nil {
		t.Fatal("the list ended with one ticked")
	}
}

// All of them are changed on one closes the list on the other, and an old
// copy doesn't bring it back.
func TestAllOfThemChangedOnOneClosesTheListOnBoth(t *testing.T) {
	desk, lap := syncedPair(t)
	putNow(t, desk, PutSecret{Name: "Mail", Kind: "password", Value: "m"})
	waitAll(t, "Mail on the laptop", func() bool { lap.secretsLook(); return hasItem(lap, "Mail") }, desk, lap)
	time.Sleep(5 * time.Millisecond)
	desk.secretsCouldReadAs([]removedKakel{{ID: network.NewSecretID(), Name: "robin-old"}})
	answerAsk(t, "robin-old is removed from "+netName(desk.net.info), AskAnswered{}, desk, lap)
	waitAll(t, "both on the laptop's list", func() bool {
		desk.secretsLook()
		c := changeOn(lap)
		return c != nil && c.Total == 2
	}, desk, lap)
	answerAsk(t, "robin-old is removed from "+netName(lap.net.info), AskAnswered{}, lap, desk)
	old := *lap.sync.local.List
	desk.handle(TickAllSecretChanges{})
	waitAll(t, "the list closed on the laptop", func() bool {
		desk.secretsLook()
		return changeOn(lap) == nil
	}, desk, lap)
	if lastSaid(desk, "ticked off").Title == "" {
		t.Error("the desktop doesn't say the list is done")
	}
	// The laptop's copy from before is handed in again.
	c := network.JoinChange(*lap.sync.local.List, old)
	lap.sync.local.List = &c
	for range 3 {
		lap.secretsLook()
		desk.secretsLook()
		pump(desk, lap)
		time.Sleep(20 * time.Millisecond)
	}
	if changeOn(lap) != nil || changeOn(desk) != nil {
		t.Errorf("an old copy brought the list back: %+v %+v", lap.st.Secrets.Sync.Change, desk.st.Secrets.Sync.Change)
	}
}

// A list kept the way a kakel kept it before lists were synced, on the
// computer that removed alone, is carried over: what was ticked stays ticked,
// its computer isn't asked about again, and the laptop gets it too.
func TestAListKeptBeforeIsCarriedOver(t *testing.T) {
	desk, lap := syncedPair(t)
	putNow(t, desk, PutSecret{Name: "Mail", Kind: "password", Value: "m"})
	waitAll(t, "Mail on the laptop", func() bool { lap.secretsLook(); return hasItem(lap, "Mail") }, desk, lap)
	bank, mail := itemOf(t, desk, "Bank").ID, itemOf(t, desk, "Mail").ID
	desk.sync.local.Change = &changeList{Devices: []string{"robin-old"}, At: time.Now(), Removed: 1, Filled: 1,
		Items: []changeItem{{ID: bank, Ticked: true, By: "you", At: time.Now()}, {ID: mail}}}
	desk.sync.local.List = nil
	desk.secretsLocalSave()
	waitAll(t, "the list carried over", func() bool {
		c := changeOn(desk)
		row, ok := rowOf(c, "Bank")
		return desk.sync.local.Change == nil && ok && row.Ticked && c.Total == 2
	}, desk, lap)
	waitAll(t, "the list on the laptop", func() bool {
		desk.secretsLook()
		row, ok := rowOf(changeOn(lap), "Bank")
		return ok && row.Ticked
	}, desk, lap)
	if n := askedAbout(desk, "robin-old is removed"); n != 0 {
		t.Errorf("the desktop asks about it again")
	}
}

// Two kakels on one vault file write one secrets-sync.json: a tick each made,
// before either synced, are both in the file after both wrote it, and so is
// each one's word that its user saw the list.
func TestTwoKakelsOnOneFileKeepBothTicks(t *testing.T) {
	path := t.TempDir() + "/secrets-sync.json"
	it := []string{network.NewSecretID(), network.NewSecretID(), network.NewSecretID()}
	base := network.SecretChange{List: &network.ChangeList{ID: it[2], Items: it[:2],
		Removed: []network.ChangeRemoved{{Name: "robin-old", At: 1, Filled: true}}}}
	write := func(tick string, seen string) {
		c := network.JoinChange(network.SecretChange{}, base)
		c.List.SetTick(tick, true, false, 5)
		b, err := json.Marshal(secretsLocal{List: &c, Seen: []string{seen}})
		must(t, err)
		must(t, os.WriteFile(path, joinedLocal(path, b), 0o600))
	}
	write(it[0], "one")
	write(it[1], "two")
	b, err := os.ReadFile(path)
	must(t, err)
	var got secretsLocal
	must(t, json.Unmarshal(b, &got))
	if got.List == nil || got.List.List == nil || !got.List.List.Ticked(it[0]) || !got.List.List.Ticked(it[1]) {
		t.Errorf("the file has %+v", got.List)
	}
	if !slices.Contains(got.Seen, "one") || !slices.Contains(got.Seen, "two") {
		t.Errorf("the file has seen %q", got.Seen)
	}
}
