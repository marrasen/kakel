package netmember

import (
	"math"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/marrasen/kakel/network"
)

// listOf settles m with the list mine handed in, and is what it says of the
// list after.
func (p *secretsPlay) listOf(m *Member, mine network.SecretChange) ListReport {
	p.t.Helper()
	rep, err := m.SettleSecretsList(p.u(m), p.vault(m), mine)
	p.must(err)
	return rep.List
}

// removeThird removes the third, from the laptop, as the app hands the
// removal in: by its device ID alone. What it held and what it could read
// each computer works out.
func (p *secretsPlay) removeThird() network.SecretChange {
	p.t.Helper()
	_, err := p.laptop.Remove(ctxOf(p.t), RemoveRequest{Device: p.third.Info.Device, Admin: p.admin, Vault: p.secretsHome.has[p.laptop][0]})
	p.must(err)
	return network.SecretChange{Removed: []network.ChangeRemoved{{Device: p.third.Info.Device, Name: p.third.Info.DeviceName, At: 1}}}
}

// itemsOf are the IDs of the items on c.
func itemsOf(c *network.SecretChange) []string {
	if c == nil {
		return nil
	}
	var out []string
	for _, it := range c.Items {
		out = append(out, it.ID)
	}
	return out
}

func noneGone(string) bool { return false }

// The third is removed: the list the laptop begins is on the desktop too,
// with each item the third could read, and ticks made on both at once both
// stand on both (#577).
func TestTheListIsOnEachComputerAndTicksMadeApartStand(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	p.put(p.laptop, "GitHub", "one")
	p.put(p.desktop, "Mail", "two")
	p.round()
	gh, mail := p.recordOf(p.laptop, "GitHub"), p.recordOf(p.laptop, "Mail")
	removal := p.removeThird()
	p.listOf(p.laptop, removal)
	p.round(p.laptop, p.desktop)
	want := []string{gh, mail}
	slices.Sort(want)
	for _, m := range []*Member{p.laptop, p.desktop} {
		got := p.listOf(m, network.SecretChange{})
		if !slices.Equal(itemsOf(got.List), want) || len(got.List.Undone(noneGone)) != 1 {
			t.Fatalf("%s has the list %+v", m.Info.DeviceName, got.List)
		}
	}
	// The desktop ticks Mail and the laptop GitHub, before either syncs.
	tick := func(m *Member, id string) {
		c := *p.listOf(m, network.SecretChange{}).List
		c.SetTick(id, true, false, 5, []string{p.third.Info.Device})
		p.listOf(m, c)
	}
	tick(p.desktop, mail)
	tick(p.laptop, gh)
	p.round(p.laptop, p.desktop)
	for _, m := range []*Member{p.laptop, p.desktop} {
		got := p.listOf(m, network.SecretChange{})
		if u := got.List.Undone(noneGone); len(u) != 0 {
			t.Errorf("%s has %+v not done: %+v", m.Info.DeviceName, u, got.List)
		}
		if len(got.Gone)+len(got.Unknown) != 0 {
			t.Errorf("%s says %+v", m.Info.DeviceName, got)
		}
	}
	// It settles: nothing more is written.
	for _, m := range []*Member{p.laptop, p.desktop} {
		if rep := p.settle(m); rep.Sent != 0 {
			t.Errorf("settled, %s writes %d", m.Info.DeviceName, rep.Sent)
		}
	}
}

