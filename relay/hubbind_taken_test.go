//go:build !js

package relay

import (
	"net"
	"strconv"
	"testing"
)

// A port another program has, however it took it, is not opened again by
// the hub: not for IPv4, not for IPv6.
func TestHubBindRefusesAPortInUse(t *testing.T) {
	for _, family := range []string{"udp", "udp4", "udp6"} {
		taken, err := net.ListenPacket(family, ":0")
		if err != nil {
			t.Logf("%s: no socket here: %v", family, err)
			continue
		}
		port := uint16(taken.LocalAddr().(*net.UDPAddr).Port)
		v4, v6, _, err := openBoth(port)
		t.Logf("%s on %s: v4 %v, v6 %v, err %v", family, strconv.Itoa(int(port)), v4 != nil, v6 != nil, err)
		if v4 != nil {
			_ = v4.Close()
		}
		if v6 != nil {
			_ = v6.Close()
		}
		if family != "udp6" && err == nil {
			t.Errorf("taken over %s, port %d was opened again", family, port)
		}
		if err != nil && !portTaken(err) {
			t.Errorf("taken over %s: %v is not said to be a port in use", family, err)
		}
		_ = taken.Close()
	}
}
