package network

import (
	"bytes"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/marrasen/kakel/internal/sealbox"
)

// The rows of review/secrets-versions.md, each as a test.

var (
	laptopID  = strings.Repeat("a", 32)
	desktopID = strings.Repeat("b", 32)
	recordID  = strings.Repeat("c", 32)
)

// first is a password, as a laptop made it.
func first() SecretVersion {
	return SecretVersion{V: NewSecretID(), By: laptopID, From: "robin-laptop", At: 1000,
		Item: &SecretItem{Kind: "password", Name: "GitHub", User: "robin", Value: "hunter2"}}
}

// edit is a version on v, by who, at, with the value.
func edit(v SecretVersion, by, from string, at int64, value string) SecretVersion {
	next := SecretOn(v, by, from, at)
	it := *v.Item
	it.Value = value
	next.Item = &it
	return next
}

// removed is a removal on v.
func removed(v SecretVersion, by string, at int64) SecretVersion {
	next := SecretOn(v, by, "", at)
	next.Gone, next.GoneAt = true, at
	return next
}

func settle(t *testing.T, held *SecretVersion, came ...SecretVersion) (SecretVersion, []SplitSecret) {
	t.Helper()
	end, splits := SettleSecret(recordID, held, came)
	if end == nil {
		t.Fatal("nothing settled")
	}
	if err := end.Check(); err != nil {
		t.Fatalf("settled to a version that isn't well formed: %v", err)
	}
	// Each order, held or come, gives the same.
	if held != nil && len(came) == 1 {
		back, more := SettleSecret(recordID, &came[0], []SecretVersion{*held})
		if !SameSecretVersion(*back, *end) || len(more) != len(splits) {
			t.Errorf("the other way round it settles to %+v, not %+v", *back, *end)
		}
		for i := range more {
			if more[i].ID != splits[i].ID || !SameSecretVersion(more[i].Version, splits[i].Version) {
				t.Errorf("the other way round it keeps %+v, not %+v", more[i], splits[i])
			}
		}
	}
	return *end, splits
}

// values are the values that end and splits keep, also removed ones.
func values(end SecretVersion, splits []SplitSecret) []string {
	var out []string
	for _, v := range append([]SecretVersion{end}, func() (vs []SecretVersion) {
		for _, s := range splits {
			vs = append(vs, s.Version)
		}
		return
	}()...) {
		if v.Item != nil {
			out = append(out, v.Item.Value)
		}
	}
	slices.Sort(out)
	return out
}

// Row 1.
func TestSecretRuleNew(t *testing.T) {
	a := first()
	end, splits := settle(t, nil, a)
	if !SameSecretVersion(end, a) || len(splits) > 0 {
		t.Errorf("a new one settles to %+v, %v", end, splits)
	}
}

// Row 2.
func TestSecretRuleOnHeld(t *testing.T) {
	a := first()
	b := edit(a, desktopID, "robin-desktop", 2000, "new")
	end, splits := settle(t, &a, b)
	if !SameSecretVersion(end, b) || len(splits) > 0 {
		t.Errorf("one on the held settles to %+v", end)
	}
	// Further down its line too.
	c := edit(b, laptopID, "robin-laptop", 3000, "newer")
	if end, _ := settle(t, &a, c); end.V != c.V {
		t.Errorf("two on, it settles to %s", end.Item.Value)
	}
}

// Row 3: an old one, as a thief puts back, is not taken. The store writes the
// held over it (TestSecretsOldIsWrittenOver).
func TestSecretRuleOld(t *testing.T) {
	a := first()
	b := edit(a, desktopID, "robin-desktop", 2000, "new")
	end, splits := settle(t, &b, a)
	if end.V != b.V || len(splits) > 0 {
		t.Errorf("an old one settles to %s", end.Item.Value)
	}
}

// Row 4.
func TestSecretRuleSame(t *testing.T) {
	a := first()
	end, splits := settle(t, &a, a)
	if !SameSecretVersion(end, a) || len(splits) > 0 {
		t.Errorf("the same twice settles to %+v", end)
	}
}

// Row 5: made apart, the same content, one version, its lines joined.
func TestSecretRuleSameContent(t *testing.T) {
	a := first()
	b := edit(a, laptopID, "robin-laptop", 2000, "same")
	c := edit(a, desktopID, "robin-desktop", 2500, "same")
	end, splits := settle(t, &b, c)
	if len(splits) > 0 || end.Item.Value != "same" {
		t.Fatalf("the same content made apart settles to %v and %d more", end.Item.Value, len(splits))
	}
	for _, v := range []string{a.V, b.V, c.V} {
		if !end.On(v) {
			t.Errorf("the line lacks %s", v)
		}
	}
	// What two kakels settle on is one: settled again it stays.
	if again, _ := settle(t, &end, b); !SameSecretVersion(again, end) {
		t.Error("settled again with one of the two it changes")
	}
}