// What the third could read goes by the key, not by any clock: Wi-Fi, saved
// on the third with its clock an hour ahead, so after the removal by that
// clock, is on the list; an item saved after its removal, sealed with the key
// made after, is not.
func TestWhatTheThirdCouldReadGoesByTheKeyNotTheClock(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	ahead := SetNow(func() time.Time { return time.Now().Add(time.Hour) })
	p.put(p.third, "Wi-Fi", "w")
	ahead()
	p.round()
	wifi := p.recordOf(p.laptop, "Wi-Fi")
	removal := p.removeThird()
	p.put(p.laptop, "New", "n")
	p.listOf(p.laptop, removal)
	p.round(p.laptop, p.desktop)
	got := p.listOf(p.desktop, network.SecretChange{})
	if !slices.Equal(itemsOf(got.List), []string{wifi}) {
		t.Errorf("on the list: %q; Wi-Fi is %s, New %s", itemsOf(got.List), wifi, p.recordOf(p.laptop, "New"))
	}
}

// Where nothing was removed, no list is written, however often the secrets
// settle: one written empty read as junk, and was written again at each sync.
func TestNoListIsWrittenWhereNothingWasRemoved(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	p.put(p.laptop, "GitHub", "one")
	p.put(p.desktop, "Mail", "two")
	p.round()
	p.round()
	id := network.SecretChangeID(roster(t, p.desktop).Network)
	for _, m := range []*Member{p.laptop, p.desktop, p.third} {
		if got := p.listOf(m, network.SecretChange{}); got.List != nil {
			t.Errorf("%s has a list: %+v", m.Info.DeviceName, got.List)
		}
		if _, ok, err := m.Store.Record(id); err != nil || ok {
			t.Errorf("%s holds a list's record: %v", m.Info.DeviceName, err)
		}
	}
}

// The list written after the third is removed is sealed with the key made
// after it: the third can't open it, though it holds every key it had.
func TestTheRemovedComputerCantOpenTheList(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	p.put(p.laptop, "GitHub", "one")
	p.round()
	thirdRing, err := p.third.SecretsKeys(p.u(p.third))
	p.must(err)
	p.listOf(p.laptop, p.removeThird())
	p.round(p.laptop, p.desktop)
	if got := p.listOf(p.desktop, network.SecretChange{}); got.List == nil || len(got.List.Items) != 1 {
		t.Fatalf("the desktop has no list: %+v", got)
	}
	r := roster(t, p.desktop)
	id := network.SecretChangeID(r.Network)
	for _, m := range []*Member{p.laptop, p.desktop} {
		sl, ok, err := m.Store.Record(id)
		if err != nil || !ok {
			t.Fatalf("%s holds no list: %v", m.Info.DeviceName, err)
		}
		dring, err := m.Store.Keyring(m.Keys.Box)
		p.must(err)
		_, rec, err := network.Unseal(r.Network, sl, dring)
		p.must(err)
		if _, _, err := network.OpenSecret(r.Network, id, rec.Body, thirdRing); err == nil {
			t.Errorf("the third opens the list %s holds", m.Info.DeviceName)
		}
	}
}

// A stolen third, still in, writes the list's record: its own removal on it,
// and every item ticked off for it. Then it is removed: none of it counts, and
// the list says what it could read.
func TestWhatAStolenComputerWroteBeforeItsRemovalDoesntCount(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	p.put(p.laptop, "GitHub", "one")
	p.round()
	gh := p.recordOf(p.third, "GitHub")
	forged := network.SecretChange{Removed: []network.ChangeRemoved{{Device: p.third.Info.Device, Name: "robin-third", Epoch: 1, At: 1}},
		Items: []network.ChangeItem{{ID: gh, Epoch: 1}}}.Tidy()
	forged.SetTick(gh, true, false, 1, []string{p.third.Info.Device})
	p.listOf(p.third, forged)
	p.round()
	p.listOf(p.laptop, p.removeThird())
	p.round(p.laptop, p.desktop)
	for _, m := range []*Member{p.laptop, p.desktop} {
		got := p.listOf(m, network.SecretChange{})
		if got.List == nil || len(got.List.Undone(noneGone)) != 1 {
			t.Errorf("%s: what the stolen computer wrote took its removal off the list: %+v", m.Info.DeviceName, got.List)
		}
	}
}

