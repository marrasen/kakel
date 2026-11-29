package term

import (
	"strings"
	"testing"
	"time"

	"github.com/marrasen/kakel/input"
)

// typeAnswer types one letter and presses return, which answers an ask.
func typeAnswer(t *testing.T, term *Terminal) {
	t.Helper()
	if _, err := term.HandleKey(input.Event{Kind: input.Text, Rune: 'x', NormalText: true}); err != nil {
		t.Fatalf("typing: %v", err)
	}
	if _, err := term.HandleKey(input.Event{Kind: input.KeyPress, Key: input.KeyEnter}); err != nil {
		t.Fatalf("pressing return: %v", err)
	}
}

// await waits for an ask up to d and reports whether it ended and was answered.
func await(term *Terminal, ask *SecretAsk, d time.Duration) (ended, answered bool) {
	return term.AwaitSecret(ask, d, nil)
}

func TestAskingAgainForTheSameSecretWaitsOnTheSameAsk(t *testing.T) {
	term, _ := newTestTerm(t, 80, 10, Config{})
	first := term.WaitForSecret("-- the password --", time.Minute)
	second := term.WaitForSecret("-- the password --", time.Minute)
	if first != second {
		t.Fatal("asking again for the same thing started a second ask")
	}
	if strings.TrimSpace(term.Text()) != "" {
		t.Errorf("the ask is written on the program's screen:\n%s", term.Text())
	}
	typeAnswer(t, term)
	if ended, answered := await(term, first, 0); !ended || !answered {
		t.Fatal("the user typed, and the ask did not end answered")
	}
}

func TestAnAnswerTypedBetweenCallsReachesTheNextCall(t *testing.T) {
	term, _ := newTestTerm(t, 80, 10, Config{})
	first := term.WaitForSecret("-- the password --", time.Minute)
	if ended, _ := await(term, first, time.Millisecond); ended {
		t.Fatal("the ask ended before anybody typed")
	}
	typeAnswer(t, term)

	again := term.WaitForSecret("-- the password --", time.Minute)
	if ended, answered := await(term, again, 0); !ended || !answered {
		t.Fatal("the answer typed between two calls did not reach the second")
	}
	if strings.TrimSpace(term.Text()) != "" {
		t.Errorf("the ask is written on the program's screen:\n%s", term.Text())
	}

	// Collected once, so the call after that asks afresh.
	third := term.WaitForSecret("-- the password --", time.Minute)
	if ended, _ := await(term, third, 0); ended {
		t.Fatal("an answer already collected was handed out again")
	}
}

func TestAnAnswerAWaitingCallTookIsNotHandedOutAgain(t *testing.T) {
	term, _ := newTestTerm(t, 80, 10, Config{})
	first := term.WaitForSecret("-- the password --", time.Minute)
	got := make(chan bool, 1)
	go func() {
		_, answered := await(term, first, 5*time.Second)
		got <- answered
	}()
	waitUntil(t, func() bool {
		term.secretMu.Lock()
		defer term.secretMu.Unlock()
		return first.waiting == 1
	})
	typeAnswer(t, term)
	if !<-got {
		t.Fatal("the waiting call was not told the user typed")
	}
	next := term.WaitForSecret("-- the password --", time.Minute)
	if ended, _ := await(term, next, 0); ended {
		t.Fatal("an answer a waiting call took was handed out again")
	}
}

// waitUntil polls ok for up to five seconds.
func waitUntil(t *testing.T, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatal("waited five seconds")
		}
		time.Sleep(time.Millisecond)
	}
}

func TestAskingForAnotherSecretEndsTheFirstAsk(t *testing.T) {
	term, _ := newTestTerm(t, 80, 10, Config{})
	first := term.WaitForSecret("-- the password --", time.Minute)
	second := term.WaitForSecret("-- the passphrase --", time.Minute)
	if ended, answered := await(term, first, 0); !ended || answered {
		t.Fatal("the first ask is still waiting after another replaced it")
	}
	if ended, _ := await(term, second, 0); ended || !term.AskedForASecret() {
		t.Fatal("the second ask is not waiting")
	}
	if got := term.SecretAsked(); got != "-- the passphrase --" {
		t.Errorf("the pane says it asks for %q", got)
	}
	if strings.TrimSpace(term.Text()) != "" {
		t.Errorf("the asks are written on the program's screen:\n%s", term.Text())
	}
}

