package app

import (
	"slices"
	"testing"
)

// shownNotices are the notices a shows, closes left out.
func shownNotices(a *app) []Notice {
	return slices.DeleteFunc(slices.Clone(a.st.Notices), func(n Notice) bool { return n.Close })
}

// A place the relay has had, lost as a lid shuts and back as it opens,
// tells nothing; lost for long, it tells once, however long it stays
// lost; and back, its notice goes from every window.
func TestARelayLostForAMomentTellsNothing(t *testing.T) {
	front, other := &ownWin{id: 1}, &ownWin{id: 2}
	a := &app{wins: []*ownWin{front, other}, cur: front}
	var w relayWoe
	a.relayHad(&w)
	if len(a.st.Notices) != 0 {
		t.Fatalf("the relay having the place posted %v", a.st.Notices)
	}
	// Lost and had again, over and over, as a sleeping computer's
	// network comes and goes.
	for range 10 {
		for range lostTries - 1 {
			a.relayLost(&w, "k", "Couldn't reach the relay", "the connection to it was lost")
		}
		a.relayHad(&w)
	}
	if n := shownNotices(a); len(n) != 0 {
		t.Fatalf("a relay lost for a moment, again and again, showed %d notices", len(n))
	}
	// Lost for good.
	for range 3 * lostTries {
		a.relayLost(&w, "k", "Couldn't reach the relay", "the connection to it was lost")
	}
	n := shownNotices(a)
	if len(n) != 1 || n[0].Key != "k" || n[0].Kind != NoticeFailed || n[0].win != front.id {
		t.Fatalf("a relay lost for good showed %+v, not one failure keyed k in the window in front", n)
	}
	if w.reached || w.trouble != "the connection to it was lost" {
		t.Fatalf("lost, the place says reached %v, trouble %q", w.reached, w.trouble)
	}
	// Back: the notice goes, from whichever window shows it.
	a.relayHad(&w)
	var closed []int
	for _, n := range a.st.Notices {
		if n.Close && n.Key == "k" {
			closed = append(closed, n.win)
		}
	}
	if !slices.Equal(closed, []int{front.id, other.id}) {
		t.Fatalf("back, the notice was taken from windows %v, not both", closed)
	}
	if !w.reached || w.trouble != "" {
		t.Fatalf("back, the place says reached %v, trouble %q", w.reached, w.trouble)
	}
	// Had again, it takes nothing more away.
	before := len(a.st.Notices)
	a.relayHad(&w)
	if len(a.st.Notices) != before {
		t.Fatal("the relay having the place still took away a notice no longer up")
	}
}

// A place the relay has not had since it started tells of its first
// failure at once: whoever just turned it on hears why it isn't working.
func TestARelayNeverHadTellsAtOnce(t *testing.T) {
	a := &app{wins: []*ownWin{{id: 1}}}
	a.cur = a.wins[0]
	var w relayWoe
	a.relayLost(&w, "k", "Couldn't reach the relay", "it refused the token")
	a.relayLost(&w, "k", "Couldn't reach the relay", "it refused the token")
	if n := shownNotices(a); len(n) != 1 || n[0].Body != "it refused the token\n\nkakel keeps trying." {
		t.Fatalf("a relay never had showed %+v, not one notice of why", n)
	}
}
