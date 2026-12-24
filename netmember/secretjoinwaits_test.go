package netmember

import (
	"testing"

	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/secrets"
)

// The desktop joins two copies of one SSH key, and the laptop has the join of
// the copy that goes before it can open the record it went into: that one is
// sealed with a key the laptop hasn't got yet (#575, point 3). The join waits:
// the laptop keeps both copies meanwhile, and lists nothing under Recently
// deleted. Once the record opens, one key is left on each computer.
func TestAJoinIntoARecordThatWaitsForAKeyWaits(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	file := keyFile(t, "zero")
	for _, m := range []*Member{p.laptop, p.third} {
		_, err := p.vault(m).PutSSHKey(secrets.Item{Name: "id_work"}, file, "zero")
		p.must(err)
	}
	p.round()
	if got := p.inFile(p.laptop); len(got) != 2 {
		t.Skipf("not kept twice: %d", len(got))
	}
	if n, err := p.vault(p.desktop).JoinSameKeys(); err != nil || n != 1 {
		t.Fatalf("joined %d: %v", n, err)
	}
	p.settle(p.desktop)
	// The two records, as the desktop holds them now: the one that stays,
	// and the one joined into it.
	var stays, went string
	for _, id := range heldRecords(t, p.desktop) {
		c := heldOf(t, p, p.desktop, id)
		switch {
		case c.is != copyOpen || c.ver.Page():
		case c.ver.Joined:
			went = id
		case c.ver.Item != nil && c.ver.Item.Kind == network.KindSSHKey:
			stays = id
		}
	}
	if stays == "" || went == "" {
		t.Fatalf("the desktop holds no join: %q into %q", went, stays)
	}
	// The laptop gets the join as it is, and the record it went into sealed
	// with a key it hasn't got.
	ring, err := p.desktop.SecretsKeys(p.u(p.desktop))
	p.must(err)
	future := network.NumberedKey{Epoch: ring[0].Epoch + 1000, Key: network.SecretsKey{7}}
	r := roster(t, p.desktop)
	dring, err := p.desktop.Store.Keyring(p.desktop.Keys.Box)
	p.must(err)
	held, _, err := p.desktop.Store.Record(stays)
	p.must(err)
	body, err := network.SealSecret(r.Network, stays, heldOf(t, p, p.desktop, stays).ver, future)
	p.must(err)
	sl, err := p.desktop.sealWith(r, dring, network.Record{ID: stays, Kind: network.KindSecret, Revision: held.Revision + 1,
		Writer: p.desktop.Info.Device, Time: Now().UnixMilli(), Body: body})
	p.must(err)
	if _, err := p.laptop.Store.PutBeside(sl); err != nil {
		t.Fatal(err)
	}
	joined, _, err := p.desktop.Store.Record(went)
	p.must(err)
	if _, err := p.laptop.Store.PutBeside(joined); err != nil {
		t.Fatal(err)
	}
	rep := p.settle(p.laptop)
	if rep.Waiting == 0 {
		t.Errorf("nothing waits: %+v", rep)
	}
	if got := p.inFile(p.laptop); len(got) != 2 {
		t.Errorf("while the record it went into waits, the laptop has the key %d times", len(got))
	}
	if gone, err := p.laptop.RecentlyDeleted(p.u(p.laptop), p.vault(p.laptop)); err != nil || len(gone) != 0 {
		t.Errorf("the laptop lists %d under Recently deleted: %v", len(gone), err)
	}
	// The syncs bring the record it went into, and a roster that says no key
	// such as that one is.
	p.round()
	p.round()
	for _, m := range p.all() {
		if got := p.inFile(m); len(got) != 1 {
			t.Errorf("%s has the key %d times", m.Info.DeviceName, len(got))
		}
		if gone, err := m.RecentlyDeleted(p.u(m), p.vault(m)); err != nil || len(gone) != 0 {
			t.Errorf("%s lists %d under Recently deleted: %v", m.Info.DeviceName, len(gone), err)
		}
		if rep := p.settle(m); rep.Sent != 0 || rep.Waiting != 0 {
			t.Errorf("settled, %s says %+v", m.Info.DeviceName, rep)
		}
	}
}

// heldRecords are the IDs of the synced secrets m holds.
func heldRecords(t *testing.T, m *Member) []string {
	t.Helper()
	held, err := m.Store.RecordsOf(network.KindSecret)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, sl := range held {
		out = append(out, sl.ID)
	}
	return out
}