// Row 6: made apart, both kept; the later stays, the other named after its
// computer, with IDs every kakel makes the same.
func TestSecretRuleApart(t *testing.T) {
	a := first()
	b := edit(a, laptopID, "robin-laptop", 2000, "laptop")
	c := edit(a, desktopID, "robin-desktop", 3000, "desktop")
	end, splits := settle(t, &b, c)
	if len(splits) != 1 {
		t.Fatalf("two made apart keep %d more", len(splits))
	}
	if end.Item.Value != "desktop" || end.Item.Name != "GitHub" {
		t.Errorf("the later doesn't stay: %s, %s", end.Item.Name, end.Item.Value)
	}
	sp := splits[0].Version
	if sp.Item.Value != "laptop" || sp.Item.Name != "GitHub (robin-laptop)" {
		t.Errorf("the other is %s, %s", sp.Item.Name, sp.Item.Value)
	}
	if !ValidID(splits[0].ID) || splits[0].ID == recordID {
		t.Errorf("the other's record is %q", splits[0].ID)
	}
	if !end.On(b.V) || !end.On(c.V) {
		t.Error("the one that stays isn't on both")
	}
	// Settled again with either, it stays: two kakels that settle it don't go
	// on for ever.
	for _, v := range []SecretVersion{b, c} {
		if again, more := settle(t, &end, v); !SameSecretVersion(again, end) || len(more) > 0 {
			t.Error("settled again it changes")
		}
	}
}

// Row 7.
func TestSecretRuleDeleted(t *testing.T) {
	a := first()
	d := removed(a, desktopID, 2000)
	end, splits := settle(t, &a, d)
	if !end.Gone || end.Item == nil || end.Item.Value != "hunter2" || len(splits) > 0 {
		t.Errorf("a removal on the held settles to %+v", end)
	}
}

// Row 8: a removal made apart from an edit; the item stays, and what the
// removal held that the edit hasn't is kept, removed.
func TestSecretRuleDeletedApart(t *testing.T) {
	a := first()
	b := edit(a, laptopID, "robin-laptop", 3000, "kept")
	d := removed(a, desktopID, 2000)
	end, splits := settle(t, &b, d)
	if end.Gone || end.Item.Value != "kept" || len(splits) != 1 || !splits[0].Version.Gone {
		t.Errorf("an edit and a removal apart settle to %+v, %d more", end, len(splits))
	}
	// The remover had changed it first.
	z := edit(a, desktopID, "robin-desktop", 1500, "changed then removed")
	dz := removed(z, desktopID, 2000)
	end, splits = settle(t, &b, dz)
	if end.Gone || end.Item.Value != "kept" || len(splits) != 1 || !splits[0].Version.Gone || splits[0].Version.Item.Value != "changed then removed" {
		t.Errorf("an edit and a changed removal apart keep %v", values(end, splits))
	}
}

// Row 9.
func TestSecretRuleComesBack(t *testing.T) {
	a := first()
	d := removed(a, desktopID, 2000)
	b := edit(a, laptopID, "robin-laptop", 1500, "edited before it came")
	end, _ := settle(t, &d, b)
	if end.Gone || end.Item.Value != "edited before it came" {
		t.Errorf("an edit made apart from the removal held settles to %+v", end)
	}
}

// Row 10.
func TestSecretRuleTwoDeletions(t *testing.T) {
	a := first()
	d1 := removed(edit(a, laptopID, "robin-laptop", 1500, "one"), laptopID, 2000)
	d2 := removed(edit(a, desktopID, "robin-desktop", 1600, "two"), desktopID, 2100)
	end, splits := settle(t, &d1, d2)
	if !end.Gone || len(splits) != 1 || !splits[0].Version.Gone {
		t.Fatalf("two removals apart settle to %+v and %d more", end, len(splits))
	}
	if got := values(end, splits); !slices.Equal(got, []string{"one", "two"}) {
		t.Errorf("two removals apart keep %v", got)
	}
	// The same removed twice is one.
	e1, e2 := removed(a, laptopID, 2000), removed(a, desktopID, 2500)
	if end, splits := settle(t, &e1, e2); !end.Gone || len(splits) > 0 || end.GoneAt != 2500 {
		t.Errorf("the same removal twice settles to %+v, %d more", end, len(splits))
	}
}

// Row 11.
func TestSecretRuleMarker(t *testing.T) {
	d := removed(first(), desktopID, 2000)
	m1, m2 := SecretMarker(d), SecretMarker(d)
	if !m1.Marker() || m1.V != m2.V || !m1.On(d.V) || m1.Check() != nil {
		t.Errorf("the marker is %+v", m1)
	}
}