func TestAnAskNobodyAnswersEndsOnItsOwn(t *testing.T) {
	term, _ := newTestTerm(t, 80, 10, Config{})
	ask := term.WaitForSecret("-- the password --", 20*time.Millisecond)
	ended, answered := await(term, ask, 5*time.Second)
	if !ended {
		t.Fatal("the ask was still waiting long after its time ran out")
	}
	if answered || term.AskedForASecret() {
		t.Fatal("the ask ran out of time and still counts as answered or waiting")
	}
}

func TestAKeptAnswerGoesWhenTheAskEnds(t *testing.T) {
	term, _ := newTestTerm(t, 80, 10, Config{})
	first := term.WaitForSecret("-- the password --", time.Minute)
	if ended, _ := await(term, first, time.Millisecond); ended {
		t.Fatal("the ask ended before anybody typed")
	}
	typeAnswer(t, term)
	// The pane is taken back, or its program ends, before anybody collects the answer.
	term.EndSecret(nil)
	again := term.WaitForSecret("-- the password --", time.Minute)
	if ended, _ := await(term, again, 0); ended {
		t.Fatal("an answer kept from before the pane was taken back was handed out")
	}
}

// What is asked for is the pane's to show while the ask stands, and
// nothing once it has ended.
func TestWhatIsAskedForLastsAsLongAsTheAsk(t *testing.T) {
	term, _ := newTestTerm(t, 80, 10, Config{})
	if got := term.SecretAsked(); got != "" {
		t.Fatalf("asking for nothing, the pane says it asks for %q", got)
	}
	ask := term.WaitForSecret("the sudo password", time.Minute)
	if got := term.SecretAsked(); got != "the sudo password" {
		t.Fatalf("the pane says it asks for %q", got)
	}
	select {
	case <-ask.Done():
		t.Fatal("the ask is done before anybody typed")
	default:
	}
	typeAnswer(t, term)
	select {
	case <-ask.Done():
	default:
		t.Fatal("the user answered, and the ask is not done")
	}
	if got := term.SecretAsked(); got != "" {
		t.Fatalf("answered, the pane still says it asks for %q", got)
	}
}

// What a guest types on its lane answers an ask as typing here does: the
// characters, then a return. A return alone, and keys that move the
// cursor, are no answer.
func TestTypingOnALaneAnswersAnAsk(t *testing.T) {
	for _, c := range []struct {
		name   string
		typed  []string
		answer bool
	}{
		{"letters then return", []string{"hunter2", "\r"}, true},
		{"all in one", []string{"hunter2\r"}, true},
		{"a newline", []string{"x\n"}, true},
		{"a return alone", []string{"\r"}, false},
		{"arrows then return", []string{"\x1b[A", "\x1bOB", "\r"}, false},
		{"a paste with a return", []string{"\x1b[200~hunter2\r\x1b[201~"}, true},
		{"a paste then return", []string{"\x1b[200~hunter2\x1b[201~", "\r"}, true},
		{"letters alone", []string{"hunter2"}, false},
		{"an arrow cut in two, then return", []string{"\x1b", "[A", "\r"}, false},
		{"an arrow cut after its bracket", []string{"\x1b[", "A\r"}, false},
		{"a paste's mark cut in two", []string{"\x1b[20", "0~hunter2\x1b[201~", "\r"}, true},
		{"an old mouse report, then return", []string{"\x1b[M ab", "\r"}, false},
		{"letters in UTF-8, then return", []string{"lösen", "\r"}, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			term, _ := newTestTerm(t, 80, 10, Config{})
			ask := term.WaitForSecret("the password", time.Minute)
			l := term.Lane()
			defer l.Close()
			for _, s := range c.typed {
				if n := l.Type([]byte(s)); n != len(s) {
					t.Fatalf("the lane took %d of %q", n, s)
				}
			}
			ended, answered := await(term, ask, 0)
			if ended != c.answer || answered != c.answer {
				t.Fatalf("typed %q: ended %v, answered %v; want %v", c.typed, ended, answered, c.answer)
			}
		})
	}
}
