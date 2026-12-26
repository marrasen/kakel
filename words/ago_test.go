package words

import (
	"testing"
	"time"
)

func TestAgoSaysItShort(t *testing.T) {
	for d, want := range map[time.Duration]string{
		10 * time.Second:          "just now",
		5 * time.Minute:           "5 min ago",
		3*time.Hour + time.Minute: "3 h ago",
		47 * time.Hour:            "47 h ago",
		50 * time.Hour:            "2 days ago",
	} {
		if got := Ago(d); got != want {
			t.Errorf("Ago(%v) = %q, want %q", d, got, want)
		}
	}
}