// Row 12.
func TestSecretRuleMarkerStays(t *testing.T) {
	a := first()
	m := SecretMarker(removed(a, desktopID, 2000))
	end, splits := settle(t, &m, a)
	if end.V != m.V || len(splits) > 0 {
		t.Errorf("an old one beside the marker settles to %+v", end)
	}
}

// Row 13.
func TestSecretRuleMarkerApart(t *testing.T) {
	a := first()
	m := SecretMarker(removed(a, desktopID, 2000))
	b := edit(a, laptopID, "robin-laptop", 1500, "away for a year")
	end, _ := settle(t, &m, b)
	if end.Gone || end.Item.Value != "away for a year" {
		t.Errorf("an edit apart from a marker settles to %+v", end)
	}
}

// Row 17: one ID, other content. Both kept.
func TestSecretRuleForgedID(t *testing.T) {
	a := first()
	f := a
	it := *a.Item
	it.Value = "forged"
	f.Item = &it
	end, splits := settle(t, &a, f)
	if got := values(end, splits); !slices.Equal(got, []string{"forged", "hunter2"}) {
		t.Errorf("a forged ID keeps %v", got)
	}
}

// Row 18: three made apart, in any order, keep all three.
func TestSecretRuleThreeApart(t *testing.T) {
	a := first()
	b := edit(a, laptopID, "robin-laptop", 2000, "b")
	c := edit(a, desktopID, "robin-desktop", 3000, "c")
	d := edit(a, strings.Repeat("d", 32), "robin-third", 4000, "d")
	one, s1 := SettleSecret(recordID, &b, []SecretVersion{c, d})
	two, s2 := SettleSecret(recordID, &b, []SecretVersion{d, c})
	if !SameSecretVersion(*one, *two) || len(s1) != len(s2) {
		t.Error("the order they came in counts")
	}
	if got := values(*one, s1); !slices.Equal(got, []string{"b", "c", "d"}) {
		t.Errorf("three apart keep %v", got)
	}
}

// A newer kakel's fields go on with every copy made of it, and the box is
// padded.
func TestSecretKeepsWhatItDoesntKnow(t *testing.T) {
	key := NumberedKey{Epoch: 3, Key: SecretsKey{1, 2, 3}}
	ring := SecretsRing{key}
	v := first()
	v.Unknown = jsontext.Value(`{"attachments":[{"name":"old"}]}`)
	v.Item.Unknown = jsontext.Value(`{"totp":"otpauth://totp/OPENSSH"}`)
	body, err := SealSecret("net", recordID, v, key)
	if err != nil {
		t.Fatal(err)
	}
	got, epoch, err := OpenSecret("net", recordID, body, ring)
	if err != nil || epoch != 3 {
		t.Fatalf("opened %d: %v", epoch, err)
	}
	if !bytes.Contains(got.Unknown, []byte("attachments")) || !bytes.Contains(got.Item.Unknown, []byte("OPENSSH")) {
		t.Errorf("the fields it doesn't know are gone: %s %s", got.Unknown, got.Item.Unknown)
	}
	next := edit(got, desktopID, "robin-desktop", 5000, "new")
	if !bytes.Contains(next.Unknown, []byte("attachments")) || !bytes.Contains(next.Item.Unknown, []byte("OPENSSH")) {
		t.Error("an edit drops the fields it doesn't know")
	}
	other := next
	other.Item = &SecretItem{Kind: "password", Name: "GitHub", User: "robin", Value: "new"}
	if SameSecret(next, other) {
		t.Error("two that differ in a field not known are the same")
	}
	var b SecretBody
	if err := decodeStrict(body, &b); err != nil || !slices.Contains([]int{256, 1024}, len(b.Box)-24-16) {
		t.Errorf("a small secret is %d bytes sealed", len(b.Box)-24-16)
	}
	// Another record, epoch or network doesn't open it.
	if _, _, err := OpenSecret("net", strings.Repeat("e", 32), body, ring); !errors.Is(err, ErrSecretJunk) {
		t.Errorf("moved to another record it opens: %v", err)
	}
	if _, _, err := OpenSecret("other", recordID, body, ring); !errors.Is(err, ErrSecretJunk) {
		t.Errorf("in another network it opens: %v", err)
	}
	if _, _, err := OpenSecret("net", recordID, body, SecretsRing{{Epoch: 2, Key: SecretsKey{9}}}); !errors.Is(err, ErrSecretWaits) {
		t.Errorf("with only an older key it says %v", err)
	}
	if _, _, err := OpenSecret("net", recordID, body, SecretsRing{{Epoch: 3, Key: SecretsKey{9}}, {Epoch: 4, Key: SecretsKey{8}}}); !errors.Is(err, ErrSecretJunk) {
		t.Errorf("with another key of its number it says %v", err)
	}
}

