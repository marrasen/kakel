package upgrade_test

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/marrasen/kakel/internal/keyseal"
	"github.com/marrasen/kakel/netmember"
	"github.com/marrasen/kakel/network"
)

// A kakel of this release that holds the version that let it in, and is
// removed before its key comes, says that it was removed also where the relay
// and the laptop that removed it are of beta.32.
func TestAJoinRemovedOverAnOldRelaySaysRemoved(t *testing.T) {
	keyseal.Off = true
	dir := t.TempDir()
	rootA, rootB := filepath.Join(dir, "a"), filepath.Join(dir, "b")
	at := map[string]string{}
	beta32.start(t, &at, "relay", t.TempDir(), "127.0.0.1:0")
	beta32.run(t, nil, "create", rootA, at["addr"], at["fingerprint"], at["claim"])
	var inv struct{ Link, ID string }
	beta32.run(t, &inv, "invite", rootA, string(network.RoleServer))
	b, err := netmember.Join(ctx(t), rootB, netmember.JoinRequest{Link: inv.Link, DeviceName: "cabin"}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	beta32.run(t, nil, "approve", rootA, inv.ID)
	if _, err := b.Pull(ctx(t)); err != nil {
		t.Fatal(err)
	}
	if _, in := b.Device(); !in {
		t.Fatal("it doesn't hold the version that lets it in")
	}
	beta32.run(t, nil, "remove", rootA, b.Info.Device)
	awaitStand(t, b, netmember.JoinRemoved)
}
