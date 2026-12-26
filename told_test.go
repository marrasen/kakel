package main

import (
	"errors"
	"fmt"
	"testing"
)

// An error of a command a person typed is said as a sentence, and found
// as one however it is wrapped.
func TestAToldErrorIsASentence(t *testing.T) {
	for in, want := range map[string]string{
		"-network-join: this invite ran out": "-network-join: this invite ran out.",
		"it stopped. Make a new one there":   "it stopped. Make a new one there.",
		"Is it on?":                          "Is it on?",
		"type this once:":                    "type this once:",
		"  ends in a full stop already.  ":   "ends in a full stop already.",
	} {
		if got := sentence(in); got != want {
			t.Errorf("sentence(%q) is %q", in, got)
		}
	}
	if told(nil) != nil {
		t.Fatal("no error is told as one")
	}
	inner := errors.New("stopped")
	var te toldError
	if err := fmt.Errorf("wrapped: %w", told(inner)); !errors.As(err, &te) || !errors.Is(err, inner) {
		t.Fatal("a told error wrapped is no longer found")
	}
}
