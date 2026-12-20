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
	sealed, err := inv.Enrol(name, k.dev, k.key, nil)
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
	if w := wordsOf(t, inv, inv.String(), enrolWith(t, old, "cabin")); w != "" {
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