// The third, stolen and still in, writes the list's record with a computer
// that was never in the network on it, that held the highest key there can
// be, and an item no computer has. No computer takes the one never in, as
// none of their roster versions names it, nor holds the list open for the
// item nobody has: once the third is removed and the user ticks off all they
// can, the list is done.
func TestAStolenComputerCantPutAComputerNeverInOnTheList(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	p.put(p.laptop, "GitHub", "one")
	p.round()
	gh := p.recordOf(p.laptop, "GitHub")
	ghost := "0123456789abcdef0123456789abcdef"
	fake := "fedcba9876543210fedcba9876543210"
	forged := network.SecretChange{
		Removed: []network.ChangeRemoved{{Device: ghost, Name: "robin-desktop", Epoch: math.MaxUint64, At: 1}},
		Items:   []network.ChangeItem{{ID: gh, Epoch: 1}, {ID: fake, Epoch: 1}},
	}.Tidy()
	p.listOf(p.third, forged)
	p.round()
	p.listOf(p.laptop, p.removeThird())
	p.round(p.laptop, p.desktop)
	got := p.listOf(p.desktop, network.SecretChange{})
	if got.List == nil {
		t.Fatal("no list")
	}
	if _, ok := got.List.Removal(ghost); ok {
		t.Errorf("a computer that was never in the network is on the desktop's list: %+v", got.List.Removed)
	}
	// The user ticks off all they can, on the desktop.
	c := *got.List
	var keys []string
	for _, r := range c.Open() {
		keys = append(keys, r.Key())
	}
	c.SetTick(gh, true, false, 1, keys)
	p.listOf(p.desktop, c)
	p.round(p.laptop, p.desktop)
	var now atomic.Int64
	now.Store(time.Now().UnixMilli())
	undo := SetNow(func() time.Time { return time.UnixMilli(now.Load()) })
	defer undo()
	for range 10 {
		now.Add((7 * 24 * time.Hour).Milliseconds())
		got = p.listOf(p.desktop, network.SecretChange{})
	}
	// As the app counts it: an item that the report says holds nothing
	// open, as no computer has its record, doesn't.
	gone := func(id string) bool { return slices.Contains(got.Gone, id) }
	if _, on := got.List.Item(fake); on && !gone(fake) {
		t.Errorf("the item nobody has holds the list open: gone are %q", got.Gone)
	}
	if u := got.List.Undone(gone); len(u) != 0 {
		t.Errorf("all the user can tick ticked, ten weeks on the desktop still lists %+v; unknown here: %q", u, got.Unknown)
	}
}

// An untick made on the desktop while it is away (a value put back from
// History, which the removed third may have read) stands when it comes back
// sixty days on: nothing closed the list meanwhile on the laptop, where it
// was done.
func TestAnUntickMadeAwayStandsWhenItComesBackLate(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	p.put(p.laptop, "GitHub", "one")
	p.round()
	gh := p.recordOf(p.laptop, "GitHub")
	removal := p.removeThird()
	c := p.listOf(p.laptop, removal).List
	key := p.third.Info.Device
	c.SetTick(gh, true, false, 1, []string{key})
	p.listOf(p.laptop, *c)
	p.round(p.laptop, p.desktop)
	// The desktop goes away, and puts the value back: unticked there.
	d := *p.listOf(p.desktop, network.SecretChange{}).List
	d.SetTick(gh, false, false, 0, nil)
	if got := p.listOf(p.desktop, d); len(got.List.Undone(noneGone)) != 1 {
		t.Fatalf("unticked, the desktop has it done: %+v", got.List)
	}
	var now atomic.Int64
	now.Store(time.Now().UnixMilli())
	undo := SetNow(func() time.Time { return time.UnixMilli(now.Load()) })
	defer undo()
	for range 9 {
		now.Add((7 * 24 * time.Hour).Milliseconds())
		p.listOf(p.laptop, network.SecretChange{})
		p.syncPaced(p.laptop)
	}
	// Sixty days on, the desktop comes back.
	p.round(p.laptop, p.desktop)
	for _, m := range []*Member{p.desktop, p.laptop} {
		got := p.listOf(m, network.SecretChange{})
		if got.List == nil || len(got.List.Undone(noneGone)) != 1 {
			t.Errorf("the untick made on the desktop while away is lost on %s: %+v", m.Info.DeviceName, got.List)
		}
	}
}

