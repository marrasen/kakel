package network

import "testing"

// hubMostBox is how large a sealed record's box a hub takes, of every
// version in users' hands (relay.MostRecordBytes, 256 KiB in v0.12.2-beta.32,
// in main and on this branch). network can't import relay.
const hubMostBox = 256 << 10

// The list of what removed computers could read is let grow to 512 KiB
// (mostChangePlain), as Fits says. But the version is sealed into a body whose
// box is base64, and that body into a record whose data is base64 again: the
// box a hub gets is about 16/9 of the padded list. No hub takes a box over
// 256 KiB, so a list over 128 KiB padded is refused at every push and kept
// aside, and no other computer gets a tick made here, with nothing said to
// the user ("too long to sync" is never set, as Fits passes).
//
// No odd list is needed: 5000 items, the most a network has, one removal, each
// ticked off once by hand, as All of them are changed does. Unticked the list
// fits a hub; it stops syncing as the user ticks past about 4100.
func TestAListThatFitsIsOneAHubTakes(t *testing.T) {
	dev := idsOf("ddd", 1)
	c := SecretChange{Removed: []ChangeRemoved{{Device: dev[0], Name: "robin-laptop", Epoch: 3, At: 1798120481566}}}
	for _, id := range idsOf("aaa", MostChangeItems) {
		c.Items = append(c.Items, ChangeItem{ID: id, Epoch: 1})
	}
	c = c.Tidy()
	for i, id := range idsOf("aaa", MostChangeItems) {
		c.SetTick(id, true, false, 1798120481+int64(i*37), dev)
	}
	c = c.Stamped(4)
	v := NewChangeVersion(c, dev[0], "robin-desktop", 1798120481566)
	if err := v.Fits(); err != nil {
		t.Fatalf("it doesn't fit: %v", err)
	}
	key, err := newSecretsKey()
	if err != nil {
		t.Fatal(err)
	}
	body, err := SealSecret("net", SecretChangeID("net"), v, NumberedKey{Epoch: 4, Key: key})
	if err != nil {
		t.Fatal(err)
	}
	// The record's data, base64 in the signed record that is sealed, holds
	// the body: the box is at least this large.
	if box := len(body) * 4 / 3; box > hubMostBox {
		t.Errorf("a list that Fits is sealed into a box of at least %d bytes; a hub takes %d at most", box, hubMostBox)
	}
}
