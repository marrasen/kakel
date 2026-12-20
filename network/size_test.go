package network

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"fmt"
	"net/netip"
	"testing"
)

// The largest network anybody is likely to have comes to a tenth of what a
// version may be, so the limit never stands in anybody's way.
func TestABigNetworkIsFarBelowTheLimit(t *testing.T) {
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	some := func() []byte { b := make([]byte, 32); _, _ = rand.Read(b); return b }
	r := Roster{Format: Format, Network: NewID(), Version: 1, Admins: []ed25519.PublicKey{pub},
		RecoveryKey: some(), RecoveryBoxKey: some(), Epoch: 1, KeyCheck: some()}
	r.DoorKey = bytes.Repeat([]byte{7}, DoorKeySize)
	for i := range 60 {
		key := ed25519.PublicKey(some())
		d := Device{ID: DeviceID(key), DeviceKey: key, HostKey: some(), BoxKey: some(), Role: RoleServer}
		if i%2 == 0 {
			d.Role, d.Admin = RoleAdmin, some()
			r.Admins = append(r.Admins, d.Admin)
		}
		r.Devices = append(r.Devices, d)
	}
	var via [][]byte
	for i := range 6 {
		wg := some()
		via = append(via, wg)
		r.Relays = append(r.Relays, Relay{Address: HubAddress(), Pin: some(), WireGuard: &RelayWG{Key: wg, Port: 51820},
			Hub: &Hub{Device: r.Devices[i].ID, Port: 45900 + i, Hosts: []string{"hub.example.net", "192.168.100.200", "2001:db8::1234"}}})
	}
	for i := range 40 {
		r.Phones = append(r.Phones, Phone{ID: NewID(), WireGuard: some(), Addr: netip.AddrFrom4([4]byte{10, 98, 98, byte(i + 1)})})
	}
	for i := range 60 {
		r.PhoneAddrs = append(r.PhoneAddrs, PhoneAddr{Addr: netip.AddrPortFrom(netip.AddrFrom4([4]byte{10, 98, 99, byte(i + 2)}), 3773),
			Device: r.Devices[i].ID, Port: "A web page", Name: fmt.Sprintf("a-web-page.computer-%d.kakel", i), Via: via[:3]})
	}
	sr, _, err := Sign(r, key)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%d bytes", len(sr.Data))
	if len(sr.Data)*9 > MostRoster || len(sr.Data)*12 < MostRoster {
		t.Errorf("a big network's roster has %d bytes, and the limit of %d isn't about ten times that", len(sr.Data), MostRoster)
	}
}
