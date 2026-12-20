package network

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// wordsJoin is an invite and an enrolment made with it.
func wordsJoin(t *testing.T) (inv Invite, sealed []byte) {
	t.Helper()
	inv, err := NewInvite(newNet(t).r1, RoleServer, time.Minute, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return inv, enrolWith(t, inv, "cabin")
}

func enrolWith(t *testing.T, inv Invite, name string) []byte {
	t.Helper()
	k := newMember(t, inv.Role)
	sealed, err := inv.Enrol(name, k.dev, k.key, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	return sealed
}

func wordsOf(t *testing.T, inv Invite, text string, sealed []byte) string {
	t.Helper()
	w, err := inv.JoinWords(text, sealed)
	if err != nil {
		t.Fatal(err)
	}
	return w
}

// Both sides make the same four words, the joining one from the line it was
// handed and the other from its own invite. Anything swapped on the way, in the
// invite or in what the joining kakel sent, gives others.
func TestBothSidesOfAJoinShowTheSameWords(t *testing.T) {
	inv, sealed := wordsJoin(t)
	parsed, err := ParseInvite("  " + inv.String() + "\n")
	if err != nil {
		t.Fatal(err)
	}
	mine := wordsOf(t, parsed, "  "+inv.String()+"\n", sealed)
	if n := len(strings.Fields(mine)); n != 4 {
		t.Fatalf("%d words: %q", n, mine)
	}
	if host := wordsOf(t, inv, inv.String(), sealed); host != mine {
		t.Fatalf("%q on one screen, %q on the other", mine, host)
	}
	if other := wordsOf(t, inv, inv.String(), enrolWith(t, inv, "cabin")); other == mine {
		t.Error("another computer's keys give the same words")
	}
	// Somebody in between hands on an invite to a relay of their own.
	swapped := inv
	swapped.Relays = []Relay{{Address: "elsewhere.example:4433", Pin: bytes.Repeat([]byte{7}, 32)}}
	if other := wordsOf(t, swapped, swapped.String(), sealed); other == mine {
		t.Error("another relay in the invite gives the same words")
	}
	if _, err := inv.JoinWords(inv.String(), append([]byte{1}, sealed...)); err == nil {
		t.Error("a damaged enrolment gives words")
	}
}

// olderEnrol is what a kakel of v0.12.2-beta.32 sends with inv: it says nothing of
// the words.
func olderEnrol(t *testing.T, inv Invite, k member) []byte {
	t.Helper()
	sealed, err := inv.sealEnrolment(Enrolment{Network: inv.Network, Invite: inv.ID(), Name: "cabin", Device: k.dev}, k.key)
	if err != nil {
		t.Fatal(err)
	}
	return sealed
}

// The invite's line, broken as mail breaks it, is the same invite, and gives the
// same words.
func TestABrokenLineGivesTheSameWords(t *testing.T) {
	inv, sealed := wordsJoin(t)
	line := inv.String()
	want := wordsOf(t, inv, line, sealed)
	for _, broken := range []string{line[:76] + "\n" + line[76:], line[:76] + "\r\n  " + line[76:], line[:76] + " " + line[76:]} {
		got, err := ParseInvite(broken)
		if err != nil {
			t.Errorf("%q isn't taken: %v", broken, err)
			continue
		}
		if w := wordsOf(t, got, broken, sealed); w != want {
			t.Errorf("%q whole, %q broken", want, w)
		}
	}
}

// Neither side shows words where the other doesn't know them.
func TestNoWordsWithAnOlderKakel(t *testing.T) {
	inv, _ := wordsJoin(t)
	// One made by an older kakel doesn't say it knows them.
	old := inv
	old.Words = false
	if strings.Contains(jsonOf(t, old), "words") {
		t.Fatal("an invite without words names them")
	}
	if w := wordsOf(t, old, old.String(), enrolWith(t, old, "cabin")); w != "" {
		t.Errorf("with an older kakel's invite: %q", w)
	}
	// An older kakel that joins doesn't say so either.
	if w := wordsOf(t, inv, inv.String(), olderEnrol(t, inv, newMember(t, inv.Role))); w != "" {
		t.Errorf("with an older kakel that joins: %q", w)
	}
}

func jsonOf(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// No word is in two of the sets to pick from.
func TestOtherWordsShareNoWord(t *testing.T) {
	const words = "toy race brave help"
	for range 200 {
		sets, err := OtherWords(words, 2)
		if err != nil || len(sets) != 2 {
			t.Fatal(sets, err)
		}
		seen := map[string]bool{}
		for _, w := range strings.Fields(words + " " + strings.Join(sets, " ")) {
			if seen[w] {
				t.Fatalf("%q is there twice: %q", w, sets)
			}
			seen[w] = true
		}
		if len(seen) != 12 {
			t.Fatalf("%d words: %q", len(seen), sets)
		}
	}
}

// Two releases that are to show the same words must make them the same way.
func TestFourWordsDoNotChange(t *testing.T) {
	for want, in := range map[string][3]string{
		"toy race brave help":        {"a", "one", "two"},
		"chef range vacuum taste":    {"b", "one", "two"},
		"regret program excite hill": {"a", "onet", "wo"},
	} {
		if got := FourWords(in[0], []byte(in[1]), []byte(in[2])); got != want {
			t.Errorf("%q: %q, not %q", in, got, want)
		}
	}
	if joinWordsFor != "let a kakel in to a network" {
		t.Error("another purpose gives other words than released kakels show")
	}
}

// Somebody who sees the invite on its way to the new computer
// hands on one of their own: their relay and their roster, the same secret, and
// without the word that its maker knows the four words. The new computer, though it
// knows the words, then shows its fingerprint and says that it knows no words. They
// pass its enrolment on untouched. The computer that made the invite asks about the
// very same fingerprint, and the new computer trusts their roster.
func TestASwappedInviteWithoutItsWordsIsToldApart(t *testing.T) {
	home := newNet(t)
	inv, err := NewInvite(home.r1, RoleServer, time.Minute, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	// A network of theirs, with the same ID.
	theirs := newNet(t)
	r := *theirs.r1
	r.Network = inv.Network
	sr, evil, err := Sign(r, theirs.adminA)
	if err != nil {
		t.Fatal(err)
	}
	swapped := inv
	swapped.Relays = []Relay{{Address: "elsewhere.example:4433", Pin: bytes.Repeat([]byte{7}, 32)}}
	swapped.RosterHash, swapped.Words = evil.Hash(), false

	got, err := ParseInvite(swapped.String())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Trust(sr, got.RosterHash); err != nil {
		t.Fatalf("the new computer doesn't take their roster: %v", err)
	}
	k := newMember(t, got.Role)
	sealed, err := got.Enrol("cabin", k.dev, k.key, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	shown := wordsOf(t, got, swapped.String(), sealed)
	asked := wordsOf(t, inv, inv.String(), sealed)
	e, err := inv.OpenEnrolment(sealed, time.Now())
	if err != nil {
		t.Fatalf("the computer that made the invite doesn't take it: %v", err)
	}
	if shown == "" && asked == "" && e.Device.Fingerprint() == k.dev.Fingerprint() {
		t.Errorf("two kakels that know the words both show %s, though the invite was swapped for one to another relay and roster", e.Device.Fingerprint())
	}
}

// What each screen shows with somebody in between, who read the invite and can change
// it, the enrolment, or both. Only where one of the two is an older kakel can they
// have both show the same: see joinwords.go.
func TestSomebodyInBetweenAJoin(t *testing.T) {
	// What an honest user sees on the two screens.
	screens := func(t *testing.T, given, made Invite, k member, sent, came []byte) (joins, asks string) {
		t.Helper()
		if joins = wordsOf(t, given, given.String(), sent); joins == "" {
			joins = k.dev.Fingerprint()
		}
		e, err := made.OpenEnrolment(came, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		if asks = wordsOf(t, made, made.String(), came); asks == "" {
			asks = e.Device.Fingerprint()
		}
		return joins, asks
	}
	theirs := func(i Invite, words bool) Invite {
		i.Relays = []Relay{{Address: "elsewhere.example:4433", Pin: bytes.Repeat([]byte{7}, 32)}}
		i.RosterHash, i.Words = bytes.Repeat([]byte{9}, 32), words
		return i
	}
	for name, c := range map[string]struct {
		// given is what the joining kakel gets of the invite made.
		given func(Invite) Invite
		// older says that the joining kakel is, and swap that the enrolment is
		// changed for one of theirs, which says nothing of the words.
		older, swap bool
		same        bool
	}{
		"nothing changed":                       {func(i Invite) Invite { return i }, false, false, true},
		"the invite":                            {func(i Invite) Invite { return theirs(i, true) }, false, false, false},
		"the invite, and no words":              {func(i Invite) Invite { return theirs(i, false) }, false, false, false},
		"the enrolment":                         {func(i Invite) Invite { return i }, false, true, false},
		"both":                                  {func(i Invite) Invite { return theirs(i, true) }, false, true, false},
		"both, and no words":                    {func(i Invite) Invite { return theirs(i, false) }, false, true, false},
		"nothing changed, an older one joins":   {func(i Invite) Invite { return i }, true, false, true},
		"the enrolment, an older one joins":     {func(i Invite) Invite { return i }, true, true, false},
		"the invite, as an older one joins (!)": {func(i Invite) Invite { return theirs(i, true) }, true, false, true},
	} {
		t.Run(name, func(t *testing.T) {
			made, _ := wordsJoin(t)
			given := c.given(made)
			k := newMember(t, made.Role)
			sent, err := given.Enrol("cabin", k.dev, k.key, nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			if c.older {
				sent = olderEnrol(t, given, k)
			}
			came := sent
			if c.swap {
				came = olderEnrol(t, made, newMember(t, made.Role))
			}
			joins, asks := screens(t, given, made, k, sent, came)
			if c.older {
				joins = k.dev.Fingerprint()
			}
			if (joins == asks) != c.same {
				t.Errorf("the one that joins shows %s, and the other %s", joins, asks)
			}
		})
	}
	// An older kakel that made the invite shows the fingerprint whatever came. What
	// the joining one signed can't be made to say less.
	made, _ := wordsJoin(t)
	k := newMember(t, made.Role)
	sent, err := made.Enrol("cabin", k.dev, k.key, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	e, data, err := made.openSealed(sent)
	if err != nil || !e.KnowsWords || !strings.Contains(string(data), `"words":true`) {
		t.Fatalf("%+v, %v", e, err)
	}
	e.KnowsWords = false
	bent, err := made.sealEnrolment(e, newMember(t, made.Role).key)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := made.OpenEnrolment(bent, time.Now()); err == nil {
		t.Error("the word is taken out, and it is taken")
	}
}
