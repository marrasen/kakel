package app

import (
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"

	"github.com/marrasen/kakel/machines"
	"github.com/marrasen/kakel/remote"
)

// A key listed on one kakel is in the block every admin kakel writes to
// a shared machine, beside the admin kakels' own device keys, and a dial
// to a shared machine offers this kakel's device key first.
func TestAListedKeyGoesToTheSharedMachines(t *testing.T) {
	l := startNetLaptop(t)
	a := sharingApp(t, l.m, t.TempDir())
	r, err := l.m.Roster()
	must(t, err)
	a.net.roster = r
	must(t, a.book.Put(remote.Host{Name: "picard", Address: "picard.example"}, ""))
	picard, _ := a.book.Lookup("picard")
	a.st.Saved = a.book.Hosts()
	a.handle(ShareMachine{Machine: machines.ID(picard.ID)})
	waitFor(t, a, "picard shared", func() bool { _, ok := sharedNamed(a, "picard"); return ok && a.netsh.writing == 0 })
	sh, _ := sharedNamed(a, "picard")

	const line = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOqYLvL0QOBpn1xRmq7qhP9qWnYCi1l8k6s3oBzVbJ9d marcus@phone"
	a.handle(NetworkAddKey{Line: line})
	waitFor(t, a, "the key written", func() bool { return a.netsh.writing == 0 })
	a.handle(NetworkAddKey{Line: "not a key"})
	if !failedNotice(a, "Couldn't add the key") {
		t.Error("a line that isn't a key was not refused")
	}

	b := sharingApp(t, l.m, t.TempDir())
	b.net.roster = r
	b.netReadShared()
	waitFor(t, b, "the list on the other kakel", func() bool { return len(b.netKeysState().Listed) == 1 })
	sm := b.netsh.machines[sh.ID]
	lines := b.netAuthLines(sm)
	device, err := l.m.DeviceSigner()
	must(t, err)
	mine := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(device.PublicKey())))
	if len(lines) != 2 || !strings.HasPrefix(lines[0], mine+" kakel:") || lines[1] != line {
		t.Fatalf("the block holds %q", lines)
	}

	cfg := b.hostConfig(sh)
	if cfg.First == nil || string(cfg.First.PublicKey().Marshal()) != string(device.PublicKey().Marshal()) {
		t.Fatal("a dial to a shared machine doesn't offer the device key first")
	}

	// Taken off the list, it leaves the block.
	b.handle(NetworkRemoveKey{Fingerprint: b.netKeysState().Listed[0].Fingerprint})
	waitFor(t, b, "the key removed", func() bool { return b.netsh.writing == 0 && len(b.netKeysState().Listed) == 0 })
	if lines := b.netAuthLines(sm); len(lines) != 1 {
		t.Fatalf("after removing, the block holds %q", lines)
	}
}

// Forward agent is kept on this kakel alone, and held shells are given
// the agent socket while it is in a network.
func TestForwardAgentIsKeptHere(t *testing.T) {
	l := startNetLaptop(t)
	a := sharingApp(t, l.m, t.TempDir())
	a.handle(NetworkForwardAgent{Device: "dev1", On: true})
	if !a.netForwards("dev1") {
		t.Fatal("Forward agent didn't turn on")
	}
	if got := readHere(l.m).Kakels["dev1"]; !got.ForwardAgent {
		t.Fatal("Forward agent isn't kept in here.json")
	}
	a.handle(NetworkForwardAgent{Device: "dev1", On: false})
	if a.netForwards("dev1") || readHere(l.m).Kakels["dev1"].ForwardAgent {
		t.Fatal("Forward agent didn't turn off")
	}
	env := a.netAgentEnv(true)
	if len(env) != 1 || !strings.HasPrefix(env[0], "SSH_AUTH_SOCK=") {
		t.Fatalf("a held shell is given %q", env)
	}
}
