package netmember

import (
	"slices"
	"testing"

	"github.com/marrasen/kakel/network"
)

// listOf settles m with the list mine handed in, and is the list m has after.
func (p *secretsPlay) listOf(m *Member, mine network.SecretChange) ListReport {
	p.t.Helper()
	rep, err := m.SettleSecretsList(p.u(m), p.vault(m), mine)
	p.must(err)
	return rep.List
}

// A list begun on the laptop is on each computer that syncs the secrets, and
// ticks made on two of them at once both stand on all three (#577).
func TestTheListIsOnEachComputerAndTicksMadeApartStand(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	p.put(p.laptop, "GitHub", "one")
	p.put(p.laptop, "Mail", "two")
	p.round()
	gh, mail := p.recordOf(p.laptop, "GitHub"), p.recordOf(p.laptop, "Mail")
	gone := network.NewSecretID()
	list := network.SecretChange{List: &network.ChangeList{ID: network.NewSecretID(),
		Removed: []network.ChangeRemoved{{Device: gone, Name: "robin-old", At: 1, Filled: true}}, Items: []string{gh, mail}}}
	p.listOf(p.laptop, list)
	p.round()
	for _, m := range p.all() {
		got := p.listOf(m, network.SecretChange{})
		if got.List == nil || got.List.List == nil || !slices.Equal(got.List.List.Items, []string{gh, mail}) && !slices.Equal(got.List.List.Items, []string{mail, gh}) {
			t.Fatalf("%s has the list %+v", m.Info.DeviceName, got.List)
		}
	}
	// The desktop ticks Mail and the third GitHub, before either syncs.
	tick := func(m *Member, id string) {
		got := p.listOf(m, network.SecretChange{})
		c := *got.List
		l := *c.List
		l.SetTick(id, true, false, 5)
		c.List = &l
		p.listOf(m, c)
	}
	tick(p.desktop, mail)
	tick(p.third, gh)
	p.round()
	for _, m := range p.all() {
		got := p.listOf(m, network.SecretChange{})
		if l := got.List.List; l == nil || !l.Ticked(gh) || !l.Ticked(mail) {
			t.Errorf("%s has the ticks %+v", m.Info.DeviceName, got.List)
		}
	}
	// Each item on the list is here: none is gone, nor unknown.
	if got := p.listOf(p.laptop, network.SecretChange{}); len(got.Gone)+len(got.Unknown) != 0 {
		t.Errorf("the laptop says %+v", got)
	}
	// Ended on one, it is ended on all, and an old copy handed in again
	// doesn't bring it back.
	got := p.listOf(p.third, network.SecretChange{})
	p.listOf(p.third, network.SecretChange{Ended: []string{got.List.List.ID}})
	p.round()
	for _, m := range p.all() {
		if got := p.listOf(m, list); got.List == nil || got.List.List != nil {
			t.Errorf("ended on the third, %s has %+v", m.Info.DeviceName, got.List)
		}
	}
	// It settles: nothing more is written.
	for _, m := range p.all() {
		if rep := p.settle(m); rep.Sent != 0 {
			t.Errorf("settled, %s writes %d", m.Info.DeviceName, rep.Sent)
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
	_, err = p.laptop.Remove(ctxOf(t), RemoveRequest{Device: p.third.Info.Device, Admin: p.admin, Vault: p.secretsHome.has[p.laptop][0]})
	p.must(err)
	list := network.SecretChange{List: &network.ChangeList{ID: network.NewSecretID(),
		Removed: []network.ChangeRemoved{{Device: p.third.Info.Device, Name: p.third.Info.DeviceName, At: 1, Filled: true}},
		Items:   []string{p.recordOf(p.laptop, "GitHub")}}}
	p.listOf(p.laptop, list)
	p.round(p.laptop, p.desktop)
	if got := p.listOf(p.desktop, network.SecretChange{}); got.List == nil || got.List.List == nil {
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
