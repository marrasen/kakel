package app

import (
	"strings"
	"testing"
)

// Where there are no secrets yet, no sentence says "your 0 passwords" (#577,
// 10).
func TestNoSecretsAreNotCountedAsZero(t *testing.T) {
	for n, want := range map[int]string{0: "passwords, notes and SSH keys", 1: "1 password, note or SSH key", 3: "3 passwords, notes and SSH keys"} {
		if got := secretsCounted(n); got != want || strings.Contains(got, "0 ") {
			t.Errorf("%d: %q", n, got)
		}
	}
}
