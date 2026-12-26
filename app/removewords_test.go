package app

import (
	"strings"
	"testing"

	"github.com/marrasen/kakel/network"
)

// The question of Remove from network… is short, in everyday words, and still
// says all one needs to decide: what the computer could see and do, that it
// keeps what it copied, and what removing it does (#577, 5). Each fact as it
// was: the ports it turned on, and its key taken off the machines this kakel
// reaches, which is not that it can sign in to none.
func TestRemoveWordsAreShortAndWhole(t *testing.T) {
	for role, facts := range map[network.Role][]string{
		network.RoleAdmin: {"could see your shared settings", "machines, their addresses, users, folders and host keys",
			"open windows on your computers with Everything", "What it copied, it keeps", "shut out of the network",
			"can't read what changes after", "Its key is taken off the shared machines this kakel reaches", "SSH agent stops answering it",
			"can't change who is in the network"},
		network.RoleServer: {"could see your shared settings", "use your SSH agent", "without asking or for 10 minutes",
			"use the ports of your computers it turned on", "What it copied, it keeps", "shut out of the network"},
	} {
		s := removeWords("robin-laptop", role, nil)
		for _, f := range facts {
			if !strings.Contains(s, f) {
				t.Errorf("%s: it doesn't say %q: %s", role, f, s)
			}
		}
		for _, w := range []string{"hub", "sealed", "hang up", "Until now", "opened for it", "can no longer sign in"} {
			if strings.Contains(s, w) {
				t.Errorf("%s: it says %q: %s", role, w, s)
			}
		}
		// It was 113 words for a laptop, and 141 for a server.
		if n, most := len(strings.Fields(s)), map[network.Role]int{network.RoleAdmin: 90, network.RoleServer: 110}[role]; n > most {
			t.Errorf("%s: %d words", role, n)
		}
	}
}
