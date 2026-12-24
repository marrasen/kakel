package netmember

import (
	"testing"

	"github.com/marrasen/kakel/network"
	"github.com/marrasen/kakel/relay"
)

// boxOfList is how large the box of the list's record is, sealed as the
// laptop writes it: the size a hub weighs.
func boxOfList(t *testing.T, p *secretsPlay, c network.SecretChange, by string) (int, error) {
	t.Helper()
	m := p.laptop
	v := network.NewChangeVersion(c, by, "robin-laptop", 1798120481566)
	if err := v.Fits(); err != nil {
		return 0, err
	}
	ring, err := m.SecretsKeys(p.u(m))
	p.must(err)
	newest := ring[0]
	for _, k := range ring {
		if k.Epoch > newest.Epoch {
			newest = k
		}
	}
	r := roster(t, m)
	id := network.SecretChangeID(r.Network)
	body, err := network.SealSecret(r.Network, id, v, newest)
	p.must(err)
	dring, err := m.Store.Keyring(m.Keys.Box)
	p.must(err)
	sl, err := m.sealWith(r, dring, network.Record{ID: id, Kind: network.KindSecret, Revision: network.MaxRevision - 1,
		Writer: m.Info.Device, Time: 1798120481566, Body: body})
	p.must(err)
	return len(sl.Box), nil
}

// manyItems is a list of n items and one removal, all of them read by it.
func manyItems(n int) (network.SecretChange, string) {
	dev := network.NewID()
	c := network.SecretChange{Removed: []network.ChangeRemoved{{Device: dev, Name: "robin-third", Epoch: 3, At: 1798120481566}}}
	for range n {
		c.Items = append(c.Items, network.ChangeItem{ID: network.NewID(), Epoch: 1})
	}
	return c.Tidy(), dev
}

// The list may hold the most items a network has, each ticked off by hand at
// a time of its own, as the user goes down it: a hub takes it. A list that
// Fits but no hub takes stops syncing with nothing said but a line in the
// log: before, from some 4,100 ticks on.
func TestTheMostItemsAllTickedOffFitAHub(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	c, dev := manyItems(network.MostChangeItems)
	for i, it := range c.Items {
		c.SetTick(it.ID, true, false, 1798120481+int64(i*37), []string{dev})
	}
	c = c.Stamped(4)
	box, err := boxOfList(t, p, c, dev)
	if err != nil {
		t.Fatalf("it doesn't fit: %v", err)
	}
	if box > relay.MostRecordBytes {
		t.Errorf("a list of %d items, all ticked off, is a box of %d bytes; a hub takes %d at most", len(c.Items), box, relay.MostRecordBytes)
	}
}

// Whatever list Fits, a hub takes: items each ticked a number of times of its
// own, so no two share their ticks, are added until it no longer fits, and
// the last that fit is weighed.
func TestTheLargestListThatFitsIsOneAHubTakes(t *testing.T) {
	p := newSecretsPlay(t)
	p.letInAll()
	c, dev := manyItems(network.MostChangeItems)
	for i := range c.Items {
		c.Items[i].At = 1798120481 + int64(i)*86400*7
		c.Items[i].Marks = []network.ChangeMark{{Removal: dev, N: uint64(1000 + i), Ticked: true, K: 4}}
	}
	lo, hi := 0, len(c.Items)
	if _, err := boxOfList(t, p, c, dev); err == nil {
		t.Fatalf("the most items, none alike, fit: the test weighs nothing at the edge")
	}
	for lo < hi {
		mid := (lo + hi + 1) / 2
		if _, err := boxOfList(t, p, network.SecretChange{Removed: c.Removed, Items: c.Items[:mid]}, dev); err == nil {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	box, err := boxOfList(t, p, network.SecretChange{Removed: c.Removed, Items: c.Items[:lo]}, dev)
	p.must(err)
	if box > relay.MostRecordBytes {
		t.Errorf("the largest list that Fits, %d items, is a box of %d bytes; a hub takes %d at most", lo, box, relay.MostRecordBytes)
	}
	t.Logf("%d items none alike fit, in a box of %d bytes of %d", lo, box, relay.MostRecordBytes)
}
