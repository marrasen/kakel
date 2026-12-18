//go:build !js

package relay

import (
	"bytes"
	"crypto/ed25519"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/marrasen/kakel/network"
)

func testHubLine(t *testing.T) HubLine {
	t.Helper()
	pub, _, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	host, _, _ := ed25519.GenerateKey(nil)
	return HubLine{Port: 24873, Hosts: []string{"home.example.net"}, LAN: []string{"192.0.2.20:24873"}, TCP: true,
		Pin: bytes.Repeat([]byte{1}, 32), Door: NewDoorKey(), WireGuard: bytes.Repeat([]byte{2}, 32), Token: "abcd-efgh-ijkl",
		Device: pub, Host: host, Box: bytes.Repeat([]byte{3}, 32)}
}

// A hub's line reads back as it was written, also with kakel's printout
// around it, and names its kakel as a server. A line cut short, changed or
// from a newer kakel is refused in words that say none of it: it holds the
// claim token and the door key, and errors go to the Window Log.
func TestAHubLineReadsBack(t *testing.T) {
	l := testHubLine(t)
	s := l.String()
	if !strings.HasPrefix(s, "kakelhub1.") || strings.ContainsAny(s, " \n") || !IsHubLine("  "+s) {
		t.Fatalf("the line %q", s)
	}
	got, err := ParseHubLine("paste this one line:\n\n    " + s + "\n\nThe line stays good")
	if err != nil {
		t.Fatal(err)
	}
	if got.String() != s {
		t.Fatalf("read back %+v", got)
	}
	k := got.Kakel()
	if k.Role != network.RoleServer || k.ID != network.DeviceID(l.Device) {
		t.Errorf("its kakel %+v", k)
	}
	for _, bad := range []string{s[:len(s)-6], s + "x!", "kakelhub2." + s[len("kakelhub1."):], "kakel-claim udp=1"} {
		_, err := ParseHubLine(bad)
		if err == nil {
			t.Errorf("%q was read", bad)
			continue
		}
		if strings.Contains(err.Error(), l.Token) || strings.Contains(err.Error(), s[10:30]) {
			t.Errorf("the error says a piece of the line: %v", err)
		}
	}
	newer := "kakelhub2." + s[len("kakelhub1."):]
	for _, around := range []string{s, newer, "paste this one line:\n\n    " + s + "\n\nThe line stays good", "the line:\n    " + newer + "\n"} {
		if !IsHubLine(around) {
			t.Errorf("not taken for a hub's line: %q", around)
		}
	}
	for _, host := range []string{"home.example.net:7443", "kakelhub2.example.net:7443", "my-kakelhub2.example.net:7443"} {
		if IsHubLine(host) {
			t.Errorf("%q is taken for a hub's line", host)
		}
	}
	if _, err := ParseHubLine("the line:\n    " + newer + "\n"); err == nil || !strings.Contains(err.Error(), "newer kakel") {
		t.Errorf("a newer kakel's line, with text around it: %v", err)
	}
	if _, err := ParseHubLine("kakelhub2.x"); err == nil || !strings.Contains(err.Error(), "newer kakel") {
		t.Errorf("a newer line: %v", err)
	}
}

// A hub kept in a folder has the same claim at every start until it is
// used: the same keys and token, said to be new only the first time. A
// token whose hash went is made anew. Claimed, it has none, and the token
// kept goes with the claim.
func TestAHubKeepsItsClaimUntilItIsUsed(t *testing.T) {
	dir := t.TempDir()
	first, err := KeptHubClaim(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !first.Fresh || first.Token == "" || len(first.Pin) != 32 || len(first.Door) != DoorKeyBytes {
		t.Fatalf("first %+v", first)
	}
	again, err := KeptHubClaim(dir)
	if err != nil {
		t.Fatal(err)
	}
	if again.Fresh || again.Token != first.Token || !bytes.Equal(again.Pin, first.Pin) || !bytes.Equal(again.Door, first.Door) ||
		again.WireGuard != first.WireGuard {
		t.Fatalf("again %+v, first %+v", again, first)
	}
	if !claimFits(dir, again.Token) {
		t.Fatal("the token kept isn't the one the hub waits for")
	}
	if info, err := os.Stat(filepath.Join(dir, NetworkClaimTokenFile)); err != nil || runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0 {
		t.Fatalf("the token is kept as %v, %v", info, err)
	}
	if err := os.Remove(filepath.Join(dir, NetworkClaimFile)); err != nil {
		t.Fatal(err)
	}
	other, err := KeptHubClaim(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !other.Fresh || other.Token == first.Token || !claimFits(dir, other.Token) {
		t.Fatalf("with its hash gone, the token %+v", other)
	}
	if err := writeOwner(dir, &networkOwner{Network: network.NewID(), Genesis: bytes.Repeat([]byte{4}, 32), RecoveryKey: bytes.Repeat([]byte{5}, 32)}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, NetworkClaimTokenFile)); err == nil {
		t.Error("the token is still kept once the hub is claimed")
	}
	if _, err := KeptHubClaim(dir); err != ErrHubClaimed {
		t.Errorf("claimed, it gave %v", err)
	}
}
