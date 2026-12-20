package netmember

import (
	"testing"
	"time"

	"github.com/marrasen/kakel/network"
)

// Review of #467. The invite's one line, broken over two as mail breaks it, is
// taken: base64 passes over line ends. The words are then made of the text with the
// line end in it, so an honest join shows other words on the two screens.
func TestReview467ABrokenLineGivesTheSameWords(t *testing.T) {
	laptop, _, _ := create(t, startRelay(t))
	inv, err := laptop.Invite(ctxOf(t), network.RoleServer, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	line := inv.Invite.String()
	k, err := Join(ctxOf(t), t.TempDir(), JoinRequest{Link: line[:76] + "\n" + line[76:], DeviceName: "cabin"}, time.Now())
	if err != nil {
		t.Skipf("refused, which is fine too: %v", err)
	}
	a, ok, err := laptop.Asked(ctxOf(t), inv.Invite, time.Now())
	if err != nil || !ok {
		t.Fatal(ok, err)
	}
	if k.Joining().Words != a.Words {
		t.Errorf("%q on the one that joins, %q on the one that lets it in", k.Joining().Words, a.Words)
	}
}
