package netmember

import (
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
// every item ticked off for it, and closed. Then it is removed: none of it
// counts, and the list says what it could read.
func TestWhatAStolenComputerWroteBeforeItsRemovalDoesntCount(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	p.put(p.laptop, "GitHub", "one")
	p.round()
	gh := p.recordOf(p.third, "GitHub")
	ring, err := p.third.SecretsKeys(p.u(p.third))
	p.must(err)
	forged := network.SecretChange{Removed: []network.ChangeRemoved{{Device: p.third.Info.Device, Name: "robin-third", Epoch: 1, At: 1}},
		Items: []network.ChangeItem{{ID: gh, Epoch: 1}}}.Tidy()
	forged.SetTick(gh, true, false, 1, []string{p.third.Info.Device})
	forged.Close(p.third.Info.Device, ring[0].Epoch)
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

// Done, a removal is closed after 30 days counted on this computer, and the
// items drop off the record. A clock set a year ahead counts a week of it,
// as any step does.
func TestARemovalDoneIsClosedAfterThirtyDays(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	p.put(p.laptop, "GitHub", "one")
	p.round()
	gh := p.recordOf(p.laptop, "GitHub")
	c := p.listOf(p.laptop, p.removeThird()).List
	c.SetTick(gh, true, false, 1, []string{p.third.Info.Device})
	p.listOf(p.laptop, *c)
	var now atomic.Int64
	now.Store(time.Now().UnixMilli())
	undo := SetNow(func() time.Time { return time.UnixMilli(now.Load()) })
	defer undo()
	step := func(d time.Duration) ListReport {
		now.Add(d.Milliseconds())
		return p.listOf(p.laptop, network.SecretChange{})
	}
	step(0)
	if got := step(365 * 24 * time.Hour); got.List == nil || len(got.List.Items) != 1 {
		t.Fatalf("a year ahead at once, the list is closed: %+v", got.List)
	}
	for range 2 {
		step(7 * 24 * time.Hour)
	}
	if got := step(7 * 24 * time.Hour); got.List == nil || len(got.List.Open()) != 1 {
		t.Fatalf("done for 28 days, a year ahead counted as a week, it is closed: %+v", got.List)
	}
	got := step(3 * 24 * time.Hour)
	if got.List == nil || len(got.List.Items) != 0 || len(got.List.Open()) != 0 {
		t.Errorf("done for 31 days, the list is %+v", got.List)
	}
	// An old copy, handed in again, doesn't open it.
	if got := p.listOf(p.laptop, *c); got.List == nil || len(got.List.Open()) != 0 {
		t.Errorf("an old copy opened it: %+v", got.List)
	}
}