// What a hostile kakel seals with the key opens to a well formed version, or
// not at all, and settles without a loss.
func FuzzSecretFromAThief(f *testing.F) {
	key := NumberedKey{Epoch: 3, Key: SecretsKey{1, 2, 3}}
	good := first()
	raw, _ := jsonv2.Marshal(good)
	f.Add(raw)
	f.Add([]byte(`{"v":"` + strings.Repeat("0", 32) + `","by":"` + laptopID + `","at":1,"gone":true}`))
	f.Add([]byte(`{"v":"` + good.V + `","line":["` + good.V + `"],"by":"` + laptopID + `","at":1,"item":{"kind":"password","name":"x"}}`))
	f.Fuzz(func(t *testing.T, plain []byte) {
		padded := make([]byte, secretPad(len(plain)))
		if len(padded) > mostSecretPlain {
			return
		}
		padded[3] = byte(len(plain))
		padded[2] = byte(len(plain) >> 8)
		padded[1] = byte(len(plain) >> 16)
		copy(padded[4:], plain)
		nonce, box, err := sealbox.Seal(key.Key.derive("kakel-network-secret-v1"), padded, secretExtra("net", recordID, key.Epoch))
		if err != nil {
			t.Fatal(err)
		}
		body, _ := jsonv2.Marshal(SecretBody{Epoch: key.Epoch, Box: append(nonce, box...)})
		v, _, err := OpenSecret("net", recordID, body, SecretsRing{key})
		if err != nil {
			return
		}
		if err := v.Check(); err != nil {
			t.Fatalf("read a version that isn't well formed: %v", err)
		}
		held := good
		end, splits := SettleSecret(recordID, &held, []SecretVersion{v})
		if end == nil || end.Check() != nil {
			t.Fatal("settled to nothing, or to one that isn't well formed")
		}
		kept := values(*end, splits)
		if !slices.Contains(kept, good.Item.Value) && !end.On(good.V) && !slices.ContainsFunc(splits, func(s SplitSecret) bool { return s.Version.On(good.V) }) {
			t.Fatalf("the good one is gone: %v", kept)
		}
		for _, s := range splits {
			if s.Version.Check() != nil {
				t.Fatal("kept one that isn't well formed")
			}
		}
	})
}

// An SSH key's key file goes in the version with its passphrase, byte for
// byte; one without a key file, or with one over 32 KiB, isn't a version; and
// two that differ in their key files alone are two (row 30).
func TestASyncedSSHKeyHoldsItsKeyFile(t *testing.T) {
	key := NumberedKey{Epoch: 1, Key: SecretsKey{4}}
	file := []byte("-----BEGIN OPENSSH PRIVATE KEY-----\nb3BlbnNzaC1rZXktdjE=\n-----END OPENSSH PRIVATE KEY-----\n\x00\xff")
	v := first()
	v.Item = &SecretItem{Kind: KindSSHKey, Name: "id_ed25519", Value: "its passphrase", Key: file}
	body, err := SealSecret("net", recordID, v, key)
	if err != nil {
		t.Fatal(err)
	}
	got, _, err := OpenSecret("net", recordID, body, SecretsRing{key})
	if err != nil || !bytes.Equal(got.Item.Key, file) || got.Item.Value != "its passphrase" {
		t.Fatalf("opened %v: %+v", err, got.Item)
	}
	other := got
	o := *got.Item
	o.Key = append(bytes.Clone(file), '\n')
	other.Item = &o
	if SameSecret(got, other) {
		t.Error("two key files are the same content")
	}
	for _, k := range [][]byte{nil, make([]byte, MostSecretKey+1)} {
		bad := *got.Item
		bad.Key = k
		if bad.Check() == nil {
			t.Errorf("an SSH key with a key file of %d bytes is an item", len(k))
		}
	}
	// The largest that syncs fits a version, with the longest notes.
	big := SecretItem{Kind: KindSSHKey, Name: "id_rsa", Value: strings.Repeat("p", 1024), Key: make([]byte, MostSecretKey),
		Notes: strings.Repeat("n", MostSecretValue-1024)}
	if err := SecretItemFits(big); err != nil {
		t.Errorf("the largest SSH key that syncs doesn't fit: %v", err)
	}
}

// A password or a note never holds a key file: a record with one is refused.
func TestAPasswordOrANoteWithAKeyFileIsRefused(t *testing.T) {
	for _, kind := range []string{"password", "note"} {
		it := SecretItem{Kind: kind, Name: "Bank", Value: "v", Key: []byte("-----BEGIN OPENSSH PRIVATE KEY-----")}
		if err := it.Check(); !errors.Is(err, ErrMalformed) {
			t.Errorf("a %s with a key file: %v", kind, err)
		}
	}
	if err := (SecretItem{Kind: "totp", Name: "Bank", Key: []byte("x")}).Check(); err != nil {
		t.Errorf("a kind this kakel doesn't know, with a key: %v", err)
	}
}