// The laptop leaves Home with the list of what Home's third could read not
// done, and joins Office, and its list comes with it, as a changed app could
// hand it in: Office's computers don't take Home's third, which none of their
// roster versions names, nor items that none of them has.
func TestAListOfAnotherNetworkDoesntComeToThisOne(t *testing.T) {
	home := newSecretsPlay(t)
	home.letInAll()
	home.put(home.laptop, "GitHub", "one")
	home.round()
	old := *home.listOf(home.laptop, home.removeThird()).List
	office := newSecretsPlay(t)
	office.letInAll()
	office.put(office.laptop, "Mail", "two")
	office.round()
	// The laptop, now in Office, with the list its vault file kept.
	office.listOf(office.laptop, old)
	office.round(office.laptop, office.desktop)
	got := office.listOf(office.desktop, network.SecretChange{})
	if got.List != nil && len(got.List.Undone(noneGone)) > 0 {
		t.Errorf("Office's desktop lists %+v, of Home; unknown there: %q", got.List.Undone(noneGone), got.Unknown)
	}
}

// An item of its own, made here of what a removed computer wrote (row 28),
// is split from that one's record: it holds what that one held, so its key is
// that one's, not the newest one it is written with. Else the removed
// computer could read it and it wouldn't be on the list.
func TestAnItemSplitFromAnotherHasThatOnesKey(t *testing.T) {
	origin, own, fresh := network.NewSecretID(), network.NewSecretID(), network.NewSecretID()
	st := &settling{
		newest: network.NumberedKey{Epoch: 3},
		notes:  secretsNotes{},
		recs:   map[string]*secretRec{origin: {came: []*secretCopy{{is: copyLeft, epoch: 1}}}},
		final:  map[string]network.SecretVersion{own: {}, fresh: {}},
	}
	st.noteEpochs(nil, map[string]string{own: origin})
	if got := st.notes.Epoch[own]; got != 1 {
		t.Errorf("the item of its own has the key %d, not its record's 1", got)
	}
	if got := st.notes.Epoch[fresh]; got != 3 {
		t.Errorf("an item made here has the key %d, not the newest 3", got)
	}
}

// The list holds thousands of items no record has, as a changed program
// could make up, each ticked a number of times of its own under an old key,
// so that no two pack alike: too many to fit. They go before the list is said
// to be too long, and the item that is real is on the desktop.
func TestMadeUpItemsGoBeforeTheListIsTooLong(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	p.put(p.laptop, "GitHub", "one")
	p.round()
	gh := p.recordOf(p.laptop, "GitHub")
	mine := p.removeThird()
	for i := range network.MostChangeItems - 1 {
		mine.Items = append(mine.Items, network.ChangeItem{ID: network.NewID(), Epoch: 1,
			Marks: []network.ChangeMark{{Removal: p.third.Info.Device, N: uint64(1000 + i), Ticked: true, K: 1}}})
	}
	if got := p.listOf(p.laptop, mine); got.TooLarge {
		t.Fatalf("the made-up items made the list too long to sync")
	}
	p.round(p.laptop, p.desktop)
	got := p.listOf(p.desktop, network.SecretChange{})
	if got.List == nil || !slices.Contains(itemsOf(got.List), gh) {
		t.Fatalf("the desktop hasn't the list with GitHub on it: %v", itemsOf(got.List))
	}
	if n := len(got.List.Items); n != 1 {
		t.Errorf("the desktop's list holds %d items, of which 1 is real", n)
	}
}
